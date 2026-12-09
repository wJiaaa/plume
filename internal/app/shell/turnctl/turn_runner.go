// turn_runner.go 实现单轮对话执行驱动 StartTurn、续跑/截断重发、队列去插话与空闲压缩调度。
package turnctl

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	setproviders "plume/internal/app/settings/providers"
	shellbuiltin "plume/internal/app/shell/builtin"
	turnengine "plume/internal/app/shell/turnctl/engine"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/enginecaps"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// StartTurn 拍齐主线程不可变快照并在 Runtime.Spawn 中启动单轮 Agent 执行，结果仅经 rt.Dispatch 回流主线程。
func (t *Controller) StartTurn(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	t.startTurnCore(view, text, images, isContinue, model, nil, fileRefs...)
}

func (t *Controller) startTurnCore(
	view *state.SessionView,
	text string,
	images []llm.Content,
	isContinue bool,
	model state.ComposerModel,
	deliveryMeta *session.RecordDeliveryMeta,
	fileRefs ...llm.FileAttachment,
) {
	a := t.App
	if fc := a.AgentRuntime.Workflow.FileChanges; fc != nil && fc.Lock.IsUndoing() {
		reason := "正在退回文件变更，请稍候完成后再试"
		if strings.HasPrefix(strings.ToLower(locales.AppToastJump()), "jump") {
			reason = "Reverting file changes, please wait and try again"
		}
		a.PushToast(ui.Toast{Title: locales.FileUndoFailedToast(reason), Type: "error"})
		return
	}
	if view != nil && view.Id != "" && a.RT != nil && a.RT.Agent != nil {
		// 主线程入口即刻抢占取消在途空闲压缩，封死创建后台协程前的竞态窗口。
		a.RT.Agent.DeliveryBus().CancelIdle(view.Id)
	}
	now := time.Now()
	wasFirstTurn := len(view.Messages) == 0 && !isContinue
	fromWelcome := view.Id == "" && wasFirstTurn
	var user *state.ChatMessage
	displayText := ""
	if !isContinue {
		if len(fileRefs) > 0 {
			displayText = deskmedia.StripInlineAttachmentBlocks(text)
		}
		if stripped := kit.StripTrailingInterfaceValues(text); displayText == "" && stripped != text {
			displayText = stripped
		}
		user = t.NewMessage(true, text, now)
		user.DisplayText = displayText
		user.Images = images
		user.FileRefs = append([]llm.FileAttachment(nil), fileRefs...)
		user.Delivery = deliveryMeta
		user.Done = true
		if !fromWelcome {
			user.SentAt = now
		}
		view.Messages = append(view.Messages, user)
		a.ResetTranscriptToLatestForSession(view)
	}
	reply := t.NewMessage(false, "", now)
	reply.StartedAt = now
	reply.ModelID, reply.ThinkingOpen = model.ModelID, false
	view.LastStop = nil
	view.Messages = append(view.Messages, reply)
	a.Signals.Notify(kit.DomainChat, kit.DomainComposer)

	rt := a.RT
	parentCtx := rt.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	view.Cancel = cancel
	a.SyncKeepAwake()

	sessionID := view.Id
	if sessionID != "" {
		sidebarsess.SetSessionActivity(a, sessionID, state.ActivityNone)
	}

	store, turnAgent, update := rt.Store, rt.Agent, rt.Dispatch
	turnModel := t.createTurnModelIfNeeded(model)
	rt.PublishConfig(state.RuntimeConfig{RetryPolicy: a.Prefs.ResolvedRetryPolicy()})
	activeEffort := chatmodelmenu.ThinkingEffortForSession(a, t.ChatModelMenu, view.Id)
	supportsThinking := model.SupportsThinking
	supportsImages := model.SupportsImages
	modelPricingSnap := sidebarsess.ResolveComposerModelPricing(a, t.SidebarSess, model)
	streamOpts := llm.StreamOptions{
		Thinking:         llm.EffectiveThinking(activeEffort, supportsThinking, model.ThinkingOptions),
		SupportsThinking: &supportsThinking,
		SupportsImages:   &supportsImages,
		ThinkingOptions:  model.ThinkingOptions,
		RetrySource:      rt.RetryPolicy,
		Route:            model.Route,
		MediaDir:         deskmedia.MediaDir(a),
	}
	var titleModel agent.Model
	var titleProv, titleModID string
	var titlePricing *llm.ModelPricing
	wantAutoTitle, wantEngineAutoTitle, titleText := false, false, text
	if displayText != "" {
		titleText = displayText
	}
	if wasFirstTurn {
		titleModel, titleProv, titleModID, titlePricing, wantAutoTitle = t.ResolveAutoTitleTarget(sessionID, titleText, model)
		wantEngineAutoTitle = !wantAutoTitle && t.shouldStartEngineAutoTitle(sessionID, titleText, model)
	}
	modelSnap := model
	chosenFullModelID := model.Id
	chosenEffortSnap := string(activeEffort)
	newProjectID, newCWD := "", ""
	if sessionID == "" {
		if curProj := a.CurrentProject(); curProj != nil {
			newProjectID = curProj.ID
			newCWD = curProj.Path
		}
		if a.RT != nil && a.RT.Plugins != nil {
			if plug, ok := a.RT.Plugins.Plugin("plume.worktree"); ok {
				if syncer, ok := plug.(interface{ SyncProjectSnapshotsOnUI() }); ok {
					syncer.SyncProjectSnapshotsOnUI()
				}
			}
		}
	}
	scopeSnap := sidebarproj.ScopeForSession(a, sessionID)
	chatWSSnap := captureTurnChatWorkspaceSnap(a, sessionID, newProjectID, scopeSnap)
	allowedSet := map[string]bool{}
	addAllowed := func(p string) {
		c := filepath.Clean(p)
		if c != "" && c != "." && !allowedSet[c] {
			allowedSet[c] = true
			scopeSnap.AllowedPaths = append(scopeSnap.AllowedPaths, c)
		}
	}
	for _, ref := range fileRefs {
		if ref.Path != "" {
			addAllowed(ref.Path)
		}
	}
	if view != nil {
		for _, m := range view.Messages {
			for _, ref := range m.FileRefs {
				if ref.Path != "" {
					addAllowed(ref.Path)
				}
			}
		}
	}
	waitersSnap := rt.Waiters
	sessionsSnap := append([]session.Summary(nil), a.Sessions...)
	basePermSnap := sessionops.ResolveSessionBasePermission(a, sessionID)
	defaultPermSnap := a.Prefs.ResolvedPermissionMode()
	_, permTightenedSnap, _ := t.EffectivePermissionFor(scopeSnap.CWD)
	globalProjectSnap := a.GlobalProjectSnapshot()
	globalProjectSnap.PermissionMode = string(basePermSnap)
	parentIDSnap := ""
	isSubsessionSnap := false
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			parentIDSnap = s.ParentID()
			isSubsessionSnap = s.IsSubsession()
		}
	}
	planModeSnap := turnhost.IsSessionPlanMode(a, sessionID)
	curReply := reply
	timeout := t.approvalTimeout()
	prepareWorktree := t.PrepareSessionWorktreeBeforeSend
	restoreWorktree := t.RestoreSessionWorktreeIfNeeded

	updateAndNotify := func(fn func()) {
		update(func() {
			fn()
			if len(a.Panels.SessionWindows) > 0 {
				deskwin.NotifyPopoutWindows(a)
			}
		})
	}

	rt.Spawn(func() {
		if sessionID == "" {
			summary, err := store.CreateInProject(ctx, newProjectID, newCWD)
			if err != nil {
				updateAndNotify(func() { t.FinishReply(view, curReply, agent.TurnResult{}, err) })
				return
			}
			if ctx.Err() != nil {
				_ = store.Delete(context.WithoutCancel(ctx), summary.ID)
				updateAndNotify(func() {
					t.FinishReply(view, curReply, agent.TurnResult{Reply: llm.Message{StopReason: llm.StopAborted}}, nil)
					t.Sessions.ReloadSessions()
				})
				return
			}
			if updated, mErr := store.SetModelAndThinking(ctx, summary.ID, chosenFullModelID, chosenEffortSnap); mErr == nil {
				summary = updated
			}
			sessionID = summary.ID
			if wtCWD := sessionops.PrepareTurnWorktree(prepareWorktree, restoreWorktree, sessionID, newProjectID, newCWD, true, &scopeSnap.CWD); wtCWD != "" {
				summary.CWD = wtCWD
			}
			if planModeSnap {
				_ = store.UpdateContext(context.WithoutCancel(ctx), sessionID, func(cur *session.ContextRecord) {
					cur.PlanMode = true
				})
			}
			updateAndNotify(func() {
				t.adoptDraft(view, summary, planModeSnap)
			})
		} else {
			sessionops.PrepareTurnWorktree(prepareWorktree, restoreWorktree, sessionID, "", scopeSnap.CWD, false, &scopeSnap.CWD)
		}

		if ctx.Err() == nil && wantAutoTitle && titleModel != nil {
			t.StartAutoTitleAsync(view, turnAgent, titleModel, sessionID, titleText, titleProv, titleModID, titlePricing, updateAndNotify)
		} else if ctx.Err() == nil && wantEngineAutoTitle {
			t.StartEngineAutoTitleAsync(view, sessionID, titleText, modelSnap, updateAndNotify)
		}

		// 发送前实时按目标会话目录的 `.plume/config.json` 计算收紧后的权限、个性化覆写与重试策略。
		prepareTurnChatWorkspace(&scopeSnap, sessionID, chatWSSnap)
		promptParentID := ""
		if isSubsessionSnap {
			promptParentID = parentIDSnap
		}
		effPerm, projTightened, promptCfg, retrySrc := ResolveTurnProjectConfigWithTightened(
			rt,
			sessionID,
			promptParentID,
			scopeSnap.CWD,
			modelSnap.Name,
			globalProjectSnap,
			basePermSnap,
		)
		if effPerm == "" {
			effPerm = defaultPermSnap
		}
		promptCfg.ReadOnly = planModeSnap
		promptCfg.IsSubsession = isSubsessionSnap
		sessionops.PopulateLineageScratchDirs(rt.ScratchMgr, store, sessionsSnap, &scopeSnap, sessionID, promptCfg.ScratchDir)
		sessionops.EnsureTurnCauseForStart(rt, sessionID)
		streamOpts.RetrySource = retrySrc
		updateAndNotify(func() {
			shellbuiltin.PublishTurnStarted(rt, sessionID, parentIDSnap, scopeSnap.CWD)
		})
		endTurn := turnAgent.DeliveryBus().BeginTurn(sessionID)
		var endOnce sync.Once
		finishBusTurn := func() {
			endOnce.Do(func() {
				endTurn()
				sessionops.MarkTurnFinishedCause(rt, sessionID)
				if rt.Wakeups != nil && sessionID != "" {
					rt.Wakeups.MarkTurnEnded(sessionID, "")
				}
			})
		}
		defer finishBusTurn()

		deps := turnhost.CallbackDeps{
			App:                a,
			Host:               t.TurnHost,
			View:               view,
			CurReply:           &curReply,
			ModelID:            modelSnap.ModelID,
			ScopeCWD:           scopeSnap.CWD,
			SessionID:          sessionID,
			ApprovalTimeout:    timeout,
			Update:             update,
			UpdateAndNotify:    updateAndNotify,
			NewMessage:         t.NewMessage,
			MarkWaitingRetries: sessionops.MarkWaitingRetries,
			RecordRetryWaiting: sessionops.RecordRetryWaiting,
			RecordTouchedFile:  sessionops.RecordTouchedFile,
			OnSteeredRemoveItem: func(itemID string) {
				sessionops.RemoveQueueItemMemory(view, itemID)
			},
		}
		effReadOnly := turnengine.ResolveEffectiveTurnReadOnly(ctx, store, turnAgent, sessionID, planModeSnap)
		recomputePerm := t.buildTurnPermRecomputer(rt, sessionID, promptParentID, modelSnap.Name, globalProjectSnap, basePermSnap, defaultPermSnap)
		res, err := t.executeTurn(ctx, store, turnAgent, turnModel, modelSnap, agent.TurnRequest{
			SessionID:           sessionID,
			Text:                text,
			DisplayText:         displayText,
			Attachments:         images,
			FileRefs:            fileRefs,
			Delivery:            deliveryMeta,
			Continue:            isContinue,
			Options:             streamOpts,
			Scope:               scopeSnap,
			Permission:          effPerm,
			PermissionTightened: permTightenedSnap || projTightened || effPerm != basePermSnap,
			Prompt:              promptCfg,
			WindowTokens:        modelSnap.ContextTokens,
			Waiters:             waitersSnap,
			Approver:            turnhost.WrapExtensionsApprover(rt, sessionID, scopeSnap, effPerm, effReadOnly, turnhost.BuildApprover(deps)),
			HumanRequester:      turnhost.BuildHumanRequester(a, t.TurnHost, sessionID),
			LaunchPlanSession:   turnhost.BuildPlanSessionLauncher(a, t.TurnHost, t.StartTurn),
			OnPlanApproved: func(enableAuto bool) {
				updateAndNotify(func() {
					a.AgentRuntime.Workflow.EnsureInit()
					a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = false
					targetCWD := a.SessionCWD(sessionID)
					if targetCWD == "" {
						targetCWD = scopeSnap.CWD
					}
					effMode, tightened, _ := t.EffectivePermissionFor(targetCWD)
					if enableAuto && !tightened && !projTightened && effMode == agent.PermissionAsk && !a.IsStewardActiveNow() {
						sessionops.SetSessionPermissionOverride(a, sessionID, agent.PermissionAuto)
					}
				})
			},
			ProviderID: modelSnap.ProviderID,
			ModelID:    modelSnap.ModelID,
			Pricing:    modelPricingSnap,
			RemoveQueueItem: func(itemID string) {
				t.RemoveQueueItemDB(sessionID, itemID)
			},
		}, turnhost.BuildTurnCallbacks(deps), recomputePerm)
		// 先于主线程 FinishReply 归还总线世代，确保续发新轮或调度空闲压缩时总线已干净回到 StateIdle。
		finishBusTurn()
		persistedChatCWD := finalizeTurnChatWorkspace(store, sessionID, scopeSnap, chatWSSnap)
		updateAndNotify(func() {
			state.CloseThinkingTimer(curReply)
			if user != nil && res.UserSeq >= 0 {
				user.Seq = res.UserSeq
			}
			applyPersistedChatWorkspaceOnUI(a, sessionID, persistedChatCWD)
			t.FinishReply(view, curReply, res, err)
			turnhost.RecoverReviewingOnTurnEnd(a, sessionID)
			setproviders.HandleTurnProviderFailure(a, modelSnap.ProviderID, err)
			t.Sessions.ReloadSessions()
		})
	})
}

// UnsteerSessionQueue 清理会话在 DeliveryBus 中残留的插话项，并将队列中未消费的 Steered 项洗白回普通排队：
// moveToTail=false（中断/报错/停止）保留在队首，moveToTail=true（轮末正常降级）挪至队尾，同步持久化 SQLite。
func (t *Controller) UnsteerSessionQueue(view *state.SessionView, moveToTail bool) {
	a := t.App
	if view == nil {
		return
	}
	if a.RT != nil && a.RT.Agent != nil && view.Id != "" {
		a.RT.Agent.DeliveryBus().ClearSteered(view.Id)
	}
	if !sessionops.UnsteerSessionQueueSlice(view, moveToTail) {
		return
	}
	if view.Id == "" || a.RT == nil || a.RT.Store == nil {
		return
	}
	rt, store, sid := a.RT, a.RT.Store, view.Id
	t.SubmitQueueDB(func() {
		if err := store.DemoteSteered(context.Background(), sid, moveToTail); err != nil {
			rt.Dispatch(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
		}
	})
	t.NotifyQueueChanged()
}

// NotifyQueueChanged 通知主窗口与所有独立会话弹出窗口重绘排队条。
func (t *Controller) NotifyQueueChanged() {
	t.App.Signals.Notify(kit.DomainChat, kit.DomainComposer)
	deskwin.NotifyPopoutWindows(t.App)
	if t.App.RT != nil && t.App.RT.HasDispatch() {
		t.App.RT.Dispatch(func() {})
	}
}

// ScheduleIdleCompactionForView 在本轮正常结束且队列为空时，检查上下文水位并调度热缓存空闲 L1 自动分叉压缩。
func (t *Controller) ScheduleIdleCompactionForView(view *state.SessionView) {
	a := t.App
	if view == nil || view.Id == "" || view.Disposed || view.Cancel != nil || view.Compacting || len(view.Queue) > 0 || len(view.Messages) <= 6 || a.RT == nil || a.RT.Agent == nil {
		return
	}
	mdl, ok := chatmodelmenu.ModelForSession(a, t.ChatModelMenu, view.Id)
	if !ok || !enginecaps.SupportsIdleCompaction(mdl) {
		return
	}
	used := 0
	if info, ok := chatcomposer.ContextUsageForSession(a, t.ChatComposer, view.Id); ok {
		used = info.UsedTokens
	} else if view.ContextEstimate != nil {
		e := view.ContextEstimate
		used = e.SystemPrompt + e.Conventions + e.Memory + e.Tools + e.MCPTools + e.Subagents + e.Plugins + e.Skills + e.Messages
	}
	if !turnhost.ShouldScheduleIdleCompaction(mdl.ContextTokens, used) {
		return
	}
	turnhost.ScheduleIdleCompaction(turnhost.IdleCompactDeps{
		App: a, View: view, Agent: a.RT.Agent, RunCompact: t.buildCompactFunc(view.Id, mdl),
		WindowTokens: mdl.ContextTokens, UsedTokens: used, Update: a.RT.DispatchFn(),
	})
}
