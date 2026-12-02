package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func inlineSpans(st *viewState) []ui.Span {
	var spans []ui.Span
	for _, cache := range st.paras {
		for _, piece := range cache.p.pieces {
			spans = append(spans, piece.spans...)
		}
	}
	return spans
}

func spanText(st *viewState, text string) *ui.Span {
	spans := inlineSpans(st)
	for i := range spans {
		if spans[i].Text == text {
			return &spans[i]
		}
	}
	return nil
}

func TestInlineHTMLPolishStyles(t *testing.T) {
	o := &Options{Theme: &Theme{
		Deleted:     ui.RGB(180, 20, 30),
		Mark:        ui.RGB(250, 220, 80),
		Kbd:         ui.RGB(230, 230, 230),
		KbdPaddingX: 4,
	}}
	var st *viewState
	ui.NewTester(func(c *ui.Context) {
		root := View(c, "<del>gone</del> <mark>marked</mark> <sup>2</sup> <sub>n</sub> <kbd>Cmd</kbd>", o)
		st = *ui.Local(root, stateKey{}, newState)
	}, 600, 120)

	gone := spanText(st, "gone")
	marked := spanText(st, "marked")
	sup := spanText(st, "2")
	sub := spanText(st, "n")
	kbd := spanText(st, "Cmd")
	if gone == nil || marked == nil || sup == nil || sub == nil || kbd == nil {
		t.Fatalf("missing styled spans: %v", inlineSpans(st))
	}
	if !gone.Strikethrough || gone.Color != o.Theme.Deleted {
		t.Errorf("deleted span = %+v", *gone)
	}
	if marked.Background != o.Theme.Mark || marked.Radius == 0 || marked.PaddingX == 0 {
		t.Errorf("mark span = %+v", *marked)
	}
	if sup.BaselineShift <= 0 || sup.Size >= st.th.FontSize {
		t.Errorf("sup span = %+v", *sup)
	}
	if sub.BaselineShift >= 0 || sub.Size >= st.th.FontSize {
		t.Errorf("sub span = %+v", *sub)
	}
	if kbd.Background != o.Theme.Kbd || kbd.Size >= st.th.FontSize || kbd.PaddingX != o.Theme.KbdPaddingX {
		t.Errorf("kbd span = %+v", *kbd)
	}
}

func TestStripEmojiOnlyChangesOrdinaryText(t *testing.T) {
	src := "🤖 ready 🎉\nnext → ✓ `keep 🎉` [docs 🎉](https://example.com/🎉)"
	o := &Options{StripEmoji: true}
	var st *viewState
	ui.NewTester(func(c *ui.Context) {
		root := View(c, src, o)
		st = *ui.Local(root, stateKey{}, newState)
	}, 700, 160)
	var got strings.Builder
	for _, span := range inlineSpans(st) {
		got.WriteString(span.Text)
	}
	if strings.Contains(got.String(), "🤖") || strings.Count(got.String(), "🎉") != 1 {
		t.Fatalf("ordinary text retained emoji: %q", got.String())
	}
	if !strings.Contains(got.String(), "keep 🎉") || !strings.Contains(got.String(), "docs") {
		t.Fatalf("代码或链接正文显示异常：%q", got.String())
	}
	linkFound := false
	for _, in := range st.doc.Inlines(1) {
		if in.Dest == "https://example.com/🎉" {
			linkFound = true
		}
	}
	if !linkFound {
		t.Fatal("清理可见文字不应改写链接目的地")
	}
	if !strings.Contains(got.String(), "→") || !strings.Contains(got.String(), "✓") {
		t.Fatalf("typographic symbols were stripped: %q", got.String())
	}
}

func TestHeadingInlineCodeUsesHeadingScale(t *testing.T) {
	var st *viewState
	ui.NewTester(func(c *ui.Context) {
		root := View(c, "# **title** `code`", nil)
		st = *ui.Local(root, stateKey{}, newState)
	}, 500, 100)
	title := spanText(st, "title")
	code := spanText(st, "code")
	if title == nil || code == nil {
		t.Fatalf("missing heading spans: %v", inlineSpans(st))
	}
	if title.Weight != st.th.Headings[0].Weight {
		t.Errorf("heading strong weight = %d, want %d", title.Weight, st.th.Headings[0].Weight)
	}
	want := st.th.FontSize * st.th.Headings[0].Size * 0.85
	if code.Size != want {
		t.Errorf("heading code size = %v, want %v", code.Size, want)
	}
}
