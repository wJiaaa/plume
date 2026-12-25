package motion

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestEasingEndpointsAndMonotonicity(t *testing.T) {
	curves := []struct {
		name string
		fn   ui.Easing
	}{
		{"EaseOut", EaseOut},
		{"EaseOutStrong", EaseOutStrong},
		{"EaseIn", EaseIn},
		{"EaseInOut", EaseInOut},
		{"EaseOvershoot", EaseOvershoot},
		{"EaseOpen", EaseOpen},
		{"EaseSpring", EaseSpring},
		{"EaseReplySpring", EaseReplySpring},
		{"EaseLinear", EaseLinear},
	}
	for _, tc := range curves {
		if got := tc.fn(0); got != 0 {
			t.Fatalf("%s(0) = %v, want 0", tc.name, got)
		}
		if got := tc.fn(1); got != 1 {
			t.Fatalf("%s(1) = %v, want 1", tc.name, got)
		}
		mid := tc.fn(0.5)
		if mid <= 0 {
			t.Fatalf("%s(0.5) = %v, want > 0", tc.name, mid)
		}
	}
	if mid := EaseOvershoot(0.6); mid <= 1 {
		t.Fatalf("EaseOvershoot(0.6) = %v, want overshoot > 1", mid)
	}
}

func TestReplyEntranceOffsetSpringTrajectory(t *testing.T) {
	y0, done0 := ReplyEntranceOffset(0)
	if done0 || y0 != ReplyEntranceOffsetY {
		t.Fatalf("t=0: got (%v, %v), want (%v, false)", y0, done0, ReplyEntranceOffsetY)
	}
	yPeak, donePeak := ReplyEntranceOffset(360 * time.Millisecond)
	if donePeak || yPeak >= -1.0 {
		t.Fatalf("t=360ms 应处于向上过冲段(y<-1.0): got (%v, %v)", yPeak, donePeak)
	}
	yRebound, doneRebound := ReplyEntranceOffset(730 * time.Millisecond)
	if doneRebound || yRebound <= 0.1 {
		t.Fatalf("t=730ms 应处于轻微回摆段(y>0.1): got (%v, %v)", yRebound, doneRebound)
	}
	yEnd, doneEnd := ReplyEntranceOffset(ReplyEntranceDuration)
	if !doneEnd || yEnd != 0 {
		t.Fatalf("t=Duration 应精确归零收口: got (%v, %v), want (0, true)", yEnd, doneEnd)
	}
}

func TestStripColorLagAndSanitizeSpec(t *testing.T) {
	empty := StripColorLag(ui.Transition{})
	if empty.Colors || empty.Shadow || !HasNonColorMotion(empty) {
		t.Fatalf("空 Transition 剥离颜色滞后后应展开非颜色属性: %+v", empty)
	}

	hoverClean := HoverColorsSpec().WithoutColorLag()
	if hoverClean.Transition.Colors || hoverClean.Transition.Shadow || HasNonColorMotion(hoverClean.Transition) {
		t.Fatalf("HoverColorsSpec 剥离后不应保留颜色或伪造非颜色过渡: %+v", hoverClean.Transition)
	}

	_ = SanitizeSpec(HoverColorsSpec(), true)
	_ = SanitizeSpec(PopoverSpec(), true)
	_ = SanitizeSpec(OverlayDialog(), false)
}

func TestEdgeTrackSyncSampleInterruptAndReduced(t *testing.T) {
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	var track EdgeTrack

	// 首次同步直接落定，不产生首帧运动。
	track.Sync(base, 0, 2, 52, false, true)
	l, r, sy, moving := track.Sample(base)
	if moving || l != 2 || r != 52 || sy != 1 {
		t.Fatalf("首次 Sync 应立即落定: l=%v r=%v sy=%v moving=%v", l, r, sy, moving)
	}

	// 向右切换：30ms 时前缘（右缘）已前进、后缘（左缘）尚处于 45ms 滞后期。
	track.Sync(base, 1, 54, 104, false, true)
	l1, r1, _, m1 := track.Sample(base.Add(30 * time.Millisecond))
	if !m1 || r1 <= 52 || l1 != 2 {
		t.Fatalf("30ms 时应右缘先走、左缘保持原地: l=%v r=%v moving=%v", l1, r1, m1)
	}

	// 飞行途中反向打断回 0，应从当前实时坐标无缝续接且最终收敛。
	track.Sync(base.Add(80*time.Millisecond), 0, 2, 52, false, false)
	lEnd, rEnd, syEnd, mEnd := track.Sample(base.Add(600 * time.Millisecond))
	if mEnd || lEnd != 2 || rEnd != 52 || syEnd != 1 {
		t.Fatalf("动画结束后应稳定收敛到目标区间: l=%v r=%v sy=%v moving=%v", lEnd, rEnd, syEnd, mEnd)
	}

	// 减弱动效模式下立即落位。
	track.Sync(base.Add(700*time.Millisecond), 2, 106, 156, true, true)
	lr, rr, _, mr := track.Sample(base.Add(700 * time.Millisecond))
	if mr || lr != 106 || rr != 156 {
		t.Fatalf("reduced=true 应立即落定: l=%v r=%v moving=%v", lr, rr, mr)
	}
}

func TestBindAndScopedIsolateMotionProfileViaThemeKey(t *testing.T) {
	clearProf := Resolve(Preset(PresetClear), false)
	focusProf := Resolve(Preset(PresetFocus), false)
	breatheProf := Resolve(Preset(PresetBreathe), false)
	instantProf := Resolve(Preset(PresetInstant), false)

	winSig := ui.NewSignal(clearProf)
	scopedSig := ui.NewSignal(focusProf)
	showLazy := ui.NewSignal(false)

	var winSeen, scopedSeen, lazySeen Profile
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetThemes(Attach(winSig)(ui.LightTheme()), Attach(winSig)(ui.DarkTheme()))
		winReader := Reader()
		ui.Effect(func() {
			winSeen = winReader.Get()
		})
		Scoped(scopedSig).Children(func() {
			scopedReader := Reader()
			ui.Effect(func() {
				scopedSeen = scopedReader.Get()
			})
			ui.Show(showLazy, func() {
				lazySeen = Peek()
			})
		})
	}, 160, 80)
	defer tt.Close()

	tt.Frame()
	if winSeen != clearProf || scopedSeen != focusProf {
		t.Fatalf("初始绑定异常：win=%+v scoped=%+v", winSeen.Content, scopedSeen.Content)
	}

	scopedSig.Set(breatheProf)
	showLazy.Set(true)
	tt.Frame()
	if winSeen != clearProf || scopedSeen != breatheProf || lazySeen != breatheProf {
		t.Fatalf("Scoped 更新与延迟子树隔离异常：win=%+v scoped=%+v lazy=%+v", winSeen.Content, scopedSeen.Content, lazySeen.Content)
	}

	winSig.Set(instantProf)
	tt.Frame()
	if winSeen != instantProf || scopedSeen != breatheProf {
		t.Fatalf("窗口信号更新不应污染 Scoped 子树：win=%+v scoped=%+v", winSeen.Content, scopedSeen.Content)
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
