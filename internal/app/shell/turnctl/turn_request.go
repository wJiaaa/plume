// turn_request.go 封装发轮前不可变快照采集、值守场景判定、同源项目权限配置求解与 agent.TurnRequest 装配。
package turnctl

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/core/workspace/project"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
)

// turnLaunchSnapshot 聚合主线程发轮前一次性拍齐的不可变状态快照，供后台协程零竞态执行。
type turnLaunchSnapshot struct {
	rt                  *state.Runtime
	UpdateAndNotify     func(func())
	view                *state.SessionView
	user                *statetranscript.ChatMessage
	reply               *statetranscript.ChatMessage
	text                string
	displayText         string
	images              []llm.Content
	fileRefs            []llm.FileAttachment
	deliveryMeta        *session.RecordDeliveryMeta
	launchMeta          turnLaunchMeta
	cause               delivery.TurnCause
	isContinue          bool
	sessionID           string
	turnID              string
	turnModel           agent.Model
	modelSnap           pane.ComposerModel
	modelPricingSnap    *llm.ModelPricing
	streamOpts          llm.StreamOptions
	titleModel          agent.Model
	titleProv           string
	titleModID          string
	titlePricing        *llm.ModelPricing
	wantAutoTitle       bool
	wantEngineAutoTitle bool
	titleText           string
	chosenEffortSnap    string
	chosenTierSnap      string
	newProjectID        string
	newCWD              string
	scopeSnap           workspace.Scope
	chatWSSnap          turnChatWorkspaceSnap
	sessionsSnap        []session.Summary
	permInputsSnap      approval.PermissionInputs
	draftPermChoice     approval.PermissionMode
	attendanceSnap      approval.Attendance
	livePerm            *livePermission
	globalProjectSnap   project.GlobalSnapshot
	parentIDSnap        string
	ownerSnap           string
	isChildSnap         bool
	controlSnap         agent.ControlKind
	planModeSnap        bool
	panelContextSnap    string
	timeout             time.Duration
	draftAdoptTimeout   time.Duration
	worktreeCoord       *wt.Coordinator
	runWorktreeInit     func(ctx context.Context, req corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)
	onWorktreeCWDChange func(sessionID, projectID, newCWD string)
	onTurnStarted       func(sessionID, parentID, cwd string)
	worktreeProjectID   string
	worktreeProjectRoot string
	worktreeSelected    *bool
	initialVisible      bool
}

// resolveTurnAttendance 按触发来源与会话角色精确区分值守场景：
//   - AttendanceUnattended：仅限 wakeups 定时唤醒（scheduled_wakeup）或定时任务触发（绝不误伤 CausePeer/CauseReport）；
//   - AttendanceDelegated：子会话、拍档或插件托管子线程；
//   - AttendanceInteractive：顶层主对话（含人类发言及同会话 CausePeer/CauseReport 续跑）。
func resolveTurnAttendance(
	deliveryMeta *session.RecordDeliveryMeta,
	launchMeta turnLaunchMeta,
	isChild bool,
	control agent.ControlKind,
	hasOwner bool,
) approval.Attendance {
	if deliveryMeta != nil && strings.EqualFold(strings.TrimSpace(deliveryMeta.Kind), "scheduled_wakeup") {
		return approval.AttendanceUnattended
	}
	if strings.EqualFold(strings.TrimSpace(launchMeta.origin), "scheduled") ||
		strings.EqualFold(strings.TrimSpace(launchMeta.fromPlugin), "plume.scheduled") {
		return approval.AttendanceUnattended
	}
	if isChild || hasOwner || control == agent.ControlChild || control == agent.ControlSidechat || control == agent.ControlSpawned {
		return approval.AttendanceDelegated
	}
	return approval.AttendanceInteractive
}

func (t *Controller) captureTurnLaunchSnapshot(
	view *state.SessionView,
	user, reply *statetranscript.ChatMessage,
	text, displayText string,
	images []llm.Content,
	isContinue, wasFirstTurn bool,
	model pane.ComposerModel,
	cause delivery.TurnCause,
	deliveryMeta *session.RecordDeliveryMeta,
	launchMeta turnLaunchMeta,
	fileRefs []llm.FileAttachment,
) turnLaunchSnapshot {
	a, rt := t.App, t.App.RT
	sessionID := view.Id
	a.SyncRuntimeConfig()
	activeEffort := a.ThinkingEffortForSession(sessionID)
	activeTier := a.ServiceTierForSession(sessionID)
	titleText := text
	if displayText != "" {
		titleText = displayText
	}
	newProjectID, newCWD := t.captureNewSessionProjectOnUI(sessionID)
	scopeSnap := sidebarproj.ScopeForSession(a, sessionID)
	chatWSSnap := captureTurnChatWorkspaceSnap(a, sessionID, newProjectID, scopeSnap)
	collectTurnAllowedPaths(&scopeSnap, view, fileRefs)

	var (
		parentIDSnap string
		ownerSnap    string
		isChildSnap  bool
		hasOwner     bool
		controlSnap  = agent.ControlHuman
	)
	if a.AgentRuntime.Steward.Active {
		controlSnap = agent.ControlSteward
	}
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			parentIDSnap, isChildSnap = s.ParentID(), s.IsChild()
			ownerSnap = strings.TrimSpace(s.Owner)
			hasOwner = ownerSnap != ""
			switch {
			case s.IsolatedContext && s.SessionKind() != session.SessionKindTop:
				controlSnap = agent.ControlSidechat
			case isChildSnap:
				controlSnap = agent.ControlChild
			case strings.TrimSpace(s.Steward) != "":
				controlSnap = agent.ControlSteward
			case s.SpawnedFromMeta != nil:
				controlSnap = agent.ControlSpawned
			}
			if s.RequireWorktree {
				scopeSnap.ExtraRoots = nil
			}
		}
	}
	planModeSnap := turnhost.IsSessionEffectivePlanMode(a, sessionID)
	attendanceSnap := resolveTurnAttendance(deliveryMeta, launchMeta, isChildSnap, controlSnap, hasOwner)
	turnOnlySnap := model.EngineMeta().IsExternalEngine() &&
		strings.EqualFold(strings.TrimSpace(string(model.EngineCaps.ApprovalGranularity)), "turn_only")
	var projectCap approval.PermissionMode
	if cleanCWD := strings.TrimSpace(scopeSnap.CWD); cleanCWD != "" {
		cfg := sidebarproj.EffectiveProjectConfigFor(a, cleanCWD)
		projectCap = approval.NormalizeCapMode(approval.PermissionMode(cfg.PermissionMode))
	}
	permInputsSnap := sessionops.ResolveSessionPermissionInputs(
		a, sessionID, scopeSnap.CWD, projectCap, attendanceSnap, planModeSnap, turnOnlySnap,
	)
	var draftPermChoice approval.PermissionMode
	if sessionID == "" {
		draftPermChoice = a.AgentRuntime.Workflow.DraftPerm().Choice
	}
	globalProjectSnap := a.GlobalProjectSnapshot()
	globalProjectSnap.PermissionMode = string(approval.ResolvePermission(permInputsSnap).Mode)

	wtProjID, wtProjRoot, wtSelected := t.captureWorktreeLaunchOnUI(sessionID, newProjectID, newCWD)
	initialVisible := sessionID == "" || view.ActiveStreamWatchers > 0 || deskwin.IsSessionVisible(a, sessionID)
	snap := turnLaunchSnapshot{
		rt:                  rt,
		view:                view,
		user:                user,
		reply:               reply,
		text:                text,
		displayText:         displayText,
		images:              images,
		fileRefs:            fileRefs,
		deliveryMeta:        deliveryMeta,
		launchMeta:          launchMeta,
		cause:               cause,
		isContinue:          isContinue,
		sessionID:           sessionID,
		turnModel:           t.createTurnModelIfNeeded(model),
		modelSnap:           model,
		modelPricingSnap:    sidebarsess.ResolveComposerModelPricing(a, t.SidebarSess, model),
		streamOpts:          t.buildTurnStreamOptionsOnUI(model, activeEffort, activeTier),
		titleText:           titleText,
		chosenEffortSnap:    string(activeEffort),
		chosenTierSnap:      string(activeTier),
		newProjectID:        newProjectID,
		newCWD:              newCWD,
		scopeSnap:           scopeSnap,
		chatWSSnap:          chatWSSnap,
		sessionsSnap:        append([]session.Summary(nil), a.Sessions...),
		permInputsSnap:      permInputsSnap,
		draftPermChoice:     draftPermChoice,
		attendanceSnap:      attendanceSnap,
		livePerm:            newLivePermission(permInputsSnap),
		globalProjectSnap:   globalProjectSnap,
		parentIDSnap:        parentIDSnap,
		ownerSnap:           ownerSnap,
		isChildSnap:         isChildSnap,
		controlSnap:         controlSnap,
		planModeSnap:        planModeSnap,
		panelContextSnap:    t.captureWorkspacePanelContextOnUI(a, sessionID),
		timeout:             t.approvalTimeout(),
		draftAdoptTimeout:   t.draftAdoptWait(),
		worktreeCoord:       t.Worktree,
		runWorktreeInit:     t.RunWorktreeInit,
		onWorktreeCWDChange: t.OnWorktreeCWDChanged,
		onTurnStarted:       t.OnTurnStarted,
		worktreeProjectID:   wtProjID,
		worktreeProjectRoot: wtProjRoot,
		worktreeSelected:    wtSelected,
		initialVisible:      initialVisible,
	}
	if wasFirstTurn {
		snap.titleModel, snap.titleProv, snap.titleModID, snap.titlePricing, snap.wantAutoTitle = t.ResolveAutoTitleTarget(sessionID, titleText, model)
		snap.wantEngineAutoTitle = !snap.wantAutoTitle && t.shouldStartEngineAutoTitle(sessionID, titleText, model)
	}
	return snap
}

func (t *Controller) buildTurnExecutionRequest(
	ctx context.Context,
	snap *turnLaunchSnapshot,
	sessionID string,
	curReply **statetranscript.ChatMessage,
	effRes approval.PermissionResolution,
	promptCfg agent.PromptConfig,
) (turnhost.CallbackDeps, agent.TurnRequest) {
	a := t.App
	var coalesceInterval time.Duration
	if snap.rt != nil && snap.rt.HasDispatch() {
		coalesceInterval = turnhost.DefaultStreamCoalesceInterval
	}
	deps := turnhost.CallbackDeps{
		App:                a,
		Host:               t.TurnHost,
		View:               snap.view,
		CurReply:           curReply,
		ProviderID:         snap.modelSnap.ProviderID,
		ModelID:            snap.modelSnap.ModelID,
		ScopeCWD:           snap.scopeSnap.CWD,
		SessionID:          sessionID,
		TurnID:             snap.turnID,
		ApprovalTimeout:    snap.timeout,
		CoalesceInterval:   coalesceInterval,
		InitialVisible:     snap.initialVisible,
		Update:             snap.rt.Dispatch,
		UpdateAndNotify:    snap.UpdateAndNotify,
		NewMessage:         t.NewMessage,
		MarkWaitingRetries: sessionops.MarkWaitingRetries,
		RecordRetryWaiting: sessionops.RecordRetryWaiting,
		RecordTouchedFile:  sessionops.RecordTouchedFile,
		OnSteeredRemoveItem: func(itemID string) {
			sessionops.RemoveQueueItemMemory(snap.view, itemID)
		},
	}
	livePermFn := snap.livePerm.source(snap.globalProjectSnap)
	req := agent.TurnRequest{
		SessionID:             sessionID,
		TurnID:                snap.turnID,
		Text:                  snap.text,
		DisplayText:           snap.displayText,
		Attachments:           snap.images,
		FileRefs:              snap.fileRefs,
		Delivery:              snap.deliveryMeta,
		Peer:                  clonePeerMeta(snap.launchMeta.peerMeta),
		Collab:                snap.launchMeta.collabBatch,
		OutcomeReply:          cloneOutcomeReply(snap.launchMeta.outcomeReply),
		Origin:                snap.launchMeta.origin,
		FromPlugin:            snap.launchMeta.fromPlugin,
		InterruptedPrev:       snap.launchMeta.interruptedPrev,
		PanelContext:          snap.panelContextSnap,
		Continue:              snap.isContinue,
		Options:               snap.streamOpts,
		Scope:                 snap.scopeSnap,
		Permission:            effRes.Mode,
		Attendance:            effRes.Attendance,
		PermissionTightened:   effRes.Tightened,
		DisableStandingGrants: effRes.MaxGrant == approval.GrantOnce,
		LivePermission:        livePermFn,
		OnGrantCommitted: func(sid string, grant agent.AlwaysAllowGrant) {
			turnhost.NotifyGrantCommitted(a, sid, grant)
		},
		OnGrantSaveError: func(saveErr error) {
			if saveErr == nil {
				return
			}
			snap.UpdateAndNotify(func() {
				a.PushToast(ui.Toast{Title: locales.ApprovalGrantSaveFailedToast(saveErr.Error()), Type: "error"})
			})
		},
		Prompt:            promptCfg,
		WindowTokens:      snap.modelSnap.ContextTokens,
		Waiters:           snap.rt.Collab.Waiters,
		Approver:          turnhost.BuildApprover(deps),
		HumanRequester:    turnhost.BuildHumanRequester(a, t.TurnHost, sessionID),
		LaunchPlanSession: turnhost.BuildPlanSessionLauncher(a, t.TurnHost, t.StartTurn),
		OnPlanApproved: func(enableAuto bool) {
			snap.UpdateAndNotify(func() {
				a.AgentRuntime.Workflow.EnsureInit()
				a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = false
				if a.RT != nil && a.RT.Agent != nil {
					a.RT.Agent.SetLivePlanMode(sessionID, false)
				}
				t.refreshLivePermissionSnapshot(sessionID)
				inputs := sessionops.ResolveSessionPermissionInputs(a, sessionID, a.SessionCWD(sessionID), "", effRes.Attendance, false, false)
				res := approval.ResolvePermission(inputs)
				if enableAuto && inputs.ProjectCap != approval.PermissionAsk && !res.Tightened && res.Mode == agent.PermissionAsk && !a.IsSessionStewardActive(sessionID) {
					sessionops.SetSessionPermissionAsync(a, sessionID, approval.PermissionAuto, func(sid string, _ bool) {
						t.ApplySessionPermissionChange(sid)
					})
				}
			})
		},
		ProviderID:     snap.modelSnap.ProviderID,
		ModelID:        snap.modelSnap.ModelID,
		Pricing:        snap.modelPricingSnap,
		ConsumeSteered: t.buildSteerRevealConsumer(ctx, snap, sessionID, curReply),
		RemoveQueueItem: func(itemID string) {
			t.RemoveQueueItemDB(sessionID, itemID)
		},
	}
	return deps, req
}

// ResolveTurnProjectConfigWithTightened 加载目标目录的项目级配置、个性化与重试覆写，并经唯一 approval.ResolvePermission 计算生效权限。
func ResolveTurnProjectConfigWithTightened(
	rt *state.Runtime,
	sessionID, parentID, cwd, modelName string,
	globalSnap project.GlobalSnapshot,
	basePerm agent.PermissionMode,
) (agent.PermissionMode, bool, agent.PromptConfig, func() llm.RetryPolicy) {
	in := approval.PermissionInputs{
		DefaultMode: approval.NormalizeMode(basePerm),
	}
	res, promptCfg, retrySrc := resolveTurnProjectConfigForInputs(rt, sessionID, parentID, cwd, modelName, globalSnap, in)
	return res.Mode, res.Tightened, promptCfg, retrySrc
}

func resolveTurnProjectConfigForInputs(
	rt *state.Runtime,
	sessionID, parentID, cwd, modelName string,
	globalSnap project.GlobalSnapshot,
	in approval.PermissionInputs,
) (approval.PermissionResolution, agent.PromptConfig, func() llm.RetryPolicy) {
	inst := globalSnap.CustomInstructions
	tone := prompt.NormalizeTone(globalSnap.Tone)
	var retryOverride *project.RetryPolicyConfig

	if cleanCWD := strings.TrimSpace(cwd); cleanCWD != "" {
		probe := globalSnap
		probe.PermissionMode = string(approval.ResolvePermission(in).Mode)
		cfg := project.LoadProjectConfigWithGlobal(cleanCWD, probe)
		in.ProjectCap = approval.NormalizeCapMode(approval.PermissionMode(cfg.PermissionMode))
		if p := cfg.Effective.Personalization; p != nil {
			if p.CustomInstructions != nil {
				inst = *p.CustomInstructions
			}
			if p.Tone != nil {
				tone = prompt.NormalizeTone(*p.Tone)
			}
		}
		retryOverride = cfg.Effective.RetryPolicy
	}

	scratchDir := ""
	if rt != nil && rt.Data != nil && rt.Data.ScratchMgr != nil && sessionID != "" {
		if dir, err := rt.Data.ScratchMgr.SessionDir(sessionID); err == nil {
			scratchDir = dir
		}
	}
	promptCfg := agent.PromptConfig{
		Tone:               tone,
		CustomInstructions: inst,
		ScratchDir:         scratchDir,
		ModelName:          modelName,
		ParentID:           parentID,
	}
	if rt != nil && rt.Agent != nil && strings.TrimSpace(sessionID) != "" {
		if resolveRole := rt.Agent.RoleResolver(); resolveRole != nil {
			promptCfg.Role = resolveRole(sessionID)
			if promptCfg.Role != nil && promptCfg.Role.PermissionCeiling != "" {
				in.RoleCeiling = promptCfg.Role.PermissionCeiling
			}
		}
	}
	retrySource := rt.RetryPolicy
	if retryOverride != nil {
		baseFn := rt.RetryPolicy
		ov := retryOverride
		retrySource = func() llm.RetryPolicy {
			return stateprefs.ApplyProjectRetryPolicy(baseFn(), ov)
		}
	}
	return approval.ResolvePermission(in), promptCfg, retrySource
}
