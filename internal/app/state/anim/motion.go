// motion.go 定义全局动效曲线常量、过渡参数、气泡到达入场动画与旋转指示箭头。
package anim

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Plume 自己的动效。曲线、时长和过渡预设优先用 satin-mygo/motion；这里集中放 Plume 特有曲线、
// 动效原语（扫光、呼吸点、思考球、心电图、滚动长名字、分段器、折叠块、旋转箭头）与三态 ReduceMotion 收口。
//
// 性能上的约定：一直在动的东西（呼吸点、思考球、扫光、心电图）在 Draw 里按 painter.Now() 算，
// 动画帧只重绘不重跑视图；装饰性的循环用 AnimationFrameRate 封顶 60 帧，ProMotion 屏上不跑满 120 帧。
// 入场和位移用 AnimatePose，同样只重绘。

const (
	// decorativeFrameRate 是装饰性循环动画的帧率上限。
	DecorativeFrameRate = 60

	// 对齐旧 Plume theme.css 的自定义时长档位。
	plumeDurationQuick  = 120 * time.Millisecond // --plume-t-quick
	PlumeDurationBase   = 200 * time.Millisecond // --plume-t-base
	PlumeDurationReveal = 260 * time.Millisecond // --plume-t-reveal
	PlumeDurationSlow   = 300 * time.Millisecond // --plume-t-slow
	PlumeDurationArrive = 450 * time.Millisecond // --plume-t-arrive

	// userBubbleSentWindow 对齐旧 Plume UserBubble.tsx 的 SENT_JUST_NOW（3000ms）。
	userBubbleSentWindow = 3 * time.Second

	// 对齐 Arc TextShimmer 的 1.8s 流畅扫光节奏：渐变图宽 3 个字宽横向平铺，亮峰带柔和钟形过渡。
	PlumeGlidePeriodMs = 1800.0

	// returnGlideDuration 对齐旧 Plume useFollowBottom.ts 的 GLIDE_MS（点「回到底部」的滑行时长）。
	ReturnGlideDuration = 420 * time.Millisecond
)

var (
	easeSineInOut = ui.CubicBezier(0.455, 0.03, 0.515, 0.955)
	// easePlumeOut 对齐旧 Plume theme.css 的 --plume-e-out。
	EasePlumeOut = ui.CubicBezier(0.165, 0.84, 0.44, 1)
	// easePlumeSoft 对齐旧 Plume theme.css 的柔和曲线（推理点阵脉冲等）。
	EasePlumeSoft = ui.CubicBezier(0.4, 0, 0.2, 1)
	// easePlumeOvershoot 对齐旧 Plume theme.css 的 --plume-e-overshoot（用户气泡发出微弹）。
	easePlumeOvershoot = ui.CubicBezier(0.34, 1.3, 0.64, 1)
)

// animateToOrJump 在未启用减少动态效果时调用 AnimateTo，开启时调用 Jump 立即到位，
// 防止传入零时长 ui.Animation{} 在 MyGo 中反向退化为默认 500ms 弹簧。
func AnimateToOrJump(el ui.Element, key any, target float32, anim ui.Animation, reduced bool) float32 {
	return theme.AnimateToOrJump(el, key, target, anim, reduced)
}

// animatePoseOrInstant 在 instant 为 true 时直接施加静态变换与不透明度，避免零时长 ui.Animation{} 变成 500ms 弹簧。
func AnimatePoseOrInstant(el ui.Element, pose ui.Pose, anim ui.Animation, instant bool) ui.Element {
	return theme.AnimatePoseOrInstant(el, pose, anim, instant)
}

// hoverFadeAnimation 返回悬停显隐与次要元素淡入淡出的标准非零即时动画（永远不返回零时长动画）。
func HoverFadeAnimation() ui.Animation {
	return ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut}
}

// fadeRevealPose 返回常驻占位元素的悬停显隐姿态（不带位移和缩放）。
func FadeRevealPose(visible bool) ui.Pose {
	if visible {
		return ui.Pose{}
	}
	return ui.Pose{Fade: 1}
}

// easeOutCubic 对齐旧 Plume useFollowBottom.ts 的 1 - (1 - progress)^3。
func EaseOutCubic(t float32) float32 {
	u := 1 - t
	return 1 - u*u*u
}

// VerticalRollTransition 是换项时先快退再接力落入的清爽微动效：
// 旧项 75ms 向下轻落淡出，AfterExits 确保其彻底清除后新项再从 Y:-9 优雅滑入 170ms，兼顾高级滚筒质感与绝对零重影。
func VerticalRollTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     170 * time.Millisecond,
		Ease:         motion.EaseOutStrong,
		ExitDuration: 75 * time.Millisecond,
		ExitEase:     motion.EaseIn,
		Colors:       true,
		AfterExits:   true,
		Enter:        &ui.Motion{Y: -9, Opacity: 0},
		Exit:         &ui.Motion{Y: 9, Opacity: 0},
	}
}

// backToLatestTransition 对齐旧 Plume BackToLatest.tsx：
// 出现时从下方 6px 上浮淡入（200ms），离开时原地纯淡出（120ms），不往下掉。
func BackToLatestTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration:     PlumeDurationBase,
		Ease:         EasePlumeOut,
		ExitDuration: motion.DurationInstant,
		ExitEase:     EasePlumeOut,
		Colors:       true,
		Enter:        &ui.Motion{Y: 6, Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
	}
}

// hoverRevealTransition 用于侧栏悬停操作按钮：120ms 纯淡入、即时退场（无 Exit 延迟防移出时与行尾时间/角标重影）。
func HoverRevealTransition() ui.ElementTransition {
	return ui.ElementTransition{
		Duration: motion.DurationInstant,
		Ease:     motion.EaseOut,
		Enter:    &ui.Motion{Opacity: 0},
	}
}

// spinnerRingShader 以纯 GPU SDF 绘制圆头旋转弧，避免每帧动态 Path.Trim 触发 CPU 光栅化并打爆全局 MaskAtlas。
var spinnerRingShader = shader.MustCompile(`package main

var Color vec4
var Phase float
var Sweep float
var Radius float
var HalfW float
var Mode float

func Fragment(dst vec4, pos vec2) vec4 {
	const twoPi = 6.2831853
	const sixthPi = 1.0471976
	sz := rectSize()
	p := pos - sz*0.5
	distR := length(p)
	ang := atan2(p.y, p.x)
	hs := 0.5 * Sweep
	var rel float
	if Mode > 0.5 {
		rel = ang - Phase
		rel = rel - sixthPi*floor(rel/sixthPi) - 0.5*sixthPi
	} else {
		rel = ang - (Phase + hs)
		rel = rel - twoPi*floor((rel+3.1415927)/twoPi)
	}
	a := abs(rel)
	var d float
	if a <= hs {
		d = abs(distR - Radius)
	} else {
		da := a - hs
		ex := distR*cos(da) - Radius
		ey := distR*sin(da)
		d = sqrt(ex*ex + ey*ey)
	}
	cov := clamp(HalfW+0.5-d, 0.0, 1.0)
	outA := Color.a * cov
	return vec4(Color.rgb*outA, outA)
}
`)

var (
	spinnerColorVar  = spinnerRingShader.Uniform("Color")
	spinnerPhaseVar  = spinnerRingShader.Uniform("Phase")
	spinnerSweepVar  = spinnerRingShader.Uniform("Sweep")
	spinnerRadiusVar = spinnerRingShader.Uniform("Radius")
	spinnerHalfWVar  = spinnerRingShader.Uniform("HalfW")
	spinnerModeVar   = spinnerRingShader.Uniform("Mode")
)

// drawActionSpinner 对齐原版 Plume ActionSpinner（motion.css .plume-arc）：
// 0.18 淡圆轨 + 110° 亮弧 1100ms 匀速旋转；减少动态效果时隐藏亮弧并把轨道提亮到 0.5。
// GPU 后端走纯 SDF 着色器避免污染 MaskAtlas，软件后端走原生矢量描边绕开 Kage CPU 解释器。
func DrawActionSpinner(c *ui.Context, size float32, col ui.Color, reduced bool) {
	box := ui.Box(c).Size(size, size).Shrink(0)
	var values *shader.Values
	if !reduced {
		values = *ui.Local(box, "action-spinner-values", spinnerRingShader.NewValues)
	}
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		paintActionSpinner(painter, r, col, reduced, values)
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
func AnimateFrom(c *ui.Context, el ui.Element, from, to ui.Pose, anim ui.Animation) {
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
func IsFreshMount(c *ui.Context, container ui.Element) bool {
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
func UserBubbleArriveTransform(elapsed time.Duration) (y, scale float32, done bool) {
	if elapsed <= 0 {
		return 6, 0.92, false
	}
	if elapsed >= PlumeDurationArrive {
		return 0, 1, true
	}
	frac := float32(elapsed) / float32(PlumeDurationArrive)
	p := easePlumeOvershoot(frac)
	return 6 * (1 - p), 0.92 + 0.08*p, false
}

// applyUserBubbleArrive 对齐旧 Plume UserBubble.tsx + conversation.css .plume-user-arrive：
// 1. 变换原点 (1, 0.5)，自 translateY(6px) scale(0.92) 按 450ms cubic-bezier(0.34, 1.3, 0.64, 1) 落定微弹，不淡入；
// 2. 直接按视图时钟从第 0 帧推进，避免 AnimatePose 首两帧停在起点造成的起步发沉感与同帧多 pass 吞动画；
// 3. 按窗口独立跟踪单次播放，且尊重应用三态 ReduceMotion（含「关闭」覆盖系统减少动态效果）；
// 4. 首次挂载帧（freshMount，对应旧版 Arrival.fresh）、超时消息（>=3s）与虚拟列表重挂均不重播。
func ApplyUserBubbleArrive(c *ui.Context, row ui.Element, msgID int, sentAt time.Time, freshMount, reduced bool) {
	if sentAt.IsZero() {
		return
	}
	tracker := *ui.Local(c.Root(), "plume-user-arrive-tracker", func() map[int]*userBubbleArriveState {
		return map[int]*userBubbleArriveState{}
	})
	bound := ui.Local(row, "plume-user-arrive-bound", func() bool { return false })
	st, exists := tracker[msgID]
	if !exists {
		// 顺手清理早已超过新鲜窗口的已完成记录，避免长会话无限增长。
		if len(tracker) > 32 {
			for id, item := range tracker {
				if item.done && time.Since(item.sentAt) >= userBubbleSentWindow {
					delete(tracker, id)
				}
			}
		}
		if reduced || freshMount || time.Since(sentAt) >= userBubbleSentWindow {
			tracker[msgID] = &userBubbleArriveState{sentAt: sentAt, done: true}
			return
		}
		st = &userBubbleArriveState{startAt: c.Now(), sentAt: sentAt}
		tracker[msgID] = st
		*bound = true
	} else {
		if st.done || reduced || !*bound {
			// 已播完、开启减少动态效果或元素卸载重挂（滚出回收/切走切回）时不再重播。
			st.done = true
			return
		}
	}

	y, scale, done := UserBubbleArriveTransform(c.Now().Sub(st.startAt))
	if done {
		st.done = true
		return
	}
	// 先 Scale 再 Translate 对应矩阵 T(0, y) * S(scale, scale)，与 CSS translateY(y) scale(scale) 完全一致。
	row.TransformOrigin(1, 0.5).Scale(scale, scale).Translate(0, y)
	c.AnimationFrame()
}

// animateArrivalFade 让新出现在实时消息流里的元素按 dur 轻柔淡入；减少动态效果时直接到位。
func AnimateArrivalFade(c *ui.Context, el ui.Element, dur time.Duration, ease ui.Easing, reduced bool) {
	if reduced {
		return
	}
	AnimateFrom(c, el, ui.Pose{Fade: 1}, ui.Pose{}, ui.Animation{Duration: dur, Ease: ease})
}

// staggerAnimation 是错峰进入里第 index 个元素的动画（satin 的 Stagger：180ms EaseOutStrong，每项晚 40ms）。
func staggerAnimation(index int) ui.Animation {
	return *motion.Stagger(index).Animation
}

// rotatingChevron 画 0°→90° 旋转的展开/折叠小箭头，统一曲线（200ms --plume-e-out）与基线微调。
func RotatingChevron(c *ui.Context, open bool, size float32, col ui.Color, offsetY float32, reduced bool) ui.Element {
	pose := ui.Pose{Y: offsetY}
	if open {
		pose.Rotate = 90
	}
	ic := ui.Icon(c, icons.Chevron).Size(size, size).TextColor(col).Shrink(0)
	return AnimatePoseOrInstant(ic, pose, ui.Animation{Duration: PlumeDurationBase, Ease: EasePlumeOut}, reduced)
}

// toolChevron 对齐旧 Plume tool-group.css .tool-chevron：12px 正中心旋转、
// 旋转走 240ms --plume-e-out 与 Collapse 同频，显隐走 120ms --plume-e-soft（可展开时 0.80 透明度，不可展开时透明占位防行内跳动）。
func ToolChevron(c *ui.Context, key string, open, shown bool, col ui.Color, reduced bool) ui.Element {
	ic := ui.Icon(c.Key(key), icons.Chevron).Size(12, 12).TextColor(col).TransformOrigin(0.5, 0.5).Shrink(0)
	targetAlpha := float32(0)
	if shown {
		targetAlpha = 0.80
	}
	alpha := AnimateToOrJump(ic, "tool-chev-alpha", targetAlpha, ui.Animation{
		Duration:  plumeDurationQuick,
		Ease:      EasePlumeSoft,
		NonMotion: true,
	}, reduced)
	ic.Opacity(alpha)
	pose := ui.Pose{}
	if open {
		pose.Rotate = 90
	}
	return AnimatePoseOrInstant(ic, pose, ui.Animation{Duration: 240 * time.Millisecond, Ease: EasePlumeOut}, reduced)
}

// rotatingChevronReveal 画带悬停显隐的 0°→90° 折叠箭头（用于侧栏分组头）。
func RotatingChevronReveal(c *ui.Context, open, visible bool, size float32, col ui.Color, reduced bool) ui.Element {
	pose := ui.Pose{Fade: 1}
	if open {
		pose.Rotate = 90
	}
	if visible {
		pose.Fade = 0
	}
	ic := ui.Icon(c, icons.Chevron).Size(size, size).TextColor(col).Shrink(0)
	return AnimatePoseOrInstant(ic, pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, reduced)
}

// RotatingDropdownChevron 画 0°→180° 翻转的展开/收起箭头（对齐旧 Plume Caret 默认 from="down"，120ms --plume-t-quick）。
func RotatingDropdownChevron(c *ui.Context, open bool, size float32, col ui.Color, reduced bool) ui.Element {
	pose := ui.Pose{}
	if open {
		pose.Rotate = 180
	}
	ic := ui.Icon(c, icons.ChevronDown).Size(size, size).TextColor(col).Shrink(0)
	return AnimatePoseOrInstant(ic, pose, ui.Animation{Duration: plumeDurationQuick, Ease: EasePlumeOut}, reduced)
}
