package spans

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/syntax"
)

func TestStripEmojiAndBuilderSourceAlignment(t *testing.T) {
	if got := StripEmoji("🚀 启动完成 → ✓"); got != "启动完成 → ✓" {
		t.Fatalf("StripEmoji 结果异常：%q", got)
	}
	doc := parser.Parse("Hello **world** `x`")
	th := syntax.DefaultTheme(ui.LightTheme())
	var p Para
	sb := Builder{Doc: doc, Theme: th, Block: 1}
	sb.Build(&p, Style{})
	if len(p.Pieces) == 0 || p.Runes == 0 {
		t.Fatalf("Builder 未生成预期片段：pieces=%d runes=%d", len(p.Pieces), p.Runes)
	}
	if off := p.SourceAt(doc.Source(), 0, false); off != 0 {
		t.Fatalf("首字符源码偏移应为 0，实际 %d", off)
	}
}

func TestAppendCodeSpanFadeSplit(t *testing.T) {
	sp := ui.Span{Text: "abcdef", Style: s.TextColor(s.RGB(200, 200, 200))}
	fade := func(off int) float32 {
		if off < 3 {
			return 1
		}
		return 0.4
	}
	got, fading := AppendCodeSpan(nil, sp, 0, 0, 0, fade, s.RGB(255, 255, 255))
	if !fading || len(got) != 2 || got[0].Text != "abc" || got[1].Text != "def" {
		t.Fatalf("流式代码片段切分异常：fading=%v spans=%+v", fading, got)
	}
}
