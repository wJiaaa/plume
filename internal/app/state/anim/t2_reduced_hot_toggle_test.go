package anim_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/ui/tokens/theme"
)

// TestT2TrackCardCollapseExpandFloorHotReduceMotion 验证 TrackCardCollapseExpandFloor
// 在挂载后热切 ReduceMotion=true 时直接瞬切高度地板，零动画滞后。
func TestT2TrackCardCollapseExpandFloorHotReduceMotion(t *testing.T) {
	reducedSig := ui.NewSignal(false)
	collapsedSig := ui.NewSignal(false)
	var floors []float32

	tt := ui.NewTesterWith(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     false,
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)

		card := ui.Box().Style(
			s.Width(160),
			s.Height(func() s.Length {
				if collapsedSig.Get() {
					return s.Px(24)
				}
				return s.Px(120)
			}),
		)
		anim.TrackCardCollapseExpandFloor(collapsedSig, card, false, func(v float32) {
			floors = append(floors, v)
		})
	}, 200, 180, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	tt.Frame()
	// 折叠记录 expandedH=120
	collapsedSig.Set(true)
	tt.Frame()

	// 挂载后热切 ReduceMotion=true，再展开应单帧瞬切到 120 而非启动 240ms 过渡
	reducedSig.Set(true)
	tt.Frame()
	floors = nil
	collapsedSig.Set(false)
	tt.Frame()
	if len(floors) == 0 || floors[len(floors)-1] != 120 {
		t.Fatalf("热切 ReduceMotion=true 后展开地板应单帧瞬切到 120，got=%v", floors)
	}
	if tt.Animating() {
		t.Fatalf("ReduceMotion=true 展开地板后不应残留动画")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}

// TestT2DrawStreamTraceHotReduceMotion 验证 DrawStreamTrace 挂载后热切 ReduceMotion=true
// 立即停止动画帧循环，切回 false 后恢复。
func TestT2DrawStreamTraceHotReduceMotion(t *testing.T) {
	reducedSig := ui.NewSignal(false)
	arrivals := ui.NewSignalFunc([]anim.TextArrival{}, func(a, b []anim.TextArrival) bool { return len(a) == len(b) })

	tt := ui.NewTesterWith(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     false,
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)

		anim.DrawStreamTrace(arrivals, theme.AccentBlue, false)
	}, 120, 40, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	arrivals.Set(anim.AppendTextArrival(nil, time.Unix(1_000_000, 0), 12))
	tt.Frame()
	if tt.Timers() == 0 && !tt.FrameRequested() {
		t.Fatalf("ReduceMotion=false 时 DrawStreamTrace 应挂起刷新时钟（Timers/FrameRequested）")
	}

	reducedSig.Set(true)
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if tt.Timers() != 0 || tt.FrameRequested() {
		t.Fatalf("挂载后热切 ReduceMotion=true 时 DrawStreamTrace 应停止一切帧刷新：timers=%d frameReq=%v", tt.Timers(), tt.FrameRequested())
	}

	reducedSig.Set(false)
	tt.Frame()
	if tt.Timers() == 0 && !tt.FrameRequested() {
		t.Fatalf("挂载后热切 ReduceMotion=false 时 DrawStreamTrace 应恢复刷新时钟")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}
