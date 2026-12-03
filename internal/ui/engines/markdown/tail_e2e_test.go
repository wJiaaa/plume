package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCompleteTailHeldCodeFadesFromZeroOnRelease(t *testing.T) {
	opts := &Options{
		Theme: &Theme{
			FontSize: 15,
			Text:     ui.RGB(255, 255, 255),
			Code:     ui.RGB(255, 255, 255),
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

	src := "前缀 "
	var revealed bool
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(ui.RGB(0, 0, 0)).Padding(10).Children(func() {
			root := Stream(c.Key("md"), src, opts)
			revealed = Revealed(root)
		})
	}, 420, 80)

	// 等前缀完全淡完。
	tt.Advance(500 * time.Millisecond)

	// 逐字流式输入未闭合行内代码：期间一直暂缓不出现在画面上。
	for _, step := range []string{"`", "chat", ".go"} {
		src += step
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		if strings.Contains(strings.Join(tt.Texts(), " "), "chat") {
			t.Fatalf("未闭合行内代码 %q 不应提前露出，当前文本=%q", src, tt.Texts())
		}
	}

	// 收口反引号到达瞬间：芯片应立刻出现且刚出生时处于低透明度淡入起点（而非 100% 闪实）。
	src += "`"
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "chat.go") {
		t.Fatalf("闭合后应露出行内代码 chat.go，当前文本=%q", tt.Texts())
	}
	if revealed {
		t.Fatal("刚闭合放出的行内代码应处于淡入期（Revealed 应为 false），不应瞬间实色蹦出")
	}

	// 推进穿过 400ms 淡入期后才完全落定。
	tt.Advance(450 * time.Millisecond)
	if !revealed {
		t.Fatal("推进 450ms 后行内代码应完成淡入")
	}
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
	src := ""
	tt := ui.NewTester(func(c *ui.Context) {
		Stream(c.Key("md"), src, opts)
	}, 420, 120)

	for _, r := range full {
		src += string(r)
		tt.Frame()
		tt.Advance(20 * time.Millisecond)
		joined := strings.Join(tt.Texts(), " ")
		if strings.Contains(joined, "*") {
			t.Fatalf("流式输出到 %q 时泄露了原始星号：texts=%q", src, joined)
		}
	}
}
