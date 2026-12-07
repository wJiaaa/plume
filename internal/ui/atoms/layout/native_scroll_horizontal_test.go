package layout

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeScrollSmoothMouseZeroBounceVerticalAndHorizontal(t *testing.T) {
	// 模拟 macOS 监听器命中：平滑滚轮鼠标（Logi Options+ / Mos / LinearMouse）Precise=true 但 Phase=0、MomentumPhase=0。
	restore := SetScrollGestureResolver(func(ev ui.InputEvent) ScrollGestureInfo {
		return ScrollGestureInfo{
			Known:            true,
			Precise:          ev.Precise,
			Phase:            ScrollPhaseNone,
			MomentumPhase:    ScrollPhaseNone,
			RealTouchGesture: false,
		}
	})
	defer restore()

	t0 := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

	// 1. 竖向滚动：平滑滚轮鼠标在顶边/底边绝不触发回弹；中段保留直通原生滚动。
	vph := &nativeScrollPhysics{}
	vst := &ui.ScrollState{Y: 0, MaxY: 800}
	for i := range 5 {
		took := vph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -24, Precise: true, Time: t0.Add(time.Duration(i*12) * time.Millisecond)}, vst, 420, NativeScrollOptions{}, nil)
		if took || vph.bouncing || vph.overVisual != 0 || vph.overRaw != 0 {
			t.Fatalf("平滑滚轮鼠标在竖向顶边不得触发橡皮筋回弹：took=%v bouncing=%v over=%.2f raw=%.2f", took, vph.bouncing, vph.overVisual, vph.overRaw)
		}
	}
	vst.Y = vst.MaxY
	tookBot := vph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 28, Precise: true, Time: t0.Add(100 * time.Millisecond)}, vst, 420, NativeScrollOptions{}, nil)
	if tookBot || vph.bouncing || vph.overVisual != 0 {
		t.Fatalf("平滑滚轮鼠标在竖向底边不得触发橡皮筋回弹：took=%v bouncing=%v over=%.2f", tookBot, vph.bouncing, vph.overVisual)
	}
	// 中段必须正常放行并认领，保留用户平滑滚轮的像素顺滑滚动体验。
	vst.Y = 200
	claim := &innerScrollClaim{}
	evMid := ui.InputEvent{Kind: ui.InputScroll, DY: 18, Precise: true, Time: t0.Add(120 * time.Millisecond)}
	if vph.handleScroll(evMid, vst, 420, NativeScrollOptions{}, claim) {
		t.Fatal("平滑滚轮鼠标在竖向中段必须直通 MyGo 原生像素滚动")
	}
	if !claim.matched(evMid) {
		t.Fatal("平滑滚轮鼠标在竖向中段应认领事件防止外层抢跑")
	}

	// 2. 横向滚动：平滑滚轮鼠标（侧滚轮/驱动横滚）与 Shift+鼠标滚轮在左右边界均零回弹。
	hph := &nativeScrollPhysics{}
	hst := &ui.ScrollState{X: 0, MaxX: 600}
	tookLeft := hph.handleHorizontalScroll(ui.InputEvent{Kind: ui.InputScroll, DX: -22, Precise: true, Time: t0.Add(140 * time.Millisecond)}, hst, 360, false, false, nil)
	if tookLeft || hph.bouncing || hph.overVisual != 0 || hph.overRaw != 0 {
		t.Fatalf("平滑滚轮鼠标在横向左端不得触发回弹：took=%v bouncing=%v over=%.2f", tookLeft, hph.bouncing, hph.overVisual)
	}
	hst.X = hst.MaxX
	tookRight := hph.handleHorizontalScroll(ui.InputEvent{Kind: ui.InputScroll, DX: 22, Precise: true, Time: t0.Add(160 * time.Millisecond)}, hst, 360, false, false, nil)
	if tookRight || hph.bouncing || hph.overVisual != 0 || hph.overRaw != 0 {
		t.Fatalf("平滑滚轮鼠标在横向右端不得触发回弹：took=%v bouncing=%v over=%.2f", tookRight, hph.bouncing, hph.overVisual)
	}
	// Shift + 鼠标滚轮横滚同样零回弹且可立即打断已有残余触控板横向回弹。
	hph.overVisual = 18
	hph.bouncing = true
	tookShift := hph.handleHorizontalScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 40, Mods: ui.Shift, Precise: false, Time: t0.Add(180 * time.Millisecond)}, hst, 360, false, false, nil)
	if tookShift || hph.bouncing || hph.overVisual != 0 {
		t.Fatalf("Shift+鼠标滚轮横滚应打断残余横向回弹且不触发新回弹：took=%v bouncing=%v over=%.2f", tookShift, hph.bouncing, hph.overVisual)
	}
}

func TestNativeScrollFakeMomentumWithoutRealTouchZeroBounce(t *testing.T) {
	restore := SetScrollGestureResolver(func(ev ui.InputEvent) ScrollGestureInfo {
		return ScrollGestureInfo{
			Known:            true,
			Precise:          true,
			Phase:            ScrollPhaseNone,
			MomentumPhase:    ScrollPhaseChanged,
			RealTouchGesture: false,
		}
	})
	defer restore()

	ph := &nativeScrollPhysics{lastScrollVel: -1500}
	st := &ui.ScrollState{Y: 0, MaxY: 600}
	t0 := time.Date(2026, 12, 7, 15, 5, 0, 0, time.UTC)

	took := ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -30, Precise: true, Momentum: true, Time: t0}, st, 400, NativeScrollOptions{}, nil)
	if took || ph.bouncing || ph.overVisual != 0 {
		t.Fatalf("未经真实手指触摸却仅伪造 MomentumPhase 的驱动不得触发回弹：took=%v bouncing=%v over=%.2f", took, ph.bouncing, ph.overVisual)
	}
}

func TestNativeScrollTrackpadImmediateEndedBounceAndMomentumHandoff(t *testing.T) {
	var curGesture ScrollGestureInfo
	restore := SetScrollGestureResolver(func(ev ui.InputEvent) ScrollGestureInfo {
		return curGesture
	})
	defer restore()

	t0 := time.Date(2026, 12, 7, 15, 10, 0, 0, time.UTC)

	// 场景 A：触控板停顿轻抬手（DX=0, DY=0, Phase=Ended）无需等待 40ms，0ms 立即启弹。
	phA := &nativeScrollPhysics{}
	stA := &ui.ScrollState{Y: 0, MaxY: 600}
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseChanged, RealTouchGesture: true}
	if !phA.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -36, Precise: true, Time: t0}, stA, 400, NativeScrollOptions{}, nil) {
		t.Fatal("触控板顶边下拉应产生橡皮筋拉伸")
	}
	if phA.bouncing || phA.overVisual >= 0 {
		t.Fatalf("手指仍在板上时不应开始回弹且应有负向拉伸：bouncing=%v over=%.2f", phA.bouncing, phA.overVisual)
	}
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseEnded, RealTouchGesture: true}
	if !phA.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DX: 0, DY: 0, Precise: true, Time: t0.Add(12 * time.Millisecond)}, stA, 400, NativeScrollOptions{}, nil) {
		t.Fatal("触控板 PhaseEnded 抬手事件应立即消费以触发 0ms 回弹重绘帧")
	}
	if !phA.bouncing || phA.overVel != 0 {
		t.Fatalf("触控板抬手后应 0ms 启动回弹：bouncing=%v vel=%.2f", phA.bouncing, phA.overVel)
	}

	// 场景 B：快速甩手抬起（Phase=Ended 后 8ms 紧接同向 MomentumBegan），必须完整保留柔和惯性初速度。
	phB := &nativeScrollPhysics{lastScrollVel: -1500}
	stB := &ui.ScrollState{Y: 0, MaxY: 600}
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseChanged, RealTouchGesture: true}
	phB.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -12, Precise: true, Time: t0}, stB, 400, NativeScrollOptions{}, nil)
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseEnded, RealTouchGesture: true}
	phB.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DX: 0, DY: 0, Precise: true, Time: t0.Add(4 * time.Millisecond)}, stB, 400, NativeScrollOptions{}, nil)
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseNone, MomentumPhase: ScrollPhaseBegan, RealTouchGesture: true}
	phB.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -26, Precise: true, Momentum: true, Time: t0.Add(12 * time.Millisecond)}, stB, 400, NativeScrollOptions{}, nil)
	if !phB.bouncing || phB.overVel >= -150 {
		t.Fatalf("PhaseEnded 后 8ms 紧接同向惯性应保留柔和撞边动量而非被归零按死：bouncing=%v vel=%.2f", phB.bouncing, phB.overVel)
	}
}

func TestNativeScrollHorizontalTrackpadBounceAndMouseZeroBounceEndToEnd(t *testing.T) {
	var curGesture ScrollGestureInfo
	restore := SetScrollGestureResolver(func(ev ui.InputEvent) ScrollGestureInfo {
		return curGesture
	})
	defer restore()

	var hst ui.ScrollState
	var lastOverX float32
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			sc := ui.ScrollHorizontal(c.Key("h-demo")).FillWidth().Height(80).TrackScroll(&hst).Scrollbars(false)
			lastOverX = AttachNativeHorizontalPhysics(c, sc, &hst, NativeScrollHorizontalOptions{})
			sc.Children(func() {
				row := ui.Row(c.Key("h-demo-body")).Shrink(0)
				if lastOverX != 0 {
					row.Translate(-lastOverX, 0)
				}
				row.Children(func() {
					ui.Box(c).Size(1200, 60).Background(p.Card)
				})
			})
		})
	}, 360, 120)
	tester.Frame()
	if hst.MaxX < 700 {
		t.Fatalf("横向溢出容器 MaxX 应 > 700，got=%.1f", hst.MaxX)
	}

	// 1. 触控板双指在左端向左拉越界：产生负向橡皮筋且不污染 ScrollState.X，抬手后干净归零。
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseChanged, RealTouchGesture: true}
	for range 3 {
		tester.Scroll(180, 40, -35, 0)
		tester.Advance(16 * time.Millisecond)
	}
	if hst.X != 0 {
		t.Fatalf("横向橡皮筋拉伸绝不可污染 ScrollState.X，got=%.2f", hst.X)
	}
	if lastOverX >= -5 {
		t.Fatalf("触控板左端越界应产生有效负向横向橡皮筋位移，got=%.2f", lastOverX)
	}
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseEnded, RealTouchGesture: true}
	tester.Scroll(180, 40, 0, 0)
	for range 45 {
		tester.Advance(16 * time.Millisecond)
	}
	if lastOverX != 0 {
		t.Fatalf("触控板横向回弹收敛后应彻底归零，got=%.2f", lastOverX)
	}

	// 2. 切换为平滑滚轮鼠标（Precise=true, Phase=None）在左端越界滚：严格 0px 回弹。
	curGesture = ScrollGestureInfo{Known: true, Precise: true, Phase: ScrollPhaseNone, RealTouchGesture: false}
	for range 4 {
		tester.Scroll(180, 40, -40, 0)
		tester.Advance(16 * time.Millisecond)
	}
	if lastOverX != 0 {
		t.Fatalf("平滑滚轮鼠标在横向左端绝不可产生回弹，got=%.2f", lastOverX)
	}

	// 3. 传统鼠标横向滚动中段正常推进，滚到右端贴边同样 0px 回弹。
	curGesture = ScrollGestureInfo{Known: true, Precise: false, Phase: ScrollPhaseNone, RealTouchGesture: false}
	tester.Wheel(180, 40, 120, 0)
	tester.Advance(220 * time.Millisecond)
	if hst.X < 100 {
		t.Fatalf("鼠标横向滚动中段应正常推进，got X=%.2f", hst.X)
	}
	hst.X = hst.MaxX
	tester.Frame()
	tester.Wheel(180, 40, 120, 0)
	tester.Advance(48 * time.Millisecond)
	if lastOverX != 0 {
		t.Fatalf("鼠标横向滚动在右端抵边绝不可产生回弹，got=%.2f", lastOverX)
	}
}
