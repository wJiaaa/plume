package main

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
	"github.com/kittors/satin-mygo/motion"
)

// Plume 自己的动效。曲线、时长和过渡预设优先用 satin-mygo/motion；这里集中放 Plume 特有曲线、
// 动效原语（扫光、呼吸点、思考球、心电图、滚动长名字、分段器、折叠块、旋转箭头）与三态 ReduceMotion 收口。
//
// 性能上的约定：一直在动的东西（呼吸点、思考球、扫光、心电图）在 Draw 里按 painter.Now() 算，
// 动画帧只重绘不重跑视图；装饰性的循环用 AnimationFrameRate 封顶 60 帧，ProMotion 屏上不跑满 120 帧。
// 入场和位移用 AnimatePose，同样只重绘。

const (
	// decorativeFrameRate 是装饰性循环动画的帧率上限。
	decorativeFrameRate = 60

	// 对齐旧 Plume theme.css 的自定义时长档位。
	plumeDurationBase   = 200 * time.Millisecond // --plume-t-base
	plumeDurationReveal = 260 * time.Millisecond // --plume-t-reveal
	plumeDurationSlow   = 300 * time.Millisecond // --plume-t-slow

	// returnGlideDuration 对齐旧 Plume useFollowBottom.ts 的 GLIDE_MS（点「回到底部」的滑行时长）。
	returnGlideDuration = 420 * time.Millisecond
)

var (
	easeSineInOut = ui.CubicBezier(0.455, 0.03, 0.515, 0.955)
	// easePlumeOut 对齐旧 Plume theme.css 的 --plume-e-out。
	easePlumeOut = ui.CubicBezier(0.165, 0.84, 0.44, 1)
	// easePlumeSoft 对齐旧 Plume theme.css 的柔和曲线（推理点阵脉冲等）。
	easePlumeSoft = ui.CubicBezier(0.4, 0, 0.2, 1)
	// easePlumeOvershoot 对齐旧 Plume theme.css 的 --plume-e-overshoot（用户气泡发出微弹）。
	easePlumeOvershoot = ui.CubicBezier(0.34, 1.3, 0.64, 1)
)

// animOrInstant 在开启「减少动态效果」时把动画降级为零时长瞬切。
func animOrInstant(anim ui.Animation, reduced bool) ui.Animation {
	if reduced {
		return ui.Animation{}
	}
	return anim
}

// hoverFadeAnimation 返回悬停显隐与次要元素淡入淡出的标准即时动画。
func hoverFadeAnimation(reduced bool) ui.Animation {
	return animOrInstant(ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut}, reduced)
}

// fadeRevealPose 返回常驻占位元素的悬停显隐姿态（不带位移和缩放）。
func fadeRevealPose(visible bool) ui.Pose {
	if visible {
		return ui.Pose{}
	}
	return ui.Pose{Fade: 1}
}

// easeOutCubic 对齐旧 Plume useFollowBottom.ts 的 1 - (1 - progress)^3。
func easeOutCubic(t float32) float32 {
	u := 1 - t
	return 1 - u*u*u
}

// verticalRollTransition 是换项时纵向轻落淡入/淡出（Y: -7 → 0 → +7），供模型触发器与推理档位共用。
func verticalRollTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     motion.DurationSmall,
		Ease:         motion.EaseOutStrong,
		ExitDuration: motion.DurationSmallOut,
		ExitEase:     motion.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Y: -7},
		Exit:         &ui.Motion{Y: 7},
	}
}

// backToLatestTransition 对齐旧 Plume BackToLatest.tsx：
// 出现时从下方 6px 上浮淡入（200ms），离开时原地纯淡出（120ms），不往下掉。
func backToLatestTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     plumeDurationBase,
		Ease:         easePlumeOut,
		ExitDuration: motion.DurationInstant,
		ExitEase:     easePlumeOut,
		Colors:       true,
		Enter:        &ui.Motion{Y: 6, Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// hoverRevealTransition 对齐旧 Plume HoverRowReveal 的纯淡入淡出（120ms），不带位移和缩放，避免小按钮跳动。
func hoverRevealTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     motion.DurationInstant,
		Ease:         motion.EaseOut,
		ExitDuration: motion.DurationInstant,
		ExitEase:     motion.EaseOut,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// drawActionSpinner 画对齐旧 Plume ActionSpinner 的旋转圆弧：淡圆轨 + 1/4 亮弧 900ms 匀速旋转。
func drawActionSpinner(c *ui.Context, size float32, col ui.Color, reduced bool) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		strokeW := max(float32(1.4), size*0.115)
		rad := max(float32(1), (min(r.W, r.H)-strokeW)/2)
		track := (&ui.Path{}).Circle(cx, cy, rad)
		painter.StrokePath(track, strokeW, col.Alpha(0.22))

		start := float32(0)
		if !reduced {
			painter.AnimationFrameRate(decorativeFrameRate)
			start = float32(math.Mod(float64(painter.Now().UnixMilli()), 900.0) / 900.0)
		}
		const arcLen float32 = 0.28
		end := start + arcLen
		if end <= 1 {
			arc := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(start, end)
			painter.StrokePath(arc, strokeW, col)
		} else {
			arc1 := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(start, 1)
			arc2 := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(0, end-1)
			painter.StrokePath(arc1, strokeW, col)
			painter.StrokePath(arc2, strokeW, col)
		}
	})
}

// animateFrom 让元素第一次构建时摆在 from，下一帧起按 anim 走向 to。mygo 第一次拿到姿态会直接摆上去，
// 所以要先摆起点、再要一帧给终点。动画只重绘，不重跑视图；减少动态效果时直接到位，只有 Fade 照样淡入。
func animateFrom(c *ui.Context, el ui.Element, from, to ui.Pose, anim ui.Animation) {
	started := ui.Local(el, "plume-pose-started", func() bool { return false })
	pose := to
	if !*started {
		pose = from
		*started = true
		c.Invalidate()
	}
	el.AnimatePose(pose, anim)
}

// animateArrivalFade 让新出现在实时消息流里的元素按 dur 轻柔淡入；减少动态效果时直接到位。
func animateArrivalFade(c *ui.Context, el ui.Element, dur time.Duration, ease ui.Easing, reduced bool) {
	if reduced {
		return
	}
	animateFrom(c, el, ui.Pose{Fade: 1}, ui.Pose{}, ui.Animation{Duration: dur, Ease: ease})
}

// staggerAnimation 是错峰进入里第 index 个元素的动画（satin 的 Stagger：180ms EaseOutStrong，每项晚 40ms）。
func staggerAnimation(index int) ui.Animation {
	return *motion.Stagger(index).Animation
}

// rotatingChevron 画 0°→90° 旋转的展开/折叠小箭头，统一曲线与基线微调。
func rotatingChevron(c *ui.Context, open bool, size float32, col ui.Color, offsetY float32, reduced bool) ui.Element {
	pose := ui.Pose{Y: offsetY}
	if open {
		pose.Rotate = 90
	}
	return ui.Icon(c, iconChevron).Size(size, size).TextColor(col).Shrink(0).
		AnimatePose(pose, animOrInstant(ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced))
}

// rotatingChevronReveal 画带悬停显隐的 0°→90° 折叠箭头（用于侧栏分组头）。
func rotatingChevronReveal(c *ui.Context, open, visible bool, size float32, col ui.Color, reduced bool) ui.Element {
	pose := ui.Pose{Fade: 1}
	if open {
		pose.Rotate = 90
	}
	if visible {
		pose.Fade = 0
	}
	return ui.Icon(c, iconChevron).Size(size, size).TextColor(col).Shrink(0).
		AnimatePose(pose, animOrInstant(ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced))
}

// rotatingDropdownChevron 画 0°→180° 翻转的下拉选择箭头。
func rotatingDropdownChevron(c *ui.Context, open bool, size float32, col ui.Color, reduced bool) ui.Element {
	pose := ui.Pose{}
	if open {
		pose.Rotate = 180
	}
	return ui.Icon(c, iconChevronDown).Size(size, size).TextColor(col).Shrink(0).
		AnimatePose(pose, animOrInstant(ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced))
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

// segmentedState 是分段器指示块的状态：satin 的双沿差速液态指示器。
type segmentedState struct {
	edge motion.EdgeTrack
}

// plumeSegmented 是 Plume 的分段器：无外描边，2px 同心内衬，compact（24px）与常规（30px）两档。
// 选中块用 satin 的 EdgeTrack：前缘先伸向目标，后缘稍后跟上，落定时轻压一下；途中再点会从当前位置续接。
// 指示块在 Draw 里按 painter.Now() 推进，动画帧只重绘。
func plumeSegmented(c *ui.Context, key string, selected *int, labels []string, compact, reduced bool, p palette) (changed bool) {
	n := len(labels)
	if n == 0 {
		return false
	}
	if *selected < 0 || *selected >= n {
		*selected = 0
	}

	outerR := p.rBtn
	trackH := float32(30)
	cellH := float32(26)
	padX := float32(12)
	fontSize := float32(12.5)
	if compact {
		trackH = 24
		cellH = 20
		padX = 8
		fontSize = 11.5
		outerR = p.rSM
	}
	railR := max(float32(0), outerR-2)

	track := ui.Row(c.Key(key)).Height(trackH).Padding(2).Gap(2).Radius(outerR).Background(p.ink.Alpha(0.06)).AlignItems(ui.Center)
	st := ui.Local(track, "plume-seg", func() segmentedState { return segmentedState{} })
	trackRect := track.Bounds()

	itemRects := make([]ui.Rect, n)
	track.Children(func() {
		for i, label := range labels {
			act := *selected == i
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt-%d", key, i))).Height(cellH).Padding(0, padX).Radius(railR).
				Center().Cursor(ui.CursorPointer).Label(label)
			fg := p.inkMuted
			if act || btn.Hovered() {
				fg = p.ink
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
		d := p.darkMix
		if shadowAlpha := 0.14 * (1 - d); shadowAlpha > 0.005 {
			painter.Shadow(kr, railR, 0, 1, 2.5, 0, ui.RGBA(0, 0, 0, shadowAlpha))
		}
		painter.Fill(kr, p.shell.MixOklab(p.elevated, d), railR)
		if strokeAlpha := 0.06 * (1 - d); strokeAlpha > 0.005 {
			painter.Stroke(kr, p.ink.Alpha(strokeAlpha), railR, 0.5)
		}
	})
	return changed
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

// plumeCollapseTransition 对齐旧 Plume Collapse：展开 220ms 柔和淡入上浮；
// 正常流中收起/移除不做退出残影，避免下方兄弟容器上移时重叠。
func plumeCollapseTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration: 220 * time.Millisecond,
		Ease:     easePlumeOut,
		Enter:    &ui.Motion{Y: -4, Opacity: 0},
	}
}

// plumeCollapsibleBlock 用 satin 的折叠过渡做常规分组/说明块的展开收起（高度同步过渡）。
func plumeCollapsibleBlock(c *ui.Context, key string, open, reduced bool, body func()) {
	ui.Column(c.Key(key)).FillWidth().Clip().Children(func() {
		if !open {
			return
		}
		inner := ui.Column(c.Key(key + "-inner")).FillWidth()
		if !reduced {
			transition := motion.Collapse()
			transition.Height = true
			inner.Transition(transition)
		}
		inner.Children(body)
	})
}

// plumeCollapse 对齐旧 Plume Collapse（scroll.css .plume-reveal）：展开、收起时高度在 300ms 里长出、收回
// （--plume-t-slow），透明度 200ms（--plume-t-base），同用 --plume-e-out；下面的行跟着平滑推开、收拢。
// 收起时内容留到高度归零才放掉。外层在收起时也一直构建：动画从它记着的 0 起步，第一次点开才有过程；
// 打开着第一次构建（翻回来看历史）时原样出现，不演。
// 返回上一帧露出的高度：开关收起时用它给转录末尾垫空白（见 sessionView.holdTranscript）。
func plumeCollapse(c *ui.Context, key string, open, reduced bool, fn func()) float32 {
	target := float32(0)
	if open {
		target = 1
	}
	clip := ui.Column(c.Key(key)).FillWidth().Shrink(0)
	grow := clip.AnimateTo("collapse-grow", target, animOrInstant(ui.Animation{Duration: plumeDurationSlow, Ease: easePlumeOut}, reduced))
	fade := clip.AnimateTo("collapse-fade", target, animOrInstant(ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}, reduced))
	if !open && grow == 0 {
		return 0
	}
	shown := clip.Bounds().H
	clip.Opacity(fade)
	var body ui.Element
	clip.Children(func() {
		body = ui.Column(c.Key(key + "-body")).FillWidth().Shrink(0)
		body.Children(fn)
	})
	if grow < 1 {
		// 过渡中内容脱离文档流按自身高度排（同旧版 grid 行里 min-height: 0 的内容不被压扁），
		// 外层只裁切；不然里面定高的块（读文件的编辑器框）会跟着被压扁、还自己滚动。
		// 内容上一帧的高度：刚展开时是 0，下一帧量到真高再随进度长出来。
		body.Absolute().Top(0).Left(0).Right(0)
		clip.ClipY().Height(grow * body.Bounds().H)
	}
	return shown
}

// plumeScrollbarStyle 对齐旧 Plume scroll.css .plume-thumb：4px 细条离边 2px，指针移进滚动面时以
// ink-faint 半透明显出，停在滑块上或拖动时加深（mygo 的滚动条本身就只在悬停和拖动时显示）。
func plumeScrollbarStyle(p palette) ui.ScrollbarStyle {
	return ui.ScrollbarStyle{
		TrackWidth: 8,
		ThumbWidth: 4,
		MinLength:  28,
		Thumb:      p.inkFaint.Alpha(0.5),
		Hover:      p.inkFaint.Alpha(0.85),
		Active:     p.inkFaint.Alpha(0.85),
	}
}

// applyPlumeScrollbarWidth 把窗口主题的滚动条宽度设成旧 Plume scroll.css .plume-thumb 的：4px 细条离边 2px
// （轨道 8 = 滑块 4 + 两侧各 2）。没单独设样式的滚动面和编辑器都跟主题走；拖动时 mygo 往内容侧加宽 2px，
// 即旧版的 6px。mygo 内置滚动条悬停时只变色不加宽，旧版「指针停在滑块上变 6px」只有自绘的 plumeScrollThumb 做到。
// SetTheme 只管当前这一帧，所以每个窗口的 view 每帧开头都要调一次。
var (
	nativeLightTheme = ui.LightTheme()
	nativeDarkTheme  = ui.DarkTheme()
)

// applyPlumeThemeContext 在设置 Plume 4px 细滚动条的同时，于明暗过渡期同步 Oklab 插值原生 ui.Theme 语义色，
// 使 MyGo 内置控件（Toast、Tooltip、TreeBase、Editor、DiffView、输入框光标与滚动条）与自定义色板同频变色；
// 过渡落定后恢复 MyGo 原生主题，不改动 theme.Dark。
func applyPlumeThemeContext(c *ui.Context, p palette) {
	theme := *c.Theme()
	theme.ScrollbarStyle.TrackWidth = 8
	theme.ScrollbarStyle.ThumbWidth = 4
	if p.darkMix > themeTransitionSnapEpsilon && p.darkMix < 1-themeTransitionSnapEpsilon {
		lt, dt := nativeLightTheme, nativeDarkTheme
		d := p.darkMix
		theme.Background = lt.Background.MixOklab(dt.Background, d)
		theme.Surface = lt.Surface.MixOklab(dt.Surface, d)
		theme.SurfaceHover = lt.SurfaceHover.MixOklab(dt.SurfaceHover, d)
		theme.SurfacePressed = lt.SurfacePressed.MixOklab(dt.SurfacePressed, d)
		theme.Border = lt.Border.MixOklab(dt.Border, d)
		theme.Text = lt.Text.MixOklab(dt.Text, d)
		theme.TextMuted = lt.TextMuted.MixOklab(dt.TextMuted, d)
		theme.Inverse = lt.Inverse.MixOklab(dt.Inverse, d)
		theme.InverseText = lt.InverseText.MixOklab(dt.InverseText, d)
		theme.Scrollbar = lt.Scrollbar.MixOklab(dt.Scrollbar, d)
	}
	c.SetTheme(&theme)
}

func applyPlumeScrollbarWidth(c *ui.Context) {
	theme := *c.Theme()
	theme.ScrollbarStyle.TrackWidth = 8
	theme.ScrollbarStyle.ThumbWidth = 4
	c.SetTheme(&theme)
}

// plumeSubtleScrollbarStyle 返回更轻的滚动条样式，供浮层列表、侧栏与横向滚动表格共用。
func plumeSubtleScrollbarStyle(p palette, trackWidth float32) ui.ScrollbarStyle {
	if trackWidth <= 0 {
		trackWidth = 8
	}
	return ui.ScrollbarStyle{
		TrackWidth: trackWidth,
		ThumbWidth: 4,
		MinLength:  24,
		Thumb:      p.ink.Alpha(0.18),
		Hover:      p.ink.Alpha(0.36),
		Active:     p.ink.Alpha(0.50),
	}
}

// plumeScrollThumb 在滚动面上层自绘竖滑块，对齐旧 Plume Scroller.tsx + scroll.css .plume-thumb：
// 4px 细条离右边 2px、ink-faint；指针移进滚动面时淡到 0.5，停在滑块上或拖动时 0.85 并加宽到 6px
// （主要往左长，外缘只往外挪 1px）。看不见时也能抓，抓取区比滑块宽、往里伸（inset -4px -2px -4px -9px）。
// mygo 内置滚动条悬停时不加宽，所以调用方关掉内置的（Scrollbars(false)），把它放进滚动面的外层。
// st 是滚动面的 ScrollState，viewH 是滚动面上一帧的高度，hostHovered 是指针在不在滚动面上。
func plumeScrollThumb(c *ui.Context, key string, st *ui.ScrollState, viewH float32, hostHovered, reduced bool, p palette) {
	if viewH <= 0 || st.MaxY <= 1 {
		return
	}
	thumbH := max(float32(28), viewH/(st.MaxY+viewH)*viewH)
	travel := viewH - thumbH
	top := travel * min(1, max(0, st.Y/st.MaxY))
	grab := ui.Box(c.Key(key)).Absolute().Top(top - 4).Right(0).Width(15).Height(thumbH + 8).ZIndex(20)
	if _, dy, dragging := grab.Dragged(); dragging && dy != 0 && travel > 0 {
		// 拖动按视口和内容的比例换算成滚动距离；直接写 Y，滚动面当成读者自己滚的（停止跟随底部）。
		st.Y = min(st.MaxY, max(0, st.Y+dy*st.MaxY/travel))
	}
	hot := grab.Hovered() || grab.Pressed()
	targetOpacity := float32(0)
	if hostHovered {
		targetOpacity = 0.5
	}
	targetWidth := float32(4)
	if hot {
		targetOpacity = 0.85
		targetWidth = 6
	}
	opacity := grab.AnimateTo("thumb-opacity", targetOpacity, animOrInstant(ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}, reduced))
	width := grab.AnimateTo("thumb-width", targetWidth, animOrInstant(ui.Animation{Duration: motion.DurationInstant, Ease: easePlumeOut}, reduced))
	grab.Children(func() {
		ui.Box(c).Absolute().Top(4).Right(2 - (width-4)/2).Width(width).Height(thumbH).
			Radius(width / 2).Background(p.inkFaint).Opacity(opacity).IgnoreInput(true)
	})
}

// plumeEdgeFadeGradient 返回对齐旧 Plume scroll.css 的 8 段 ease-out 边缘渐隐梯度。
// angle=180 为顶缘自上而下渐隐，angle=0 为底缘自下而上渐隐。
func plumeEdgeFadeGradient(base ui.Color, angle float32) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: angle,
		Stops: []ui.GradientStop{
			{Color: base.Alpha(1.00), At: 0.00},
			{Color: base.Alpha(0.94), At: 0.12},
			{Color: base.Alpha(0.81), At: 0.26},
			{Color: base.Alpha(0.62), At: 0.41},
			{Color: base.Alpha(0.40), At: 0.57},
			{Color: base.Alpha(0.20), At: 0.72},
			{Color: base.Alpha(0.06), At: 0.86},
			{Color: base.Alpha(0.00), At: 1.00},
		},
	}
}

// verticalFadeMask 生成与 Plume scroll.css .plume-fade-y 相同 ease-out 曲线的竖向遮罩，供浮层滚动正文使用。
func verticalFadeMask(topFrac, bottomFrac float32) ui.LinearGradient {
	solid := ui.RGB(0, 0, 0)
	stops := make([]ui.GradientStop, 0, 16)
	if topFrac > 0.002 {
		stops = append(stops,
			ui.GradientStop{Color: ui.Transparent, At: 0},
			ui.GradientStop{Color: solid.Alpha(0.19), At: topFrac * 0.26},
			ui.GradientStop{Color: solid.Alpha(0.60), At: topFrac * 0.57},
			ui.GradientStop{Color: solid.Alpha(0.94), At: topFrac * 0.86},
			ui.GradientStop{Color: solid, At: topFrac},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 0})
	}
	if bottomFrac > 0.002 {
		bStart := max(topFrac, 1-bottomFrac)
		stops = append(stops,
			ui.GradientStop{Color: solid, At: bStart},
			ui.GradientStop{Color: solid.Alpha(0.94), At: 1 - bottomFrac*0.86},
			ui.GradientStop{Color: solid.Alpha(0.60), At: 1 - bottomFrac*0.57},
			ui.GradientStop{Color: solid.Alpha(0.19), At: 1 - bottomFrac*0.26},
			ui.GradientStop{Color: ui.Transparent, At: 1},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 1})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}

// plumeAnimatedText 统一 plumeRollText 与 plumeSwapText 的宽度缓动与词切换淡入内核。
func plumeAnimatedText(
	c *ui.Context,
	key, slot, text string,
	fontSize float32,
	baseCol, litCol ui.Color,
	glide, shrinkable, reduced bool,
	widthDur, enterDur time.Duration,
	enterY float32,
) {
	textW, _ := c.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	targetW := textW + 2
	wrap := ui.Box(c.Key(key)).Height(fontSize * 1.45).Justify(ui.Center).Clip()
	if shrinkable {
		wrap.Shrink(1).MinWidth(0)
	} else {
		wrap.Shrink(0)
	}
	w := wrap.AnimateTo(slot, targetW, animOrInstant(ui.Animation{Duration: widthDur, Ease: easePlumeOut}, reduced))
	wrap.Width(w)
	wrap.Children(func() {
		inner := ui.Box(c.Key(key + ":" + text)).AlignItems(ui.Center)
		if !reduced {
			animateFrom(c, inner, ui.Pose{Y: enterY, Fade: 1}, ui.Pose{}, ui.Animation{Duration: enterDur, Ease: easePlumeOut})
		}
		inner.Children(func() {
			if glide {
				plumeGlideText(c, text, fontSize, baseCol, litCol, reduced)
			} else {
				ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).SingleLine()
			}
		})
	})
}

// plumeRollText 对齐旧 Plume RollWords：换词时从上方 5px 柔和落入，并平滑缓动外框宽度推开后续内容。
func plumeRollText(c *ui.Context, key, text string, fontSize float32, baseCol, litCol ui.Color, glide, reduced bool) {
	plumeAnimatedText(c, key, "roll-w", text, fontSize, baseCol, litCol, glide, false, reduced, plumeDurationReveal, plumeDurationReveal, -5)
}

// plumeSwapText 对齐旧 Plume SwapText：短语切换时平滑缓动宽度并轻柔淡入，防止推挤后续箭头与读数跳动。
func plumeSwapText(c *ui.Context, key, text string, fontSize float32, baseCol, litCol ui.Color, glide, reduced bool) {
	plumeAnimatedText(c, key, "swap-w", text, fontSize, baseCol, litCol, glide, true, reduced, plumeDurationBase, motion.DurationSmall, 0)
}

type heldKeyState struct {
	shown   string
	since   time.Time
	pending string
}

// plumeHeldKey 对齐旧 Plume useHeldKey：短语变化后至少保持 hold（650ms）再切，避免连续快工具引起运行行/组标题频闪。
func plumeHeldKey(c *ui.Context, el ui.Element, slot, current string, hold time.Duration, reduced bool) string {
	st := ui.Local(el, slot, func() heldKeyState { return heldKeyState{} })
	now := c.Now()
	if st.shown == "" || current == "" || hold <= 0 || reduced {
		st.shown = current
		st.since = now
		st.pending = ""
		return current
	}
	if current == st.shown {
		st.pending = ""
		return st.shown
	}
	elapsed := now.Sub(st.since)
	if elapsed >= hold {
		st.shown = current
		st.since = now
		st.pending = ""
		return st.shown
	}
	st.pending = current
	c.After(hold - elapsed)
	return st.shown
}

// plumeCountUp 对齐旧 Plume useCountUp：驱动 token 数单调缓走（520ms）与 tok/s 双向缓走（240ms）。
func plumeCountUp(c *ui.Context, el ui.Element, slot string, target float32, dur time.Duration, bidirectional, reduced bool) float32 {
	if reduced || dur <= 0 {
		return target
	}
	prev := ui.Local(el, slot+"-max", func() float32 { return target })
	if !bidirectional && target < *prev {
		target = *prev
	}
	*prev = target
	return el.AnimateTo(slot, target, ui.Animation{Duration: dur, Ease: easePlumeOut})
}
