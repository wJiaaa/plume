// app_turn.go 实现单轮对话执行驱动 startTurn，串联模型流式回调、工具事件与持久化更新。
package shell

import (
	"context"
	"errors"
	"strings"
	"time"

	chatfilelink "plume/internal/app/chat/filelink"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	panelframe "plume/internal/app/panel/frame"
	setproviders "plume/internal/app/settings/providers"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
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
	// 思考块默认收起（对齐旧 Plume ThinkingBlock）。
	reply.ThinkingOpen = false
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
	wantAutoTitle := wasFirstTurn && a.Prefs.AutoTitleEnabled() && len([]rune(strings.TrimSpace(text))) > 12
	var titleModel agent.Model
	if wantAutoTitle {
		titleModel = setproviders.CreateTurnModel(&a.App, model)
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
	// curReply 只在 update 回调（主线程）里读写，多步工具调用时随 OnStepStart 切到新一步。
	curReply := reply

	// updateAndNotify 推送到主线程更新状态，并在存在独立会话窗口时同步触发子窗口重绘。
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
				// 建库刚完成草稿即被取消/弃置：同步删库后再结束，避免留下幽灵会话或发起孤儿自动标题请求。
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

		// 仅在请求未被取消时启动后台自动标题，避免已弃置草稿仍发远端请求并写入孤儿 spend 记录。
		if ctx.Err() == nil && wantAutoTitle && titleModel != nil {
			a.startAutoTitleAsync(view, turnAgent, titleModel, sessionID, text, modelSnap.ProviderID, modelSnap.ModelID, modelPricingSnap, updateAndNotify)
		}

		// 发送前实时按当前目录的 `.plume/config.json` 计算收紧后的生效权限。
		effPerm := globalPermSnap
		if scopeSnap.CWD != "" {
			cfg := project.LoadProjectConfig(scopeSnap.CWD, string(globalPermSnap))
			eff, _ := project.EffectivePermission(string(globalPermSnap), cfg.PermissionMode)
			effPerm = agent.NormalizePermissionMode(agent.PermissionMode(eff))
		}

		approver := func(actx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			if req.SessionID == "" {
				req.SessionID = sessionID
			}
			respCh := make(chan agent.ApprovalDecision, 1)
			timeout := approvalTimeout
			if timeout <= 0 {
				timeout = 5 * time.Minute
			}
			expiresAt := time.Now().Add(timeout)
			updateAndNotify(func() { chattools.EnqueueApproval(&a.App, req, respCh, expiresAt) })
			timer := time.NewTimer(timeout)
			defer timer.Stop()
			select {
			case dec := <-respCh:
				return dec, nil
			case <-timer.C:
				updateAndNotify(func() { chattools.CancelApproval(&a.App, req.ID) })
				return agent.DecisionDeny, errors.New(locales.ApprovalTimedOut())
			case <-actx.Done():
				updateAndNotify(func() { chattools.CancelApproval(&a.App, req.ID) })
				return agent.DecisionDeny, actx.Err()
			}
		}

		res, err := turnAgent.SendTurn(ctx, turnModel, agent.TurnRequest{
			SessionID:   sessionID,
			Text:        text,
			Attachments: images,
			FileRefs:    fileRefs,
			Continue:    isContinue,
			Options:     streamOpts,
			Scope:       scopeSnap,
			Permission:  effPerm,
			Approver:    approver,
			ProviderID:  modelSnap.ProviderID,
			ModelID:     modelSnap.ModelID,
			Pricing:     modelPricingSnap,
		}, agent.TurnCallbacks{
			OnStepStart: func(_ int, replySeq int) {
				updateAndNotify(func() {
					state.CloseThinkingTimer(curReply)
					curReply.Done = true
					curReply.Retry = nil
					markWaitingRetries(curReply, "recovered")
					curReply.FinishedAt = time.Now()
					next := a.newMessage(false, "", time.Now())
					next.Seq = replySeq
					next.StartedAt = time.Now()
					next.ThinkingOpen = false
					next.ThinkingPinned = true
					view.Messages = append(view.Messages, next)
					curReply = next
				})
			},
			OnStepSaved: func(_ int, replySeq int) {
				updateAndNotify(func() {
					if replySeq >= 0 {
						curReply.Seq = replySeq
					}
				})
			},
			OnReset: func() {
				updateAndNotify(func() {
					curReply.Text = ""
					curReply.Thinking = ""
					curReply.ToolCalls = nil
					curReply.FirstWordAt = time.Time{}
					curReply.ThinkingStartedAt = time.Time{}
					curReply.ThinkingDurationMs = 0
				})
			},
			OnText: func(delta string) {
				updateAndNotify(func() {
					curReply.Retry = nil
					markWaitingRetries(curReply, "recovered")
					state.CloseThinkingTimer(curReply)
					nowDelta := time.Now()
					if curReply.FirstWordAt.IsZero() {
						curReply.FirstWordAt = nowDelta
					}
					curReply.ProgressAt = nowDelta
					curReply.Text += delta
					view.RecordUnreadIfAway()
				})
			},
			OnThinking: func(delta string) {
				updateAndNotify(func() {
					curReply.Retry = nil
					markWaitingRetries(curReply, "recovered")
					nowDelta := time.Now()
					if curReply.ThinkingStartedAt.IsZero() {
						curReply.ThinkingStartedAt = nowDelta
					}
					curReply.ProgressAt = nowDelta
					curReply.Thinking += delta
				})
			},
			OnToolUseStart: func(id, name string) {
				updateAndNotify(func() {
					curReply.Retry = nil
					markWaitingRetries(curReply, "recovered")
					state.CloseThinkingTimer(curReply)
					for _, tc := range curReply.ToolCalls {
						if tc.Id == id {
							return
						}
					}
					curReply.ToolCalls = append(curReply.ToolCalls, &state.ToolCallEntry{
						Id:      id,
						Name:    name,
						Pending: true,
						Done:    false,
					})
				})
			},
			OnToolUseDelta: func(id, partialJSON string) {
				update(func() {
					for _, tc := range curReply.ToolCalls {
						if tc.Id == id {
							tc.PartialInput += partialJSON
							return
						}
					}
				})
			},
			OnToolUse: func(call llm.Content) {
				cCopy := call
				update(func() {
					for _, tc := range curReply.ToolCalls {
						if tc.Id == cCopy.ID {
							tc.Input = cCopy.Input
							tc.PartialInput = string(cCopy.Input)
							return
						}
					}
					curReply.ToolCalls = append(curReply.ToolCalls, &state.ToolCallEntry{
						Id:           cCopy.ID,
						Name:         cCopy.Name,
						Input:        cCopy.Input,
						PartialInput: string(cCopy.Input),
						Pending:      true,
						Done:         false,
					})
				})
			},
			OnToolStart: func(call llm.Content) {
				cCopy := call
				update(func() {
					curReply.Retry = nil
					markWaitingRetries(curReply, "recovered")
					state.CloseThinkingTimer(curReply)
					started := time.Now()
					for _, tc := range curReply.ToolCalls {
						if tc.Id == cCopy.ID {
							tc.Input = cCopy.Input
							tc.Pending = false
							tc.Done = false
							if tc.StartedAt.IsZero() {
								tc.StartedAt = started
							}
							return
						}
					}
					curReply.ToolCalls = append(curReply.ToolCalls, &state.ToolCallEntry{
						Id:        cCopy.ID,
						Name:      cCopy.Name,
						Input:     cCopy.Input,
						Pending:   false,
						Done:      false,
						StartedAt: started,
					})
					view.RecordUnreadIfAway()
				})
			},
			OnToolOutputDelta: func(id, chunk string) {
				updateAndNotify(func() {
					for _, tc := range curReply.ToolCalls {
						if tc.Id == id {
							if len(tc.LiveOutput) < 24*1024 {
								tc.LiveOutput += chunk
							}
							return
						}
					}
				})
			},
			OnToolDone: func(call llm.Content, tr llm.Content) {
				cCopy, rCopy := call, tr
				updateAndNotify(func() {
					var target *state.ToolCallEntry
					for _, tc := range curReply.ToolCalls {
						if tc.Id == cCopy.ID {
							target = tc
							break
						}
					}
					if target == nil {
						target = &state.ToolCallEntry{Id: cCopy.ID, Name: cCopy.Name, Input: cCopy.Input}
						curReply.ToolCalls = append(curReply.ToolCalls, target)
					}
					target.Pending, target.Done, target.FinishedAt = false, true, time.Now()
					target.Summary, target.Result, target.IsError, target.Status, target.DurationMs = rCopy.Summary, rCopy.Result, rCopy.IsError, rCopy.Status, rCopy.DurationMs
					target.DiffPath, target.DiffOld, target.DiffNew = rCopy.DiffPath, rCopy.DiffOld, rCopy.DiffNew
					if rCopy.DiffPath != "" && (rCopy.DiffOld != "" || rCopy.DiffNew != "") {
						target.DiffAdded, target.DiffRemoved = chattools.ComputeDiffCounts(rCopy.DiffOld, rCopy.DiffNew)
					}
					if len(rCopy.Images) > 0 {
						curReply.ToolImages = append(curReply.ToolImages, rCopy.Images...)
					}
					view.LastToolName, view.LastToolSummary, view.LastToolFinishedAt = cCopy.Name, chattools.SummarizeToolInput(cCopy.Name, cCopy.Input), target.FinishedAt
					a.recordTouchedFile(view, scopeSnap.CWD, cCopy.Name, cCopy.Input, rCopy.DiffPath)

					if !rCopy.IsError && (cCopy.Name == "write" || cCopy.Name == "edit" || cCopy.Name == "bash") {
						chatfilelink.InvalidateFileExistCache(&a.App)
						if scopeSnap.CWD != "" {
							sidebarproj.RefreshGitStatusFor(&a.App, scopeSnap.CWD, true)
						}
						panelframe.SyncOpenPanelsWorkspace(&a.App, true)
					}
				})
			},
			OnRetry: func(notice llm.RetryNotice) {
				n := notice
				updateAndNotify(func() {
					curReply.Retry = &n
					recordRetryWaiting(curReply, n, time.Now())
				})
			},
		})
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
