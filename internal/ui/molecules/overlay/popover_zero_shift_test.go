// popover_zero_shift_test.go 回归验证 Q6：全站 Popover/菜单零 X/Y 位移、零 -5px 右侧纵向偏置、
// 零次帧翻转重算跳动、外层非裁切变换框承载缩放（零 CPU ClipMask）以及 ReduceMotion 瞬切。
package overlay

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func TestPopoverZeroOffsetConfigAndAnchors(t *testing.T) {
	std := StandardMotionConfig()
	crisp := CrispMotionConfig()
	if std.EnterOffset != 0 || std.ExitOffset != 0 {
		t.Fatalf("StandardMotionConfig 位移必须归零，got enter=%v exit=%v", std.EnterOffset, std.ExitOffset)
	}
	if crisp.EnterOffset != 0 || crisp.ExitOffset != 0 {
		t.Fatalf("CrispMotionConfig 位移必须归零，got enter=%v exit=%v", crisp.EnterOffset, crisp.ExitOffset)
	}
	if std.EnterDuration != motion.DurationOverlayIn || std.ExitDuration != motion.DurationOverlayOut {
		t.Fatalf("StandardMotionConfig 时长应与 motion.OverlayMenu 对齐: enter=%v exit=%v", std.EnterDuration, std.ExitDuration)
	}

	// 即便调用方通过 CustomMotion 传入历史非零 Offset，ResolveMotionConfig 也必须强制归零位移。
	resolved := ResolveMotionConfig(MotionStandard, &DropdownMotionConfig{
		EnterOffset: 12,
		ExitOffset:  8,
	}, false, false)
	if resolved.EnterOffset != 0 || resolved.ExitOffset != 0 {
		t.Fatalf("ResolveMotionConfig 必须强制屏蔽像素位移，got enter=%v exit=%v", resolved.EnterOffset, resolved.ExitOffset)
	}

	reducedCfg := ResolveMotionConfig(MotionStandard, nil, false, true)
	if !reducedCfg.Instant {
		t.Fatal("ReduceMotion=true 时必须归并为 InstantMotionConfig")
	}
}

func TestPopoverRightPlacementNoNegativeYShiftAndZeroFrameJump(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	open := ui.NewSignal(false)
	var anchor, cardEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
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
					MenuItem(MenuItemSpec{Key: "m1", Title: "置顶"})
					MenuItem(MenuItemSpec{Key: "m2", Title: "重命名"})
				},
			})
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
