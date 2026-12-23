package nativeui

import (
	"strings"
	"testing"
)

// BenchmarkStripStreamingFollowupLongReply 测量 20 KB 流式正文（无 :followup[ 后缀）每次节拍刷新时的剥离耗时与分配。
func BenchmarkStripStreamingFollowupLongReply(b *testing.B) {
	para := "Streaming assistant paragraph with `inline_code`, **emphasis**, and ordinary explanation lines.\n"
	src := strings.Repeat(para, 220) + "```go\nfunc sample() int { return 42 }\n```\nFinal trailing line still streaming"
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = StripStreamingFollowup(src)
	}
}
