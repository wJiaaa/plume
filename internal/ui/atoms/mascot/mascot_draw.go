// mascot_draw.go 实现 AI Mascot 的 16 色调色板与双主题对比配色计算，以及纯 GPU 矢量绘制：
// 柔润鹅卵石本体、体积受光与 form shade、<56px 紧凑大眼、>=56px 接地柔影/书写基线与前后景伴生光点。
package mascot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ResolvedColors 汇总经明暗主题与去饱和调校后的小精灵绘制色组。
type ResolvedColors struct {
	BodyTop, BodyMid, BodyBottom s.Color
	Highlight, Shade, Outline    s.Color
	Eye                          s.Color
	DotBase, DotAccent, DotHalo  s.Color
	GroundShadow                 s.Color
}

func inferDarkMixFromPainter(painter *ui.Painter) float32 {
	wt := painter.Theme()
	if wt == nil || !wt.Background.IsSet() {
		return 0
	}
	return clamp01((0.55 - colorLuminance(wt.Background)) / 0.35)
}

// ResolveColors 根据本体基准色、连续明暗插值 darkMix、主题强调色与去饱和度计算双主题高可读色组。
func ResolveColors(base s.Color, darkMix float32, accent s.Color, desaturate float32) ResolvedColors {
	darkMix, desaturate = clamp01(darkMix), clamp01(desaturate)
	if !base.IsSet() || base.A == 0 {
		base = ColorByName("blue")
	}
	if !accent.IsSet() || accent.A == 0 {
		accent = s.Hex("#339cff")
	}
	white, deep := s.Hex("#ffffff"), s.Hex("#111318")
	body := base.Mix(white, theme.Lerp(0.02, 0.14, darkMix))
	if desaturate > 0 {
		body = desaturateColor(body, desaturate)
	}
	bodyTop := body.Mix(white, theme.Lerp(0.18, 0.22, darkMix))
	bodyBottom := body.Mix(deep, theme.Lerp(0.14, 0.22, darkMix))

	var eye s.Color
	if colorLuminance(body) < 0.26 {
		eye = s.Hex("#f5f7fb")
	} else {
		eye = body.Mix(s.Hex("#121318"), 0.88)
	}

	dotBase := body.Mix(white, theme.Lerp(0.16, 0.28, darkMix))
	dotAccent := accent.Mix(white, theme.Lerp(0.05, 0.18, darkMix))
	if desaturate > 0 {
		dotBase = desaturateColor(dotBase, desaturate)
		dotAccent = desaturateColor(dotAccent, desaturate)
	}
	return ResolvedColors{
		BodyTop: bodyTop, BodyMid: body, BodyBottom: bodyBottom,
		Highlight: white.Alpha(theme.Lerp(0.18, 0.12, darkMix)),
		Shade:     deep.Alpha(theme.Lerp(0.13, 0.20, darkMix)),
		Outline:   deep.Alpha(0.10).Mix(white.Alpha(0.17), darkMix),
		Eye:       eye, DotBase: dotBase, DotAccent: dotAccent,
		DotHalo:      bodyTop.Alpha(theme.Lerp(0.50, 0.42, darkMix)),
		GroundShadow: deep.Alpha(theme.Lerp(0.13, 0.32, darkMix)),
	}
}

func colorLuminance(c s.Color) float32 {
	return (0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)) / 255
}

func desaturateColor(c s.Color, amount float32) s.Color {
	amount = clamp01(amount)
	if amount <= 0 {
		return c
	}
	lum := 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	blend := func(ch uint8) uint8 {
		v := float64(ch)*(1-float64(amount)) + lum*float64(amount)
		return uint8(math.Max(0, math.Min(255, math.Round(v))))
	}
	return s.RGBA(blend(c.R), blend(c.G), blend(c.B), float32(c.A)/255)
}

type drawMetrics struct {
	ox, oy, unit                 float32
	compact                      bool
	eyeBoost, dotBoost, dotClamp float32
	minStroke                    float32
}

func computeDrawMetrics(r ui.Rect) drawMetrics {
	side := min(r.W, r.H)
	compact := side < CompactThreshold
	fitScale, eyeBoost, dotBoost, dotClamp := float32(1.0), float32(1.0), float32(1.0), float32(1.0)
	if compact {
		t := clamp01((CompactThreshold - side) / (CompactThreshold - 16))
		fitScale, eyeBoost, dotBoost, dotClamp = 1+0.17*t, 1+0.34*t, 1+0.22*t, 1-0.08*t
	}
	return drawMetrics{
		ox: r.X + r.W/2, oy: r.Y + r.H/2, unit: (side / 100) * fitScale,
		compact: compact, eyeBoost: eyeBoost, dotBoost: dotBoost, dotClamp: dotClamp, minStroke: 1.45,
	}
}

type bodyXform struct {
	m          drawMetrics
	cx, cy     float32
	cosA, sinA float32
	sx, sy     float32
}

func newBodyXform(m drawMetrics, p Pose) bodyXform {
	rad := float64(p.BodyTilt) * math.Pi / 180
	return bodyXform{
		m: m, cx: 50 + p.BodyX, cy: 52 + p.BodyY,
		cosA: float32(math.Cos(rad)), sinA: float32(math.Sin(rad)),
		sx: p.BodyScaleX, sy: p.BodyScaleY,
	}
}

func (xf bodyXform) pt(vx, vy float32) (float32, float32) {
	dx, dy := (vx-50)*xf.sx, (vy-52)*xf.sy
	rx := dx*xf.cosA - dy*xf.sinA + xf.cx
	ry := dx*xf.sinA + dy*xf.cosA + xf.cy
	return xf.m.ox + (rx-50)*xf.m.unit, xf.m.oy + (ry-50)*xf.m.unit
}

func (m drawMetrics) worldPt(vx, vy float32) (float32, float32) {
	return m.ox + (vx-50)*m.dotClamp*m.unit, m.oy + (vy-50)*m.dotClamp*m.unit
}

func drawMascot(painter *ui.Painter, path *ui.Path, r ui.Rect, pose Pose, col ResolvedColors, darkMix float32) {
	if r.W <= 1 || r.H <= 1 {
		return
	}
	m := computeDrawMetrics(r)
	xf := newBodyXform(m, pose)

	if !m.compact {
		if pose.GroundAlpha > 0.01 {
			drawGroundShadow(painter, path, m, pose, col.GroundShadow)
		}
		if pose.WritingBaseline > 0.02 {
			drawWritingBaseline(painter, path, m, pose, col)
		}
	}
	if pose.DotForeground < 0.5 && pose.DotAlpha > 0.01 {
		drawCompanionDot(painter, path, m, pose, col, false)
	}
	drawPebbleBody(painter, path, xf, pose.BodyAlpha, col, darkMix)
	drawFace(painter, path, xf, m, pose, col.Eye.Alpha(pose.BodyAlpha))
	if pose.DotTrailAlpha > 0.02 && pose.DotTrailEnd > pose.DotTrailStart+1 {
		drawWritingTrail(painter, path, m, pose, col)
	}
	if pose.DotForeground >= 0.5 && pose.DotAlpha > 0.01 {
		drawCompanionDot(painter, path, m, pose, col, true)
	}
}

func drawGroundShadow(painter *ui.Painter, path *ui.Path, m drawMetrics, pose Pose, shadow s.Color) {
	cx, cy := m.worldPt(50+pose.BodyX*0.45, 92.5)
	rx, ry := 23*pose.GroundScale*m.unit, 3.4*pose.GroundScale*m.unit
	appendEllipse(path.Reset(), cx, cy, rx, ry)
	painter.FillPath(path, shadow.Alpha(0.50*pose.GroundAlpha))
	appendEllipse(path.Reset(), cx, cy, rx*0.62, ry*0.60)
	painter.FillPath(path, shadow.Alpha(0.65*pose.GroundAlpha))
}

func drawWritingBaseline(painter *ui.Painter, path *ui.Path, m drawMetrics, pose Pose, col ResolvedColors) {
	x0, y0 := m.worldPt(22, 90.0)
	x1, y1 := m.worldPt(78, 90.0)
	path.Reset().Cap(ui.RoundCap).MoveTo(x0, y0).LineTo(x1, y1)
	painter.StrokePath(path, max(float32(1.0), 1.35*m.unit), col.Outline.Alpha(1.15*pose.WritingBaseline))
}

func drawPebbleBody(painter *ui.Painter, path *ui.Path, xf bodyXform, alpha float32, col ResolvedColors, darkMix float32) {
	buildPebbleOutline(path.Reset(), xf)
	painter.FillPathGradient(path, ui.LinearGradient{
		From: col.BodyTop.Alpha(alpha), To: col.BodyBottom.Alpha(alpha), Angle: 158, Oklab: true,
	})
	buildPebbleHighlight(path.Reset(), xf, 1.0)
	painter.FillPath(path, col.Highlight.Alpha(alpha*0.65))
	buildPebbleHighlight(path.Reset(), xf, 0.62)
	painter.FillPath(path, col.Highlight.Alpha(alpha*0.85))
	buildPebbleBottomShade(path.Reset(), xf)
	painter.FillPath(path, col.Shade.Alpha(alpha))
	buildPebbleOutline(path.Reset(), xf)
	painter.StrokePath(path, max(float32(0.75), xf.m.unit*1.1), col.Outline.Alpha(alpha*(0.85+0.15*darkMix)))
}

func buildPebbleOutline(path *ui.Path, xf bodyXform) {
	moveToX(path, xf, 50, 24)
	cubeToX(path, xf, 67, 24, 81, 34, 82, 51)
	cubeToX(path, xf, 83, 68, 70, 81, 50, 81)
	cubeToX(path, xf, 30, 81, 17, 68, 18, 51)
	cubeToX(path, xf, 19, 34, 33, 24, 50, 24)
	path.Close()
}

func buildPebbleHighlight(path *ui.Path, xf bodyXform, k float32) {
	s := func(x, y float32) (float32, float32) { return 47 + (x-47)*k, 34 + (y-34)*k }
	x0, y0 := s(31, 33)
	moveToX(path, xf, x0, y0)
	a1, b1 := s(38, 26)
	a2, b2 := s(57, 26)
	a3, b3 := s(65, 33)
	cubeToX(path, xf, a1, b1, a2, b2, a3, b3)
	a1, b1 = s(68, 37)
	a2, b2 = s(60, 42)
	a3, b3 = s(47, 40)
	cubeToX(path, xf, a1, b1, a2, b2, a3, b3)
	a1, b1 = s(35, 39)
	a2, b2 = s(27, 37)
	cubeToX(path, xf, a1, b1, a2, b2, x0, y0)
	path.Close()
}

func buildPebbleBottomShade(path *ui.Path, xf bodyXform) {
	moveToX(path, xf, 24, 66)
	cubeToX(path, xf, 34, 75, 66, 75, 76, 66)
	cubeToX(path, xf, 71, 78, 61, 81, 50, 81)
	cubeToX(path, xf, 39, 81, 29, 78, 24, 66)
	path.Close()
}

func cubeToX(path *ui.Path, xf bodyXform, x1, y1, x2, y2, x3, y3 float32) {
	c1x, c1y := xf.pt(x1, y1)
	c2x, c2y := xf.pt(x2, y2)
	px, py := xf.pt(x3, y3)
	path.CubeTo(c1x, c1y, c2x, c2y, px, py)
}

func drawFace(painter *ui.Painter, path *ui.Path, xf bodyXform, m drawMetrics, pose Pose, eyeCol s.Color) {
	faceX, faceY := 50+pose.EyeOffsetX, 50+pose.EyeOffsetY
	halfGap := 10.6 * pose.EyeSpacing * (1 + (m.eyeBoost-1)*0.42)
	pillW, pillH := 6.6*pose.EyeScaleX*m.eyeBoost, 12.6*pose.EyeScaleY*m.eyeBoost

	arcWeight := max(pose.HappyWeight, pose.SleepWeight)
	pillAlpha := clamp01(1 - arcWeight*1.45)
	happyAlpha := clamp01(pose.HappyWeight * 1.25)
	sleepAlpha := clamp01((pose.SleepWeight - 0.15) / 0.85)
	strokeScale := float32(2.9)
	if m.compact {
		strokeScale = 3.25
	}
	strokeW := max(m.minStroke, strokeScale*m.eyeBoost*m.unit)

	for idx, side := range [2]float32{-1, 1} {
		ex, ey := faceX+side*halfGap, faceY
		if pillAlpha > 0.02 {
			drawPillEye(painter, path, xf, ex, ey, pillW, pillH, eyeCol.Alpha(pillAlpha))
		}
		if happyAlpha > 0.02 {
			rx, arch := 4.8*m.eyeBoost, 5.5*m.eyeBoost*pose.HappyWeight
			x1, y1 := xf.pt(ex-rx, ey+1.6)
			cx, cy := xf.pt(ex, ey+1.6-arch)
			x2, y2 := xf.pt(ex+rx, ey+1.6)
			path.Reset().Cap(ui.RoundCap).Join(ui.RoundJoin).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW, eyeCol.Alpha(happyAlpha))
		}
		if sleepAlpha > 0.02 {
			rx, dip := 4.4*m.eyeBoost, 3.6*m.eyeBoost*sleepAlpha
			x1, y1 := xf.pt(ex-rx, ey-0.4)
			cx, cy := xf.pt(ex, ey-0.4+dip)
			x2, y2 := xf.pt(ex+rx, ey-0.4)
			path.Reset().Cap(ui.RoundCap).Join(ui.RoundJoin).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW*0.92, eyeCol.Alpha(sleepAlpha))
		}
		if pose.WorryWeight > 0.05 {
			bw, by := 5.0*m.eyeBoost, ey-8.2*m.eyeBoost
			outerY, innerY := by+1.8*m.eyeBoost, by-1.5*m.eyeBoost
			var bx1, by1, bx2, by2 float32
			if idx == 0 {
				bx1, by1 = xf.pt(ex-bw, outerY)
				bx2, by2 = xf.pt(ex+bw*0.75, innerY)
			} else {
				bx1, by1 = xf.pt(ex-bw*0.75, innerY)
				bx2, by2 = xf.pt(ex+bw, outerY)
			}
			path.Reset().Cap(ui.RoundCap).MoveTo(bx1, by1).LineTo(bx2, by2)
			painter.StrokePath(path, max(m.minStroke*0.9, strokeW*0.85), eyeCol.Alpha(pose.WorryWeight))
		}
	}
}

func drawPillEye(painter *ui.Painter, path *ui.Path, xf bodyXform, cx, cy, w, h float32, col s.Color) {
	hw, hh := max(float32(1.3), w)/2, max(float32(1.3), h)/2
	r := min(hw, hh)
	kr := r * 0.55228475
	moveToX(path.Reset(), xf, cx-hw+r, cy-hh)
	lineToX(path, xf, cx+hw-r, cy-hh)
	cubeToX(path, xf, cx+hw-r+kr, cy-hh, cx+hw, cy-hh+r-kr, cx+hw, cy-hh+r)
	lineToX(path, xf, cx+hw, cy+hh-r)
	cubeToX(path, xf, cx+hw, cy+hh-r+kr, cx+hw-r+kr, cy+hh, cx+hw-r, cy+hh)
	lineToX(path, xf, cx-hw+r, cy+hh)
	cubeToX(path, xf, cx-hw+r-kr, cy+hh, cx-hw, cy+hh-r+kr, cx-hw, cy+hh-r)
	lineToX(path, xf, cx-hw, cy-hh+r)
	cubeToX(path, xf, cx-hw, cy-hh+r-kr, cx-hw+r-kr, cy-hh, cx-hw+r, cy-hh)
	painter.FillPath(path.Close(), col)
}

func moveToX(path *ui.Path, xf bodyXform, x, y float32) {
	px, py := xf.pt(x, y)
	path.MoveTo(px, py)
}

func lineToX(path *ui.Path, xf bodyXform, x, y float32) {
	px, py := xf.pt(x, y)
	path.LineTo(px, py)
}

func drawWritingTrail(painter *ui.Painter, path *ui.Path, m drawMetrics, pose Pose, col ResolvedColors) {
	const y = float32(87.0)
	x0, y0 := m.worldPt(pose.DotTrailStart, y)
	x1, y1 := m.worldPt(pose.DotTrailEnd, y)
	cx, cy := m.worldPt((pose.DotTrailStart+pose.DotTrailEnd)/2, y+1.2)
	path.Reset().Cap(ui.RoundCap).MoveTo(x0, y0).QuadTo(cx, cy, x1, y1)
	w := max(float32(1.3), 2.2*m.dotBoost*m.unit)
	painter.StrokePath(path, w, col.Eye.Mix(col.DotAccent, 0.42).Alpha(0.76*pose.DotTrailAlpha))
}

func drawCompanionDot(painter *ui.Painter, path *ui.Path, m drawMetrics, pose Pose, col ResolvedColors, foreground bool) {
	cx, cy := m.worldPt(pose.DotX, pose.DotY)
	rad := max(float32(1.2), pose.DotRadius*m.dotBoost*m.unit)
	dotCol := col.DotBase.Mix(col.DotAccent, pose.DotAccentMix)
	if foreground && pose.DotInkMix > 0.01 {
		dotCol = dotCol.Mix(col.Eye, pose.DotInkMix)
	}
	dotCol = dotCol.Alpha(pose.DotAlpha)

	if foreground && pose.DotPulseRing > 0.02 && pose.DotAccentMix > 0.4 {
		ringT := clamp01(pose.DotPulseRing)
		if ringAlpha := (1 - ringT) * 0.55 * pose.DotAlpha; ringAlpha > 0.02 {
			path.Reset().Circle(cx, cy, rad*(1.05+1.15*ringT))
			painter.StrokePath(path, max(float32(0.9), 1.35*m.unit), col.DotAccent.Alpha(ringAlpha))
		}
	}
	// 平滑由小圆点收束再由锋利内凹四角星芒绽放，避免中途出现棱角菱形方块。
	if pose.SparkleWeight > 0.02 {
		dotScale := clamp01(1 - pose.SparkleWeight*2.2)
		if dotScale > 0.04 {
			dr := rad * (0.45 + 0.55*dotScale)
			painter.Fill(ui.Rect{X: cx - dr, Y: cy - dr, W: dr * 2, H: dr * 2}, dotCol.Alpha(dotScale), dr)
		}
		sp := clamp01((pose.SparkleWeight - 0.22) / 0.78)
		if sp > 0.02 {
			outerR := rad * (0.42 + 0.92*sp)
			innerR := outerR * 0.22
			buildSparklePath(path.Reset(), cx, cy, outerR, innerR, pose.SparkleSpin)
			if foreground {
				painter.StrokePath(path, max(float32(0.8), 1.0*m.unit), col.DotHalo.Alpha(0.55*sp*pose.DotAlpha))
			}
			painter.FillPath(path, dotCol.Alpha(sp))
		}
		return
	}
	if foreground && pose.DotInkMix > 0.2 {
		haloR := rad + max(float32(0.7), 1.0*m.unit)
		painter.Fill(ui.Rect{X: cx - haloR, Y: cy - haloR, W: haloR * 2, H: haloR * 2}, col.DotHalo.Alpha(pose.DotInkMix*pose.DotAlpha), haloR)
	}
	painter.Fill(ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}, dotCol, rad)
}

func buildSparklePath(path *ui.Path, cx, cy, outerR, innerR, spinDeg float32) {
	base := float64(spinDeg) * math.Pi / 180
	for i := 0; i < 4; i++ {
		a0 := base + float64(i)*math.Pi/2 - math.Pi/2
		aMid, a1 := a0+math.Pi/4, a0+math.Pi/2
		x0, y0 := cx+outerR*float32(math.Cos(a0)), cy+outerR*float32(math.Sin(a0))
		mx, my := cx+innerR*float32(math.Cos(aMid)), cy+innerR*float32(math.Sin(aMid))
		x1, y1 := cx+outerR*float32(math.Cos(a1)), cy+outerR*float32(math.Sin(a1))
		if i == 0 {
			path.MoveTo(x0, y0)
		}
		path.QuadTo(mx, my, x1, y1)
	}
	path.Close()
}

func appendEllipse(path *ui.Path, cx, cy, rx, ry float32) {
	const k = 0.55228475
	path.MoveTo(cx+rx, cy)
	path.CubeTo(cx+rx, cy+ry*k, cx+rx*k, cy+ry, cx, cy+ry)
	path.CubeTo(cx-rx*k, cy+ry, cx-rx, cy+ry*k, cx-rx, cy)
	path.CubeTo(cx-rx, cy-ry*k, cx-rx*k, cy-ry, cx, cy-ry)
	path.CubeTo(cx+rx*k, cy-ry, cx+rx, cy-ry*k, cx+rx, cy)
	path.Close()
}
