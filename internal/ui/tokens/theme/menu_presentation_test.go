// menu_presentation_test.go 验证 theme.Bind 自动启用 ui.PopoverMenus、StylePopoverMenu 与 EditContextMenu 正常开关且零告警。
package theme

import (
	"testing"
	"time"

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

// TestEditContextMenuOpensAndClosesCleanly 验证输入框默认编辑菜单与 EditContextMenu 在深浅主题下均可正常弹出与关闭且零响应式告警。
func TestEditContextMenuOpensAndClosesCleanly(t *testing.T) {
	const w, h = 480, 360
	for _, dark := range []bool{false, true} {
		pal := Compute(dark, s.Hex("#339cff"), 0.5)
		palSig := ui.NewSignal(pal)
		text := ui.NewSignal("hello world")
		var ctx *ui.Context
		tt := ui.NewTester(func() {
			ctx = ui.Current()
			Bind(palSig)
			ApplyContext(palSig.Peek())
			ui.Column().Style(s.Padding(20), s.Gap(24)).Children(func() {
				ui.TextInputBase(text).Label("默认编辑菜单").Style(s.Width(200), s.Height(28))
				ui.TextInputBase(text).Label("统一编辑菜单").Style(s.Width(200), s.Height(28)).ContextMenu(EditContextMenu)
			})
		}, w, h)
		t.Cleanup(tt.Close)
		tt.SetDark(dark)
		tt.SetClipboard("剪贴板文字")
		tt.Frame()
		for _, name := range []string{"默认编辑菜单", "统一编辑菜单"} {
			target, ok := tt.AccessNamed(name)
			if !ok {
				t.Fatalf("未找到 %s", name)
			}
			tt.RightClickAt(target.Bounds.Center())
			tt.Advance(time.Second)
			if !ctx.PopoverMenuOpen() {
				t.Fatalf("dark=%v %s 右键后 PopoverMenu 应已打开", dark, name)
			}
			var item ui.AccessInfo
			for _, acc := range tt.AccessAll() {
				if acc.Role == ui.RoleMenuItem && !acc.Disabled {
					item = acc
					break
				}
			}
			if item.Bounds.W == 0 {
				t.Fatalf("dark=%v %s 右键后没有可用的菜单项", dark, name)
			}
			tt.MoveTo(item.Bounds.Center())
			tt.Advance(time.Second)
			tt.Key(0, ui.KeyEscape)
			tt.Advance(time.Second)
			if ctx.PopoverMenuOpen() {
				t.Fatalf("dark=%v %s 按 Escape 后 PopoverMenu 应关闭", dark, name)
			}
		}
		if got := tt.Untracked(); len(got) > 0 {
			t.Fatalf("dark=%v EditContextMenu 存在未追踪信号读取：%v", dark, got)
		}
		if got := tt.StaticEffects(); len(got) > 0 {
			t.Fatalf("dark=%v EditContextMenu 存在静态副作用：%v", dark, got)
		}
	}
}
