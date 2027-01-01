package overlay

import (
	"bytes"
	"fmt"
	"image"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestOverlayPopoverMenuAndConfirmDialog(t *testing.T) {
	p := theme.Compute(true, s.Hex("#339cff"), 0.5)
	var anchor ui.Element
	popOpen := ui.NewSignal(true)
	dialogOpen := ui.NewSignal(false)
	menuPicked := false
	confirmed := false

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.ButtonBase().Key("trigger").Style(s.Width(100), s.Height(30)).Label("打开菜单").Ref(&anchor)
		})
		ui.Show(popOpen, func() {
			Popover(PopoverSpec{
				Key:       "test-pop",
				Anchor:    anchor,
				Placement: PlacementBottom,
				Align:     AlignStart,
				Width:     PopoverWidthCompact,
				Label:     func() string { return "测试浮层" },
				OnClose:   func() { popOpen.Set(false) },
				Body: func(_ ui.Element) {
					MenuSection("sec-1", "操作", 4)
					MenuItem(MenuItemSpec{
						Key:   "mi-rename",
						Title: func() string { return "重命名" },
						Icon:  icons.Pencil,
						OnClick: func() {
							menuPicked = true
							popOpen.Set(false)
							dialogOpen.Set(true)
						},
					})
					MenuSeparator()
					MenuItem(MenuItemSpec{
						Key:      "mi-disabled",
						Title:    func() string { return "不可用项" },
						Disabled: true,
					})
				},
			})
		})
		ui.Show(dialogOpen, func() {
			ConfirmDialog(ConfirmDialogSpec{
				DialogKey:    "test-confirm",
				Title:        func() string { return "确认执行？" },
				Detail:       func() string { return "该操作仅用于组件单测验证。" },
				Icon:         icons.TriangleAlert,
				CancelKey:    "btn-cancel",
				CancelLabel:  func() string { return "取消" },
				ConfirmKey:   "btn-confirm",
				ConfirmLabel: func() string { return "确认删除" },
				ConfirmTone:  DialogToneDanger,
				OnCancel:     func() { dialogOpen.Set(false) },
				OnConfirm: func() {
					confirmed = true
					dialogOpen.Set(false)
				},
			})
		})
	}, 640, 480)
	tester.SetDark(true)
	tester.Frame()

	if err := tester.Click("重命名"); err != nil {
		t.Fatalf("点击 Popover MenuItem 失败：%v", err)
	}
	tester.Frame()
	if !menuPicked || !dialogOpen.Peek() {
		t.Fatalf("菜单点击后应打开确认框：menuPicked=%v dialogOpen=%v", menuPicked, dialogOpen.Peek())
	}

	if err := tester.Click("确认删除"); err != nil {
		t.Fatalf("点击 ConfirmDialog 确认按钮失败：%v", err)
	}
	tester.Frame()
	if !confirmed || dialogOpen.Peek() {
		t.Fatalf("确认框点击后状态异常：confirmed=%v dialogOpen=%v", confirmed, dialogOpen.Peek())
	}
	assertNoReactiveIssues(t, tester)
}

func TestOverlayPopoverOverflowScrollFadeOverlays(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	var anchor ui.Element
	scroll := ui.NewScrollState()
	clicked := ""

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.ButtonBase().Key("trigger").Style(s.Width(100), s.Height(30)).Label("打开长菜单").Ref(&anchor)
		})
		Popover(PopoverSpec{
			Key:         "overflow-pop",
			Anchor:      anchor,
			Placement:   PlacementBottom,
			Align:       AlignStart,
			Width:       PopoverWidthWide,
			Height:      180,
			Surface:     SurfaceMenu,
			Label:       func() string { return "长菜单" },
			ScrollState: scroll,
			Body: func(_ ui.Element) {
				for i := range 24 {
					name := fmt.Sprintf("菜单条目 %02d", i)
					MenuItem(MenuItemSpec{
						Key:   fmt.Sprintf("mi-%d", i),
						Title: func() string { return name },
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
	maxY := ui.Untrack(scroll.MaxY)
	if maxY <= 20 {
		t.Fatalf("长菜单应出现纵向溢出滚动，实际 MaxY=%.1f", maxY)
	}

	// 滚到中段同时激活顶/底纯 GPU 渐隐条，确认仍可穿透点击菜单项。
	scroll.ScrollTo(0, maxY/2)
	tester.Frame()
	tester.Frame()
	if err := tester.Click("菜单条目 10"); err != nil {
		t.Fatalf("渐隐叠加条不应拦截菜单点击：%v", err)
	}
	tester.Frame()
	if clicked != "菜单条目 10" {
		t.Fatalf("点击结果=%q，期望 %q", clicked, "菜单条目 10")
	}
	assertNoReactiveIssues(t, tester)
}

func TestPopoverMotionAvoidsFadeScaleClipMask(t *testing.T) {
	for _, preset := range []MotionPreset{MotionStandard, MotionCrisp} {
		sp := popoverPanelMotionSpec(preset, false, motion.DefaultProfile())
		if !sp.HasEnter || !sp.HasExit {
			t.Fatalf("preset=%v: Enter/Exit 不能为空", preset)
		}
		if sp.Transition.Flip {
			t.Fatalf("preset=%v: 严禁开启 Transition.Flip", preset)
		}
		if sp.HasBase {
			t.Fatalf("preset=%v: 不应硬写 Base Origin，交由 MyGo attachedOrigin 自动贴边", preset)
		}
		if !sp.Transition.Pose || !sp.Transition.Opacity {
			t.Fatalf("preset=%v: 应保留缩放与透明度过渡", preset)
		}
		if sp.Transition.Animation.Duration <= 0 || sp.Transition.ExitDuration <= 0 {
			t.Fatalf("preset=%v: 入退场时长必须大于 0: enter=%v exit=%v", preset, sp.Transition.Animation.Duration, sp.Transition.ExitDuration)
		}
	}
	if inst := popoverPanelMotionSpec(MotionInstant, false, motion.DefaultProfile()); inst.HasEnter || inst.HasExit {
		t.Fatalf("MotionInstant 不应生成入退场过渡：%#v", inst)
	}
	if red := popoverPanelMotionSpec(MotionStandard, true, motion.DefaultProfile()); red.HasEnter || red.HasExit {
		t.Fatalf("ReduceMotion=true 不应生成入退场过渡：%#v", red)
	}
}

func TestModalDialogLegacyMotionBackdropShieldAndReducedMotion(t *testing.T) {
	open := ui.NewSignal(false)
	reduced := ui.NewSignal(false)
	bgClicks := 0
	tester := ui.NewTester(func() {
		c := ui.Current()
		basePal := theme.Compute(false, s.Hex("#339cff"), 0.5)
		palMemo := ui.NewMemo(func() theme.Palette {
			p := basePal
			p.Reduced = reduced.Get()
			return p
		})
		theme.Bind(palMemo)
		c.Root().Style(s.Background(basePal.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			ui.ButtonBase().Key("bg-btn").Style(s.Width(80), s.Height(32), s.Background(basePal.Card)).Label("底层按钮").OnClick(func() {
				bgClicks++
			})
		})
		ui.Show(open, func() {
			ModalDialog(ModalDialogSpec{
				DialogKey: "demo-modal",
				Label:     func() string { return "演示弹窗" },
				Width:     320,
				OnClose:   func() { open.Set(false) },
				Body: func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(140), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text("弹窗正文").Style(s.FontSize(14), s.TextColor(basePal.Ink))
					})
				},
			})
		})
	}, 640, 480)

	tester.Frame()
	beforePix := bytes.Clone(tester.Image().Pix)
	bgBtnRect, ok := tester.Find("底层按钮")
	if !ok {
		t.Fatal("找不到底层按钮")
	}

	// 1. 打开弹窗：1.0 Tester.Frame() 会推进 16ms，首帧处于 200ms EasePlumeOut 淡入初段，
	// 56ms 处于入场中段，240ms 完整落定且精确居中。
	open.Set(true)
	tester.Frame()
	earlyEnterPix := bytes.Clone(tester.Image().Pix)
	if bytes.Equal(beforePix, earlyEnterPix) {
		t.Fatal("ModalDialog 16ms 首帧应已开始平滑淡入")
	}
	tester.Advance(40 * time.Millisecond)
	tester.Frame()
	midEnterPix := bytes.Clone(tester.Image().Pix)
	if bytes.Equal(earlyEnterPix, midEnterPix) {
		t.Fatal("ModalDialog 56ms 时应持续推进淡入，不应在 16ms 就提前落定")
	}
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	settledPix := bytes.Clone(tester.Image().Pix)
	if bytes.Equal(midEnterPix, settledPix) {
		t.Fatal("ModalDialog 56ms 时不应已落定（应按 200ms 完成入场）")
	}

	// 2. 在暗幕覆盖底层按钮的位置按下（mousedown）：立即关闭弹窗，且不得穿透触发底层按钮。
	pt := ui.Point{X: bgBtnRect.X + bgBtnRect.W/2, Y: bgBtnRect.Y + bgBtnRect.H/2}
	tester.Press(pt, 0)
	if open.Peek() {
		t.Fatal("按下暗幕（mousedown）应立即关闭 ModalDialog")
	}
	tester.Release(pt)
	if bgClicks != 0 {
		t.Fatalf("按下暗幕关闭弹窗时不得穿透触发底层按钮，实际 bgClicks=%d", bgClicks)
	}

	// 3. 退场按 120ms EasePlumeIn 淡出：Press+Release 已推进 32ms，再进 20ms（共 52ms）仍在退场途中，再进 120ms 彻底卸载还原底图。
	tester.Advance(20 * time.Millisecond)
	if bytes.Equal(beforePix, tester.Image().Pix) {
		t.Fatal("ModalDialog 退场 ~52ms 时应仍在 120ms 淡出途中")
	}
	tester.Advance(120 * time.Millisecond)
	if !bytes.Equal(beforePix, tester.Image().Pix) {
		t.Fatal("ModalDialog 退场超过 120ms 后应彻底卸载并还原底图")
	}

	// 4. 应用内 Reduced=true：打开与关闭均单帧瞬时落定。
	reduced.Set(true)
	open.Set(true)
	tester.Frame()
	if !bytes.Equal(settledPix, tester.Image().Pix) {
		t.Fatal("Reduced=true 时 ModalDialog 打开应单帧直接到位")
	}
	open.Set(false)
	tester.Frame()
	if !bytes.Equal(beforePix, tester.Image().Pix) {
		t.Fatal("Reduced=true 时 ModalDialog 关闭应单帧瞬时卸载")
	}
	assertNoReactiveIssues(t, tester)
}

func TestOverlayPopoverNoHeaderDividerAndInstantClose(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	var anchor ui.Element
	popOpen := ui.NewSignal(false)

	tester := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(8)).Children(func() {
			ui.Text("底板基准文字").Style(s.FontSize(14), s.TextColor(p.Ink))
			ui.Box().Style(s.Height(120))
			ui.ButtonBase().Key("trigger").Style(s.Width(100), s.Height(30)).Label("打开浮层").Ref(&anchor)
		})
		ui.Show(popOpen, func() {
			Popover(PopoverSpec{
				Key:             "clean-pop",
				Anchor:          anchor,
				Placement:       PlacementTop,
				Align:           AlignStart,
				Width:           220,
				Surface:         SurfaceMenu,
				Label:           func() string { return "清爽浮层" },
				NoHeaderDivider: true,
				MotionPreset:    MotionInstant,
				OnClose:         func() { popOpen.Set(false) },
				Header: func() {
					ui.Row().Key("clean-hdr").Style(s.Width(s.Fill), s.Padding(8, 10, 2, 10)).Children(func() {
						ui.Text("标题无分隔线").Style(s.FontSize(12), s.TextColor(p.InkMuted))
					})
				},
				Body: func(_ ui.Element) {
					MenuItem(MenuItemSpec{
						Key:   "clean-item-1",
						Title: func() string { return "第一项" },
						OnClick: func() {
							popOpen.Set(false)
						},
					})
				},
			})
		})
	}, 420, 320)

	tester.Frame()
	basePix := bytes.Clone(tester.Image().Pix)

	// 1. 打开浮层并落定，校验标题与第一项之间不存在横贯卡片宽度的 1px 分隔线。
	popOpen.Set(true)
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

	// 2. 点击菜单项关闭浮层：MotionInstant 必须在当帧瞬间彻底还原底图，无半透明滞留残影。
	if err := tester.Click("第一项"); err != nil {
		t.Fatalf("点击第一项失败：%v", err)
	}
	tester.Frame()
	if popOpen.Peek() {
		t.Fatal("点击第一项后浮层应关闭")
	}
	if !bytes.Equal(basePix, tester.Image().Pix) {
		t.Fatal("MotionInstant 关闭当帧应立刻还原底图，不得残留半透明退场拖影")
	}
	assertNoReactiveIssues(t, tester)
}

func TestMenuSectionEmptyAndDialogActionButtonReactiveLabel(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	lang := ui.NewSignal("zh")
	runs := 0
	clicked := false
	tester := ui.NewTester(func() {
		runs++
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(280), s.Gap(6)).Children(func() {
			MenuSection("sec-live", func() string {
				if lang.Get() == "en" {
					return "Projects"
				}
				return "项目"
			}, 4)
			MenuEmpty(func() string {
				if lang.Get() == "en" {
					return "No matches"
				}
				return "无匹配项"
			})
			DialogActionButton("act-live", func() string {
				if lang.Get() == "en" {
					return "Save"
				}
				return "保存"
			}, DialogTonePrimary, false, func() { clicked = true })
		})
	}, 320, 180)
	defer tester.Close()
	tester.Frame()
	for _, want := range []string{"项目", "无匹配项", "保存"} {
		if !tester.HasText(want) {
			t.Fatalf("初始中文文案缺失 %q，texts=%v", want, tester.Texts())
		}
	}
	lang.Set("en")
	tester.Frame()
	if runs != 1 {
		t.Fatalf("语言切换不应重建根视图：runs=%d", runs)
	}
	for _, want := range []string{"Projects", "No matches", "Save"} {
		if !tester.HasText(want) {
			t.Fatalf("切换英文后未原位更新 %q，texts=%v", want, tester.Texts())
		}
	}
	if err := tester.Click("Save"); err != nil || !clicked {
		t.Fatalf("更新后点击 DialogActionButton 失败：err=%v clicked=%v", err, clicked)
	}
	assertNoReactiveIssues(t, tester)
}

func countMenuTextInkPixels(img *image.RGBA, bounds ui.Rect, bg s.Color) int {
	x0 := max(img.Bounds().Min.X, int(bounds.X)+34)
	x1 := min(img.Bounds().Max.X, int(bounds.X+bounds.W)-6)
	y0 := max(img.Bounds().Min.Y, int(bounds.Y)+2)
	y1 := min(img.Bounds().Max.Y, int(bounds.Y+bounds.H)-2)
	ink := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			px := img.RGBAAt(x, y)
			dr := int(px.R) - int(bg.R)
			dg := int(px.G) - int(bg.G)
			db := int(px.B) - int(bg.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db > 24 {
				ink++
			}
		}
	}
	return ink
}

func TestMenuItemTitleFallsBackToLabelWhenEmpty(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	var anchor ui.Element

	tester := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
			ui.ButtonBase().Key("trigger").Style(s.Width(100), s.Height(30)).Label("触发").Ref(&anchor)
		})
		Popover(PopoverSpec{
			Key:          "fallback-pop",
			Anchor:       anchor,
			Placement:    PlacementBottom,
			Align:        AlignStart,
			Width:        PopoverWidthCompact,
			MotionPreset: MotionInstant,
			Label:        func() string { return "回退测试菜单" },
			Body: func(_ ui.Element) {
				MenuItem(MenuItemSpec{
					Key:   "mi-label-only",
					Icon:  icons.Pencil,
					Label: func() string { return "编辑消息" },
				})
				MenuItem(MenuItemSpec{
					Key:      "mi-two-line-label-only",
					Icon:     icons.FileText,
					Label:    func() string { return "打开文件" },
					Subtitle: func() string { return "在预览面板查看" },
				})
			},
		})
	}, 480, 320)
	defer tester.Close()
	tester.Frame()
	tester.Frame()

	texts := tester.Texts()
	if slices.Contains(texts, "") {
		t.Fatalf("MenuItem 漏传 Title 时不应渲染空 ui.Text(\"\")，texts=%q", texts)
	}
	img := tester.Image()
	for _, want := range []string{"编辑消息", "打开文件"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("MenuItem Title 回退 Label 后文本树应包含 %q，texts=%q", want, texts)
		}
		info, ok := tester.AccessByRole(ui.RoleMenuItem, want)
		if !ok {
			t.Fatalf("未找到菜单项无障碍节点 %q", want)
		}
		if ink := countMenuTextInkPixels(img, info.Bounds, p.Float); ink < 15 {
			t.Fatalf("菜单项 %q 右侧文字区域未绘制可见文字（ink=%d bounds=%+v）", want, ink, info.Bounds)
		}
	}
	assertNoReactiveIssues(t, tester)
}

func TestModalAndConfirmDialogClickInsideDoesNotClose(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	open := ui.NewSignal(true)
	closed := 0
	confirmed := 0

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Show(open, func() {
			ConfirmDialog(ConfirmDialogSpec{
				DialogKey:    "inside-click-confirm",
				Title:        func() string { return "确认执行？" },
				Detail:       func() string { return "点击弹窗正文或空白区域不应关闭弹窗。" },
				CancelKey:    "inside-cancel",
				CancelLabel:  func() string { return "取消" },
				ConfirmKey:   "inside-confirm",
				ConfirmLabel: func() string { return "确认" },
				ConfirmTone:  DialogToneDanger,
				OnCancel: func() {
					closed++
					open.Set(false)
				},
				OnConfirm: func() {
					confirmed++
					open.Set(false)
				},
			})
		})
	}, 640, 480)
	defer tester.Close()
	tester.Frame()

	detailRect, ok := tester.Find("点击弹窗正文或空白区域不应关闭弹窗。")
	if !ok {
		t.Fatalf("找不到弹窗正文，texts=%v", tester.Texts())
	}
	dlgInfo, ok := tester.AccessByRole(ui.RoleDialog, "确认执行？")
	if !ok {
		t.Fatalf("找不到弹窗卡片无障碍节点，texts=%v", tester.Texts())
	}

	// 点击弹窗正文文字区：不得穿透到暗幕关闭弹窗。
	tester.ClickAt(ui.Point{X: detailRect.X + detailRect.W/2, Y: detailRect.Y + detailRect.H/2})
	tester.Frame()
	if !open.Peek() || closed != 0 {
		t.Fatalf("点击弹窗正文不应关闭弹窗：open=%v closed=%d", open.Peek(), closed)
	}

	// 点击弹窗卡片内边距空白区：不得穿透到暗幕关闭弹窗。
	tester.ClickAt(ui.Point{X: dlgInfo.Bounds.X + 8, Y: dlgInfo.Bounds.Y + 8})
	tester.Frame()
	if !open.Peek() || closed != 0 {
		t.Fatalf("点击弹窗内部空白区不应关闭弹窗：open=%v closed=%d", open.Peek(), closed)
	}

	// 点击弹窗外部暗幕：应正常关闭。
	tester.Press(ui.Point{X: 12, Y: 12}, 0)
	tester.Release(ui.Point{X: 12, Y: 12})
	tester.Frame()
	if open.Peek() || closed != 1 || confirmed != 0 {
		t.Fatalf("点击暗幕外部应关闭弹窗：open=%v closed=%d confirmed=%d", open.Peek(), closed, confirmed)
	}
	assertNoReactiveIssues(t, tester)
}

func TestConfirmDialogAndPopoverSurfaceUseDarkFloat(t *testing.T) {
	cases := []struct {
		name    string
		dark    bool
		w, h    float32
		wantHex string
	}{
		{name: "dark_normal", dark: true, w: 640, h: 420, wantHex: "#202020"},
		{name: "dark_compact", dark: true, w: 360, h: 260, wantHex: "#202020"},
		{name: "light_normal", dark: false, w: 640, h: 420, wantHex: "#FFFFFF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, s.Hex("#339cff"), 0.6)
			p.Reduced = true
			tester := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(p))
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell))
				ConfirmDialog(ConfirmDialogSpec{
					DialogKey:    "surface-bg-confirm",
					Title:        func() string { return "删除这个会话?" },
					Detail:       func() string { return "消息会被永久删除。" },
					CancelKey:    "surface-bg-cancel",
					CancelLabel:  func() string { return "取消" },
					ConfirmKey:   "surface-bg-confirm-btn",
					ConfirmLabel: func() string { return "删除" },
					ConfirmTone:  DialogToneDanger,
				})
			}, tc.w, tc.h)
			defer tester.Close()
			tester.Frame()

			dlgInfo, ok := tester.AccessByRole(ui.RoleDialog, "删除这个会话?")
			if !ok {
				t.Fatalf("找不到弹窗无障碍节点，texts=%v", tester.Texts())
			}
			// 采样卡片左下角内边距空白区，避开正文与右下角按钮。
			sampleX := int(dlgInfo.Bounds.X + 20)
			sampleY := int(dlgInfo.Bounds.Y + dlgInfo.Bounds.H - 20)
			got := tester.Image().RGBAAt(sampleX, sampleY)
			want := s.Hex(tc.wantHex)
			if got.R != want.R || got.G != want.G || got.B != want.B {
				t.Fatalf("%s 弹窗卡片底色异常: got=(%d,%d,%d) want=%s(%d,%d,%d)",
					tc.name, got.R, got.G, got.B, tc.wantHex, want.R, want.G, want.B)
			}
			assertNoReactiveIssues(t, tester)
		})
	}

	t.Run("dark_popover_menu", func(t *testing.T) {
		p := theme.Compute(true, s.Hex("#339cff"), 0.6)
		p.Reduced = true
		var anchor ui.Element
		tester := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(p))
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(p.Shell)).Children(func() {
				ui.Box().Key("pop-anchor").Style(s.Width(28), s.Height(28)).Ref(&anchor)
			})
			Popover(PopoverSpec{
				Key:          "dark-float-pop",
				Open:         func() bool { return true },
				Anchor:       anchor,
				Placement:    PlacementBottom,
				Align:        AlignStart,
				Width:        200,
				MotionPreset: MotionInstant,
				Label:        func() string { return "会话菜单" },
				Body: func(ui.Element) {
					MenuItem(MenuItemSpec{Key: "pop-pin", Title: func() string { return "置顶" }})
				},
			})
		}, 420, 320)
		defer tester.Close()
		tester.Frame()
		tester.Frame()

		menuInfo, ok := tester.AccessByRole(ui.RoleMenu, "会话菜单")
		if !ok {
			t.Fatalf("找不到菜单无障碍节点，texts=%v", tester.Texts())
		}
		// 采样菜单右下角空白区，避开左侧图标与文字。
		sampleX := int(menuInfo.Bounds.X + menuInfo.Bounds.W - 14)
		sampleY := int(menuInfo.Bounds.Y + menuInfo.Bounds.H - 14)
		got := tester.Image().RGBAAt(sampleX, sampleY)
		want := s.Hex("#202020")
		if got.R != want.R || got.G != want.G || got.B != want.B {
			t.Fatalf("深色 Popover 菜单底色异常: got=(%d,%d,%d) want=#202020(%d,%d,%d)",
				got.R, got.G, got.B, want.R, want.G, want.B)
		}
		assertNoReactiveIssues(t, tester)
	})
}
