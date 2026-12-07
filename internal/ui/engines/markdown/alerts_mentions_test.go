package markdown

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestViewAlert(t *testing.T) {
	tt := ui.NewTester(func() { View("> [!WARNING]\n> Mind the gap.", nil) }, 600, 400)
	for _, s := range []string{"Warning", "Mind the gap."} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText("[!WARNING]") {
		t.Errorf("the marker shows: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
	// A marker alone in its paragraph shows nothing either.
	tt = ui.NewTester(func() { View("> [!TIP]\n>\n> - one", nil) }, 600, 400)
	if !tt.HasText("Tip") || tt.HasText("[!TIP]") {
		t.Errorf("got %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

// resolver knows octocat and issue 12 of the document's repository, as
// paths of the app, and whom it knows once told via a reactive signal.
type resolver struct {
	known *ui.Signal[[]string]
	on    *ui.Signal[bool]
}

func (r *resolver) resolve(in parser.Inline) (string, bool) {
	if r.on != nil && !r.on.Get() {
		return "", false
	}
	switch in.Kind {
	case parser.Mention:
		if slices.Contains(r.known.Get(), in.Login()) {
			return "/users/" + in.Login(), true
		}
	case parser.Reference:
		if repo, n := in.Ref(); repo == "" && n == 12 {
			return "/pulls/12", true
		}
	}
	return "", false
}

func TestViewMentions(t *testing.T) {
	r := &resolver{known: ui.NewSignalFunc([]string{"octocat"}, slices.Equal)}
	var opened []string
	o := &Options{Resolve: r.resolve, OnLink: func(url string) { opened = append(opened, url) }}
	src := "Thanks @octocat and @nobody, see #12 and #13."
	tt := ui.NewTester(func() { View(src, o) }, 600, 400)
	for _, s := range []string{"@octocat", "#12"} {
		clickLink(t, tt, s)
	}
	if !slices.Equal(opened, []string{"/users/octocat", "/pulls/12"}) {
		t.Errorf("opened %q", opened)
	}
	// Those it does not know stay text.
	if _, ok := tt.AccessByRole(ui.RoleLink, "@nobody"); ok {
		t.Error("@nobody is a link")
	}
	// Once the app knows them, they link.
	r.known.Set([]string{"octocat", "nobody"})
	tt.Frame()
	clickLink(t, tt, "@nobody")
	if opened[len(opened)-1] != "/users/nobody" {
		t.Errorf("@nobody once known: opened %q", opened)
	}
	assertCleanTester(t, tt)

	// Enabling and disabling Resolve reactively turns mentions into links and back to text.
	r2 := &resolver{known: ui.NewSignalFunc([]string{"octocat"}, slices.Equal), on: ui.NewSignal(false)}
	o2 := &Options{Resolve: r2.resolve, OnLink: o.OnLink}
	tt = ui.NewTester(func() { View(src, o2) }, 600, 400)
	if _, ok := tt.AccessByRole(ui.RoleLink, "@octocat"); ok {
		t.Error("@octocat is a link while disabled")
	}
	r2.on.Set(true)
	tt.Frame()
	clickLink(t, tt, "@octocat")
	r2.on.Set(false)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleLink, "@octocat"); ok {
		t.Error("@octocat is still a link once disabled")
	}
	assertCleanTester(t, tt)

	// Without Resolve, they are text.
	tt = ui.NewTester(func() { View(src, nil) }, 600, 400)
	if !tt.HasText(src) {
		t.Errorf("not one text: %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestViewPreview(t *testing.T) {
	r := &resolver{known: ui.NewSignalFunc([]string{"octocat"}, slices.Equal)}
	var asked []string
	o := &Options{
		Resolve: r.resolve,
		OnLink:  func(string) {},
		Preview: func(dest string) func(tip ui.Element) {
			asked = append(asked, dest)
			if !strings.HasPrefix(dest, "/users/") {
				return nil
			}
			return func(tip ui.Element) {
				tip.Style(style.Padding(8))
				ui.Text("The Octocat")
			}
		},
	}
	tt := ui.NewTester(func() { View("Hi @octocat, see [docs](https://go.dev).", o) }, 600, 400)
	hoverLink(t, tt, "@octocat", time.Second)
	if !tt.HasText("The Octocat") {
		t.Errorf("no card while the pointer rests: %q", tt.Texts())
	}
	hoverLink(t, tt, "docs", time.Second)
	if tt.HasText("The Octocat") || !tt.HasText("https://go.dev") {
		t.Errorf("a link Preview does not know shows %q", tt.Texts())
	}
	if !slices.Contains(asked, "https://go.dev") || !slices.Contains(asked, "/users/octocat") {
		t.Errorf("Preview not asked of every hovered link: %q", asked)
	}
	assertCleanTester(t, tt)
}

// Part of a mention written with an entity copies as that part of its
// source, as text does.
func TestViewCopyMentionEntity(t *testing.T) {
	src := ui.NewSignal("Thanks &#64;octocat now")
	_, st := rvView(t, src, nil)
	k := rvElemOf(t, st, 1)
	text := rvParaText(t, st, 1)
	if text != "Thanks @octocat now" {
		t.Fatalf("text %q", text)
	}
	if got := st.copyMarkdown([]ui.SelectedText{rvPart(k, text, 8, 12)}); got != "octo" {
		t.Errorf("copied %q, want %q", got, "octo")
	}
}
