// menu_presentation_test.go 验证 theme.Bind 自动启用 ui.PopoverMenus、StylePopoverMenu 与 EditContextMenu 零告警。
package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBindEnablesPopoverMenusAndStyleHelper(t *testing.T) {
	palSig := ui.NewSignal(Compute(false, s.Hex("#339cff"), 0.5))
	var ctx *ui.Context
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		Bind(palSig)
		box := ui.Box().Key("ctx-target").Label("目标区").Style(s.Width(160), s.Height(40))
		box.ContextMenu(func(m *ui.Menu) {
			StylePopoverMenu(m)
			m.Item("复制")
			m.Separator()
			m.Submenu("更多", func(sub *ui.Menu) {
				sub.Item("详情")
			})
			EditContextMenu(m)
		})
	}, 360, 240)
	t.Cleanup(tt.Close)
	tt.Frame()

	target, ok := tt.AccessNamed("目标区")
	if !ok {
		t.Fatal("未找到测试目标区")
	}
	tt.RightClickAt(target.Bounds.Center())
	tt.Frame()
	if !ctx.PopoverMenuOpen() {
		t.Fatal("theme.Bind 必须启用 ui.PopoverMenus，右键后 ctx.PopoverMenuOpen() 应为 true")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if ctx.PopoverMenuOpen() {
		t.Fatal("按 Escape 后 PopoverMenu 应关闭")
	}
}
