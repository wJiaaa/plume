package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 同一个未闭合前缀反复重画后改写、收尾都不能复用过时的合成标记。
func TestTailFrameCacheEndsWithStream(t *testing.T) {
	src, live := "开始 `hold", true
	o := &Options{Reveal: &Reveal{Direct: true, CompleteTail: true, Fade: -1}}
	tt := ui.NewTester(func(c *ui.Context) {
		if live {
			Stream(c, src, o)
		} else {
			View(c, src, o)
		}
	}, 400, 100)
	tt.Frame()
	if tt.HasText("hold") {
		t.Fatal("停顿期间不应提前露出未闭合代码")
	}
	src = "改写 `new"
	tt.Frame()
	live = false
	tt.Frame()
	if !tt.HasText("new") || tt.HasText("hold") {
		t.Fatalf("收尾必须以最新未修整原文排版：%q", tt.Texts())
	}
}

// 上游两批之间还会因流光、淡入和滚动重画，测这时有没有重复扫描长回复的末尾标记。
func BenchmarkPausedStreamTail(b *testing.B) {
	src := strings.Repeat("已经画过的段落。\n\n", 1400) + "尾部 **强调"
	o := &Options{Reveal: &Reveal{Direct: true, CompleteTail: true, Fade: -1}}
	tt := ui.NewTester(func(c *ui.Context) { Stream(c, src, o) }, 800, 760)
	b.ReportAllocs()
	for b.Loop() {
		tt.Frame()
	}
}
