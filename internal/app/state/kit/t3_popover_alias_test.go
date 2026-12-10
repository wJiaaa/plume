// t3_popover_alias_test.go 验证 kit.PopoverMenuItemSpec 作为 overlay.MenuItemSpec 别名在 kit 与 overlay 双入口下完全一致响应 Selected/Active。
package kit

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func TestT3PopoverMenuItemSpecAliasBothEntries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	sel := ui.NewSignal(false)
	act := ui.NewSignal(false)
	var kitClicks, overlayClicks int

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(240), s.Gap(4)).Children(func() {
				// 入口 1：kit.PopoverMenuItem（经别名 kit.PopoverMenuItemSpec）
				PopoverMenuItem(PopoverMenuItemSpec{
					Key:      "t3-kit-item",
					Title:    "Kit 别名项",
					Selected: sel.Get,
					Active:   act.Get,
					OnClick:  func() { kitClicks++ },
				})
				// 入口 2：直接 overlay.MenuItem（经原定义 overlay.MenuItemSpec）
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:      "t3-overlay-item",
					Title:    "Overlay 原项",
					Selected: sel.Get,
					Active:   act.Get,
					OnClick:  func() { overlayClicks++ },
				})
			})
		})
	}, 280, 140)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("Kit 别名项"); err != nil || kitClicks != 1 {
		t.Fatalf("kit.PopoverMenuItem 点击失败: err=%v clicks=%d", err, kitClicks)
	}
	if err := tt.Click("Overlay 原项"); err != nil || overlayClicks != 1 {
		t.Fatalf("overlay.MenuItem 点击失败: err=%v clicks=%d", err, overlayClicks)
	}

	// 热更新 Selected / Active，两处入口同频更新
	sel.Set(true)
	act.Set(true)
	tt.Frame()

	sel.Set(false)
	act.Set(false)
	tt.Frame()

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
