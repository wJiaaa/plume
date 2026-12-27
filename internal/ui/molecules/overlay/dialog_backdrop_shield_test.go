// dialog_backdrop_shield_test.go 回归验证 ModalDialog 嵌套在 DialogHost 内、Prewarm 预热、
// 反复开关、无 DragWindow 标题栏、深浅主题动态重算样式下的防穿透稳定性，以及 RoleDialog 零 ActionPress 契约。
package overlay

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

func assertRoleNoActionPress(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) {
	t.Helper()
	info, ok := tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("Access 树中未找到无障碍节点 (%v, %q)，all=%+v", role, name, tt.AccessAll())
	}
	if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("无障碍节点 (%v, %q) 尺寸异常：%v", role, name, info.Bounds)
	}
	if info.Focusable {
		t.Fatalf("无障碍容器节点 (%v, %q) 不应可聚焦（避免像按钮被读屏播报）", role, name)
	}
}

func assertButtonHasActionPress(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("Access 树中未找到对照按钮 %q，all=%+v", name, tt.AccessAll())
	}
	if !info.Focusable || info.Disabled {
		t.Fatalf("对照按钮 %q 应可聚焦且未禁用：focusable=%v disabled=%v", name, info.Focusable, info.Disabled)
	}
}

func TestModalDialogNestedInDialogHostBackdropShieldAndA11y(t *testing.T) {
	darkSig := ui.NewSignal(false)
	parentOpen := ui.NewSignal(true)
	childOpen := ui.NewSignal(false)
	inputSig := ui.NewSignal("")
	parentBackdropPresses := 0
	childCloses := 0
	suppressParent := false

	tester := ui.NewTester(func() {
		palRes := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   s.Hex("#339cff"),
				Contrast: 0.5,
				Reduced:  true,
			}
		})
		theme.Bind(palRes)
		r := theme.Reader()
		ui.Current().Root().Style(s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })))

		// 模拟主设置弹窗（DialogHost，故意不挂 DragWindow 模拟 Windows/Linux 无标题栏拖动标志场景）。
		hostDialog := BindDialogHost(nil, parentOpen.Get, func() bool { return true })
		ui.Show(hostDialog.Mounted.Get, func() {
			hostDialog.Build(DialogHostSpec{
				BackdropKey: "nested-parent-backdrop",
				HostKey:     "nested-parent-host",
				OnBackdropPress: func(down bool) {
					if !down {
						suppressParent = false
						return
					}
					if childOpen.Peek() {
						suppressParent = true
						return
					}
					if !suppressParent {
						parentBackdropPresses++
						parentOpen.Set(false)
					}
				},
			}, func() {
				card := ui.Row().Key("nested-parent-card").Style(
					s.Width(640), s.Height(420), s.BorderWidth(1), s.Overflow(s.Clip),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RDialog), s.Background(cur.Float), s.BorderColor(cur.LineFloat))
					}),
				).Role(ui.RoleDialog).Label("设置主弹窗")
				hostDialog.BindCard(card)
				// 在 BindCard 之后叠加 s.Dynamic 模拟主题动态样式重算，验证不会覆盖或清除 flagHovers。
				card.Style(s.Dynamic(func() s.Attr {
					return theme.DialogShadowAttr(r.Get().DarkMix)
				}))
				card.Children(func() {
					// 左侧导航栏（底部保留大块空白区）。
					ui.Column().Key("nested-parent-nav").Style(
						s.Width(180), s.Height(s.Fill), s.Padding(16), s.Gap(8),
					).Children(func() {
						ui.Text("模型配置")
					})
					// 右侧工作区：无 DragWindow 标题栏 + 打开二级弹窗按钮。
					ui.Column().Key("nested-parent-right").Style(
						s.Grow(1), s.Height(s.Fill),
					).Children(func() {
						ui.Row().Key("nested-parent-header").Style(
							s.Width(s.Fill), s.Height(46), s.Padding(0, 16), s.Align(s.Center),
						).Children(func() {
							ui.Text("模型设置标题")
						})
						ui.Column().Style(s.Grow(1), s.Padding(20), s.Gap(12)).Children(func() {
							DialogActionButton("open-child-btn", func() string { return "添加供应商" }, DialogTonePrimary, false, func() {
								childOpen.Set(true)
							})
						})
					})
				})
			})
		})

		// 嵌套二级弹窗（ModalDialog，模拟「添加模型供应商」表单）。
		ui.Show(childOpen, func() {
			ModalDialog(ModalDialogSpec{
				BackdropKey: "nested-child-backdrop",
				DialogKey:   "nested-child-dialog",
				Label:       func() string { return "添加模型供应商" },
				Width:       420,
				OnClose: func() {
					childCloses++
					childOpen.Set(false)
				},
				Body: func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(16)).Children(func() {
						ui.Text("添加模型供应商")
						ui.Text("名称")
						ui.TextInputBase(inputSig).Key("nested-child-input").Label("供应商名称").Style(
							s.Width(s.Fill), s.Height(34),
						)
						ui.Box().Style(s.Width(s.Fill), s.Height(40))
						ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
							ui.Spacer()
							DialogActionButton("nested-child-cancel", func() string { return "取消" }, DialogToneSecondary, false, func() {
								childCloses++
								childOpen.Set(false)
							})
						})
					})
				},
			})
		})
	}, 960, 640)
	defer tester.Close()
	tester.Frame()

	// 1. 打开嵌套二级弹窗并验证无障碍树动作契约。
	if err := tester.Click("添加供应商"); err != nil {
		t.Fatalf("点击打开二级弹窗按钮失败：%v", err)
	}
	tester.Frame()
	if !childOpen.Peek() {
		t.Fatal("点击添加供应商后应打开二级弹窗")
	}

	childInfo, okChild := tester.AccessByRole(ui.RoleDialog, "添加模型供应商")
	if !okChild {
		t.Fatalf("找不到二级弹窗 RoleDialog，all=%+v", tester.AccessAll())
	}
	assertRoleNoActionPress(t, tester, ui.RoleDialog, "添加模型供应商")
	assertButtonHasActionPress(t, tester, "取消")

	// 2. 点击二级弹窗内部表单空白与底部 Spacer 空白：均不关闭二级或主弹窗。
	clickChildPoints := []struct {
		name string
		pt   ui.Point
	}{
		{"二级弹窗顶部内衬", ui.Point{X: childInfo.Bounds.X + 12, Y: childInfo.Bounds.Y + 10}},
		{"二级弹窗表单中间留白", ui.Point{X: childInfo.Bounds.X + childInfo.Bounds.W/2, Y: childInfo.Bounds.Y + childInfo.Bounds.H - 72}},
		{"二级弹窗底部 Spacer 空白", ui.Point{X: childInfo.Bounds.X + 40, Y: childInfo.Bounds.Y + childInfo.Bounds.H - 28}},
	}
	for _, tc := range clickChildPoints {
		tester.ClickAt(tc.pt)
		tester.Frame()
		if !childOpen.Peek() || !parentOpen.Peek() || childCloses != 0 || parentBackdropPresses != 0 {
			t.Fatalf("点击%s不应关闭任何弹窗：childOpen=%v parentOpen=%v childCloses=%d parentBackdropPresses=%d",
				tc.name, childOpen.Peek(), parentOpen.Peek(), childCloses, parentBackdropPresses)
		}
	}

	// 3. 深浅主题动态切换（浅→深→浅）后再次点击二级弹窗空白区：护盾持续生效不关闭。
	for _, dark := range []bool{true, false} {
		darkSig.Set(dark)
		tester.SetDark(dark)
		tester.Frame()
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		tester.ClickAt(ui.Point{X: childInfo.Bounds.X + 40, Y: childInfo.Bounds.Y + childInfo.Bounds.H - 28})
		tester.Frame()
		if !childOpen.Peek() || !parentOpen.Peek() {
			t.Fatalf("切换主题 dark=%v 后点击二级弹窗底部空白不应关闭：childOpen=%v parentOpen=%v",
				dark, childOpen.Peek(), parentOpen.Peek())
		}
	}

	// 4. 点击二级弹窗外部暗幕：仅关闭二级弹窗，绝不穿透关闭底下的主弹窗！
	childOutsidePt := ui.Point{X: 16, Y: 16}
	tester.Press(childOutsidePt, 0)
	tester.Release(childOutsidePt)
	tester.Frame()
	if childOpen.Peek() || childCloses != 1 {
		t.Fatalf("点击二级暗幕应关闭二级弹窗：childOpen=%v childCloses=%d", childOpen.Peek(), childCloses)
	}
	if !parentOpen.Peek() || parentBackdropPresses != 0 {
		t.Fatalf("点击二级暗幕绝不应穿透关闭底层主弹窗：parentOpen=%v parentBackdropPresses=%d",
			parentOpen.Peek(), parentBackdropPresses)
	}

	// 5. 回到主弹窗：验证 RoleDialog 不暴露 ActionPress，且无 DragWindow 标题栏/左导航空白点击不关闭。
	parentInfo, okParent := tester.AccessByRole(ui.RoleDialog, "设置主弹窗")
	if !okParent {
		t.Fatalf("关闭二级弹窗后应恢复主弹窗 RoleDialog 可见，all=%+v", tester.AccessAll())
	}
	assertRoleNoActionPress(t, tester, ui.RoleDialog, "设置主弹窗")

	parentInsidePoints := []struct {
		name string
		pt   ui.Point
	}{
		{"主弹窗无 DragWindow 标题栏空白", ui.Point{X: parentInfo.Bounds.X + 420, Y: parentInfo.Bounds.Y + 22}},
		{"主弹窗左侧导航底部空白", ui.Point{X: parentInfo.Bounds.X + 80, Y: parentInfo.Bounds.Y + parentInfo.Bounds.H - 30}},
		{"主弹窗右下角空白", ui.Point{X: parentInfo.Bounds.X + parentInfo.Bounds.W - 24, Y: parentInfo.Bounds.Y + parentInfo.Bounds.H - 24}},
	}
	for _, tc := range parentInsidePoints {
		tester.ClickAt(tc.pt)
		tester.Frame()
		if !parentOpen.Peek() || parentBackdropPresses != 0 {
			t.Fatalf("点击%s不应关闭主弹窗：parentOpen=%v parentBackdropPresses=%d",
				tc.name, parentOpen.Peek(), parentBackdropPresses)
		}
	}

	// 6. 点击主弹窗外部暗幕：正常关闭。
	tester.Press(ui.Point{X: 16, Y: 16}, 0)
	tester.Release(ui.Point{X: 16, Y: 16})
	tester.Frame()
	if parentOpen.Peek() || parentBackdropPresses != 1 {
		t.Fatalf("点击主弹窗外部暗幕应关闭主弹窗：parentOpen=%v parentBackdropPresses=%d",
			parentOpen.Peek(), parentBackdropPresses)
	}
	assertNoReactiveIssues(t, tester)
}

func TestDialogHostPrewarmReopenAndDynamicStylePreserveShield(t *testing.T) {
	openSig := ui.NewSignal(false)
	prewarmSig := ui.NewSignal(true)
	accentDarkSig := ui.NewSignal(false)
	backdropCloses := 0

	tester := ui.NewTester(func() {
		palRes := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     accentDarkSig.Get(),
				Accent:   s.Hex("#339cff"),
				Contrast: 0.5,
				Reduced:  true,
			}
		})
		theme.Bind(palRes)
		r := theme.Reader()
		dialog := BindDialogHost(nil, openSig.Get, func() bool { return true })
		renderBody := func(prewarm bool) {
			dialog.Build(DialogHostSpec{
				BackdropKey: "prewarm-backdrop",
				HostKey:     "prewarm-host",
				Prewarm:     prewarm,
				OnBackdropPress: func(down bool) {
					if down && openSig.Peek() {
						backdropCloses++
						openSig.Set(false)
					}
				},
			}, func() {
				card := ui.Column().Key("prewarm-card").Style(
					s.Width(360), s.Height(220), s.Padding(16),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RDialog), s.Background(cur.Float))
					}),
				).Role(ui.RoleDialog).Label("预热复开弹窗")
				dialog.BindCard(card)
				card.Style(s.Dynamic(func() s.Attr {
					return s.Of(s.BorderWidth(1), s.BorderColor(r.Get().LineFloat))
				}))
				card.Children(func() {
					ui.Text("预热弹窗正文")
				})
			})
		}
		realMounted := func() bool { return openSig.Get() || dialog.Mounted.Get() }
		ui.Show(realMounted, func() { renderBody(false) })
		ui.Show(func() bool { return !realMounted() && prewarmSig.Get() }, func() { renderBody(true) })
	}, 640, 480)
	defer tester.Close()

	// 1. 先跑一帧预热，再卸掉预热分支。
	tester.Frame()
	prewarmSig.Set(false)
	tester.Frame()

	// 2. 连续两轮打开→切主题→点内部空白不关→点暗幕关闭，验证反复开关后护盾不丢失。
	for round := 1; round <= 2; round++ {
		openSig.Set(true)
		tester.Frame()

		info, ok := tester.AccessByRole(ui.RoleDialog, "预热复开弹窗")
		if !ok {
			t.Fatalf("第 %d 轮打开后找不到 RoleDialog", round)
		}
		assertRoleNoActionPress(t, tester, ui.RoleDialog, "预热复开弹窗")

		accentDarkSig.Set(round%2 == 1)
		tester.SetDark(round%2 == 1)
		tester.Frame()

		tester.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W - 12, Y: info.Bounds.Y + info.Bounds.H - 12})
		tester.Frame()
		if !openSig.Peek() || backdropCloses != round-1 {
			t.Fatalf("第 %d 轮点击卡片内部空白不应触发关闭：open=%v backdropCloses=%d", round, openSig.Peek(), backdropCloses)
		}

		tester.Press(ui.Point{X: 10, Y: 10}, 0)
		tester.Release(ui.Point{X: 10, Y: 10})
		tester.Frame()
		if openSig.Peek() || backdropCloses != round {
			t.Fatalf("第 %d 轮点击暗幕应正常关闭：open=%v backdropCloses=%d", round, openSig.Peek(), backdropCloses)
		}
	}
	assertNoReactiveIssues(t, tester)
}

func TestDialogHostPrewarmAndExitDoNotCoverUnderlyingWebView(t *testing.T) {
	openSig := ui.NewSignal(false)
	prewarmSig := ui.NewSignal(true)
	page := &ui.TestWebView{}
	backdropPresses := 0
	var hostRef *DialogHost

	tester := ui.NewTesterWith(func() {
		pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(pal))
		r := theme.Reader()
		ui.Current().Root().Style(s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })))

		// 底层铺满全窗的原生 WebView，用于检验 MyGo covers() 是否被预热或退场暗幕误挡。
		ui.WebView(page).Key("under-wv").Style(s.Width(s.Fill), s.Height(s.Fill))

		dialog := BindDialogHost(nil, openSig.Get, func() bool { return false })
		hostRef = dialog
		renderBody := func(prewarm bool) {
			dialog.Build(DialogHostSpec{
				BackdropKey: "wv-cover-backdrop",
				HostKey:     "wv-cover-host",
				Prewarm:     prewarm,
				OnBackdropPress: func(down bool) {
					if down && openSig.Peek() {
						backdropPresses++
						openSig.Set(false)
					}
				},
			}, func() {
				card := ui.Column().Key("wv-cover-card").Style(
					s.Width(300), s.Height(180), s.Padding(16),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RDialog), s.Background(cur.Float))
					}),
				).Role(ui.RoleDialog).Label("底层网页验证弹窗")
				dialog.BindCard(card)
				card.Children(func() {
					ui.Text("卡片正文")
				})
			})
		}
		realMounted := func() bool { return openSig.Get() || dialog.Mounted.Get() }
		ui.Show(realMounted, func() { renderBody(false) })
		ui.Show(func() bool { return !realMounted() && prewarmSig.Get() }, func() { renderBody(true) })
	}, 640, 480, ui.TesterOptions{Now: time.Unix(1000, 0)})
	defer tester.Close()

	outerPt := ui.Point{X: 20, Y: 20}
	cardCenterPt := ui.Point{X: 320, Y: 240}

	// 1. 空闲预热期（Prewarm=true）：全屏 backdrop 已 Hidden 且 BindCard 不挂 BlockBackdropPointerAttr，
	// 底层 WebView 在暗幕外围与卡片位置均不得命中 covers() 遮挡。
	tester.Frame()
	if got := tester.WebViewAt(outerPt); got != page {
		t.Fatalf("Prewarm 预热期全屏 backdrop 不得挡住底层 WebView 点击，got=%v", got)
	}
	if got := tester.WebViewAt(cardCenterPt); got != page {
		t.Fatalf("Prewarm 预热期 BindCard 不得挂 BlockBackdropPointerAttr 挡住底层 WebView，got=%v", got)
	}
	prewarmSig.Set(false)
	tester.Frame()

	// 2. 正常打开期：模态层与可点暗幕应拦截底层 WebView 点击；卡片内部点击不误关。
	openSig.Set(true)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	if got := tester.WebViewAt(outerPt); got != nil {
		t.Fatalf("弹窗打开期暗幕应遮挡底层 WebView，got=%v", got)
	}
	if got := tester.WebViewAt(cardCenterPt); got != nil {
		t.Fatalf("弹窗打开期卡片应遮挡底层 WebView，got=%v", got)
	}
	tester.ClickAt(cardCenterPt)
	tester.Frame()
	if !openSig.Peek() || backdropPresses != 0 {
		t.Fatalf("打开期点击卡片内部空白不应穿透到暗幕关闭：open=%v presses=%d", openSig.Peek(), backdropPresses)
	}

	// 3. 退场动画期间（open=false 但 Mounted=true）：backdrop 仍绘制渐变淡出，但可点层已 Hidden，
	// 底层 WebView 在全屏暗幕区域必须立即可点、不再命中 covers()。
	openSig.Set(false)
	tester.Frame()
	tester.Frame()
	if !hostRef.Mounted.Peek() {
		t.Fatal("退场第 2 帧宿主应仍处于淡出挂载期")
	}
	if got := tester.WebViewAt(outerPt); got != page {
		t.Fatalf("退场动画期间全屏 backdrop 不得继续留在 covers() 吃掉底层 WebView 点击，got=%v", got)
	}

	// 4. 退场半途反向重开（模拟 Cmd+K / 设置半途折返）：宿主常驻不丢生命周期，护盾与暗幕关闭均正常恢复。
	openSig.Set(true)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	if got := tester.WebViewAt(outerPt); got != nil {
		t.Fatalf("半途反向重开后暗幕应重新接管指针遮挡，got=%v", got)
	}
	tester.ClickAt(cardCenterPt)
	tester.Frame()
	if !openSig.Peek() || backdropPresses != 0 {
		t.Fatalf("半途重开后卡片防穿透护盾不应失效：open=%v presses=%d", openSig.Peek(), backdropPresses)
	}
	tester.Press(outerPt, 0)
	tester.Release(outerPt)
	tester.Frame()
	if openSig.Peek() || backdropPresses != 1 {
		t.Fatalf("半途重开后点击暗幕外围应正常关闭：open=%v presses=%d", openSig.Peek(), backdropPresses)
	}
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	assertNoReactiveIssues(t, tester)
}

func TestDialogHostPrewarmAndLeavingNeverCoversWebView(t *testing.T) {
	openSig := ui.NewSignal(false)
	prewarmSig := ui.NewSignal(true)
	inputSig := ui.NewSignal("")
	page := &ui.TestWebView{}
	var (
		hostRef    *DialogHost
		titlebarEl ui.Element
		inputEl    ui.Element
		btnEl      ui.Element
		cardEl     ui.Element
	)

	tester := ui.NewTesterWith(func() {
		pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
		theme.Bind(theme.StaticReader(pal))
		r := theme.Reader()
		ui.Current().Root().Style(s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })))

		ui.WebView(page).Key("wv-interactive-under").Style(s.Width(s.Fill), s.Height(s.Fill))

		dialog := BindDialogHost(nil, openSig.Get, func() bool { return false })
		hostRef = dialog
		renderBody := func(prewarm bool) {
			dialog.Build(DialogHostSpec{
				BackdropKey: "wv-int-backdrop",
				HostKey:     "wv-int-host",
				Prewarm:     prewarm,
				OnBackdropPress: func(down bool) {
					if down && openSig.Peek() {
						openSig.Set(false)
					}
				},
			}, func() {
				card := ui.Column().Key("wv-int-card").Style(
					s.Width(320), s.Height(220), s.Overflow(s.Clip),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RDialog), s.Background(cur.Float))
					}),
				).Role(ui.RoleDialog).Label("交互控件遮挡回归窗").Ref(&cardEl)
				dialog.BindCard(card)
				if !prewarm {
					card.OverlayShortcut(0, ui.KeyEscape, func() {
						openSig.Set(false)
					})
				}
				card.Children(func() {
					ui.Row().Key("wv-int-titlebar").Style(
						s.Width(s.Fill), s.Height(36), s.Padding(0, 14), s.Align(s.Center),
					).DragWindow().Ref(&titlebarEl).Children(func() {
						ui.Text("可拖动标题栏")
					})
					ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Padding(14), s.Gap(12)).Children(func() {
						ui.TextInputBase(inputSig).Key("wv-int-input").Label("输入测试").Style(
							s.Width(s.Fill), s.Height(34),
						).Ref(&inputEl)
						btnEl = action.Button(action.ButtonSpec{
							Key:   "wv-int-btn",
							Label: func() string { return "确认操作" },
							Tone:  action.TonePrimary,
							Size:  action.SizeMD,
						})
					})
				})
			})
		}
		realMounted := func() bool { return openSig.Get() || dialog.Mounted.Get() }
		ui.Show(realMounted, func() { renderBody(false) })
		ui.Show(func() bool { return !realMounted() && prewarmSig.Get() }, func() { renderBody(true) })
	}, 640, 480, ui.TesterOptions{Now: time.Unix(2000, 0)})
	defer tester.Close()

	outerPt := ui.Point{X: 20, Y: 20}
	requireCenter := func(name string, el ui.Element) ui.Point {
		t.Helper()
		b := el.Bounds()
		if b.W <= 0 || b.H <= 0 {
			t.Fatalf("%s 边界为空：%v", name, b)
		}
		return b.Center()
	}
	assertPoints := func(stage string, wantCovered bool, pts map[string]ui.Point) {
		t.Helper()
		for name, pt := range pts {
			got := tester.WebViewAt(pt)
			if wantCovered && got == page {
				t.Fatalf("%s：%s(%v) 应被弹窗模态遮挡，但穿透到了底层 WebView", stage, name, pt)
			}
			if !wantCovered && got != page {
				t.Fatalf("%s：%s(%v) 不得遮挡底层 WebView，got=%v", stage, name, pt, got)
			}
		}
	}

	// (a) 预热期（Prewarm=true）：即便卡片内包含真实 Button / TextInput / DragWindow，所有命中点必须直达底层 WebView。
	tester.Frame()
	prewarmPts := map[string]ui.Point{
		"outer":    outerPt,
		"card":     requireCenter("prewarm card", cardEl),
		"titlebar": requireCenter("prewarm titlebar", titlebarEl),
		"input":    requireCenter("prewarm input", inputEl),
		"button":   requireCenter("prewarm button", btnEl),
	}
	assertPoints("预热期", false, prewarmPts)
	prewarmSig.Set(false)
	tester.Frame()

	// (b) 正常打开期：弹窗完全拦截底层 WebView（暗幕、卡片中心、标题栏、输入框、按钮均不可穿透）。
	openSig.Set(true)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	livePts := map[string]ui.Point{
		"outer":    outerPt,
		"card":     requireCenter("open card", cardEl),
		"titlebar": requireCenter("open titlebar", titlebarEl),
		"input":    requireCenter("open input", inputEl),
		"button":   requireCenter("open button", btnEl),
	}
	assertPoints("打开稳态", true, livePts)

	// (c) 退场第 2 帧（open=false 且 Mounted=true）：卡片与全部交互子控件立即退出 covers()，底层 WebView 可点。
	openSig.Set(false)
	tester.Frame()
	tester.Frame()
	if !hostRef.Mounted.Peek() {
		t.Fatal("退场第 2 帧宿主应仍处于淡出挂载期（Mounted==true）")
	}
	assertPoints("退场第 2 帧", false, livePts)

	// (d) 退场半途重开：模态拦截立即在所有点位恢复。
	openSig.Set(true)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	assertPoints("半途重开", true, livePts)

	// (e) 按 Esc 关闭：退场挂载期即刻释放底层 WebView，彻底卸载后仍保持透传。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Frame()
	if openSig.Peek() || !hostRef.Mounted.Peek() {
		t.Fatalf("按 Esc 后第 2 帧应进入退场挂载期：open=%v mounted=%v", openSig.Peek(), hostRef.Mounted.Peek())
	}
	assertPoints("Esc 退场第 2 帧", false, livePts)

	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if hostRef.Mounted.Peek() {
		t.Fatal("退场结束后宿主应彻底卸载")
	}
	assertPoints("Esc 退场完成", false, livePts)
	assertNoReactiveIssues(t, tester)
}
