package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// linkIcons makes an object for links but those to anchors, painted in green,
// and notes the box the last one drew in.
func linkIcons(drawn *ui.Rect) *Options {
	return &Options{LinkIcon: func(dest string, size float32) (InlineObject, bool) {
		if strings.HasPrefix(dest, "#") {
			return InlineObject{}, false
		}
		return InlineObject{Width: size, Height: size * 0.8, Depth: size * 0.2, Draw: func(p *ui.Painter, r ui.Rect) {
			if drawn != nil {
				*drawn = r
			}
			p.Fill(r, style.RGB(0, 200, 0), 0)
		}}, true
	}}
}

func TestLinkIconAfterIndexReady(t *testing.T) {
	src := ui.NewSignal("See [docs](a.md) now\n")
	o := linkIcons(nil)
	icon := o.LinkIcon
	ready := false
	iconRev := ui.NewSignal(uint64(0))
	o.LinkIconRevision = iconRev.Get
	o.LinkIcon = func(dest string, size float32) (InlineObject, bool) {
		if !ready {
			return InlineObject{}, false
		}
		return icon(dest, size)
	}
	tt, _ := rvView(t, src, o)
	if !tt.HasText("See docs now") {
		t.Fatalf("索引完成前应只有文字：%q", tt.Texts())
	}
	ready = true
	iconRev.Set(1)
	tt.Frame()
	if !tt.HasText("See \uFFFC\u2060docs now") {
		t.Fatalf("索引完成后未更新文件图标：%q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// TestLinkIconCopy copies a link's icon, and the joiner after it, as
// nothing, as text and as Markdown, wherever the selection ends.
func TestLinkIconCopy(t *testing.T) {
	src := "See [docs](a.md) now\n"
	tt, st := rvView(t, ui.NewSignal(src), linkIcons(nil))
	text := "See \uFFFC\u2060docs now"
	if !tt.HasText(text) {
		t.Fatalf("no %q in %q", text, tt.Texts())
	}
	k := rvElemOf(t, st, 1)
	for _, c := range []struct {
		from, to int
		text, md string
	}{
		{0, 14, "See docs now", "See [docs](a.md) now"},
		{4, 10, "docs", "[docs](a.md)"}, // from the icon
		{5, 10, "docs", "[docs](a.md)"}, // from the joiner
		{6, 8, "do", "[do](a.md)"},      // within the text
		{0, 5, "See ", "See "},          // to the icon
		{4, 6, "", ""},                  // the icon alone
		{8, 14, "cs now", "[cs](a.md) now"},
	} {
		parts := []ui.SelectedText{rvPart(k, text, c.from, c.to)}
		if got := st.copyText(parts); got != c.text {
			t.Errorf("[%d,%d) as text %q, want %q", c.from, c.to, got, c.text)
		}
		if got := st.copyMarkdown(parts); got != c.md {
			t.Errorf("[%d,%d) as Markdown %q, want %q", c.from, c.to, got, c.md)
		}
	}
	if got := st.copyMarkdown(nil); got != src {
		t.Errorf("the document as Markdown %q, want %q", got, src)
	}
}

// TestLinkIconSelectAll copies the whole view without its icons.
func TestLinkIconSelectAll(t *testing.T) {
	src := "See [docs](a.md) now\n"
	tt, _ := rvView(t, ui.NewSignal(src), linkIcons(nil))
	r, ok := tt.Find("See \uFFFC\u2060docs now")
	if !ok {
		t.Fatalf("no text in %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: r.X + 2, Y: r.Y + r.H/2})
	tt.Command("selectAll")
	tt.Command("copy")
	if got, want := tt.Clipboard(), "See docs now"; got != want {
		t.Errorf("copied %q, want %q", got, want)
	}
	assertCleanTester(t, tt)
}

// TestLinkIconWraps keeps an icon on the line of the link's first word
// wherever the line ends, painted where it lays out, and inside the link:
// a click on it opens the link.
func TestLinkIconWraps(t *testing.T) {
	for n := range 40 {
		src := strings.Repeat("i", 2*n) + " aaaa bbbb cccc dddd [Supercali](x.md)\n"
		var icon ui.Rect
		var clicked string
		o := linkIcons(&icon)
		o.OnLink = func(url string) { clicked = url }
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(260)).Children(func() { View(src, o) })
		}, 300, 200)
		text := tt.Texts()[0]
		if !strings.Contains(text, "\uFFFC\u2060Supercali") {
			t.Fatalf("no link in %q", text)
		}
		r, _ := tt.Find(text)
		if icon.W == 0 || icon.Y < r.Y-1 || icon.Y+icon.H > r.Y+r.H+1 {
			t.Fatalf("n=%d: icon at %+v outside text at %+v", n, icon, r)
		}
		img := tt.Image()
		y := int(icon.Y + icon.H/2)
		if c := img.RGBAAt(int(icon.X+icon.W/2), y); c.G < 150 || c.R > 80 {
			t.Fatalf("n=%d: no icon painted at %+v: %v", n, icon, c)
		}
		ink := false
		for x := int(icon.X + icon.W + 2); x < int(icon.X+icon.W+30) && x < img.Bounds().Dx(); x++ {
			if c := img.RGBAAt(x, y); c.R < 200 && c.G < 200 {
				ink = true
			}
		}
		if !ink {
			t.Fatalf("n=%d: nothing after the icon on its line", n)
		}
		tt.ClickAt(ui.Point{X: icon.X + icon.W/2, Y: icon.Y + icon.H/2})
		if clicked != "x.md" {
			t.Fatalf("n=%d: a click on the icon opened %q", n, clicked)
		}
	}
}

// TestLinkIconNone leaves out icons where LinkIcon makes none, in code,
// and in links still being written.
func TestLinkIconNone(t *testing.T) {
	src := "[up](#top) and `[x](x.md)` and https://go.dev\n"
	tt, _ := rvView(t, ui.NewSignal(src), linkIcons(nil))
	if !tt.HasText("up") || !tt.HasText("\uFFFC\u2060https://go.dev") {
		t.Errorf("anchors or autolinks wrong in %q", tt.Texts())
	}
	for _, s := range tt.Texts() {
		if strings.Contains(s, "\uFFFC\u2060[x]") {
			t.Errorf("code has an icon in %q", s)
		}
	}
	stream := "See [do"
	o := linkIcons(nil)
	tt = ui.NewTester(func() { Stream(stream, false, o) }, 700, 300)
	for _, s := range tt.Texts() {
		if strings.ContainsRune(s, '\uFFFC') {
			t.Errorf("a pending link has an icon in %q", s)
		}
	}
	assertCleanTester(t, tt)
}

// TestLinkIconNil keeps links as they are without LinkIcon.
func TestLinkIconNil(t *testing.T) {
	src := "See [docs](a.md) now\n"
	tt, _ := rvView(t, ui.NewSignal(src), &Options{})
	if !tt.HasText("See docs now") {
		t.Errorf("text in %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// TestLinkIconUnifiedForCodeLinkAndBacktickLabel 验证反引号 CodeLink 与带图标的 [`file`](path)
// 均统一前置图标、去灰底、使用正文比例字体，且复制纯文本与 Markdown 时不泄露内部占位符。
func TestLinkIconUnifiedForCodeLinkAndBacktickLabel(t *testing.T) {
	th := &Theme{
		FontSize:       14,
		CodeFont:       "monospace",
		CodeBackground: style.RGB(230, 232, 236),
	}
	o := linkIcons(nil)
	o.Theme = func() *Theme { return th }
	o.CodeLink = func(code string) (string, bool) {
		if strings.HasSuffix(code, ".go") {
			return "file:" + code, true
		}
		return "", false
	}
	src := "Open `app.go` and [`main.go`](main.go) plus `plain`\n"
	tt, st := rvView(t, ui.NewSignal(src), o)
	wantVisible := "Open \uFFFC\u2060app.go and \uFFFC\u2060main.go plus plain"
	if !tt.HasText(wantVisible) {
		t.Fatalf("CodeLink 与反引号链接应统一前置图标：got=%q want=%q", tt.Texts(), wantVisible)
	}
	for _, label := range []string{"app.go", "main.go"} {
		sp := spanText(st, label)
		if sp == nil {
			t.Fatalf("未找到链接 span %q", label)
		}
		rs := style.Resolve(sp.Style)
		if rs.Background().IsSet() {
			t.Fatalf("%q 不应带行内代码灰底：bg=%+v", label, rs.Background())
		}
		if rs.Font() == th.CodeFont {
			t.Fatalf("%q 不应保留等宽字体：font=%q", label, rs.Font())
		}
	}
	plain := spanText(st, "plain")
	if plain == nil || !style.Resolve(plain.Style).Background().IsSet() {
		t.Fatalf("普通行内代码 plain 应保留灰底盒：sp=%+v", plain)
	}

	k := rvElemOf(t, st, 1)
	parts := []ui.SelectedText{rvPart(k, wantVisible, 0, len([]rune(wantVisible)))}
	if got, want := st.copyText(parts), "Open app.go and main.go plus plain"; got != want {
		t.Fatalf("纯文本复制不符：got=%q want=%q", got, want)
	}
	if got, want := st.copyMarkdown(parts), strings.TrimSuffix(src, "\n"); got != want {
		t.Fatalf("Markdown 复制不符：got=%q want=%q", got, want)
	}
	assertCleanTester(t, tt)
}
