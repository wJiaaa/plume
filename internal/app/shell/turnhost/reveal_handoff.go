// reveal_handoff.go 统一协调交互卡入队与步骤插话前的前台流式回复快收尾等待。
package turnhost

import (
	"context"
	"strings"
	"sync"
	"time"

	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
)

// RevealHandoffMaxWait 限制前台流式回复播尾交接的兜底上限（覆盖快收尾 420ms 与末字显影 400ms），
// 避免窗口最小化或帧循环暂停时无限挂起队列推进与交互卡弹出（测试可覆写）。
var RevealHandoffMaxWait = 1600 * time.Millisecond

// WaitForTrailingReplyReveal 在后台协程等待目标会话最新助手回复完成前台快收尾播完。
func WaitForTrailingReplyReveal(ctx context.Context, a *state.App, dispatch func(func()), sessionID string) error {
	return runReplyRevealHandoff(ctx, a, dispatch, func() (*state.SessionView, *statetranscript.ChatMessage) {
		view := sessionops.ResolveSessionView(a, sessionID)
		return view, trailingAssistantReply(view)
	}, false, nil)
}

// WaitForStepReplyReveal 在步骤边界插话前等待指定回复完成前台快收尾，并在需要等待时将其标记为已完成。
func WaitForStepReplyReveal(
	ctx context.Context,
	a *state.App,
	dispatch func(func()),
	view *state.SessionView,
	curReply **statetranscript.ChatMessage,
) error {
	if curReply == nil {
		return nil
	}
	return runReplyRevealHandoff(ctx, a, dispatch, func() (*state.SessionView, *statetranscript.ChatMessage) {
		return view, *curReply
	}, true, nil)
}

// enqueueAfterReplyReveal 在主线程单次 Dispatch 内优先完成快路径入队；
// 仅当前台存在正在播尾（或等待首帧挂载）的助手回复时触发快收尾并阻塞等待播完后再入队。
func enqueueAfterReplyReveal(
	ctx context.Context,
	a *state.App,
	dispatch func(func()),
	sessionID string,
	enqueue func(),
) error {
	return runReplyRevealHandoff(ctx, a, dispatch, func() (*state.SessionView, *statetranscript.ChatMessage) {
		view := sessionops.ResolveSessionView(a, sessionID)
		return view, trailingAssistantReply(view)
	}, false, enqueue)
}

func trailingAssistantReply(view *state.SessionView) *statetranscript.ChatMessage {
	if view == nil {
		return nil
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil {
			continue
		}
		if m.Mine {
			break
		}
		if strings.TrimSpace(m.Text) != "" {
			return m
		}
	}
	return nil
}

func runReplyRevealHandoff(
	ctx context.Context,
	a *state.App,
	dispatch func(func()),
	selectReply func() (*state.SessionView, *statetranscript.ChatMessage),
	markDone bool,
	onReady func(),
) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if a == nil || dispatch == nil {
		return nil
	}
	var closedCh <-chan struct{}
	if a.RT != nil {
		closedCh = a.RT.Closed()
	}
	checked := make(chan struct{})
	waitCh := make(chan struct{})
	var closeWait sync.Once
	needWait := false
	// 因为调用方运行在后台协程，所以所有 *state.App 与 *statetranscript.ChatMessage 读写必须经 dispatch 回到主线程。
	dispatch(func() {
		defer close(checked)
		if ctx.Err() != nil {
			return
		}
		view, reply := selectReply()
		if reply == nil || !reply.NeedsRevealHandoff(a.ReduceMotion(), a.HasAtEndTranscript(view)) {
			if onReady != nil {
				onReady()
			}
			return
		}
		if markDone {
			reply.Done = true
		}
		reply.ArmFastTailReveal()
		reply.SyncStream(!markDone)
		needWait = true
		reply.AddRevealWaiter(func() {
			closeWait.Do(func() { close(waitCh) })
		})
		a.ViewSignal("", view).BumpMessages()
	})

	select {
	case <-checked:
	case <-ctx.Done():
		return ctx.Err()
	case <-closedCh:
		return context.Canceled
	}
	if !needWait {
		return nil
	}

	timer := time.NewTimer(RevealHandoffMaxWait)
	select {
	case <-waitCh:
		timer.Stop()
	case <-ctx.Done():
		timer.Stop()
		return ctx.Err()
	case <-closedCh:
		timer.Stop()
		return context.Canceled
	case <-timer.C:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if onReady == nil {
		return nil
	}
	done := make(chan struct{})
	dispatch(func() {
		defer close(done)
		if ctx.Err() != nil {
			return
		}
		onReady()
	})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-closedCh:
		return context.Canceled
	}
}
