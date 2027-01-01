// turn_lifecycle.go 负责首轮自动标题、流式请求参数、回复收尾（续队/插发/重发/通知）与停止生成。
package turnctl

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// buildTurnStreamOptionsOnUI 在主线程按模型能力与会话偏好构造单轮流式请求参数，避免向不支持的模型透传 service_tier。
func (t *Controller) buildTurnStreamOptionsOnUI(
	model pane.ComposerModel,
	activeEffort llm.ThinkingEffort,
	activeTier llm.ServiceTier,
) llm.StreamOptions {
	a, rt := t.App, t.App.RT
	supportsThinking, supportsImages := model.SupportsThinking, model.SupportsImages
	return llm.StreamOptions{
		Thinking:         llm.EffectiveThinking(activeEffort, supportsThinking, model.ThinkingOptions),
		ServiceTier:      llm.EffectiveServiceTier(activeTier, model.SupportsFastMode),
		SupportsThinking: &supportsThinking,
		SupportsImages:   &supportsImages,
		ThinkingOptions:  model.ThinkingOptions,
		RetrySource:      rt.RetryPolicy,
		Route:            model.Route,
		MediaDir:         deskmedia.MediaDir(a),
	}
}

// StartAutoTitleAsync 启动首轮后台智能标题生成：正常首轮结束不取消它，但删除/弃置会话或退出应用时立即取消。
func (t *Controller) StartAutoTitleAsync(
	view *state.SessionView,
	turnAgent *agent.Kernel,
	titleModel agent.Model,
	sid, firstText, providerID, modelID string,
	pricing *llm.ModelPricing,
	updateAndNotify func(func()),
) {
	a := t.App
	parentCtx := a.RT.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	titleCtx, titleCancel := context.WithTimeout(parentCtx, 20*time.Second)
	var gen atomic.Uint64
	updateAndNotify(func() {
		if view.Disposed || (view.Id != "" && a.Views[view.Id] != view) {
			titleCancel()
			return
		}
		gen.Store(t.installTitleCancelOnUI(view, sid, titleCancel))
	})
	if !a.RT.TrySpawn(func() {
		defer titleCancel()
		defer func() {
			updateAndNotify(func() {
				if g := gen.Load(); g != 0 {
					t.clearTitleCancelOnUI(view, sid, g)
				}
			})
		}()
		if titleCtx.Err() != nil {
			return
		}
		updated, ok, err := generateAutoTitle(titleCtx, a.RT.Data.Store, turnAgent, titleModel, sid, firstText, providerID, modelID, pricing)
		if err != nil && titleCtx.Err() == nil {
			log.Printf("plume: auto-title generation failed for session %q: %v", sid, err)
		}
		updateAndNotify(func() {
			if err == nil && ok && !view.Disposed && a.Views[sid] == view {
				sidebarsess.ApplyAutoTitle(a, updated)
				a.SidebarSignals().BumpSessions()
				a.PanelSignals().BumpTabMeta()
				a.ViewSignal(sid, view).BumpMeta()
			}
		})
	}) {
		titleCancel()
		updateAndNotify(func() {
			if g := gen.Load(); g != 0 {
				t.clearTitleCancelOnUI(view, sid, g)
			}
		})
	}
}

// ActiveTurnID 返回指定会话当前正在执行的真实 turnId（并发安全，零锁）。
func (t *Controller) ActiveTurnID(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if t == nil || sid == "" {
		return ""
	}
	if v, ok := t.activeTurnIDs.Load(sid); ok {
		s, _ := v.(string)
		return s
	}
	return ""
}

// HasLiveTurn 须在 UI 主线程调用：报告目标会话是否正处于真实后台轮次执行中，
// 仅当视图持有活跃 Cancel、已登记 activeTurnID 且存在 OnTurnFinished 收口回调时返回 true，
// 用于区分「等待 HandleTurnFinished 落终态的真运行子会话」与「无后台协程的孤儿/测试桩视图」。
func (t *Controller) HasLiveTurn(sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if t == nil || t.App == nil || sid == "" || t.OnTurnFinished == nil {
		return false
	}
	v := t.App.Views[sid]
	return v != nil && !v.Disposed && v.Cancel != nil && t.ActiveTurnID(sid) != ""
}

func (t *Controller) nextTurnID(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "draft"
	}
	return fmt.Sprintf("turn-%s-%d-%d", sid, time.Now().UnixNano(), t.turnSeq.Add(1))
}

func (t *Controller) setActiveTurnID(sessionID, turnID string) {
	sid, tid := strings.TrimSpace(sessionID), strings.TrimSpace(turnID)
	if t != nil && sid != "" && tid != "" {
		t.activeTurnIDs.Store(sid, tid)
	}
}

func (t *Controller) refreshPopoutAndTray() {
	if t != nil && t.App != nil && t.App.Host.NotifyPopoutWindows != nil {
		t.App.NotifyPopoutWindows()
		return
	}
	deskwin.NotifyPopoutWindows(t.App)
}

// FinishReply 完成单轮回复主线程收尾，按优先级驱动模型重发、立即插发、顺序出队、空闲压缩与完成通知。
func (t *Controller) FinishReply(view *state.SessionView, reply *statetranscript.ChatMessage, res agent.TurnResult, err error) {
	a := t.App
	if view != nil && view.CloseStreamCoalescer != nil {
		closeFn := view.CloseStreamCoalescer
		view.CloseStreamCoalescer = nil
		view.SyncStreamVisibility = nil
		closeFn()
	}
	stored := res.Reply
	if res.ReplySeq >= 0 {
		reply.Seq = res.ReplySeq
	}
	if res.InteractionCard != nil {
		cp := *res.InteractionCard
		cp.Options = append([]session.RecordChoiceOption(nil), res.InteractionCard.Options...)
		reply.InteractionCard = &cp
	}
	syncStalledReplyMessage(reply, res)
	reply.Done = true
	reply.FinishStreamBuffers()
	reply.SyncStream(true)
	reply.Retry = nil
	if stored.FinishedAt > 0 {
		reply.FinishedAt = time.UnixMilli(stored.FinishedAt)
	} else {
		reply.FinishedAt = time.Now()
	}
	reply.Stopped = stored.StopReason == llm.StopAborted || res.Stop.Reason == session.StopReasonAborted
	if res.Stop.Reason != "" && res.Stop.Reason != session.StopReasonDone {
		cp := res.Stop
		view.LastStop = &cp
	} else if err != nil {
		view.LastStop = &session.TurnStop{Reason: session.StopReasonError, Error: err.Error()}
	} else if reply.Stopped {
		view.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
	} else {
		view.LastStop = nil
	}
	if err != nil {
		reply.Failed = err.Error()
		reply.FailedHint = sessionops.ClassifyFailureHint(reply.Failed)
		sessionops.MarkWaitingRetries(reply, "gave_up")
	} else if reply.Stopped {
		sessionops.MarkWaitingRetries(reply, "stopped")
	} else {
		sessionops.MarkWaitingRetries(reply, "recovered")
	}
	if strings.TrimSpace(stored.Provider) != "" {
		reply.ProviderID = stored.Provider
	}
	if strings.TrimSpace(stored.Model) != "" {
		reply.ModelID = stored.Model
	}
	if stored.Usage != nil {
		u := *stored.Usage
		reply.Usage = &u
		reply.OutputTokens = stored.Usage.Output
	}
	if stored.FileChanges != nil {
		fc := *stored.FileChanges
		reply.FileChanges = &fc
		a.AgentRuntime.Workflow.EnsureInit()
		a.AgentRuntime.Workflow.Delivery.Bump()
		if len(fc.IDs) > 0 && view.Id != "" {
			turnhost.RefreshWorkspaceAfterDiskChange(a, t.TurnHost, a.SessionCWD(view.Id), "")
		}
	}
	if reply.Thinking != "" {
		reply.ThinkingOpen = false
	}
	if view.Cancel != nil {
		view.Cancel()
		view.Cancel = nil
	}
	view.ActiveToolStep = ""
	view.LastToolName = ""
	view.LastToolSummary = ""
	a.SyncKeepAwake()
	a.SyncAnyRunning()
	viewSig := a.ViewSignal(view.Id, view)
	viewSig.BumpRunning()
	viewSig.BumpMessages()
	if view.Id != "" {
		outcome := "completed"
		switch {
		case reply.Stopped || res.Stop.Reason == session.StopReasonAborted:
			outcome = "cancelled"
		case err != nil || stored.StopReason == llm.StopError || res.Stop.Reason == session.StopReasonError:
			outcome = "failed"
		case res.Stop.Reason == session.StopReasonMaxTurns:
			outcome = "max_turns"
		case res.Stop.Reason == session.StopReasonStalled:
			outcome = "stalled"
		case res.Stop.Reason == session.StopReasonInterrupted:
			outcome = "interrupted"
		}
		if t.OnTurnFinished != nil {
			t.OnTurnFinished(view.Id, outcome)
		}
		t.activeTurnIDs.Delete(strings.TrimSpace(view.Id))
	}

	// 停轮与删库并行。提交前保留待发项，删除失败时由原视图继续持有。
	if a.SessionList.PendingDeletes[view.Id] {
		t.cancelRevealPump(view)
		return
	}
	orphaned := view.Disposed ||
		(view.Id != "" && a.Views[view.Id] != view) ||
		(view.Id == "" && a.DraftView() != view)
	if orphaned {
		t.cancelRevealPump(view)
		view.PendingResend = nil
		view.PendingSendNow = nil
		view.Queue = nil
		view.QueueOpGen++
		viewSig.BumpQueue()
		t.refreshPopoutAndTray()
		return
	}

	if view.PendingResend != nil {
		t.cancelRevealPump(view)
		if view.PendingSendNow != nil {
			pending := view.PendingSendNow
			view.PendingSendNow = nil
			t.PrependToQueue(view, *pending)
		}
		t.UnsteerSessionQueue(view, false)
		req := view.PendingResend
		view.PendingResend = nil
		t.ExecuteModelResend(view, req)
		return
	}

	failed := err != nil || stored.StopReason == llm.StopError
	if view.PendingSendNow != nil {
		t.cancelRevealPump(view)
		next := view.PendingSendNow
		view.PendingSendNow = nil
		t.UnsteerSessionQueue(view, false)
		if model, ok := a.ModelForSession(view.Id); ok {
			meta, cause := queuedTurnMeta(*next)
			meta.interruptedPrev = true
			if t.startTurnCore(view, next.Text, next.Attachments, false, model, cause, next.Delivery, meta, next.FileRefs...) && view.Cancel != nil {
				return
			}
		}
		// 因为旧轮已结束，拒启退回的 PendingSendNow 项应作为普通队首保留在首位，避免后续降级逻辑误挪至队尾。
		next.Steered = false
		t.PrependToQueue(view, *next)
	} else if !reply.Stopped && err == nil && len(view.Queue) > 0 {
		if t.deferRevealPumpIfNeeded(view, reply, failed) {
			return
		}
		if _, started := t.PumpIdleQueueHead(view); started {
			return
		}
	}
	if !reply.Stopped && err == nil && len(view.Queue) == 0 && t.pumpPendingNonHumanSubsessionSteer(view) {
		return
	}
	t.UnsteerSessionQueue(view, !reply.Stopped && err == nil)
	if !reply.Stopped && err == nil && len(view.Queue) == 0 {
		if t.hasPendingPostTurnWake(view) && t.deferRevealPumpIfNeeded(view, reply, failed) {
			return
		}
		if t.pumpPostTurnWakes(view) {
			return
		}
		t.ScheduleIdleCompactionForView(view)
		t.ScheduleTitleRefreshForView(view)
	}
	t.finalizeCompletedReply(view, reply, failed)
}

// finalizeCompletedReply 统一执行回合真正收束（不再自动起新轮）后的后台任务探测、摘要预热、未读角标、桌面通知与提示音。
func (t *Controller) finalizeCompletedReply(view *state.SessionView, reply *statetranscript.ChatMessage, failed bool) {
	a := t.App
	if a == nil || view == nil {
		return
	}
	pendingBg := view.Id != "" && a.RT != nil && a.RT.Ext != nil && a.RT.Ext.BgJobs != nil && a.RT.Ext.BgJobs.PendingCount(view.Id) > 0
	if pendingBg {
		bgJobs, sid, lifeCtx := a.RT.Ext.BgJobs, view.Id, a.RT.LifeCtx
		a.RT.Spawn(func() {
			bgJobs.ProbeStanding(lifeCtx, sid)
		})
	} else {
		t.prewarmDeliverySummary(view)
	}

	if view.Id != "" && (reply == nil || !reply.Stopped) {
		sessionID := view.Id
		// 停下来是在等用户选要不要另开会话，提问时已经提醒过，这里不再报一次「完成」。
		awaitingChoice := !failed && turnEndedWithOpenOffer(view, a.AgentRuntime.Approvals())
		summary, found := a.FindSession(sessionID)
		hiddenSub := found && sessionops.IsHiddenSubsession(summary)
		if !hiddenSub && !awaitingChoice && !deskwin.IsSessionVisible(a, sessionID) {
			title := t.Sessions.SessionTitleByID(sessionID)
			activity := statenav.ActivityDone
			toastTitle := locales.AppSessionDoneToast(title)
			toastType := "success"
			if failed {
				activity = statenav.ActivityFailed
				toastTitle = locales.AppSessionFailedToast(title)
				toastType = "error"
			}
			sidebarsess.SetSessionActivity(a, sessionID, activity)
			a.PushToast(ui.Toast{
				ID:       "session-done-" + sessionID,
				Title:    toastTitle,
				Type:     toastType,
				Action:   locales.AppToastJump(),
				OnAction: func() { t.Sessions.OpenSession(sessionID) },
			})
		} else if !hiddenSub {
			sidebarsess.SetSessionActivity(a, sessionID, statenav.ActivityNone)
		}
		// 若本轮正常收束但仍有会触发跟进轮的活跃后台任务在运行，暂扣「回复已完成」桌面通知，待后台任务最终收尾再通知。
		if !failed && pendingBg {
			a.MarkPendingDoneNotify(sessionID)
		} else {
			a.ClearPendingDoneNotify(sessionID)
			if target, ok := sessionops.ResolveDesktopNotifyTarget(a, sessionID); ok && !awaitingChoice {
				if a.Prefs.NotificationsEnabled() && a.Host.NotifyDesktop != nil {
					body := locales.AppNotifyReplyDone()
					if failed {
						body = locales.NotifyStatusFailed()
					}
					a.Host.NotifyDesktop(target.ID, t.Sessions.SessionTitleByID(target.ID), body)
				}
				a.PlayAlertSound(state.AlertSoundDone)
			}
		}
	}
	a.SidebarSignals().BumpSessions()
	turnhost.BumpComposerDraftForSession(a, view.Id)
	a.ViewSignal(view.Id, view).BumpMeta()
	t.refreshPopoutAndTray()
}

// prewarmDeliverySummary 在回合结算后于后台协程预热末轮文件交付摘要，
// 避免后台跑完的会话首次切入时因缓存未命中导致首帧缺席与列表上顶动画。
func (t *Controller) prewarmDeliverySummary(view *state.SessionView) {
	a := t.App
	if a == nil || view == nil || view.Id == "" || view.Cancel != nil || a.RT == nil || !a.RT.HasDispatch() {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	mgr := a.AgentRuntime.Workflow.FileChanges
	if mgr == nil && a.RT.Data != nil {
		mgr = a.RT.Data.FileChanges
	}
	if mgr == nil {
		return
	}
	refs := sessionops.LastSettledDeliveryRefsFromMessages(view.Messages)
	if len(refs) == 0 {
		return
	}
	sid := view.Id
	cwd := a.SessionCWD(sid)
	rev := a.AgentRuntime.Workflow.Delivery.Revision
	contentKey, sig := statewf.DeliverySignature(sid, cwd, rev, refs)
	if contentKey == "" || a.AgentRuntime.Workflow.Delivery.HasFreshPrewarmed(contentKey, sig) {
		return
	}
	refsCopy := append([]*llm.FileChangeRef(nil), refs...)
	rt := a.RT
	rt.Spawn(func() {
		collected := mgr.CollectTurnSummary(sid, cwd, refsCopy)
		rt.Dispatch(func() {
			if view.Disposed || a.Views[sid] != view || a.SessionList.PendingDeletes[sid] {
				return
			}
			a.AgentRuntime.Workflow.EnsureInit()
			a.AgentRuntime.Workflow.Delivery.StorePrewarmed(sid, contentKey, sig, collected)
		})
	})
}

// StopCurrent 停止当前活跃会话的流式生成。
func (t *Controller) StopCurrent() {
	t.StopSession(t.App.CurrentID)
}

// StopSession 停止指定会话的流式生成、取消播尾出队等待、洗白未消费插话项并取消待唤醒项。
func (t *Controller) StopSession(sessionID string) {
	a := t.App
	view := sessionops.ResolveSessionView(a, sessionID)
	if view == nil || (view.Cancel == nil && !view.RevealPump.Pending) {
		return
	}
	t.cancelRevealPump(view)
	view.PendingSendNow = nil
	view.PendingResend = nil
	t.UnsteerSessionQueue(view, false)
	if a.RT != nil && a.RT.Agent != nil && view.Id != "" {
		a.RT.Agent.DeliveryBus().ClearBackgroundNotices(view.Id)
	}
	if view.Cancel != nil {
		view.Cancel()
	}
	if canceled := turnhost.StopSessionRuntime(a, view.Id); canceled > 0 {
		turnhost.NotifyStoppedWithWakeups(a, canceled)
	}
	if t.OnSessionStopped != nil && view.Id != "" {
		t.OnSessionStopped(view.Id)
	}
	a.SidebarSignals().BumpSessions()
	turnhost.BumpComposerDraftForSession(a, view.Id)
	sig := a.ViewSignal(view.Id, view)
	sig.BumpRunning()
	sig.BumpMessages()
	sig.BumpQueue()
	a.SyncAnyRunning()
	t.refreshPopoutAndTray()
}

// turnEndedWithOpenOffer 报告刚结束的这一轮是否提出了还没答复的另开会话询问；更早的轮次问的不算。
func turnEndedWithOpenOffer(view *state.SessionView, approvals []*state.PendingApproval) bool {
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			return false
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && slices.ContainsFunc(approvals, func(pa *state.PendingApproval) bool {
				return pa != nil && !pa.BlocksTurn() && pa.Req.CallID != "" && pa.Req.CallID == tc.Id
			}) {
				return true
			}
		}
	}
	return false
}

func syncStalledReplyMessage(reply *statetranscript.ChatMessage, res agent.TurnResult) {
	if res.Stop.Reason != session.StopReasonStalled {
		return
	}
	if storedText := res.Reply.Text(); reply.Text != storedText {
		reply.Text = storedText
		reply.ResetStreamBuffers()
	}
	if len(res.Reply.ToolUses()) == 0 && len(reply.ToolCalls) > 0 {
		reply.ToolCalls = nil
	}
}
