package codeview

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/theme"
)

// BenchmarkCodeViewFormatOutputGo 测量 12 KB Go 源码输出高亮格式化时的 CPU 与堆分配。
func BenchmarkCodeViewFormatOutputGo(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("package demo\n\nimport \"fmt\"\n\n")
	for i := range 160 {
		fmt.Fprintf(&sb, "func compute_%03d(x int, name string) int {\n\tif x > %d {\n\t\tfmt.Println(name, x)\n\t\treturn x * 2\n\t}\n\treturn x + 1\n}\n", i, i)
	}
	raw := sb.String()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = FormatOutput(raw, "read", false, 20000, "", "monospace", 12, nil, pal)
	}
}
