package layout

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func testLayoutPalette(reduced bool) theme.Palette {
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = reduced
	return p
}

func TestNativeScrollRubberbandBounceAndMomentumClamp(t *testing.T) {
	ph := &nativeScrollPhysics{}
	st := &ui.ScrollState{Y: 0, MaxY: 600}
	t0 := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)

	// 1. 顶部手指下拉越界（Precise, !Momentum）：必须被消费并产生负向橡皮筋位移。
	took := ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -40, Precise: true, Time: t0}, st, 400, NativeScrollOptions{}, nil)
	if !took {
		t.Fatal("顶部触控板越界拉伸必须由物理层接管消费")
	}
	if ph.overVisual >= 0 || ph.overVisual <= -rubberbandDim(400) {
		t.Fatalf("顶部越界位移应为严格有界负值，got=%.2f", ph.overVisual)
	}
	if st.Y != 0 {
		t.Fatalf("越界拉伸绝不可将负数写入 ScrollState.Y，got=%.2f", st.Y)
	}

	// 2. 拉伸中收到反向高速 Momentum：仅触发一次零初速度归零且反复推进绝不穿零过冲到对侧。
	ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 300, Precise: true, Momentum: true, Time: t0.Add(16 * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil)
	if !ph.bouncing || ph.overVel != 0 {
		t.Fatalf("拉伸中反向惯性应以零初速度平滑收拢，bouncing=%v vel=%.2f", ph.bouncing, ph.overVel)
	}
	// 连续反向惯性帧不得覆写速度冲过零点。
	ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 300, Precise: true, Momentum: true, Time: t0.Add(32 * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil)
	if ph.overVel != 0 {
		t.Fatalf("后续反向惯性不得覆写回弹初速度导致穿零过冲，got vel=%.2f", ph.overVel)
	}

	// 3. 反向推回超过零点后应无缝归零并开始滚动真实内容。
	ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 200, Precise: true, Time: t0.Add(32 * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil)
	if ph.overVisual != 0 || st.Y <= 0 {
		t.Fatalf("反向拉回越过边界应归零橡皮筋并顺滑滚入内容：over=%.2f st.Y=%.2f", ph.overVisual, st.Y)
	}

	// 4. 中段触控板与外接鼠标滚轮均必须返回 false，100% 直通 MyGo 原生引擎，并在真机非冻结时钟（+500ns 漂移）下准确认领防外层劫持。
	st.Y = 200
	claim := &innerScrollClaim{}
	evMid := ui.InputEvent{Kind: ui.InputScroll, DY: 24, Precise: true, Time: t0.Add(48 * time.Millisecond)}
	if ph.handleScroll(evMid, st, 400, NativeScrollOptions{}, claim) {
		t.Fatal("中段触控板滑动不得被拦截，必须直通原生滚动")
	}
	evOuterRealClock := evMid
	evOuterRealClock.Time = evMid.Time.Add(500 * time.Nanosecond)
	if !claim.matched(evOuterRealClock) {
		t.Fatal("真机同事件 Pass 1 纳秒级时钟漂移（+500ns）下外层仍必须准确命中内层认领")
	}
	evNextHardwareTick := evMid
	evNextHardwareTick.Time = evMid.Time.Add(8 * time.Millisecond)
	if claim.matched(evNextHardwareTick) {
		t.Fatal("下一硬件帧（+8ms）绝不可误命中上一笔事件的认领")
	}
	evWheel := ui.InputEvent{Kind: ui.InputScroll, DY: 60, Precise: false, Time: t0.Add(64 * time.Millisecond)}
	if ph.handleScroll(evWheel, st, 400, NativeScrollOptions{}, claim) {
		t.Fatal("中段外接鼠标滚轮应交还 MyGo 原生增量 wheelGlide")
	}
	evWheelOuter := evWheel
	evWheelOuter.Time = evWheel.Time.Add(1200 * time.Nanosecond)
	if !claim.matched(evWheelOuter) {
		t.Fatal("中段外接鼠标滚轮在真机微秒漂移下同样应命中认领防止外层截胡")
	}

	// 5. 横向主导手势在底部边界也必须直接放行，绝不劫持横滚宽表格。
	st.Y = st.MaxY
	if ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DX: 40, DY: 8, Precise: true, Time: t0.Add(80 * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil) {
		t.Fatal("横向主导斜滑手势必须放行，不得被竖向橡皮筋截胡")
	}

	// 6. 惯性撞底（Momentum=true）：仅首次触发柔和回弹速度，后续同向惯性帧不重复累加。
	ph.lastScrollVel = 1200
	ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 20, Precise: true, Momentum: true, Time: t0.Add(96 * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil)
	if !ph.bouncing || ph.overVel <= 0 {
		t.Fatalf("高速惯性撞底应触发柔和弹簧缓冲：bouncing=%v vel=%.2f", ph.bouncing, ph.overVel)
	}
	v1 := ph.overVel
	ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 20, Precise: true, Momentum: true, Time: t0.Add(112 * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil)
	if ph.overVel != v1 {
		t.Fatalf("后续惯性帧不得反复累加越界速度：v1=%.2f now=%.2f", v1, ph.overVel)
	}

	// 7. 临界阻尼弹簧收敛至 < 0.05，与渲染阈值一致无亚像素残留。
	x, v := float64(ph.overVisual), float64(ph.overVel)
	for range 50 {
		x, v = stepCriticallyDamped(x, v, bounceSpringOmega, 0.016)
	}
	if abs32(float32(x)) >= 0.05 {
		t.Fatalf("临界阻尼弹簧收敛后不应存在 >=0.05 的亚像素残留，got x=%.4f v=%.4f", x, v)
	}
}

func TestNativeScrollInterruptsScrollToAndProtectsInnerTextArea(t *testing.T) {
	// 1. ScrollTo 动画中途拨动外接鼠标滚轮应立即放行给 MyGo 原生打断 st.glide。
	var st ui.ScrollState
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			NativeScroll(c, p, "interrupt-demo", &st, NativeScrollOptions{}, func() {
				for range 40 {
					ui.Box(c).FillWidth().Height(48)
				}
			})
		})
	}, 420, 320)
	tester.Frame()
	st.ScrollTo(0, 1200, ui.Animation{Duration: 400 * time.Millisecond, Ease: easeOut})
	tester.Frame()
	tester.Advance(80 * time.Millisecond)
	if !st.Scrolling() || st.Y <= 10 {
		t.Fatalf("ScrollTo 中途应正在滑行且已离顶，scrolling=%v y=%.1f", st.Scrolling(), st.Y)
	}
	tester.Wheel(200, 160, 0, -80)
	if st.Scrolling() {
		t.Fatal("外接鼠标滚轮应立即打断正在进行的 ScrollTo 动画")
	}

	// 2. 嵌在 NativeScroll 内的受保护 TextAreaBase（首帧光标在末尾，内部停在底端）：
	// 在外层停在顶部或中段时，对 TextArea 向上滚动应滚动 TextArea 自身，绝不被外层橡皮筋或外层滚轮抢走。
	var outerSt ui.ScrollState
	longText := ""
	for range 30 {
		longText += "inner textarea scrollable line\n"
	}
	testerTA := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			NativeScroll(c, p, "outer-with-ta", &outerSt, NativeScrollOptions{}, func() {
				ta := ui.TextAreaBase(c.Key("inner-ta"), &longText).FillWidth().Height(100)
				ProtectInnerScroll(c, ta)
				for range 30 {
					ui.Box(c).FillWidth().Height(40)
				}
			})
		})
	}, 420, 320)
	testerTA.Frame()
	// 先将外层向下滚 200px，再把光标放在仍露出的顶部区域是不行的；保持外层在顶部 Y=0 时向上触控板滑 TextArea，外层不得触发顶部橡皮筋；
	// 接着在 TextArea 内部向上滚轮 -80 后，再向下滚轮 +80，外层必须始终保持在 0 不被带走。
	testerTA.Wheel(200, 50, 0, -80)
	testerTA.Advance(200 * time.Millisecond)
	testerTA.Wheel(200, 50, 0, 80)
	testerTA.Advance(200 * time.Millisecond)
	if outerSt.Y > 1 {
		t.Fatalf("光标在内嵌 TextArea 内上下滚动时外层容器不应被错误滚走，got outerSt.Y=%.1f", outerSt.Y)
	}
}

func TestNativeScrollAndOverlayScrollbarEndToEndFrames(t *testing.T) {
	var st ui.ScrollState
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			NativeScroll(c, p, "demo-native", &st, NativeScrollOptions{}, func() {
				for range 40 {
					ui.Box(c).FillWidth().Height(48).Background(p.Card)
				}
			})
		})
	}, 420, 320)
	tester.Frame()
	if st.MaxY <= 1000 {
		t.Fatalf("长内容容器 MaxY 应大于 1000，got=%.1f", st.MaxY)
	}

	// 外接鼠标向下滚动走 MyGo 原生增量滑行：中途递增、200ms 后平滑收敛到 120。
	tester.Wheel(200, 160, 0, 120)
	tester.Advance(48 * time.Millisecond)
	midY := st.Y
	tester.Advance(200 * time.Millisecond)
	if midY <= 0 || midY >= 120 {
		t.Fatalf("原生平滑滚轮中途应处于过渡中 (0, 120)，midY=%.2f", midY)
	}
	if abs32(st.Y-120) > 1.5 {
		t.Fatalf("原生平滑滚轮最终应收敛到 120，got=%.2f", st.Y)
	}

	// 减弱动态效果：关闭平滑与回弹，1 帧即直达目标。
	var stRed ui.ScrollState
	pRed := testLayoutPalette(true)
	testerRed := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(pRed.Shell)
		ui.Column(c).Fill().Children(func() {
			NativeScroll(c, pRed, "demo-reduced", &stRed, NativeScrollOptions{Reduced: true}, func() {
				for range 30 {
					ui.Box(c).FillWidth().Height(40)
				}
			})
		})
	}, 420, 320)
	testerRed.Frame()
	testerRed.Wheel(200, 160, 0, 80)
	testerRed.Frame()
	if abs32(stRed.Y-80) > 1 {
		t.Fatalf("减弱动态效果下滚轮应 1 帧直达 80，got=%.2f", stRed.Y)
	}
}

func TestNativeScrollMaxHeightCompactAndGuardNestedWithReduced(t *testing.T) {
	var shortSt, longSt ui.ScrollState
	var shortH, longH float32
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			shortWrap := NativeScroll(c, p, "compact-short", &shortSt, NativeScrollOptions{MaxHeight: 200}, func() {
				ui.Box(c).FillWidth().Height(60)
			})
			shortH = shortWrap.Bounds().H
			longWrap := NativeScroll(c, p, "compact-long", &longSt, NativeScrollOptions{MaxHeight: 200}, func() {
				for range 12 {
					ui.Box(c).FillWidth().Height(40)
				}
			})
			longH = longWrap.Bounds().H
		})
	}, 420, 600)
	tester.Frame()
	tester.Frame()
	if shortH < 55 || shortH > 65 {
		t.Fatalf("短内容 MaxHeight 容器应保持紧凑高度 ~60，got=%.1f", shortH)
	}
	if abs32(longH-200) > 1 {
		t.Fatalf("长内容 MaxHeight 容器应封顶 200，got=%.1f", longH)
	}

	// GuardNested 在 ReduceMotion=true 下也必须继续防穿透（同波惯性/连续推不穿透，停顿 >=220ms 放行）。
	ph := &nativeScrollPhysics{}
	st := &ui.ScrollState{Y: 200, MaxY: 240}
	t0 := time.Date(2026, 12, 5, 14, 10, 0, 0, time.UTC)
	opts := NativeScrollOptions{GuardNested: true, Reduced: true}
	claim := &innerScrollClaim{}

	ev1 := ui.InputEvent{Kind: ui.InputScroll, DY: 50, Precise: true, Time: t0}
	if ph.handleScroll(ev1, st, 200, opts, claim) {
		t.Fatal("嵌套内层触控板可滚时应返回 false 走原生滚动并盖章认领")
	}
	if !claim.matched(ev1) {
		t.Fatal("嵌套内层可滚时必须认领事件防止外层抢跑")
	}
	st.Y = 240
	if !ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 30, Precise: true, Momentum: true, Time: t0.Add(16 * time.Millisecond)}, st, 200, opts, claim) {
		t.Fatal("ReduceMotion 下嵌套内层同波惯性撞底仍应被锁住，不得穿透外层")
	}
	if ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 30, Precise: true, Time: t0.Add(260 * time.Millisecond)}, st, 200, opts, claim) {
		t.Fatal("停顿超过 220ms 后再次主动向下滚应放行给外层容器")
	}
}

func TestOverlayScrollbarHiddenPassThroughAndWakeDragPageClick(t *testing.T) {
	var st ui.ScrollState
	rightBtnClicks := 0
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			NativeScroll(c, p, "sb-demo", &st, NativeScrollOptions{}, func() {
				for i := range 40 {
					row := ui.Row(c).FillWidth().Height(40)
					if i == 6 {
						row.Children(func() {
							ui.Spacer(c)
							btn := ui.ButtonBase(c.Key("edge-action-btn")).Size(28, 36).Label("EdgeAction")
							if btn.Clicked() {
								rightBtnClicks++
							}
						})
					}
				}
			})
		})
	}, 400, 300)
	tester.Frame()

	// 1. 滚动条初始不可见时，直接点击最右侧按钮 100% 透传不触发翻页。
	tester.ClickAt(395, 255)
	tester.Frame()
	if rightBtnClicks != 1 || st.Y != 0 {
		t.Fatalf("不可见滚动条不得吞右侧点击或误翻页：clicks=%d st.Y=%.1f", rightBtnClicks, st.Y)
	}

	// 2. 指针移入最右缘唤醒滚动条并推进淡入（>12% 可见），随后点击下方轨道应平滑向下翻页。
	tester.Move(395, 250)
	tester.Advance(64 * time.Millisecond)
	tester.ClickAt(395, 250)
	for range 20 {
		tester.Advance(16 * time.Millisecond)
	}
	if st.Y < 180 {
		t.Fatalf("唤醒并淡入可见后点击下方轨道应向下平滑翻页，got st.Y=%.1f", st.Y)
	}

	// 3. 拖动滑块应跟手移动，松手后正确清态不粘滞。
	beforeDrag := st.Y
	tester.Move(395, 60)
	tester.Advance(48 * time.Millisecond)
	tester.Press(395, 60)
	tester.Move(395, 160)
	tester.Frame()
	tester.Release(395, 160)
	tester.Frame()
	if st.Y <= beforeDrag+100 {
		t.Fatalf("向下拖拽滚动块应明显增加滚动偏移：before=%.1f after=%.1f", beforeDrag, st.Y)
	}

	// 4. 移出热区并静止超过 800ms + 淡出时长，滚动条平滑隐身；随后在内容区内移动鼠标不应请求重绘，且直接点击右缘不误翻页。
	tester.Move(10, 10)
	for range 80 {
		tester.Advance(16 * time.Millisecond)
	}
	tester.Move(120, 120)
	tester.Move(140, 150)
	if tester.FramePending() {
		t.Fatal("滚动条淡出后在内容区移动鼠标不得触发任何额外重绘帧请求")
	}
	settledY := st.Y
	tester.ClickAt(395, 20)
	tester.Advance(250 * time.Millisecond)
	if abs32(st.Y-settledY) > 1 {
		t.Fatalf("淡出隐藏后直接点击右缘不得误触发翻页：settled=%.1f now=%.1f", settledY, st.Y)
	}
}

func TestNativeScrollNoSecondaryBounceFromTailMomentum(t *testing.T) {
	var st ui.ScrollState
	var overSamples []float32
	var phRef *nativeScrollPhysics
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			wrap := NativeScroll(c, p, "tail-momentum", &st, NativeScrollOptions{}, func() {
				for range 30 {
					ui.Box(c).FillWidth().Height(48)
				}
			})
			phRef = ui.Local(wrap, "native-scroll-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
			overSamples = append(overSamples, phRef.overVisual)
		})
	}, 420, 320)
	tester.Frame()

	// 模拟高速向上甩动触发顶部首次惯性回弹（紧跟 Frame 模拟 rt.deliver 触发 requestFrame），推进 650ms 使其完全归零静止。
	phRef.lastScrollVel = -1400
	phRef.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -24, Precise: true, Momentum: true, Time: time.Now()}, &st, 320, NativeScrollOptions{}, nil)
	tester.Frame()
	for range 82 {
		tester.Advance(8 * time.Millisecond)
	}
	if phRef.bouncing || abs32(phRef.overVisual) > 0.01 {
		t.Fatalf("首次惯性回弹在 650ms 后应已彻底归零静止：bouncing=%v over=%.3f", phRef.bouncing, phRef.overVisual)
	}

	// 静置 160ms 后，同一波尚未结束的 macOS AppKit 尾部惯性帧到达：绝不可再次触发二次弹飞！
	tester.Advance(160 * time.Millisecond)
	phRef.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -4, Precise: true, Momentum: true, Time: time.Now().Add(820 * time.Millisecond)}, &st, 320, NativeScrollOptions{}, nil)
	tester.Frame()
	tester.Advance(8 * time.Millisecond)
	if phRef.bouncing || abs32(phRef.overVisual) > 0.01 {
		t.Fatalf("滚动结束后的同波尾部惯性绝不可再次触发二次弹飞：bouncing=%v over=%.3f vel=%.2f", phRef.bouncing, phRef.overVisual, phRef.overVel)
	}
}

func TestNativeScrollFirstBounceFrameNo50msTeleport(t *testing.T) {
	var st ui.ScrollState
	var phRef *nativeScrollPhysics
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			wrap := NativeScroll(c, p, "no-teleport", &st, NativeScrollOptions{}, func() {
				for range 30 {
					ui.Box(c).FillWidth().Height(48)
				}
			})
			phRef = ui.Local(wrap, "native-scroll-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
		})
	}, 420, 320)
	tester.Frame()

	// 先静止 2 秒模拟用户停留阅读后再快速甩动撞顶。
	tester.Advance(2 * time.Second)
	phRef.lastScrollVel = -1400
	phRef.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -22, Precise: true, Momentum: true, Time: time.Now()}, &st, 320, NativeScrollOptions{}, nil)

	// 触发首帧（模拟 rt.deliver 立即 requestFrame）与下一 60Hz VSync 帧（+17ms）：第 1 帧绝不可吃掉 50ms 一步瞬移至峰值后卡死。
	tester.Frame()
	frame1 := abs32(phRef.overVisual)
	tester.Advance(17 * time.Millisecond)
	frame2 := abs32(phRef.overVisual)
	if frame1 > 7.5 {
		t.Fatalf("静止后撞边第 1 帧不应瞬移超过 7.5 DIP，got=%.2f（疑似使用了旧 lastStepAt 的 50ms dt）", frame1)
	}
	if frame2 <= frame1+1.0 {
		t.Fatalf("撞边前两帧应平滑加速探出而非首帧跳顶后次帧僵停：frame1=%.2f frame2=%.2f", frame1, frame2)
	}
	if q := quantizeOverscroll(0.35); q != 0 {
		t.Fatalf("小于 0.4 DIP 的亚像素残留必须量化归零，got=%.3f", q)
	}
	if q := quantizeOverscroll(-3.72); q != -3.5 {
		t.Fatalf("越界偏移必须对齐至 0.5 DIP Retina 2x 物理像素网格，got=%.3f", q)
	}
}

func TestNativeScrollCleanStopNoSubpixelJitterTail(t *testing.T) {
	var st ui.ScrollState
	var phRef *nativeScrollPhysics
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			wrap := NativeScroll(c, p, "clean-stop", &st, NativeScrollOptions{}, func() {
				for range 30 {
					ui.Box(c).FillWidth().Height(48)
				}
			})
			phRef = ui.Local(wrap, "native-scroll-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
		})
	}, 420, 320)
	tester.Frame()

	phRef.lastScrollVel = -1400
	phRef.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -20, Precise: true, Momentum: true, Time: time.Now()}, &st, 320, NativeScrollOptions{}, nil)
	tester.Frame()

	// 380ms 内必须干脆收敛归零，杜绝 240-440ms 亚像素长尾微颤。
	for range 46 {
		tester.Advance(8 * time.Millisecond) // 368ms
	}
	if phRef.bouncing || abs32(phRef.overVisual) > 0 {
		t.Fatalf("惯性回弹应在 370ms 内干脆归零，不得拖尾微颤：bouncing=%v over=%.4f vel=%.2f", phRef.bouncing, phRef.overVisual, phRef.overVel)
	}
}

func TestNativeScrollDiscreteWheelBoundaryZeroJitter(t *testing.T) {
	ph := &nativeScrollPhysics{}
	st := &ui.ScrollState{Y: 0, MaxY: 600}
	t0 := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)

	for i := range 4 {
		took := ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -40, Precise: false, Time: t0.Add(time.Duration(i*30) * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil)
		if took || ph.bouncing || ph.overVisual != 0 || ph.overVel != 0 {
			t.Fatalf("外接鼠标滚轮在顶部边界不得触发抽搐弹跳：took=%v bouncing=%v over=%.2f vel=%.2f", took, ph.bouncing, ph.overVisual, ph.overVel)
		}
	}
	st.Y = st.MaxY
	took := ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 40, Precise: false, Time: t0.Add(200 * time.Millisecond)}, st, 400, NativeScrollOptions{}, nil)
	if took || ph.bouncing || ph.overVisual != 0 || ph.overVel != 0 {
		t.Fatalf("外接鼠标滚轮在底部边界不得触发抽搐弹跳：took=%v bouncing=%v over=%.2f vel=%.2f", took, ph.bouncing, ph.overVisual, ph.overVel)
	}
}

func TestNativeScrollRubberbandSmoothAsymptoteAndExactCatch(t *testing.T) {
	ph := &nativeScrollPhysics{}
	st := &ui.ScrollState{Y: 0, MaxY: 800}
	t0 := time.Date(2026, 12, 5, 15, 10, 0, 0, time.UTC)

	// 1. 连续大幅下拉必须保持平滑渐近单调递增（绝无硬墙撞死突然水平截断）。
	prev := float32(0)
	for i := range 12 {
		ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -45, Precise: true, Time: t0.Add(time.Duration(i*12) * time.Millisecond)}, st, 780, NativeScrollOptions{}, nil)
		cur := abs32(ph.overVisual)
		if cur <= prev {
			t.Fatalf("橡皮筋拉伸第 %d 步撞死硬墙不再渐近递增：prev=%.3f cur=%.3f", i, prev, cur)
		}
		prev = cur
	}

	// 2. 回弹途中手指重新接管：必须使用精确逆映射无瞬移跳变。
	ph.bouncing = true
	ph.overVisual = -48
	ph.overVel = 120
	beforeCatch := ph.overVisual
	ph.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -0.2, Precise: true, Time: t0.Add(260 * time.Millisecond)}, st, 780, NativeScrollOptions{}, nil)
	if diff := abs32(ph.overVisual - beforeCatch); diff > 1.0 {
		t.Fatalf("回弹途中手指重新接管发生瞬移跳变：before=%.2f after=%.2f diff=%.2f", beforeCatch, ph.overVisual, diff)
	}

	// 3. 松手后 48ms 内必须及时启动回弹，不再僵死悬空 75ms。
	var stLive ui.ScrollState
	var phLive *nativeScrollPhysics
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			wrap := NativeScroll(c, p, "quick-release", &stLive, NativeScrollOptions{}, func() {
				for range 30 {
					ui.Box(c).FillWidth().Height(48)
				}
			})
			phLive = ui.Local(wrap, "native-scroll-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
		})
	}, 420, 320)
	tester.Frame()
	tester.Scroll(200, 160, 0, -60)
	tester.Frame()
	if abs32(phLive.overVisual) < 5 {
		t.Fatalf("顶部手指下拉应产生有效橡皮筋拉伸，got=%.2f", phLive.overVisual)
	}
	tester.Advance(48 * time.Millisecond)
	if !phLive.bouncing {
		t.Fatalf("松手停顿 48ms 后应已启动平滑回弹而非僵死悬空 75ms：over=%.2f", phLive.overVisual)
	}
}

func TestNativeScrollSameVSyncArriveBoundaryThenBounceNotKilled(t *testing.T) {
	var st ui.ScrollState
	var phRef *nativeScrollPhysics
	p := testLayoutPalette(false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			wrap := NativeScroll(c, p, "same-vsync-hit", &st, NativeScrollOptions{}, func() {
				for range 30 {
					ui.Box(c).FillWidth().Height(48)
				}
			})
			phRef = ui.Local(wrap, "native-scroll-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
		})
	}, 420, 320)
	tester.Frame()
	st.Y = 30
	tester.Frame()
	if phRef.lastY != 30 {
		t.Fatalf("前置应停在 st.Y=30，got lastY=%.1f", phRef.lastY)
	}

	// 模拟 60Hz VSync 间隔内连续到达两笔触控板惯性事件：
	// 事件 1 将 st.Y 从 30 滑到 0（未运行 Frame，ph.lastY 仍为 30）；
	// 事件 2 紧接在 st.Y == 0 处撞顶启动惯性回弹；随后 Frame N+1 不得因 st.Y(0) != lastY(30) 误杀回弹！
	now := time.Now()
	phRef.lastScrollVel = -1400
	st.Y = 0
	phRef.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -24, Precise: true, Momentum: true, Time: now}, &st, 320, NativeScrollOptions{}, nil)
	tester.Frame()
	if !phRef.bouncing || abs32(phRef.overVisual) < 2 {
		t.Fatalf("同 VSync 滑抵边界并紧接撞顶回弹绝不可被 stepPhysics 误杀：bouncing=%v over=%.2f", phRef.bouncing, phRef.overVisual)
	}

	// 场景 B（P1-2）：刚轻压过顶部边界（-1 DIP）紧接着同向高速惯性甩出，应注入惯性柔和探出而非在 -0.5 DIP 处生硬刹停。
	ph2 := &nativeScrollPhysics{}
	st2 := &ui.ScrollState{Y: 0, MaxY: 600}
	t0 := time.Date(2026, 12, 5, 16, 0, 0, 0, time.UTC)
	ph2.lastScrollVel = -1600
	ph2.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -1.2, Precise: true, Momentum: false, Time: t0}, st2, 400, NativeScrollOptions{}, nil)
	ph2.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -28, Precise: true, Momentum: true, Time: t0.Add(10 * time.Millisecond)}, st2, 400, NativeScrollOptions{}, nil)
	if !ph2.bouncing || ph2.overVel > -200 {
		t.Fatalf("刚压过顶边紧接高速同向惯性应注入柔和初速度，不应零速刹停：bouncing=%v vel=%.2f", ph2.bouncing, ph2.overVel)
	}

	// 场景 C（P1-NEW）：刚触发顶部 startBounce 但尚未 stepPhysics（overVisual==0）时，同 VSync 手指反向向下滑，
	// 必须清理弹簧并落穿返回 false 正常滚入内容，绝不可在顶边反向拉出底边橡皮筋。
	ph3 := &nativeScrollPhysics{}
	ph3.startBounce(-800)
	tookRev := ph3.handleScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 20, Precise: true, Momentum: false, Time: t0.Add(20 * time.Millisecond)}, st2, 400, NativeScrollOptions{}, nil)
	if tookRev || ph3.bouncing || ph3.overVisual != 0 || ph3.overRaw != 0 {
		t.Fatalf("刚起步零位移回弹时手指反向滑入必须直接放行滚内容：took=%v bouncing=%v over=%.2f raw=%.2f", tookRev, ph3.bouncing, ph3.overVisual, ph3.overRaw)
	}
}
