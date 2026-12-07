package markdown

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestViewCodeLink(t *testing.T) {
	files := ui.NewSignalFunc(map[string]string{"src/app.go:12": "file:src/app.go#L12"}, nil)
	var opened []string
	o := &Options{
		CodeLink: func(code string) (string, bool) {
			m := files.Get()
			if m == nil {
				return "", false
			}
			d, ok := m[code]
			return d, ok
		},
		OnLink: func(url string) { opened = append(opened, url) },
	}
	src := "See `src/app.go:12` and `go test`, and @octocat."
	tt := ui.NewTester(func() { View(src, o) }, 600, 400)
	clickLink(t, tt, "src/app.go:12")
	if !slices.Equal(opened, []string{"file:src/app.go#L12"}) {
		t.Errorf("opened %q", opened)
	}
	// Code it doesn't know, and mentions without Resolve, stay text.
	for _, s := range []string{"go test", "@octocat"} {
		if _, ok := tt.AccessByRole(ui.RoleLink, s); ok {
			t.Errorf("%s is a link", s)
		}
	}
	// Once the signal updates, newly known code becomes a link.
	files.Set(map[string]string{"src/app.go:12": "file:src/app.go#L12", "go test": "cmd:go-test"})
	tt.Frame()
	clickLink(t, tt, "go test")
	if opened[len(opened)-1] != "cmd:go-test" {
		t.Errorf("go test once known: opened %q", opened)
	}
	// Cleared, it's all text again, as one run.
	files.Set(nil)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleLink, "src/app.go:12"); ok {
		t.Error("still a link once CodeLink clears")
	}
	if !tt.HasText("See src/app.go:12 and go test, and @octocat.") {
		t.Errorf("text %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestViewCodeLinkStreaming(t *testing.T) {
	asked := 0
	var opened []string
	o := &Options{
		Reveal: &Reveal{Unit: AtOnce, Fade: -1},
		CodeLink: func(code string) (string, bool) {
			asked++
			return "file:" + code, strings.Contains(code, "/")
		},
		OnLink: func(url string) { opened = append(opened, url) },
	}
	src := ui.NewSignal("")
	tt := ui.NewTester(func() { Stream(src, false, o) }, 600, 400)
	for _, part := range []string{"Open `a/b", ".go` now", " and `c/d.go`."} {
		src.Set(src.Peek() + part)
		tt.Frame()
	}
	clickLink(t, tt, "c/d.go")
	clickLink(t, tt, "a/b.go")
	if !slices.Equal(opened, []string{"file:c/d.go", "file:a/b.go"}) {
		t.Errorf("opened %q", opened)
	}
	if asked == 0 {
		t.Error("never asked")
	}
	assertCleanTester(t, tt)
}
