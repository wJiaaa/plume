package form

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestP2SwitchDisabledPreservesCheckedSemanticsAndSelectLabelReactive(t *testing.T) {
	checked := ui.NewSignal(true)
	changed := 0
	valSig := ui.NewSignal("Option A")

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(12)).Children(func() {
			SwitchDisabled("sw-dis", "Auto Save", checked, true, true, func(bool) { changed++ })
			Select(SelectSpec{
				Key:       "sel-dyn",
				ValueFunc: valSig.Get,
				Width:     180,
			})
		})
	}, 360, 200)
	defer tt.Close()
	tt.Frame()

	// 禁用已开启开关必须保留原生 Switch 语义与选中位，且点击不改值。
	swNode, ok := tt.AccessByRole(ui.RoleSwitch, "Auto Save")
	if !ok {
		t.Fatalf("disabled Switch must preserve RoleSwitch semantics")
	}
	tt.ClickAt(ui.Point{X: swNode.Bounds.X + swNode.Bounds.W/2, Y: swNode.Bounds.Y + swNode.Bounds.H/2})
	tt.Frame()
	if !checked.Peek() || changed != 0 {
		t.Fatalf("disabled Switch must remain checked and ignore clicks: checked=%v changed=%d", checked.Peek(), changed)
	}

	// Select 无障碍 Label 必须随 ValueFunc 响应式更新。
	if _, ok := tt.AccessByRole(ui.RoleButton, "Option A"); !ok {
		t.Fatalf("Select missing initial accessible label Option A")
	}
	valSig.Set("Option B")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Option B"); !ok {
		t.Fatalf("Select accessible label did not update reactively to Option B")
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
