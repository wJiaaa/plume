// quality_test.go 验证画质自动降档逻辑与降档前后画面逻辑位置尺寸不变性（任务 3 用例 3.1）。
package foxintro

import (
	"math"
	"testing"
)

// TestQualityAutoDowngrade30FPS 验证连续 30fps（33.3ms/帧）掉帧时：
// 先降狐狸画布分辨率（0.62 -> 0.50），再降整体缩放（2.0 -> 1.5），
// 降档前后狐狸与窗口在逻辑屏幕坐标系中的位置与尺寸保持一致。
func TestQualityAutoDowngrade30FPS(t *testing.T) {
	const (
		logicalW = 1470
		logicalH = 923
		groundPt = 0.0
	)

	qc := NewQualityController(QualityConfig{
		InitialFoxScale: 0.62,
		MinFoxScale:     0.50,
		InitialScale:    2.0,
		ReducedScale:    1.5,
	})

	sc := NewScene(SceneConfig{
		CanvasW:  int(math.Round(float64(logicalW) * qc.Scale())),
		CanvasH:  int(math.Round(float64(logicalH) * qc.Scale())),
		Scale:    qc.Scale(),
		Ground:   groundPt * qc.Scale(),
		FoxScale: qc.FoxScale(),
	})

	// 1) 在 0.25..0.95s 基准采集段按正常 60fps（16.6ms）建立基线。
	for sc.Time() < timelineLookL+0.1 {
		sc.Step(1.0 / 60.0)
		qc.Observe(16.6, sc.Time(), sc.PixActive(), sc.Leaping(), sc.Landed(), sc.HasRing())
	}
	if qc.FoxScale() != 0.62 || qc.Scale() != 2.0 {
		t.Fatalf("基准采集期不应提前降档：got FS=%.3f Scale=%.2f", qc.FoxScale(), qc.Scale())
	}

	// 记录降档前在逻辑坐标系下的狐狸位置、缩放与窗口矩形。
	logicalState := func() (ox, oy, s float64, win [4]float64) {
		d := sc.ScaleValue()
		o := sc.Origin()
		w := sc.WindowRect()
		return o[0] / d, o[1] / d, sc.FoxScaleValue() / d, [4]float64{w[0] / d, w[1] / d, w[2] / d, w[3] / d}
	}

	// 2) 在 2.35..6.8s（允许降档时段）人为拖慢到 30fps（33.3ms/帧）。
	sawFoxDrop := false
	sawScaleDrop := false
	foxDroppedBeforeScale := false

	for step := 0; step < 120 && sc.Time() < timelineReach-0.2; step++ {
		sc.Step(1.0 / 30.0)
		ox0, oy0, s0, w0 := logicalState()

		prevFS := qc.FoxScale()
		prevScale := qc.Scale()
		changed := qc.Observe(33.3, sc.Time(), sc.PixActive(), sc.Leaping(), sc.Landed(), sc.HasRing())
		if changed {
			if qc.FoxScale() < prevFS {
				sawFoxDrop = true
				if !sawScaleDrop {
					foxDroppedBeforeScale = true
				}
			}
			if qc.Scale() < prevScale {
				if qc.FoxScale() > 0.50+1e-6 {
					t.Fatalf("狐狸分辨率尚未降至 0.50 就降了整体缩放：FS=%.3f Scale=%.2f", qc.FoxScale(), qc.Scale())
				}
				sawScaleDrop = true
			}
			sc.SetResolution(
				int(math.Round(float64(logicalW)*qc.Scale())),
				int(math.Round(float64(logicalH)*qc.Scale())),
				qc.Scale(),
				groundPt*qc.Scale(),
				qc.FoxScale(),
			)
			ox1, oy1, s1, w1 := logicalState()
			if math.Abs(ox1-ox0) > 0.5 || math.Abs(oy1-oy0) > 0.5 || math.Abs(s1-s0) > 0.5 {
				t.Fatalf("降档改变了狐狸逻辑位置/大小：before=(%.2f,%.2f,S=%.2f) after=(%.2f,%.2f,S=%.2f)",
					ox0, oy0, s0, ox1, oy1, s1)
			}
			for i := 0; i < 4; i++ {
				if math.Abs(w1[i]-w0[i]) > 1.0 {
					t.Fatalf("降档改变了窗口逻辑矩形[%d]：before=%.2f after=%.2f", i, w0[i], w1[i])
				}
			}
		}
	}

	if !sawFoxDrop {
		t.Fatalf("30fps 下未触发狐狸分辨率降档：FS=%.3f", qc.FoxScale())
	}
	if !foxDroppedBeforeScale {
		t.Fatalf("应先降狐狸分辨率再降整体缩放")
	}
	if !sawScaleDrop {
		t.Fatalf("30fps 下未触发整体缩放降档：Scale=%.2f FS=%.3f", qc.Scale(), qc.FoxScale())
	}
	if math.Abs(qc.FoxScale()-0.50) > 1e-6 {
		t.Fatalf("狐狸分辨率降档终值应为 0.50，got %.3f", qc.FoxScale())
	}
	if math.Abs(qc.Scale()-1.5) > 1e-6 {
		t.Fatalf("整体缩放降档终值应为 1.5，got %.2f", qc.Scale())
	}
	t.Logf("30fps 降档完成：FS=0.62->%.2f Scale=2.0->%.1f", qc.FoxScale(), qc.Scale())
}

// TestQualityNoDowngradeAfterLeap 验证跃入后即使持续 30fps 也不再触发降档。
func TestQualityNoDowngradeAfterLeap(t *testing.T) {
	qc := NewQualityController(QualityConfig{})
	sc := NewScene(SceneConfig{CanvasW: 2940, CanvasH: 1846, Scale: 2, FoxScale: 0.62})

	for sc.Time() < timelineGo+0.05 {
		sc.Step(1.0 / 60.0)
		qc.Observe(16.6, sc.Time(), sc.PixActive(), sc.Leaping(), sc.Landed(), sc.HasRing())
	}
	fsBefore := qc.FoxScale()
	scaleBefore := qc.Scale()

	for sc.Time() < timelineLand-0.1 {
		sc.Step(1.0 / 30.0)
		if qc.Observe(35.0, sc.Time(), sc.PixActive(), sc.Leaping(), sc.Landed(), sc.HasRing()) {
			t.Fatalf("跃入后 t=%.2f 不应降档：FS %.3f->%.3f Scale %.2f->%.2f",
				sc.Time(), fsBefore, qc.FoxScale(), scaleBefore, qc.Scale())
		}
	}
	if qc.FoxScale() != fsBefore || qc.Scale() != scaleBefore {
		t.Fatalf("跃入后画质档位被改动：FS %.3f->%.3f Scale %.2f->%.2f",
			fsBefore, qc.FoxScale(), scaleBefore, qc.Scale())
	}
}

// TestPlayerDowngradeSwitchesCanvases 验证播放驱动 Player 在 0.95s 之后喂入 33.3ms 慢帧时，
// 两级降档（foxScale 0.62->0.50、scale 2.0->1.5）均真实触发并切换了 Pipeline 的主画布与狐狸画布尺寸。
func TestPlayerDowngradeSwitchesCanvases(t *testing.T) {
	pl := NewPlayer(PlayerConfig{
		LogicalW: 1470,
		LogicalH: 923,
		GroundPt: 0,
	})
	initW, initH := pl.CanvasSize()
	initFoxW, initFoxH := pl.FoxCanvasSize()
	if initW != 2940 || initH != 1846 {
		t.Fatalf("初始主画布尺寸不符：got %dx%d want 2940x1846", initW, initH)
	}
	if initFoxW != 1823 || initFoxH != 1145 {
		t.Fatalf("初始狐狸画布尺寸不符：got %dx%d want 1823x1145", initFoxW, initFoxH)
	}

	// 0..0.95s 基准采集段按正常 60fps（16.6ms）建立基线。
	for pl.Scene().Time() < timelineEar+0.02 {
		if pl.Tick(16.6) {
			t.Fatalf("基准采集期不应降档：t=%.2f", pl.Scene().Time())
		}
	}

	sawFoxCanvasSwitch := false
	sawMainCanvasSwitch := false
	prevFoxW := initFoxW
	prevMainW := initW

	// 0.95s 以后喂 33.3ms 慢帧，观察两级降档并确认画布真实切换。
	for step := 0; step < 240 && pl.Scene().Time() < timelineReach; step++ {
		if pl.Tick(33.3) {
			cw, ch := pl.CanvasSize()
			fw, fh := pl.FoxCanvasSize()
			t.Logf("t=%.2fs 驱动降档：FS=%.3f Scale=%.2f main=%dx%d fox=%dx%d",
				pl.Scene().Time(), pl.Quality().FoxScale(), pl.Quality().Scale(), cw, ch, fw, fh)
			if fw < prevFoxW {
				sawFoxCanvasSwitch = true
			}
			if cw < prevMainW {
				if !sawFoxCanvasSwitch {
					t.Fatalf("主画布在狐狸画布降档前就发生了缩放")
				}
				sawMainCanvasSwitch = true
			}
			prevFoxW = fw
			prevMainW = cw
			_ = ch
			_ = fh
		}
	}

	if !sawFoxCanvasSwitch || !sawMainCanvasSwitch {
		t.Fatalf("两级降档未全部触发画布切换：fox=%v main=%v", sawFoxCanvasSwitch, sawMainCanvasSwitch)
	}
	finalW, finalH := pl.CanvasSize()
	finalFoxW, finalFoxH := pl.FoxCanvasSize()
	if finalW != 2205 || finalH != 1385 {
		t.Fatalf("整体降档后主画布尺寸不符：got %dx%d want 2205x1385", finalW, finalH)
	}
	if finalFoxW != 1103 || finalFoxH != 693 {
		t.Fatalf("整体降档后狐狸画布尺寸不符：got %dx%d want 1103x693", finalFoxW, finalFoxH)
	}
}

// TestSetResolutionPreservesMouseGaze 验证在 5.75..7.0s 既跟鼠标又允许降整体缩放的时段，
// 鼠标固定不动时把整体缩放从 2.0 降到 1.5，鼠标目标 Gaze 与头部朝向目标值前后完全一致。
func TestSetResolutionPreservesMouseGaze(t *testing.T) {
	sc := NewScene(SceneConfig{
		CanvasW:  2940,
		CanvasH:  1846,
		Scale:    2.0,
		FoxScale: 0.50,
	})
	for sc.Time() < 6.20 {
		sc.Step(1.0 / 60.0)
	}
	// 鼠标停在逻辑坐标 (1180, 260)（对应 2.0 缩放下的设备像素 (2360, 520)）。
	sc.SetMouse(1180*2.0, 260*2.0)
	sc.Step(1.0 / 60.0)

	gxBefore := sc.tg[chGX]
	gyBefore := sc.tg[chGY]
	yawBefore := sc.tg[chYaw]
	pitBefore := sc.tg[chPit]
	if math.Abs(gxBefore) < 0.2 || math.Abs(gyBefore) < 0.2 {
		t.Fatalf("前置条件未满足：鼠标注视未产生明显 Gaze 目标 (%.4f, %.4f)", gxBefore, gyBefore)
	}

	// 鼠标不再更新，直接把整体缩放从 2.0 降到 1.5（2205×1385），再按同一时间点重新评估 stepMouseLook。
	sc.SetResolution(2205, 1385, 1.5, 0, 0.50)
	sc.stepMouseLook(sc.Time())

	gxAfter := sc.tg[chGX]
	gyAfter := sc.tg[chGY]
	yawAfter := sc.tg[chYaw]
	pitAfter := sc.tg[chPit]
	t.Logf("降整体缩放 2.0->1.5 前后鼠标注视目标：GX %.5f->%.5f GY %.5f->%.5f Yaw %.5f->%.5f Pit %.5f->%.5f",
		gxBefore, gxAfter, gyBefore, gyAfter, yawBefore, yawAfter, pitBefore, pitAfter)

	if math.Abs(gxAfter-gxBefore) > 1e-3 || math.Abs(gyAfter-gyBefore) > 1e-3 ||
		math.Abs(yawAfter-yawBefore) > 1e-3 || math.Abs(pitAfter-pitBefore) > 1e-3 {
		t.Fatalf("降整体缩放后固定鼠标的 Gaze/头部目标发生偏移：before=(%.5f,%.5f,%.5f,%.5f) after=(%.5f,%.5f,%.5f,%.5f)",
			gxBefore, gyBefore, yawBefore, pitBefore, gxAfter, gyAfter, yawAfter, pitAfter)
	}
}
