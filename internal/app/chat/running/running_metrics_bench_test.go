package running

import (
	statetranscript "plume/internal/app/state/interaction/transcript"
	"strings"
	"testing"
	"time"
)

// BenchmarkObserveTurnProgressLongStream 测量长思考与长正文流式增量期单次进展观察与隐藏判定的 CPU 与分配。
func BenchmarkObserveTurnProgressLongStream(b *testing.B) {
	thinkBase := strings.Repeat("Analyzing streaming pipeline latency and GC pressure.\n", 1000)
	textBase := strings.Repeat("Detailed technical answer explaining optimization steps.\n", 300)
	msg := &statetranscript.ChatMessage{
		Id:        1,
		Text:      textBase,
		Thinking:  thinkBase,
		StartedAt: time.Unix(1_700_000_000, 0),
	}
	turnMsgs := []*statetranscript.ChatMessage{msg}
	var run statetranscript.TurnRunMetrics
	now := time.Unix(1_700_000_010, 0)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		now = now.Add(20 * time.Millisecond)
		observeTurnProgress(&run, turnMsgs, msg, now)
		_ = RunningRowShouldHide(turnMsgs, msg)
		_, _, _ = replyActiveBytesAndChars(msg)
	}
}
