package liquidglass

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/theme"
)

func TestSpringAndEasingMath(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    SpringParams
	}{
		{"underdamped", SpringHoverX},
		{"critical", SpringDraw},
	} {
		var sp Spring
		settled := false
		for range 400 {
			if !StepSpring(&sp, 1.0, tc.p, 1.0/60.0) {
				settled = true
				break
			}
		}
		if !settled || math.Abs(sp.X-1.0) > 1e-3 {
			t.Fatalf("%s 未收敛: x=%v v=%v settled=%v", tc.name, sp.X, sp.V, settled)
		}
	}

	pos := RubberBand(50, 16, 0.55)
	neg := RubberBand(-50, 16, 0.55)
	if pos <= 0 || pos >= 16 || math.Abs(pos+neg) > 1e-9 {
		t.Fatalf("RubberBand 异常: pos=%v neg=%v", pos, neg)
	}

	e25 := EaseWaveFront(0.25)
	e75 := EaseWaveFront(0.75)
	if e25 <= 0.45 || e75 <= e25 || EaseWaveFront(0) != 0 || EaseWaveFront(1) != 1 {
		t.Fatalf("EaseWaveFront 曲线异常: e25=%v e75=%v", e25, e75)
	}

	rgb := CosinePaletteRGB(0.2)
	for i, ch := range rgb {
		if ch < 0 || ch > 1 {
			t.Fatalf("CosinePaletteRGB 分量越界 [%d]=%v", i, ch)
		}
	}
	if rgb[2] < 0.7 {
		t.Fatalf("余弦青蓝紫调色板蓝通道偏低: %v", rgb)
	}

	// 验证 1.0 Color IsSet 契约：ResolvePalette 与 MixColor 产出的所有颜色均须带 set 标记。
	lp := ResolvePalette(theme.Compute(false, theme.AccentBlue, 0.6))
	for name, col := range map[string]s.Color{
		"Background": lp.Background,
		"Ink":        lp.Ink,
		"TrackBed":   lp.TrackBed,
		"ThumbTint":  lp.ThumbTint,
		"Brand":      lp.Brand,
		"Mixed":      MixColor(s.RGBA(0, 0, 0, 0.1), s.RGBA(255, 255, 255, 0.2), 0.5),
	} {
		if !col.IsSet() {
			t.Fatalf("%s 缺少 1.0 IsSet() 标记: %+v", name, col)
		}
	}
}

func TestSlideStateMachineLifecycle(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)
	const travel = 288.0

	var st SlideState
	st.Reset(t0)
	st.BeginDrag(t0)
	st.EndDrag(travel, t0.Add(20*time.Millisecond))
	if st.Phase != SlideIdle || st.Dragging {
		t.Fatalf("0px 点击不应触发确认: phase=%v dragging=%v", st.Phase, st.Dragging)
	}

	st.BeginDrag(t0.Add(30 * time.Millisecond))
	st.UpdateDrag(100, travel, t0.Add(60*time.Millisecond))
	st.CancelDrag(t0.Add(70 * time.Millisecond))
	if st.Dragging || st.Phase != SlideIdle {
		t.Fatalf("CancelDrag 后应清态: dragging=%v phase=%v", st.Dragging, st.Phase)
	}

	st.Reset(t0)
	st.BeginDrag(t0)
	st.UpdateDrag(80, travel, t0.Add(20*time.Millisecond))
	st.UpdateDrag(90, travel, t0.Add(50*time.Millisecond))
	st.EndDrag(travel, t0.Add(55*time.Millisecond))
	if st.Phase != SlidePending {
		t.Fatalf("快甩后期望进入 SlidePending，实际 %v", st.Phase)
	}

	cur := t0.Add(55 * time.Millisecond)
	sawSuccess := false
	triggered := false
	for range 260 {
		cur = cur.Add(16 * time.Millisecond)
		_, sweep := st.Step(cur, travel, false)
		if st.Phase == SlideSuccess {
			sawSuccess = true
		}
		if sweep {
			triggered = true
			break
		}
	}
	if !sawSuccess || !triggered || st.Phase != SlideSweepTriggered {
		t.Fatalf("时序推进未走完完整确认链: sawSuccess=%v triggered=%v phase=%v", sawSuccess, triggered, st.Phase)
	}
}

func TestHeadlessRenderSlideAndWaveShaders(t *testing.T) {
	lp := ResolvePalette(theme.Compute(false, theme.AccentBlue, 0.6))

	if LensShader.NewValues() == nil || ShimmerShader.NewValues() == nil || GatherShader.NewValues() == nil || WaveShader.NewValues() == nil {
		t.Fatal("着色器 uniform 值表初始化失败")
	}

	var slide SlideState
	var wave WaveState
	var ctx *ui.Context
	sweepOrigin := ui.Point{}
	sweepFired := false
	waveCompleted := false

	tester := ui.NewTester(func() {
		ctx = ui.Current()
		BuildEffectHost(EffectHostSpec{
			Key:     "test-lg",
			Palette: func() Palette { return lp },
			Wave:    &wave,
			Slide:   &slide,
		}, func() {
			ui.Box().Key("bg").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(lp.Background)).Draw(func(p *ui.Painter, r ui.Rect) {
				wave.NoteAccelerated(p.Accelerated())
			}).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					BuildSlideToConfirm(lp, &slide, SlideSpec{
						Key:          "test-slide",
						Label:        func() string { return "Slide to explore" },
						PendingLabel: func() string { return "Opening" },
						OnSweepStart: func(origin ui.Point) {
							sweepFired = true
							sweepOrigin = origin
							wave.Start(origin, ui.Current().Now(), func() { waveCompleted = true })
						},
					})
				})
			})
		})
	}, 420, 260)

	tester.Frame()
	if !slide.Element.Valid() {
		t.Fatal("BuildSlideToConfirm 未通过 .Ref(&st.Element) 绑定有效 1.0 Element")
	}
	slide.TriggerAutoSlide(ctx.Now())
	// 推进完整自动滑行 (0.55s) + Pending (1.15s) + Success (0.56s) -> 触发 OnSweepStart
	tester.Advance(2500 * time.Millisecond)
	if !sweepFired || sweepOrigin.X <= 0 || sweepOrigin.Y <= 0 {
		t.Fatalf("自动滑行后期望触发 OnSweepStart: fired=%v origin=%+v phase=%v", sweepFired, sweepOrigin, slide.Phase)
	}
	if !wave.Active {
		t.Fatal("OnSweepStart 启动后 wave.Active 应为 true")
	}
	// 推进波面横扫至自然结束 (1.95s)
	tester.Advance(2200 * time.Millisecond)
	if !waveCompleted || wave.Active {
		t.Fatalf("波面转场应自然结束并触发 OnCompleted: completed=%v active=%v", waveCompleted, wave.Active)
	}
	assertNoReactiveViolations(t, tester)

	// 验证 LensShader 在小画布上真实编译并逐像素求值
	smallTester := ui.NewTester(func() {
		ui.Box().Key("sh-smoke").Style(s.Width(32), s.Height(32), s.Background(s.RGB(240, 244, 255))).Draw(func(painter *ui.Painter, r ui.Rect) {
			v := LensShader.NewValues()
			v.Vec2(lensCenter, 16, 16).
				Vec2(lensHalfSize, 12, 12).
				Float(lensRadius, 12).Float(lensBevel, 8).Float(lensRefract, 10).
				Float(lensMagnify, 0.1).Float(lensDispersion, 0.1).Float(lensFrost, 0.4).
				Float(lensRim, 0.5).Float(lensInner, 0.1).Float(lensCaustic, 0.08).
				Float(lensShadowAmt, 0.1).Float(lensShadowSoft, 6).Float(lensShadowOff, 3).
				Color(lensTintColor, lp.ThumbTint).Color(lensFillColor, lp.Brand)
			LensShader.Draw(painter, r, shader.Options{Values: v, BackdropBlur: 1})
		})
	}, 40, 40)
	smallTester.Frame()

	// 单独验证 WaveShader（含 GPU 路径强跑软件字节码解释器）在小画布上的真实像素执行
	waveSmall := WaveState{}
	var waveCtx *ui.Context
	waveTester := ui.NewTester(func() {
		waveCtx = ui.Current()
		ui.Box().Key("base-new").Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Background(s.RGB(255, 255, 255)))
		BuildEffectHost(EffectHostSpec{Key: "wave-sm", Palette: func() Palette { return lp }, Wave: &waveSmall}, func() {
			ui.Box().Key("base-old").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(lp.Background))
		})
	}, 48, 36)
	waveSmall.Start(ui.Point{X: 20, Y: 20}, waveCtx.Now(), nil)
	waveTester.Advance(300 * time.Millisecond)
	assertNoReactiveViolations(t, waveTester)

	// 校验波面中段/末段纯数学指标
	now := waveCtx.Now()
	wave.Start(ui.Point{X: 20, Y: 20}, now, nil)
	mMid := wave.ComputeMetrics(now.Add(600*time.Millisecond), 1280, 800, false)
	if mMid.Radius <= 0 || mMid.Finished {
		t.Fatalf("波面中段指标异常: %+v", mMid)
	}
	mEnd := wave.ComputeMetrics(now.Add(2200*time.Millisecond), 1280, 800, false)
	if !mEnd.Finished {
		t.Fatalf("波面末段应结束: %+v", mEnd)
	}
}

func TestSlidePointerDragAndReactiveSignalsInMyGo1(t *testing.T) {
	palSig := ui.NewSignal(ResolvePalette(theme.Compute(false, theme.AccentBlue, 0.6)))
	labelSig := ui.NewSignal("Slide to explore")
	pendingSig := ui.NewSignal("Opening")
	maxWSig := ui.NewSignal(float32(384))
	reducedSig := ui.NewSignal(false)

	var slide SlideState
	sweepCount := 0

	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			BuildSlideToConfirm(palSig.Peek(), &slide, SlideSpec{
				Key:          "ptr-slide",
				Palette:      palSig,
				Label:        labelSig.Get,
				PendingLabel: pendingSig.Get,
				MaxWidth:     maxWSig.Get,
				Reduced:      reducedSig.Get,
				OnSweepStart: func(ui.Point) {
					sweepCount++
				},
			})
		})
	}, 460, 200)
	tester.Frame()

	bounds := slide.Element.Bounds()
	if bounds.W <= 0 || bounds.H <= 0 {
		t.Fatalf("滑块未完成布局: bounds=%+v", bounds)
	}

	// 1. 0px 原地点击松手不得触发确认
	startPt := ui.Point{X: bounds.X + 70, Y: bounds.Y + bounds.H/2}
	tester.ClickAt(startPt)
	if slide.Phase != SlideIdle || slide.Dragging {
		t.Fatalf("0px 点击不应进入确认: phase=%v dragging=%v", slide.Phase, slide.Dragging)
	}

	// 2. 小幅拖动（<50%）松手应弹性回弹归零
	tester.PressButton(startPt, 0, 1)
	tester.MoveTo(ui.Point{X: startPt.X + 60, Y: startPt.Y})
	if !slide.Dragging || slide.Pos.X < 40 {
		t.Fatalf("拖动期间滑块应跟随位移: dragging=%v pos=%v", slide.Dragging, slide.Pos.X)
	}
	tester.ReleaseButton(ui.Point{X: startPt.X + 60, Y: startPt.Y}, 0)
	tester.Advance(900 * time.Millisecond)
	if slide.Phase != SlideIdle || math.Abs(slide.Pos.X) > 2 {
		t.Fatalf("未达标松手应回弹归零: phase=%v pos=%v", slide.Phase, slide.Pos.X)
	}

	// 3. 响应式切换主题、文案、窄窗宽度与 Reduced，验证零告警重排
	palSig.Set(ResolvePalette(theme.Compute(true, theme.AccentViolet, 0.6)))
	labelSig.Set("滑动开启")
	maxWSig.Set(300)
	reducedSig.Set(true)
	tester.Frame()
	if gotW := slide.Element.Bounds().W; gotW >= bounds.W {
		t.Fatalf("MaxWidthReader 缩窄后控件宽度应缩小: before=%v after=%v", bounds.W, gotW)
	}

	// 4. 完整右拖过终点触发确认并完成回调
	narrowBounds := slide.Element.Bounds()
	dragFrom := ui.Point{X: narrowBounds.X + 60, Y: narrowBounds.Y + narrowBounds.H/2}
	dragTo := ui.Point{X: dragFrom.X + 260, Y: dragFrom.Y}
	tester.PressButton(dragFrom, 0, 1)
	tester.MoveTo(dragTo)
	tester.ReleaseButton(dragTo, 0)
	if slide.Phase != SlidePending {
		t.Fatalf("拖过终点后应进入 SlidePending，实际 %v", slide.Phase)
	}
	tester.Advance(700 * time.Millisecond)
	if sweepCount != 1 || slide.Phase != SlideSweepTriggered {
		t.Fatalf("减弱动效模式下确认后应快速触发 OnSweepStart: count=%d phase=%v", sweepCount, slide.Phase)
	}
	assertNoReactiveViolations(t, tester)
}

func TestEffectHostGatherIdleZeroSpinAndAmbientAura(t *testing.T) {
	lp := ResolvePalette(theme.Compute(true, theme.AccentBlue, 0.6))
	var slide SlideState
	var wave WaveState
	var ctx *ui.Context
	gatherCalls := 0

	tester := ui.NewTester(func() {
		ctx = ui.Current()
		auraVals := AuraShader.NewValues()
		BuildEffectHost(EffectHostSpec{
			Key:     "gather-test",
			Palette: func() Palette { return lp },
			Wave:    &wave,
			Slide:   &slide,
			Gather: func(now time.Time, win ui.Size) GatherParams {
				gatherCalls++
				g, hz, rf, ra := slide.GatherStrength(now, 288)
				return GatherParams{Origin: slide.ThumbCenter, Gather: g, Haze: hz, RingFront: rf, RingAmp: ra}
			},
		}, func() {
			ui.Box().Key("aura-bg").Style(s.Width(s.Fill), s.Height(s.Fill)).Draw(func(painter *ui.Painter, r ui.Rect) {
				DrawAmbientAura(painter, r, 0.5, 0.4, lp, theme.AccentBlue, false, auraVals)
			})
		})
	}, 64, 48)

	// 初始无吸合无波面：首帧探测后自动暂停帧循环，零空转
	tester.Frame()
	if tester.Animating() {
		t.Fatal("无活跃波面且无吸合时 BuildEffectHost 应自动停止帧循环，不应空转")
	}

	// 拖动推进到 Pending 阶段：Slide 自动唤醒 EffectHost 挂载 GatherShader 并逐像素运行
	now := ctx.Now()
	slide.BeginDrag(now)
	slide.UpdateDrag(290, 288, now.Add(20*time.Millisecond))
	if slide.Phase != SlidePending {
		t.Fatalf("拖到终点应进入 SlidePending，实际 %v", slide.Phase)
	}
	beforeCalls := gatherCalls
	tester.Advance(180 * time.Millisecond)
	if gatherCalls <= beforeCalls {
		t.Fatalf("Slide 进入 Pending 后应唤醒 BuildEffectHost 持续评估 GatherFunc: before=%d after=%d", beforeCalls, gatherCalls)
	}
	assertNoReactiveViolations(t, tester)
}

func assertNoReactiveViolations(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("检测到 Untracked 信号读取: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("检测到 OwnedWrites 违规写入: %v", w)
	}
	if sf := tester.StaticEffects(); len(sf) > 0 {
		t.Fatalf("检测到 StaticEffects 死监听: %v", sf)
	}
}

func TestLiquidGlassSpecsBoundaries(t *testing.T) {
	lightPal := ResolvePalette(theme.Compute(false, theme.AccentBlue, 0.6))
	darkPal := ResolvePalette(theme.Compute(true, theme.AccentBlue, 0.6))

	labelSig := ui.NewSignal("滑动开始")
	pendingSig := ui.NewSignal("准备中")
	maxWSig := ui.NewSignal(float32(340))
	reducedSig := ui.NewSignal(true)
	palSig := ui.NewSignal(lightPal)
	gatherActive := ui.NewSignal(false)

	slideSt := &SlideState{}
	slideNilSt := &SlideState{}
	waveSt := &WaveState{}
	waveNilSt := &WaveState{}

	tt := ui.NewTester(func() {
		BuildEffectHost(EffectHostSpec{
			Key:     "eh-spec-dyn",
			Palette: palSig.Get,
			Wave:    waveSt,
			Slide:   slideSt,
			Gather: func(_ time.Time, _ ui.Size) GatherParams {
				if gatherActive.Get() {
					return GatherParams{Origin: ui.Point{X: 160, Y: 120}, Gather: 0.25}
				}
				return GatherParams{}
			},
			Reduced: reducedSig.Get,
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				BuildSlideToConfirm(lightPal, slideSt, SlideSpec{
					Key:          "slide-spec-dyn",
					Label:        labelSig.Get,
					PendingLabel: pendingSig.Get,
					MaxWidth:     maxWSig.Get,
					Reduced:      reducedSig.Get,
				})
				BuildSlideToConfirm(lightPal, slideNilSt, SlideSpec{
					Key: "slide-spec-nil",
				})
			})
		})
		BuildEffectHost(EffectHostSpec{
			Key:  "eh-spec-nil",
			Wave: waveNilSt,
		}, func() {
			ui.Box().Style(s.Width(10), s.Height(10))
		})
	}, 460, 260)
	defer tt.Close()
	tt.Frame()

	labelSig.Set("Slide to start")
	pendingSig.Set("Starting")
	maxWSig.Set(300)
	palSig.Set(darkPal)
	gatherActive.Set(true)
	reducedSig.Set(false)
	tt.Frame()

	labelSig.Set("")
	pendingSig.Set("")
	maxWSig.Set(0)
	gatherActive.Set(false)
	reducedSig.Set(true)
	tt.Frame()
	assertNoReactiveViolations(t, tt)
}
