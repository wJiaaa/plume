package markdown

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestViewAnchorInitialAndRepeated(t *testing.T) {
	scroll := ui.NewScrollState()
	anchor := ui.NewSignal("#target")
	o := Options{Anchor: anchor.Get}
	source := ui.NewSignal("# Intro\n\n" + strings.Repeat("A paragraph before the destination.\n\n", 30) + "# Target\n\nDestination.\n")
	var v *ViewElement
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			v = View(source, &o)
		})
	}, 400, 160)
	tt.Advance(time.Second)
	if scroll.Y() <= 0 {
		t.Fatal("initial anchor did not reveal the heading")
	}
	scroll.ScrollTo(0, 0)
	tt.Advance(time.Second)
	if scroll.Y() != 0 {
		t.Fatalf("unchanged anchor kept forcing scroll: %g", scroll.Y())
	}
	v.ScrollToAnchor("#target")
	tt.Advance(time.Second)
	if scroll.Y() <= 0 {
		t.Fatal("ScrollToAnchor did not repeat the same anchor jump")
	}
	scroll.ScrollTo(0, 0)
	tt.Advance(time.Second)
	source.Set("# Another document\n\n" + strings.Repeat("Different text before the target.\n\n", 20) + "# Target\n\nNew destination.\n")
	tt.Advance(time.Second)
	if scroll.Y() <= 0 {
		t.Fatal("a replacement document did not apply the same anchor")
	}
	assertCleanTester(t, tt)
}

// TestViewOnLinkSetsAnchor checks that OnLink keeps getting #a-heading
// links, and scrolls the view to the heading by setting Anchor.
func TestViewOnLinkSetsAnchor(t *testing.T) {
	scroll := ui.NewScrollState()
	anchor := ui.NewSignal("")
	var clicked []string
	o := Options{
		Anchor: anchor.Get,
		OnLink: func(dest string) {
			clicked = append(clicked, dest)
			if strings.HasPrefix(dest, "#") {
				anchor.Set(dest)
			}
		},
	}
	source := "[Jump](#target) [File](next.md)\n\n" + strings.Repeat("A paragraph before the destination.\n\n", 30) + "# Target\n\nDestination.\n"
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			View(source, &o)
		})
	}, 400, 160)
	clickLink(t, tt, "File")
	clickLink(t, tt, "Jump")
	tt.Advance(time.Second)
	if len(clicked) != 2 || clicked[0] != "next.md" || clicked[1] != "#target" {
		t.Fatalf("OnLink got %q, want next.md and #target", clicked)
	}
	if scroll.Y() <= 0 {
		t.Fatal("the anchor OnLink set did not reveal its heading")
	}
	if len(tt.OpenedURLs()) != 0 {
		t.Fatalf("links escaped to the system opener: %q", tt.OpenedURLs())
	}
	assertCleanTester(t, tt)
}

// blockIDs is an Options.AnchorBlock that finds what an anchor of
// Obsidian's names, ^block-id: the paragraph ending in it, or, for one
// ending in "-item", that paragraph's list item, and a table's cell
// ending in it. It notes the names it is asked for, and returns -1 for
// others.
func blockIDs(asked *[]string) func(d *parser.Document, name string) int {
	return func(d *parser.Document, name string) int {
		*asked = append(*asked, name)
		if !strings.HasPrefix(name, "^") {
			return -1
		}
		for i := 1; i < d.Len(); i++ {
			b := d.Block(i)
			if (b.Kind == parser.Paragraph || b.Kind == parser.TableCell) && strings.HasSuffix(parser.PlainText(d.Inlines(i)), " "+name) {
				if strings.HasSuffix(name, "-item") {
					return b.Parent
				}
				return i
			}
		}
		return -1
	}
}

// anchorView builds source in a view of 400 by 160 that scrolls, and
// returns the Tester, its ViewElement, whether it shows text s whole, and a
// function that scrolls back to the top, where it shows none of the anchors' blocks.
func anchorView(t *testing.T, source *ui.Signal[string], o *Options) (*ui.Tester, *ViewElement, func(s string) bool, func()) {
	scroll := ui.NewScrollState()
	var v *ViewElement
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			v = View(source, o)
		})
	}, 400, 160)
	tt.Advance(time.Second)
	shows := func(s string) bool {
		r, ok := tt.Find(s)
		return ok && r.Y >= 0 && r.Y+r.H <= 160
	}
	return tt, v, shows, func() {
		t.Helper()
		scroll.ScrollTo(0, 0)
		tt.Advance(time.Second)
		if !shows("Before.") {
			t.Fatal("the view did not scroll back to the top")
		}
	}
}

// TestAnchorBlockScrollsToABlock checks that Anchor scrolls to the
// paragraph AnchorBlock finds, given the anchor without its "#", to the
// list item and to the table of a cell it finds, and to the heading of the
// slug when it finds nothing or answers a block the document does not have.
func TestAnchorBlockScrollsToABlock(t *testing.T) {
	var asked []string
	anchor := ui.NewSignal("#^para")
	o := Options{Anchor: anchor.Get, AnchorBlock: blockIDs(&asked)}
	source := ui.NewSignal("Before.\n\n" + strings.Repeat("Before.\n\n", 30) + "Destination. ^para\n\n" +
		strings.Repeat("Between.\n\n", 30) + "- first\n- far away ^far-item\n\n" +
		strings.Repeat("Between.\n\n", 30) + "| a | b |\n|---|---|\n| 1 | cell ^cell |\n\n" +
		strings.Repeat("Between.\n\n", 30) + "# Target\n\n" + strings.Repeat("After.\n\n", 30))
	tt, v, shows, top := anchorView(t, source, &o)
	if !shows("Destination. ^para") {
		t.Error("Anchor did not scroll to the paragraph AnchorBlock found")
	}
	if len(asked) != 1 || asked[0] != "^para" {
		t.Errorf("AnchorBlock was asked for %q, want ^para", asked)
	}
	for _, a := range []struct{ name, text string }{
		{"^far-item", "far away ^far-item"},
		{"^cell", "cell ^cell"},
		{"#target", "Target"},
		{"^para", "Destination. ^para"},
	} {
		top()
		anchor.Set(a.name)
		tt.Advance(time.Second)
		if !shows(a.text) {
			t.Errorf("Anchor %q did not scroll to %q", a.name, a.text)
		}
	}
	// Blocks the document does not have, the root among them, leave the
	// heading of the slug.
	for _, i := range []int{0, -2, 1} {
		o.AnchorBlock = func(d *parser.Document, name string) int {
			if i > 0 {
				return d.Len() + i - 1
			}
			return i
		}
		top()
		v.ScrollToAnchor("target")
		tt.Advance(time.Second)
		if !shows("Target") {
			t.Errorf("AnchorBlock answering %d did not leave the heading", i)
		}
	}
	assertCleanTester(t, tt)
}

// TestAnchorBlockFollowsLinks checks that links to #an-anchor the view
// follows itself go where AnchorBlock says, or to a heading.
func TestAnchorBlockFollowsLinks(t *testing.T) {
	var asked []string
	o := Options{AnchorBlock: blockIDs(&asked)}
	source := ui.NewSignal("[Block](#^para) and [Heading](#target)\n\nBefore.\n\n" + strings.Repeat("Before.\n\n", 30) +
		"Destination. ^para\n\n" + strings.Repeat("Between.\n\n", 30) + "# Target\n\n" + strings.Repeat("After.\n\n", 30))
	for _, link := range []struct{ text, name, shows string }{
		{"Block", "^para", "Destination. ^para"},
		{"Heading", "target", "Target"},
	} {
		asked = nil
		tt, _, shows, _ := anchorView(t, source, &o)
		clickLink(t, tt, link.text)
		tt.Advance(time.Second)
		if !shows(link.shows) || len(asked) != 1 || asked[0] != link.name {
			t.Errorf("%s: AnchorBlock asked for %q, shows %q: %v", link.text, asked, link.shows, shows(link.shows))
		}
		if len(tt.OpenedURLs()) != 0 {
			t.Errorf("%s: links escaped to the system opener: %q", link.text, tt.OpenedURLs())
		}
		assertCleanTester(t, tt)
	}
}

func TestInlineHTMLAnchorHiddenAndPreservesUnrecognizedTags(t *testing.T) {
	const src = "# 1. 背景与目标<a id=\"goals\"></a>\n\n" +
		"## 2. Scope <a name='scope'></a>\n\n" +
		"Paragraph with <a id=\"inline\"></a>anchor, <a name=bare/>self-closing, " +
		"<a ID=\"upper\" NAME=\"alt\">wrapped</a>, " +
		"<a hidden id=\"bool-attr\"></a>bool, " +
		"<a title=\"a>b\" id=\"gt-attr\"></a>gt, and " +
		"<a id=\"a&amp;b\"></a>entity.\n\n" +
		"Keep link: <a href=\"https://example.com\">docs</a> and " +
		"<a id=\"with-href\" href=\"https://example.com\">both</a> and " +
		"<a>plain</a> and <a data-id=\"not-anchor\">data</a> and stray </a>.\n\n" +
		"| Col |\n| --- |\n| Cell <a id=\"cell\"></a>text |\n"

	tt := ui.NewTester(func() { View(src, &Options{}) }, 1200, 800)
	defer tt.Close()
	tt.Frame()
	got := tt.Texts()

	for _, want := range []string{
		"1. 背景与目标",
		"2. Scope ",
		"Paragraph with anchor, self-closing, wrapped, bool, gt, and entity.",
		"Keep link: <a href=\"https://example.com\">docs</a> and <a id=\"with-href\" href=\"https://example.com\">both</a> and <a>plain</a> and <a data-id=\"not-anchor\">data</a> and stray </a>.",
		"Cell text",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, s := range got {
		for _, forbidden := range []string{`id="goals"`, `name='scope'`, `id="inline"`, `name=bare`, `ID="upper"`, `id="bool-attr"`, `id="gt-attr"`, `id="a&amp;b"`, `id="cell"`} {
			if strings.Contains(s, forbidden) {
				t.Errorf("rendered text %q still contains raw anchor tag %q", s, forbidden)
			}
		}
	}
	assertCleanTester(t, tt)
}

func TestHTMLAnchorBlockHiddenByDefaultAndPassedToHTMLHook(t *testing.T) {
	const src = "<a id=\"top\"></a>\n\n" +
		"## Top\n\n" +
		"<a name=\"mid\"/>\n\n" +
		"<a id=\"split\">\n</a>\n\n" +
		"<a id=\"multi-1\"></a>\n<a name=\"multi-2\"></a>\n\n" +
		"After.\n\n" +
		"<a id=\"inline-body\">inline kept</a>\n\n" +
		"<a id=\"visible-block\">\nkept block\n</a>\n"

	tt := ui.NewTester(func() { View(src, &Options{}) }, 800, 600)
	defer tt.Close()
	tt.Frame()
	got := tt.Texts()
	for _, want := range []string{"Top", "After.", "inline kept", "<a id=\"visible-block\">\nkept block\n</a>"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, s := range got {
		for _, hidden := range []string{`id="top"`, `name="mid"`, `id="split"`, `id="multi-1"`, `name="multi-2"`, `id="inline-body"`} {
			if strings.Contains(s, hidden) {
				t.Errorf("anchor tag %q should be hidden, got %q", hidden, got)
			}
		}
	}
	assertCleanTester(t, tt)

	var custom []string
	tt2 := ui.NewTester(func() {
		View(src, &Options{
			HTML: func(raw string) {
				custom = append(custom, raw)
				ui.Text("custom:" + raw)
			},
		})
	}, 800, 600)
	defer tt2.Close()
	tt2.Frame()
	for _, want := range []string{`<a name="mid"/>`, "<a id=\"split\">\n</a>"} {
		if !slices.Contains(custom, want) {
			t.Errorf("Options.HTML did not receive %q; got %q", want, custom)
		}
	}
	assertCleanTester(t, tt2)

	const hookSrc = "<a id=\"top\"></a>\n\n<a name=\"block\"/>\n\n## Top\n"
	tt3 := ui.NewTester(func() {
		View(hookSrc, &Options{
			Block: func(*parser.Document, int) bool { return false },
		})
	}, 800, 400)
	defer tt3.Close()
	tt3.Frame()
	for _, s := range tt3.Texts() {
		if strings.Contains(s, `id="top"`) || strings.Contains(s, `name="block"`) {
			t.Fatalf("empty anchor block shown when Options.Block falls back: %q", tt3.Texts())
		}
	}
	assertCleanTester(t, tt3)
}

func TestHeadingSlugStripsConsumedHTMLTags(t *testing.T) {
	const src = "# 1. 背景与目标<a id=\"goals\"></a>\n\n" +
		"## 2. Scope <a name=\"scope\"></a>\n\n" +
		"## Use <code>go test</code> and <b>bold</b>\n\n" +
		"## Slice<T>\n"
	d := parser.Parse(src)
	var got []string
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind == parser.Heading {
			got = append(got, Slug(headingText(d.Inlines(i))))
		}
	}
	want := []string{"1-背景与目标", "2-scope", "use-go-test-and-bold", "slicet"}
	if !slices.Equal(got, want) {
		t.Fatalf("heading slugs = %q, want %q", got, want)
	}
}

func TestHTMLAnchorNavigationPrecedenceStreamingAndCopy(t *testing.T) {
	filler := strings.Repeat("Filler paragraph.\n\n", 20)
	src := "Before.\n\n" +
		"[To goals](#goals)\n\n" +
		"<!-- <a id=\"commented\"></a> -->\n\n" +
		filler +
		"## 1. 背景与目标<a id=\"goals\" name=\"目标\"></a>\n\n" +
		filler +
		"## 2. Scope<a name=\"scope\"></a>\n\n" +
		filler +
		"Middle <a id=\"mid-para\"></a>paragraph target.\n\n" +
		filler +
		"<a id=\"above-section\"></a>\n\n" +
		"## Above Section Target\n\n" +
		filler +
		"<a name=\"self-close\"/>\n\n" +
		"## Self Close Target\n\n" +
		filler +
		"> <a id=\"in-quote\"></a>\n>\n> Quoted target.\n\n" +
		filler +
		"| Name | Note |\n| --- | --- |\n| Row1 | <a id=\"cell-id\"></a>Table target |\n\n" +
		filler +
		"Last visible paragraph.\n\n" +
		"<a id=\"at-end\"></a>\n"

	source := ui.NewSignal(src)
	tt, v, shows, top := anchorView(t, source, &Options{})
	defer tt.Close()

	for _, tc := range []struct{ anchor, shows string }{
		{"goals", "1. 背景与目标"},
		{"#GOALS", "1. 背景与目标"},
		{"目标", "1. 背景与目标"},
		{"1-背景与目标", "1. 背景与目标"},
		{"scope", "2. Scope"},
		{"mid-para", "Middle paragraph target."},
		{"above-section", "Above Section Target"},
		{"self-close", "Self Close Target"},
		{"in-quote", "Quoted target."},
		{"cell-id", "Table target"},
		{"at-end", "Last visible paragraph."},
	} {
		top()
		if !v.ScrollToAnchor(tc.anchor) {
			t.Errorf("ScrollToAnchor(%q) = false, want true", tc.anchor)
			continue
		}
		tt.Advance(time.Second)
		if !shows(tc.shows) {
			t.Errorf("ScrollToAnchor(%q) did not reveal %q", tc.anchor, tc.shows)
		}
	}

	top()
	clickLink(t, tt, "To goals")
	tt.Advance(time.Second)
	if !shows("1. 背景与目标") {
		t.Error("clicking [To goals](#goals) did not scroll to HTML anchor")
	}
	for _, unknown := range []string{"commented", "not-there"} {
		if v.ScrollToAnchor(unknown) {
			t.Errorf("ScrollToAnchor(%q) = true, want false", unknown)
		}
	}
	assertCleanTester(t, tt)

	// AnchorBlock 优先级高于 HTML 锚点。
	overrideSrc := ui.NewSignal("Before.\n\nOverride target.\n\n" + filler + "## Heading<a id=\"custom\"></a>\n")
	overrideOpts := &Options{
		AnchorBlock: func(d *parser.Document, name string) int {
			if name != "custom" {
				return -1
			}
			for i := 1; i < d.Len(); i++ {
				if d.Block(i).Kind == parser.Paragraph && strings.Contains(d.Lines(i), "Override target.") {
					return i
				}
			}
			return -1
		},
	}
	ttOver, vOver, showsOver, _ := anchorView(t, overrideSrc, overrideOpts)
	defer ttOver.Close()
	if !vOver.ScrollToAnchor("custom") {
		t.Fatal("ScrollToAnchor(custom) returned false")
	}
	ttOver.Advance(time.Second)
	if !showsOver("Override target.") {
		t.Fatal("AnchorBlock did not take precedence over HTML anchor")
	}
	assertCleanTester(t, ttOver)

	// 流式场景：独立空锚点先抵达，待后续可见标题抵达后自动滚动到位。
	streamText := ui.NewSignal("# Intro\n\n" + strings.Repeat("Before.\n\n", 30))
	streamScroll := ui.NewScrollState()
	var sv *ViewElement
	ttStream := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(streamScroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			sv = Stream(streamText, false, &Options{Reveal: &Reveal{Unit: AtOnce, Fade: -1}})
		})
	}, 400, 160)
	defer ttStream.Close()
	ttStream.Advance(time.Second)
	if sv.ScrollToAnchor("later") {
		t.Fatal("ScrollToAnchor found anchor before it streamed in")
	}
	streamText.Set(streamText.Peek() + "<a id=\"later\"></a>\n\n")
	ttStream.Advance(time.Second)
	streamText.Set(streamText.Peek() + "## Arrived Heading\n\nBody.\n")
	ttStream.Advance(time.Second)
	if r, ok := ttStream.Find("Arrived Heading"); !ok || r.Y < -0.01 || r.Y+r.H > 160.01 {
		t.Fatalf("streaming HTML anchor did not scroll to following heading: rect=%+v ok=%v", r, ok)
	}
	assertCleanTester(t, ttStream)

	// 复制可见文本与 HTML 不泄露原始锚点标签。
	const copySrc = "## 1. 背景与目标<a id=\"goals\"></a>\n\nBody <a id=\"mid\"></a>text.\n"
	ttCopy := ui.NewTester(func() { View(copySrc, &Options{}) }, 800, 400)
	defer ttCopy.Close()
	ttCopy.Frame()
	r, ok := ttCopy.Find("1. 背景与目标")
	if !ok {
		t.Fatalf("heading not found in %q", ttCopy.Texts())
	}
	ttCopy.ClickAt(ui.Point{X: r.X + 2, Y: r.Y + r.H/2})
	ttCopy.Command("selectAll")
	ttCopy.Command("copy")
	if got := ttCopy.Clipboard(); got != "1. 背景与目标\n\nBody text." {
		t.Errorf("copied text = %q, want %q", got, "1. 背景与目标\n\nBody text.")
	}
	d := ttCopy.ClipboardData()
	if htmlBytes, err := d.Read(transfer.HTML); err != nil || !strings.Contains(string(htmlBytes), "1. 背景与目标") {
		t.Errorf("copied HTML = %q (%v)", htmlBytes, err)
	}
	assertCleanTester(t, ttCopy)
}
