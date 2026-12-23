package transcript

import (
	"strings"
	"testing"
)

// BenchmarkLiveThinkingTailLongThought 测量 100 KB 推理思考正文实时裁剪末尾显示窗的耗时与分配。
func BenchmarkLiveThinkingTailLongThought(b *testing.B) {
	line := "Checking invariant and tracing execution path across packages for streaming throughput.\n"
	thought := strings.Repeat(line, 1200)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = liveThinkingTail(thought, 16000, 4000)
	}
}
