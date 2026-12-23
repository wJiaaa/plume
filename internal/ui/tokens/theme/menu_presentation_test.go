// menu_presentation_test.go 验证 theme.Bind 自动启用 ui.PopoverMenus、StylePopoverMenu 与 EditContextMenu 正常开关且零告警，
// 并守护 MyGo 自绘菜单的悬停高亮与自绘弹层菜单行一致（中性浅灰，不用强调色）。
package theme

import (
	"math"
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

func colorDist(a, b s.Color) float64 {
	dr, dg, db := float64(a.R)-float64(b.R), float64(a.G)-float64(b.G), float64(a.B)-float64(b.B)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

// TestEditContextMenuOpensAndClosesCleanly 验证输入框默认编辑菜单与 EditContextMenu 在深浅主题下均可正常弹出与关闭、
// 零响应式告警，且悬停行保持与弹层菜单行同源的中性浅灰高亮（非强调色蓝底、不透明色以便对比度计算）。
func TestEditContextMenuOpensAndClosesCleanly(t *testing.T) {
	const w, h = 480, 360
	for _, dark := range []bool{false, true} {
		pal := Compute(dark, s.Hex("#339cff"), 0.5)
		th := BuildUITheme(pal, dark, "")
		if th.MenuHighlight != pal.CardHover.Over(pal.Shell) || th.MenuHighlight.A != 255 || th.MenuHighlightText != pal.Ink {
			t.Fatalf("dark=%v 菜单高亮应为 CardHover 叠在面板底色上的不透明色、文字 Ink，得到 %v/%v", dark, th.MenuHighlight, th.MenuHighlightText)
		}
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
			img := tt.Image()
			sc := float32(img.Bounds().Dx()) / w
			at := func(x, y float32) s.Color {
				p := img.RGBAAt(int(x*sc), int(y*sc))
				return s.RGB(p.R, p.G, p.B)
			}
			midY := item.Bounds.Y + item.Bounds.H/2
			fill, panel := at(item.Bounds.X+3, midY), at(item.Bounds.X-2, midY)
			if d := colorDist(fill, pal.Accent); d < 80 {
				t.Errorf("dark=%v %s 悬停行 %v 过于接近强调色 %v（距离 %.0f）", dark, name, fill, pal.Accent, d)
			}
			if d := colorDist(fill, panel); d < 3 || d > 40 {
				t.Errorf("dark=%v %s 悬停行 %v 应是贴近面板 %v 的浅灰（距离 %.0f）", dark, name, fill, panel, d)
			}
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
