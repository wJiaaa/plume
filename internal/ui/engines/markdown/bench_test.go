package markdown

import (
	"os"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func llm(b *testing.B) string {
	data, err := os.ReadFile("testdata/llm.md")
	if err != nil {
		b.Fatal(err)
	}
	return string(data)
}

var benchScroller = style.Of(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Scroll))

// BenchmarkViewSteady 测量 50 KB 静态完整回复在 800x1000 视口中无变更稳态帧耗时。
func BenchmarkViewSteady(b *testing.B) {
	src := llm(b)
	tt := ui.NewTester(func() {
		ui.Column().Style(benchScroller).Children(func() { View(src, nil) })
	}, 800, 1000)
	b.ReportAllocs()
	for b.Loop() {
		tt.Frame()
	}
}

// BenchmarkViewStream 测量 50 KB 回复按每帧追加 16 字节流式增长时的单帧耗时。
func BenchmarkViewStream(b *testing.B) {
	src := llm(b)
	o := &Options{Reveal: &Reveal{Unit: AtOnce}}
	text := ui.NewSignal(src[:16])
	n := 16
	tt := ui.NewTester(func() {
		ui.Column().Style(benchScroller).Children(func() { Stream(text, false, o) })
	}, 800, 1000)
	b.ReportAllocs()
	for b.Loop() {
		n += 16
		if n > len(src) {
			n = 16
		}
		text.Set(src[:n])
		tt.Frame()
	}
}
