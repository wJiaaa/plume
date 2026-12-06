// slide_view.go 渲染 1:1 复刻 GlassSlideToConfirm 的胶囊轨道、膜鼓包、2s 微光文字、实时折射玻璃圆球与箭头/加载环/对勾矢量图标。
package liquidglass

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// SlideSpec 定义液态玻璃滑动确认控件的展示文案与回调。
type SlideSpec struct {
	Key          string
	Label        string // 轨道提示文字（如 "滑动开启 Plume" / "Slide to explore"）
	PendingLabel string // 收拢态左侧文字（如 "正在开启" / "Opening"）
	MaxWidth     float32
	Reduced      bool
	OnSweepStart func(origin ui.Point)
}

// BuildSlideToConfirm 构建 384x96px（窄窗等比自适应）液态玻璃滑动确认控件。
func BuildSlideToConfirm(c *ui.Context, lp Palette, st *SlideState, spec SlideSpec) {
	if st == nil {
		return
	}
	trackW := slideDefaultW
	if spec.MaxWidth > 0 && spec.MaxWidth < trackW {
		trackW = max(float32(280), spec.MaxWidth)
	}
	scaleRatio := trackW / slideDefaultW
	trackH := float32(math.Round(float64(slideDefaultH * scaleRatio)))
	pad := max(float32(3), slidePad*scaleRatio)
	thumbD := trackH - 2*pad
	travel := float64(trackW - trackH)

	now := c.Now()
	animating, triggerSweep := st.Step(now, travel, spec.Reduced)
	if animating || st.Phase == SlideIdle {
		// 空闲态 Shimmer 微光扫射与周期轻推仍需平滑动画帧；Reduced 模式下空闲不请求动画。
		if !spec.Reduced || animating {
			c.AnimationFrame()
		}
	}

	// 外层为液态玻璃扩展渲染留出 28px 溢出空间，避免阴影与折射边缘被裁剪。
	const spill float32 = 28
	host := ui.Box(c.Key(spec.Key)).
		Size(trackW+2*spill, trackH+2*spill).
		Shrink(0).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(spec.Label).
		Bind(&st.Handle)

	// 遵循 MyGo Dragged() 0px 契约与 PressCanceled() 清态红线。
	dx, _, held := host.Dragged()
	if host.PressCanceled() {
		st.CancelDrag(now)
	} else if held {
		if !st.Dragging && st.Phase == SlideIdle {
			st.BeginDrag(now)
		}
		st.UpdateDrag(float64(dx), travel, now)
	} else if st.Dragging {
		st.EndDrag(travel, now)
	}

	if triggerSweep && spec.OnSweepStart != nil {
		spec.OnSweepStart(st.ThumbCenter)
	}

	lensVals := *ui.Local(host, "lg-lens-vals", LensShader.NewValues)
	shimmerVals := *ui.Local(host, "lg-shimmer-vals", ShimmerShader.NewValues)

	host.Draw(func(painter *ui.Painter, r ui.Rect) {
		trackRect := ui.Rect{X: r.X + spill, Y: r.Y + spill, W: trackW, H: trackH}
		collapse := float32(Clamp64(st.Collapse.X, 0, 1))
		thumbCenterX := trackRect.X + pad + thumbD*0.5 + float32(st.Pos.X)
		thumbCenterY := trackRect.Y + trackH*0.5
		// 收拢时把玻璃球体居中到轨道中心（或沿右侧保持平滑衔接）
		if collapse > 0.001 {
			finalX := trackRect.X + trackW*0.58
			thumbCenterX = Lerp32(thumbCenterX, finalX, collapse)
		}
		st.ThumbCenter = ui.Point{X: thumbCenterX, Y: thumbCenterY}

		// 1. 轨道底床（带收拢收缩与拖拽膜鼓包）
		bedW := Lerp32(trackW, thumbD+2*pad, collapse)
		bedX := trackRect.X
		if collapse > 0.001 {
			bedX = Lerp32(trackRect.X, thumbCenterX-bedW*0.5, collapse)
		}
		bedRect := ui.Rect{X: bedX, Y: trackRect.Y, W: bedW, H: trackH}
		bedAlpha := 1.0 - collapse*0.92
		if bedAlpha > 0.01 {
			bedCol := ui.Color{
				R: lp.TrackBed.R,
				G: lp.TrackBed.G,
				B: lp.TrackBed.B,
				A: uint8(math.Round(float64(lp.TrackBed.A) * float64(bedAlpha))),
			}
			drawTrackBed(painter, bedRect, thumbCenterX, float32(st.Membrane.X), float32(st.Pos.V), trackH, bedCol, bedAlpha, lp.DarkMix)
		}

		// 2. 轨道提示文字 + 2.0s 微光扫射（放置在玻璃球下方，使球体滑过时能真正折射扭曲文字！）
		labelFade := 1.0 - Clamp32(collapse*2.4, 0, 1)
		if labelFade > 0.01 && spec.Label != "" {
			drawShimmerLabel(painter, trackRect, thumbD+pad*2, spec.Label, 20*scaleRatio, labelFade, spec.Reduced, lp, shimmerVals)
		}

		// 3. Pending/Success 态在圆球左侧滑入 "Opening" / "正在开启"
		if collapse > 0.15 && spec.PendingLabel != "" {
			openAlpha := Clamp32((collapse-0.15)/0.65, 0, 1)
			slideOff := (1.0 - openAlpha) * 14 * scaleRatio
			fontSz := 18 * scaleRatio
			tw, th := painter.MeasureText(0, ui.Span{Text: spec.PendingLabel, Size: fontSz})
			tx := thumbCenterX - thumbD*0.5 - 18*scaleRatio - tw - slideOff
			ty := thumbCenterY - th*0.5
			painter.Text(tx, ty, spec.PendingLabel, fontSz, lp.InkMuted.Alpha(openAlpha))
		}

		// 4. 计算液态玻璃圆球动态形变与光学参数（1:1 复刻 glass-slide-to-confirm.tsx）
		pc := Clamp64(st.Press.X, 0, 1)
		pSwell := Clamp64(st.Press.X, -0.12, 1.15)
		frost := 1.0 - pc
		speed := Clamp64(math.Abs(st.Pos.V)/(22.0*float64(thumbD)), 0, 1)
		stretchX := (1.0 + 0.20*speed) * (1.0 - st.Squash) * (1.0 + 0.12*st.PopX.X)
		stretchY := (1.0 - 0.12*speed) * (1.0 + 0.60*st.Squash) * (1.0 + 0.12*st.PopY.X)
		hx := float32(float64(thumbD) * 0.5 * (1.0 + 0.12*pSwell) * stretchX)
		hy := float32(float64(thumbD) * 0.5 * (1.0 + 0.12*pSwell) * stretchY)
		unit := float64(thumbD) / 80.0
		bevel := float32(Lerp64(33.6, 55.8, pc) * unit)
		refract := float32(Lerp64(6.0, 37.0, pc) * 0.9 * Lerp64(0.06, 1.0, pc) * unit)
		magnify := float32(0.12 * pc)
		dispersion := float32(0.12 * pc)
		shadowAmt := float32(0.16 * Lerp64(0.62, 1.0, pc))
		shadowSoft := float32(28.0 * Lerp64(0.65, 1.0, pc) * unit)
		shadowOff := float32(16.0 * Lerp64(0.55, 1.0, pc) * unit)
		blurSigma := float32(Lerp64(0.55, 3.6, frost) * unit)
		dissolve := float32(Clamp64(st.Dissolve.X, 0, 1))

		// 5. 绘制真实光学液态玻璃圆球（GPU 走 LensShader，软件后端走高保真矢量兜底）
		lensBox := ui.Rect{
			X: thumbCenterX - hx - spill,
			Y: thumbCenterY - hy - spill,
			W: (hx + spill) * 2,
			H: (hy + spill) * 2,
		}
		if painter.Accelerated() {
			lensVals.
				Vec2(lensCenter, hx+spill, hy+spill).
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
				Float(lensDarkMix, lp.DarkMix).
				Color(lensTintColor, lp.ThumbTint).
				Color(lensFillColor, lp.Brand)
			LensShader.Draw(painter, lensBox, shader.Options{
				Values:       lensVals,
				BackdropBlur: blurSigma,
			})
		} else {
			drawSoftwareGlassThumb(painter, thumbCenterX, thumbCenterY, hx, hy, dissolve, float32(frost), lp)
		}

		// 6. 绘制球内图标：箭头 Chevron -> 旋转加载环 Spinner -> 亮蓝背景白色对勾 Check
		iconSize := 32 * scaleRatio
		drawThumbIcons(painter, thumbCenterX, thumbCenterY, iconSize, st, lp)
	})
}

func drawTrackBed(painter *ui.Painter, bed ui.Rect, thumbCX, membrane, vel, trackH float32, fill ui.Color, alpha, darkMix float32) {
	if bed.W <= 0 || bed.H <= 0 {
		return
	}
	rad := bed.H * 0.5
	painter.Fill(bed, fill, rad)
	// 极细光学凹槽外环（浅色柔和冷银内边，深色微亮玻璃细边），提升轨道立体质感
	rimCol := MixColor(ui.Color{R: 0, G: 0, B: 0, A: 14}, ui.Color{R: 255, G: 255, B: 255, A: 26}, darkMix).Alpha(alpha)
	painter.Stroke(bed, rimCol, rad, 1)
	// 拖拽时在玻璃圆球上下沿绘制柔和的膜状鼓包（BULGE=4.3% 轨道高，随速度微幅增强）
	if membrane > 0.02 && bed.W > bed.H*1.2 {
		spdBoost := 1.0 + 0.8*Clamp32(float32(math.Abs(float64(vel)))/900.0, 0, 1)
		bulgeH := trackH * 0.043 * membrane * spdBoost
		bulgeW := trackH * 1.35
		cx := Clamp32(thumbCX, bed.X+rad, bed.X+bed.W-rad)
		bulgeRect := ui.Rect{
			X: cx - bulgeW*0.5,
			Y: bed.Y - bulgeH,
			W: bulgeW,
			H: bed.H + bulgeH*2,
		}
		bulgeCol := ui.Color{
			R: fill.R,
			G: fill.G,
			B: fill.B,
			A: uint8(math.Round(float64(fill.A) * 0.55)),
		}
		painter.Fill(bulgeRect, bulgeCol, bulgeRect.H*0.5)
	}
}

func drawShimmerLabel(painter *ui.Painter, track ui.Rect, leftPad float32, text string, fontSize, alpha float32, reduced bool, lp Palette, vals *shader.Values) {
	tw, th := painter.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	areaX := track.X + leftPad
	areaW := max(float32(1), track.W-leftPad-16)
	tx := areaX + max(float32(0), (areaW-tw)*0.5)
	ty := track.Y + (track.H-th)*0.5
	baseCol := MixColor(ui.RGB(154, 154, 162), ui.RGB(122, 126, 138), lp.DarkMix).Alpha(alpha)
	litCol := lp.Ink.Alpha(alpha)

	if reduced || !painter.Accelerated() {
		painter.Text(tx, ty, text, fontSize, baseCol)
		return
	}
	ms := math.Mod(float64(painter.Now().UnixMilli()), 2000.0)
	if ms < 0 {
		ms += 2000.0
	}
	phase := float32(ms / 2000.0)
	vals.Color(shimmerBase, baseCol).Color(shimmerLit, litCol).
		Float(shimmerPhase, phase).Float(shimmerBandW, max(float32(64), tw*0.42))
	ShimmerShader.Fill(painter, ui.Rect{X: tx, Y: ty, W: max(tw, 1), H: max(th, 1)}, shader.Options{Values: vals}, func() {
		painter.Text(tx, ty, text, fontSize, baseCol)
	})
}

func drawSoftwareGlassThumb(painter *ui.Painter, cx, cy, hx, hy, dissolve, frost float32, lp Palette) {
	rad := min(hx, hy)
	shRect := ui.Rect{X: cx - hx, Y: cy - hy + 5, W: hx * 2, H: hy * 2}
	painter.Fill(shRect, ui.Color{R: 0, G: 0, B: 0, A: 22}, rad)
	body := ui.Rect{X: cx - hx, Y: cy - hy, W: hx * 2, H: hy * 2}
	fill := MixColor(lp.ThumbTint.Alpha(Lerp32(0.74, 0.96, frost)), lp.Brand, dissolve)
	painter.Fill(body, fill, rad)
	rimCol := MixColor(ui.Color{R: 255, G: 255, B: 255, A: 210}, ui.Color{R: 255, G: 255, B: 255, A: 130}, dissolve)
	painter.Stroke(body, rimCol, rad, 1.5)
	painter.Stroke(body, lp.BorderHi, rad, 0.75)
}

func drawThumbIcons(painter *ui.Painter, cx, cy, size float32, st *SlideState, lp Palette) {
	spinA := float32(Clamp64(st.Spin.X, 0, 1))
	morphA := float32(Clamp64(st.Morph.X, 0, 1))
	chevronA := Clamp32(1.0-spinA-morphA, 0, 1)
	strokeW := max(float32(2.0), size*(2.25/24.0))
	iconInk := MixColor(ui.RGB(23, 23, 23), ui.RGB(242, 244, 248), lp.DarkMix)

	// 1. 静置与拖动中的右箭头 Chevron（d="M9.5 5.5 L16 12 L9.5 18.5"）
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

	// 2. Opening 旋转加载环（0.8s/圈匀速旋转，270° 圆弧）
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

	// 3. 亮蓝确认态白色对勾 ✓（d="M4.5 12.75 L10.5 18.75 L19.5 5.25"，按 morphA 渐进绘制）
	if morphA > 0.02 {
		u := size / 24.0
		ox, oy := cx-size*0.5, cy-size*0.5
		p0x, p0y := ox+4.5*u, oy+12.75*u
		p1x, p1y := ox+10.5*u, oy+18.75*u
		p2x, p2y := ox+19.5*u, oy+5.25*u
		prog := Clamp32(morphA, 0, 1)
		path := (&ui.Path{}).MoveTo(p0x, p0y).Cap(ui.RoundCap).Join(ui.RoundJoin)
		if prog <= 0.40 {
			k := prog / 0.40
			path.LineTo(Lerp32(p0x, p1x, k), Lerp32(p0y, p1y, k))
		} else {
			k := (prog - 0.40) / 0.60
			path.LineTo(p1x, p1y)
			path.LineTo(Lerp32(p1x, p2x, k), Lerp32(p1y, p2y, k))
		}
		painter.StrokePath(path, strokeW*1.08, ui.RGB(255, 255, 255).Alpha(Clamp32(morphA*1.3, 0, 1)))
	}
}
