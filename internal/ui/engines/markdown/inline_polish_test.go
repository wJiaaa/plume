package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func inlineSpans(st *viewState) []ui.Span {
	var spans []ui.Span
	for _, n := range st.elems {
		if n.row == nil || n.row.pass != st.pass {
			continue
		}
		for _, piece := range n.row.para.Pieces {
			spans = append(spans, piece.Spans...)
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
	th := &Theme{
		Deleted:     style.RGB(180, 20, 30),
		Mark:        style.RGB(250, 220, 80),
		Kbd:         style.RGB(230, 230, 230),
		KbdPaddingX: 4,
	}
	o := &Options{Theme: func() *Theme { return th }}
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View("<del>gone</del> <mark>marked</mark> <sup>2</sup> <sub>n</sub> <kbd>Cmd</kbd>", o)
	}, 600, 120)
	st := v.st

	gone := spanText(st, "gone")
	marked := spanText(st, "marked")
	sup := spanText(st, "2")
	sub := spanText(st, "n")
	kbd := spanText(st, "Cmd")
	if gone == nil || marked == nil || sup == nil || sub == nil || kbd == nil {
		t.Fatalf("missing styled spans: %v", inlineSpans(st))
	}
	rg := style.Resolve(gone.Style)
	if !rg.Strikethrough() || rg.TextColor() != th.Deleted {
		t.Errorf("deleted span = %+v", *gone)
	}
	rm := style.Resolve(marked.Style)
	if rm.Background() != th.Mark || rm.Radius() == 0 || rm.Padding().Left == 0 {
		t.Errorf("mark span = %+v", *marked)
	}
	rsup := style.Resolve(sup.Style)
	if rsup.BaselineShift() <= 0 || rsup.FontSize() >= st.th.FontSize {
		t.Errorf("sup span = %+v", *sup)
	}
	rsub := style.Resolve(sub.Style)
	if rsub.BaselineShift() >= 0 || rsub.FontSize() >= st.th.FontSize {
		t.Errorf("sub span = %+v", *sub)
	}
	rkbd := style.Resolve(kbd.Style)
	if rkbd.Background() != th.Kbd || rkbd.FontSize() >= st.th.FontSize || rkbd.Padding().Left != th.KbdPaddingX {
		t.Errorf("kbd span = %+v", *kbd)
	}
	assertCleanTester(t, tt)
}

func TestStripEmojiOnlyChangesOrdinaryText(t *testing.T) {
	src := "🤖 ready 🎉\nnext → ✓ `keep 🎉` [docs 🎉](https://example.com/🎉)"
	o := &Options{StripEmoji: true}
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View(src, o)
	}, 700, 160)
	st := v.st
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
	assertCleanTester(t, tt)
}

func TestHeadingInlineCodeUsesHeadingScale(t *testing.T) {
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View("# **title** `code`", nil)
	}, 500, 100)
	st := v.st
	title := spanText(st, "title")
	code := spanText(st, "code")
	if title == nil || code == nil {
		t.Fatalf("missing heading spans: %v", inlineSpans(st))
	}
	if got := int(style.Resolve(title.Style).FontWeight()); got != st.th.Headings[0].Weight {
		t.Errorf("heading strong weight = %d, want %d", got, st.th.Headings[0].Weight)
	}
	want := st.th.FontSize * st.th.Headings[0].Size * 0.85
	if got := style.Resolve(code.Style).FontSize(); got != want {
		t.Errorf("heading code size = %v, want %v", got, want)
	}
	assertCleanTester(t, tt)
}
