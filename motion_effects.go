// motion_effects.go 实现流光 Shader、呼吸指示条、滚动字幕、思考球画布与虚线环转圈器。
package main

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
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

		// 两道差半周期（0.5）的扩散波纹
		for _, offset := range []float32{0, 0.5} {
			wt := float32(math.Mod(float64(t+offset), 1.0))
			k := easeSineInOut(wt)
			waveR := (size * 0.5) * (0.30 + 0.70*k)
			waveAlpha := 0.55 * (1.0 - k)
			waveCol := accent.MixOklab(violet, plumeBreatheHueMix(wt))
			if waveAlpha > 0.01 {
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

// drawStreamTrace 画回复流式到达时的心电图脉冲条（在 Draw 内按 painter.Now() 推进，只重绘不重排）。
func drawStreamTrace(c *ui.Context, arrivals []textArrival, accent ui.Color, reduced bool) {
	snapshot := slices.Clone(arrivals)
	ui.Box(c).Size(streamTraceWidth, streamTraceHeight).Shrink(0).Clip().Draw(func(painter *ui.Painter, r ui.Rect) {
		if !reduced {
			painter.AnimationFrameRate(decorativeFrameRate)
		}
		nowMs := painter.Now().UnixMilli()
		spanMs := streamTraceSpan.Milliseconds()
		binMs := streamTraceBin.Milliseconds()
		bins := make(map[int64]int, len(snapshot))
		for _, a := range snapshot {
			atMs := a.at.UnixMilli()
			if nowMs-atMs > spanMs+binMs {
				continue
			}
			bins[atMs/binMs] += a.chars
		}
		for bin, count := range bins {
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

// plumeGlideText 画扫光文字（每 1.3s 一道，见 plumeGlideShader），支持缩窄裁切并与相邻 ui.Text 精确垂直居中对齐。
func plumeGlideText(c *ui.Context, text string, fontSize float32, baseCol, litCol ui.Color, reduced bool) {
	if reduced {
		ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).SingleLine().Shrink(1).MinWidth(0)
		return
	}
	textW, textH := c.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	h := max(textH, fontSize*1.45)
	boxW := float32(0)
	if textW > 0 {
		boxW = textW + 2
	}

	// 字是着色器画的，读屏和自动化读这个标签。
	box := ui.Box(c).Size(boxW, h).Shrink(1).MinWidth(0).Clip().Role(ui.RoleText).Label(text)
	// 每个元素留一份 uniform 值，每帧改写而不是每帧新建 map；绘制时着色器会复制它们。
	values := *ui.Local(box, "glide-values", plumeGlideShader.NewValues)
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if text == "" || r.W <= 0 {
			return
		}
		painter.AnimationFrameRate(decorativeFrameRate)
		phase := plumeGlidePhase(painter.Now())
		drawY := r.Y + (r.H-textH)/2
		spanW := max(float32(1), min(r.W, textW))
		values.Color(plumeGlideBaseColor, baseCol).Color(plumeGlideLitColor, litCol).
			Float(plumeGlidePhaseVar, phase).Float(plumeGlideSpanWidth, spanW)
		// 软件后端同样支持字形着色；只有光带所在的字加深，不改变全行透明度。
		plumeGlideShader.Fill(painter, ui.Rect{X: r.X, Y: drawY, W: spanW, H: max(textH, 1)}, shader.Options{Values: values}, func() {
			painter.Text(r.X, drawY, text, fontSize, baseCol)
		})
	})
}

// plumeScrollText 画一行可能装不下的名字：装不下时右缘 22px 柔化渐隐（不画省略号）；
// active（所在行悬停）时停 300ms，再以 46px/s 向左滚两遍（间隔 44px），滚动期间左边补 13px 渐隐接住滚出的字。
// 滚动用 AnimatePose：三份同样的字排成一行，一次平移两份的距离，停下时第三份正好落在原位，看上去是循环了两遍；
// 整个过程只重绘，不重跑视图。
func plumeScrollText(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reduced bool) {
	plumeScrollTextWithClear(c, key, text, fontSize, weight, col, active, active, 0, reduced)
}

type scrollTextMeasureCache struct {
	text     string
	fontSize float32
	weight   int
	width    float32
	valid    bool
}

// plumeScrollTextWithClear 在 plumeScrollText 基础上支持悬停控件让位（对齐旧 Plume HoverRow + ScrollText）：
// reveal 为真时把右端 hoverClear 像素整段清空再向左 22px 柔化渐隐，使按钮下方不透出残字；
// 即使静止时装得下，只要扣除 hoverClear 后装不下，active 时同样会延迟 300ms 滚动两遍。
func plumeScrollTextWithClear(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reveal bool, hoverClear float32, reduced bool) ui.Rect {
	const gap float32 = 44
	const speed = 46.0
	const startDelay = 300 * time.Millisecond

	wrap := ui.Box(c.Key(key)).Grow(1).MinWidth(0).Height(fontSize * 1.45).Justify(ui.Center).Clip()
	bounds := wrap.Bounds()
	boxW := bounds.W
	mc := ui.Local(wrap, "plume-scroll-tw", func() scrollTextMeasureCache { return scrollTextMeasureCache{} })
	if !mc.valid || mc.text != text || mc.fontSize != fontSize || mc.weight != weight {
		mc.width, _ = c.MeasureText(0, ui.Span{Text: text, Size: fontSize, Weight: weight})
		mc.text, mc.fontSize, mc.weight, mc.valid = text, fontSize, weight, true
	}
	textW := mc.width
	clipped := boxW > 10 && textW > boxW+1
	clearPx := max(float32(0), hoverClear)
	unread := boxW > 10 && textW > max(float32(0), boxW-clearPx)+1
	scrolling := active && unread && !reduced

	clearTarget := float32(0)
	if reveal && clearPx > 0.5 && unread {
		clearTarget = min(boxW*0.80, clearPx)
	}
	clearAnimPx := wrap.AnimateTo("clear-r", clearTarget, hoverFadeAnimation(reduced))

	needRightFade := clipped || clearAnimPx > 0.5
	if boxW > 10 && (needRightFade || scrolling) {
		clearFrac := min(float32(0.85), clearAnimPx/boxW)
		fadeEnd := max(float32(0), 1-clearFrac)
		rightFadeW := float32(22.0)
		if !clipped && clearTarget > 0 {
			rightFadeW = min(rightFadeW, clearAnimPx+12)
		}
		rightFrac := min(fadeEnd*0.65, rightFadeW/boxW)
		fadeStart := max(float32(0), fadeEnd-rightFrac)

		leftTarget := float32(0)
		leftAnim := hoverFadeAnimation(reduced)
		if scrolling {
			leftTarget = min(float32(0.25), 13.0/boxW)
			leftAnim.Delay = startDelay
		}
		leftFrac := wrap.AnimateTo("fade-l", leftTarget, leftAnim)
		solid := ui.RGB(0, 0, 0)
		stops := make([]ui.GradientStop, 0, 5)
		if leftFrac > 0.002 {
			stops = append(stops,
				ui.GradientStop{Color: ui.Transparent, At: 0},
				ui.GradientStop{Color: solid, At: min(leftFrac, fadeStart)},
			)
		} else {
			stops = append(stops, ui.GradientStop{Color: solid, At: 0})
		}
		stops = append(stops,
			ui.GradientStop{Color: solid, At: max(leftFrac, fadeStart)},
			ui.GradientStop{Color: ui.Transparent, At: fadeEnd},
		)
		if fadeEnd < 0.999 {
			stops = append(stops, ui.GradientStop{Color: ui.Transparent, At: 1})
		}
		wrap.MaskLinearGradient(ui.LinearGradient{Angle: 90, Stops: stops})
	}

	wrap.Children(func() {
		if !scrolling {
			ui.Text(c, text).FontSize(fontSize).FontWeight(weight).TextColor(col).NoWrap()
			return
		}
		distance := textW + gap
		cycle := time.Duration(max(2.2, float64(distance)/speed) * float64(time.Second))
		// 不再悬停时这一排不再构建，下次悬停是新元素，又从原位开始。
		track := ui.Row(c.Key("scroll-track")).Gap(gap).AlignItems(ui.Center)
		animateFrom(c, track, ui.Pose{}, ui.Pose{X: -2 * distance},
			ui.Animation{Duration: 2 * cycle, Ease: ui.Linear, Delay: startDelay})
		track.Children(func() {
			for range 3 {
				ui.Text(c, text).FontSize(fontSize).FontWeight(weight).TextColor(col).NoWrap().Shrink(0)
			}
		})
	})
	return bounds
}

// drawThinkingOrb 画运行行的 20px 点阵思考球，默认使用 breathing 情绪。
func drawThinkingOrb(c *ui.Context, size float32, p palette, reduced bool) {
	drawThinkingOrbForMood(c, size, "breathing", p, reduced)
}

// drawThinkingOrbForMood 使用完整移植的 thinking-orbs@0.3.2 引擎画 9 种 Mood 的纯单色思考球。
func drawThinkingOrbForMood(c *ui.Context, size float32, mood string, p palette, reduced bool) {
	box := ui.Box(c).Size(size, size).Shrink(0)
	origin := *ui.Local(box, "orb-t0", func() time.Time { return c.Now() })
	resolved := resolveOrbPreset(mood, float64(size))
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		orbSize := float64(min(r.W, r.H))
		if orbSize <= 0 {
			return
		}
		t := thinkingOrbStaticSeconds
		if !reduced {
			painter.AnimationFrameRate(thinkingOrbFrameRate)
			elapsed := max(0.0, painter.Now().Sub(origin).Seconds())
			t = elapsed * resolved.speed
		}
		frame := buildThinkingOrbFrame(mood, orbSize, t)
		paintThinkingOrbFrame(painter, r, frame, p.darkMix)
	})
}

// drawStatusSpinner 对齐原版 Plume StatusSpinner（motion.css .plume-dash）：
// 6 段等分圆头等亮度虚线环，1100ms 匀速旋转（无渐亮旋转头）；减少动态效果时切为 0.5 透明度实线圆。
func drawStatusSpinner(c *ui.Context, size float32, col ui.Color, reduced bool) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		boxSize := min(r.W, r.H)
		strokeW := max(float32(1.2), boxSize*(2.0/24.0))
		rad := max(float32(1), boxSize*(10.0/24.0))
		if reduced {
			circle := (&ui.Path{}).Circle(cx, cy, rad)
			painter.StrokePath(circle, strokeW, col.Alpha(0.5))
			return
		}
		painter.AnimationFrameRate(thinkingOrbFrameRate)
		ms := math.Mod(float64(painter.Now().UnixMilli()), 1100.0)
		if ms < 0 {
			ms += 1100.0
		}
		progress := float32(ms / 1100.0)
		circum := float32(2 * math.Pi * float64(rad))
		dash := circum / 12.0
		ring := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-progress*circum, dash, dash)
		painter.StrokePath(ring, strokeW, col)
	})
}
