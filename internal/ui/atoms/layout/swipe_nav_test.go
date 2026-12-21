// swipe_nav_test.go 验证触控板双指水平导航的耦合弹簧状态机、轻甩提交、回拉速度强制撤回、磁吸过冲与无头浮层渲染。
package layout

import (
	"bytes"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func advanceSwipePhysics(ph *swipeNavPhysics, now *time.Time, frames int, reduced bool) bool {
	for range frames {
		*now = now.Add(16 * time.Millisecond)
		if !ph.step(*now, reduced) {
			return true
		}
	}
	return false
}

func TestSwipeNavPhysicsFluidSpringsFlickAndPullbackCancel(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	canBack, canForward := true, true
	opts := SwipeNavOptions{
		CanStep: func(delta int) bool {
			if delta < 0 {
				return canBack
			}
			return canForward
		},
	}

	t.Run("back_swipe_springs_pop_commits_and_suppresses_trailing_momentum", func(t *testing.T) {
		var ph swipeNavPhysics
		now := t0
		if consumed, nav, _ := ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false); consumed || nav != 0 {
			t.Fatalf("ScrollBegan 不应立即消费或跳转：consumed=%v nav=%d", consumed, nav)
		}
		var peakPop float32
		for i := 1; i <= 6; i++ {
			now = t0.Add(time.Duration(i*16) * time.Millisecond)
			consumed, nav, _ := ph.handleScroll(now, ui.ScrollEvent{DX: -16, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
			if !consumed || nav != 0 {
				t.Fatalf("第 %d 帧后退横滑应接管消费且未提前跳转：consumed=%v nav=%d", i, consumed, nav)
			}
			ph.step(now, false)
			if ph.popScale > peakPop {
				peakPop = ph.popScale
			}
		}
		for range 8 {
			now = now.Add(16 * time.Millisecond)
			ph.step(now, false)
			if ph.popScale > peakPop {
				peakPop = ph.popScale
			}
		}
		if !ph.armed || ph.dir != -1 {
			t.Fatalf("累计右拉 96 DIP 后应进入左边缘已激活态：armed=%v dir=%d", ph.armed, ph.dir)
		}
		if peakPop <= 1.04 {
			t.Fatalf("越过磁吸阈值应产生明显的欠阻尼微弹 pop（>1.04），got peakPop=%.3f", peakPop)
		}
		if snap := ph.snapshot(now); !snap.visible || snap.slide < swipeTargetSlide-2 {
			t.Fatalf("激活态浮层应平滑跟随到位：%+v", snap)
		}

		now = now.Add(16 * time.Millisecond)
		consumed, nav, needAnim := ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded}, false, opts, false)
		if !consumed || nav != -1 || !needAnim {
			t.Fatalf("越阈松手应消费并触发后退与脉冲滑出淡出：consumed=%v nav=%d needAnim=%v", consumed, nav, needAnim)
		}

		momNow := now.Add(16 * time.Millisecond)
		if consumed, nav, _ := ph.handleScroll(momNow, ui.ScrollEvent{DX: -18, Precise: true, Momentum: true}, false, opts, false); !consumed || nav != 0 {
			t.Fatalf("刚提交后的尾部水平惯性应被吞掉防串页：consumed=%v nav=%d", consumed, nav)
		}

		if !advanceSwipePhysics(&ph, &now, 30, false) || ph.phase != swipePhaseIdle || ph.snapshot(now).visible {
			t.Fatalf("提交淡出结束后应回到 0fps 空闲态：phase=%v snap=%+v", ph.phase, ph.snapshot(now))
		}
	})

	t.Run("brisk_flick_commits_without_dragging_past_full_threshold", func(t *testing.T) {
		var ph swipeNavPhysics
		now := t0
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		// 快速轻甩：累计位移 54 DIP（未到 73 DIP 慢拉线）但手速远超 420 DIP/s。
		for i := 1; i <= 3; i++ {
			now = t0.Add(time.Duration(i*12) * time.Millisecond)
			ph.handleScroll(now, ui.ScrollEvent{DX: -18, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
		}
		now = now.Add(8 * time.Millisecond)
		consumed, nav, _ := ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded}, false, opts, false)
		if !consumed || nav != -1 {
			t.Fatalf("明确正向轻甩应顺畅触发后退 -1，got consumed=%v nav=%d", consumed, nav)
		}
	})

	t.Run("halfway_release_retracts_smoothly_without_navigation", func(t *testing.T) {
		var ph swipeNavPhysics
		now := t0
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		for i := 1; i <= 3; i++ {
			now = t0.Add(time.Duration(i*30) * time.Millisecond)
			ph.handleScroll(now, ui.ScrollEvent{DX: -14, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
			ph.step(now, false)
		}
		// 停顿一下再松手（无轻甩速度）。
		now = now.Add(110 * time.Millisecond)
		ph.step(now, false)
		if ph.armed || ph.slide <= 10 {
			t.Fatalf("慢拉 42 DIP 应已滑出但未越过提交线：armed=%v slide=%.1f", ph.armed, ph.slide)
		}
		consumed, nav, needAnim := ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded}, false, opts, false)
		if !consumed || nav != 0 || !needAnim || ph.phase != swipePhaseRetracting {
			t.Fatalf("半程松手应消费压制底层并平滑回弹且不跳转：consumed=%v nav=%d needAnim=%v phase=%v", consumed, nav, needAnim, ph.phase)
		}
		if !advanceSwipePhysics(&ph, &now, 45, false) || ph.phase != swipePhaseIdle || ph.slide != 0 {
			t.Fatalf("回弹应在有限帧内彻底归零停钟：phase=%v slide=%.2f", ph.phase, ph.slide)
		}
	})

	t.Run("armed_then_pullback_cancels_cleanly_including_velocity_override", func(t *testing.T) {
		// 1. 滑过阈值后再拉回 60 DIP 以下解除激活并撤回。
		var ph swipeNavPhysics
		now := t0
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		for i := 1; i <= 5; i++ {
			now = t0.Add(time.Duration(i*16) * time.Millisecond)
			ph.handleScroll(now, ui.ScrollEvent{DX: -20, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
			ph.step(now, false)
		}
		if !ph.armed {
			t.Fatal("累计右拉 100 DIP 应已进入激活态")
		}
		for i := 1; i <= 3; i++ {
			now = now.Add(16 * time.Millisecond)
			consumed, nav, _ := ph.handleScroll(now, ui.ScrollEvent{DX: 18, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
			if !consumed || nav != 0 {
				t.Fatalf("回拉过程仍由手势状态机托管：consumed=%v nav=%d", consumed, nav)
			}
			ph.step(now, false)
		}
		if ph.armed {
			t.Fatalf("回拉到 46 DIP 应立即解除高亮态，rawX=%.1f", ph.rawX)
		}
		now = now.Add(12 * time.Millisecond)
		consumed, nav, _ := ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded}, false, opts, false)
		if !consumed || nav != 0 {
			t.Fatalf("回拉取消松手绝不可触发导航且须返回 consumed=true：consumed=%v nav=%d", consumed, nav)
		}
		if ph.slideVel >= 0 {
			t.Fatalf("主动回拉松手应继承负向回弹初速度，got slideVel=%.1f", ph.slideVel)
		}

		// 2. 即使净位移仍略高于阈值，若松手瞬间正在快速主动回拉（vel <= -160），也必须强制撤回。
		ph.cancelImmediate()
		now = t0
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		for i := 1; i <= 5; i++ {
			now = t0.Add(time.Duration(i*16) * time.Millisecond)
			ph.handleScroll(now, ui.ScrollEvent{DX: -22, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
		}
		now = now.Add(12 * time.Millisecond)
		ph.handleScroll(now, ui.ScrollEvent{DX: 12, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
		now = now.Add(8 * time.Millisecond)
		if _, nav, _ := ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded}, false, opts, false); nav != 0 {
			t.Fatalf("主动回拉甩手瞬间即使 rawX=%.1f 仍高于阈值也应强制撤回，got nav=%d", ph.rawX, nav)
		}
	})

	t.Run("forward_swipe_and_cancel_phase", func(t *testing.T) {
		var ph swipeNavPhysics
		now := t0
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		for i := 1; i <= 5; i++ {
			now = t0.Add(time.Duration(i*16) * time.Millisecond)
			ph.handleScroll(now, ui.ScrollEvent{DX: 18, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
		}
		if !ph.armed || ph.dir != 1 {
			t.Fatalf("左拉 90 DIP 应激活右边缘前进态：armed=%v dir=%d", ph.armed, ph.dir)
		}
		consumed, nav, _ := ph.handleScroll(now.Add(10*time.Millisecond), ui.ScrollEvent{Precise: true, Phase: ui.ScrollCanceled}, false, opts, false)
		if !consumed || nav != 0 {
			t.Fatalf("ScrollCanceled 必须取消跳转：consumed=%v nav=%d", consumed, nav)
		}

		ph.cancelImmediate()
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		for i := 1; i <= 5; i++ {
			now = now.Add(16 * time.Millisecond)
			ph.handleScroll(now, ui.ScrollEvent{DX: 18, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
		}
		if _, nav, _ := ph.handleScroll(now.Add(10*time.Millisecond), ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded}, false, opts, false); nav != 1 {
			t.Fatalf("左拉越阈松手应触发前进 +1，got=%d", nav)
		}
	})

	t.Run("guards_vertical_mouse_horiz_claim_disabled_and_reduced", func(t *testing.T) {
		// 1. 竖向锁定后横漂不误触。
		var ph swipeNavPhysics
		now := t0
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		ph.handleScroll(now.Add(10*time.Millisecond), ui.ScrollEvent{DY: 24, Precise: true, Phase: ui.ScrollMoved}, false, opts, false)
		if consumed, _, _ := ph.handleScroll(now.Add(20*time.Millisecond), ui.ScrollEvent{DX: -140, Precise: true, Phase: ui.ScrollMoved}, false, opts, false); consumed {
			t.Fatal("确立竖向滚动后同波横漂不得激活水平导航")
		}

		// 2. 自然微斜横向手势（约 32°）不应被误杀。
		ph.cancelImmediate()
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		if consumed, _, _ := ph.handleScroll(now.Add(10*time.Millisecond), ui.ScrollEvent{DX: -10, DY: 6, Precise: true, Phase: ui.ScrollMoved}, false, opts, false); !consumed {
			t.Fatal("自然微斜横滑（|DX|=10, |DY|=6）应顺畅锁定为水平导航")
		}

		// 3. 普通滚轮 / 无相位鼠标不触发。
		ph.cancelImmediate()
		if consumed, nav, _ := ph.handleScroll(now, ui.ScrollEvent{DX: -120, Precise: false}, false, opts, false); consumed || nav != 0 {
			t.Fatal("非触控板滚轮不得触发双指导航")
		}
		if consumed, nav, _ := ph.handleScroll(now, ui.ScrollEvent{DX: -120, Precise: true, Phase: ui.ScrollNoPhase}, false, opts, false); consumed || nav != 0 {
			t.Fatal("无相位平滑鼠标滚轮不得触发双指导航")
		}

		// 4. 内层横向滚动认领后整波避让。
		ph.cancelImmediate()
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		if consumed, _, _ := ph.handleScroll(now.Add(10*time.Millisecond), ui.ScrollEvent{DX: -30, Precise: true, Phase: ui.ScrollMoved}, true, opts, false); consumed {
			t.Fatal("内层横向容器已认领时外层必须避让")
		}
		if consumed, _, _ := ph.handleScroll(now.Add(20*time.Millisecond), ui.ScrollEvent{DX: -120, Precise: true, Phase: ui.ScrollMoved}, false, opts, false); consumed {
			t.Fatal("同波手势曾被内层横滚认领后，滑到边缘也不得中途抢跑")
		}

		// 5. 目标方向不可达时不弹出。
		ph.cancelImmediate()
		canBack = false
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, false)
		if consumed, _, _ := ph.handleScroll(now.Add(10*time.Millisecond), ui.ScrollEvent{DX: -120, Precise: true, Phase: ui.ScrollMoved}, false, opts, false); consumed || ph.phase != swipePhaseIdle {
			t.Fatal("无后退历史时不应弹出指示器或消费事件")
		}
		canBack = true

		// 6. 减弱动效松手瞬间归零 0fps。
		ph.cancelImmediate()
		ph.handleScroll(now, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan}, false, opts, true)
		ph.handleScroll(now.Add(10*time.Millisecond), ui.ScrollEvent{DX: -40, Precise: true, Phase: ui.ScrollMoved}, false, opts, true)
		if _, nav, needAnim := ph.handleScroll(now.Add(120*time.Millisecond), ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded}, false, opts, true); nav != 0 || needAnim || ph.phase != swipePhaseIdle {
			t.Fatalf("减弱动效半程松手应瞬切归零零帧循环：nav=%d needAnim=%v phase=%v", nav, needAnim, ph.phase)
		}
	})
}

func TestSwipeNavControllerHeadlessOverlayAndHorizontalYield(t *testing.T) {
	backIcon := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m12 19-7-7 7-7"/><path d="M19 12H5"/></svg>`))
	fwdIcon := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M5 12h14"/><path d="m12 5 7 7-7 7"/></svg>`))

	var navigated []int
	hst := ui.NewScrollState()
	pal := theme.Compute(true, theme.AccentBlue, 0.5)

	tt := ui.NewTester(func() {
		c := ui.Current()
		BindWindowScrollClaim(c)
		theme.With(pal, func() {
			ctrl := NewSwipeNavController(SwipeNavOptions{
				CanStep: func(delta int) bool { return true },
				OnNavigate: func(delta int) {
					navigated = append(navigated, delta)
				},
			})
			root := ui.Column().Key("swipe-test-root").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell),
			).OnScroll(ctrl.HandleScroll)
			root.Children(func() {
				ui.Box().Key("swipe-free-area").Style(s.Width(s.Fill), s.Height(220))
				NativeScrollHorizontal("swipe-inner-hscroll", hst, NativeScrollHorizontalOptions{}, func(sc ui.Element) {
					sc.Style(s.Width(s.Fill), s.Height(80))
				}, func() {
					ui.Text(strings.Repeat("WIDE_CODE_SEGMENT_", 40)).Style(s.NoWrap(true), s.TextColor(pal.Ink))
				})
				ctrl.BuildOverlay(backIcon, fwdIcon)
			})
		})
	}, 480, 340)

	tt.Frame()
	idleImg := tt.Image()
	if tt.Animating() {
		t.Fatal("静止态指示器不应激活帧循环（必须 0fps）")
	}

	// 1. 半程右滑（显示进度环与液态边弧）-> 继续越阈盛放 -> 回拉撤回 -> 松手不跳转并彻底回到原始静止画面与 0fps。
	freePt := ui.Point{X: 240, Y: 100}
	tt.SendScroll(freePt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	for range 2 {
		tt.Advance(16 * time.Millisecond)
		tt.SendScroll(freePt, ui.ScrollEvent{DX: -18, Precise: true, Phase: ui.ScrollMoved})
	}
	tt.Advance(48 * time.Millisecond)
	halfImg := tt.Image()
	if bytes.Equal(idleImg.Pix, halfImg.Pix) {
		t.Fatal("半程右滑应渲染出边缘液态弧与带进度环的浮层")
	}
	for range 4 {
		tt.Advance(16 * time.Millisecond)
		tt.SendScroll(freePt, ui.ScrollEvent{DX: -18, Precise: true, Phase: ui.ScrollMoved})
	}
	tt.Advance(80 * time.Millisecond)
	armedImg := tt.Image()
	if bytes.Equal(halfImg.Pix, armedImg.Pix) {
		t.Fatal("越阈磁吸盛放态像素应明显区别于半程进度环态")
	}

	// 回拉到阈值以下再松手撤回。
	for range 4 {
		tt.Advance(16 * time.Millisecond)
		tt.SendScroll(freePt, ui.ScrollEvent{DX: 18, Precise: true, Phase: ui.ScrollMoved})
	}
	tt.Advance(16 * time.Millisecond)
	tt.SendScroll(freePt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	for range 45 {
		tt.Advance(16 * time.Millisecond)
		if !tt.Animating() {
			break
		}
	}
	if len(navigated) != 0 {
		t.Fatalf("回拉撤回后不应触发导航，got=%v", navigated)
	}
	if tt.Animating() {
		t.Fatal("取消回弹结束后必须停钟回归 0fps")
	}
	if !bytes.Equal(idleImg.Pix, tt.Image().Pix) {
		t.Fatal("回弹结束后画面应完整还原至静止像素（零残影）")
	}

	// 2. 宽横向滚动容器上滑动应优先滚内层容器，不触发页面导航。
	hPt := ui.Point{X: 240, Y: 260}
	tt.SendScroll(hPt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	for range 6 {
		tt.Advance(16 * time.Millisecond)
		tt.SendScroll(hPt, ui.ScrollEvent{DX: 25, Precise: true, Phase: ui.ScrollMoved})
	}
	tt.SendScroll(hPt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	tt.Advance(16 * time.Millisecond)
	if hst.X() <= 20 {
		t.Fatalf("内层横向容器应正常向右滚动，scrollX=%.1f", hst.X())
	}
	if len(navigated) != 0 {
		t.Fatalf("内层宽容器横滚绝不可误触翻页导航，got=%v", navigated)
	}

	// 3. 空白区完整后退手势应触发一次回调并在提交滑出淡出后停钟。
	tt.SendScroll(freePt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	for range 6 {
		tt.Advance(16 * time.Millisecond)
		tt.SendScroll(freePt, ui.ScrollEvent{DX: -18, Precise: true, Phase: ui.ScrollMoved})
	}
	tt.Advance(16 * time.Millisecond)
	tt.SendScroll(freePt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	for range 30 {
		tt.Advance(16 * time.Millisecond)
		if !tt.Animating() {
			break
		}
	}
	if len(navigated) != 1 || navigated[0] != -1 {
		t.Fatalf("完整右拉松手应触发一次 -1 后退，got=%v", navigated)
	}
	if tt.Animating() {
		t.Fatal("提交淡出结束后必须停钟回归 0fps")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("检测到未追踪信号读取：%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("检测到静态 Effect：%v", se)
	}
}
