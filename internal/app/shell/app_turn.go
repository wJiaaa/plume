// app_turn.go 实现单轮对话执行驱动 startTurn，串联模型流式回调、工具事件与持久化更新。
package shell

import (
	"context"
	"encoding/json"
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
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// approvalTimeout 审批卡默认 5 分钟超时自动拒绝（包级变量便于自动化单测注入短超时验证）。
var approvalTimeout = 5 * time.Minute

func (a *app) startTurn(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	if fc := a.AgentRuntime.Workflow.FileChanges; fc != nil && fc.Lock.IsUndoing() {
		reason := "正在退回文件变更，请稍候完成后再试"
		if strings.HasPrefix(strings.ToLower(locales.AppToastJump()), "jump") {
			reason = "Reverting file changes, please wait and try again"
		}
		a.PushToast(ui.Toast{Title: locales.FileUndoFailedToast(reason), Type: "error"})
		return
	}
	if view != nil && view.Id != "" && a.Agent != nil {
		// 主线程入口即刻抢占取消在途空闲压缩，封死创建后台协程前的竞态窗口。
		a.Agent.DeliveryBus().CancelIdle(view.Id)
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
		user = a.newMessage(true, text, now)
		user.DisplayText = displayText
		user.Images = images
		user.FileRefs = append([]llm.FileAttachment(nil), fileRefs...)
		user.Done = true
		// 欢迎页发出的新对话首句随整页一起挂上，那时只演输入框入场，不演气泡动画（对齐旧 Plume UserBubble.tsx）。
		if !fromWelcome {
			user.SentAt = now
		}
		view.Messages = append(view.Messages, user)
		// 发出一句新话立刻贴回底部（对齐旧 Plume Transcript.tsx：回答在末尾，不等留在高处）。
		view.Returning = false
		view.UnreadWhileAway = 0
		view.Slack = 0
		view.HoldUntil = time.Time{}
		view.ListState.ScrollToEnd()
	}
	reply := a.newMessage(false, "", now)
	reply.StartedAt = now
	reply.ModelID = model.ModelID
	// 思考块默认收起（对齐旧 Plume ThinkingBlock）。
	reply.ThinkingOpen = false
	view.LastStop = nil
	view.Messages = append(view.Messages, reply)

	parentCtx := a.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	view.Cancel = cancel
	a.SyncKeepAwake()

	sessionID := view.Id
	if sessionID != "" {
		sidebarsess.SetSessionActivity(&a.App, sessionID, state.ActivityNone)
	}

	store, turnAgent, update := a.Store, a.Agent, a.Update
	turnModel := setproviders.CreateTurnModel(&a.App, model)
	a.SyncRetryPolicySnapshot()
	activeEffort := chatmodelmenu.ThinkingEffortForSession(&a.App, view.Id)
	supportsThinking := model.SupportsThinking
	supportsImages := model.SupportsImages
	modelPricingSnap := sidebarsess.ResolveComposerModelPricing(&a.App, model)
	streamOpts := llm.StreamOptions{
		Thinking:         llm.EffectiveThinking(activeEffort, supportsThinking, model.ThinkingOptions),
		SupportsThinking: &supportsThinking,
		SupportsImages:   &supportsImages,
		ThinkingOptions:  model.ThinkingOptions,
		RetrySource:      a.CurrentRetryPolicy,
		Route:            model.Route,
		MediaDir:         deskmedia.MediaDir(&a.App),
	}
	var titleModel agent.Model
	var titleProv, titleModID string
	var titlePricing *llm.ModelPricing
	wantAutoTitle := false
	titleText := text
	if displayText != "" {
		titleText = displayText
	}
	if wasFirstTurn {
		titleModel, titleProv, titleModID, titlePricing, wantAutoTitle = a.resolveAutoTitleTarget(sessionID, titleText, model)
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
	}
	scopeSnap := sidebarproj.ScopeForSession(&a.App, sessionID)
	// 收集本会话已附带和本轮附带的本地文件路径，加入只读 AllowedPaths 白名单（不放宽写入）。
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
	a.AgentRuntime.EnsureCollabRuntime()
	waitersSnap := a.AgentRuntime.Waiters
	sessionsSnap := append([]session.Summary(nil), a.Sessions...)
	basePermSnap := sessionops.ResolveSessionBasePermission(&a.App, sessionID)
	_, permTightenedSnap, _ := a.effectivePermissionFor(scopeSnap.CWD)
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
	planModeSnap := turnhost.IsSessionPlanMode(&a.App, sessionID)
	// curReply 只在 update 回调（主线程）里读写，多步工具调用时随 OnStepStart 切到新一步。
	curReply := reply

	updateAndNotify := func(fn func()) {
		update(func() {
			fn()
			if len(a.SessionWindows) > 0 {
				deskwin.NotifyPopoutWindows(&a.App)
			}
		})
	}

	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		if sessionID == "" {
			summary, err := store.CreateInProject(ctx, newProjectID, newCWD)
			if err != nil {
				updateAndNotify(func() { a.finishReply(view, curReply, agent.TurnResult{}, err) })
				return
			}
			if ctx.Err() != nil {
				_ = store.Delete(context.WithoutCancel(ctx), summary.ID)
				updateAndNotify(func() {
					a.finishReply(view, curReply, agent.TurnResult{Reply: llm.Message{StopReason: llm.StopAborted}}, nil)
					a.reloadSessions()
				})
				return
			}
			if updated, mErr := store.SetModelAndThinking(ctx, summary.ID, chosenFullModelID, chosenEffortSnap); mErr == nil {
				summary = updated
			}
			sessionID = summary.ID
			if wtCWD := sessionops.PrepareTurnWorktree(&a.App, sessionID, newProjectID, newCWD, true, &scopeSnap.CWD); wtCWD != "" {
				summary.CWD = wtCWD
			}
			if planModeSnap {
				_ = store.UpdateContext(context.WithoutCancel(ctx), sessionID, func(cur *session.ContextRecord) {
					cur.PlanMode = true
				})
			}
			updateAndNotify(func() {
				a.adoptDraft(view, summary)
				if planModeSnap {
					a.AgentRuntime.Workflow.EnsureInit()
					a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = true
					a.AgentRuntime.Workflow.PlanDraftMode = false
				}
			})
		} else {
			sessionops.PrepareTurnWorktree(&a.App, sessionID, "", scopeSnap.CWD, false, &scopeSnap.CWD)
		}

		if ctx.Err() == nil && wantAutoTitle && titleModel != nil {
			a.startAutoTitleAsync(view, turnAgent, titleModel, sessionID, titleText, titleProv, titleModID, titlePricing, updateAndNotify)
		}

		// 发送前实时按目标会话目录的 `.plume/config.json` 计算收紧后的权限、个性化覆写与重试策略。
		promptParentID := ""
		if isSubsessionSnap {
			promptParentID = parentIDSnap
		}
		effPerm, projTightened, promptCfg, retrySrc := a.resolveTurnProjectConfigWithTightened(sessionID, promptParentID, scopeSnap.CWD, modelSnap.Name, globalProjectSnap, basePermSnap)
		promptCfg.ReadOnly = planModeSnap
		promptCfg.IsSubsession = isSubsessionSnap
		sessionops.PopulateLineageScratchDirs(a.AgentRuntime.ScratchMgr, store, sessionsSnap, &scopeSnap, sessionID, promptCfg.ScratchDir)
		sessionops.EnsureTurnCauseForStart(&a.App, sessionID)
		streamOpts.RetrySource = retrySrc
		updateAndNotify(func() {
			shellbuiltin.PublishTurnStarted(&a.App, sessionID, parentIDSnap, scopeSnap.CWD)
		})
		endTurn := turnAgent.DeliveryBus().BeginTurn(sessionID)
		var endOnce sync.Once
		finishBusTurn := func() {
			endOnce.Do(func() {
				endTurn()
				sessionops.MarkTurnFinishedCause(&a.App, sessionID)
				if a.AgentRuntime.Wakeups != nil && sessionID != "" {
					a.AgentRuntime.Wakeups.MarkTurnEnded(sessionID, "")
				}
			})
		}
		defer finishBusTurn()

		deps := turnhost.CallbackDeps{
			App:                &a.App,
			View:               view,
			CurReply:           &curReply,
			ModelID:            modelSnap.ModelID,
			ScopeCWD:           scopeSnap.CWD,
			SessionID:          sessionID,
			ApprovalTimeout:    approvalTimeout,
			Update:             update,
			UpdateAndNotify:    updateAndNotify,
			NewMessage:         a.newMessage,
			MarkWaitingRetries: markWaitingRetries,
			RecordRetryWaiting: recordRetryWaiting,
			RecordTouchedFile:  a.recordTouchedFile,
			OnSteeredRemoveItem: func(itemID string) {
				a.removeQueueItemMemory(view, itemID)
			},
		}
		res, err := turnAgent.SendTurn(ctx, turnModel, agent.TurnRequest{
			SessionID:           sessionID,
			Text:                text,
			DisplayText:         displayText,
			Attachments:         images,
			FileRefs:            fileRefs,
			Continue:            isContinue,
			Options:             streamOpts,
			Scope:               scopeSnap,
			Permission:          effPerm,
			PermissionTightened: permTightenedSnap || projTightened || effPerm != basePermSnap,
			Prompt:              promptCfg,
			WindowTokens:        modelSnap.ContextTokens,
			Waiters:             waitersSnap,
			Approver:            turnhost.WrapPhase6Approver(&a.App, sessionID, scopeSnap, effPerm, planModeSnap, turnhost.BuildApprover(deps)),
			HumanRequester:      turnhost.BuildHumanRequester(&a.App, sessionID),
			LaunchPlanSession:   turnhost.BuildPlanSessionLauncher(&a.App, a.startTurn),
			OnPlanApproved: func(enableAuto bool) {
				updateAndNotify(func() {
					a.AgentRuntime.Workflow.EnsureInit()
					a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = false
					targetCWD := a.SessionCWD(sessionID)
					if targetCWD == "" {
						targetCWD = scopeSnap.CWD
					}
					effMode, tightened, _ := a.effectivePermissionFor(targetCWD)
					if enableAuto && !tightened && !projTightened && effMode == agent.PermissionAsk && !a.IsStewardActiveNow() {
						sessionops.SetSessionPermissionOverride(&a.App, sessionID, agent.PermissionAuto)
					}
				})
			},
			ProviderID: modelSnap.ProviderID,
			ModelID:    modelSnap.ModelID,
			Pricing:    modelPricingSnap,
			RemoveQueueItem: func(itemID string) {
				a.removeQueueItemDB(sessionID, itemID)
			},
		}, turnhost.BuildTurnCallbacks(deps))
		// 先于主线程 finishReply 归还总线世代，确保续发新轮或调度空闲压缩时总线已干净回到 StateIdle。
		finishBusTurn()
		updateAndNotify(func() {
			state.CloseThinkingTimer(curReply)
			if user != nil && res.UserSeq >= 0 {
				user.Seq = res.UserSeq
			}
			a.finishReply(view, curReply, res, err)
			setproviders.HandleTurnProviderFailure(&a.App, modelSnap.ProviderID, err)
			a.reloadSessions()
		})
	}()
}

// unsteerSessionQueue 清理会话在 DeliveryBus 中残留的插话项，并将队列中未消费的 Steered 项洗白回普通排队：
// moveToTail=false（中断/报错/停止）保留在队首，moveToTail=true（轮末正常降级）挪至队尾，同步持久化 SQLite。
func (a *app) unsteerSessionQueue(view *state.SessionView, moveToTail bool) {
	if view == nil {
		return
	}
	if a.Agent != nil && view.Id != "" {
		a.Agent.DeliveryBus().ClearSteered(view.Id)
	}
	if !sessionops.UnsteerSessionQueueSlice(view, moveToTail) {
		return
	}
	if view.Id == "" || a.Store == nil {
		return
	}
	store, update, sid := a.Store, a.Update, view.Id
	a.submitQueueDB(func() {
		if err := store.DemoteSteered(context.Background(), sid, moveToTail); err != nil && update != nil {
			update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
		}
	})
	a.notifyQueueChanged()
}

func (a *app) notifyQueueChanged() {
	deskwin.NotifyPopoutWindows(&a.App)
	if a.Update != nil {
		a.Update(func() {})
	}
}

// scheduleIdleCompactionForView 在本轮正常结束且队列为空时，检查上下文水位并调度热缓存空闲 L1 自动分叉压缩。
func (a *app) scheduleIdleCompactionForView(view *state.SessionView) {
	if view == nil || view.Id == "" || view.Disposed || view.Cancel != nil || view.Compacting || len(view.Queue) > 0 || len(view.Messages) <= 6 || a.Agent == nil {
		return
	}
	mdl, ok := chatmodelmenu.ModelForSession(&a.App, view.Id)
	if !ok {
		return
	}
	used := 0
	if info, ok := chatcomposer.ContextUsageForSession(&a.App, view.Id); ok {
		used = info.UsedTokens
	} else if view.ContextEstimate != nil {
		e := view.ContextEstimate
		used = e.SystemPrompt + e.Conventions + e.Memory + e.Tools + e.MCPTools + e.Skills + e.Messages
	}
	if !turnhost.ShouldScheduleIdleCompaction(mdl.ContextTokens, used) {
		return
	}
	turnhost.ScheduleIdleCompaction(turnhost.IdleCompactDeps{
		App: &a.App, View: view, Agent: a.Agent, Model: setproviders.CreateTurnModel(&a.App, mdl),
		WindowTokens: mdl.ContextTokens, UsedTokens: used, Update: a.Update,
	})
}

func (a *app) recordTouchedFile(view *state.SessionView, cwd, toolName string, input json.RawMessage, diffPath string) {
	sessionops.RecordTouchedFile(view, cwd, toolName, input, diffPath)
}

func (a *app) newMessage(mine bool, text string, at time.Time) *state.ChatMessage {
	a.NextMsgID++
	return &state.ChatMessage{Id: a.NextMsgID, Seq: -1, Mine: mine, Text: text, CreatedAt: at, ThinkingPinned: true}
}

func (a *app) storedMessage(rec session.Record) *state.ChatMessage {
	return sessionops.StoredMessage(&a.App, rec)
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *app) reloadSessions() {
	sessionops.ReloadSessions(&a.App)
}
