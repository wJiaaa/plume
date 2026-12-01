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
	plumeDurationQuick  = 120 * time.Millisecond // --plume-t-quick
	plumeDurationBase   = 200 * time.Millisecond // --plume-t-base
	plumeDurationReveal = 260 * time.Millisecond // --plume-t-reveal
	plumeDurationSlow   = 300 * time.Millisecond // --plume-t-slow
	plumeDurationArrive = 450 * time.Millisecond // --plume-t-arrive

	// userBubbleSentWindow 对齐旧 Plume UserBubble.tsx 的 SENT_JUST_NOW（3000ms）。
	userBubbleSentWindow = 3 * time.Second

	// 对齐旧 Plume motion.css .plume-glide：2.6s 周期，前 48% 扫过文字，后 52% 保持安静底色留白。
	plumeGlidePeriodMs   = 2600.0
	plumeGlideActiveFrac = 0.48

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

// drawActionSpinner 对齐原版 Plume ActionSpinner（motion.css .plume-arc）：
// 0.18 淡圆轨 + 110° 亮弧 1100ms 匀速旋转；减少动态效果时隐藏亮弧并把轨道提亮到 0.5。
func drawActionSpinner(c *ui.Context, size float32, col ui.Color, reduced bool) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		boxSize := min(r.W, r.H)
		strokeW := max(float32(1.2), boxSize*(2.0/24.0))
		rad := max(float32(1), boxSize*(10.0/24.0))
		track := (&ui.Path{}).Circle(cx, cy, rad)
		if reduced {
			painter.StrokePath(track, strokeW, col.Alpha(0.5))
			return
		}
		painter.StrokePath(track, strokeW, col.Alpha(0.18))
		painter.AnimationFrameRate(thinkingOrbFrameRate)
		start := float32(math.Mod(float64(painter.Now().UnixMilli()), 1100.0) / 1100.0)
		const arcLen float32 = 19.2 / (2 * math.Pi * 10)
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

type poseFromState struct {
	armed         bool
	armedAt       time.Time
	hadZeroBounds bool
	started       bool
}

// animateFrom 让元素第一次构建时摆在 from，下一帧起按 anim 走向 to。mygo 第一次拿到姿态会直接摆上去，
// 所以要先摆起点、再要一帧给终点。若同一帧内因事件消费或悬停节点消失触发多轮 pass，须继续保持在 from，
// 直到该帧真正提交后再切到 to，避免 Pass 2 在 samplePose 首次提交前把动画覆写吞掉。
func animateFrom(c *ui.Context, el ui.Element, from, to ui.Pose, anim ui.Animation) {
	st := ui.Local(el, "plume-pose-started", func() poseFromState { return poseFromState{} })
	now := c.Now()
	b := el.Bounds()
	if !st.armed {
		st.armed = true
		st.armedAt = now
		st.hadZeroBounds = b.W == 0 && b.H == 0
		el.AnimatePose(from, anim)
		c.AnimationFrame()
		return
	}
	if !st.started {
		sameFrame := !now.After(st.armedAt) && (!st.hadZeroBounds || (b.W == 0 && b.H == 0))
		if sameFrame {
			el.AnimatePose(from, anim)
			c.AnimationFrame()
			return
		}
		st.started = true
	}
	el.AnimatePose(to, anim)
}

type mountFreshState struct {
	seenAt        time.Time
	hadZeroBounds bool
	settled       bool
}

// isFreshMount 判断容器是否正处于首次挂载的同一帧（含该帧内的多轮 pass），对齐旧 Plume Arrival.fresh：
// 打开、切回会话或新开独立窗口时已有消息不播入场动画；下一帧起返回 false，再发出的消息按实时到达处理。
func isFreshMount(c *ui.Context, container ui.Element) bool {
	st := ui.Local(container, "plume-fresh-mount", func() mountFreshState { return mountFreshState{} })
	if st.settled {
		return false
	}
	now := c.Now()
	b := container.Bounds()
	if st.seenAt.IsZero() {
		st.seenAt = now
		st.hadZeroBounds = b.W == 0 && b.H == 0
		return true
	}
	sameFrame := !now.After(st.seenAt) && (!st.hadZeroBounds || (b.W == 0 && b.H == 0))
	if sameFrame {
		return true
	}
	st.settled = true
	return false
}

type userBubbleArriveState struct {
	startAt time.Time
	sentAt  time.Time
	done    bool
}

// userBubbleArriveTransform 计算用户消息气泡入场在时刻 elapsed 下的位移与缩放，
// 严格对齐旧 Plume conversation.css .plume-user-arrive + theme.css：
// 450ms、cubic-bezier(0.34, 1.3, 0.64, 1)、translateY(6px) scale(0.92) -> 原位、无淡入。
func userBubbleArriveTransform(elapsed time.Duration) (y, scale float32, done bool) {
	if elapsed <= 0 {
		return 6, 0.92, false
	}
	if elapsed >= plumeDurationArrive {
		return 0, 1, true
	}
	frac := float32(elapsed) / float32(plumeDurationArrive)
	p := easePlumeOvershoot(frac)
	return 6 * (1 - p), 0.92 + 0.08*p, false
}

// applyUserBubbleArrive 对齐旧 Plume UserBubble.tsx + conversation.css .plume-user-arrive：
// 1. 变换原点 (1, 0.5)，自 translateY(6px) scale(0.92) 按 450ms cubic-bezier(0.34, 1.3, 0.64, 1) 落定微弹，不淡入；
// 2. 直接按视图时钟从第 0 帧推进，避免 AnimatePose 首两帧停在起点造成的起步发沉感与同帧多 pass 吞动画；
// 3. 按窗口独立跟踪单次播放，且尊重应用三态 ReduceMotion（含「关闭」覆盖系统减少动态效果）；
// 4. 首次挂载帧（freshMount，对应旧版 Arrival.fresh）、超时消息（>=3s）与虚拟列表重挂均不重播。
func applyUserBubbleArrive(c *ui.Context, row ui.Element, m *chatMessage, freshMount, reduced bool) {
	if m == nil || m.sentAt.IsZero() {
		return
	}
	tracker := *ui.Local(c.Root(), "plume-user-arrive-tracker", func() map[int]*userBubbleArriveState {
		return map[int]*userBubbleArriveState{}
	})
	bound := ui.Local(row, "plume-user-arrive-bound", func() bool { return false })
	st, exists := tracker[m.id]
	if !exists {
		// 顺手清理早已超过新鲜窗口的已完成记录，避免长会话无限增长。
		if len(tracker) > 32 {
			for id, item := range tracker {
				if item.done && time.Since(item.sentAt) >= userBubbleSentWindow {
					delete(tracker, id)
				}
			}
		}
		if reduced || freshMount || time.Since(m.sentAt) >= userBubbleSentWindow {
			tracker[m.id] = &userBubbleArriveState{sentAt: m.sentAt, done: true}
			return
		}
		st = &userBubbleArriveState{startAt: c.Now(), sentAt: m.sentAt}
		tracker[m.id] = st
		*bound = true
	} else {
		if st.done || reduced || !*bound {
			// 已播完、开启减少动态效果或元素卸载重挂（滚出回收/切走切回）时不再重播。
			st.done = true
			return
		}
	}

	y, scale, done := userBubbleArriveTransform(c.Now().Sub(st.startAt))
	if done {
		st.done = true
		return
	}
	// 先 Scale 再 Translate 对应矩阵 T(0, y) * S(scale, scale)，与 CSS translateY(y) scale(scale) 完全一致。
	row.TransformOrigin(1, 0.5).Scale(scale, scale).Translate(0, y)
	c.AnimationFrame()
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

// rotatingChevron 画 0°→90° 旋转的展开/折叠小箭头，统一曲线（200ms --plume-e-out）与基线微调。
func rotatingChevron(c *ui.Context, open bool, size float32, col ui.Color, offsetY float32, reduced bool) ui.Element {
	pose := ui.Pose{Y: offsetY}
	if open {
		pose.Rotate = 90
	}
	return ui.Icon(c, iconChevron).Size(size, size).TextColor(col).Shrink(0).
		AnimatePose(pose, animOrInstant(ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}, reduced))
}

// toolChevron 对齐旧 Plume tool-group.css .tool-chevron：12px、下沉 0.25px 居中、
// 旋转走 200ms --plume-e-out，显隐走 120ms --plume-e-soft（可展开时 0.80 透明度，不可展开时透明占位防行内跳动）。
func toolChevron(c *ui.Context, key string, open, shown bool, col ui.Color, reduced bool) ui.Element {
	ic := ui.Icon(c.Key(key), iconChevron).Size(12, 12).TextColor(col).Shrink(0)
	targetAlpha := float32(0)
	if shown {
		targetAlpha = 0.80
	}
	alpha := targetAlpha
	if !reduced {
		alpha = ic.AnimateTo("tool-chev-alpha", targetAlpha, ui.Animation{
			Duration:  plumeDurationQuick,
			Ease:      easePlumeSoft,
			NonMotion: true,
		})
	} else {
		ic.Jump("tool-chev-alpha", targetAlpha)
	}
	ic.Opacity(alpha)
	pose := ui.Pose{Y: 0.25}
	if open {
		pose.Rotate = 90
	}
	return ic.AnimatePose(pose, animOrInstant(ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}, reduced))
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

// plumeGlidePhase 返回全局同步的 2.6s 线性循环相位 [0, 1)，保证换句或同行元素扫光连续不断光。
func plumeGlidePhase(now time.Time) float32 {
	ms := math.Mod(float64(now.UnixMilli()), plumeGlidePeriodMs)
	if ms < 0 {
		ms += plumeGlidePeriodMs
	}
	return float32(ms / plumeGlidePeriodMs)
}

// plumeGlideFallbackGlow 是软件渲染降级路径的同节奏亮度曲线（前 48% 扫亮，后 52% 安静底色）。
func plumeGlideFallbackGlow(phase float32) float32 {
	if phase <= 0 || phase >= plumeGlideActiveFrac {
		return 0
	}
	s := math.Sin(float64(phase/plumeGlideActiveFrac) * math.Pi)
	return float32(s * s)
}

// plumeGlideShader 对齐 Electron .plume-glide（100deg 倾斜、2.6s 线性循环、300% 扫程留出清晰呼吸留白）：
// 光带半宽按文字有效宽度在 [28, 56] DIP 内受控封顶，短文案不挤成光点、长文案不拉成宽糊块；
// 前 48% 周期干脆扫过文字，后 52% 保持安静底色；钟形曲线 pow(smoothstep, 1.5) 核心纯亮、边缘干净收口。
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

	// 100deg 倾斜（tan(10deg) ≈ 0.1763），按 DIP 垂直偏移确保倾角不随文长变形。
	slant := h * 0.17632698
	diag := pos.x + (pos.y-h*0.5)*0.17632698

	band := clamp(w*0.18, 28.0, 56.0)
	start := -band - slant*0.5
	end := w + band + slant*0.5

	// 前 48% 周期从 -band 扫到 w+band，余下 52% 留在文字右侧之外保持安静底色。
	sweep := Phase / 0.48
	center := start + sweep*(end-start)
	dist := abs(diag - center)
	t := clamp(1.0-dist/band, 0.0, 1.0)
	s := t * t * (3.0 - 2.0*t)
	glow := s * sqrt(max(s, 0.0))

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

// plumeGlideText 画 2.6s 一遍的扫光文字，支持缩窄裁切并与相邻 ui.Text 精确垂直居中对齐。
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
	ui.Box(c).Size(boxW, h).Shrink(1).MinWidth(0).Clip().Role(ui.RoleText).Label(text).Draw(func(painter *ui.Painter, r ui.Rect) {
		if text == "" || r.W <= 0 {
			return
		}
		painter.AnimationFrameRate(decorativeFrameRate)
		phase := plumeGlidePhase(painter.Now())
		drawY := r.Y + (r.H-textH)/2
		if painter.Accelerated() {
			spanW := max(float32(1), min(r.W, textW))
			plumeGlideShader.Fill(painter, ui.Rect{X: r.X, Y: drawY, W: spanW, H: max(textH, 1)}, shader.Options{
				Uniforms: map[string]any{
					"BaseColor": baseCol,
					"LitColor":  litCol,
					"Phase":     phase,
					"SpanWidth": spanW,
				},
			}, func() {
				painter.Text(r.X, drawY, text, fontSize, ui.RGB(255, 255, 255))
			})
			return
		}
		// 没有 GPU（如 headless Tester）时退化成同节奏的整行明暗起伏。
		col := baseCol.Mix(litCol, plumeGlideFallbackGlow(phase))
		painter.Text(r.X, drawY, text, fontSize, col)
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
		if p.dark {
			painter.Fill(kr, p.elevated, railR)
		} else {
			painter.Shadow(kr, railR, 0, 1, 2.5, 0, ui.RGBA(0, 0, 0, 0.14))
			painter.Fill(kr, p.shell, railR)
			painter.Stroke(kr, p.ink.Alpha(0.06), railR, 0.5)
		}
	})
	return changed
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
		paintThinkingOrbFrame(painter, r, frame, p.dark)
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

type critSpring struct {
	at    float64
	speed float64
}

// advanceCritSpring 对齐 Electron packages/client/ui/src/scroll/spring.ts：
// 临界阻尼弹簧朝 target 推进 dtMs 毫秒的精确解析解，步长再大也不会过冲或发散。
func advanceCritSpring(s *critSpring, target, omega, dtMs float64) {
	offset := s.at - target
	decay := math.Exp(-omega * dtMs)
	pull := s.speed + omega*offset
	s.at = target + (offset+pull*dtMs)*decay
	s.speed = (s.speed - omega*pull*dtMs) * decay
}

type revealRowsState struct {
	initialized bool
	seenRows    int
	pendingRows int
	lastTotalH  float64
	ramp        critSpring
	shown       critSpring
	lastAt      time.Time
	active      bool
}

const (
	// revealRowsTauMs 对齐 Electron scroll/reveal.ts REVEAL_TAU（70ms）：
	// 前一级弹簧时间常数 70ms，后一级 35ms（2*omega），连续来行时速度无缝衔接不落零。
	revealRowsTauMs = 70.0
)

// plumeRevealRows 对齐 Electron packages/client/ui/src/scroll/reveal.ts（useRevealRows）：
// 整张工具卡片共用同一个负底裁切露出量 + 双级串联临界阻尼弹簧（ramp → shown），
// 而不是每行独立起停的高度曲线：连续工具调用到来时把新增高度直接叠加到两级弹簧上，
// 位置、速度与加速度全程连续，消除“来一行顶一下、停一下”；打开历史卡片或减少动态效果时首帧满高显示。
func plumeRevealRows(c *ui.Context, key string, rowCount int, live, reduced bool, fn func()) {
	clip := ui.Column(c.Key(key)).FillWidth().Shrink(0)
	st := ui.Local(clip, "reveal-rows", func() revealRowsState { return revealRowsState{} })

	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column(c.Key(key + "-inner")).FillWidth().Shrink(0)
		inner.Children(fn)
	})

	now := c.Now()
	innerH := float64(inner.Bounds().H)

	if reduced {
		st.initialized = true
		st.seenRows = rowCount
		st.pendingRows = 0
		st.lastTotalH = innerH
		st.ramp = critSpring{}
		st.shown = critSpring{}
		st.lastAt = now
		st.active = false
		return
	}

	if !st.initialized {
		st.initialized = true
		st.seenRows = rowCount
		st.lastTotalH = innerH
		st.lastAt = now
		return
	}

	// 新行刚追加的那一帧，inner.Bounds().H 仍是上一帧的旧高：先标记待吸收并按旧高度锁住外框，
	// 下一帧量到真实新高后把增量无缝叠加到两级弹簧里（对齐 Electron useLayoutEffect 先藏新行）。
	if rowCount > st.seenRows {
		if live && st.lastTotalH > 0 {
			st.pendingRows += rowCount - st.seenRows
			st.active = true
			if st.lastAt.IsZero() {
				st.lastAt = now
			}
			c.AnimationFrame()
		} else {
			st.lastTotalH = innerH
		}
		st.seenRows = rowCount
	} else if rowCount < st.seenRows {
		st.seenRows = rowCount
		st.pendingRows = 0
		st.lastTotalH = innerH
		st.ramp = critSpring{}
		st.shown = critSpring{}
		st.active = false
		st.lastAt = now
		return
	}

	if !st.active {
		if innerH > 0 {
			st.lastTotalH = innerH
		}
		st.lastAt = now
		return
	}

	// 下一帧量到 inner 新高度后，把多出来的高度加进两级弹簧（不破坏当前速度）。
	if st.pendingRows > 0 && innerH > st.lastTotalH+0.5 {
		added := innerH - st.lastTotalH
		st.ramp.at += added
		st.shown.at += added
		st.lastTotalH = innerH
		st.pendingRows = 0
	}

	dtMs := float64(now.Sub(st.lastAt)) / float64(time.Millisecond)
	if dtMs > 50 {
		dtMs = 50
	}
	st.lastAt = now

	if st.pendingRows == 0 && dtMs > 0 {
		omega := 1.0 / revealRowsTauMs
		advanceCritSpring(&st.ramp, 0, omega, dtMs)
		advanceCritSpring(&st.shown, st.ramp.at, 2*omega, dtMs)
		if st.shown.at < 0.5 && st.ramp.at < 0.5 {
			st.ramp = critSpring{}
			st.shown = critSpring{}
			st.active = false
			st.lastTotalH = innerH
			return
		}
	}

	visibleH := max(0.0, st.lastTotalH-st.shown.at)
	inner.Absolute().Top(0).Left(0).Right(0)
	clip.ClipY().Height(float32(visibleH))
	c.AnimationFrame()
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

type swapTextState struct {
	initialized  bool
	current      string
	curGlide     bool
	curBase      ui.Color
	curLit       ui.Color
	seq          int
	leaving      string
	leaveGlide   bool
	leaveBase    ui.Color
	leaveLit     ui.Color
	leaveSeq     int
	leaveStarted bool
	leaveStart   time.Time
	leaveDur     time.Duration
}

// plumeAnimatedText 统一 plumeRollText 与 plumeSwapText 的宽度缓动、右沿 18px 渐隐遮罩与真实交叉淡入淡出内核。
func plumeAnimatedText(
	c *ui.Context,
	key, slot, text string,
	fontSize float32,
	baseCol, litCol ui.Color,
	glide, shrinkable, reduced bool,
	widthDur, enterDur time.Duration,
	enterEase ui.Easing,
	enterY float32,
) {
	textW, textH := c.MeasureText(0, ui.Span{Text: text, Size: fontSize})
	boxH := max(textH, fontSize*1.45)
	targetW := float32(0)
	if textW > 0 {
		targetW = textW + 2
	}

	wrap := ui.Box(c.Key(key)).Height(boxH).Justify(ui.Center).AlignItems(ui.Start).Clip()
	if shrinkable {
		wrap.Shrink(1).MinWidth(0)
	} else {
		wrap.Shrink(0)
	}

	now := c.Now()
	st := ui.Local(wrap, "swap-text", func() swapTextState { return swapTextState{} })
	if !st.initialized {
		st.initialized = true
		st.current = text
		st.curGlide = glide
		st.curBase = baseCol
		st.curLit = litCol
		st.seq = 1
	} else if text != st.current {
		if !reduced && st.current != "" {
			st.leaving = st.current
			st.leaveGlide = st.curGlide
			st.leaveBase = st.curBase
			st.leaveLit = st.curLit
			st.leaveSeq = st.seq
			st.leaveStarted = false
			st.leaveStart = time.Time{}
			st.leaveDur = plumeDurationQuick
		} else {
			st.leaving = ""
			st.leaveStarted = false
			st.leaveStart = time.Time{}
		}
		st.seq++
		st.current = text
		st.curGlide = glide
		st.curBase = baseCol
		st.curLit = litCol
	} else {
		st.curGlide = glide
		st.curBase = baseCol
		st.curLit = litCol
	}
	if reduced {
		st.leaving = ""
		st.leaveStarted = false
		st.leaveStart = time.Time{}
	}

	showLeaving := false
	if st.leaving != "" {
		if !st.leaveStarted {
			showLeaving = true
		} else {
			if st.leaveStart.IsZero() {
				st.leaveStart = now
			}
			elapsed := now.Sub(st.leaveStart)
			if elapsed >= st.leaveDur {
				st.leaving = ""
				st.leaveStarted = false
				st.leaveStart = time.Time{}
			} else {
				showLeaving = true
				c.After(st.leaveDur - elapsed)
			}
		}
	}

	w := targetW
	if !reduced {
		w = wrap.AnimateTo(slot, targetW, ui.Animation{Duration: widthDur, Ease: easePlumeOut})
	} else {
		wrap.Jump(slot, targetW)
	}
	wrap.Width(w)

	// 宽度过渡期间右端 18px 柔化渐隐，宽度稳定后自动撤掉（对齐 .tool-swap[data-moving]）。
	moving := !reduced && math.Abs(float64(w-targetW)) > 0.5
	if moving && w > 4 {
		solid := ui.RGB(0, 0, 0)
		fadeStart := max(float32(0), 1-18.0/w)
		wrap.MaskLinearGradient(ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: solid, At: 0},
				{Color: solid, At: fadeStart},
				{Color: ui.Transparent, At: 1},
			},
		})
	}

	wrap.Children(func() {
		if showLeaving {
			out := ui.Row(c.Key(fmt.Sprintf("%s-out-%d", key, st.leaveSeq))).
				Absolute().Top(0).Left(0).Height(boxH).AlignItems(ui.Center).IgnoreInput(true)
			outAnim := ui.Animation{Duration: st.leaveDur, Ease: easePlumeSoft}
			if !st.leaveStarted {
				st.leaveStarted = true
			}
			animateFrom(c, out, ui.Pose{}, ui.Pose{Fade: 1}, outAnim)
			out.Children(func() {
				if st.leaveGlide {
					plumeGlideText(c, st.leaving, fontSize, st.leaveBase, st.leaveLit, reduced)
				} else {
					ui.Text(c, st.leaving).FontSize(fontSize).TextColor(st.leaveBase).NoWrap()
				}
			})
		}

		inner := ui.Row(c.Key(fmt.Sprintf("%s-in-%d", key, st.seq))).Height(boxH).AlignItems(ui.Center)
		if !moving {
			inner.FillWidth()
		}
		if !reduced && st.seq > 1 {
			animateFrom(c, inner, ui.Pose{Y: enterY, Fade: 1}, ui.Pose{}, ui.Animation{Duration: enterDur, Ease: enterEase})
		}
		inner.Children(func() {
			if glide {
				plumeGlideText(c, text, fontSize, baseCol, litCol, reduced)
			} else if moving {
				ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).NoWrap()
			} else {
				ui.Text(c, text).FontSize(fontSize).TextColor(baseCol).SingleLine().Shrink(1).MinWidth(0)
			}
		})
	})
}

// plumeRollText 对齐旧 Plume RollWords：换词时旧词 120ms 柔和淡出、新词从上方 5px 以 200ms 柔和落入，
// 并平滑缓动外框宽度推开后续内容（变宽期间右沿 18px 渐隐）。
func plumeRollText(c *ui.Context, key, text string, fontSize float32, baseCol, litCol ui.Color, glide, reduced bool) {
	plumeAnimatedText(c, key, "roll-w", text, fontSize, baseCol, litCol, glide, false, reduced, plumeDurationReveal, plumeDurationBase, easePlumeOut, -5)
}

// plumeSwapText 对齐旧 Plume SwapText：短语切换时原地交叉淡入淡出（旧句 120ms 淡出、新句 200ms 淡入），
// 平滑缓动宽度并附带右沿 18px 渐隐遮罩，防止推挤后续箭头与读数跳动。
func plumeSwapText(c *ui.Context, key, text string, fontSize float32, baseCol, litCol ui.Color, glide, reduced bool) {
	plumeAnimatedText(c, key, "swap-w", text, fontSize, baseCol, litCol, glide, true, reduced, plumeDurationBase, plumeDurationBase, easePlumeSoft, 0)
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
