package anim

import (
	"strings"
	"testing"
	"time"
)

// BenchmarkStreamPaceLongReplyWithCode 测量含代码块的 16 KB 回复按 32 字节分片流式推进节拍器的累计 CPU 与分配。
func BenchmarkStreamPaceLongReplyWithCode(b *testing.B) {
	chunk := "Paragraph explaining architecture details and streaming delivery.\n```go\nfor i := 0; i < 10; i++ {\n\tfmt.Println(i)\n}\n```\n"
	full := strings.Repeat(chunk, 130)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var pace *StreamPace
		now := time.Unix(1_700_000_000, 0)
		for pos := 32; pos <= len(full); pos += 32 {
			now = now.Add(8 * time.Millisecond)
			_, _ = AdvanceReplyPrefixFor(&pace, full[:pos], false, now, false, "letter", 110)
		}
		_, _ = AdvanceReplyPrefixFor(&pace, full, true, now.Add(16*time.Millisecond), false, "letter", 110)
	}
}
