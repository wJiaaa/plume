// slide_draw.go 实现液态玻璃滑动确认控件的纯 ui.Painter 轨道、微光文字、光学折射圆球与矢量图标绘制。
package onboarding

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/theme"
)

func drawSlideControl(painter *ui.Painter, r ui.Rect, pal glassPalette, st *SlideState, spec slideSpec, lensVals, shimmerVals *shader.Values) {
	reduced := spec.peekReduced()
	label := spec.peekLabel()
	pendingLabel := spec.peekPending()
	trackW, trackH, scaleRatio, pad, thumbD, _ := slideGeometry(spec.peekMaxWidth())

	trackRect := ui.Rect{X: r.X + slideSpill, Y: r.Y + slideSpill, W: trackW, H: trackH}
	collapse := float32(clamp64(st.Collapse.X, 0, 1))
	thumbCenterX := trackRect.X + pad + thumbD*0.5 + float32(st.Pos.X)
	thumbCenterY := trackRect.Y + trackH*0.5
	if collapse > 0.001 {
		finalX := trackRect.X + trackW*0.58
		thumbCenterX = theme.Lerp(thumbCenterX, finalX, collapse)
	}
	st.ThumbCenter = ui.Point{X: thumbCenterX, Y: thumbCenterY}

	// 1. 轨道底床（带收拢收缩与拖拽膜鼓包）
	bedW := theme.Lerp(trackW, thumbD+2*pad, collapse)
	bedX := trackRect.X
	if collapse > 0.001 {
		bedX = theme.Lerp(trackRect.X, thumbCenterX-bedW*0.5, collapse)
	}
	bedRect := ui.Rect{X: bedX, Y: trackRect.Y, W: bedW, H: trackH}
	bedAlpha := 1.0 - collapse*0.92
	if bedAlpha > 0.01 {
		drawTrackBed(painter, bedRect, thumbCenterX, float32(st.Membrane.X), float32(st.Pos.V), trackH, pal.TrackBed.Alpha(bedAlpha), bedAlpha, pal.DarkMix)
	}

	// 2. 轨道提示文字 + 2.0s 微光扫射（放置在玻璃球下方，使球体滑过时能真正折射扭曲文字）
	labelFade := 1.0 - clamp32(collapse*2.4, 0, 1)
	if labelFade > 0.01 && label != "" {
		drawShimmerLabel(painter, trackRect, thumbD+pad*2, label, 20*scaleRatio, labelFade, reduced, pal, shimmerVals)
	}

	// 3. Pending/Success 态在圆球左侧滑入 "Opening" / "正在开启"
	if collapse > 0.15 && pendingLabel != "" {
		openAlpha := clamp32((collapse-0.15)/0.65, 0, 1)
		slideOff := (1.0 - openAlpha) * 14 * scaleRatio
		fontSz := 18 * scaleRatio
		layout := painter.ShapeText(pendingLabel, s.FontSize(fontSz), 0)
		tx := thumbCenterX - thumbD*0.5 - 18*scaleRatio - layout.Width - slideOff
		ty := thumbCenterY - layout.Height*0.5
		painter.Text(layout, tx, ty, pal.InkMuted.Alpha(openAlpha))
	}

	// 4. 光学液态玻璃圆球（GPU 走 lensShader，软件后端走高保真矢量兜底）
	drawGlassThumb(painter, thumbCenterX, thumbCenterY, thumbD, st, pal, lensVals)

	// 5. 球内图标：箭头 Chevron -> 旋转加载环 Spinner -> 亮蓝背景白色对勾 Check
	drawThumbIcons(painter, thumbCenterX, thumbCenterY, 32*scaleRatio, st, pal)
}

func drawGlassThumb(painter *ui.Painter, cx, cy, thumbD float32, st *SlideState, pal glassPalette, lensVals *shader.Values) {
	pc := clamp64(st.Press.X, 0, 1)
	pSwell := clamp64(st.Press.X, -0.12, 1.15)
	frost := 1.0 - pc
	speed := clamp64(math.Abs(st.Pos.V)/(22.0*float64(thumbD)), 0, 1)
	stretchX := (1.0 + 0.20*speed) * (1.0 - st.Squash) * (1.0 + 0.12*st.PopX.X)
	stretchY := (1.0 - 0.12*speed) * (1.0 + 0.60*st.Squash) * (1.0 + 0.12*st.PopY.X)
	hx := float32(float64(thumbD) * 0.5 * (1.0 + 0.12*pSwell) * stretchX)
	hy := float32(float64(thumbD) * 0.5 * (1.0 + 0.12*pSwell) * stretchY)
	unit := float64(thumbD) / 80.0
	bevel := float32(lerp64(33.6, 55.8, pc) * unit)
	refract := float32(lerp64(6.0, 37.0, pc) * 0.9 * lerp64(0.06, 1.0, pc) * unit)
	magnify := float32(0.12 * pc)
	dispersion := float32(0.12 * pc)
	shadowAmt := float32(0.16 * lerp64(0.62, 1.0, pc))
	shadowSoft := float32(28.0 * lerp64(0.65, 1.0, pc) * unit)
	shadowOff := float32(16.0 * lerp64(0.55, 1.0, pc) * unit)
	blurSigma := float32(lerp64(0.55, 3.6, frost) * unit)
	dissolve := float32(clamp64(st.Dissolve.X, 0, 1))

	lensBox := ui.Rect{
		X: cx - hx - slideSpill,
		Y: cy - hy - slideSpill,
		W: (hx + slideSpill) * 2,
		H: (hy + slideSpill) * 2,
	}
	if painter.Accelerated() {
		lensVals.
			Vec2(lensCenter, hx+slideSpill, hy+slideSpill).
			Vec2(lensHalfSize, hx, hy).
			Float(lensRadius, min(hx, hy)).
			Float(lensBevel, bevel).
			Float(lensRefract, refract).
			Float(lensMagnify, magnify).
			Float(lensDispersion, dispersion).
			Float(lensFrost, float32(frost)).
			Float(lensDissolve, dissolve).
			Float(lensRim, 0.58).
			Float(lensInner, 0.11).
			Float(lensCaustic, 0.09).
			Float(lensLightFlash, float32(st.Flash)).
			Float(lensShadowAmt, shadowAmt).
			Float(lensShadowSoft, shadowSoft).
			Float(lensShadowOff, shadowOff).
			Float(lensDarkMix, pal.DarkMix).
			Color(lensTintColor, pal.ThumbTint).
			Color(lensFillColor, pal.Brand)
		lensShader.Draw(painter, lensBox, shader.Options{
			Values:       lensVals,
			BackdropBlur: blurSigma,
		})
		return
	}
	drawSoftwareGlassThumb(painter, cx, cy, hx, hy, dissolve, float32(frost), pal)
}

func drawTrackBed(painter *ui.Painter, bed ui.Rect, thumbCX, membrane, vel, trackH float32, fill s.Color, alpha, darkMix float32) {
	if bed.W <= 0 || bed.H <= 0 {
		return
	}
	rad := bed.H * 0.5
	painter.Fill(bed, fill, rad)
	rimCol := s.RGBA(0, 0, 0, 14.0/255.0).Mix(s.RGBA(255, 255, 255, 26.0/255.0), clamp32(darkMix, 0, 1)).Alpha(alpha)
	painter.Border(bed, rimCol, 1, rad)
	if membrane > 0.02 && bed.W > bed.H*1.2 {
		spdBoost := 1.0 + 0.8*clamp32(float32(math.Abs(float64(vel)))/900.0, 0, 1)
		bulgeH := trackH * 0.043 * membrane * spdBoost
		bulgeW := trackH * 1.35
		cx := clamp32(thumbCX, bed.X+rad, bed.X+bed.W-rad)
		bulgeRect := ui.Rect{X: cx - bulgeW*0.5, Y: bed.Y - bulgeH, W: bulgeW, H: bed.H + bulgeH*2}
		painter.Fill(bulgeRect, fill.Alpha(0.55), bulgeRect.H*0.5)
	}
}

func drawShimmerLabel(painter *ui.Painter, track ui.Rect, leftPad float32, text string, fontSize, alpha float32, reduced bool, lp glassPalette, vals *shader.Values) {
	layout := painter.ShapeText(text, s.FontSize(fontSize), 0)
	tw, th := layout.Width, layout.Height
	areaX := track.X + leftPad
	areaW := max(float32(1), track.W-leftPad-16)
	tx := areaX + max(float32(0), (areaW-tw)*0.5)
	ty := track.Y + (track.H-th)*0.5
	baseCol := s.RGB(154, 154, 162).Mix(s.RGB(122, 126, 138), lp.DarkMix).Alpha(alpha)
	litCol := lp.Ink.Alpha(alpha)

	if reduced || !painter.Accelerated() {
		painter.Text(layout, tx, ty, baseCol)
		return
	}
	ms := math.Mod(float64(painter.Now().UnixMilli()), 2000.0)
	if ms < 0 {
		ms += 2000.0
	}
	phase := float32(ms / 2000.0)
	vals.Color(shimmerBase, baseCol).Color(shimmerLit, litCol).
		Float(shimmerPhase, phase).Float(shimmerBandW, max(float32(64), tw*0.42))
	shimmerShader.Fill(painter, ui.Rect{X: tx, Y: ty, W: max(tw, 1), H: max(th, 1)}, shader.Options{Values: vals}, func() {
		painter.Text(layout, tx, ty, baseCol)
	})
}

func drawSoftwareGlassThumb(painter *ui.Painter, cx, cy, hx, hy, dissolve, frost float32, lp glassPalette) {
	rad := min(hx, hy)
	shRect := ui.Rect{X: cx - hx, Y: cy - hy + 5, W: hx * 2, H: hy * 2}
	painter.Fill(shRect, s.RGBA(0, 0, 0, 22.0/255.0), rad)
	body := ui.Rect{X: cx - hx, Y: cy - hy, W: hx * 2, H: hy * 2}
	fill := lp.ThumbTint.Alpha(theme.Lerp(0.74, 0.96, frost)).Mix(lp.Brand, dissolve)
	painter.Fill(body, fill, rad)
	rimCol := s.RGBA(255, 255, 255, 210.0/255.0).Mix(s.RGBA(255, 255, 255, 130.0/255.0), dissolve)
	painter.Border(body, rimCol, 1.5, rad)
	painter.Border(body, lp.BorderHi, 0.75, rad)
}

func drawThumbIcons(painter *ui.Painter, cx, cy, size float32, st *SlideState, lp glassPalette) {
	spinA := float32(clamp64(st.Spin.X, 0, 1))
	morphA := float32(clamp64(st.Morph.X, 0, 1))
	chevronA := clamp32(1.0-spinA-morphA, 0, 1)
	strokeW := max(float32(2.0), size*(2.25/24.0))
	iconInk := s.RGB(23, 23, 23).Mix(s.RGB(242, 244, 248), lp.DarkMix)

	if chevronA > 0.02 {
		u := size / 24.0
		ox, oy := cx-size*0.5, cy-size*0.5
		p := (&ui.Path{}).
			MoveTo(ox+9.5*u, oy+5.5*u).
			LineTo(ox+16.0*u, oy+12.0*u).
			LineTo(ox+9.5*u, oy+18.5*u).
			Cap(ui.RoundCap).Join(ui.RoundJoin)
		painter.StrokePath(p, strokeW, iconInk.Alpha(chevronA))
	}

	if spinA > 0.02 {
		rad := size * (9.0 / 24.0)
		ms := math.Mod(float64(painter.Now().UnixMilli()), 800.0)
		if ms < 0 {
			ms += 800.0
		}
		start := float32(ms / 800.0)
		circum := float32(2 * math.Pi * float64(rad))
		arcLen := circum * 0.74
		arc := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-start*circum, arcLen, circum-arcLen)
		painter.StrokePath(arc, strokeW, iconInk.Alpha(spinA))
	}

	if morphA > 0.02 {
		u := size / 24.0
		ox, oy := cx-size*0.5, cy-size*0.5
		p0x, p0y := ox+4.5*u, oy+12.75*u
		p1x, p1y := ox+10.5*u, oy+18.75*u
		p2x, p2y := ox+19.5*u, oy+5.25*u
		prog := clamp32(morphA, 0, 1)
		path := (&ui.Path{}).MoveTo(p0x, p0y).Cap(ui.RoundCap).Join(ui.RoundJoin)
		if prog <= 0.40 {
			k := prog / 0.40
			path.LineTo(theme.Lerp(p0x, p1x, k), theme.Lerp(p0y, p1y, k))
		} else {
			k := (prog - 0.40) / 0.60
			path.LineTo(p1x, p1y)
			path.LineTo(theme.Lerp(p1x, p2x, k), theme.Lerp(p1y, p2y, k))
		}
		painter.StrokePath(path, strokeW*1.08, s.RGB(255, 255, 255).Alpha(clamp32(morphA*1.3, 0, 1)))
	}
}
