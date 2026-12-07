package markdown

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func hoverForTooltip(tt *ui.Tester, target ui.Rect) {
	tt.MoveTo(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
}

func TestLinkTooltipDefaultsBelowAndAvoidsFileActionBar(t *testing.T) {
	t.Run("plain web link shows tooltip below", func(t *testing.T) {
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(60, 20)).Children(func() {
				View("Visit [Go](https://go.dev).", nil)
			})
		}, 400, 200)
		link, ok := tt.AccessByRole(ui.RoleLink, "Go")
		if !ok {
			t.Fatal("Go link not found")
		}
		hoverForTooltip(tt, link.Bounds)
		tip, ok := tt.Find("https://go.dev")
		if !ok {
			t.Fatalf("web link tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Y < link.Bounds.Y+link.Bounds.H {
			t.Fatalf("web link tooltip should sit below link: link=%+v tip=%+v", link.Bounds, tip)
		}
		assertCleanTester(t, tt)
	})

	t.Run("file action bar below flips tooltip above when top room suffices", func(t *testing.T) {
		o := &Options{
			FileLink: func(dest, label string) (FileLink, bool) {
				return FileLink{
					Label:   "README.md",
					Tooltip: "internal/ui/README.md",
					Actions: []FileLinkAction{{Label: "Open"}},
				}, true
			},
			FileActionBar: func(_ ui.Element, _ []FileLinkAction, _ int, _ float32) FileActionPlacement {
				return FileActionPlacement{Below: true, Clearance: 32}
			},
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(70, 20)).Children(func() {
				View("[README.md](internal/ui/README.md)", o)
			})
		}, 400, 220)
		link, ok := tt.AccessByRole(ui.RoleLink, "README.md")
		if !ok {
			t.Fatal("file link not found")
		}
		hoverForTooltip(tt, link.Bounds)
		tip, ok := tt.Find("internal/ui/README.md")
		if !ok {
			t.Fatalf("file tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Y+tip.H > link.Bounds.Y {
			t.Fatalf("tooltip should flip above link when action bar is below and top room suffices: link=%+v tip=%+v", link.Bounds, tip)
		}
		assertCleanTester(t, tt)
	})

	t.Run("file action bar above near bottom edge lifts tooltip clear of bar", func(t *testing.T) {
		const barClearance float32 = 32
		o := &Options{
			FileLink: func(dest, label string) (FileLink, bool) {
				return FileLink{
					Label:   "README.md",
					Tooltip: "internal/ui/README.md",
					Actions: []FileLinkAction{{Label: "Open"}},
				}, true
			},
			FileActionBar: func(_ ui.Element, _ []FileLinkAction, _ int, _ float32) FileActionPlacement {
				return FileActionPlacement{Below: false, Clearance: barClearance}
			},
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(132, 20, 0, 20)).Children(func() {
				View("[README.md](internal/ui/README.md)", o)
			})
		}, 400, 160)
		link, ok := tt.AccessByRole(ui.RoleLink, "README.md")
		if !ok {
			t.Fatal("file link not found")
		}
		hoverForTooltip(tt, link.Bounds)
		tip, ok := tt.Find("internal/ui/README.md")
		if !ok {
			t.Fatalf("file tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Y+tip.H > link.Bounds.Y-barClearance {
			t.Fatalf("tooltip should stay clear above action bar near bottom edge: link=%+v tip=%+v", link.Bounds, tip)
		}
		assertCleanTester(t, tt)
	})

	t.Run("wrapped plain web link aligns tooltip to hovered second line fragment", func(t *testing.T) {
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(50, 20)).Children(func() {
				View("Prefix text pushing link to wrap across lines: [very-long-wrapped-guide-link-name](https://go.dev/doc)", nil)
			})
		}, 380, 220)
		link, ok := tt.AccessByRole(ui.RoleLink, "very-long-wrapped-guide-link-name")
		if !ok {
			t.Fatal("wrapped web link not found")
		}
		if link.Bounds.H < 30 {
			t.Fatalf("expected wrapped web link, got bounds=%+v", link.Bounds)
		}
		hoverX := link.Bounds.X + 20
		hoverY := link.Bounds.Y + link.Bounds.H*0.75
		tt.MoveTo(ui.Point{X: hoverX, Y: hoverY})
		for range 8 {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
		if !ok {
			t.Fatalf("wrapped web link tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Bounds.Y < link.Bounds.Y+link.Bounds.H {
			t.Fatalf("tooltip should sit below second line: link=%+v tip=%+v", link.Bounds, tip.Bounds)
		}
		if tip.Bounds.X > hoverX+20 {
			t.Fatalf("tooltip drifted away from left-side second-line fragment: hoverX=%v tip=%+v link=%+v", hoverX, tip.Bounds, link.Bounds)
		}
		assertCleanTester(t, tt)
	})
}
