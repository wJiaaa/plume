package overlay_test

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func TestModalDialogOnEscapeBlursThenCloses(t *testing.T) {
	open := ui.NewSignal(true)
	draft := ui.NewSignal("")
	focusSig := ui.NewSignal("input")
	reducedSig := ui.NewSignal(true)
	closed := 0

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
		})
		theme.Bind(res)

		ui.Show(open, func() {
			overlay.ModalDialog(overlay.ModalDialogSpec{
				DialogKey: "esc-test-dialog",
				Label:     func() string { return "Escape Test" },
				Width:     360,
				OnEscape: func() bool {
					if focusSig.Peek() == "input" {
						focusSig.Set("dialog")
						return true
					}
					return false
				},
				OnClose: func() {
					closed++
					open.Set(false)
				},
				Body: func() {
					ui.Box().Key("esc-test-anchor").Style(s.Height(24)).FocusBind(focusSig, "dialog")
					ui.TextInput(draft).Label("field").FocusBind(focusSig, "input")
				},
			})
		})
	}, 600, 400)
	defer tt.Close()

	// 第一次按 Esc：由 OnEscape 消费并退焦，不关闭弹窗。
	tt.Key(0, ui.KeyEscape)
	if closed != 0 || !open.Peek() {
		t.Fatalf("first Escape should blur input without closing dialog: closed=%d open=%v", closed, open.Peek())
	}
	if focusSig.Peek() != "dialog" {
		t.Fatalf("expected focusSig='dialog' after first Escape, got %q", focusSig.Peek())
	}

	// 第二次按 Esc：OnEscape 返回 false，正常关闭弹窗。
	tt.Key(0, ui.KeyEscape)
	if closed != 1 || open.Peek() {
		t.Fatalf("second Escape should close dialog: closed=%d open=%v", closed, open.Peek())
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
