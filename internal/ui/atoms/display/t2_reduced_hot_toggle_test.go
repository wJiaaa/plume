package display_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// TestT2RevealRowsHotRespondsToReduceMotionBidirectionally 验证 RevealRows 在挂载后热切
// ReduceMotion（on→off 恢复弹簧露出，off→on 途中立即收束停帧）且零信号违规。
func TestT2RevealRowsHotRespondsToReduceMotionBidirectionally(t *testing.T) {
	reducedSig := ui.NewSignal(true)
	rowsSig := ui.NewSignal(1)
	var clipEl ui.Element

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

		ui.Column().Style(s.Width(200), s.Height(200)).Children(func() {
			display.RevealRows("t2-rows", rowsSig, true, false, func() {
				ui.For(func() []int {
					n := rowsSig.Get()
					out := make([]int, n)
					for i := range out {
						out[i] = i
					}
					return out
				}, func(i int) int { return i }, func(i int) {
					ui.Box().Style(s.Width(100), s.Height(24))
				})
			})
			clipEl = ui.Box().Style(s.Width(10), s.Height(10))
		})
	}, 220, 220, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()
	_ = clipEl

	// 1. 初始 ReduceMotion=true 时新增行直接瞬切到位（不请求持续帧）。
	tt.Frame()
	rowsSig.Set(3)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("ReduceMotion=true 新增行不应起弹簧帧循环")
	}

	// 2. 热切 ReduceMotion=false 后再新增行，必须恢复双级弹簧动画（请求后续帧）。
	reducedSig.Set(false)
	tt.Frame()
	rowsSig.Set(6)
	tt.Frame()
	if !tt.FrameRequested() {
		t.Fatalf("热切 ReduceMotion=false 后新增行应恢复弹簧动画")
	}

	// 3. 弹簧播放途中热切 ReduceMotion=true，必须立即收束停帧。
	tt.Advance(16 * time.Millisecond)
	reducedSig.Set(true)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("弹簧途中热切 ReduceMotion=true 应立即收束停帧")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}

// TestT2RevealEntranceSnapsImmediatelyWhenReduceMotionEnabledMidFlight 验证 RevealEntrance
// 入场动画途中热切 ReduceMotion=true 立即停帧并满高到位。
func TestT2RevealEntranceSnapsImmediatelyWhenReduceMotionEnabledMidFlight(t *testing.T) {
	reducedSig := ui.NewSignal(false)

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

		ui.Column().Style(s.Width(200), s.Height(200)).Children(func() {
			display.RevealEntrance("t2-ent", true, false, func() {
				ui.Box().Style(s.Width(120), s.Height(60))
			})
		})
	}, 220, 220, ui.TesterOptions{Now: time.Unix(1_000_000, 0)})
	defer tt.Close()

	tt.Frame()
	tt.Advance(16 * time.Millisecond)
	if !tt.FrameRequested() {
		t.Fatalf("RevealEntrance 动画中应持续请求帧")
	}

	reducedSig.Set(true)
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("RevealEntrance 动画途中热切 ReduceMotion=true 后应立即停帧")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}
