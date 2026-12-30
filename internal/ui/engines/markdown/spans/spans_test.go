package spans

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/syntax"
)

func TestBuilderPreservesEmojiAndSourceAlignment(t *testing.T) {
	doc := parser.Parse("🚀 Hello **world** `x`")
	th := syntax.DefaultTheme(ui.LightTheme())
	var p Para
	sb := Builder{Doc: doc, Theme: th, Block: 1}
	sb.Build(&p, Style{})
	if len(p.Pieces) == 0 || p.Runes == 0 {
		t.Fatalf("Builder 未生成预期片段：pieces=%d runes=%d", len(p.Pieces), p.Runes)
	}
	var joined string
	for _, sp := range p.SpanPool {
		joined += sp.Text
	}
	if joined != "🚀 Hello world x" {
		t.Fatalf("正文中的 emoji 应原样保留，实际=%q", joined)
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

func TestInlineCodeMarginAtRunBoundaries(t *testing.T) {
	th := syntax.DefaultTheme(ui.LightTheme())
	th.FontSize = 16
	th.InlineCodeMargin = 0.125
	doc := parser.Parse("看`ab`，`x`和 `y` 好")
	sb := Builder{Doc: doc, Theme: th, Block: 1}
	sb.Fade = func(offset int) float32 {
		if doc.Source()[offset] == 'b' {
			return 0.5
		}
		return 1
	}
	var p Para
	sb.Build(&p, Style{})
	overhang := th.Em(th.CodeSize) * 0.22
	// 全角逗号「，」墨迹居左半格、右半格留白：前侧 `ab` 须补足 InlineCodeMargin(2)，后侧 `x` 仅需背景外扩补偿 overhang。
	want := map[string][2]float32{
		"a": {overhang + 2, 0},
		"b": {0, overhang + 2},
		"x": {overhang, overhang + 2},
		"y": {overhang, overhang},
	}
	boxes := map[string]uint32{}
	for _, span := range p.SpanPool {
		if margins, ok := want[span.Text]; ok {
			got := s.Resolve(span.Style).Margin()
			if math.Abs(float64(got.Left-margins[0])) > 1e-4 || math.Abs(float64(got.Right-margins[1])) > 1e-4 {
				t.Errorf("%q 边距为 %v，期望 %v", span.Text, got, margins)
			}
			boxes[span.Text] = span.Box
			delete(want, span.Text)
		}
	}
	if len(want) > 0 || p.Runes != 10 {
		t.Fatalf("流式切分或原文字数异常：缺失 %v，共 %d 字符", want, p.Runes)
	}
	if boxes["a"] == 0 || boxes["a"] != boxes["b"] {
		t.Fatalf("同一行内代码流式切分后的 span 应共享同一非零 Box：a=%d b=%d", boxes["a"], boxes["b"])
	}
	if boxes["x"] == 0 || boxes["y"] == 0 || boxes["x"] == boxes["a"] || boxes["y"] == boxes["x"] {
		t.Fatalf("不同行内代码应分配不同非零 Box：boxes=%v", boxes)
	}
}

func TestInlineCodePaddingXAndOuterMargins(t *testing.T) {
	th := syntax.DefaultTheme(ui.LightTheme())
	th.FontSize = 16
	th.CodePaddingX = 5
	th.CodeRadius = 5.5
	th.InlineCodeMargin = 0.125
	doc := parser.Parse("看`ab`，`x`和 `y` 好")
	sb := Builder{Doc: doc, Theme: th, Block: 1}
	var p Para
	sb.Build(&p, Style{})

	wantMargin := map[string][2]float32{
		"ab": {2, 2},
		"x":  {0, 2},
		"y":  {0, 0},
	}
	for _, span := range p.SpanPool {
		if margins, ok := wantMargin[span.Text]; ok {
			res := s.Resolve(span.Style)
			gotM := res.Margin()
			gotP := res.Padding()
			if gotP.Left != 5 || gotP.Right != 5 {
				t.Errorf("%q 内边距为 %v，期望左右均为 5", span.Text, gotP)
			}
			if math.Abs(float64(gotM.Left-margins[0])) > 1e-4 || math.Abs(float64(gotM.Right-margins[1])) > 1e-4 {
				t.Errorf("%q 外边距为 %v，期望 %v", span.Text, gotM, margins)
			}
			delete(wantMargin, span.Text)
		}
	}
	if len(wantMargin) > 0 {
		t.Fatalf("缺失行内代码断言项：%v", wantMargin)
	}
}

func TestWidePunctuationInlineCodeMarginsAndAdjacentCodeBoxes(t *testing.T) {
	th := syntax.DefaultTheme(ui.LightTheme())
	th.FontSize = 16
	th.CodePaddingX = 4
	th.InlineCodeMargin = 0.125 // 2px
	// 开括号「（」右半格有墨迹（仅其后的代码需左边距），闭括号「）」左半格有墨迹（仅其前的代码需右边距）；
	// 拉丁逗号「,」两侧均不额外叠加边距。
	doc := parser.Parse("（`open`）、`mid`（`inner`），`tail`, `latin`")
	sb := Builder{Doc: doc, Theme: th, Block: 1}
	var p Para
	sb.Build(&p, Style{})

	want := map[string][2]float32{
		"open":  {2, 2},
		"mid":   {0, 0},
		"inner": {2, 2},
		"tail":  {0, 0},
		"latin": {0, 0},
	}
	for _, sp := range p.SpanPool {
		if exp, ok := want[sp.Text]; ok {
			got := s.Resolve(sp.Style).Margin()
			if math.Abs(float64(got.Left-exp[0])) > 1e-4 || math.Abs(float64(got.Right-exp[1])) > 1e-4 {
				t.Errorf("%q 外边距为 %v，期望 %v", sp.Text, got, exp)
			}
			delete(want, sp.Text)
		}
	}
	if len(want) > 0 {
		t.Fatalf("缺失全角标点边距断言项：%v", want)
	}

	// 相邻的 HTML <code> 元素必须拥有不同的非零 Box，防止胶囊粘连。
	adjDoc := parser.Parse("<code>foo</code><code>bar</code>")
	sbAdj := Builder{Doc: adjDoc, Theme: th, Block: 1}
	var pAdj Para
	sbAdj.Build(&pAdj, Style{})
	var fooBox, barBox uint32
	for _, sp := range pAdj.SpanPool {
		switch sp.Text {
		case "foo":
			fooBox = sp.Box
		case "bar":
			barBox = sp.Box
		}
	}
	if fooBox == 0 || barBox == 0 || fooBox == barBox {
		t.Fatalf("相邻 HTML code 元素应分配不同非零 Box：foo=%d bar=%d", fooBox, barBox)
	}
}

func TestInlineHTMLImageAndPictureFallback(t *testing.T) {
	th := syntax.DefaultTheme(ui.LightTheme())
	doc := parser.Parse(`前缀 <picture><source srcset="a.webp"><img src="a.png" alt="A &amp; B"></picture> <img src="b.png"> 后缀`)
	sb := Builder{Doc: doc, Theme: th, Block: 1}
	var p Para
	sb.Build(&p, Style{})

	var out string
	for _, sp := range p.SpanPool {
		out += sp.Text
	}
	if out != "前缀 [A & B] [image] 后缀" {
		t.Fatalf("行内 HTML img/picture 渲染异常：got=%q", out)
	}
}

func TestStreamEffectSettledPrefixAndMultibyteRuneBoundary(t *testing.T) {
	th := syntax.DefaultTheme(ui.LightTheme())
	text := "中文前缀稳态段，随后是正在淡入的尾部"
	doc := parser.Parse(text)
	cutoff := len("中文前缀稳态段，")

	var visited []int
	sb := Builder{
		Doc:           doc,
		Theme:         th,
		Block:         1,
		SettledBefore: cutoff,
		StreamEffect: func(src int, _ s.Color, _ float32) syntax.StreamSpanEffect {
			visited = append(visited, src)
			if src < cutoff {
				return syntax.StreamSpanEffect{Settled: true, Alpha: 1}
			}
			return syntax.StreamSpanEffect{Settled: false, Alpha: 0.5}
		},
	}
	var p Para
	sb.Build(&p, Style{})

	if !p.Fading {
		t.Fatal("包含未落定尾部时 Para.Fading 应为真")
	}
	for _, off := range visited {
		if off < cutoff {
			t.Fatalf("SettledBefore=%d 之前的字节不应再调用 StreamEffect，误访 off=%d", cutoff, off)
		}
		if off < len(text) && (text[off]&0xC0) == 0x80 {
			t.Fatalf("StreamEffect 绝不可访问多字节 UTF-8 续字节偏移：off=%d", off)
		}
	}
	var joined string
	for _, sp := range p.SpanPool {
		joined += sp.Text
	}
	if joined != text {
		t.Fatalf("重建文本不完整：got=%q want=%q", joined, text)
	}
}
