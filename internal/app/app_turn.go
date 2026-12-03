// app_turn.go 实现单轮对话执行驱动 startTurn，串联模型流式回调、工具事件与持久化更新。
package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/project"
)

// approvalTimeout 审批卡默认 5 分钟超时自动拒绝（包级变量便于自动化单测注入短超时验证）。
var approvalTimeout = 5 * time.Minute

func (a *app) startTurn(view *sessionView, text string, images []llm.Content, isContinue bool, model composerModel, fileRefs ...llm.FileAttachment) {
	now := time.Now()
	wasFirstTurn := len(view.messages) == 0 && !isContinue
	fromWelcome := view.id == "" && wasFirstTurn
	var user *chatMessage
	if !isContinue {
		user = a.newMessage(true, text, now)
		user.images = images
		user.fileRefs = append([]llm.FileAttachment(nil), fileRefs...)
		user.done = true
		// 欢迎页发出的新对话首句随整页一起挂上，那时只演输入框入场，不演气泡动画（对齐旧 Plume UserBubble.tsx）。
		if !fromWelcome {
			user.sentAt = now
		}
		view.messages = append(view.messages, user)
		// 发出一句新话立刻贴回底部（对齐旧 Plume Transcript.tsx：回答在末尾，不等留在高处）。
		view.returning = false
		view.unreadWhileAway = 0
		view.slack = 0
		view.holdUntil = time.Time{}
		view.listState.ScrollToEnd()
	}
	reply := a.newMessage(false, "", now)
	reply.startedAt = now
	// 思考块默认收起（对齐旧 Plume ThinkingBlock）。
	reply.thinkingOpen = false
	view.messages = append(view.messages, reply)

	parentCtx := a.lifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)
	view.cancel = cancel
	a.syncKeepAwake()

	sessionID := view.id
	if sessionID != "" {
		a.setSessionActivity(sessionID, activityNone)
	}

	store, turnAgent, update := a.store, a.agent, a.update
	turnModel := a.createTurnModel(model)
	a.syncRetryPolicySnapshot()
	activeEffort := a.thinkingEffortForSession(view.id)
	supportsThinking := model.supportsThinking
	supportsImages := model.supportsImages
	modelPricingSnap := a.resolveComposerModelPricing(model)
	streamOpts := llm.StreamOptions{
		Thinking:         llm.EffectiveThinking(activeEffort, supportsThinking, model.thinkingOptions),
		SupportsThinking: &supportsThinking,
		SupportsImages:   &supportsImages,
		ThinkingOptions:  model.thinkingOptions,
		RetrySource:      a.currentRetryPolicy,
		Route:            model.route,
		MediaDir:         a.mediaDir(),
	}
	wantAutoTitle := wasFirstTurn && a.prefs.autoTitleEnabled() && len([]rune(strings.TrimSpace(text))) > 12
	var titleModel agent.Model
	if wantAutoTitle {
		titleModel = a.createTurnModel(model)
	}
	modelSnap := model
	chosenFullModelID := model.id
	chosenEffortSnap := string(activeEffort)
	newProjectID, newCWD := "", ""
	if sessionID == "" {
		if curProj := a.currentProject(); curProj != nil {
			newProjectID = curProj.ID
			newCWD = curProj.Path
		}
	}
	scopeSnap := a.scopeForSession(sessionID)
	globalPermSnap := a.prefs.permissionMode()
	// curReply 只在 update 回调（主线程）里读写，多步工具调用时随 OnStepStart 切到新一步。
	curReply := reply

	// updateAndNotify 推送到主线程更新状态，并在存在独立会话窗口时同步触发子窗口重绘。
	updateAndNotify := func(fn func()) {
		update(func() {
			fn()
			if len(a.sessionWindows) > 0 {
				a.notifyPopoutWindows()
			}
		})
	}

	a.turnWG.Add(1)
	go func() {
		defer a.turnWG.Done()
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
			a.startAutoTitleAsync(view, turnAgent, titleModel, sessionID, text, modelSnap.providerID, modelSnap.modelID, modelPricingSnap, updateAndNotify)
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
			updateAndNotify(func() { a.enqueueApproval(req, respCh, expiresAt) })
			timer := time.NewTimer(timeout)
			defer timer.Stop()
			select {
			case dec := <-respCh:
				return dec, nil
			case <-timer.C:
				updateAndNotify(func() { a.cancelApproval(req.ID) })
				return agent.DecisionDeny, errors.New(locales.ApprovalTimedOut())
			case <-actx.Done():
				updateAndNotify(func() { a.cancelApproval(req.ID) })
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
			ProviderID:  modelSnap.providerID,
			ModelID:     modelSnap.modelID,
			Pricing:     modelPricingSnap,
		}, agent.TurnCallbacks{
			OnStepStart: func(_ int, replySeq int) {
				updateAndNotify(func() {
					closeThinkingTimer(curReply)
					curReply.done = true
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					curReply.finishedAt = time.Now()
					next := a.newMessage(false, "", time.Now())
					next.seq = replySeq
					next.startedAt = time.Now()
					next.thinkingOpen = false
					next.thinkingPinned = true
					view.messages = append(view.messages, next)
					curReply = next
				})
			},
			OnStepSaved: func(_ int, replySeq int) {
				updateAndNotify(func() {
					if replySeq >= 0 {
						curReply.seq = replySeq
					}
				})
			},
			OnReset: func() {
				updateAndNotify(func() {
					curReply.text = ""
					curReply.thinking = ""
					curReply.toolCalls = nil
					curReply.firstWordAt = time.Time{}
					curReply.thinkingStartedAt = time.Time{}
					curReply.thinkingDurationMs = 0
				})
			},
			OnText: func(delta string) {
				updateAndNotify(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					closeThinkingTimer(curReply)
					nowDelta := time.Now()
					if curReply.firstWordAt.IsZero() {
						curReply.firstWordAt = nowDelta
					}
					curReply.progressAt = nowDelta
					curReply.text += delta
					view.recordUnreadIfAway()
				})
			},
			OnThinking: func(delta string) {
				updateAndNotify(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					nowDelta := time.Now()
					if curReply.thinkingStartedAt.IsZero() {
						curReply.thinkingStartedAt = nowDelta
					}
					curReply.progressAt = nowDelta
					curReply.thinking += delta
				})
			},
			OnToolUseStart: func(id, name string) {
				updateAndNotify(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					closeThinkingTimer(curReply)
					for _, tc := range curReply.toolCalls {
						if tc.id == id {
							return
						}
					}
					curReply.toolCalls = append(curReply.toolCalls, &toolCallEntry{
						id:      id,
						name:    name,
						pending: true,
						done:    false,
					})
				})
			},
			OnToolUseDelta: func(id, partialJSON string) {
				update(func() {
					for _, tc := range curReply.toolCalls {
						if tc.id == id {
							tc.partialInput += partialJSON
							return
						}
					}
				})
			},
			OnToolUse: func(call llm.Content) {
				cCopy := call
				update(func() {
					for _, tc := range curReply.toolCalls {
						if tc.id == cCopy.ID {
							tc.input = cCopy.Input
							tc.partialInput = string(cCopy.Input)
							return
						}
					}
					curReply.toolCalls = append(curReply.toolCalls, &toolCallEntry{
						id:           cCopy.ID,
						name:         cCopy.Name,
						input:        cCopy.Input,
						partialInput: string(cCopy.Input),
						pending:      true,
						done:         false,
					})
				})
			},
			OnToolStart: func(call llm.Content) {
				cCopy := call
				update(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					closeThinkingTimer(curReply)
					started := time.Now()
					for _, tc := range curReply.toolCalls {
						if tc.id == cCopy.ID {
							tc.input = cCopy.Input
							tc.pending = false
							tc.done = false
							if tc.startedAt.IsZero() {
								tc.startedAt = started
							}
							return
						}
					}
					curReply.toolCalls = append(curReply.toolCalls, &toolCallEntry{
						id:        cCopy.ID,
						name:      cCopy.Name,
						input:     cCopy.Input,
						pending:   false,
						done:      false,
						startedAt: started,
					})
					view.recordUnreadIfAway()
				})
			},
			OnToolOutputDelta: func(id, chunk string) {
				updateAndNotify(func() {
					for _, tc := range curReply.toolCalls {
						if tc.id == id {
							if len(tc.liveOutput) < 24*1024 {
								tc.liveOutput += chunk
							}
							return
						}
					}
				})
			},
			OnToolDone: func(call llm.Content, tr llm.Content) {
				cCopy, rCopy := call, tr
				updateAndNotify(func() {
					var target *toolCallEntry
					for _, tc := range curReply.toolCalls {
						if tc.id == cCopy.ID {
							target = tc
							break
						}
					}
					if target == nil {
						target = &toolCallEntry{id: cCopy.ID, name: cCopy.Name, input: cCopy.Input}
						curReply.toolCalls = append(curReply.toolCalls, target)
					}
					target.pending = false
					target.summary = rCopy.Summary
					target.result = rCopy.Result
					target.isError = rCopy.IsError
					target.status = rCopy.Status
					target.durationMs = rCopy.DurationMs
					target.diffPath = rCopy.DiffPath
					target.diffOld = rCopy.DiffOld
					target.diffNew = rCopy.DiffNew
					if rCopy.DiffPath != "" && (rCopy.DiffOld != "" || rCopy.DiffNew != "") {
						target.diffAdded, target.diffRemoved = computeDiffCounts(rCopy.DiffOld, rCopy.DiffNew)
					}
					if len(rCopy.Images) > 0 {
						curReply.toolImages = append(curReply.toolImages, rCopy.Images...)
					}
					target.done = true
					target.finishedAt = time.Now()
					view.lastToolName = cCopy.Name
					view.lastToolSummary = summarizeToolInput(cCopy.Name, cCopy.Input)
					view.lastToolFinishedAt = target.finishedAt
					a.recordTouchedFile(view, scopeSnap.CWD, cCopy.Name, cCopy.Input, rCopy.DiffPath)

					if !rCopy.IsError && (cCopy.Name == "write" || cCopy.Name == "edit" || cCopy.Name == "bash") {
						a.invalidateFileExistCache()
						if scopeSnap.CWD != "" {
							a.refreshGitStatusFor(scopeSnap.CWD, true)
						}
						a.syncOpenPanelsWorkspace(true)
					}
				})
			},
			OnRetry: func(notice llm.RetryNotice) {
				n := notice
				updateAndNotify(func() {
					curReply.retry = &n
					recordRetryWaiting(curReply, n, time.Now())
				})
			},
		})
		updateAndNotify(func() {
			closeThinkingTimer(curReply)
			if user != nil && res.UserSeq >= 0 {
				user.seq = res.UserSeq
			}
			a.finishReply(view, curReply, res, err)
			a.handleTurnProviderFailure(modelSnap.providerID, err)
			a.reloadSessions()
		})
	}()
}
