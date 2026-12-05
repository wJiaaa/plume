// app_turn.go 实现单轮对话执行驱动 startTurn，串联模型流式回调、工具事件与持久化更新。
package shell

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// approvalTimeout 审批卡默认 5 分钟超时自动拒绝（包级变量便于自动化单测注入短超时验证）。
var approvalTimeout = 5 * time.Minute

func (a *app) startTurn(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	if fc := a.AgentRuntime.Workflow.FileChanges; fc != nil && fc.Lock.IsUndoing() {
		a.PushToast(ui.Toast{Title: locales.FileUndoFailedToast("正在退回文件变更，请稍候完成后再试"), Type: "error"})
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
	if sessionID != "" && a.AgentRuntime.ScratchMgr != nil {
		if dir, err := a.AgentRuntime.ScratchMgr.SessionDir(sessionID); err == nil && dir != "" {
			scopeSnap.ScratchDirs = append(scopeSnap.ScratchDirs, dir)
		}
	}
	globalPermSnap := a.Prefs.ResolvedPermissionMode()
	_, permTightenedSnap, _ := a.Bus.EffectivePermission()
	globalProjectSnap := a.GlobalProjectSnapshot()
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
		}

		if ctx.Err() == nil && wantAutoTitle && titleModel != nil {
			a.startAutoTitleAsync(view, turnAgent, titleModel, sessionID, titleText, titleProv, titleModID, titlePricing, updateAndNotify)
		}

		// 发送前实时按当前目录的 `.plume/config.json` 计算收紧后的权限、个性化覆写与重试策略。
		effPerm, promptCfg, retrySrc := a.resolveTurnProjectConfig(sessionID, parentIDSnap, scopeSnap.CWD, modelSnap.Name, globalProjectSnap, globalPermSnap)
		promptCfg.ReadOnly = planModeSnap
		promptCfg.IsSubsession = isSubsessionSnap
		if promptCfg.ScratchDir != "" {
			scopeSnap.ScratchDirs = append(scopeSnap.ScratchDirs, promptCfg.ScratchDir)
		}
		streamOpts.RetrySource = retrySrc
		endTurn := turnAgent.DeliveryBus().BeginTurn(sessionID)
		var endOnce sync.Once
		finishBusTurn := func() {
			endOnce.Do(func() {
				endTurn()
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
			PermissionTightened: permTightenedSnap || effPerm != globalPermSnap,
			Prompt:              promptCfg,
			WindowTokens:        modelSnap.ContextTokens,
			Approver:            turnhost.WrapPhase6Approver(&a.App, sessionID, scopeSnap, effPerm, planModeSnap, turnhost.BuildApprover(deps)),
			HumanRequester:      turnhost.BuildHumanRequester(&a.App, sessionID),
			LaunchPlanSession:   turnhost.BuildPlanSessionLauncher(&a.App, a.startTurn),
			OnPlanApproved: func(enableAuto bool) {
				updateAndNotify(func() {
					a.AgentRuntime.Workflow.EnsureInit()
					a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = false
					effMode, tightened, _ := a.Bus.EffectivePermission()
					if enableAuto && !tightened && effMode == agent.PermissionAsk && !a.IsStewardActiveNow() {
						a.Prefs.PermissionMode = string(agent.PermissionAuto)
						a.SavePreferences()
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
	var demoted, normal []session.QueueItem
	for _, it := range view.Queue {
		if it.Steered {
			it.Steered = false
			demoted = append(demoted, it)
		} else {
			normal = append(normal, it)
		}
	}
	if len(demoted) == 0 {
		return
	}
	if moveToTail {
		view.Queue = append(normal, demoted...)
	} else {
		view.Queue = append(demoted, normal...)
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
	if view == nil {
		return
	}
	raw := diffPath
	if raw == "" && (toolName == "read" || toolName == "write" || toolName == "edit") {
		raw = chattools.ExtractToolJSONString(input, "path")
	}
	if raw == "" {
		return
	}
	abs := raw
	if !filepath.IsAbs(abs) {
		if cwd == "" {
			return
		}
		abs = filepath.Join(cwd, filepath.FromSlash(raw))
	}
	abs = filepath.Clean(abs)
	if view.TouchedFiles == nil {
		view.TouchedFiles = map[string]bool{}
	}
	view.TouchedFiles[abs] = true
}
