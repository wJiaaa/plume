package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 同一个未闭合前缀反复重画后改写、收尾都不能复用过时的合成标记。
func TestTailFrameCacheEndsWithStream(t *testing.T) {
	src := ui.NewSignal("开始 `hold")
	done := ui.NewSignal(false)
	o := &Options{Reveal: &Reveal{Direct: true, CompleteTail: true, Fade: -1}}
	tt := ui.NewTester(func() { Stream(src, done, o) }, 400, 100)
	tt.Frame()
	if tt.HasText("hold") {
		t.Fatal("停顿期间不应提前露出未闭合代码")
	}
	src.Set("改写 `new")
	tt.Frame()
	done.Set(true)
	tt.Frame()
	if !tt.HasText("new") || tt.HasText("hold") {
		t.Fatalf("收尾必须以最新未修整原文排版：%q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// 上游两批之间停顿期间重复重画时，不应重复扫描长回复末尾标记。
func BenchmarkPausedStreamTail(b *testing.B) {
	src := ui.NewSignal(strings.Repeat("已经画过的段落。\n\n", 1400) + "尾部 **强调")
	o := &Options{Reveal: &Reveal{Direct: true, CompleteTail: true, Fade: -1}}
	tt := ui.NewTester(func() { Stream(src, false, o) }, 800, 760)
	b.ReportAllocs()
	for b.Loop() {
		tt.Frame()
	}
}
