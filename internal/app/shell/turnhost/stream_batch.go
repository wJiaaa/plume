// stream_batch.go 将 L1 的 agent.StreamDeltaCoalescer 适配到单轮 UI 回调，实现可见会话 32ms 合批与后台零唤醒。
package turnhost

import (
	"time"

	"plume/internal/app/shell/turnhost/sessionops"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/agent"
)

// DefaultStreamCoalesceInterval 是可见会话流式增量的默认合批窗口（约 30Hz，首字 0ms 直通）。
const DefaultStreamCoalesceInterval = 32 * time.Millisecond

type turnStreamAdapter struct {
	deps            CallbackDeps
	live            *liveTurnBridge
	runUpdate       func(func())
	coalescer       *agent.StreamDeltaCoalescer
	lastTextNotify  time.Time
	lastThinkNotify time.Time
}

func newTurnStreamAdapter(d CallbackDeps, live *liveTurnBridge) *turnStreamAdapter {
	runUpdate := d.Update
	if runUpdate == nil {
		runUpdate = d.UpdateAndNotify
	}
	ad := &turnStreamAdapter{
		deps:      d,
		live:      live,
		runUpdate: runUpdate,
	}
	if d.CoalesceInterval > 0 && runUpdate != nil {
		ad.coalescer = agent.NewStreamDeltaCoalescer(d.CoalesceInterval, d.InitialVisible, func(batch agent.StreamDeltaBatch, done func() agent.StreamDeltaBatch) {
			ad.runUpdate(func() {
				defer ad.finishInFlightOnUI(done)
				ad.applyBatchOnUI(batch)
				// 若会话在途切到后台而外部未同步，在最后一次已入队冲刷后自愈停用定时器。
				if !isTurnSessionVisible(ad.deps.App, ad.deps.SessionID, ad.deps.View) {
					_ = ad.coalescer.SyncVisible(false)
				}
			})
		})
		if d.View != nil {
			runUpdate(ad.bindToViewOnUI)
		}
	}
	return ad
}

func (ad *turnStreamAdapter) bindToViewOnUI() {
	if ad.deps.View == nil || ad.coalescer == nil || ad.coalescer.Closed() {
		return
	}
	ad.deps.View.SyncStreamVisibility = ad.syncVisibilityOnUI
	ad.deps.View.CloseStreamCoalescer = ad.closeAndFlushOnUI
	ad.syncVisibilityOnUI()
}

func (ad *turnStreamAdapter) syncVisibilityOnUI() {
	if ad.coalescer == nil {
		return
	}
	visible := isTurnSessionVisible(ad.deps.App, ad.deps.SessionID, ad.deps.View)
	if batch := ad.coalescer.SyncVisible(visible); !batch.Empty() {
		ad.applyBatchOnUI(batch)
	}
}

func (ad *turnStreamAdapter) finishInFlightOnUI(done func() agent.StreamDeltaBatch) {
	if done == nil {
		return
	}
	if extra := done(); !extra.Empty() {
		ad.applyBatchOnUI(extra)
	}
}

func (ad *turnStreamAdapter) closeAndFlushOnUI() {
	if ad.coalescer == nil {
		return
	}
	if batch := ad.coalescer.Close(); !batch.Empty() {
		ad.applyBatchOnUI(batch)
	}
}

func (ad *turnStreamAdapter) pushText(delta string) {
	ad.live.appendTextDelta(delta)
	if ad.coalescer != nil {
		ad.coalescer.PushText(delta)
		return
	}
	ad.runUpdate(func() { ad.applyTextDeltaOnUI(delta) })
}

func (ad *turnStreamAdapter) pushThinking(delta string) {
	ad.live.recordThinking(delta)
	if ad.coalescer != nil {
		ad.coalescer.PushThinking(delta)
		return
	}
	ad.runUpdate(func() { ad.applyThinkingDeltaOnUI(delta) })
}

func (ad *turnStreamAdapter) pushToolJSON(id, partialJSON string) {
	if ad.coalescer != nil {
		ad.coalescer.PushToolJSON(id, partialJSON)
		return
	}
	ad.runUpdate(func() { ad.applyToolJSONDeltaOnUI(id, partialJSON) })
}

func (ad *turnStreamAdapter) pushToolOutput(id, chunk string) {
	if ad.coalescer != nil {
		ad.coalescer.PushToolOutput(id, chunk)
		return
	}
	ad.runUpdate(func() { ad.applyToolOutputDeltaOnUI(id, chunk) })
}

func (ad *turnStreamAdapter) dispatchWithPending(dispatch func(func()), resetFirstFlags bool, onUI func()) {
	if dispatch == nil {
		dispatch = ad.runUpdate
	}
	if ad.coalescer == nil {
		dispatch(onUI)
		return
	}
	ad.coalescer.DispatchWithPending(dispatch, resetFirstFlags, func(batch agent.StreamDeltaBatch, done func() agent.StreamDeltaBatch) {
		defer ad.finishInFlightOnUI(done)
		ad.applyBatchOnUI(batch)
		onUI()
	})
}

func (ad *turnStreamAdapter) dispatchDiscarding(dispatch func(func()), keepThinking bool, onUI func()) {
	if dispatch == nil {
		dispatch = ad.runUpdate
	}
	if ad.coalescer == nil {
		dispatch(onUI)
		return
	}
	ad.coalescer.DispatchDiscarding(dispatch, keepThinking, func(batch agent.StreamDeltaBatch, done func() agent.StreamDeltaBatch) {
		defer ad.finishInFlightOnUI(done)
		ad.applyBatchOnUI(batch)
		onUI()
	})
}

func (ad *turnStreamAdapter) finishStream(enqueue func(applyTailOnUI func())) {
	if enqueue == nil {
		return
	}
	if ad.coalescer == nil {
		enqueue(func() {})
		return
	}
	ad.coalescer.CloseAndEnqueue(func(batch agent.StreamDeltaBatch, done func() agent.StreamDeltaBatch) {
		enqueue(func() {
			defer ad.finishInFlightOnUI(done)
			if !batch.Empty() {
				ad.applyBatchOnUI(batch)
			}
			if ad.deps.View != nil {
				ad.deps.View.CloseStreamCoalescer = nil
				ad.deps.View.SyncStreamVisibility = nil
			}
		})
	})
}

func (ad *turnStreamAdapter) applyBatchOnUI(batch agent.StreamDeltaBatch) {
	if batch.Thinking != "" {
		ad.applyThinkingDeltaOnUI(batch.Thinking)
	}
	if batch.Text != "" {
		ad.applyTextDeltaOnUI(batch.Text)
	}
	for _, td := range batch.ToolJSON {
		ad.applyToolJSONDeltaOnUI(td.ID, td.Chunk)
	}
	for _, td := range batch.ToolOutput {
		ad.applyToolOutputDeltaOnUI(td.ID, td.Chunk)
	}
}

func (ad *turnStreamAdapter) applyTextDeltaOnUI(delta string) {
	deps := &ad.deps
	cur := *deps.CurReply
	if cur == nil {
		return
	}
	hadRetry, firstWord := cur.Retry != nil || len(cur.Retries) > 0, cur.FirstWordAt.IsZero()
	if cur.Retry != nil {
		ad.live.updateRetry(nil)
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
	notifyStreamDelta(deps.App, deps.SessionID, deps.View, cur, firstWord || hadRetry, nowDelta, &ad.lastTextNotify)
}

func (ad *turnStreamAdapter) applyThinkingDeltaOnUI(delta string) {
	deps := &ad.deps
	cur := *deps.CurReply
	if cur == nil {
		return
	}
	hadRetry, firstThink := cur.Retry != nil || len(cur.Retries) > 0, cur.ThinkingStartedAt.IsZero()
	if cur.Retry != nil {
		ad.live.updateRetry(nil)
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
	notifyStreamDelta(deps.App, deps.SessionID, deps.View, cur, firstThink || hadRetry, nowDelta, &ad.lastThinkNotify)
}

func (ad *turnStreamAdapter) applyToolJSONDeltaOnUI(id, partialJSON string) {
	deps := &ad.deps
	cur := *deps.CurReply
	if cur == nil {
		return
	}
	now := time.Now()
	for _, tc := range cur.ToolCalls {
		if tc.Id == id {
			pathJustFound := tc.AppendPartialInput(partialJSON)
			notifyToolDelta(deps.App, deps.SessionID, deps.View, tc, pathJustFound, now, &tc.LastDeltaNotifyAt)
			return
		}
	}
}

func (ad *turnStreamAdapter) applyToolOutputDeltaOnUI(id, chunk string) {
	deps := &ad.deps
	// AppendLiveOutput 内部维持末尾滑动窗口，长命令不再攒满封顶后丢最新输出。
	if _, tc := sessionops.FindTurnToolCall(deps.View, *deps.CurReply, id); tc != nil {
		tc.AppendLiveOutput(chunk)
		notifyToolDelta(deps.App, deps.SessionID, deps.View, tc, false, time.Now(), &tc.LastDeltaNotifyAt)
	}
}
