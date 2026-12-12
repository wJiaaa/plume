// session_stream_test.go 验证消息流信号归属、惰性分配与无关消息隔离。
package state

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMessageStreamSignalsSyncAndIsolation(t *testing.T) {
	first := &ChatMessage{Text: "hi"}
	second := &ChatMessage{Text: "unchanged", Done: true}
	first.SyncStream(true)
	if first.Stream != nil {
		t.Fatal("未挂载消息同步应保持零分配")
	}
	stream := first.EnsureStream()
	other := second.EnsureStream()
	if stream != first.EnsureStream() || stream == other {
		t.Fatal("每条消息须稳定持有独立信号")
	}
	textUpdates := 0
	tt := ui.NewTester(func() {
		ui.Watch(stream.Text.Get, func(string, string) { textUpdates++ })
		ui.Text(stream.Text)
		ui.Text(stream.Thinking)
		ui.Text(other.Text)
	}, 400, 200)
	defer tt.Close()
	first.Text, first.Thinking, first.Done = "hi!", "plan", true
	first.SyncStream(true)
	tt.Frame()
	if stream.Text.Peek() != "hi!" || stream.Thinking.Peek() != "plan" || !stream.Done.Peek() || stream.Progress.Peek() != 1 {
		t.Fatalf("消息字段应同步到流信号，text=%q thinking=%q done=%v progress=%d",
			stream.Text.Peek(), stream.Thinking.Peek(), stream.Done.Peek(), stream.Progress.Peek())
	}
	first.SyncStream(false)
	tt.Frame()
	if textUpdates != 2 || other.Text.Peek() != "unchanged" || !other.Done.Peek() || other.Progress.Peek() != 0 {
		t.Fatalf("相同内容保持静默且无关消息不变，updates=%d other=%+v", textUpdates, other)
	}
	var nilMessage *ChatMessage
	var nilStream *StreamSignals
	if nilMessage.EnsureStream() != nil {
		t.Fatal("空消息应返回空信号组")
	}
	nilMessage.SyncStream(false)
	nilStream.Sync("", "", false, false)
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("消息信号响应式异常，untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}
