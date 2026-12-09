package theme_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestBindZeroRebuildOklabTransitionAndFocusPreserved(t *testing.T) {
	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	draftSig := ui.NewSignal("hello")
	mounts := 0
	var inputEl ui.Element
	var ctx *ui.Context
	var reducedFn func() bool
	var scopedDarkMix float32

	tt := ui.NewTester(func() {
		ctx = ui.Current()
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		reducedFn = theme.Reduced()

		mounts++
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(s.Palette.Background),
		).Children(func() {
			ui.Text("reactive").Style(
				s.TextColor(theme.Color(func(p theme.Palette) s.Color { return p.InkFaint })),
			)
			ui.TextInput(draftSig).Label("draft").Ref(&inputEl).AutoFocus()
			theme.With(theme.Compute(true, theme.AccentViolet, 0.5), func() {
				scopedDarkMix = theme.Peek().DarkMix
			})
		})
	}, 400, 300)
	defer tt.Close()

	if mounts != 1 {
		t.Fatalf("expected 1 initial mount, got %d", mounts)
	}
	if scopedDarkMix != 1 {
		t.Fatalf("expected theme.With scoped DarkMix=1, got %v", scopedDarkMix)
	}
	if !inputEl.Focused() {
		t.Fatalf("expected input focused before theme transition")
	}

	lightBg := ui.Untrack(ctx.Theme).Background
	lightDarkFlag := ui.Untrack(ctx.Theme).Dark

	// 触发浅色 → 深色 190ms Oklab 渐变，推进多帧直到落定。
	darkSig.Set(true)
	tt.Advance(60 * time.Millisecond)
	midBg := ui.Untrack(ctx.Theme).Background
	tt.Advance(240 * time.Millisecond)
	darkBg := ui.Untrack(ctx.Theme).Background

	if mounts != 1 {
		t.Fatalf("theme transition must not remount view: mounts=%d", mounts)
	}
	if !inputEl.Focused() {
		t.Fatalf("input focus lost during zero-rebuild theme transition")
	}
	if midBg == lightBg || darkBg == lightBg {
		t.Fatalf("expected ui.Theme.Background to animate and change: light=%v mid=%v dark=%v", lightBg, midBg, darkBg)
	}
	if ui.Untrack(ctx.Theme).Dark != lightDarkFlag {
		t.Fatalf("SetThemes must keep system Dark flag untouched: before=%v after=%v", lightDarkFlag, ui.Untrack(ctx.Theme).Dark)
	}

	// 热切 ReduceMotion 不触发重建，且 theme.Reduced() 立即反映最新值。
	if ui.Untrack(reducedFn) {
		t.Fatalf("expected theme.Reduced()=false before toggle")
	}
	reducedSig.Set(true)
	tt.Frame()
	if mounts != 1 {
		t.Fatalf("toggling ReduceMotion must not remount view: mounts=%d", mounts)
	}
	if !ui.Untrack(reducedFn) {
		t.Fatalf("expected theme.Reduced()=true after toggle")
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
