package overlay

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestContextMenuRendersAndTriggersItem(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		open := true
		clicked := false
		tester := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(p.Shell)
			ui.Box(c.Key("bg")).Fill()
			if open {
				ContextMenu(c, p, ContextMenuSpec{
					Key:     "ctx-menu",
					Point:   ui.Point{X: 40, Y: 40},
					Label:   "右键菜单",
					OnClose: func() { open = false },
					Body: func() {
						MenuItem(c, p, MenuItemSpec{
							Key:   "ctx-copy",
							Title: "复制路径",
							Icon:  icons.Copy,
							OnClick: func() {
								clicked = true
								open = false
							},
						})
					},
				})
			}
		}, 480, 320)
		tester.SetDark(dark)
		tester.Frame()

		if !tester.HasText("复制路径") {
			t.Fatalf("dark=%v ContextMenu 缺少菜单项", dark)
		}
		if err := tester.Click("复制路径"); err != nil {
			t.Fatalf("dark=%v 无法点击 ContextMenu 条目：%v", dark, err)
		}
		tester.Frame()
		if !clicked || open {
			t.Fatalf("dark=%v ContextMenu 点击后状态异常：clicked=%v open=%v", dark, clicked, open)
		}
	}
}
