package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCompleteTailHeldCodeFadesFromZeroOnRelease(t *testing.T) {
	opts := &Options{
		Theme: func() *Theme {
			return &Theme{
				FontSize: 15,
				Text:     style.RGB(255, 255, 255),
				Code:     style.RGB(255, 255, 255),
			}
		},
		Reveal: &Reveal{
			Unit:         ByCharacter,
			Fade:         400 * time.Millisecond,
			Phrase:       32 * time.Millisecond,
			Rush:         120 * time.Millisecond,
			Direct:       true,
			CompleteTail: true,
		},
	}

	src := ui.NewSignal("前缀 ")
	var md *ViewElement
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGB(0, 0, 0)), style.Padding(10)).Children(func() {
			md = Stream(src, false, opts)
		})
	}, 420, 80)

	// 等前缀完全淡完。
	tt.Advance(500 * time.Millisecond)

	// 逐字流式输入未闭合行内代码：期间一直暂缓不出现在画面上。
	for _, step := range []string{"`", "chat", ".go"} {
		src.Set(src.Peek() + step)
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		if strings.Contains(strings.Join(tt.Texts(), " "), "chat") {
			t.Fatalf("未闭合行内代码 %q 不应提前露出，当前文本=%q", src.Peek(), tt.Texts())
		}
	}

	// 收口反引号到达瞬间：芯片应立刻出现且刚出生时处于低透明度淡入起点（而非 100% 闪实）。
	src.Set(src.Peek() + "`")
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "chat.go") {
		t.Fatalf("闭合后应露出行内代码 chat.go，当前文本=%q", tt.Texts())
	}
	if md.Revealed().Peek() {
		t.Fatal("刚闭合放出的行内代码应处于淡入期（Revealed 应为 false），不应瞬间实色蹦出")
	}

	// 推进穿过 400ms 淡入期后才完全落定。
	tt.Advance(450 * time.Millisecond)
	if !md.Revealed().Peek() {
		t.Fatal("推进 450ms 后行内代码应完成淡入")
	}
	assertCleanTester(t, tt)
}

func TestCompleteTailNoRawStarsForCJKBold(t *testing.T) {
	opts := &Options{
		Reveal: &Reveal{
			Unit:         ByCharacter,
			Fade:         400 * time.Millisecond,
			Phrase:       32 * time.Millisecond,
			Rush:         120 * time.Millisecond,
			Direct:       true,
			CompleteTail: true,
		},
	}

	full := "这里演示**中文加粗语法**在流式过程中绝不露星号。"
	src := ui.NewSignal("")
	tt := ui.NewTester(func() { Stream(src, false, opts) }, 420, 120)

	for _, r := range full {
		src.Set(src.Peek() + string(r))
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
		joined := strings.Join(tt.Texts(), " ")
		if strings.Contains(joined, "*") {
			t.Fatalf("流式输出到 %q 时泄露了原始星号：texts=%q", src.Peek(), joined)
		}
	}
	assertCleanTester(t, tt)
}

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
