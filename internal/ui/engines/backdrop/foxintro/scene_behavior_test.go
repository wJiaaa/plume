// scene_behavior_test.go 验证自定义画布布局、变步长稳定性、连续运动无跳变、鼠标注视与尘粒确定性。
package foxintro

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestSceneCustomCanvasLayout(t *testing.T) {
	cfg := SceneConfig{
		CanvasW: 1920,
		CanvasH: 1080,
		Scale:   1,
		Ground:  80,
	}
	scene := NewScene(cfg)

	wn0 := scene.StartWindowRect()
	wn1 := scene.TargetWindowRect()
	if wn0[0] < 0 || wn0[1] < 0 || wn0[0]+wn0[2] > float64(cfg.CanvasW) || wn0[1]+wn0[3] > float64(cfg.CanvasH) {
		t.Fatalf("起始窗口超出画布边界：WN0=%v canvas=(%d,%d)", wn0, cfg.CanvasW, cfg.CanvasH)
	}

	for scene.Time() < 5.0 {
		scene.Step(1.0 / 60.0)
	}
	origBeforeLeap := scene.Origin()
	if math.Abs(origBeforeLeap[1]-cfg.Ground) > 1e-6 {
		t.Fatalf("跃入前狐狸底边未贴地面线：O.y=%.4f want=%.4f", origBeforeLeap[1], cfg.Ground)
	}
	if math.Abs(origBeforeLeap[0]-float64(cfg.CanvasW)/2) > 1e-6 {
		t.Fatalf("跃入前狐狸水平中心偏移：O.x=%.4f want=%.4f", origBeforeLeap[0], float64(cfg.CanvasW)/2)
	}

	for scene.Time() < 14.0-1e-6 {
		scene.Step(1.0 / 60.0)
	}
	if !scene.Landed() {
		t.Fatalf("14.0 秒时开场尚未落地")
	}

	seat := scene.SeatPos()
	wantSeatX := wn1[0] + wn1[2]*((homeSeatX-homeWinX)/homeWinW)
	wantSeatY := float64(cfg.CanvasH) - (wn1[1] + wn1[3]*((homeCompY-homeWinY)/homeWinH))
	if math.Abs(seat[0]-wantSeatX) > 0.5 || math.Abs(seat[1]-wantSeatY) > 0.5 {
		t.Fatalf("目标落座点不匹配：got=%v want=[%.3f %.3f]", seat, wantSeatX, wantSeatY)
	}

	finalO := scene.Origin()
	finalS := scene.FoxScaleValue()
	if math.Abs(finalO[0]-wantSeatX) > 1.0 {
		t.Fatalf("跃入后水平落点偏离输入框右上角：O.x=%.3f want=%.3f", finalO[0], wantSeatX)
	}
	wantFinalY := wantSeatY + 1.9*finalS
	if math.Abs(finalO[1]-wantFinalY) > 6.0 {
		t.Fatalf("跃入后垂直落点偏离输入框右上角预期高度：O.y=%.3f want≈%.3f (S=%.3f)", finalO[1], wantFinalY, finalS)
	}
	t.Logf("1920x1080/D=1/GND=80 验证通过：WN0=%v WN1=%v O(5s)=%v O(14s)=%v Seat=%v",
		wn0, wn1, origBeforeLeap, finalO, seat)
}

func TestSceneVariableTimestep(t *testing.T) {
	cfg := SceneConfig{
		CanvasW:      2940,
		CanvasH:      1846,
		Scale:        2,
		Ground:       0,
		StartWindow:  [4]float64{536, 88, 1867, 1158},
		TargetWindow: [4]float64{290, 190, 2360, 1464},
		Radius:       16,
		FoxScale:     1,
	}

	fixed := NewScene(cfg)
	for fixed.Time() < 14.0-1e-6 {
		fixed.Step(1.0 / 60.0)
	}
	fixedO := fixed.Origin()
	fixedFrame := fixed.Frame()

	rng := rand.New(rand.NewPCG(20260417, 13579))
	for trial := 0; trial < 10; trial++ {
		variable := NewScene(cfg)
		prevFrame := variable.Frame()
		prevTime := 0.0
		stepCount := 0

		for variable.Time() < 14.0-1e-6 {
			dt := 0.008 + rng.Float64()*0.032
			if variable.Time()+dt > 14.0 {
				dt = 14.0 - variable.Time()
			}
			variable.Step(dt)
			stepCount++
			curFrame := variable.Frame()
			curO := variable.Origin()
			curS := variable.FoxScaleValue()

			if math.IsNaN(curO[0]) || math.IsInf(curO[0], 0) ||
				math.IsNaN(curO[1]) || math.IsInf(curO[1], 0) ||
				math.IsNaN(curS) || math.IsInf(curS, 0) || curS <= 0 {
				t.Fatalf("trial=%d step=%d t=%.4f 状态发散：O=%v S=%v", trial, stepCount, variable.Time(), curO, curS)
			}
			if prevTime > 0 && variable.Time() < 12.70 {
				dWinX := math.Abs(float64(curFrame.CompSc.Win[0] - prevFrame.CompSc.Win[0]))
				if dWinX > 45.0 {
					t.Fatalf("trial=%d t=%.4f 窗口 X 单步异常跳变：%.3f px", trial, variable.Time(), dWinX)
				}
			}
			prevFrame = curFrame
			prevTime = variable.Time()
		}

		varO := variable.Origin()
		varFrame := variable.Frame()
		distO := math.Hypot(varO[0]-fixedO[0], varO[1]-fixedO[1])
		distGrid := math.Hypot(
			float64(varFrame.CompSc.Grid[0]-fixedFrame.CompSc.Grid[0]),
			float64(varFrame.CompSc.Grid[1]-fixedFrame.CompSc.Grid[1]),
		)
		if distO > 2.0 {
			t.Fatalf("trial=%d 14s 落点 O 与固定步长偏差 %.3f px > 2.0 px (got=%v want=%v)", trial, distO, varO, fixedO)
		}
		if distGrid > 2.0 {
			t.Fatalf("trial=%d 14s 落点 uGrid 与固定步长偏差 %.3f px > 2.0 px", trial, distGrid)
		}
		if trial == 0 {
			t.Logf("变步长(8..40ms) 10 组对比首组：steps=%d distO=%.4fpx distGrid=%.4fpx", stepCount, distO, distGrid)
		}
	}
}

func TestSceneContinuousMotion(t *testing.T) {
	cfg := SceneConfig{
		CanvasW:      2940,
		CanvasH:      1846,
		Scale:        2,
		Ground:       0,
		StartWindow:  [4]float64{536, 88, 1867, 1158},
		TargetWindow: [4]float64{290, 190, 2360, 1464},
		Radius:       16,
		FoxScale:     1,
	}

	measureMaxJumps := func(dt float64) (dim, blur, winX, scale, origin float64) {
		scene := NewScene(cfg)
		prev := scene.Frame()
		prevO := scene.Origin()
		prevS := scene.FoxScaleValue()
		for scene.Time() < 14.0-1e-6 {
			scene.Step(dt)
			cur := scene.Frame()
			curO := scene.Origin()
			curS := scene.FoxScaleValue()

			dim = math.Max(dim, math.Abs(float64(cur.CompSc.Dim-prev.CompSc.Dim)))
			blur = math.Max(blur, math.Abs(float64(cur.CompSc.Blur-prev.CompSc.Blur)))
			winX = math.Max(winX, math.Abs(float64(cur.CompSc.Win[0]-prev.CompSc.Win[0])))
			scale = math.Max(scale, math.Abs(curS-prevS))
			origin = math.Max(origin, math.Hypot(curO[0]-prevO[0], curO[1]-prevO[1]))

			prev = cur
			prevO = curO
			prevS = curS
		}
		return dim, blur, winX, scale, origin
	}

	d60, b60, w60, s60, o60 := measureMaxJumps(1.0 / 60.0)
	d240, b240, w240, s240, o240 := measureMaxJumps(1.0 / 240.0)

	// 连续曲线在步长缩小到 1/4 时，单步最大变化应按比例下降（< 0.35 倍），证明无阶跃跳变。
	if d240 > d60*0.35 || b240 > b60*0.35 || w240 > w60*0.35 || s240 > s60*0.35 || o240 > o60*0.35 {
		t.Fatalf("步长细化到 1/4 后变化未按比例收缩，疑似存在阶跃跳变：\n60Hz : dim=%.4f blur=%.4f winX=%.2f S=%.2f O=%.2f\n240Hz: dim=%.4f blur=%.4f winX=%.2f S=%.2f O=%.2f",
			d60, b60, w60, s60, o60, d240, b240, w240, s240, o240)
	}
	t.Logf("连续性验证通过（60Hz -> 240Hz）：dim=%.4f->%.4f blur=%.4f->%.4f winX=%.2f->%.2f S=%.2f->%.2f O=%.2f->%.2f",
		d60, d240, b60, b240, w60, w240, s60, s240, o60, o240)
}

func TestSceneMouseGaze(t *testing.T) {
	cfg := SceneConfig{
		CanvasW:      2940,
		CanvasH:      1846,
		Scale:        2,
		Ground:       0,
		StartWindow:  [4]float64{536, 88, 1867, 1158},
		TargetWindow: [4]float64{290, 190, 2360, 1464},
		Radius:       16,
		FoxScale:     1,
	}

	base := NewScene(cfg)
	withMouse := NewScene(cfg)
	for base.Time() < 6.0-1e-6 {
		base.Step(1.0 / 60.0)
		withMouse.Step(1.0 / 60.0)
	}
	for withMouse.Time() < 6.8-1e-6 {
		withMouse.SetMouse(float64(cfg.CanvasW)-20, 20)
		base.Step(1.0 / 60.0)
		withMouse.Step(1.0 / 60.0)
	}
	mf := withMouse.Frame()
	if !mf.HasFox {
		t.Fatalf("t=6.8s 应存在 fox 参数")
	}
	if mf.Fox.Gaze[0] <= 0.3 || mf.Fox.Gaze[1] <= 0.3 {
		t.Fatalf("鼠标在右上角时瞳孔应转向右上：Gaze=%v", mf.Fox.Gaze)
	}
	headFwdX := mf.Fox.HR[2]
	headFwdY := mf.Fox.HR[5]
	if headFwdX <= 0.05 || headFwdY <= 0.05 {
		t.Fatalf("鼠标在右上角时头部应转向右上：headFwd=(%.4f, %.4f)", headFwdX, headFwdY)
	}
	leftEyeX := mf.Fox.Gaze[0]*0.62 - 0.10
	rightEyeX := mf.Fox.Gaze[0]*0.62 + 0.10
	if leftEyeX <= 0 || rightEyeX <= 0 {
		t.Fatalf("两眼水平方向未一致向右（疑似斗鸡眼）：left=%.4f right=%.4f gaze=%v", leftEyeX, rightEyeX, mf.Fox.Gaze)
	}
	t.Logf("2.1 右上角注视验证：Gaze=%v headFwd=(%.4f, %.4f) leftEyeX=%.4f rightEyeX=%.4f",
		mf.Fox.Gaze, headFwdX, headFwdY, leftEyeX, rightEyeX)

	checkOutsideWindow := func(startT, endT float64) {
		ref := NewScene(cfg)
		moved := NewScene(cfg)
		for ref.Time() < startT-1e-6 {
			ref.Step(1.0 / 60.0)
			moved.Step(1.0 / 60.0)
		}
		for ref.Time() < endT-1e-6 {
			moved.SetMouse(float64(cfg.CanvasW)-30, 30)
			ref.Step(1.0 / 60.0)
			moved.Step(1.0 / 60.0)
		}
		rf := ref.Frame()
		df := moved.Frame()
		if rf.HasFox != df.HasFox || rf.Fox != df.Fox || rf.CompSc != df.CompSc || rf.Fin != df.Fin {
			t.Fatalf("非注视时段 [%.2f, %.2f] 动鼠标导致参数变化：\nref.Gaze=%v moved.Gaze=%v\nref.HR=%v moved.HR=%v",
				startT, endT, rf.Fox.Gaze, df.Fox.Gaze, rf.Fox.HR, df.Fox.HR)
		}
	}
	checkOutsideWindow(2.0, 5.5)
	checkOutsideWindow(7.2, 9.0)
	checkOutsideWindow(9.5, 11.5)
}

func TestSceneParticlesDeterminism(t *testing.T) {
	cfg := SceneConfig{
		CanvasW:      2940,
		CanvasH:      1846,
		Scale:        2,
		Ground:       0,
		StartWindow:  [4]float64{536, 88, 1867, 1158},
		TargetWindow: [4]float64{290, 190, 2360, 1464},
		Radius:       16,
		FoxScale:     1,
		Seed:         42,
	}

	s1 := NewScene(cfg)
	s2 := NewScene(cfg)
	maxCount := 0
	for s1.Time() < 12.0-1e-6 {
		s1.Step(1.0 / 60.0)
		s2.Step(1.0 / 60.0)

		p1 := s1.Particles()
		if len(p1) > maxCount {
			maxCount = len(p1)
		}
		if len(p1) > maxParticles {
			t.Fatalf("t=%.2f 尘粒数 %d 超出硬上限 %d", s1.Time(), len(p1), maxParticles)
		}
		windowCap := maxParticlesInWindow(s1.Time())
		if len(p1) > windowCap {
			t.Fatalf("t=%.2f 尘粒数 %d 超出同时刻样片发射上限 %d", s1.Time(), len(p1), windowCap)
		}
		for _, p := range p1 {
			if p.Life < 2.4 || p.Life > 5.6 {
				t.Fatalf("尘粒寿命 %.3f 超出样片范围 [2.4, 5.6]", p.Life)
			}
			if p.Size < 1.1 || p.Size > 3.3 {
				t.Fatalf("尘粒尺寸 %.3f 超出样片范围 [1.1, 3.3]", p.Size)
			}
		}
	}

	p1 := s1.Particles()
	p2 := s2.Particles()
	if len(p1) == 0 {
		t.Fatalf("12 秒时尘粒数组为空，期望有存活光尘")
	}
	if len(p1) != len(p2) {
		t.Fatalf("两次推进尘粒数不同：%d vs %d", len(p1), len(p2))
	}
	for i := range p1 {
		if p1[i] != p2[i] {
			t.Fatalf("第 %d 颗尘粒两次推进不一致：\n%#v\n%#v", i, p1[i], p2[i])
		}
	}
	t.Logf("3.1 尘粒验证通过：12s 存活 %d 颗，全程峰值 %d 颗，两次推进逐字段完全一致", len(p1), maxCount)
}

func maxParticlesInWindow(t float64) int {
	const maxLife = 5.6
	start := math.Max(0, t-maxLife)
	emitted := integrateEmitRate(t) - integrateEmitRate(start)
	capVal := int(math.Ceil(emitted)) + 2
	if capVal > maxParticles {
		return maxParticles
	}
	return capVal
}

func integrateEmitRate(t float64) float64 {
	if t <= timelineDim {
		return 0
	}
	total := 0.0
	if t > timelineDim {
		end := math.Min(t, timelineUp)
		total += (end - timelineDim) * 16.0
	}
	if t > timelineUp {
		end := math.Min(t, timelineGo)
		total += (end - timelineUp) * 6.0
	}
	if t > timelineGo {
		total += (t - timelineGo) * 3.0
	}
	return total
}
