package display

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestP2CollapseInitialAndToggleHeightReaderZeroRace(t *testing.T) {
	open := ui.NewSignal(false)
	var hReader ui.Reader[float32]

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			hReader = CollapseDynamic("p2-collapse", open, func() bool { return true }, func() {
				ui.Box().Key("p2-collapse-inner").Style(s.Width(s.Fill), s.Height(64))
			})
		})
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	if h := ui.Untrack(hReader.Get); h != 0 {
		t.Fatalf("closed Collapse height should be 0, got %v", h)
	}
	open.Set(true)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	if h := ui.Untrack(hReader.Get); h < 60 {
		t.Fatalf("opened Collapse height reader should report >= 60, got %v", h)
	}
	open.Set(false)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	if h := ui.Untrack(hReader.Get); h != 0 {
		t.Fatalf("re-closed Collapse height reader should reset to 0 on cleanup, got %v", h)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}
