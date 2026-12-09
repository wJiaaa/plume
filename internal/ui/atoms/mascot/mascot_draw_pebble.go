// mascot_draw_pebble.go 1:1 复刻 Arc AI mascot（VariantPebble）：
// 基准 112×112（<56px 紧凑 84×84）饱满圆润软卵石（72×68，脚底锚点）、零外圈描边、双层错位立体暗面、
// 纯净明亮白眼胶囊、右上独立伴随圆点（安全防穿模）与 6 态 + stopped 专属微动效。
package mascot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// pebbleContour112 按 Arc AI mascot 精确软卵石路径（72×68，居中 56,60，脚底锚点 56,94）预采样闭合轮廓。
var pebbleContour112 = buildPebbleContour112()
var pebbleBodyInset112 = buildShiftedInsetPoly(pebbleContour112, -2.5, -4.0)

func buildPebbleContour112() []vec2 {
	// 对应规格书路径：M60 28 C84 28 96 44 96 64 C96 84 82 96 60 96 C38 96 24 84 24 64 C24 44 36 28 60 28 Z
	// 水平微移 -4 以在 112×112 中平衡本体与右上角伴随圆点/双星构图。
	const dx, dy = -4.0, -2.0
	pTop := vec2{60 + dx, 28 + dy}
	pRight := vec2{96 + dx, 64 + dy}
	pBot := vec2{60 + dx, 96 + dy}
	pLeft := vec2{24 + dx, 64 + dy}

	pts := make([]vec2, 0, 48)
	pts = sampleCubicBezier(pts, pTop, vec2{84 + dx, 28 + dy}, vec2{96 + dx, 44 + dy}, pRight, 12)
	pts = sampleCubicBezier(pts, pRight, vec2{96 + dx, 84 + dy}, vec2{82 + dx, 96 + dy}, pBot, 12)
	pts = sampleCubicBezier(pts, pBot, vec2{38 + dx, 96 + dy}, vec2{24 + dx, 84 + dy}, pLeft, 12)
	pts = sampleCubicBezier(pts, pLeft, vec2{24 + dx, 44 + dy}, vec2{36 + dx, 28 + dy}, pTop, 12)
	return pts
}

func drawPebbleMascot(painter *ui.Painter, path *ui.Path, r ui.Rect, pose Pose, col ResolvedColors) {
	side := min(r.W, r.H)
	if side <= 1 {
		return
	}
	compact := side < CompactThreshold
	viewSize := float32(112)
	centerX, centerY := float32(56), float32(58)
	eyeBoost, dotScale := float32(1.0), float32(1.0)
	if compact {
		// <56px 紧凑模式紧缩画布并微偏中心给右上圆点/双星留干净空气间隙，避免圆点与卵石轮廓粘连。
		t := clamp01((CompactThreshold - side) / (CompactThreshold - 16))
		viewSize = 112 - 18*t
		centerX = 56 + 2.0*t
		centerY = 58 - 1.5*t
		eyeBoost = 1 + 0.28*t
		dotScale = 1 + 0.30*t
	}

	// 脚底锚点 (56, 94) 稳固支撑身体摇摆与呼吸缩放。
	xf := newAnchoredXform(r, viewSize, centerX, centerY, 56, 94, pose.BodyX, pose.BodyY, pose.BodyTilt, pose.BodyScaleX, pose.BodyScaleY)

	if !compact {
		if pose.GroundAlpha > 0.01 {
			drawPebbleShadow(painter, path, xf, pose, col.GroundShadow)
		}
		if pose.WritingBaseline > 0.02 {
			drawPebbleWritingBaseline(painter, path, xf, pose, col)
		}
	}

	// 后景伴随圆点（thinking 轨道划到头后侧）。
	if pose.DotForeground < 0.5 && pose.DotAlpha > 0.01 {
		drawPebbleCompanionDot(painter, path, xf, compact, dotScale, pose, col, false)
	}

	// 双层零描边软卵石本体：底层暗面 BodyShade + 上层精确左上内缩主色 BodyMid，右下自然露出一弯月牙暗面。
	appendClosedSmoothPath(path.Reset(), pebbleContour112, xf)
	painter.FillPath(path, col.BodyShade.Alpha(pose.BodyAlpha))

	appendClosedSmoothPath(path.Reset(), pebbleBodyInset112, xf)
	painter.FillPath(path, col.BodyMid.Alpha(pose.BodyAlpha))

	// 左上极克制柔反光（无脏渐变杂噪，仅轻微点出瓷釉体积感）。
	drawPebbleSoftSheen(painter, path, xf, pose.BodyAlpha, col.Highlight)

	// 明亮纯净白眼（或 sheet 浅底下的深墨眼）与 7 态表情。
	drawPebbleFace(painter, path, xf, compact, eyeBoost, pose, col.Eye.Alpha(pose.BodyAlpha))

	// writing 书写虚线轨迹。
	if pose.DotTrailAlpha > 0.02 && pose.DotTrailEnd > pose.DotTrailStart+1 {
		drawPebbleWritingTrail(painter, path, xf, compact, pose, col)
	}

	// 前景伴随圆点 / listening 声波脉动 / done 双四角星芒。
	if pose.DotForeground >= 0.5 && pose.DotAlpha > 0.01 {
		drawPebbleCompanionDot(painter, path, xf, compact, dotScale, pose, col, true)
	}
}

func drawPebbleShadow(painter *ui.Painter, path *ui.Path, xf bodyXform, pose Pose, shadow s.Color) {
	cx, cy := xf.worldPt(56+pose.BodyX*0.42, 102)
	rx, ry := 29*pose.GroundScale*xf.unit, 3.2*pose.GroundScale*xf.unit
	appendEllipse(path.Reset(), cx, cy, rx, ry)
	painter.FillPath(path, shadow.Alpha(0.55*pose.GroundAlpha))
	appendEllipse(path.Reset(), cx, cy, rx*0.62, ry*0.62)
	painter.FillPath(path, shadow.Alpha(0.65*pose.GroundAlpha))
}

func drawPebbleWritingBaseline(painter *ui.Painter, path *ui.Path, xf bodyXform, pose Pose, col ResolvedColors) {
	x0, y0 := xf.worldPt(22, 100)
	x1, y1 := xf.worldPt(90, 100)
	path.Reset().Cap(ui.RoundCap).MoveTo(x0, y0).LineTo(x1, y1)
	painter.StrokePath(path, max(float32(1.0), 1.4*xf.unit), col.BodyShade.Alpha(0.24*pose.WritingBaseline))
}

func drawPebbleSoftSheen(painter *ui.Painter, path *ui.Path, xf bodyXform, alpha float32, sheen s.Color) {
	const k = 0.55228475
	cx, cy, rx, ry := float32(44), float32(36.5), float32(11.5), float32(4.2)
	// 逆时针略倾 -22° 的柔光椭圆，贴合卵石左上曲率。
	const cosT, sinT = float32(0.927), float32(-0.375)
	rot := func(lx, ly float32) (float32, float32) {
		return cx + lx*cosT - ly*sinT, cy + lx*sinT + ly*cosT
	}
	p0x, p0y := rot(rx, 0)
	moveToX(path.Reset(), xf, p0x, p0y)
	a1x, a1y := rot(rx, ry*k)
	a2x, a2y := rot(rx*k, ry)
	a3x, a3y := rot(0, ry)
	cubeToX(path, xf, a1x, a1y, a2x, a2y, a3x, a3y)
	a1x, a1y = rot(-rx*k, ry)
	a2x, a2y = rot(-rx, ry*k)
	a3x, a3y = rot(-rx, 0)
	cubeToX(path, xf, a1x, a1y, a2x, a2y, a3x, a3y)
	a1x, a1y = rot(-rx, -ry*k)
	a2x, a2y = rot(-rx*k, -ry)
	a3x, a3y = rot(0, -ry)
	cubeToX(path, xf, a1x, a1y, a2x, a2y, a3x, a3y)
	a1x, a1y = rot(rx*k, -ry)
	a2x, a2y = rot(rx, -ry*k)
	cubeToX(path, xf, a1x, a1y, a2x, a2y, p0x, p0y)
	painter.FillPath(path.Close(), sheen.Alpha(alpha*0.75))
}

func drawPebbleFace(painter *ui.Painter, path *ui.Path, xf bodyXform, compact bool, eyeBoost float32, pose Pose, eyeCol s.Color) {
	// 规格书基准眼心：(47,60)/(73,60) 经水平居中 -4、垂直 -2 -> (43,58)/(69,58)，间距半宽 13.0，胶囊宽 8 高 16。
	faceX, faceY := 56+pose.EyeOffsetX, 58+pose.EyeOffsetY
	halfGap := 13.0 * pose.EyeSpacing * (1 + (eyeBoost-1)*0.12)
	pillW, pillH := 8.0*pose.EyeScaleX*eyeBoost, 16.0*pose.EyeScaleY*(1+(eyeBoost-1)*0.32)

	arcWeight := max(pose.HappyWeight, pose.SleepWeight)
	pillAlpha := clamp01(1 - arcWeight*1.45)
	happyAlpha := clamp01(pose.HappyWeight * 1.25)
	sleepAlpha := clamp01((pose.SleepWeight - 0.15) / 0.85)

	strokeScale := float32(3.6)
	if compact {
		strokeScale = 4.2
	}
	strokeW := max(float32(1.4), strokeScale*eyeBoost*xf.unit)

	for idx, side := range [2]float32{-1, 1} {
		ex, ey := faceX+side*halfGap, faceY
		if pillAlpha > 0.02 {
			drawPillEye(painter, path, xf, ex, ey, pillW, pillH, eyeCol.Alpha(pillAlpha))
		}
		if happyAlpha > 0.02 {
			rx, arch := 5.8*eyeBoost, 7.2*eyeBoost*pose.HappyWeight
			x1, y1 := xf.pt(ex-rx, ey+2.0)
			cx, cy := xf.pt(ex, ey+2.0-arch)
			x2, y2 := xf.pt(ex+rx, ey+2.0)
			path.Reset().Cap(ui.RoundCap).Join(ui.RoundJoin).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW, eyeCol.Alpha(happyAlpha))
		}
		if sleepAlpha > 0.02 {
			rx, dip := 5.4*eyeBoost, 4.2*eyeBoost*sleepAlpha
			x1, y1 := xf.pt(ex-rx, ey-0.4)
			cx, cy := xf.pt(ex, ey-0.4+dip)
			x2, y2 := xf.pt(ex+rx, ey-0.4)
			path.Reset().Cap(ui.RoundCap).Join(ui.RoundJoin).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW*0.92, eyeCol.Alpha(sleepAlpha))
		}
		if pose.WorryWeight > 0.05 {
			bw, by := 5.8*eyeBoost, ey-10.2*(1+(eyeBoost-1)*0.25)
			outerY, innerY := by+2.2*eyeBoost, by-1.6*eyeBoost
			var bx1, by1, bx2, by2 float32
			if idx == 0 {
				bx1, by1 = xf.pt(ex-bw, outerY)
				bx2, by2 = xf.pt(ex+bw*0.72, innerY)
			} else {
				bx1, by1 = xf.pt(ex-bw*0.72, innerY)
				bx2, by2 = xf.pt(ex+bw, outerY)
			}
			path.Reset().Cap(ui.RoundCap).MoveTo(bx1, by1).LineTo(bx2, by2)
			painter.StrokePath(path, max(float32(1.25), strokeW*0.82), eyeCol.Alpha(pose.WorryWeight))
		}
	}
}

func drawPebbleWritingTrail(painter *ui.Painter, path *ui.Path, xf bodyXform, compact bool, pose Pose, col ResolvedColors) {
	y := float32(96.5)
	if compact {
		y = 93.0
	}
	// 将 Pose 的 100 空间 [26..74] 映射到 112 空间 [26..86] 并在紧凑态安全收缩。
	mapX := func(v float32) float32 { return 56 + (v-50)*1.12 }
	x0, y0 := xf.worldPt(mapX(pose.DotTrailStart), y)
	x1, y1 := xf.worldPt(mapX(pose.DotTrailEnd), y)
	cx, cy := xf.worldPt(mapX((pose.DotTrailStart+pose.DotTrailEnd)/2), y+1.2)
	path.Reset().Cap(ui.RoundCap).Dash(0, max(float32(2.5), 4.5*xf.unit), max(float32(1.8), 3.0*xf.unit)).
		MoveTo(x0, y0).QuadTo(cx, cy, x1, y1)
	w := max(float32(1.4), 2.6*xf.unit)
	painter.StrokePath(path, w, col.BodyMid.MixOklab(col.DotAccent, 0.35).Alpha(0.82*pose.DotTrailAlpha))
}

func drawPebbleCompanionDot(
	painter *ui.Painter, path *ui.Path, xf bodyXform, compact bool, dotScale float32, pose Pose, col ResolvedColors, foreground bool,
) {
	// 把 Pose 100 空间坐标安全映射到 112 空间：紧凑态保持圆点位于卵石右上外侧留出清晰空气间隙，既不粘连也不出界。
	clampRatio := float32(1.0)
	if compact {
		clampRatio = 0.94
	}
	vx := 56 + (pose.DotX-50)*1.06*clampRatio
	vy := 58 + (pose.DotY-50)*1.04*clampRatio
	if compact && pose.DotTrailAlpha < 0.05 && pose.ThinkWeight < 0.35 {
		vx = max(vx, 90)
		vy = min(vy, 25)
	}
	cx, cy := xf.worldPt(vx, vy)
	rad := max(float32(1.4), pose.DotRadius*0.92*dotScale*xf.unit)

	dotCol := col.DotBase.MixOklab(col.DotAccent, pose.DotAccentMix)
	if foreground && pose.DotInkMix > 0.01 {
		// 跨额前公转时显露明亮眼色 glint，清晰锐利。
		dotCol = dotCol.MixOklab(col.Eye, pose.DotInkMix*0.92)
	}
	dotCol = dotCol.Alpha(pose.DotAlpha)

	if foreground && pose.DotPulseRing > 0.02 && pose.DotAccentMix > 0.4 {
		ringT := clamp01(pose.DotPulseRing)
		if ringAlpha := (1 - ringT) * 0.52 * pose.DotAlpha; ringAlpha > 0.02 {
			path.Reset().Circle(cx, cy, rad*(1.05+1.05*ringT))
			painter.StrokePath(path, max(float32(0.9), 1.4*xf.unit), col.DotAccent.Alpha(ringAlpha))
		}
	}

	if pose.SparkleWeight > 0.02 {
		dotShrink := clamp01(1 - pose.SparkleWeight*2.2)
		if dotShrink > 0.04 {
			dr := rad * (0.4 + 0.6*dotShrink)
			painter.Fill(ui.Rect{X: cx - dr, Y: cy - dr, W: dr * 2, H: dr * 2}, dotCol.Alpha(dotShrink), dr)
		}
		sp := clamp01((pose.SparkleWeight - 0.20) / 0.80)
		if sp > 0.02 {
			bigR := rad * (0.55 + 1.05*sp)
			drawTwinSparkles(painter, path, cx, cy, bigR, pose.SparkleSpin, sp*pose.DotAlpha, dotCol)
		}
		return
	}

	// thinking 跨额前时加极淡同色柔和光晕以保持与本体区分。
	if foreground && pose.DotInkMix > 0.25 {
		glintR := rad * 0.48
		painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, dotCol, rad)
		painter.Fill(ui.Rect{X: cx - glintR*1.1, Y: cy - glintR*1.1, W: glintR * 1.4, H: glintR * 1.4}, col.Eye.Alpha(0.75*pose.DotAlpha), glintR)
		return
	}
	_ = math.Pi
	painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, dotCol, rad)
}
