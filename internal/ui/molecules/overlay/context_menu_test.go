package overlay

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestContextMenuRendersAndTriggersItem(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		open := ui.NewSignal(true)
		clicked := false
		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Box().Key("bg").Style(s.Width(s.Fill), s.Height(s.Fill))
			ui.Show(open, func() {
				ContextMenu(p, ContextMenuSpec{
					Key:     "ctx-menu",
					Point:   ui.Point{X: 40, Y: 40},
					Label:   "右键菜单",
					OnClose: func() { open.Set(false) },
					Body: func() {
						MenuItem(p, MenuItemSpec{
							Key:   "ctx-copy",
							Title: "复制路径",
							Icon:  icons.Copy,
							OnClick: func() {
								clicked = true
								open.Set(false)
							},
						})
					},
				})
			})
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
		if !clicked || open.Peek() {
			t.Fatalf("dark=%v ContextMenu 点击后状态异常：clicked=%v open=%v", dark, clicked, open.Peek())
		}
		assertNoReactiveIssues(t, tester)
	}
}
