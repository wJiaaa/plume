// t3_fields_boundary_test.go 覆盖 mascot.Options.Label 单入口字段的静态、热更新、空串与 nil 边界。
package mascot

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestT3MascotOptionsLabelBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	lbl := ui.NewSignal("助手待命中")

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				View(StateIdle, Options{Key: "t3-mascot-dyn", Size: 32, Static: true, Label: lbl.Get})
				View(StateIdle, Options{Key: "t3-mascot-static", Size: 32, Static: true, Label: func() string { return "固定形象" }})
				View(StateIdle, Options{Key: "t3-mascot-nil", Size: 32, Static: true})
			})
		})
	}, 240, 80)
	defer tt.Close()
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleImage, "助手待命中"); !ok {
		t.Fatal("初始动态 Label 应命中无障碍节点")
	}
	if _, ok := tt.AccessByRole(ui.RoleImage, "固定形象"); !ok {
		t.Fatal("静态闭包 Label 应命中无障碍节点")
	}

	lbl.Set("Assistant Idle")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "Assistant Idle"); !ok {
		t.Fatal("热更新后 Label 应原地刷新")
	}

	lbl.Set("")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "Assistant Idle"); ok {
		t.Fatal("置空后旧 Label 不应残留")
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
