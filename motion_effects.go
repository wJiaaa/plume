// Plume 特色视觉动效：扫光着色器、呼吸点、流式尾迹、长文本悬停滚动、思考球与状态圈。
package main

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// plumeGlideShader 让 100° 倾斜光带在 2.6s 内自左向右匀速扫过一行文字，字始终可读，只让经过处更亮。
var plumeGlideShader = shader.MustCompile(`package main

var BaseColor vec4
var LitColor vec4
var Phase float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	u := pos.x / max(sz.x, 1.0)
	v := pos.y / max(sz.y, 1.0)
	// 100deg 轻微前倾光带
	diag := u - (v-0.5)*0.12
	center := -0.35 + Phase*1.70
	dist := abs(diag - center)
	glow := clamp(1.0 - dist/0.22, 0.0, 1.0)
	glow = glow * glow * (3.0 - 2.0*glow)
	col := mix(BaseColor, LitColor, glow)
	return vec4(col.rgb*col.a, col.a)
}
`)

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

// plumeGlideText 画 2.6s 一遍的扫光文字。
func plumeGlideText(c *ui.Context, text string, fontSize float32, baseCol, litCol ui.Color, reduced bool) {
	if reduced {
		ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).SingleLine()
		return
	}
	textW, _ := c.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	h := fontSize * 1.45

	// 字是着色器画的，读屏和自动化读这个标签。
	ui.Box(c).Size(textW+2, h).Shrink(0).Role(ui.RoleText).Label(text).Draw(func(painter *ui.Painter, r ui.Rect) {
		painter.AnimationFrameRate(decorativeFrameRate)
		phase := float32(math.Mod(float64(painter.Now().UnixMilli()), 2600.0) / 2600.0)
		if painter.Accelerated() {
			plumeGlideShader.Text(painter, r.X, r.Y+1, text, fontSize, shader.Options{
				Uniforms: map[string]any{
					"BaseColor": baseCol,
					"LitColor":  litCol,
					"Phase":     phase,
				},
			})
			return
		}
		// 没有 GPU（如 headless Tester）时退化成整行明暗起伏。
		col := baseCol.Mix(litCol, float32(0.5+0.5*math.Sin(float64(phase)*2*math.Pi)))
		painter.Text(r.X, r.Y+1, text, fontSize, col)
	})
}

// plumeScrollText 画一行可能装不下的名字：装不下时右缘 22px 柔化渐隐（不画省略号）；
// active（所在行悬停）时停 300ms，再以 46px/s 向左滚两遍（间隔 44px），滚动期间左边补 13px 渐隐接住滚出的字。
// 滚动用 AnimatePose：三份同样的字排成一行，一次平移两份的距离，停下时第三份正好落在原位，看上去是循环了两遍；
// 整个过程只重绘，不重跑视图。
func plumeScrollText(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reduced bool) {
	plumeScrollTextWithClear(c, key, text, fontSize, weight, col, active, active, 0, reduced)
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
	textW, _ := c.MeasureText(0, ui.Span{Text: text, Size: fontSize, Weight: weight})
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

// drawThinkingOrbForMood 对齐旧 Plume ThinkingOrb 9 种 Mood 的几何波形与速度预设。
func drawThinkingOrbForMood(c *ui.Context, size float32, mood string, p palette, reduced bool) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		seconds := 0.6
		if !reduced {
			painter.AnimationFrameRate(decorativeFrameRate)
			seconds = float64(painter.Now().UnixMilli()) / 1000.0
		}
		const grid = 7
		step := r.W / grid
		radius := r.W / 2
		for row := 0; row < grid; row++ {
			for col := 0; col < grid; col++ {
				x := (float32(col) + 0.5) * step
				y := (float32(row) + 0.5) * step
				dx, dy := x-radius, y-radius
				dist := float32(math.Hypot(float64(dx), float64(dy)))
				if dist > radius-step*0.25 {
					continue
				}
				nx := float64(dx) / float64(max(radius, 1))
				ny := float64(dy) / float64(max(radius, 1))
				nd := float64(dist) / float64(max(radius, 1))

				var wave float64
				switch mood {
				case "listening": // 自左向右阅读扫描波
					wave = 0.5 + 0.5*math.Sin(nx*3.6-seconds*4.2+ny*0.5)
				case "searching": // 双脉冲雷达回波
					ang := math.Atan2(ny, nx)
					wave = 0.5 + 0.5*math.Sin(ang*2-seconds*3.8+nd*2.4)
				case "working": // 快节奏双斜波带
					wave = 0.5 + 0.5*math.Sin((nx+ny)*3.8-seconds*5.2)
				case "solving": // 中心汇聚星波
					wave = 0.5 + 0.5*math.Sin(nd*5.6-seconds*4.4)
				case "connecting": // 对角闪烁连接信号
					wave = 0.5 + 0.5*math.Sin((nx-ny)*2.6-seconds*2.8)
				case "composing": // 逐行书写脉冲
					wave = 0.5 + 0.5*math.Sin(ny*4.0-seconds*3.4+nx*1.8)
				case "shaping": // 交叉塑形波
					wave = 0.5 + 0.5*math.Sin(nx*3.2+seconds*2.6)*math.Cos(ny*3.2-seconds*2.6)
				case "weaving": // 旋转编织网
					ang := seconds * 2.8
					along := nx*math.Cos(ang) + ny*math.Sin(ang)
					cross := -nx*math.Sin(ang) + ny*math.Cos(ang)
					wave = 0.5 + 0.5*math.Sin(along*3.4)*math.Cos(cross*3.4-seconds*2.4)
				default: // breathing：柔和旋转亮带
					ang := seconds * 2.1
					along := nx*math.Cos(ang) + ny*math.Sin(ang)
					wave = 0.5 + 0.5*math.Sin(along*3.2-seconds*3.0)
				}
				w := float32(wave)
				depth := 1 - dist/radius*0.55
				alpha := (0.18 + 0.82*w) * depth
				dot := step * (0.27 + 0.14*w)
				color := p.violet.Mix(p.accent, w)
				painter.Fill(ui.Rect{X: r.X + x - dot, Y: r.Y + y - dot, W: dot * 2, H: dot * 2}, color.Alpha(alpha), dot)
			}
		}
	})
}

// drawStatusSpinner 对齐旧 Plume StatusSpinner：6 段等分虚线旋转环（工具运行、审批等待、重试行）。
func drawStatusSpinner(c *ui.Context, size float32, col ui.Color, reduced bool) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		strokeW := max(float32(1.3), size*0.115)
		rad := max(float32(1), (min(r.W, r.H)-strokeW)/2)
		offset := float32(0)
		if !reduced {
			painter.AnimationFrameRate(decorativeFrameRate)
			offset = float32(math.Mod(float64(painter.Now().UnixMilli()), 1100.0) / 1100.0)
		}
		const segs = 6
		const segFrac = 0.085
		for i := 0; i < segs; i++ {
			a := float32(math.Mod(float64(offset+float32(i)/segs), 1.0))
			b := a + segFrac
			alpha := float32(0.32 + 0.68*(float64(i+1)/segs))
			if b <= 1 {
				arc := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(a, b)
				painter.StrokePath(arc, strokeW, col.Alpha(alpha))
			} else {
				arc1 := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(a, 1)
				arc2 := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(0, b-1)
				painter.StrokePath(arc1, strokeW, col.Alpha(alpha))
				painter.StrokePath(arc2, strokeW, col.Alpha(alpha))
			}
		}
	})
}
