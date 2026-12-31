// animate_to_or_jump_test.go 验证 AnimateToOrJump 动画中途热切减动效即时停帧至终值，
// 以及 contextThemeSyncer 纯字体切换不调用 c.DisableAnimations 误杀并发无关动画的回归契约。
package theme_test

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestAnimateToOrJumpHotToggleReduceMotionMidFlight(t *testing.T) {
	cases := []struct {
		name      string
		nonMotion bool
		useSetMot bool
	}{
		{name: "spatial_via_tester_SetReduceMotion", nonMotion: false, useSetMot: false},
		{name: "non_motion_via_tester_SetReduceMotion", nonMotion: true, useSetMot: false},
		{name: "non_motion_via_context_SetMotion", nonMotion: true, useSetMot: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			targetSig := ui.NewSignal(float32(0))
			var c *ui.Context
			var animVal *ui.Animated

			tt := ui.NewTester(func() {
				c = ui.Current()
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{
						Dark:     false,
						Accent:   theme.AccentBlue,
						Contrast: 0.5,
						Reduced:  c.Preferences().ReduceMotion,
					}
				})
				theme.Bind(res)
				animVal = theme.AnimateToOrJump(
					targetSig.Get,
					ui.Animation{Duration: 260 * time.Millisecond, Ease: ui.EaseOut, NonMotion: tc.nonMotion},
					theme.Reduced(),
				)
				ui.Box().Style(s.Width(100), s.Height(20), ui.LiveOpacity(func() float32 {
					return animVal.Get() / 100
				}))
			}, 200, 80)
			defer tt.Close()

			// 1. 启动 0 -> 100 动画并推进至中段，确认处于运动中且未落定。
			targetSig.Set(100)
			tt.Advance(48 * time.Millisecond)
			mid := animVal.Peek()
			if mid <= 0 || mid >= 100 || animVal.Settled() {
				t.Fatalf("动画推进 48ms 后应处于中段：mid=%.2f settled=%v", mid, animVal.Settled())
			}

			// 2. 目标值保持 100 不变，中途热开减少动态效果：必须立即跳至终值 100 并停帧 0fps。
			if tc.useSetMot {
				c.SetMotion(ui.MotionReduced)
			} else {
				tt.SetReduceMotion(true)
			}
			tt.Frame()
			if got := animVal.Peek(); got != 100 || !animVal.Settled() {
				t.Fatalf("中途热切减动效后必须立即跳至终值 100 并收敛：got=%.2f settled=%v", got, animVal.Settled())
			}
			if tt.Animating() || tt.FrameRequested() {
				t.Fatalf("中途热切减动效收敛后必须停钟 0fps：animating=%v frameRequested=%v", tt.Animating(), tt.FrameRequested())
			}

			// 3. 热切关闭减动效且目标值未变：必须停在终值 100，不重播旧动画。
			if tc.useSetMot {
				c.SetMotion(ui.MotionFull)
			} else {
				tt.SetReduceMotion(false)
			}
			tt.Frame()
			if got := animVal.Peek(); got != 100 || !animVal.Settled() || tt.Animating() {
				t.Fatalf("热切关闭减动效且目标未变时不得重播：got=%.2f settled=%v animating=%v", got, animVal.Settled(), tt.Animating())
			}

			// 4. 系统开启减动效但窗口设为 MotionFull：应正常平滑过渡，不被系统减动效截断。
			tt.SetReduceMotion(true)
			c.SetMotion(ui.MotionFull)
			tt.Frame()
			targetSig.Set(200)
			tt.Advance(48 * time.Millisecond)
			midFull := animVal.Peek()
			if midFull <= 100 || midFull >= 200 || animVal.Settled() {
				t.Fatalf("系统减动效开启 + MotionFull 时动画应正常平滑过渡：mid=%.2f settled=%v", midFull, animVal.Settled())
			}
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if got := animVal.Peek(); got != 200 || !animVal.Settled() {
				t.Fatalf("MotionFull 动画落定后应到达 200：got=%.2f settled=%v", got, animVal.Settled())
			}

			if u := tt.Untracked(); len(u) > 0 {
				t.Fatalf("unexpected untracked reads: %v", u)
			}
			if w := tt.OwnedWrites(); len(w) > 0 {
				t.Fatalf("unexpected owned writes: %v", w)
			}
			if se := tt.StaticEffects(); len(se) > 0 {
				t.Fatalf("unexpected static effects: %v", se)
			}
		})
	}
}

func TestFontOnlyThemeSyncDoesNotKillConcurrentAnimation(t *testing.T) {
	fontSig := ui.NewSignal("Inter")
	var concurrent *ui.Animated

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     false,
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				UIFont:   fontSig.Get(),
			}
		})
		theme.Bind(res)
		concurrent = ui.NewAnimated(0, ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.Linear})
		ui.Box().Style(
			s.Width(100), s.Height(24),
			s.Background(s.Palette.Background),
			ui.LivePose(ui.AnimatedPose{X: concurrent}),
		)
	}, 240, 80)
	defer tt.Close()

	// 启动并发无关动画并推进到中段，再触发纯 UIFont 切换：绝不可通过 c.DisableAnimations() 误杀并发动画。
	concurrent.Animate(100, ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.Linear})
	tt.Advance(60 * time.Millisecond)
	beforeFontChange := concurrent.Peek()
	if beforeFontChange <= 5 || beforeFontChange >= 95 || concurrent.Settled() {
		t.Fatalf("前置并发动画应处于运行中：val=%.2f settled=%v", beforeFontChange, concurrent.Settled())
	}

	fontSig.Set("Helvetica")
	tt.Frame()
	afterFontChange := concurrent.Peek()
	if concurrent.Settled() || afterFontChange >= 95 {
		t.Fatalf("纯字体切换不得触发 c.DisableAnimations() 误杀并发无关动画：before=%.2f after=%.2f settled=%v",
			beforeFontChange, afterFontChange, concurrent.Settled())
	}

	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if concurrent.Peek() != 100 || !concurrent.Settled() {
		t.Fatalf("并发动画最终应自然落定到 100：got=%.2f settled=%v", concurrent.Peek(), concurrent.Settled())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestColorThemeTransitionDoesNotKillConcurrentAnimation(t *testing.T) {
	darkSig := ui.NewSignal(false)
	var concurrent *ui.Animated

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
			}
		})
		theme.Bind(res)
		concurrent = ui.NewAnimated(0, ui.Animation{Duration: 360 * time.Millisecond, Ease: ui.Linear})
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(s.Palette.Background),
		).Children(func() {
			ui.Box().Style(
				s.Width(100), s.Height(24),
				s.Background(s.Palette.Surface),
				theme.HoverOf(res),
				ui.LivePose(ui.AnimatedPose{X: concurrent}),
			)
		})
	}, 240, 80)
	defer tt.Close()
	tt.Frame()

	// 先启动 360ms 并发位移动画并推进 48ms，随后中途触发 190ms 浅→深主题渐变。
	concurrent.Animate(100, ui.Animation{Duration: 360 * time.Millisecond, Ease: ui.Linear})
	tt.Advance(48 * time.Millisecond)
	beforeSwitch := concurrent.Peek()
	if beforeSwitch <= 5 || beforeSwitch >= 90 || concurrent.Settled() {
		t.Fatalf("并发动画前置应处于运动中：val=%.2f settled=%v", beforeSwitch, concurrent.Settled())
	}

	darkSig.Set(true)
	for step := range 5 {
		tt.Advance(16 * time.Millisecond)
		curVal := concurrent.Peek()
		if concurrent.Settled() || curVal >= 90 {
			t.Fatalf("浅→深主题渐变第 %d 帧不得误杀并发动画：before=%.2f cur=%.2f settled=%v",
				step, beforeSwitch, curVal, concurrent.Settled())
		}
	}

	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if concurrent.Peek() != 100 || !concurrent.Settled() {
		t.Fatalf("并发动画应自然落定到 100：got=%.2f settled=%v", concurrent.Peek(), concurrent.Settled())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
