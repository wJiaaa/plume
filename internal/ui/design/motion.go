package design

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
	"github.com/kittors/satin-mygo/motion"
)

// Plume 自己的动效。曲线、时长和过渡预设用 satin-mygo/motion；这里只放 satin 没有的几样。
//
// 性能上的约定：一直在动的东西（呼吸点、思考球、扫光、心电图）在 Draw 里按 painter.Now() 算，
// 动画帧只重绘不重跑视图；装饰性的循环用 AnimationFrameRate 封顶 60 帧，ProMotion 屏上不跑满 120 帧。
// 入场和位移用 AnimatePose，同样只重绘。

// DecorativeFrameRate 是装饰性循环动画的帧率上限。
const DecorativeFrameRate = 60

// ReturnGlideDuration 对齐旧 Plume useFollowBottom.ts 的 GLIDE_MS（点「回到底部」的滑行时长）。
const ReturnGlideDuration = 420 * time.Millisecond

var (
	EaseSineInOut = ui.CubicBezier(0.455, 0.03, 0.515, 0.955)
	// EasePlumeOut 对齐旧 Plume theme.css 的 --plume-e-out。
	EasePlumeOut = ui.CubicBezier(0.165, 0.84, 0.44, 1)
)

// EaseOutCubic 对齐旧 Plume useFollowBottom.ts 的 1 - (1 - progress)^3。
func EaseOutCubic(t float32) float32 {
	u := 1 - t
	return 1 - u*u*u
}

// BackToLatestTransition 对齐旧 Plume BackToLatest.tsx：
// 出现时从下方 6px 上浮淡入（200ms），离开时原地纯淡出（120ms），不往下掉。
func BackToLatestTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     200 * time.Millisecond,
		Ease:         EasePlumeOut,
		ExitDuration: motion.DurationInstant,
		ExitEase:     EasePlumeOut,
		Colors:       true,
		Enter:        &ui.Motion{Y: 6, Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// AnimateFrom 让元素第一次构建时摆在 from，下一帧起按 anim 走向 to。mygo 第一次拿到姿态会直接摆上去，
// 所以要先摆起点、再要一帧给终点。动画只重绘，不重跑视图；减少动态效果时直接到位，只有 Fade 照样淡入。
func AnimateFrom(c *ui.Context, el ui.Element, from, to ui.Pose, anim ui.Animation) {
	started := ui.Local(el, "plume-pose-started", func() bool { return false })
	pose := to
	if !*started {
		pose = from
		*started = true
		c.Invalidate()
	}
	el.AnimatePose(pose, anim)
}

// StaggerAnimation 是错峰进入里第 index 个元素的动画（satin 的 Stagger：180ms EaseOutStrong，每项晚 40ms）。
func StaggerAnimation(index int) ui.Animation {
	return *motion.Stagger(index).Animation
}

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

// DrawPlumeBreathe 画会话在跑时的呼吸点：2.4s 双波纹（错开半周期，scale 0.3→1，opacity 0.55→0）
// + 核心微胀（0.58→0.62）+ accent ↔ violet 色相流动。
func DrawPlumeBreathe(c *ui.Context, size float32, accent, violet ui.Color) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		if painter.Preferences().ReduceMotion {
			coreR := size * 0.29
			painter.Fill(ui.Rect{X: cx - coreR, Y: cy - coreR, W: coreR * 2, H: coreR * 2}, accent, coreR)
			return
		}
		painter.AnimationFrameRate(DecorativeFrameRate)
		t := float32(math.Mod(float64(painter.Now().UnixMilli()), 2400.0) / 2400.0)
		col := accent.MixOklab(violet, plumeBreatheHueMix(t))

		// 两道差半周期（0.5）的扩散波纹
		for _, offset := range []float32{0, 0.5} {
			wt := float32(math.Mod(float64(t+offset), 1.0))
			k := EaseSineInOut(wt)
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
			coreScale = 0.58 + 0.04*EaseSineInOut(t/0.33)
		case t < 0.66:
			coreScale = 0.62 - 0.02*EaseSineInOut((t-0.33)/0.33)
		default:
			coreScale = 0.60 - 0.02*EaseSineInOut((t-0.66)/0.34)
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
		return EaseSineInOut((t - 0.33) / 0.33)
	default:
		return 1 - EaseSineInOut((t-0.66)/0.34)
	}
}

// PlumeGlideText 画 2.6s 一遍的扫光文字。
func PlumeGlideText(c *ui.Context, text string, fontSize float32, baseCol, litCol ui.Color) {
	if c.Preferences().ReduceMotion {
		ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).SingleLine()
		return
	}
	textW, _ := c.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	h := fontSize * 1.45

	// 字是着色器画的，读屏和自动化读这个标签。
	ui.Box(c).Size(textW+2, h).Shrink(0).Role(ui.RoleText).Label(text).Draw(func(painter *ui.Painter, r ui.Rect) {
		painter.AnimationFrameRate(DecorativeFrameRate)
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

// PlumeScrollText 画一行可能装不下的名字：装不下时右缘 22px 柔化渐隐（不画省略号）；
// active（所在行悬停）时停 300ms，再以 46px/s 向左滚两遍（间隔 44px），滚动期间左边补 13px 渐隐接住滚出的字。
// 滚动用 AnimatePose：三份同样的字排成一行，一次平移两份的距离，停下时第三份正好落在原位，看上去是循环了两遍；
// 整个过程只重绘，不重跑视图。
func PlumeScrollText(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active bool) {
	const gap float32 = 44
	const speed = 46.0
	const startDelay = 300 * time.Millisecond

	wrap := ui.Box(c.Key(key)).Grow(1).MinWidth(0).Height(fontSize * 1.45).Justify(ui.Center).Clip()
	boxW := wrap.Bounds().W
	textW, _ := c.MeasureText(0, ui.Span{Text: text, Size: fontSize, Weight: weight})
	overflows := boxW > 10 && textW > boxW+1
	scrolling := active && overflows && !c.Preferences().ReduceMotion

	if overflows {
		rightFrac := min(float32(0.45), 22.0/boxW)
		leftTarget := float32(0)
		leftAnim := ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut}
		if scrolling {
			leftTarget = min(float32(0.25), 13.0/boxW)
			leftAnim.Delay = startDelay
		}
		leftFrac := wrap.AnimateTo("fade-l", leftTarget, leftAnim)
		solid := ui.RGB(0, 0, 0)
		stops := make([]ui.GradientStop, 0, 4)
		if leftFrac > 0.002 {
			stops = append(stops,
				ui.GradientStop{Color: ui.Transparent, At: 0},
				ui.GradientStop{Color: solid, At: leftFrac},
			)
		} else {
			stops = append(stops, ui.GradientStop{Color: solid, At: 0})
		}
		stops = append(stops,
			ui.GradientStop{Color: solid, At: max(leftFrac, 1-rightFrac)},
			ui.GradientStop{Color: ui.Transparent, At: 1},
		)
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
		AnimateFrom(c, track, ui.Pose{}, ui.Pose{X: -2 * distance},
			ui.Animation{Duration: 2 * cycle, Ease: ui.Linear, Delay: startDelay})
		track.Children(func() {
			for range 3 {
				ui.Text(c, text).FontSize(fontSize).FontWeight(weight).TextColor(col).NoWrap().Shrink(0)
			}
		})
	})
}

// segmentedState 是分段器指示块的状态：satin 的双沿差速液态指示器。
type segmentedState struct {
	edge motion.EdgeTrack
}

// PlumeSegmented 是 Plume 的分段器：无外描边，2px 同心内衬，compact（24px）与常规（30px）两档。
// 选中块用 satin 的 EdgeTrack：前缘先伸向目标，后缘稍后跟上，落定时轻压一下；途中再点会从当前位置续接。
// 指示块在 Draw 里按 painter.Now() 推进，动画帧只重绘。
func PlumeSegmented(c *ui.Context, key string, selected *int, labels []string, compact bool, p Palette) (changed bool) {
	n := len(labels)
	if n == 0 {
		return false
	}
	if *selected < 0 || *selected >= n {
		*selected = 0
	}

	outerR := p.RBtn
	trackH := float32(30)
	cellH := float32(26)
	padX := float32(12)
	fontSize := float32(12.5)
	if compact {
		trackH = 24
		cellH = 20
		padX = 8
		fontSize = 11.5
		outerR = p.RSM
	}
	railR := max(float32(0), outerR-2)

	track := ui.Row(c.Key(key)).Height(trackH).Padding(2).Gap(2).Radius(outerR).Background(p.Ink.Alpha(0.06)).AlignItems(ui.Center)
	st := ui.Local(track, "plume-seg", func() segmentedState { return segmentedState{} })
	trackRect := track.Bounds()

	itemRects := make([]ui.Rect, n)
	track.Children(func() {
		for i, label := range labels {
			act := *selected == i
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt-%d", key, i))).Height(cellH).Padding(0, padX).Radius(railR).
				Center().Cursor(ui.CursorPointer).Label(label)
			fg := p.InkMuted
			if act || btn.Hovered() {
				fg = p.Ink
			}
			btn.Children(func() {
				ui.Text(c, label).FontSize(fontSize).FontWeight(500).TextColor(fg).SingleLine()
			})
			itemRects[i] = btn.Bounds()
			if btn.Clicked() && *selected != i {
				*selected = i
				changed = true
			}
		}
	})

	current := *selected
	target := itemRects[current]
	if target.W <= 0 || trackRect.W <= 0 {
		// 第一次构建还没有布局，下一帧再画指示块。
		return changed
	}
	left := target.X - trackRect.X
	right := left + target.W
	reduced := c.Preferences().ReduceMotion
	// 点击当帧就起跑，不等到 Draw。
	st.edge.Sync(c.Now(), current, left, right, reduced, true)
	track.Draw(func(painter *ui.Painter, tr ui.Rect) {
		now := painter.Now()
		st.edge.Sync(now, current, left, right, reduced, true)
		l, r, scaleY, moving := st.edge.Sample(now)
		if moving {
			painter.AnimationFrame()
		}
		if r-l < 2 {
			return
		}
		h := (tr.H - 4) * scaleY
		kr := ui.Rect{X: tr.X + l, Y: tr.Y + (tr.H-h)/2, W: r - l, H: h}
		if p.Dark {
			painter.Fill(kr, p.Elevated, railR)
		} else {
			painter.Shadow(kr, railR, 0, 1, 2.5, 0, ui.RGBA(0, 0, 0, 0.14))
			painter.Fill(kr, p.Shell, railR)
			painter.Stroke(kr, p.Ink.Alpha(0.06), railR, 0.5)
		}
	})
	return changed
}

// DrawThinkingOrb 画运行行的 20px 点阵思考球：圆内一格格小点，一道亮带绕着球心转，亮处偏 accent、暗处偏 violet。
// 减少动态效果时停在 0.6s 那一帧。
func DrawThinkingOrb(c *ui.Context, size float32, p Palette) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		seconds := 0.6
		if !painter.Preferences().ReduceMotion {
			painter.AnimationFrameRate(DecorativeFrameRate)
			seconds = float64(painter.Now().UnixMilli()) / 1000.0
		}
		const grid = 7
		step := r.W / grid
		radius := r.W / 2
		angle := seconds * 2.2
		for row := 0; row < grid; row++ {
			for col := 0; col < grid; col++ {
				x := (float32(col) + 0.5) * step
				y := (float32(row) + 0.5) * step
				dx, dy := x-radius, y-radius
				dist := float32(math.Hypot(float64(dx), float64(dy)))
				if dist > radius-step*0.25 {
					continue
				}
				// 亮带：沿转动方向的投影上走一道正弦波，越靠球心越亮，像一颗有体积的球。
				along := float64(dx)*math.Cos(angle) + float64(dy)*math.Sin(angle)
				wave := float32(0.5 + 0.5*math.Sin(along/float64(radius)*3.2-seconds*3.1))
				depth := 1 - dist/radius*0.55
				alpha := (0.18 + 0.82*wave) * depth
				dot := step * (0.28 + 0.14*wave)
				color := p.Violet.Mix(p.Accent, wave)
				painter.Fill(ui.Rect{X: r.X + x - dot, Y: r.Y + y - dot, W: dot * 2, H: dot * 2}, color.Alpha(alpha), dot)
			}
		}
	})
}
