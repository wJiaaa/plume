package markdown

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func assertCleanTester(t testing.TB, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Errorf("owned writes outside effect/action: %v", w)
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Errorf("static effects with zero dependencies: %v", s)
	}
}

// rvView builds a View of src and returns its tester and state.
func rvView(t *testing.T, src *ui.Signal[string], o *Options) (*ui.Tester, *viewState) {
	t.Helper()
	var v *ViewElement
	tt := ui.NewTester(func() { v = View(src, o) }, 700, 3000)
	tt.Frame()
	return tt, v.st
}

// rvRow returns the active blockRow showing block i.
func rvRow(t *testing.T, st *viewState, i int) *blockRow {
	t.Helper()
	for _, n := range st.elems {
		if n.row != nil && n.row.i == i && n.row.pass == st.pass {
			return n.row
		}
	}
	t.Fatalf("no text of block %d", i)
	return nil
}

// rvParaText returns the concatenated text of block i.
func rvParaText(t *testing.T, st *viewState, i int) string {
	t.Helper()
	var b strings.Builder
	for _, pc := range rvRow(t, st, i).para.Pieces {
		for _, s := range pc.Spans {
			b.WriteString(s.Text)
		}
	}
	return b.String()
}

// rvElemOf returns the first noted element of block i.
func rvElemOf(t *testing.T, st *viewState, block int) ui.Element {
	t.Helper()
	for _, n := range st.elems {
		if inf, ok := st.elem(n.el.ID()); ok && inf.block == block && inf.line <= 0 {
			return n.el
		}
	}
	t.Fatalf("no element of block %d among %d", block, len(st.elems))
	return ui.Element{}
}

// rvPart returns a selected part of el's text.
func rvPart(el ui.Element, text string, from, to int) ui.SelectedText {
	return ui.SelectedText{Element: el, Text: text, Start: from, End: to}
}

func clickLink(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	a, ok := tt.AccessByRole(ui.RoleLink, label)
	if !ok {
		t.Fatalf("no link %q in texts %q", label, tt.Texts())
	}
	tt.ClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
	tt.Frame()
}

func rightClickLink(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	a, ok := tt.AccessByRole(ui.RoleLink, label)
	if !ok {
		t.Fatalf("no link %q in texts %q", label, tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
	tt.Frame()
}

func hoverLink(t *testing.T, tt *ui.Tester, label string, wait time.Duration) {
	t.Helper()
	a, ok := tt.AccessByRole(ui.RoleLink, label)
	if !ok {
		t.Fatalf("no link %q in texts %q", label, tt.Texts())
	}
	tt.MoveTo(ui.Point{X: a.Bounds.X + a.Bounds.W/2, Y: a.Bounds.Y + a.Bounds.H/2})
	tt.Advance(wait)
	tt.Frame()
}

func rightClickText(t *testing.T, tt *ui.Tester, whole, sub string) {
	t.Helper()
	r, ok := tt.Find(whole)
	if !ok {
		t.Fatalf("no %q in %q", whole, tt.Texts())
	}
	i := strings.Index(whole, sub)
	if i < 0 {
		t.Fatalf("%q not found in %q", sub, whole)
	}
	var x float32
	ui.NewTester(func() {
		c := ui.Current()
		x = c.ShapeText(whole[:i], style.Attr{}, 0).Width + c.ShapeText(sub, style.Attr{}, 0).Width/2
	}, 10, 10)
	tt.RightClickAt(ui.Point{X: r.X + x, Y: r.Y + r.H/2})
	tt.Frame()
}

func firstCodeState(st *viewState) *codeState {
	var walk func(r *blockRow) *codeState
	walk = func(r *blockRow) *codeState {
		if r == nil {
			return nil
		}
		if r.code != nil {
			return r.code
		}
		if r.kids != nil {
			for _, k := range r.kids.Peek() {
				if cs := walk(k); cs != nil {
					return cs
				}
			}
		}
		return nil
	}
	return walk(st.root)
}

// A selection ending right before emphasis copies a stray closer.
func TestReviewCopyMarkdownEndBeforeEmphasis(t *testing.T) {
	src := ui.NewSignal("foo *bar* baz")
	_, st := rvView(t, src, nil)
	k := rvElemOf(t, st, 1)
	text := rvParaText(t, st, 1)
	if text != "foo bar baz" {
		t.Fatalf("text %q", text)
	}
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, text, 0, 4)}) // "foo "
	if got != "foo " {
		t.Errorf("copied %q, want %q", got, "foo ")
	}
}

// The same, through a real drag.
func TestReviewCopyMarkdownEndBeforeEmphasisDrag(t *testing.T) {
	for dx := float32(10); dx < 40; dx += 0.5 {
		tt, _ := rvView(t, ui.NewSignal("foo *bar* baz"), nil)
		r, _ := tt.Find("foo bar baz")
		y := r.Y + r.H/2
		tt.Drag(ui.Point{X: r.X + 0.5, Y: y}, ui.Point{X: r.X + dx, Y: y})
		tt.Frame()
		tt.Command("copy")
		if tt.Clipboard() != "foo " {
			continue
		}
		tt.Key(ui.Cmd|ui.Shift, ui.KeyC)
		if got := tt.Clipboard(); got != "foo " {
			t.Errorf("dragged over %q, copied as Markdown %q", "foo ", got)
		}
		return
	}
	t.Fatal("never selected \"foo \"")
}

// A selection inside text with an entity maps to the wrong source.
func TestReviewCopyMarkdownEntity(t *testing.T) {
	src := ui.NewSignal("Tom &amp; Jerry *ran* home")
	_, st := rvView(t, src, nil)
	k := rvElemOf(t, st, 1)
	text := rvParaText(t, st, 1)
	if text != "Tom & Jerry ran home" {
		t.Fatalf("text %q", text)
	}
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, text, 6, 11)}) // "Jerry"
	if got != "Jerry" {
		t.Errorf("copied %q, want %q", got, "Jerry")
	}
}

// A paragraph selected to its end copies the next line too, when a block
// follows without a blank line.
func TestReviewCopyMarkdownParagraphEnd(t *testing.T) {
	src := ui.NewSignal("para\n- item\n")
	_, st := rvView(t, src, nil)
	k := rvElemOf(t, st, 1)
	text := rvParaText(t, st, 1)
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, text, 0, len(text))})
	if got != "para" {
		t.Errorf("copied %q, want %q", got, "para")
	}
}

// Lines 1-32 of a 40-line code block selected copy all 40.
func TestReviewCopyMarkdownCodeChunk(t *testing.T) {
	var lines []string
	for i := range 40 {
		lines = append(lines, "line"+strconv.Itoa(i))
	}
	src := ui.NewSignal("```\n" + strings.Join(lines, "\n") + "\n```\n")
	_, st := rvView(t, src, nil)
	k := rvElemOf(t, st, 1)
	chunk := strings.Join(lines[:32], "\n")
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, chunk, 6, len([]rune(chunk)))}) // from line 1
	want := strings.Join(lines[1:32], "\n")
	if got != want {
		t.Errorf("copied %d lines, want 31: %q", strings.Count(got, "\n")+1, got)
	}
}

// A paragraph that turns into a link once its reference is defined,
// while the source only grows.
func TestReviewStaleParaAfterRefDefined(t *testing.T) {
	src := ui.NewSignal("[foo]\n")
	tt, _ := rvView(t, src, nil)
	if !tt.HasText("[foo]") {
		t.Fatalf("shows %q", tt.Texts())
	}
	full := "[foo]\n\n[foo]: https://go.dev\n"
	src.Set(full)
	tt.Frame()
	whole, _ := rvView(t, ui.NewSignal(full), nil)
	if got, want := strings.Join(tt.Texts(), "|"), strings.Join(whole.Texts(), "|"); got != want {
		t.Errorf("grown shows %q, whole shows %q", got, want)
	}
	assertCleanTester(t, tt)
}

// Stream by line asks for frames forever while waiting for a line end.
func TestReviewByLineFramesForever(t *testing.T) {
	text := "Hello world, no newline yet"
	o := &Options{Reveal: &Reveal{Unit: ByLine}}
	tt := ui.NewTester(func() { Stream(text, false, o) }, 600, 400)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.Timers() > 0 || tt.FrameRequested() {
		t.Errorf("timers=%d frameRequested=%v: the view keeps asking for frames with nothing to show", tt.Timers(), tt.FrameRequested())
	}
	assertCleanTester(t, tt)
}

// Links without a scheme open outside a router: on Windows, ShellExecute
// runs programs ("calc", \\host\share\x.exe).
func TestReviewSchemelessLinkOpens(t *testing.T) {
	src := ui.NewSignal("[a](calc) [b](\\\\\\\\evil\\\\share\\\\x.exe)")
	tt, _ := rvView(t, src, nil)
	clickLink(t, tt, "a")
	clickLink(t, tt, "b")
	if got := tt.OpenedURLs(); len(got) > 0 {
		t.Errorf("opened %q", got)
	}
	assertCleanTester(t, tt)
}

// A heading's color, zero, takes the window theme's text color rather
// than Theme.Text, as HeadingStyle.Color documents.
func TestReviewHeadingColorFollowsText(t *testing.T) {
	def := DefaultTheme(ui.LightTheme())
	th := resolve(&Theme{Text: style.RGB(200, 0, 0)}, def)
	if th.Headings[0].Color != th.Text {
		t.Errorf("heading color %v, text %v", th.Headings[0].Color, th.Text)
	}
}

// Part of a code span: its start maps past the span.
func TestReviewCopyMarkdownInsideCodeSpan(t *testing.T) {
	src := ui.NewSignal("x `hello world` y")
	_, st := rvView(t, src, nil)
	k := rvElemOf(t, st, 1)
	text := rvParaText(t, st, 1)
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, text, 8, 13)}) // "world"
	if got != "`world`" {
		t.Errorf("copied %q from %q, want %q", got, text, "`world`")
	}
}

// A backslash escape makes its text inexact.
func TestReviewCopyMarkdownEscape(t *testing.T) {
	src := ui.NewSignal("1\\. first thing *here*")
	_, st := rvView(t, src, nil)
	k := rvElemOf(t, st, 1)
	text := rvParaText(t, st, 1)
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, text, 3, 8)}) // "first"
	if got != "first" {
		t.Errorf("copied %q from %q, want %q", got, text, "first")
	}
}

// One cell selected whole copies its row.
func TestReviewCopyMarkdownTableCell(t *testing.T) {
	src := ui.NewSignal("| a | b |\n|---|---|\n| 1 | 2 |\n")
	_, st := rvView(t, src, nil)
	var cell int
	for i := 1; i < st.doc.Len(); i++ {
		if st.doc.Block(i).Kind == parser.TableCell && st.doc.Source()[st.doc.Block(i).Start:st.doc.Block(i).End] == "1" {
			cell = i
		}
	}
	k := rvElemOf(t, st, cell)
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, "1", 0, 1)})
	if got != "1" {
		t.Errorf("copied %q, want %q", got, "1")
	}
}

// A code line with a tab partly taken by the list item's indentation.
func TestReviewCopyMarkdownCodeTab(t *testing.T) {
	src := ui.NewSignal("- foo\n\n\t\tbar\n")
	_, st := rvView(t, src, nil)
	var code int
	for i := 1; i < st.doc.Len(); i++ {
		if st.doc.Block(i).Kind == parser.CodeBlock {
			code = i
		}
	}
	line, _ := st.doc.Line(code, 0)
	k := rvElemOf(t, st, code)
	n := len([]rune(line))
	got := st.copyMarkdown([]ui.SelectedText{rvPart(k, line, n-3, n-1)}) // "ba"
	if got != "ba" {
		t.Errorf("line %q: copied %q, want %q", line, got, "ba")
	}
}
