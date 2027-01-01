// reveal_handoff.go 在前台流式回复尚有可见播尾积压时协调快收尾与插话/排队交接，避免双回复并发打字。
package turnctl

import (
	"context"
	"time"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
)

func (t *Controller) cancelRevealPump(view *state.SessionView) {
	if view == nil {
		return
	}
	if view.RevealPump.CancelTimer != nil {
		view.RevealPump.CancelTimer()
		view.RevealPump.CancelTimer = nil
	}
	view.RevealPump.Pending = false
	view.RevealPump.Reply = nil
	view.RevealPump.Failed = false
	view.RevealPump.Gen++
}

func (t *Controller) flushTrailingReplyReveal(view *state.SessionView) {
	if view == nil {
		return
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		if m.Pace != nil {
			m.FlushReveal()
			m.SyncStream(false)
		}
	}
}

func (t *Controller) hasPendingPostTurnWake(view *state.SessionView) bool {
	a := t.App
	if a == nil || view == nil || view.Id == "" || a.RT == nil {
		return false
	}
	if a.RT.Collab != nil && a.RT.Collab.Hub() != nil && a.RT.Collab.Hub().ReadyCount(view.Id) > 0 && t.WakeCollabSession != nil {
		return true
	}
	return a.RT.Agent != nil && a.RT.Agent.DeliveryBus().PendingBackgroundNoticeCount(view.Id) > 0
}

func (t *Controller) pumpPostTurnWakes(view *state.SessionView) bool {
	a := t.App
	if a == nil || view == nil || view.Id == "" || a.RT == nil {
		return false
	}
	if a.RT.Collab != nil && a.RT.Collab.Hub() != nil && a.RT.Collab.Hub().ReadyCount(view.Id) > 0 && t.WakeCollabSession != nil {
		t.WakeCollabSession(view.Id)
		if view.Cancel != nil {
			return true
		}
	}
	if a.RT.Agent != nil && a.RT.Agent.DeliveryBus().PendingBackgroundNoticeCount(view.Id) > 0 {
		t.OnBackgroundNoticesReady(view.Id)
		if view.Cancel != nil {
			return true
		}
	}
	return false
}

// deferRevealPumpIfNeeded 在前台可见流式回复仍在播尾时启用快收尾并暂缓自动出队；
// 非前台、已播完或已开减少动效时直接返回 false，保持零延迟推进。
func (t *Controller) deferRevealPumpIfNeeded(view *state.SessionView, reply *statetranscript.ChatMessage, failed bool) bool {
	a := t.App
	if a == nil || view == nil || reply == nil || !reply.NeedsRevealHandoff(a.ReduceMotion(), a.HasAtEndTranscript(view)) {
		return false
	}
	reply.ArmFastTailReveal()
	reply.SyncStream(true)
	t.cancelRevealPump(view)
	view.RevealPump.Pending = true
	view.RevealPump.Reply = reply
	view.RevealPump.Failed = failed
	gen := view.RevealPump.Gen
	reply.AddRevealWaiter(func() {
		t.completeRevealPump(view, gen)
	})
	if !view.RevealPump.Pending || view.RevealPump.Gen != gen {
		return true
	}
	// 因为后台兜底定时器运行在非主线程，所以须显式捕获并判空 DispatchFn 再回主线程完成出队。
	var dispatch func(func())
	if a.RT != nil {
		dispatch = a.RT.DispatchFn()
	}
	if dispatch != nil {
		timer := time.AfterFunc(turnhost.RevealHandoffMaxWait, func() {
			dispatch(func() {
				t.completeRevealPump(view, gen)
			})
		})
		view.RevealPump.CancelTimer = func() {
			timer.Stop()
		}
	}
	turnhost.BumpComposerDraftForSession(a, view.Id)
	sig := a.ViewSignal(view.Id, view)
	sig.BumpMessages()
	sig.BumpRunning()
	t.refreshPopoutAndTray()
	return true
}

func (t *Controller) completeRevealPump(view *state.SessionView, gen uint64) {
	a := t.App
	if a == nil || view == nil || !view.RevealPump.Pending || view.RevealPump.Gen != gen {
		return
	}
	reply := view.RevealPump.Reply
	failed := view.RevealPump.Failed
	t.cancelRevealPump(view)
	if view.Disposed || a.SessionList.PendingDeletes[view.Id] {
		return
	}
	orphaned := (view.Id != "" && a.Views[view.Id] != view) || (view.Id == "" && a.DraftView() != view)
	if orphaned || view.Cancel != nil || view.PendingResend != nil || view.PendingSendNow != nil {
		return
	}
	if len(view.Queue) > 0 {
		if _, started := t.PumpIdleQueueHead(view); started {
			return
		}
	}
	if len(view.Queue) == 0 && t.pumpPendingNonHumanSubsessionSteer(view) {
		return
	}
	t.UnsteerSessionQueue(view, true)
	if len(view.Queue) == 0 {
		if t.pumpPostTurnWakes(view) {
			return
		}
		t.ScheduleIdleCompactionForView(view)
		t.ScheduleTitleRefreshForView(view)
	}
	sig := a.ViewSignal(view.Id, view)
	sig.BumpMessages()
	sig.BumpRunning()
	a.SyncAnyRunning()
	// 因为 deferRevealPumpIfNeeded 当初短路跳过了 FinishReply 尾部的轮末收尾，
	// 所以播尾结束且最终未起新轮时必须补齐标题、后台任务探测、未读角标与完成通知。
	t.finalizeCompletedReply(view, reply, failed)
}

// buildSteerRevealConsumer 为 L1 harness 注入步骤边界插话消费钩子：
// 无插话时零开销直返；有插话且上一条回复正在前台逐字播尾时先快收尾播完，再重窥 DeliveryBus 避免发出已撤销项。
func (t *Controller) buildSteerRevealConsumer(
	ctx context.Context,
	snap *turnLaunchSnapshot,
	sessionID string,
	curReply **statetranscript.ChatMessage,
) func() (session.QueueItem, func(), bool) {
	if snap == nil || snap.rt == nil || snap.rt.Agent == nil || sessionID == "" {
		return nil
	}
	bus := snap.rt.Agent.DeliveryBus()
	if bus == nil {
		return nil
	}
	return func() (session.QueueItem, func(), bool) {
		if ctx.Err() != nil {
			return session.QueueItem{}, nil, false
		}
		if _, _, ok := bus.PeekSteered(sessionID); !ok {
			return session.QueueItem{}, nil, false
		}
		_ = turnhost.WaitForStepReplyReveal(ctx, t.App, snap.UpdateAndNotify, snap.view, curReply)
		if ctx.Err() != nil {
			return session.QueueItem{}, nil, false
		}
		return bus.PeekSteered(sessionID)
	}
}
