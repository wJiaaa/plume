package turnhost

import (
	"strings"
	"testing"
	"time"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
)

// BenchmarkTurnCallbacksStreamTextAndThinking 测量 500 片思考与 500 片正文流式增量回写主线程消息状态的累计耗时与堆分配。
func BenchmarkTurnCallbacksStreamTextAndThinking(b *testing.B) {
	chunk := strings.Repeat("token_segment ", 2)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		reply := &statetranscript.ChatMessage{Id: 1, StartedAt: time.Unix(1_700_000_000, 0)}
		reply.EnsureStream()
		cur := reply
		view := &state.SessionView{Id: "s1", Messages: []*statetranscript.ChatMessage{reply}}
		app := &state.App{CurrentID: "s1", Views: map[string]*state.SessionView{"s1": view}}
		cb, _ := BuildTurnCallbacks(CallbackDeps{
			App:                app,
			View:               view,
			CurReply:           &cur,
			SessionID:          "s1",
			Update:             func(fn func()) { fn() },
			UpdateAndNotify:    func(fn func()) { fn() },
			MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
			RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
		})
		for range 500 {
			cb.OnThinking(chunk)
		}
		for range 500 {
			cb.OnText(chunk)
		}
	}
}
