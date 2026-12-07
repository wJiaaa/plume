package overlay

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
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

func TestModalDialogLegacyMotionBackdropShieldAndReducedMotion(t *testing.T) {
	open := false
	reduced := false
	bgClicks := 0
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
		p.Reduced = reduced
		c.Root().Background(p.Shell)
		ui.Box(c.Key("root")).Fill().Padding(16).Children(func() {
			ui.ButtonBase(c.Key("bg-btn")).Size(80, 32).Background(p.Card).Label("底层按钮").OnClick(func() {
				bgClicks++
			})
		})
		ui.Overlay(c, func() {})
		if open {
			ModalDialog(c, p, ModalDialogSpec{
				DialogKey: "demo-modal",
				Label:     "演示弹窗",
				Width:     320,
				OnClose:   func() { open = false },
				Body: func() {
					ui.Box(c).FillWidth().Height(140).Center().Children(func() {
						ui.Text(c, "弹窗正文").FontSize(14).TextColor(p.Ink)
					})
				},
			})
		}
	}, 640, 480)

	tester.Frame()
	beforePix := bytes.Clone(tester.Image().Pix)
	bgBtnRect, ok := tester.Find("底层按钮")
	if !ok {
		t.Fatal("找不到底层按钮")
	}

	// 1. 打开弹窗：0ms 从 opacity=0 起步（无 0.15 硬跳），40ms 处于入场中段，240ms 完整落定且精确居中。
	open = true
	tester.Frame()
	if !bytes.Equal(beforePix, tester.Image().Pix) {
		t.Fatal("ModalDialog 0ms 首帧应从 opacity=0 起步，不得出现 0.15 硬跳")
	}
	tester.Advance(40 * time.Millisecond)
	tester.Frame()
	midEnterPix := bytes.Clone(tester.Image().Pix)
	if bytes.Equal(beforePix, midEnterPix) {
		t.Fatal("ModalDialog 40ms 时应已明显显现")
	}
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	settledPix := bytes.Clone(tester.Image().Pix)
	if bytes.Equal(midEnterPix, settledPix) {
		t.Fatal("ModalDialog 40ms 时不应已落定（应按 200ms 完成入场）")
	}

	// 2. 在暗幕覆盖底层按钮的位置按下（mousedown）：立即关闭弹窗，且不得穿透触发底层按钮。
	cx, cy := bgBtnRect.X+bgBtnRect.W/2, bgBtnRect.Y+bgBtnRect.H/2
	tester.Press(cx, cy)
	tester.Frame()
	if open {
		t.Fatal("按下暗幕（mousedown）应立即关闭 ModalDialog")
	}
	tester.Release(cx, cy)
	tester.Frame()
	if bgClicks != 0 {
		t.Fatalf("按下暗幕关闭弹窗时不得穿透触发底层按钮，实际 bgClicks=%d", bgClicks)
	}

	// 3. 退场按 120ms EasePlumeIn 淡出：50ms 仍在退场途中，150ms 后彻底卸载还原底图。
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if bytes.Equal(beforePix, tester.Image().Pix) {
		t.Fatal("ModalDialog 退场 50ms 时应仍在 120ms 淡出途中")
	}
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if !bytes.Equal(beforePix, tester.Image().Pix) {
		t.Fatal("ModalDialog 退场 150ms 后应彻底卸载并还原底图")
	}

	// 4. 应用内 Reduced=true：打开与关闭均单帧瞬时落定。
	reduced = true
	open = true
	tester.Frame()
	if !bytes.Equal(settledPix, tester.Image().Pix) {
		t.Fatal("Reduced=true 时 ModalDialog 打开应单帧直接到位")
	}
	open = false
	tester.Frame()
	if !bytes.Equal(beforePix, tester.Image().Pix) {
		t.Fatal("Reduced=true 时 ModalDialog 关闭应单帧瞬时卸载")
	}
}

func TestOverlayPopoverNoHeaderDividerAndNoExit(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	var anchor ui.Handle
	popOpen := false

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c.Key("root")).Fill().Padding(24).Gap(8).Children(func() {
			ui.Text(c, "底板基准文字").FontSize(14).TextColor(p.Ink)
			ui.Box(c).Height(120)
			ui.ButtonBase(c.Key("trigger")).Size(100, 30).Label("打开浮层").Bind(&anchor)
		})
		if popOpen {
			Popover(c, p, PopoverSpec{
				Key:             "clean-pop",
				AnchorHandle:    anchor,
				Placement:       PlacementTop,
				Align:           AlignStart,
				Width:           220,
				Surface:         SurfaceMenu,
				Label:           "清爽浮层",
				NoHeaderDivider: true,
				NoExit:          true,
				OnClose:         func() { popOpen = false },
				Header: func() {
					ui.Row(c.Key("clean-hdr")).FillWidth().Padding(8, 10, 2, 10).Children(func() {
						ui.Text(c, "标题无分隔线").FontSize(12).TextColor(p.InkMuted)
					})
				},
				Body: func(_ ui.Element) {
					MenuItem(c, p, MenuItemSpec{
						Key:   "clean-item-1",
						Title: "第一项",
						OnClick: func() {
							popOpen = false
						},
					})
				},
			})
		}
	}, 420, 320)

	tester.Frame()
	basePix := bytes.Clone(tester.Image().Pix)

	// 1. 打开浮层并落定，校验标题与第一项之间不存在横贯卡片宽度的 1px 分隔线。
	popOpen = true
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	hdrRect, okHdr := tester.Find("标题无分隔线")
	itemRect, okItem := tester.Find("第一项")
	if !okHdr || !okItem {
		t.Fatalf("未找到浮层标题或条目：hdr=%v item=%v texts=%q", okHdr, okItem, tester.Texts())
	}
	img := tester.Image()
	scanX0 := int(hdrRect.X) + 4
	scanX1 := int(hdrRect.X) + 170
	for y := int(hdrRect.Y+hdrRect.H) + 1; y < int(itemRect.Y)-1; y++ {
		nonFloat := 0
		for x := scanX0; x < scanX1; x++ {
			px := img.RGBAAt(x, y)
			if px.R != p.Float.R || px.G != p.Float.G || px.B != p.Float.B {
				nonFloat++
			}
		}
		if nonFloat > (scanX1-scanX0)/2 {
			t.Fatalf("NoHeaderDivider=true 时标题与首项之间 y=%d 存在意外横线（nonFloat=%d/%d）", y, nonFloat, scanX1-scanX0)
		}
	}

	// 2. 点击菜单项关闭浮层：NoExit=true 必须在当帧瞬间彻底还原底图，无半透明滞留残影。
	if err := tester.Click("第一项"); err != nil {
		t.Fatalf("点击第一项失败：%v", err)
	}
	tester.Frame()
	if popOpen {
		t.Fatal("点击第一项后浮层应关闭")
	}
	if !bytes.Equal(basePix, tester.Image().Pix) {
		t.Fatal("NoExit=true 关闭当帧应立刻还原底图，不得残留半透明退场拖影")
	}
}
