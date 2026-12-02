package overlay

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/icons"
	"plume/internal/ui/theme"
)

func TestOverlayPopoverMenuAndConfirmDialog(t *testing.T) {
	p := theme.Compute(true, ui.Hex("#339cff"), 0.5)
	var anchor ui.Handle
	popOpen := true
	dialogOpen := false
	menuPicked := false
	confirmed := false

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Box(c.Key("root")).Fill().Padding(24).Children(func() {
			ui.ButtonBase(c.Key("trigger")).Size(100, 30).Label("打开菜单").Bind(&anchor)
		})
		if popOpen {
			Popover(c, p, PopoverSpec{
				Key:          "test-pop",
				AnchorHandle: anchor,
				Placement:    PlacementBottom,
				Align:        AlignStart,
				Width:        PopoverWidthCompact,
				Label:        "测试浮层",
				OnClose:      func() { popOpen = false },
				Body: func(_ ui.Element) {
					MenuSection(c, p, "sec-1", "操作", 4)
					MenuItem(c, p, MenuItemSpec{
						Key:   "mi-rename",
						Title: "重命名",
						Icon:  icons.Pencil,
						OnClick: func() {
							menuPicked = true
							popOpen = false
							dialogOpen = true
						},
					})
					MenuSeparator(c, p)
					MenuItem(c, p, MenuItemSpec{
						Key:      "mi-disabled",
						Title:    "不可用项",
						Disabled: true,
					})
				},
			})
		}
		if dialogOpen {
			ConfirmDialog(c, p, ConfirmDialogSpec{
				DialogKey:    "test-confirm",
				Title:        "确认执行？",
				Detail:       "该操作仅用于组件单测验证。",
				Icon:         icons.TriangleAlert,
				CancelKey:    "btn-cancel",
				CancelLabel:  "取消",
				ConfirmKey:   "btn-confirm",
				ConfirmLabel: "确认删除",
				ConfirmTone:  DialogToneDanger,
				OnCancel:     func() { dialogOpen = false },
				OnConfirm: func() {
					confirmed = true
					dialogOpen = false
				},
			})
		}
	}, 640, 480)
	tester.SetDark(true)
	tester.Frame()

	if err := tester.Click("重命名"); err != nil {
		t.Fatalf("点击 Popover MenuItem 失败：%v", err)
	}
	tester.Frame()
	if !menuPicked || !dialogOpen {
		t.Fatalf("菜单点击后应打开确认框：menuPicked=%v dialogOpen=%v", menuPicked, dialogOpen)
	}

	if err := tester.Click("确认删除"); err != nil {
		t.Fatalf("点击 ConfirmDialog 确认按钮失败：%v", err)
	}
	tester.Frame()
	if !confirmed || dialogOpen {
		t.Fatalf("确认框点击后状态异常：confirmed=%v dialogOpen=%v", confirmed, dialogOpen)
	}
}
