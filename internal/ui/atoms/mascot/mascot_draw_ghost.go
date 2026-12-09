// mascot_draw_ghost.go 1:1 复刻 Arc Ghost mascot（VariantGhost）：
// 基准 120×120（<56px 紧凑 104×104）圆顶幽灵 + 两列行进正弦波合成的精确 Hermite 三次曲线 3 波裙摆 +
// 零外圈描边双层错位立体暗面 + 明亮竖卵眼 + 6 态（含灵体半透明漩涡思考、悬浮钢笔手写折线、弯月双星、泪滴愁眼）+ stopped。
package mascot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func drawGhostMascot(painter *ui.Painter, path *ui.Path, r ui.Rect, pose Pose, col ResolvedColors) {
	side := min(r.W, r.H)
	if side <= 1 {
		return
	}
	compact := side < CompactThreshold
	viewSize := float32(120)
	centerX, centerY := float32(60), float32(60)
	eyeScale := float32(1.0)
	if compact {
		// <56px 紧缩画布至 96–104 并加宽竖卵眼，保持圆顶与 3 波裙摆一眼辨识。
		t := clamp01((CompactThreshold - side) / (CompactThreshold - 16))
		viewSize = 104 - 10*t
		centerY = 58
		eyeScale = 1 + 0.34*t
	}

	// Ghost 专属动态形变（基于统一 pose + 420ms 融合态参数平滑过渡）。
	tSec := pose.TimeSec
	phase := float64(pose.Seed%1000) * 0.0062831853

	floatY := pose.BodyY * 1.15
	tilt := pose.BodyTilt
	tx := pose.BodyX
	sx, sy := pose.BodyScaleX, pose.BodyScaleY

	// listening 前凑下沉 + 左歪头 -4.4° + scale(1.05)；thinking 高浮进入半透明灵体态；writing 左移让位右倾俯视。
	tx += -5.5 * pose.WriteWeight
	floatY += 2.6*pose.ListenWeight - 5.2*pose.ThinkWeight + 1.4*pose.ErrorWeight
	tilt += -8.8*pose.ListenWeight + 6.5*pose.WriteWeight
	sx += 0.04*pose.ListenWeight - 0.03*pose.ThinkWeight
	sy += 0.04*pose.ListenWeight + 0.04*pose.ThinkWeight

	// 浮沉速度滞后调制裙摆：上升时身体微收窄、下落时裙摆扬起外展。
	floatVel := float32(math.Cos(tSec*1.85 + phase))
	if pose.StaticPose {
		floatVel = 0
	}
	flare := -1.8*floatVel*(1-pose.ErrorWeight*0.7-pose.SleepWeight*0.8) - 2.2*pose.ErrorWeight
	waveAmp := (5.8 - 2.4*pose.ErrorWeight - 1.6*pose.SleepWeight)

	// thinking 灵体半透明态（本体 opacity ≈ 0.56，而双眼保持 100% 清晰不透明）。
	bodyAlpha := pose.BodyAlpha * (1 - 0.44*pose.ThinkWeight)
	eyeAlpha := pose.BodyAlpha

	xf := newAnchoredXform(r, viewSize, centerX, centerY, 60, 56, tx, floatY, tilt, sx, sy)

	// >=56px 柔和接触底影，随浮高同步缩放淡化（透明度 0.57~0.97）。
	if !compact && pose.GroundAlpha > 0.01 {
		drawGhostShadow(painter, path, xf, floatY, tx, pose.GroundAlpha, col.GroundShadow)
	}

	// 逐帧构建穹顶 + Hermite 3 波裙摆精确采样轮廓与零 ClipPath 内缩暗面轮廓。
	contour := buildGhostContour120(tSec, phase, flare, waveAmp, pose.StaticPose)
	inset := buildShiftedInsetPoly(contour, -1.8, -3.0)

	appendClosedSmoothPath(path.Reset(), contour, xf)
	painter.FillPath(path, col.BodyShade.Alpha(bodyAlpha))

	appendClosedSmoothPath(path.Reset(), inset, xf)
	painter.FillPath(path, col.BodyMid.Alpha(bodyAlpha))

	// 左上穹顶极轻柔高光点缀体积感。
	drawGhostDomeSheen(painter, path, xf, bodyAlpha, col.Highlight)

	// 明亮双眼（不随灵体态变淡，始终清澈聚焦）。
	drawGhostFace(painter, path, xf, compact, eyeScale, pose, col.Eye.Alpha(eyeAlpha))

	// 态专属伴生道具：thinking 右上自转小漩涡 / writing 悬浮双段斜向钢笔+手写波浪折线 / done 双四角星。
	if pose.ThinkWeight > 0.04 {
		drawGhostSwirl(painter, path, xf, compact, tSec, pose.ThinkWeight*pose.BodyAlpha, col)
	}
	if pose.WriteWeight > 0.04 {
		drawGhostWritingPen(painter, path, xf, compact, tSec, phase, pose.WriteWeight*pose.BodyAlpha, pose.StaticPose, col)
	}
	if pose.SparkleWeight > 0.04 {
		sp := clamp01((pose.SparkleWeight - 0.15) / 0.85)
		sxPos, syPos := float32(93), float32(25)
		bigR := float32(8.6) * xf.unit
		if compact {
			sxPos, syPos = 88, 25
			bigR = 9.4 * xf.unit
		}
		cx, cy := xf.worldPt(sxPos, syPos)
		drawTwinSparkles(painter, path, cx, cy, bigR*(0.45+0.55*sp), pose.SparkleSpin, sp*pose.BodyAlpha, col.DotBase.MixOklab(col.DotAccent, 0.45))
	}
}

// buildGhostContour120 生成经典圆顶（圆心 60,46 半径 28）+ 两侧微张 + 两列行进正弦波 Hermite 3 波裙摆闭合点列。
func buildGhostContour120(tSec, phase float64, flare, waveAmp float32, static bool) []vec2 {
	const cx, cy, domeR = float32(60), float32(46), float32(28)
	const skirtBaseY = float32(89.5)
	halfBot := float32(31.2) + flare

	pts := make([]vec2, 0, 52)
	// 1. 顶部半圆穹顶（从左端 π 到右端 0，顺时针穿过顶峰 3π/2）。
	const domeSteps = 18
	for i := 0; i <= domeSteps; i++ {
		ang := math.Pi + float64(i)*math.Pi/float64(domeSteps)
		pts = append(pts, vec2{
			x: cx + domeR*float32(math.Cos(ang)),
			y: cy + domeR*float32(math.Sin(ang)),
		})
	}
	// 2. 右侧微张腰线。
	for i := 1; i <= 4; i++ {
		f := float32(i) / 4.0
		ease := f * f * (3 - 2*f)
		x := (cx + domeR) + (halfBot-domeR)*ease
		y := cy + (skirtBaseY-cy)*f
		pts = append(pts, vec2{x: x, y: y})
	}
	// 3. 底部 Hermite 3 波浪裙摆（从右端到左端，由基波 3 峰 + 两列反向行进正弦波合成）。
	const skirtSamples = 21
	for i := 1; i < skirtSamples; i++ {
		u := float64(i) / float64(skirtSamples) // 0=右端 -> 1=左端
		x := (cx + halfBot) - float32(u)*2*halfBot
		// 两端平滑窗函数使裙摆与两侧腰线自然衔接无硬折。
		win := math.Sin(math.Pi * u)
		baseWave := math.Cos(u * 3 * 2 * math.Pi)
		travel := 0.0
		if !static {
			travel = 0.34*math.Sin(2*math.Pi*(u*1.8-tSec*1.35)+phase) +
				0.22*math.Sin(2*math.Pi*(u*2.7+tSec*0.92)+phase*1.7)
		}
		y := skirtBaseY + waveAmp*float32((0.68*baseWave+travel)*math.Pow(win, 0.35))
		pts = append(pts, vec2{x: x, y: y})
	}
	// 4. 左侧微张腰线回到左穹顶起端。
	for i := 0; i < 4; i++ {
		f := 1 - float32(i)/4.0
		ease := f * f * (3 - 2*f)
		x := (cx - domeR) - (halfBot-domeR)*ease
		y := cy + (skirtBaseY-cy)*f
		pts = append(pts, vec2{x: x, y: y})
	}
	return pts
}

func drawGhostShadow(painter *ui.Painter, path *ui.Path, xf bodyXform, floatY, tx, groundAlpha float32, shadow s.Color) {
	// 浮得越高阴影越小越淡（透明度区间 0.57~0.97）。
	lift := clamp01((-floatY + 4) / 14)
	scale := 1.0 - 0.22*lift
	op := (0.97 - 0.40*lift) * groundAlpha
	cx, cy := xf.worldPt(60+tx*0.45, 111)
	rx, ry := 23*scale*xf.unit, 3.1*scale*xf.unit
	appendEllipse(path.Reset(), cx, cy, rx, ry)
	painter.FillPath(path, shadow.Alpha(0.55*op))
	appendEllipse(path.Reset(), cx, cy, rx*0.58, ry*0.58)
	painter.FillPath(path, shadow.Alpha(0.60*op))
}

func drawGhostDomeSheen(painter *ui.Painter, path *ui.Path, xf bodyXform, alpha float32, sheen s.Color) {
	if alpha <= 0.02 {
		return
	}
	// 穹顶左上方一抹细弯月光泽。
	p0x, p0y := xf.pt(40, 35)
	c1x, c1y := xf.pt(44, 27)
	c2x, c2y := xf.pt(54, 24)
	p1x, p1y := xf.pt(60, 25)
	path.Reset().Cap(ui.RoundCap).MoveTo(p0x, p0y).CubeTo(c1x, c1y, c2x, c2y, p1x, p1y)
	painter.StrokePath(path, max(float32(1.4), 3.4*xf.unit), sheen.Alpha(alpha*0.85))
}

func drawGhostFace(painter *ui.Painter, path *ui.Path, xf bodyXform, compact bool, eyeScale float32, pose Pose, eyeCol s.Color) {
	// 规格书双眼中心 (50,50)/(70,50)，竖卵宽 7.4 高 10.6（紧凑版加宽至 ~10）。
	lookX := pose.EyeOffsetX*1.05 + 4.2*pose.ThinkWeight + 4.0*pose.WriteWeight
	lookY := pose.EyeOffsetY*0.95 - 3.6*pose.ThinkWeight + 4.4*pose.WriteWeight
	faceX, faceY := 60+lookX, 50+lookY
	halfGap := float32(10.2) * pose.EyeSpacing
	rx := 3.7 * eyeScale * pose.EyeScaleX * (1 + 0.14*pose.ListenWeight)
	ry := 5.3 * (1 + (eyeScale-1)*0.55) * pose.EyeScaleY * (1 + 0.14*pose.ListenWeight)

	arcWeight := max(pose.HappyWeight, pose.SleepWeight)
	ovalAlpha := clamp01(1 - arcWeight*1.45 - pose.WorryWeight*0.95)
	happyAlpha := clamp01(pose.HappyWeight * 1.25)
	sleepAlpha := clamp01((pose.SleepWeight - 0.15) / 0.85)
	sadAlpha := clamp01(pose.WorryWeight * 1.1)

	strokeW := max(float32(1.4), (3.4+0.8*boolToFloat(compact))*eyeScale*xf.unit)

	for idx, side := range [2]float32{-1, 1} {
		ex, ey := faceX+side*halfGap, faceY
		if ovalAlpha > 0.02 {
			drawOvalEye(painter, path, xf, ex, ey, rx, ry, eyeCol.Alpha(ovalAlpha))
		}
		if happyAlpha > 0.02 {
			// 实心弯月笑眼（上凸厚弧，可爱灵动）。
			w, h := 5.2*eyeScale, 5.6*eyeScale*pose.HappyWeight
			x1, y1 := xf.pt(ex-w, ey+1.8)
			cx, cy := xf.pt(ex, ey+1.8-h)
			x2, y2 := xf.pt(ex+w, ey+1.8)
			path.Reset().Cap(ui.RoundCap).Join(ui.RoundJoin).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW, eyeCol.Alpha(happyAlpha))
		}
		if sleepAlpha > 0.02 {
			w, dip := 4.8*eyeScale, 3.6*eyeScale*sleepAlpha
			x1, y1 := xf.pt(ex-w, ey)
			cx, cy := xf.pt(ex, ey+dip)
			x2, y2 := xf.pt(ex+w, ey)
			path.Reset().Cap(ui.RoundCap).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW*0.88, eyeCol.Alpha(sleepAlpha))
		}
		if sadAlpha > 0.02 {
			// 下垂八字忧郁泪滴眼 + 轻八字担忧眉，确保小尺寸下错误态情绪一眼可读。
			tiltDeg := float32(34)
			if idx == 1 {
				tiltDeg = -34
			}
			drawTiltedTeardropEye(painter, path, xf, ex, ey+2.0, rx*1.02, ry*0.92, tiltDeg, eyeCol.Alpha(sadAlpha))
			bw, by := 4.8*eyeScale, ey-6.8*eyeScale
			outerY, innerY := by+2.2*eyeScale, by-1.2*eyeScale
			var bx1, by1, bx2, by2 float32
			if idx == 0 {
				bx1, by1 = xf.pt(ex-bw, outerY)
				bx2, by2 = xf.pt(ex+bw*0.70, innerY)
			} else {
				bx1, by1 = xf.pt(ex-bw*0.70, innerY)
				bx2, by2 = xf.pt(ex+bw, outerY)
			}
			path.Reset().Cap(ui.RoundCap).MoveTo(bx1, by1).LineTo(bx2, by2)
			painter.StrokePath(path, max(float32(1.2), strokeW*0.74), eyeCol.Alpha(sadAlpha*0.92))
		}
	}
}

func drawTiltedTeardropEye(painter *ui.Painter, path *ui.Path, xf bodyXform, cx, cy, rx, ry, deg float32, col s.Color) {
	rad := float64(deg) * math.Pi / 180
	c, sn := float32(math.Cos(rad)), float32(math.Sin(rad))
	pt := func(lx, ly float32) (float32, float32) {
		return cx + lx*c - ly*sn, cy + lx*sn + ly*c
	}
	x0, y0 := pt(0, -ry)
	moveToX(path.Reset(), xf, x0, y0)
	c1x, c1y := pt(rx*0.95, -ry*0.25)
	c2x, c2y := pt(rx*1.15, ry*0.68)
	p1x, p1y := pt(0, ry)
	cubeToX(path, xf, c1x, c1y, c2x, c2y, p1x, p1y)
	c1x, c1y = pt(-rx*1.15, ry*0.68)
	c2x, c2y = pt(-rx*0.95, -ry*0.25)
	cubeToX(path, xf, c1x, c1y, c2x, c2y, x0, y0)
	painter.FillPath(path.Close(), col)
}

// drawGhostSwirl 绘制 thinking 态右上角 (90,21) 动态卷入/擦除自转小漩涡。
func drawGhostSwirl(painter *ui.Painter, path *ui.Path, xf bodyXform, compact bool, tSec float64, alpha float32, col ResolvedColors) {
	cx, cy := float32(91), float32(23)
	maxR := float32(10.5)
	if compact {
		cx, cy, maxR = 86, 24, 10.0
	}
	// 阿基米德螺线 + 动态自转与卷入/擦除周期。
	spin := tSec * 3.1
	cycle := math.Mod(tSec/1.9, 1)
	if cycle < 0 {
		cycle += 1
	}
	var trimFrom, trimTo float32
	if cycle < 0.55 {
		trimFrom, trimTo = 0, clamp01(float32(cycle/0.55))
	} else {
		trimFrom, trimTo = clamp01(float32((cycle-0.55)/0.45)), 1
	}
	if trimTo-trimFrom < 0.08 {
		trimFrom, trimTo = 0, 0.85
	}

	const steps = 28
	path.Reset().Cap(ui.RoundCap).Join(ui.RoundJoin)
	for i := 0; i <= steps; i++ {
		u := float64(i) / float64(steps)
		ang := spin + u*2.35*2*math.Pi
		rad := maxR * float32(0.14+0.86*u)
		px, py := xf.worldPt(cx+rad*float32(math.Cos(ang)), cy+rad*float32(math.Sin(ang)))
		if i == 0 {
			path.MoveTo(px, py)
		} else {
			path.LineTo(px, py)
		}
	}
	path.Trim(trimFrom, trimTo)
	swirlCol := col.BodyMid.MixOklab(col.DotAccent, 0.35).Alpha(alpha * 0.92)
	painter.StrokePath(path, max(float32(1.3), 2.3*xf.unit), swirlCol)
}

// drawGhostWritingPen 绘制 writing 态右下悬浮双段斜向极简钢笔与地面逐词手写波浪折线。
func drawGhostWritingPen(
	painter *ui.Painter, path *ui.Path, xf bodyXform, compact bool, tSec, phase float64, alpha float32, static bool, col ResolvedColors,
) {
	u := 0.65
	if !static {
		u = math.Mod(tSec/1.8+phase/(2*math.Pi), 1)
		if u < 0 {
			u += 1
		}
	}
	startX, endX, baseY := float32(62), float32(101), float32(95)
	if compact {
		startX, endX, baseY = 58, 94, 90
	}
	var progress, penLift, lineAlpha float32
	if u < 0.76 {
		progress = float32(u / 0.76)
		lineAlpha = 1
	} else {
		r := float32((u - 0.76) / 0.24)
		progress = 1 - easeInOutCubic(r)
		penLift = 7.5 * float32(math.Sin(math.Pi*float64(r)))
		lineAlpha = 1 - r
	}
	tipX := startX + (endX-startX)*progress
	tipY := baseY - penLift + 1.4*float32(math.Sin(float64(progress)*5*math.Pi))

	// 1. 逐词波浪手写折线。
	if progress > 0.04 && lineAlpha > 0.04 {
		path.Reset().Cap(ui.RoundCap).Join(ui.RoundJoin)
		const segs = 14
		for i := 0; i <= segs; i++ {
			f := float32(i) / float32(segs) * progress
			lx := startX + (endX-startX)*f
			ly := baseY + 1.8*float32(math.Sin(float64(f)*7*math.Pi))
			px, py := xf.worldPt(lx, ly)
			if i == 0 {
				path.MoveTo(px, py)
			} else {
				path.LineTo(px, py)
			}
		}
		painter.StrokePath(path, max(float32(1.2), 2.2*xf.unit), col.BodyMid.Alpha(alpha*0.78*lineAlpha))
	}

	// 2. 双段斜向极简钢笔（笔身 + 明亮笔尖）。
	midX, midY := tipX+3.2, tipY-5.2
	topX, topY := tipX+11.5, tipY-18.5
	x0, y0 := xf.worldPt(topX, topY)
	xm, ym := xf.worldPt(midX, midY)
	xt, yt := xf.worldPt(tipX, tipY)

	path.Reset().Cap(ui.RoundCap).MoveTo(x0, y0).LineTo(xm, ym)
	painter.StrokePath(path, max(float32(1.8), 3.6*xf.unit), col.BodyShade.Alpha(alpha))
	path.Reset().Cap(ui.RoundCap).MoveTo(xm, ym).LineTo(xt, yt)
	painter.StrokePath(path, max(float32(1.3), 2.4*xf.unit), col.DotAccent.Alpha(alpha))
}

func boolToFloat(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
