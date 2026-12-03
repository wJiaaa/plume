// motion_effects.go 实现流光 Shader、呼吸指示条、思考球画布与虚线环转圈器。
package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/thinking"
)

// plumeGlidePhase 返回全局同步的 2.6s 线性循环相位 [0, 1)，保证换句或同行元素扫光连续不断光。
func plumeGlidePhase(now time.Time) float32 {
	ms := math.Mod(float64(now.UnixMilli()), plumeGlidePeriodMs)
	if ms < 0 {
		ms += plumeGlidePeriodMs
	}
	return float32(ms / plumeGlidePeriodMs)
}

// plumeGlideShader 逐像素复刻旧 Plume .plume-glide 的 background-clip:text 扫光：
// linear-gradient(100deg, faint 0%, faint 42%, ink 50%, faint 58%, faint 100%)，渐变图宽 3 个字宽、横向平铺，
// 2.6s 平移 6 个字宽。亮度沿 100deg 的渐变线在亮峰两侧各 8% 线长内线性过渡，
// 线长按 CSS 算：图宽·sin100° + 行高·|cos100°|。线性而不是钟形：钟形峰更尖，光带看着是一条细线。
var plumeGlideShader = shader.MustCompile(`package main

var BaseColor vec4
var LitColor vec4
var Phase float
var SpanWidth float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	w := SpanWidth
	if w <= 0.0 {
		w = sz.x
	}
	w = max(w, 1.0)
	h := max(sz.y, 1.0)
	tile := 3.0 * w

	// 100deg 渐变线的方向是 (sin100°, -cos100°)：顶部偏右、底部偏左。
	half := 0.08 * (tile*0.98480775 + h*0.17364818)
	center := 0.5*w + 6.0*w*Phase
	center = center - tile*floor(center/tile)
	dx := pos.x - center
	if dx > 0.5*tile {
		dx -= tile
	}
	if dx < -0.5*tile {
		dx += tile
	}
	d := dx*0.98480775 + (pos.y-h*0.5)*0.17364818
	glow := clamp(1.0-abs(d)/half, 0.0, 1.0)

	col := mix(BaseColor, LitColor, glow)
	return vec4(col.rgb*col.a, col.a)
}
`)

var (
	plumeGlideBaseColor = plumeGlideShader.Uniform("BaseColor")
	plumeGlideLitColor  = plumeGlideShader.Uniform("LitColor")
	plumeGlidePhaseVar  = plumeGlideShader.Uniform("Phase")
	plumeGlideSpanWidth = plumeGlideShader.Uniform("SpanWidth")
)

// drawPlumeBreathe 画会话在跑时的呼吸点：2.4s 双波纹（错开半周期，scale 0.3→1，opacity 0.55→0）
// + 核心微胀（0.58→0.62）+ accent ↔ violet 色相流动。
func drawPlumeBreathe(c *ui.Context, size float32, accent, violet ui.Color, reduced bool) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		if reduced {
			coreR := size * 0.29
			painter.Fill(ui.Rect{X: cx - coreR, Y: cy - coreR, W: coreR * 2, H: coreR * 2}, accent, coreR)
			return
		}
		painter.AnimationFrameRate(decorativeFrameRate)
		t := float32(math.Mod(float64(painter.Now().UnixMilli()), 2400.0) / 2400.0)
		col := accent.MixOklab(violet, plumeBreatheHueMix(t))

		// 两道差半周期（0.5）的扩散波纹（固定数组避免每帧堆切片）。
		offsets := [2]float32{0, 0.5}
		for _, offset := range offsets {
			wt := t + offset
			if wt >= 1 {
				wt -= 1
			}
			k := easeSineInOut(wt)
			waveR := (size * 0.5) * (0.30 + 0.70*k)
			waveAlpha := 0.55 * (1.0 - k)
			if waveAlpha > 0.01 {
				waveCol := accent.MixOklab(violet, plumeBreatheHueMix(wt))
				painter.Stroke(
					ui.Rect{X: cx - waveR, Y: cy - waveR, W: waveR * 2, H: waveR * 2},
					waveCol.Alpha(waveAlpha),
					waveR,
					1.35,
				)
			}
		}

		// 核心微胀：0.58 -> 0.62 (33%) -> 0.60 (66%) -> 0.58
		var coreScale float32
		switch {
		case t < 0.33:
			coreScale = 0.58 + 0.04*easeSineInOut(t/0.33)
		case t < 0.66:
			coreScale = 0.62 - 0.02*easeSineInOut((t-0.33)/0.33)
		default:
			coreScale = 0.60 - 0.02*easeSineInOut((t-0.66)/0.34)
		}
		coreR := (size * 0.5) * coreScale
		painter.Fill(ui.Rect{X: cx - coreR, Y: cy - coreR, W: coreR * 2, H: coreR * 2}, col, coreR)
	})
}

// plumeBreatheHueMix 对应 0%/33% accent -> 66% violet -> 100% accent 的色相曲线。
func plumeBreatheHueMix(t float32) float32 {
	switch {
	case t <= 0.33:
		return 0
	case t <= 0.66:
		return easeSineInOut((t - 0.33) / 0.33)
	default:
		return 1 - easeSineInOut((t-0.66)/0.34)
	}
}

type streamTraceScratch struct {
	snapshot []textArrival
}

// drawStreamTrace 画回复流式到达时的心电图脉冲条（在 Draw 内按 painter.Now() 推进，只重绘不重排）。
func drawStreamTrace(c *ui.Context, arrivals []textArrival, accent ui.Color, reduced bool) {
	box := ui.Box(c).Size(streamTraceWidth, streamTraceHeight).Shrink(0).Clip()
	st := ui.Local(box, "stream-trace-buf", func() streamTraceScratch { return streamTraceScratch{} })
	st.snapshot = append(st.snapshot[:0], arrivals...)
	snapshot := st.snapshot
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if !reduced {
			painter.AnimationFrameRate(decorativeFrameRate)
		}
		if len(snapshot) == 0 {
			return
		}
		nowMs := painter.Now().UnixMilli()
		spanMs := streamTraceSpan.Milliseconds()
		binMs := streamTraceBin.Milliseconds()
		maxBin := nowMs / binMs
		// 窗口最多跨越 spanMs/binMs + 2 格（默认 40+2=42 <= 64），用固定栈数组彻底消除每帧 map 堆分配。
		const maxBuckets = 64
		var counts [maxBuckets]int
		for _, a := range snapshot {
			atMs := a.at.UnixMilli()
			if nowMs-atMs > spanMs+binMs {
				continue
			}
			idx := int(maxBin - atMs/binMs)
			if idx >= 0 && idx < maxBuckets {
				counts[idx] += a.chars
			}
		}
		for idx, count := range counts {
			if count <= 0 {
				continue
			}
			bin := maxBin - int64(idx)
			endMs := min(nowMs, (bin+1)*binMs)
			ageMs := max(int64(0), nowMs-endMs)
			if ageMs >= spanMs {
				continue
			}
			barH := float32(2) + min(float32(1), float32(count)/streamTraceFullChars)*9.5
			grow := min(float32(1), max(float32(0), float32(nowMs-bin*binMs))/250.0)
			alpha := max(float32(0), 1-float32(ageMs)/float32(spanMs)) * 0.95
			h := barH * grow
			x := r.X + r.W - (float32(ageMs)/1000.0)*streamTracePxPerSec - 1.5
			y := r.Y + r.H - 1.5 - h
			painter.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: h}, accent.Alpha(alpha), 0)
		}
	})
}

// plumeGlideBandParams 计算当前相位下光带中心与半宽，并判断光带是否与文字区间 [0, spanW] 相交。
func plumeGlideBandParams(spanW, h, phase float32) (tile, half, center float32, hits bool) {
	w := max(spanW, float32(1))
	hh := max(h, float32(1))
	tile = 3.0 * w
	half = 0.08 * (tile*0.98480775 + hh*0.17364818)
	center = 0.5*w + 6.0*w*phase
	center -= tile * float32(math.Floor(float64(center/tile)))
	// 100° 倾斜在整行高度上的最大水平偏移为 0.5*h*tan(10°)，保守放大到 0.2*h 绝不漏亮任何边界像素。
	reachX := half/0.98480775 + 0.2*hh
	hits = center <= w+reachX || center >= tile-reachX
	return tile, half, center, hits
}

// plumeGlideText 画扫光文字（每 1.3s 一道，见 plumeGlideShader），支持缩窄裁切并与相邻 ui.Text 精确垂直居中对齐。
func plumeGlideText(c *ui.Context, text string, fontSize float32, baseCol, litCol ui.Color, reduced bool) {
	if reduced {
		ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).SingleLine().Shrink(1).MinWidth(0)
		return
	}
	// 先按稳定占位建框并按 (text, fontSize) 缓存 MeasureText 结果，避免每帧重复测字。
	box := ui.Box(c).Shrink(1).MinWidth(0).Clip().Role(ui.RoleText).Label(text)
	gc := ui.Local(box, "glide-measure", func() textGlyphRunCache { return textGlyphRunCache{} })
	gc.ensure(c, text, fontSize, 0)
	textW, textH := gc.width, gc.height
	h := max(textH, fontSize*1.45)
	boxW := float32(0)
	if textW > 0 {
		boxW = textW + 2
	}
	box.Size(boxW, h)

	values := *ui.Local(box, "glide-values", plumeGlideShader.NewValues)
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if text == "" || r.W <= 0 {
			return
		}
		painter.AnimationFrameRate(decorativeFrameRate)
		phase := plumeGlidePhase(painter.Now())
		drawY := r.Y + (r.H-textH)/2
		spanW := max(float32(1), min(r.W, textW))
		tile, half, center, hits := plumeGlideBandParams(spanW, max(textH, 1), phase)
		if !hits {
			// 周期中约 55% 时间光带完全位于字区之外，直接走原生单次 Text 零着色器开销且逐像素等价。
			painter.Text(r.X, drawY, text, fontSize, baseCol)
			return
		}
		if painter.Accelerated() {
			values.Color(plumeGlideBaseColor, baseCol).Color(plumeGlideLitColor, litCol).
				Float(plumeGlidePhaseVar, phase).Float(plumeGlideSpanWidth, spanW)
			plumeGlideShader.Fill(painter, ui.Rect{X: r.X, Y: drawY, W: spanW, H: max(textH, 1)}, shader.Options{Values: values}, func() {
				painter.Text(r.X, drawY, text, fontSize, baseCol)
			})
			return
		}
		// 软件后端按字符中心精确计算光带亮度并合并连续同色 Span，绕开 Kage CPU 字节码解释器。
		gc.ensureRuneMids(painter)
		spans := gc.spans[:0]
		invHalf := float32(1.0) / max(half, 1e-4)
		n := len(gc.midX)
		runStart := 0
		var runCol ui.Color
		for i := 0; i < n; i++ {
			dx := gc.midX[i] - center
			if dx > 0.5*tile {
				dx -= tile
			} else if dx < -0.5*tile {
				dx += tile
			}
			glow := 1.0 - float32(math.Abs(float64(dx*0.98480775)))*invHalf
			if glow < 0 {
				glow = 0
			} else if glow > 1 {
				glow = 1
			}
			col := lerpColorSRGB(baseCol, litCol, glow)
			if i == 0 {
				runCol = col
				continue
			}
			if col != runCol {
				spans = append(spans, ui.Span{Text: text[gc.byteOffs[runStart]:gc.byteOffs[i]], Size: fontSize, Color: runCol})
				runStart = i
				runCol = col
			}
		}
		if n > 0 {
			spans = append(spans, ui.Span{Text: text[gc.byteOffs[runStart]:], Size: fontSize, Color: runCol})
		}
		gc.spans = spans
		painter.RichText(r.X, drawY, 0, spans...)
	})
}

// drawThinkingOrb 画运行行的 20px 点阵思考球，默认使用 breathing 情绪。
func drawThinkingOrb(c *ui.Context, size float32, p palette, reduced bool) {
	drawThinkingOrbForMood(c, size, "breathing", p, reduced)
}

// drawThinkingOrbForMood 使用完整移植的 thinking-orbs@0.3.2 引擎画 9 种 Mood 的纯单色思考球。
func drawThinkingOrbForMood(c *ui.Context, size float32, mood string, p palette, reduced bool) {
	box := ui.Box(c).Size(size, size).Shrink(0)
	origin := *ui.Local(box, "orb-t0", func() time.Time { return c.Now() })
	scratch := ui.Local(box, "orb-scratch", func() thinking.RenderScratch { return thinking.RenderScratch{} })
	resolved := thinking.ResolvePreset(mood, float64(size))
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		orbSize := float64(min(r.W, r.H))
		if orbSize <= 0 {
			return
		}
		t := thinking.StaticSeconds
		if !reduced {
			painter.AnimationFrameRate(thinking.FrameRate)
			elapsed := max(0.0, painter.Now().Sub(origin).Seconds())
			t = elapsed * resolved.Speed()
		}
		frame := thinking.BuildFrameInto(&resolved, orbSize, t, scratch)
		thinking.PaintFrameWithScratch(painter, r, frame, p.darkMix, scratch)
	})
}

// paintActionSpinner 负责 ActionSpinner 的双路径绘制：GPU 走 SDF 着色器，软件后端走矢量描边。
func paintActionSpinner(painter *ui.Painter, r ui.Rect, col ui.Color, reduced bool, values *shader.Values) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	boxSize := min(r.W, r.H)
	strokeW := max(float32(1.2), boxSize*(2.0/24.0))
	rad := max(float32(1), boxSize*(10.0/24.0))
	trackRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
	if reduced {
		painter.Stroke(trackRect, col.Alpha(0.5), rad, strokeW)
		return
	}
	painter.Stroke(trackRect, col.Alpha(0.18), rad, strokeW)
	painter.AnimationFrameRate(thinking.FrameRate)
	ms := math.Mod(float64(painter.Now().UnixMilli()), 1100.0)
	if ms < 0 {
		ms += 1100.0
	}
	start := float32(ms / 1100.0)
	const arcSweepRad float32 = 19.2 / 10.0
	if painter.Accelerated() && values != nil {
		values.Color(spinnerColorVar, col).
			Float(spinnerPhaseVar, start*2*math.Pi).
			Float(spinnerSweepVar, arcSweepRad).
			Float(spinnerRadiusVar, rad).
			Float(spinnerHalfWVar, strokeW*0.5).
			Float(spinnerModeVar, 0)
		spinnerRingShader.Draw(painter, r, shader.Options{Values: values})
		return
	}
	circum := float32(2 * math.Pi * float64(rad))
	arcLen := rad * arcSweepRad
	arc := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-start*circum, arcLen, circum-arcLen)
	painter.StrokePath(arc, strokeW, col)
}

// drawStatusSpinner 对齐原版 Plume StatusSpinner（motion.css .plume-dash）：
// 6 段等分圆头等亮度虚线环，1100ms 匀速旋转（无渐亮旋转头）；减少动态效果时切为 0.5 透明度实线圆。
// GPU 后端走纯 SDF 着色器避免每帧污染 MaskAtlas，软件后端走原生矢量描边绕开 Kage 解释器。
func drawStatusSpinner(c *ui.Context, size float32, col ui.Color, reduced bool) {
	box := ui.Box(c).Size(size, size).Shrink(0)
	var values *shader.Values
	if !reduced {
		values = *ui.Local(box, "status-spinner-values", spinnerRingShader.NewValues)
	}
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		boxSize := min(r.W, r.H)
		strokeW := max(float32(1.2), boxSize*(2.0/24.0))
		rad := max(float32(1), boxSize*(10.0/24.0))
		if reduced {
			trackRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			painter.Stroke(trackRect, col.Alpha(0.5), rad, strokeW)
			return
		}
		painter.AnimationFrameRate(thinking.FrameRate)
		ms := math.Mod(float64(painter.Now().UnixMilli()), 1100.0)
		if ms < 0 {
			ms += 1100.0
		}
		progress := float32(ms / 1100.0)
		if painter.Accelerated() && values != nil {
			values.Color(spinnerColorVar, col).
				Float(spinnerPhaseVar, progress*2*math.Pi).
				Float(spinnerSweepVar, math.Pi/6.0).
				Float(spinnerRadiusVar, rad).
				Float(spinnerHalfWVar, strokeW*0.5).
				Float(spinnerModeVar, 1)
			spinnerRingShader.Draw(painter, r, shader.Options{Values: values})
			return
		}
		circum := float32(2 * math.Pi * float64(rad))
		dash := circum / 12.0
		ring := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-progress*circum, dash, dash)
		painter.StrokePath(ring, strokeW, col)
	})
}
