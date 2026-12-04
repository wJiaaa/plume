// app_turn.go 实现单轮对话执行驱动 startTurn，串联模型流式回调、工具事件与持久化更新。
package shell

import (
	"context"
	"time"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

// approvalTimeout 审批卡默认 5 分钟超时自动拒绝（包级变量便于自动化单测注入短超时验证）。
var approvalTimeout = 5 * time.Minute

func (a *app) startTurn(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	now := time.Now()
	wasFirstTurn := len(view.Messages) == 0 && !isContinue
	fromWelcome := view.Id == "" && wasFirstTurn
	var user *state.ChatMessage
	if !isContinue {
		user = a.newMessage(true, text, now)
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
	if wasFirstTurn {
		titleModel, titleProv, titleModID, titlePricing, wantAutoTitle = a.resolveAutoTitleTarget(sessionID, text, model)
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
	globalPermSnap := a.Prefs.ResolvedPermissionMode()
	globalProjectSnap := a.GlobalProjectSnapshot()
	parentIDSnap := ""
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			parentIDSnap = s.ParentID()
		}
	}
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
			updateAndNotify(func() { a.adoptDraft(view, summary) })
		}

		if ctx.Err() == nil && wantAutoTitle && titleModel != nil {
			a.startAutoTitleAsync(view, turnAgent, titleModel, sessionID, text, titleProv, titleModID, titlePricing, updateAndNotify)
		}

		// 发送前实时按当前目录的 `.plume/config.json` 计算收紧后的权限、个性化覆写与重试策略。
		effPerm, promptCfg, retrySrc := a.resolveTurnProjectConfig(sessionID, parentIDSnap, scopeSnap.CWD, modelSnap.Name, globalProjectSnap, globalPermSnap)
		streamOpts.RetrySource = retrySrc
		turnAgent.DeliveryBus().BeginTurn(sessionID)
		defer turnAgent.DeliveryBus().EndTurn(sessionID)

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
			SessionID:    sessionID,
			Text:         text,
			Attachments:  images,
			FileRefs:     fileRefs,
			Continue:     isContinue,
			Options:      streamOpts,
			Scope:        scopeSnap,
			Permission:   effPerm,
			Prompt:       promptCfg,
			WindowTokens: modelSnap.ContextTokens,
			Approver:     turnhost.BuildApprover(deps),
			ProviderID:   modelSnap.ProviderID,
			ModelID:      modelSnap.ModelID,
			Pricing:      modelPricingSnap,
		}, turnhost.BuildTurnCallbacks(deps))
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
