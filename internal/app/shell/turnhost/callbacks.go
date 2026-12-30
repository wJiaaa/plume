// callbacks.go 组装单轮对话的 Approver 与 TurnCallbacks 回调，将引擎流式/工具/压缩事件回写到主线程 SessionView。
// Package turnhost 承接主应用单轮对话的审批器、回调装配与手动/空闲压缩编排，保持 shell/app_turn.go 精简高内聚。
package turnhost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// CallbackDeps 汇集构建单轮 TurnCallbacks 与 Approver 所需的宿主上下文及回调。
type CallbackDeps struct {
	App                     *state.App
	Host                    *Host
	View                    *state.SessionView
	CurReply                **statetranscript.ChatMessage
	ProviderID              string
	ModelID, ScopeCWD       string
	SessionID               string
	TurnID                  string
	ApprovalTimeout         time.Duration
	Update, UpdateAndNotify func(func())
	NewMessage              func(mine bool, text string, at time.Time) *statetranscript.ChatMessage
	MarkWaitingRetries      func(m *statetranscript.ChatMessage, outcome string)
	RecordRetryWaiting      func(m *statetranscript.ChatMessage, notice llm.RetryNotice, now time.Time)
	RecordTouchedFile       func(view *state.SessionView, cwd, toolName string, input json.RawMessage, diffPath string)
	OnSteeredRemoveItem     func(itemID string)
}

// BuildApprover 构造统一 5 分钟超时的 Approver 回调（超时自动撤卡并返回包装 DeadlineExceeded 的 VerdictDeny）。
// Steward 远端永久授权限制已统一归口 approval.ResolvePermission 的 MaxGrant == GrantOnce，不再在此重复剥离。
func BuildApprover(d CallbackDeps) agent.Approver {
	return func(actx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		if req.SessionID == "" {
			req.SessionID = d.SessionID
		}
		respCh := make(chan agent.ApprovalDecision, 1)
		timeout := d.ApprovalTimeout
		if timeout <= 0 {
			timeout = 5 * time.Minute
		}
		if err := enqueueAfterReplyReveal(actx, d.App, d.UpdateAndNotify, req.SessionID, func() {
			chattools.EnqueueApproval(d.App, req, respCh, time.Now().Add(timeout))
		}); err != nil {
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceUnavailable}, err
		}
		cancelOnUI := func() {
			d.UpdateAndNotify(func() {
				if d.Host != nil && d.Host.CancelApproval != nil {
					d.Host.CancelApproval(req.ID)
					return
				}
				chattools.CancelApproval(d.App, req.ID)
			})
		}

		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case dec := <-respCh:
			return dec, nil
		case <-timer.C:
			cancelOnUI()
			// 包装 context.DeadlineExceeded 以便插件网关识别为 CodeDeadlineExceeded，而非误判为用户主动拒绝。
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceUnavailable}, fmt.Errorf("%s: %w", locales.ApprovalTimedOut(), context.DeadlineExceeded)
		case <-actx.Done():
			cancelOnUI()
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceUnavailable}, actx.Err()
		}
	}
}

// NotifyGrantCommitted 在永久授权（VerdictAllowAlways）原子落盘成功且后置钩子通过后回到主线程，
// 仅对同会话、同插件命名空间、同非空 Subject 且非受保护红线的排队审批卡派发 VerdictRejudge 联审。
func NotifyGrantCommitted(a *state.App, sessionID string, grant agent.AlwaysAllowGrant) {
	sid := strings.TrimSpace(sessionID)
	subj := strings.TrimSpace(grant.Subject)
	if a == nil || a.RT == nil || sid == "" || subj == "" {
		return
	}
	plugin := strings.TrimSpace(grant.Plugin)
	a.RT.PostUI(func() {
		chattools.RejudgeApprovals(a, func(pa *state.PendingApproval) bool {
			if pa == nil || (pa.Kind != "" && pa.Kind != statewf.RequestKindApproval) {
				return false
			}
			if pa.Req.SessionID != sid || strings.TrimSpace(pa.Req.Plugin) != plugin {
				return false
			}
			if strings.TrimSpace(pa.Req.Subject) != subj {
				return false
			}
			return !pa.Req.MustAskHuman && !pa.Req.IsEscalation && !pa.Req.BypassNonExempt
		})
	})
}

// BuildTurnCallbacks 构造单轮推演的流式增量、多步切换、工具起止与重试回调。
func BuildTurnCallbacks(d CallbackDeps) agent.TurnCallbacks {
	var cb agent.TurnCallbacks
	live := &liveTurnBridge{
		host:      d.Host,
		sessionID: strings.TrimSpace(d.SessionID),
		turnID:    strings.TrimSpace(d.TurnID),
	}
	attachStreamCallbacks(&cb, d, live)
	attachToolCallbacks(&cb, d, live)
	attachStatusCallbacks(&cb, d, live)
	return cb
}
func finishCurrentReply(d CallbackDeps, now time.Time) {
	cur := *d.CurReply
	statetranscript.CloseThinkingTimer(cur)
	cur.Done, cur.Retry, cur.FinishedAt = true, nil, now
	d.MarkWaitingRetries(cur, "recovered")
	// 切步或插话真正落入转录流时，兜底刷平尚未播完的残余时间线，杜绝两条助手回复并发打字。
	cur.FlushReveal()
	cur.FinishStreamBuffers()
	cur.SyncStream(false)
}
func recordUnread(d CallbackDeps) {
	if d.App != nil {
		d.App.RecordUnreadIfAwayForSession(d.View)
		return
	}
	d.View.RecordUnreadIfAway()
}

func attachStreamCallbacks(cb *agent.TurnCallbacks, d CallbackDeps, live *liveTurnBridge) {
	cb.OnStepStart = func(step int, replySeq int) {
		live.stepStart(step)
		d.UpdateAndNotify(func() {
			now := time.Now()
			finishCurrentReply(d, now)
			next := d.NewMessage(false, "", now)
			next.Seq = replySeq
			next.ProviderID = d.ProviderID
			next.ModelID = d.ModelID
			next.StartedAt = now
			next.ThinkingOpen, next.ThinkingPinned = false, true
			d.View.Messages = append(d.View.Messages, next)
			*d.CurReply = next
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpMessages()
			sig.BumpRunning()
		})
	}
	cb.OnStepSaved = func(_ int, replySeq int, usage *llm.Usage) {
		if replySeq < 0 && usage == nil {
			return
		}
		var usageCopy *llm.Usage
		if usage != nil {
			u := *usage
			usageCopy = &u
		}
		d.UpdateAndNotify(func() {
			cur := *d.CurReply
			if cur == nil {
				return
			}
			if replySeq >= 0 {
				cur.Seq = replySeq
			}
			if usageCopy != nil {
				u := *usageCopy
				cur.Usage = &u
				cur.OutputTokens = u.Output
			}
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpMessages()
			sig.BumpMeta()
		})
	}
	cb.OnSteered = func(item session.QueueItem, seq int) {
		// 仅人类主动插话（Origin 与 FromPlugin 均为空）才升格为 CauseHuman；父会话 AI 对子会话插话严禁提权。
		if d.App != nil && d.App.RT != nil && d.App.RT.Collab != nil &&
			strings.TrimSpace(item.Origin) == "" && strings.TrimSpace(item.FromPlugin) == "" {
			d.App.RT.Collab.PromoteHumanSteer(d.SessionID)
		}
		copied := item
		done := make(chan struct{})
		d.UpdateAndNotify(func() {
			defer close(done)
			now := time.Now()
			finishCurrentReply(d, now)

			user := d.NewMessage(true, copied.Text, now)
			user.ClientID = copied.ID
			user.DisplayText, user.Seq = copied.DisplayText, seq
			user.Origin, user.FromPlugin = copied.Origin, copied.FromPlugin
			user.Images = append([]llm.Content(nil), copied.Attachments...)
			user.FileRefs = append([]llm.FileAttachment(nil), copied.FileRefs...)
			user.Steered, user.Done, user.SentAt = true, true, now
			if seq < 0 {
				user.PersistError = locales.ChatSteerPersistPendingNote()
			}
			d.View.Messages = append(d.View.Messages, user)
			d.View.RecordEnvProjectionMessage(user)
			if d.App != nil {
				d.App.AnchorTranscriptToSentMessageForSession(d.View, user.Id)
			} else {
				d.View.AnchorSentMessage(user.Id)
			}
			// 气泡已落库并推入转录流后再撤排队条，彻底消除排队条消失的真空闪烁。
			if d.OnSteeredRemoveItem != nil && copied.ID != "" {
				d.OnSteeredRemoveItem(copied.ID)
			}
			BumpComposerDraftForSession(d.App, d.SessionID)
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpMessages()
			sig.BumpQueue()
		})
		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		}
	}
	cb.OnDelivery = func(rec session.Record, seq int) {
		hasPeer := rec.Peer != nil && len(rec.Peer.Letters) > 0
		if rec.Delivery == nil && !hasPeer {
			return
		}
		var metaCopy *session.RecordDeliveryMeta
		if rec.Delivery != nil {
			cp := *rec.Delivery
			cp.Details = append([]byte(nil), rec.Delivery.Details...)
			metaCopy = &cp
		}
		var peerCopy *session.RecordPeerMeta
		if hasPeer {
			peerCopy = &session.RecordPeerMeta{
				Letters: append([]session.RecordPeerLetter(nil), rec.Peer.Letters...),
			}
		}
		text, origin, fromPlugin := rec.Message.Text(), rec.Origin, rec.FromPlugin
		d.UpdateAndNotify(func() {
			now := time.Now()
			if cur := *d.CurReply; cur != nil && !cur.Done {
				statetranscript.CloseThinkingTimer(cur)
				cur.Done, cur.Retry, cur.FinishedAt = true, nil, now
				cur.FinishStreamBuffers()
				cur.SyncStream(false)
			}
			msg := d.NewMessage(true, text, now)
			msg.Seq = seq
			msg.Delivery = metaCopy
			msg.Peer = peerCopy
			msg.Origin = origin
			msg.FromPlugin = fromPlugin
			msg.Done = true
			d.View.Messages = append(d.View.Messages, msg)
			d.View.RecordEnvProjectionMessage(msg)
			d.App.ViewSignal(d.SessionID, d.View).BumpMessages()
		})
	}
	cb.OnReset = func() {
		live.stepReset()
		d.UpdateAndNotify(func() {
			cur := *d.CurReply
			cur.Text, cur.Thinking, cur.ToolCalls = "", "", nil
			cur.ResetStreamBuffers()
			cur.FirstWordAt, cur.ThinkingStartedAt, cur.ThinkingDurationMs = time.Time{}, time.Time{}, 0
			cur.SyncStream(true)
			d.View.RebuildEnvProjection()
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpMessages()
			sig.BumpRunning()
		})
	}
	runUpdate := d.Update
	if runUpdate == nil {
		runUpdate = d.UpdateAndNotify
	}
	// 将热路径共享依赖收敛为单指针，避免每次 OnText/OnThinking 闭包按值拷贝整个 CallbackDeps 结构体。
	streamCtx := &struct {
		deps            CallbackDeps
		lastTextNotify  time.Time
		lastThinkNotify time.Time
	}{deps: d}
	cb.OnText = func(delta string) {
		live.appendTextDelta(delta)
		runUpdate(func() {
			deps := &streamCtx.deps
			cur := *deps.CurReply
			hadRetry, firstWord := cur.Retry != nil || len(cur.Retries) > 0, cur.FirstWordAt.IsZero()
			if cur.Retry != nil {
				live.updateRetry(nil)
			}
			cur.Retry = nil
			deps.MarkWaitingRetries(cur, "recovered")
			statetranscript.CloseThinkingTimer(cur)
			nowDelta := time.Now()
			if firstWord {
				cur.FirstWordAt = nowDelta
			}
			cur.ProgressAt = nowDelta
			cur.AppendText(delta)
			recordUnread(*deps)
			cur.SyncStream(true)
			if hadRetry {
				deps.App.ViewSignal(deps.SessionID, deps.View).BumpRunning()
			}
			notifyStreamDelta(deps.App, deps.SessionID, deps.View, cur, firstWord || hadRetry, nowDelta, &streamCtx.lastTextNotify)
		})
	}
	cb.OnTextReplace = makeTextReplaceCallback(d, live)
	cb.OnThinking = func(delta string) {
		live.recordThinking(delta)
		runUpdate(func() {
			deps := &streamCtx.deps
			cur := *deps.CurReply
			hadRetry, firstThink := cur.Retry != nil || len(cur.Retries) > 0, cur.ThinkingStartedAt.IsZero()
			if cur.Retry != nil {
				live.updateRetry(nil)
			}
			cur.Retry = nil
			deps.MarkWaitingRetries(cur, "recovered")
			nowDelta := time.Now()
			if firstThink {
				cur.ThinkingStartedAt = nowDelta
			}
			cur.ProgressAt = nowDelta
			cur.AppendThinking(delta)
			cur.SyncStream(true)
			if hadRetry {
				deps.App.ViewSignal(deps.SessionID, deps.View).BumpRunning()
			}
			notifyStreamDelta(deps.App, deps.SessionID, deps.View, cur, firstThink || hadRetry, nowDelta, &streamCtx.lastThinkNotify)
		})
	}
}

func attachToolCallbacks(cb *agent.TurnCallbacks, d CallbackDeps, live *liveTurnBridge) {
	cb.OnToolUseStart = func(id, name string) {
		d.UpdateAndNotify(func() {
			cur := *d.CurReply
			if cur.Retry != nil {
				live.updateRetry(nil)
			}
			cur.Retry = nil
			d.MarkWaitingRetries(cur, "recovered")
			statetranscript.CloseThinkingTimer(cur)
			for _, tc := range cur.ToolCalls {
				if tc.Id == id {
					return
				}
			}
			cur.ToolCalls = append(cur.ToolCalls, &statetranscript.ToolCallEntry{Id: id, Name: name, Pending: true})
			live.syncTools(cur.ToolCalls)
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpMessages()
			sig.BumpRunning()
		})
	}
	cb.OnToolUseDelta = func(id, partialJSON string) {
		d.Update(func() {
			now := time.Now()
			for _, tc := range (*d.CurReply).ToolCalls {
				if tc.Id == id {
					pathJustFound := tc.AppendPartialInput(partialJSON)
					notifyToolDelta(d.App, d.SessionID, d.View, tc, pathJustFound, now, &tc.LastDeltaNotifyAt)
					return
				}
			}
		})
	}
	cb.OnToolUse = func(call llm.Content) {
		cCopy := call
		d.Update(func() {
			cur := *d.CurReply
			for _, tc := range cur.ToolCalls {
				if tc.Id == cCopy.ID {
					tc.SetFinalInput(cCopy.Input)
					live.syncTools(cur.ToolCalls)
					tc.BumpDelta()
					d.App.ViewSignal(d.SessionID, d.View).BumpMessages()
					return
				}
			}
			cur.ToolCalls = append(cur.ToolCalls, &statetranscript.ToolCallEntry{Id: cCopy.ID, Name: cCopy.Name, Input: cCopy.Input, Pending: true})
			live.syncTools(cur.ToolCalls)
			d.App.ViewSignal(d.SessionID, d.View).BumpMessages()
		})
	}
	cb.OnToolStart = func(call llm.Content) {
		cCopy := call
		d.Update(func() {
			cur := *d.CurReply
			if cur.Retry != nil {
				live.updateRetry(nil)
			}
			cur.Retry = nil
			d.MarkWaitingRetries(cur, "recovered")
			statetranscript.CloseThinkingTimer(cur)
			dispName, dispInput := cCopy.Name, cCopy.Input
			if strings.TrimSpace(cCopy.ResolvedName) != "" {
				dispName, dispInput = strings.TrimSpace(cCopy.ResolvedName), cCopy.ResolvedInput
			}
			// 在工具开始时即更新当前步（不改写 LastToolFinishedAt），用与转录一致的「动词 + 对象」供 HandedOffStrip 实时展示。
			d.View.LastToolName, d.View.LastToolSummary = dispName, chattools.SummarizeToolInput(dispName, dispInput)
			stepLbl := chattools.FormatToolCallLabel(&statetranscript.ToolCallEntry{Id: cCopy.ID, Name: dispName, Input: dispInput}, true, d.ScopeCWD)
			d.View.ActiveToolStep = strings.TrimSpace(stepLbl.Verb + " " + stepLbl.Subject)
			started := time.Now()
			for _, tc := range cur.ToolCalls {
				if tc.Id == cCopy.ID {
					tc.Input, tc.Pending, tc.Done = cCopy.Input, false, false
					tc.ApplyResolvedIdentity(cCopy.ResolvedName, cCopy.ResolvedInput)
					if tc.StartedAt.IsZero() {
						tc.StartedAt = started
					}
					live.syncTools(cur.ToolCalls)
					tc.BumpDelta()
					sig := d.App.ViewSignal(d.SessionID, d.View)
					sig.BumpMessages()
					sig.BumpRunning()
					return
				}
			}
			entry := &statetranscript.ToolCallEntry{Id: cCopy.ID, Name: cCopy.Name, Input: cCopy.Input, StartedAt: started}
			entry.ApplyResolvedIdentity(cCopy.ResolvedName, cCopy.ResolvedInput)
			cur.ToolCalls = append(cur.ToolCalls, entry)
			live.syncTools(cur.ToolCalls)
			recordUnread(d)
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpMessages()
			sig.BumpRunning()
		})
	}
	cb.OnToolOutputDelta = func(id, chunk string) {
		runUpdate := d.Update
		if runUpdate == nil {
			runUpdate = d.UpdateAndNotify
		}
		runUpdate(func() {
			// AppendLiveOutput 内部维持末尾滑动窗口，长命令不再攒满封顶后丢最新输出。
			if _, tc := sessionops.FindTurnToolCall(d.View, *d.CurReply, id); tc != nil {
				tc.AppendLiveOutput(chunk)
				notifyToolDelta(d.App, d.SessionID, d.View, tc, false, time.Now(), &tc.LastDeltaNotifyAt)
			}
		})
	}
	cb.OnToolCallIDReconcile = func(oldID, newID string) {
		if oldID == "" || newID == "" || oldID == newID {
			return
		}
		runUpdate := d.Update
		if runUpdate == nil {
			runUpdate = d.UpdateAndNotify
		}
		// 留在主线程 FIFO 队列中与 OnToolUseStart/OnToolStart/OnToolDone 严格保序，防止先于入槽调用 ReconcileToolID。
		runUpdate(func() {
			if _, tc := sessionops.FindTurnToolCall(d.View, *d.CurReply, oldID); tc != nil {
				tc.ReconcileID(newID)
			}
			live.reconcileToolID(oldID, newID)
		})
	}
	cb.OnToolDone = func(call, tr llm.Content) {
		cCopy, rCopy := call, tr
		d.UpdateAndNotify(func() {
			applyToolDone(d, cCopy, rCopy)
			live.syncTools((*d.CurReply).ToolCalls)
		})
	}
}

func applyToolDone(d CallbackDeps, call, tr llm.Content) {
	cur := *d.CurReply
	owner, target := sessionops.FindTurnToolCall(d.View, cur, call.ID)
	if target == nil {
		owner, target = cur, &statetranscript.ToolCallEntry{Id: call.ID, Name: call.Name, Input: call.Input}
		cur.ToolCalls = append(cur.ToolCalls, target)
	}
	if len(call.Input) > 0 {
		target.Input = call.Input
	}
	if call.Name != "" {
		target.Name = call.Name
	}
	target.ApplyResolvedIdentity(tr.ResolvedName, tr.ResolvedInput)
	target.Pending = false
	target.Done = true
	target.FinishedAt = time.Now()
	target.Summary = tr.Summary
	target.Result = tr.Result
	target.IsError = tr.IsError
	target.Status = tr.Status
	target.DurationMs = tr.DurationMs
	target.DiffPath = tr.DiffPath
	target.DiffOld = tr.DiffOld
	target.DiffNew = tr.DiffNew
	target.Changes = tr.Changes
	target.Details = tr.Details
	target.AnsweredBy = tr.AnsweredBy
	if tr.Changes != nil {
		d.App.AgentRuntime.Workflow.EnsureInit()
		d.App.AgentRuntime.Workflow.Delivery.Bump()
	}
	if !tr.IsError && d.App != nil && (call.Name == "todo_write" || call.Name == "submit_plan") {
		d.App.AgentRuntime.Workflow.EnsureInit()
		d.App.AgentRuntime.Workflow.Plans.SyncFromToolDone(d.SessionID, d.ModelID, call.Name, tr.Details, call.Input)
	}
	if !tr.IsError && target.Name == "submit_plan" && len(target.Details) > 0 {
		d.View.RecordEnvProjectionApprovedPlan(target)
	}
	if tr.DiffPath != "" && (tr.DiffOld != "" || tr.DiffNew != "") {
		target.DiffAdded, target.DiffRemoved = chattools.ComputeDiffCounts(tr.DiffOld, tr.DiffNew)
	}
	if len(tr.Images) > 0 && owner != nil {
		owner.ToolImages = append(owner.ToolImages, tr.Images...)
		d.View.RecordEnvProjectionToolImages(tr.Images)
	}
	d.View.LastToolName = target.Name
	d.View.LastToolSummary = chattools.SummarizeToolInput(target.Name, target.Input)
	d.View.LastToolFinishedAt = target.FinishedAt
	d.RecordTouchedFile(d.View, d.ScopeCWD, target.Name, target.Input, tr.DiffPath)
	if !tr.IsError && (call.Name == "write" || call.Name == "edit" || call.Name == "bash" || tr.DiffPath != "" || (tr.Changes != nil && len(tr.Changes.IDs) > 0)) {
		touchedPath := tr.DiffPath
		if touchedPath == "" && (call.Name == "write" || call.Name == "edit") {
			touchedPath = chattools.ExtractToolJSONString(call.Input, "path")
		}
		persistSessionChatWorkspaceOnTouch(d.App, d.SessionID, d.ScopeCWD)
		RefreshWorkspaceAfterDiskChange(d.App, d.Host, d.ScopeCWD, touchedPath)
	}
	target.BumpDelta()
	sig := d.App.ViewSignal(d.SessionID, d.View)
	sig.BumpMessages()
	sig.BumpRunning()
	if !tr.IsError && (call.Name == "todo_write" || call.Name == "submit_plan") {
		sig.BumpTodo()
	}
}

func attachStatusCallbacks(cb *agent.TurnCallbacks, d CallbackDeps, live *liveTurnBridge) {
	cb.OnRetry = func(notice llm.RetryNotice) {
		n := notice
		d.UpdateAndNotify(func() {
			cur := *d.CurReply
			cur.Retry = &n
			live.updateRetry(&n)
			d.RecordRetryWaiting(cur, n, time.Now())
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpMessages()
			sig.BumpRunning()
		})
	}
	cb.OnCompaction = func(run session.CompactionRun) {
		r := run
		d.UpdateAndNotify(func() {
			upsertCompactionRun(d.View, r)
			BumpComposerDraftForSession(d.App, d.SessionID)
			d.App.ViewSignal(d.SessionID, d.View).BumpMessages()
		})
	}
	cb.OnCompactionProgress = func(ev agent.CompactionProgress) {
		e := ev
		live.setCompacting(e.Stage)
		d.UpdateAndNotify(func() {
			if d.Host != nil && d.Host.ApplyCompactionProgress != nil {
				d.Host.ApplyCompactionProgress(d.View, string(e.Stage), e.Manual, e.Via, e.Reason, e.Attempt, e.Error, e.BeforeMsgs, e.AfterMsgs, e.Run)
			}
			BumpComposerDraftForSession(d.App, d.SessionID)
			sig := d.App.ViewSignal(d.SessionID, d.View)
			sig.BumpRunning()
			sig.BumpMessages()
		})
	}
	cb.OnContextEstimate = func(est session.ContextEstimate) {
		cp := est
		d.UpdateAndNotify(func() {
			d.View.ContextEstimate = &cp
			BumpComposerDraftForSession(d.App, d.SessionID)
			d.App.ViewSignal(d.SessionID, d.View).BumpMeta()
		})
	}
	cb.OnWarning = func(msg string) {
		if text := strings.TrimSpace(msg); text != "" && d.App != nil {
			d.UpdateAndNotify(func() { pushEngineWarningToast(d.App, d.SessionID, text) })
		}
	}
}
func upsertCompactionRun(view *state.SessionView, run session.CompactionRun) {
	if view == nil || run.ID == "" {
		return
	}
	for i := range view.CompactionRuns {
		if view.CompactionRuns[i].ID == run.ID {
			view.CompactionRuns[i] = run
			view.SyncEnvCompactionCount()
			return
		}
	}
	view.CompactionRuns = append(view.CompactionRuns, run)
	view.SyncEnvCompactionCount()
}

func makeTextReplaceCallback(d CallbackDeps, live *liveTurnBridge) func(string) {
	return func(text string) {
		live.replaceText(text)
		d.UpdateAndNotify(func() {
			cur := *d.CurReply
			cur.Text = text
			cur.ToolCalls = nil
			cur.ResetStreamBuffers()
			cur.SyncStream(true)
			d.View.RebuildEnvProjection()
			d.App.ViewSignal(d.SessionID, d.View).BumpMessages()
		})
	}
}
