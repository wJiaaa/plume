package markdown

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const sample = "# Title\n\nSome **bold** and a [link](https://go.dev), `code`.\n\n" +
	"- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```go\nfunc main() {}\n```\n\nLast [bad](javascript:alert(1)) one.\n"

func TestViewShows(t *testing.T) {
	tt := ui.NewTester(func() { View(sample, nil) }, 600, 800)
	for _, s := range []string{"Title", "Some bold and a link, code.", "one", "two", "a", "b", "1", "2", "func main() {}", "Copy", "go"} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	assertCleanTester(t, tt)
}

func TestViewLinks(t *testing.T) {
	tt := ui.NewTester(func() { View(sample, nil) }, 600, 800)
	clickLink(t, tt, "link")
	clickLink(t, tt, "bad")
	if got := tt.OpenedURLs(); !slices.Equal(got, []string{"https://go.dev"}) {
		t.Errorf("opened %q", got)
	}
	assertCleanTester(t, tt)

	var clicked []string
	o := &Options{OnLink: func(url string) { clicked = append(clicked, url) }}
	tt = ui.NewTester(func() { View(sample, o) }, 600, 800)
	clickLink(t, tt, "bad")
	if !slices.Equal(clicked, []string{"javascript:alert(1)"}) || len(tt.OpenedURLs()) > 0 {
		t.Errorf("OnLink got %q, opened %q", clicked, tt.OpenedURLs())
	}
	assertCleanTester(t, tt)
}

// TestViewTableHeaderLinks reaches a link in a table's header, which
// shows what is inside it as a cell does, still named by its text.
func TestViewTableHeaderLinks(t *testing.T) {
	src := "| [Name](https://go.dev) | Size |\n|---|---|\n| a.txt | 1 KB |\n"
	tt := ui.NewTester(func() { View(src, nil) }, 600, 400)
	for _, name := range []string{"Name", "Size"} {
		if _, ok := tt.AccessByRole(ui.RoleColumnHeader, name); !ok {
			t.Errorf("no column header named %q", name)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, "Name"); !ok {
		t.Error("the header's link is not in the tree")
	}
	assertCleanTester(t, tt)
}

func TestViewCopyButton(t *testing.T) {
	tt := ui.NewTester(func() { View(sample, nil) }, 600, 800)
	if err := tt.Click("Copy code"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "func main() {}\n" {
		t.Errorf("copied %q", got)
	}
	if !tt.HasText("Copied") {
		t.Errorf("no Copied in %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestViewCopySelection(t *testing.T) {
	src := "# Title\n\nFirst **para**.\n\n- one\n- two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"
	tt := ui.NewTester(func() { View(src, nil) }, 600, 800)
	r, _ := tt.Find("First para.")
	tt.ClickAt(ui.Point{X: r.X + 2, Y: r.Y + r.H/2})
	tt.Command("selectAll")
	tt.Command("copy")
	want := "Title\n\nFirst para.\n\none\ntwo\n\na\tb\n1\t2"
	if got := tt.Clipboard(); got != want {
		t.Errorf("copied %q, want %q", got, want)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyC)
	if got := tt.Clipboard(); got != strings.TrimSuffix(src, "\n") {
		t.Errorf("copied as Markdown %q, want %q", got, src)
	}
	assertCleanTester(t, tt)
}

func TestViewCopyMarkdownPartial(t *testing.T) {
	src := "Some **bold text**"
	tt := ui.NewTester(func() { View(src, nil) }, 600, 400)
	r, _ := tt.Find("Some bold text")
	w := float32(50) // within "bold", in the system font of 14 DIPs
	y := r.Y + r.H/2
	tt.Drag(ui.Point{X: r.X + w, Y: y}, ui.Point{X: r.X + r.W - 2, Y: y})
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyC)
	got := tt.Clipboard()
	if !strings.HasPrefix(got, "**") || !strings.HasSuffix(got, "text**") || strings.Contains(got, "Some") {
		t.Errorf("copied as Markdown %q, want the end of the strong text, completed", got)
	}
	assertCleanTester(t, tt)
}

// testdata returns a document of the parser's tests.
func testdata(t testing.TB, name string) string {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestStreamMatchesView streams a document a character at a time into
// Stream and checks it shows as View shows it whole.
func TestStreamMatchesView(t *testing.T) {
	src := testdata(t, "extras.md")
	o := &Options{Reveal: &Reveal{Unit: AtOnce}}
	text := ui.NewSignal("")
	done := ui.NewSignal(false)
	tt := ui.NewTester(func() { Stream(text, done, o) }, 700, 3000)
	for i := 0; i < len(src); {
		_, n := utf8.DecodeRuneInString(src[i:])
		i += n
		text.Set(src[:i])
		if i%7 == 0 {
			tt.Frame()
		}
	}
	done.Set(true)
	tt.Frame()
	whole := ui.NewTester(func() { View(src, o) }, 700, 3000)
	if got, want := tt.Texts(), whole.Texts(); !slices.Equal(got, want) {
		t.Errorf("streamed shows\n%q\nwhole shows\n%q", got, want)
	}
	assertCleanTester(t, tt)
}

// TestRevealPaces checks that text streamed in a burst comes in over
// frames, and all of it once the stream is done.
func TestRevealPaces(t *testing.T) {
	text := ui.NewSignal("")
	done := ui.NewSignal(false)
	o := &Options{}
	tt := ui.NewTester(func() { Stream(text, done, o) }, 600, 400)
	full := strings.Repeat("word ", 200)
	text.Set(full)
	tt.Frame()
	first := strings.Join(tt.Texts(), "")
	if len(first) >= len(full)-1 {
		t.Fatalf("a burst showed at once: %d of %d bytes", len(first), len(full))
	}
	tt.Advance(60 * time.Millisecond)
	if second := strings.Join(tt.Texts(), ""); len(second) <= len(first) {
		t.Fatalf("no more text after a while: %d then %d bytes", len(first), len(second))
	}
	done.Set(true)
	for range 100 {
		tt.Advance(20 * time.Millisecond)
		if strings.Join(tt.Texts(), "") == strings.TrimSpace(full) {
			assertCleanTester(t, tt)
			return
		}
	}
	t.Errorf("not all text showed: %d of %d bytes", len(strings.Join(tt.Texts(), "")), len(full))
}

// TestSelectionSurvivesStreaming selects text of a reply as more of it
// streams in.
func TestSelectionSurvivesStreaming(t *testing.T) {
	text := ui.NewSignal("First paragraph here.\n\nSecond one is being")
	o := &Options{Reveal: &Reveal{Unit: AtOnce}}
	tt := ui.NewTester(func() { Stream(text, false, o) }, 600, 400)
	r, _ := tt.Find("First paragraph here.")
	tt.ClickAt(ui.Point{X: r.X + 2, Y: r.Y + r.H/2})
	tt.Command("selectAll")
	text.Set(text.Peek() + " written, word by word.")
	tt.Frame()
	tt.Command("copy")
	if got := tt.Clipboard(); !strings.HasPrefix(got, "First paragraph here.\n\nSecond one is being") {
		t.Errorf("copied %q after streaming", got)
	}
	assertCleanTester(t, tt)
}

func TestThemeOverrides(t *testing.T) {
	th := &Theme{Link: style.RGB(255, 0, 0), FontSize: 20}
	def := DefaultTheme(ui.LightTheme())
	got := resolve(th, def)
	if got.Link != th.Link || got.FontSize != 20 || got.Text != def.Text || got.Headings[0].Size != def.Headings[0].Size {
		t.Errorf("resolved %+v", got)
	}
}

// TestThemeLinkSpans checks that Theme.LinkWeight lifts link text, code
// in a link too, which keeps the code face and wash, and leaves text
// outside links alone.
func TestThemeLinkSpans(t *testing.T) {
	o := &Options{Theme: func() *Theme { return &Theme{LinkWeight: 500} }}
	th := resolve(o.Theme(), DefaultTheme(ui.LightTheme()))
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = View("Read [the `x.go` docs](https://example.com) and `y.go`.", o)
	}, 400, 100)
	link := spanText(v.st, "the ")
	linkCode := spanText(v.st, "x.go")
	code := spanText(v.st, "y.go")
	if link == nil || linkCode == nil || code == nil {
		t.Fatalf("link or code span missing in %+v", inlineSpans(v.st))
	}
	rl, rlc, rc := style.Resolve(link.Style), style.Resolve(linkCode.Style), style.Resolve(code.Style)
	if int(rl.FontWeight()) != th.LinkWeight {
		t.Errorf("link text weighs %d, want %d", rl.FontWeight(), th.LinkWeight)
	}
	if rlc.Font() != th.CodeFont || rlc.Background() != th.CodeBackground || int(rlc.FontWeight()) != th.LinkWeight {
		t.Errorf("code in a link shows %+v, want the code face and wash at %d", *linkCode, th.LinkWeight)
	}
	if rc.Font() != th.CodeFont || rc.Background() != th.CodeBackground || int(rc.FontWeight()) == th.LinkWeight {
		t.Errorf("code outside a link shows %+v, want the code face and wash at its own weight", *code)
	}
	assertCleanTester(t, tt)
}

// TestThemeLink checks that links draw in Theme.Link, not the window
// theme's accent.
func TestThemeLink(t *testing.T) {
	o := &Options{Theme: func() *Theme { return &Theme{Link: style.RGB(255, 0, 0)} }}
	tt := ui.NewTester(func() { View("plain [a link](https://example.com)", o) }, 300, 80)
	img := tt.Image()
	acc := ui.LightTheme().Accent
	reds, accent := 0, 0
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			r, g, b = r>>8, g>>8, b>>8
			if r > 200 && g < 60 && b < 60 {
				reds++
			}
			if r == uint32(acc.R) && g == uint32(acc.G) && b == uint32(acc.B) {
				accent++
			}
		}
	}
	if reds == 0 || accent > 0 {
		t.Errorf("%d pixels in Theme.Link, %d in the window theme's accent", reds, accent)
	}
	assertCleanTester(t, tt)
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"Hello, World!": "hello-world", "API v2 — notes": "api-v2--notes", "foo_bar-baz": "foo_bar-baz"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestFadeOrder checks that text revealed later is more transparent.
func TestFadeOrder(t *testing.T) {
	now := time.Now()
	rs := revealState{Marks: []revealMark{{At: 0, T: now.Add(-250 * time.Millisecond)}, {At: 5, T: now.Add(-150 * time.Millisecond)}, {At: 8, T: now.Add(-20 * time.Millisecond)}}}
	f := rs.FadeAt(now, false, nil)
	a, b, c := f(1), f(6), f(9)
	if !(a > b && b > c) {
		t.Errorf("opacities %v %v %v, want decreasing", a, b, c)
	}
	if f(100) != c {
		t.Errorf("text after the last mark: %v", f(100))
	}
}

// TestFadeReplayed streams anew, a paragraph at a time, text the view
// showed whole, and checks that the text fades in all the same.
func TestFadeReplayed(t *testing.T) {
	const src = "First paragraph here.\n\n1. An item\n2. Another\n\nLast one.\n"
	text := ui.NewSignal(src)
	done := ui.NewSignal(true)
	o := &Options{Reveal: &Reveal{Unit: ByParagraph}}
	var v *ViewElement
	tt := ui.NewTester(func() { v = Stream(text, done, o) }, 600, 400)
	text.Set("")
	done.Set(false)
	tt.Frame()
	text.Set(src)
	tt.Frame()
	faded := false
	for range 20 {
		tt.Advance(10 * time.Millisecond)
		for _, sp := range inlineSpans(v.st) {
			col := style.Resolve(sp.Style).TextColor()
			faded = faded || col.IsSet() && col.A > 0 && col.A < 200
		}
	}
	if !faded {
		t.Error("text streamed again did not fade in")
	}
	assertCleanTester(t, tt)
}

// TestRevealCJKByWord streams Chinese in bursts, as a model's replies
// come over a network: ByWord shows it a character or two at a time, not
// each burst at once, as it shows English a word at a time (#668).
func TestRevealCJKByWord(t *testing.T) {
	zh := []rune(strings.Repeat("今天天气很好，我们去公园散步，看到了很多鸟在树上唱歌。", 4))
	const burst = 30
	text := ui.NewSignal("")
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(10)).Children(func() {
			Stream(text, false, &Options{})
		})
	}, 600, 400)
	tt.Frame()
	shown, steps, biggest := 0, 0, 0
	for fed, frame := 0, 0; shown < len(zh) && frame < 600; frame++ {
		if frame%12 == 0 && fed < len(zh) {
			fed = min(fed+burst, len(zh))
			text.Set(string(zh[:fed]))
		}
		tt.Frame()
		if n := utf8.RuneCountInString(strings.Join(tt.Texts(), "")); n != shown {
			steps, biggest, shown = steps+1, max(biggest, n-shown), n
		}
	}
	if shown != len(zh) {
		t.Fatalf("showed %d of %d runes", shown, len(zh))
	}
	t.Logf("%d visible changes, the largest %d runes", steps, biggest)
	if biggest > 4 || steps < len(zh)/4 {
		t.Errorf("%d visible changes, the largest %d runes: CJK came in bursts", steps, biggest)
	}
	assertCleanTester(t, tt)
}

func TestRevealBySentence(t *testing.T) {
	text := ui.NewSignal("")
	done := ui.NewSignal(false)
	o := &Options{Reveal: &Reveal{Unit: BySentence, CatchUp: time.Millisecond}}
	tt := ui.NewTester(func() { Stream(text, done, o) }, 600, 400)
	full := "First sentence here. Second one is still"
	text.Set(full)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	if got := strings.Join(tt.Texts(), ""); got != "First sentence here." {
		t.Errorf("streaming shows %q", got)
	}
	done.Set(true)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	if got := strings.Join(tt.Texts(), ""); got != full {
		t.Errorf("done, shows %q", got)
	}
	assertCleanTester(t, tt)
}

// TestNoUntrackedOwnedWritesOrStaticEffects streams a full document with all block kinds
// and verifies zero Untracked reads, zero OwnedWrites, and zero StaticEffects.
func TestNoUntrackedOwnedWritesOrStaticEffects(t *testing.T) {
	src := ui.NewSignal("")
	done := ui.NewSignal(false)
	tt := ui.NewTester(func() { Stream(src, done, &Options{Reveal: &Reveal{Unit: AtOnce}}) }, 600, 2000)
	full := testdata(t, "extras.md")
	for i := 1; i <= len(full); i += 13 {
		src.Set(full[:i])
		tt.Frame()
	}
	src.Set(full)
	done.Set(true)
	tt.Frame()
	assertCleanTester(t, tt)
}

// TestViewCancelsTimers verifies unmounting cleans up reveal and code-copy timers.
func TestViewCancelsTimers(t *testing.T) {
	text := ui.NewSignal("")
	shown := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(shown, func() { Stream(text, false, &Options{}) })
	}, 600, 400)
	text.Set("```go\nx := 1\n```\n\n" + strings.Repeat("word ", 60))
	tt.Advance(16 * time.Millisecond)
	if err := tt.Click("Copy code"); err != nil {
		t.Fatal(err)
	}
	if tt.Timers() < 2 {
		t.Fatalf("%d timers set while streaming and copied", tt.Timers())
	}
	shown.Set(false)
	tt.Frame()
	if n := tt.Timers(); n != 0 {
		t.Errorf("the view left %d timers set", n)
	}
	assertCleanTester(t, tt)
}
