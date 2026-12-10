// motion_effects.go 实现流光 Shader、呼吸指示条、思考球画布与虚线环转圈器。
package anim

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/thinking"
	"plume/internal/ui/tokens/theme"
)

// plumeGlidePhase 返回全局同步的 1.8s 线性循环相位 [0, 1)，保证换句或同行元素扫光连续不断光。
func plumeGlidePhase(now time.Time) float32 {
	ms := math.Mod(float64(now.UnixMilli()), PlumeGlidePeriodMs)
	if ms < 0 {
		ms += PlumeGlidePeriodMs
	}
	return float32(ms / PlumeGlidePeriodMs)
}

// PlumeGlideShader 逐像素复刻旧 Plume .plume-glide 的 background-clip:text 扫光。
var PlumeGlideShader = shader.MustCompile(`package main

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
	t := clamp(1.0-abs(d)/half, 0.0, 1.0)
	glow := t * t * (3.0 - 2.0*t)

	col := mix(BaseColor, LitColor, glow)
	return vec4(col.rgb*col.a, col.a)
}
`)

var (
	plumeGlideBaseColor = PlumeGlideShader.Uniform("BaseColor")
	plumeGlideLitColor  = PlumeGlideShader.Uniform("LitColor")
	plumeGlidePhaseVar  = PlumeGlideShader.Uniform("Phase")
	plumeGlideSpanWidth = PlumeGlideShader.Uniform("SpanWidth")
)

// DrawPlumeBreathe 画会话在跑时的呼吸点：2.4s 双波纹（错开半周期，scale 0.3→1，opacity 0.55→0）
// + 核心微胀（0.58→0.62）+ accent ↔ violet 色相流动。
func DrawPlumeBreathe[AC, VC ColorValue](size float32, accentVal AC, violetVal VC, reduced bool) {
	readAccent, _, _ := colorValueReader(accentVal)
	readViolet, _, _ := colorValueReader(violetVal)
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		accent, violet := ui.Untrack(readAccent), ui.Untrack(readViolet)
		if reduced || theme.Peek().Reduced {
			coreR := size * 0.29
			painter.Fill(ui.Rect{X: cx - coreR, Y: cy - coreR, W: coreR * 2, H: coreR * 2}, accent, coreR)
			return
		}
		painter.AnimationFrameRate(DecorativeFrameRate)
		t := float32(math.Mod(float64(painter.Now().UnixMilli()), 2400.0) / 2400.0)
		col := accent.MixOklab(violet, plumeBreatheHueMix(t))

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
				painter.Border(
					ui.Rect{X: cx - waveR, Y: cy - waveR, W: waveR * 2, H: waveR * 2},
					waveCol.Alpha(waveAlpha),
					1.35,
					waveR,
				)
			}
		}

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

// plumeGlideBandParams 计算当前相位下光带中心与半宽，并判断光带是否与文字区间 [0, spanW] 相交。
func plumeGlideBandParams(spanW, h, phase float32) (tile, half, center float32, hits bool) {
	w := max(spanW, float32(1))
	hh := max(h, float32(1))
	tile = 3.0 * w
	half = 0.08 * (tile*0.98480775 + hh*0.17364818)
	center = 0.5*w + 6.0*w*phase
	center -= tile * float32(math.Floor(float64(center/tile)))
	reachX := half/0.98480775 + 0.2*hh
	hits = center <= w+reachX || center >= tile-reachX
	return tile, half, center, hits
}

// PlumeGlideText 画扫光文字（见 PlumeGlideShader），支持静态或响应式文本、按实际绘制宽度精确二分截断加省略号，
// 严防长标题在窄宽或分屏下越界撞击右侧计时器或动作按钮。
func PlumeGlideText[T ui.StringValue, BC, LC ColorValue](text T, fontSize float32, baseColVal BC, litColVal LC, reduced bool) {
	readBase, _, _ := colorValueReader(baseColVal)
	readLit, _, _ := colorValueReader(litColVal)
	readText, staticText, isStatic := stringValueReader(text)
	textStyle := s.Of(s.FontSize(fontSize), s.FontFeatures("tnum"))
	c := ui.Current()
	measure := func(str string) (float32, float32) {
		if str == "" {
			return 0, fontSize * 1.45
		}
		l := c.ShapeText(str, textStyle, 0)
		return l.Width, max(l.Height, fontSize*1.45)
	}

	initStr := staticText
	if !isStatic {
		initStr = ui.Untrack(readText)
	}
	initW, initH := measure(initStr)
	curText := initStr
	boxWFor := func(w float32) float32 {
		if w > 0 {
			return w + 2
		}
		return 0
	}

	box := ui.Box().Style(s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Fill), s.Overflow(s.Clip)).Role(ui.RoleText).Label(text)
	theme.RepaintOnTheme(box)
	if isStatic {
		box.Style(s.Width(boxWFor(initW)), s.Height(initH))
	} else {
		dimSig := ui.NewSignal([2]float32{boxWFor(initW), initH})
		box.Style(
			s.Width(func() s.Length { return s.Px(dimSig.Get()[0]) }),
			s.Height(func() s.Length { return s.Px(dimSig.Get()[1]) }),
		)
		ui.Watch(readText, func(next, _ string) {
			w, h := measure(next)
			curText = next
			dimSig.Set([2]float32{boxWFor(w), h})
			box.Repaint()
		})
	}

	gc := &textGlyphRunCache{}
	values := PlumeGlideShader.NewValues()
	cachedLayout := c.ShapeText(initStr, textStyle, 0)
	cachedStr, cachedDrawStr, cachedFont := initStr, initStr, ""
	cachedFitKey := -1
	if th := ui.Untrack(c.Theme); th != nil {
		cachedFont = th.Font
	}

	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		str := curText
		if str == "" || r.W <= 0.5 {
			return
		}
		baseCol, litCol := ui.Untrack(readBase), ui.Untrack(readLit)
		font := ""
		if th := painter.Theme(); th != nil {
			font = th.Font
		}
		fitKey := int(r.W * 2)
		if cachedLayout == nil || cachedStr != str || cachedFont != font || cachedFitKey != fitKey {
			fitted := primitive.FitSingleLineEllipsis(str, r.W, func(cand string) float32 {
				return painter.ShapeText(cand, textStyle, 0).Width
			})
			cachedLayout = painter.ShapeText(fitted, textStyle, 0)
			cachedStr, cachedDrawStr, cachedFont, cachedFitKey = str, fitted, font, fitKey
		}
		if cachedDrawStr == "" || cachedLayout == nil {
			return
		}
		textW, textH := cachedLayout.Width, cachedLayout.Height
		drawY := r.Y + (r.H-textH)/2
		if reduced || theme.Peek().Reduced {
			painter.Text(cachedLayout, r.X, drawY, baseCol)
			return
		}
		painter.AnimationFrameRate(DecorativeFrameRate)
		phase := plumeGlidePhase(painter.Now())
		spanW := max(float32(1), min(r.W, textW))
		tile, half, center, hits := plumeGlideBandParams(spanW, max(textH, 1), phase)
		if !hits {
			painter.Text(cachedLayout, r.X, drawY, baseCol)
			return
		}
		if painter.Accelerated() {
			values.Color(plumeGlideBaseColor, baseCol).Color(plumeGlideLitColor, litCol).
				Float(plumeGlidePhaseVar, phase).Float(plumeGlideSpanWidth, spanW)
			PlumeGlideShader.Fill(painter, ui.Rect{X: r.X, Y: drawY, W: spanW, H: max(textH, 1)}, shader.Options{Values: values}, func() {
				painter.Text(cachedLayout, r.X, drawY, baseCol)
			})
			return
		}
		gc.ensureRuneMids(painter, cachedDrawStr, fontSize, 0)
		invHalf := float32(1.0) / max(half, 1e-4)
		painter.TextColored(cachedLayout, r.X, drawY, baseCol, func(runeIdx int) (s.Color, bool) {
			if runeIdx < 0 || runeIdx >= len(gc.midX) {
				return baseCol, false
			}
			dx := gc.midX[runeIdx] - center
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
			glow = glow * glow * (3.0 - 2.0*glow)
			return lerpColorSRGB(baseCol, litCol, glow), true
		})
	})
}

// DrawThinkingOrbForMood 使用完整移植的 thinking-orbs@0.3.2 引擎画 9 种 Mood 的纯单色思考球。
func DrawThinkingOrbForMood(size float32, mood string, reduced bool) {
	pal := theme.Reader()
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOn(box, pal)
	origin := ui.Current().Now()
	scratch := &thinking.RenderScratch{}
	resolved := thinking.ResolvePreset(mood, float64(size))
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		orbSize := float64(min(r.W, r.H))
		if orbSize <= 0 {
			return
		}
		cur := pal.Peek()
		t := thinking.StaticSeconds
		if !reduced && !cur.Reduced {
			painter.AnimationFrameRate(thinking.FrameRate)
			elapsed := max(0.0, painter.Now().Sub(origin).Seconds())
			t = elapsed * resolved.Speed()
		}
		frame := thinking.BuildFrameInto(&resolved, orbSize, t, scratch)
		thinking.PaintFrameWithScratch(painter, r, frame, cur.DarkMix, scratch)
	})
}

// paintActionSpinner 负责 ActionSpinner 的双路径绘制：GPU 走 SDF 着色器，软件后端走矢量描边。
func paintActionSpinner(painter *ui.Painter, r ui.Rect, col s.Color, reduced bool, values *shader.Values) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	boxSize := min(r.W, r.H)
	strokeW := max(float32(1.2), boxSize*(2.0/24.0))
	rad := max(float32(1), boxSize*(10.0/24.0))
	trackRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
	if reduced {
		painter.Border(trackRect, col.Alpha(0.5), strokeW, rad)
		return
	}
	painter.Border(trackRect, col.Alpha(0.18), strokeW, rad)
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

// DrawStatusSpinner 对齐原版 Plume StatusSpinner：6 段等分圆头等亮度虚线环，1100ms 匀速旋转；
// reduced 时切为 0.5 透明度实线圆。GPU 走纯 SDF 着色器，软件后端走原生矢量描边。
func DrawStatusSpinner[C ColorValue](size float32, colVal C, reduced bool) {
	readCol, _, _ := colorValueReader(colVal)
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	values := spinnerRingShader.NewValues()
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		col := ui.Untrack(readCol)
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		boxSize := min(r.W, r.H)
		strokeW := max(float32(1.2), boxSize*(2.0/24.0))
		rad := max(float32(1), boxSize*(10.0/24.0))
		if reduced || theme.Peek().Reduced {
			trackRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			painter.Border(trackRect, col.Alpha(0.5), strokeW, rad)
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
