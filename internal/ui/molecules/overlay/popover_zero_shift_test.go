// popover_zero_shift_test.go 回归验证 Q6：全站 Popover/菜单零 X/Y 位移、零 -5px 右侧纵向偏置、
// 零次帧翻转重算跳动、外层非裁切变换框承载缩放（零 CPU ClipMask）以及 ReduceMotion 瞬切。
package overlay

import (
	"bytes"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func TestPopoverZeroOffsetConfigAndAnchors(t *testing.T) {
	prof := motion.DefaultProfile()
	std := popoverPanelMotionSpec(MotionStandard, false, prof)
	crisp := popoverPanelMotionSpec(MotionCrisp, false, prof)
	if std.Transition.Animation.Duration != prof.Menu.Enter || std.Transition.ExitDuration != prof.Menu.Exit {
		t.Fatalf("MotionStandard 时长应与 DefaultProfile.Menu 对齐: got=(%v,%v) want=(%v,%v)",
			std.Transition.Animation.Duration, std.Transition.ExitDuration, prof.Menu.Enter, prof.Menu.Exit)
	}
	if crisp.Transition.Animation.Duration != prof.Crisp.Enter || crisp.Transition.ExitDuration != prof.Crisp.Exit {
		t.Fatalf("MotionCrisp 时长应与 DefaultProfile.Crisp 对齐: got=(%v,%v) want=(%v,%v)",
			crisp.Transition.Animation.Duration, crisp.Transition.ExitDuration, prof.Crisp.Enter, prof.Crisp.Exit)
	}
	if std.Transition.Flip || crisp.Transition.Flip {
		t.Fatal("浮层零位移微缩严禁开启 Transition.Flip")
	}

	// 空 Profile 回退标准常量时长。
	fallbackStd := popoverPanelMotionSpec(MotionStandard, false, motion.Profile{})
	fallbackCrisp := popoverPanelMotionSpec(MotionCrisp, false, motion.Profile{})
	if fallbackStd.Transition.Animation.Duration != motion.DurationOverlayIn || fallbackStd.Transition.ExitDuration != motion.DurationOverlayOut {
		t.Fatalf("空 Profile 下 MotionStandard 时长应回退常量: enter=%v exit=%v",
			fallbackStd.Transition.Animation.Duration, fallbackStd.Transition.ExitDuration)
	}
	if fallbackCrisp.Transition.Animation.Duration != motion.DurationOverlayCrispIn || fallbackCrisp.Transition.ExitDuration != motion.DurationOverlayCrispOut {
		t.Fatalf("空 Profile 下 MotionCrisp 时长应回退常量: enter=%v exit=%v",
			fallbackCrisp.Transition.Animation.Duration, fallbackCrisp.Transition.ExitDuration)
	}

	reducedSpec := popoverPanelMotionSpec(MotionStandard, true, prof)
	if reducedSpec.HasEnter || reducedSpec.HasExit {
		t.Fatal("ReduceMotion=true 时必须归并为瞬切空规格")
	}
}

func TestPopoverRightPlacementNoNegativeYShiftAndZeroFrameJump(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	open := ui.NewSignal(false)
	var anchor, cardEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(80, 40)).Children(func() {
			ui.ButtonBase().Key("more-btn").Style(s.Width(28), s.Height(28)).Label("更多").Ref(&anchor)
		})
		Popover(PopoverSpec{
			Key:       "zero-shift-right",
			Open:      open.Get,
			Anchor:    anchor,
			Placement: PlacementRight,
			Align:     AlignStart,
			Width:     PopoverWidthCompact,
			Surface:   SurfaceMenu,
			Label:     func() string { return "右侧菜单" },
			OnClose:   func() { open.Set(false) },
			OnCard: func(card ui.Element) {
				cardEl = card
			},
			Body: func(_ ui.Element) {
				MenuItem(MenuItemSpec{Key: "m1", Title: func() string { return "置顶" }})
				MenuItem(MenuItemSpec{Key: "m2", Title: func() string { return "重命名" }})
			},
		})
	}, 520, 360)
	defer tt.Close()
	tt.Frame()

	anchorRect := anchor.Bounds()
	open.Set(true)
	tt.Frame()
	firstBounds := cardEl.Bounds()

	// 推进至落定态，校验整个展开过程卡片布局坐标零跳动、且右侧菜单顶缘与锚点齐平（无历史 -5px 偏置）。
	for _, dt := range []time.Duration{16 * time.Millisecond, 32 * time.Millisecond, 64 * time.Millisecond, 120 * time.Millisecond} {
		tt.Advance(dt)
		tt.Frame()
		cur := cardEl.Bounds()
		if math.Abs(float64(cur.X-firstBounds.X)) > 0.5 || math.Abs(float64(cur.Y-firstBounds.Y)) > 0.5 {
			t.Fatalf("入场推进 %v 后卡片布局坐标不应跳动：first=%v cur=%v", dt, firstBounds, cur)
		}
	}

	settled := cardEl.Bounds()
	wantX := anchorRect.X + anchorRect.W + PopoverGap
	if math.Abs(float64(settled.X-wantX)) > 1.0 {
		t.Fatalf("右侧菜单 X 坐标应紧贴锚点右缘 +8px：got=%.1f want=%.1f", settled.X, wantX)
	}
	if math.Abs(float64(settled.Y-anchorRect.Y)) > 1.0 {
		t.Fatalf("右侧菜单顶缘应与锚点顶缘齐平（严禁历史 -5px 漂移）：cardY=%.1f anchorY=%.1f", settled.Y, anchorRect.Y)
	}
	assertNoReactiveIssues(t, tt)
}

// TestPopoverEnterActuallyFadesInFromTransparent 先红后绿回归：
// 验证 Enter 挂在根层 panel（l.root）上时 MyGo enters() 100% 生效，首帧从半透明渐入而非 100% 实底硬蹦。
func TestPopoverEnterActuallyFadesInFromTransparent(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	open := ui.NewSignal(false)
	var anchor, cardEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(s.Hex("#182026")))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(40)).Children(func() {
			ui.ButtonBase().Key("trigger").Style(s.Width(32), s.Height(28)).Label("打开").Ref(&anchor)
		})
		Popover(PopoverSpec{
			Key:       "enter-fade-pop",
			Open:      open.Get,
			Anchor:    anchor,
			Placement: PlacementRight,
			Align:     AlignStart,
			Width:     PopoverWidthCompact,
			Surface:   SurfaceMenu,
			Label:     func() string { return "淡入菜单" },
			OnClose:   func() { open.Set(false) },
			OnCard:    func(card ui.Element) { cardEl = card },
			Body: func(_ ui.Element) {
				MenuItem(MenuItemSpec{Key: "m1", Title: func() string { return "置顶" }})
				MenuItem(MenuItemSpec{Key: "m2", Title: func() string { return "重命名" }})
			},
		})
	}, 480, 320)
	defer tt.Close()

	tt.Frame()
	open.Set(true)
	tt.Frame() // t=0ms：首帧应处于 Opacity=0 起点，卡片中心像素应贴近深色底图而非 100% 白色卡片。
	r := cardEl.Bounds()
	cx, cy := int(r.X+r.W/2), int(r.Y+r.H/2)
	c0 := tt.Image().RGBAAt(cx, cy)

	tt.Advance(24 * time.Millisecond)
	tt.Frame()
	cMid := tt.Image().RGBAAt(cx, cy)

	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	cFinal := tt.Image().RGBAAt(cx, cy)

	if cFinal.R < 240 {
		t.Fatalf("稳态浅色菜单中心应接近白色，got=%v", cFinal)
	}
	// Tester.Frame() 推进首帧时钟（~16.7ms），SatinOpen 快起曲线下首帧应处于半透明淡入中段，绝不可直接满不透明 255 硬蹦。
	if c0.R >= 210 {
		t.Fatalf("入场首帧应处于透明淡入过程（防 Enter 被 MyGo 跳过直接 100%% 不透明硬蹦），got=%v final=%v", c0, cFinal)
	}
	if cMid.R <= c0.R+10 || cMid.R >= cFinal.R-2 {
		t.Fatalf("入场中段 t+24ms 应呈严格单调渐显过渡：c0=%v cMid=%v cFinal=%v", c0, cMid, cFinal)
	}
	assertNoReactiveIssues(t, tt)
}

// TestPopoverRightMenuZeroJitterWhenTriggerButtonClicked 回归验证真实按压带 HasExpanded 的图标锚点按钮时，
// 按钮不发生 PressScale 回弹、右侧菜单外框在松手后的 120ms 内严格 0.00px 水平抖动。
func TestPopoverRightMenuZeroJitterWhenTriggerButtonClicked(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	open := ui.NewSignal(false)
	var anchor, cardEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(80, 40)).Children(func() {
			action.IconButton(action.IconSpec{
				Key:         "row-more-btn",
				Icon:        icons.MoreHorizontal,
				Label:       func() string { return "会话操作" },
				Size:        22,
				IconSize:    13,
				Active:      open.Get,
				Expanded:    open.Get,
				HasExpanded: true,
				Ref:         &anchor,
				OnClick:     func() { open.Set(!open.Peek()) },
			})
		})
		Popover(PopoverSpec{
			Key:       "no-jitter-right",
			Open:      open.Get,
			Anchor:    anchor,
			Placement: PlacementRight,
			Align:     AlignStart,
			Width:     PopoverWidthCompact,
			Surface:   SurfaceMenu,
			Label:     func() string { return "会话操作菜单" },
			OnClose:   func() { open.Set(false) },
			OnCard:    func(card ui.Element) { cardEl = card },
			Body: func(_ ui.Element) {
				MenuItem(MenuItemSpec{Key: "m1", Title: func() string { return "置顶" }})
				MenuItem(MenuItemSpec{Key: "m2", Title: func() string { return "删除" }, Danger: true})
			},
		})
	}, 520, 360)
	defer tt.Close()

	tt.Frame()
	baseAnchor := anchor.Bounds()
	pt := ui.Point{X: baseAnchor.X + baseAnchor.W/2, Y: baseAnchor.Y + baseAnchor.H/2}
	tt.Press(pt, 0)
	tt.Advance(64 * time.Millisecond)
	tt.Frame()
	if cur := anchor.Bounds(); math.Abs(float64(cur.W-baseAnchor.W)) > 0.01 || math.Abs(float64(cur.X-baseAnchor.X)) > 0.01 {
		t.Fatalf("菜单锚点按钮按下期间不应缩进变形：base=%v cur=%v", baseAnchor, cur)
	}
	tt.Release(pt)
	tt.Frame()
	if !open.Peek() {
		t.Fatal("松开锚点按钮后应打开右侧菜单")
	}

	wantLeft := baseAnchor.X + baseAnchor.W + PopoverGap
	prevW := float32(0)
	for i := 0; i < 10; i++ {
		cur := cardEl.Bounds()
		if math.Abs(float64(cur.X-wantLeft)) > 0.05 {
			t.Fatalf("第 %d 帧右侧菜单左边缘必须钉死在锚点右缘 +8px（零向右抖动）：got=%.3f want=%.3f", i, cur.X, wantLeft)
		}
		if cur.W+0.01 < prevW {
			t.Fatalf("第 %d 帧菜单宽度应单调原位微展不得回跳：prev=%.3f cur=%.3f", i, prevW, cur.W)
		}
		prevW = cur.W
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	settled := cardEl.Bounds()
	if math.Abs(float64(settled.X-wantLeft)) > 0.05 || math.Abs(float64(settled.W-PopoverWidthCompact)) > 0.5 {
		t.Fatalf("落定态右侧菜单应精确停在 X=%.1f W=%.1f，got=%v", wantLeft, PopoverWidthCompact, settled)
	}
	assertNoReactiveIssues(t, tt)
}

// TestModalDialogUsesOverlayDialogMotionAndPreservesExit 验证 ModalDialog 统一走 OverlayDialog/OverlayBackdrop：
// 入场渐显、关闭中段保活文字零空壳、退场结束彻底还原底图。
func TestModalDialogUsesOverlayDialogMotionAndPreservesExit(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	open := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Bind(theme.StaticReader(p))
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill))
		ui.Show(open.Get, func() {
			ModalDialog(ModalDialogSpec{
				DialogKey: "unified-motion-dlg",
				Label:     func() string { return "统一动效弹窗" },
				Width:     320,
				OnClose:   func() { open.Set(false) },
				Body: func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
						ui.Text("确认执行此操作").Style(s.FontSize(14), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
					})
				},
			})
		})
	}, 480, 320)
	defer tt.Close()

	tt.Frame()
	bareBg := bytes.Clone(tt.Image().Pix)

	open.Set(true)
	tt.Frame()
	// 首帧处于 OverlayBackdrop/OverlayDialog 渐显起点，暗幕角落不应直接满压暗。
	corner0 := tt.Image().RGBAAt(12, 12)
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	cornerSteady := tt.Image().RGBAAt(12, 12)
	if cornerSteady.R >= corner0.R-20 {
		t.Fatalf("ModalDialog 应经 OverlayBackdrop 从透明渐暗至稳态：t0=%v steady=%v", corner0, cornerSteady)
	}
	titleRect, ok := tt.Find("确认执行此操作")
	if !ok {
		t.Fatal("稳态 ModalDialog 应显示标题文案")
	}

	open.Set(false)
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	midExit := tt.Image()
	if bytes.Equal(bareBg, midExit.Pix) {
		t.Fatal("ModalDialog 关闭 60ms 时应处于 150ms OverlayDialog 退场途中")
	}
	if n := distinctColorsInRect(midExit, titleRect); n < 4 {
		t.Fatalf("ModalDialog 退场 60ms 时卡片内部文字应完整保留（零空壳），distinctColors=%d", n)
	}

	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if !bytes.Equal(bareBg, tt.Image().Pix) {
		t.Fatal("ModalDialog 退场结束后应彻底卸载还原底图")
	}
	assertNoReactiveIssues(t, tt)
}
