// render_streaming.go 渲染流式界面与图表生成中的「裁纸取景窗 + 极淡纸边游光」占位条，统一服务 ```ui、网页预览与 Mermaid。
package nativeui

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// StreamingPlaceholderHeight 定义流式占位横条的统一高度（32px），确保 ```ui 首节点接替与 Mermaid 展开均无高度回缩或大跳动。
const StreamingPlaceholderHeight float32 = theme.HeightForm

const (
	streamingCardMaxWidth float32 = 320
	streamingCardRadius   float32 = 10
	streamingBorderWidth  float32 = 1
	streamingAnimFPS      float32 = 30

	streamingBorderPeriod = 3800 * time.Millisecond
	streamingWindowPeriod = 2400 * time.Millisecond
	streamingRulerPeriod  = 1800 * time.Millisecond

	streamingMiniWinW      float32 = 26
	streamingMiniWinH      float32 = 18
	streamingMiniWinRadius float32 = 4

	streamingRulerW float32 = 18
	streamingRulerH float32 = 10
)

// streamingPrismBorderShader 在 1px 圆角细边上解析绘制极克制的慢速巡游折光，零 ClipMask 且与 Satin 卡片边色一致。
var streamingPrismBorderShader = shader.MustCompile(`package main

var BaseBorder vec4
var LitBorder vec4
var AccentBorder vec4
var Radius float
var BorderW float
var Phase float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	half := max(sz*0.5, vec2(1.0))
	p := pos - half
	r := min(Radius, min(half.x, half.y))
	q := abs(p) - (half - vec2(r))
	sd := length(max(q, vec2(0.0))) + min(max(q.x, q.y), 0.0) - r

	ps := pixelScale()
	outerCov := clamp(-sd*ps+0.5, 0.0, 1.0)
	innerCov := clamp((sd+BorderW)*ps+0.5, 0.0, 1.0)
	ring := outerCov * innerCov
	if ring <= 0.002 {
		return vec4(0.0)
	}

	scaled := p / half
	dir := scaled / max(length(scaled), 1e-4)
	ang := Phase * 6.2831853072
	dotv := dot(dir, vec2(cos(ang), sin(ang)))

	broad := clamp((dotv-0.52)/0.48, 0.0, 1.0)
	broad = broad * broad * (3.0 - 2.0*broad)
	peak := clamp((dotv-0.80)/0.20, 0.0, 1.0)
	peak = peak * peak * (3.0 - 2.0*peak)

	col := mix(BaseBorder, LitBorder, broad)
	col = mix(col, AccentBorder, peak)
	outA := col.a * ring
	if outA <= 0.002 {
		return vec4(0.0)
	}
	return vec4(col.rgb*outA, outA)
}
`)

var (
	prismBaseUniform   = streamingPrismBorderShader.Uniform("BaseBorder")
	prismLitUniform    = streamingPrismBorderShader.Uniform("LitBorder")
	prismAccentUniform = streamingPrismBorderShader.Uniform("AccentBorder")
	prismRadiusUniform = streamingPrismBorderShader.Uniform("Radius")
	prismBorderUniform = streamingPrismBorderShader.Uniform("BorderW")
	prismPhaseUniform  = streamingPrismBorderShader.Uniform("Phase")
)

var streamingRulerHeights = [5]float32{4, 7.5, 5, 9.5, 4}

// RenderStreamingPlaceholder 在界面或图表流式生成尚未有可展示画面时渲染单条 32px 裁纸取景窗占位（带极淡纸边游光）。
func RenderStreamingPlaceholder(key string, labels Labels, reduced bool) ui.Element {
	pal := theme.Reader()
	palReduced := theme.ReducedOf(pal)
	// 因为主窗与副窗经 theme.Bind 挂载动态色板解析器，所以动态作用域只跟踪响应式 palReduced()，
	// 避免挂载期静态 reduced=true 锁死动画、破坏设置中热关闭 ReduceMotion 后的恢复；
	// 静态作用域（StaticReader / ThemedBox / 未绑定单测）则继续沿用入参 reduced。
	_, isStaticScope := theme.Scoped()
	staticScope := !theme.IsBound() || isStaticScope
	isReduced := func() bool {
		if staticScope {
			return reduced || palReduced()
		}
		return palReduced()
	}

	lbl := labels.withDefaults()
	prismVals := streamingPrismBorderShader.NewValues()

	card := ui.Row().Key(key+"-streaming").Style(
		s.Width(s.Fill),
		s.MaxWidth(streamingCardMaxWidth),
		s.Height(StreamingPlaceholderHeight),
		s.NoShrink(true),
		s.Padding(0, 11, 0, 8),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.Space10),
	)
	theme.RepaintOn(card, pal)
	card.Draw(func(painter *ui.Painter, rect ui.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		cur := pal.Peek()
		red := painter.ReduceMotion() || ui.Untrack(isReduced)
		phase := float32(0)
		if !red {
			phase = streamingCyclePhase(painter.Now(), streamingBorderPeriod)
			// 仅在非减弱动效态申请节能帧率，避免减弱动效态残留定时重绘。
			painter.AnimationFrameRate(streamingAnimFPS)
		}
		paintStreamingCardShell(painter, rect, cur, phase, red, prismVals)
	})

	card.Children(func() {
		ui.Row().Style(
			s.Align(s.Center),
			s.Gap(theme.Space10),
			s.Grow(1),
			s.MinWidth(0),
		).Children(func() {
			buildStreamingMiniWindow(key+"-preview", pal, isReduced)
			primitive.Text(primitive.TextSpec{
				Key:           key + "-label",
				Value:         func() string { return lbl.Streaming },
				Size:          primitive.SizeControl,
				Tone:          primitive.TextFaint,
				GlideLitColor: theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink }),
				SingleLine:    true,
				Grow:          true,
				Glide:         func() bool { return !isReduced() },
			})
		})
		buildStreamingRuler(key+"-ruler", pal, isReduced)
	})
	return card
}

// streamingCyclePhase 基于全局时钟连续取模计算周期相位，避免虚拟列表回收或上层重挂时动画相位归零回弹。
func streamingCyclePhase(now time.Time, period time.Duration) float32 {
	periodMs := float64(period) / float64(time.Millisecond)
	if periodMs <= 0 {
		return 0
	}
	ms := math.Mod(float64(now.UnixMilli()), periodMs)
	if ms < 0 {
		ms += periodMs
	}
	return float32(ms / periodMs)
}

func paintStreamingCardShell(
	painter *ui.Painter,
	rect ui.Rect,
	cur theme.Palette,
	phase float32,
	reduced bool,
	vals *shader.Values,
) {
	painter.Fill(rect, cur.Card, streamingCardRadius)
	if reduced {
		painter.Border(rect, cur.LineSoft, streamingBorderWidth, streamingCardRadius)
		return
	}
	if painter.Accelerated() && vals != nil {
		litCol := cur.LineSoft.MixOklab(cur.Ink, theme.Lerp(0.26, 0.34, cur.DarkMix))
		accentCol := litCol.MixOklab(cur.Accent, theme.Lerp(0.30, 0.36, cur.DarkMix))
		vals.Color(prismBaseUniform, cur.LineSoft).
			Color(prismLitUniform, litCol).
			Color(prismAccentUniform, accentCol).
			Float(prismRadiusUniform, streamingCardRadius).
			Float(prismBorderUniform, streamingBorderWidth).
			Float(prismPhaseUniform, phase)
		streamingPrismBorderShader.Draw(painter, rect, shader.Options{Values: vals})
		return
	}
	painter.Border(rect, cur.LineSoft, streamingBorderWidth, streamingCardRadius)
	paintStreamingSoftBorderGlint(painter, rect, cur, phase)
}

func paintStreamingSoftBorderGlint(painter *ui.Painter, rect ui.Rect, cur theme.Palette, phase float32) {
	inset := streamingCardRadius
	spanW := rect.W - inset*2
	if spanW <= 8 {
		return
	}
	// 软件渲染路径用顶/底 1px 轻渐变替代 Kage 环绕着色器，并在入出圆角处平滑渐隐避免硬切。
	travel := phase * 2
	topEdge := travel < 1
	u := travel
	if !topEdge {
		u = 2 - travel
	}
	edgeFade := float32(math.Sin(float64(u) * math.Pi))
	if edgeFade <= 0.02 {
		return
	}
	litCol := cur.LineSoft.MixOklab(cur.Ink, theme.Lerp(0.24, 0.32, cur.DarkMix)*edgeFade)
	peakCol := litCol.MixOklab(cur.Accent, theme.Lerp(0.26, 0.32, cur.DarkMix)*edgeFade)
	clearCol := litCol.Alpha(0)
	lo := max(float32(0), u-0.24)
	hi := min(float32(1), u+0.24)
	if hi <= lo {
		return
	}
	mid := min(hi, max(lo, u))
	edgeY := rect.Y
	if !topEdge {
		edgeY = rect.Y + rect.H - streamingBorderWidth
	}
	edgeRect := ui.Rect{X: rect.X + inset, Y: edgeY, W: spanW, H: streamingBorderWidth}
	painter.FillGradient(edgeRect, ui.LinearGradient{
		Angle: 90,
		Stops: []ui.GradientStop{
			{Color: clearCol, At: lo},
			{Color: peakCol, At: mid},
			{Color: clearCol, At: hi},
		},
	}, 0.5)
}

func buildStreamingMiniWindow(key string, pal ui.Reader[theme.Palette], isReduced func() bool) {
	win := ui.Box().Key(key).Style(
		s.Width(streamingMiniWinW),
		s.Height(streamingMiniWinH),
		s.NoShrink(true),
	)
	theme.RepaintOn(win, pal)
	win.Draw(func(painter *ui.Painter, rect ui.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		cur := pal.Peek()
		red := painter.ReduceMotion() || ui.Untrack(isReduced)
		var w1, w2, w3 float32
		if red {
			w1, w2, w3 = 0.78, 0.62, 0.85
		} else {
			phase := float64(streamingCyclePhase(painter.Now(), streamingWindowPeriod))
			painter.AnimationFrameRate(streamingAnimFPS)
			w1 = streamingBreathWave(phase, 0, 0.36, 0.96)
			w2 = streamingBreathWave(phase, 0.35/2.4, 0.36, 0.96)
			w3 = streamingBreathWave(phase, 0.70/2.4, 0.32, 1.00)
		}

		painter.Fill(rect, cur.Shell, streamingMiniWinRadius)
		painter.Border(rect, cur.Line, 1, streamingMiniWinRadius)

		inkBase := theme.Lerp(0.11, 0.14, cur.DarkMix)
		accBase := theme.Lerp(0.16, 0.22, cur.DarkMix)
		const (
			pad float32 = 2.5
			gap float32 = 1.8
			rad float32 = 1.2
		)
		innerW := max(float32(0), rect.W-pad*2)
		topH := float32(4)
		botY := rect.Y + pad + topH + gap
		botH := max(float32(0), rect.H-pad*2-topH-gap)
		leftW := min(float32(8), max(float32(0), innerW-gap))
		rightW := max(float32(0), innerW-leftW-gap)

		painter.Fill(ui.Rect{X: rect.X + pad, Y: rect.Y + pad, W: innerW, H: topH}, cur.Ink.Alpha(inkBase*w1), rad)
		painter.Fill(ui.Rect{X: rect.X + pad, Y: botY, W: leftW, H: botH}, cur.Ink.Alpha(inkBase*w2), rad)
		painter.Fill(ui.Rect{X: rect.X + pad + leftW + gap, Y: botY, W: rightW, H: botH}, cur.Accent.Alpha(accBase*w3), rad)
	})
}

func buildStreamingRuler(key string, pal ui.Reader[theme.Palette], isReduced func() bool) {
	ruler := ui.Box().Key(key).Style(
		s.Width(streamingRulerW),
		s.Height(streamingRulerH),
		s.NoShrink(true),
	)
	theme.RepaintOn(ruler, pal)
	ruler.Draw(func(painter *ui.Painter, rect ui.Rect) {
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		cur := pal.Peek()
		red := painter.ReduceMotion() || ui.Untrack(isReduced)
		phase := float64(0)
		if !red {
			phase = float64(streamingCyclePhase(painter.Now(), streamingRulerPeriod))
			painter.AnimationFrameRate(streamingAnimFPS)
		}

		const (
			barW float32 = 1.5
			gap  float32 = 2.5
		)
		for i, baseH := range streamingRulerHeights {
			alpha := float32(0.34)
			scaleY := float32(1)
			if !red {
				wave := streamingBreathWave(phase, float64(i)*0.16/1.8, 0, 1)
				alpha = 0.20 + 0.56*wave
				scaleY = 0.75 + 0.25*wave
			}
			h := min(rect.H, baseH*scaleY)
			x := rect.X + float32(i)*(barW+gap)
			y := rect.Y + (rect.H - h)
			painter.Fill(ui.Rect{X: x, Y: y, W: barW, H: h}, cur.InkFaint.Alpha(alpha), 0.8)
		}
	})
}

func streamingBreathWave(phase, delayFrac float64, lo, hi float32) float32 {
	u := phase - delayFrac
	u -= math.Floor(u)
	wave := float32(0.5 - 0.5*math.Cos(u*2*math.Pi))
	return lo + (hi-lo)*wave
}
