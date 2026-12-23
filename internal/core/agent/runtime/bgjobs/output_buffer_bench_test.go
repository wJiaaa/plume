package bgjobs

import (
	"bytes"
	"testing"
)

// BenchmarkOutputBufferRollingTailWrite 测量超过 200K 字符进入滚动尾窗后持续写入 512 字节日志块的吞吐与堆分配。
func BenchmarkOutputBufferRollingTailWrite(b *testing.B) {
	chunk := bytes.Repeat([]byte("INFO build step compiling target package cleanly\n"), 10)
	buf := NewOutputBuffer(1)
	for i := 0; i < 450; i++ {
		_, _ = buf.Write(chunk)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = buf.Write(chunk)
	}
}
