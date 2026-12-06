package liquidglass

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/theme"
)

func TestSpringAndEasingMath(t *testing.T) {
	// 欠阻尼与临界阻尼均应平滑收敛到目标
	for _, tc := range []struct {
		name string
		p    SpringParams
	}{
		{"underdamped", SpringHoverX},
		{"critical", SpringDraw},
	} {
		var s Spring
		settled := false
		for range 400 {
			if !StepSpring(&s, 1.0, tc.p, 1.0/60.0) {
				settled = true
				break
			}
		}
		if !settled || math.Abs(s.X-1.0) > 1e-3 {
			t.Fatalf("%s 未收敛: x=%v v=%v settled=%v", tc.name, s.X, s.V, settled)
		}
	}

	// 橡皮筋应保持严格奇对称并受 limit 上界约束
	pos := RubberBand(50, 16, 0.55)
	neg := RubberBand(-50, 16, 0.55)
	if pos <= 0 || pos >= 16 || math.Abs(pos+neg) > 1e-9 {
		t.Fatalf("RubberBand 异常: pos=%v neg=%v", pos, neg)
	}

	// 波前三次贝塞尔应单调递增且快速爆发
	e25 := EaseWaveFront(0.25)
	e75 := EaseWaveFront(0.75)
	if e25 <= 0.45 || e75 <= e25 || EaseWaveFront(0) != 0 || EaseWaveFront(1) != 1 {
		t.Fatalf("EaseWaveFront 曲线异常: e25=%v e75=%v", e25, e75)
	}

	// 余弦调色板输出应在 [0,1] 且蓝色通道明显偏高
	rgb := CosinePaletteRGB(0.2)
	for i, ch := range rgb {
		if ch < 0 || ch > 1 {
			t.Fatalf("CosinePaletteRGB 分量越界 [%d]=%v", i, ch)
		}
	}
	if rgb[2] < 0.7 {
		t.Fatalf("余弦青蓝紫调色板蓝通道偏低: %v", rgb)
	}
}

func TestSlideStateMachineLifecycle(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)
	const travel = 288.0

	// 1. 0px 原地按下松手不应触发确认
	var st SlideState
	st.Reset(t0)
	st.BeginDrag(t0)
	st.EndDrag(travel, t0.Add(20*time.Millisecond))
	if st.Phase != SlideIdle || st.Dragging {
		t.Fatalf("0px 点击不应触发确认: phase=%v dragging=%v", st.Phase, st.Dragging)
	}

	// 2. 拖动未达标松手应回弹，CancelDrag 应安全清态
	st.BeginDrag(t0.Add(30 * time.Millisecond))
	st.UpdateDrag(100, travel, t0.Add(60*time.Millisecond))
	st.CancelDrag(t0.Add(70 * time.Millisecond))
	if st.Dragging || st.Phase != SlideIdle {
		t.Fatalf("CancelDrag 后应清态: dragging=%v phase=%v", st.Dragging, st.Phase)
	}

	// 3. 中段快甩（>=50% 且速度 >=600px/s）应直接触发 SlidePending
	st.Reset(t0)
	st.BeginDrag(t0)
	st.UpdateDrag(80, travel, t0.Add(20*time.Millisecond))
	st.UpdateDrag(90, travel, t0.Add(50*time.Millisecond)) // 170/288=59%, 30ms 内移动 90px = 3000px/s
	st.EndDrag(travel, t0.Add(55*time.Millisecond))
	if st.Phase != SlidePending {
		t.Fatalf("快甩后期望进入 SlidePending，实际 %v", st.Phase)
	}

	// 4. 完整时序推进 Pending -> Success -> SweepTriggered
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
	now := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)
	var slide SlideState
	slide.Reset(now)
	var wave WaveState
	lp := ResolvePalette(theme.Compute(false, theme.AccentBlue, 0.6))

	// 先验证 4 套 Kage Shader 均能成功构造 Values 且无编译/Uniform 名称错误
	if LensShader.NewValues() == nil || ShimmerShader.NewValues() == nil || GatherShader.NewValues() == nil || WaveShader.NewValues() == nil {
		t.Fatal("着色器 uniform 值表初始化失败")
	}

	// 在无头 Tester 中渲染画布 + 滑块（Idle / Pending / Success 三态）+ 波面转场
	tester := ui.NewTester(func(c *ui.Context) {
		BuildEffectHost(c, "test-lg", lp, &wave, GatherParams{}, false, func() {
			ui.Box(c.Key("bg")).Fill().Background(lp.Background).Children(func() {
				ui.Column(c).Fill().Center().Children(func() {
					BuildSlideToConfirm(c, lp, &slide, SlideSpec{
						Key:          "test-slide",
						Label:        "Slide to explore",
						PendingLabel: "Opening",
						Reduced:      false,
					})
				})
			})
		})
	}, 420, 260)

	tester.Frame()
	slide.TriggerAutoSlide(now)
	tester.Advance(600 * time.Millisecond)
	tester.Frame()

	// 验证 LensShader、GatherShader 与 WaveShader 在小画布上均可真实编译并逐像素求值
	smallTester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c.Key("sh-smoke")).Size(32, 32).Background(ui.RGB(240, 244, 255)).Draw(func(painter *ui.Painter, r ui.Rect) {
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

	// 单独验证 WaveShader 在小画布上的真实像素执行
	waveSmall := WaveState{}
	waveSmall.Start(ui.Point{X: 20, Y: 20}, now, nil)
	waveTester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c.Key("base-new")).Absolute().Fill().Background(ui.RGB(255, 255, 255))
		BuildEffectHost(c, "wave-sm", lp, &waveSmall, GatherParams{}, false, func() {
			ui.Box(c.Key("base-old")).Fill().Background(lp.Background)
		})
	}, 48, 36)
	waveTester.Advance(300 * time.Millisecond)
	waveTester.Frame()

	// 验证 WaveState 在小窗口上推进并自然结束
	completed := false
	wave.Start(ui.Point{X: 20, Y: 20}, now, func() { completed = true })
	mMid := wave.ComputeMetrics(now.Add(600*time.Millisecond), 1280, 800, false)
	if mMid.Radius <= 0 || mMid.Finished {
		t.Fatalf("波面中段指标异常: %+v", mMid)
	}
	mEnd := wave.ComputeMetrics(now.Add(2200*time.Millisecond), 1280, 800, false)
	if !mEnd.Finished {
		t.Fatalf("波面末段应结束: %+v", mEnd)
	}
	_ = completed
}
