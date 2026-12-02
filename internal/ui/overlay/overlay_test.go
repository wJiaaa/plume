package overlay

import (
	"fmt"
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

func TestOverlayPopoverOverflowScrollFadeOverlays(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	var anchor ui.Handle
	var scroll ui.ScrollState
	clicked := ""

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Box(c.Key("root")).Fill().Padding(24).Children(func() {
			ui.ButtonBase(c.Key("trigger")).Size(100, 30).Label("打开长菜单").Bind(&anchor)
		})
		Popover(c, p, PopoverSpec{
			Key:          "overflow-pop",
			AnchorHandle: anchor,
			Placement:    PlacementBottom,
			Align:        AlignStart,
			Width:        PopoverWidthWide,
			Height:       180,
			Surface:      SurfaceMenu,
			Label:        "长菜单",
			ScrollState:  &scroll,
			Body: func(_ ui.Element) {
				for i := range 24 {
					name := fmt.Sprintf("菜单条目 %02d", i)
					MenuItem(c, p, MenuItemSpec{
						Key:   fmt.Sprintf("mi-%d", i),
						Title: name,
						OnClick: func() {
							clicked = name
						},
					})
				}
			},
		})
	}, 640, 480)

	tester.Frame()
	tester.Frame()
	if scroll.MaxY <= 20 {
		t.Fatalf("长菜单应出现纵向溢出滚动，实际 MaxY=%.1f", scroll.MaxY)
	}

	// 滚到中段同时激活顶/底纯 GPU 渐隐条，确认仍可穿透点击菜单项。
	scroll.Y = scroll.MaxY / 2
	tester.Frame()
	tester.Frame()
	if err := tester.Click("菜单条目 10"); err != nil {
		t.Fatalf("渐隐叠加条不应拦截菜单点击：%v", err)
	}
	tester.Frame()
	if clicked != "菜单条目 10" {
		t.Fatalf("点击结果=%q，期望 %q", clicked, "菜单条目 10")
	}
}

func TestPopoverMotionAvoidsFadeScaleClipMask(t *testing.T) {
	for _, placement := range []PopoverPlacement{PlacementTop, PlacementBottom, PlacementRight} {
		tr := PopoverMotion(placement)
		if tr.Enter == nil || tr.Exit == nil {
			t.Fatalf("placement=%v: Enter/Exit 不能为空", placement)
		}
		if tr.Enter.Scale != 0 || tr.Exit.Scale != 0 {
			t.Fatalf("placement=%v: PopoverMotion 不应携带 Scale（防宽屏大坐标触发 CPU ClipMask），got enter=%v exit=%v",
				placement, tr.Enter.Scale, tr.Exit.Scale)
		}
		if !tr.Enter.Flip || !tr.Exit.Flip {
			t.Fatalf("placement=%v: 应保留 Flip 镜像翻转", placement)
		}
	}
}
