// motion.go 定义全局动效曲线常量、过渡参数、气泡到达入场动画与旋转指示箭头。
package anim

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// DecorativeFrameRate 是装饰性循环动画的帧率上限。
	DecorativeFrameRate = 60

	// 对齐旧 Plume theme.css 的自定义时长档位。
	plumeDurationQuick  = 120 * time.Millisecond // --plume-t-quick
	PlumeDurationBase   = 200 * time.Millisecond // --plume-t-base
	PlumeDurationReveal = 260 * time.Millisecond // --plume-t-reveal
	PlumeDurationSlow   = 300 * time.Millisecond // --plume-t-slow
	PlumeDurationArrive = motion.UserBubbleArriveDuration

	// userBubbleSentWindow 对齐旧 Plume UserBubble.tsx 的 SENT_JUST_NOW（3000ms）。
	userBubbleSentWindow = 3 * time.Second

	// ReturnGlideDuration 对齐旧 Plume useFollowBottom.ts 的 GLIDE_MS（点「回到底部」的滑行时长）。
	ReturnGlideDuration = 420 * time.Millisecond
)

var (
	easeSineInOut = ui.CubicBezier(0.455, 0.03, 0.515, 0.955)
	// EasePlumeOut 对齐旧 Plume theme.css 的 --plume-e-out。
	EasePlumeOut = ui.CubicBezier(0.165, 0.84, 0.44, 1)
	// EasePlumeSoft 对齐旧 Plume theme.css 的柔和曲线（推理点阵脉冲等）。
	EasePlumeSoft = ui.CubicBezier(0.4, 0, 0.2, 1)
)

// AnimateToOrJump 透传 theme.AnimateToOrJump，构造尊重 reduced 的 1.0 响应式动画数值。
func AnimateToOrJump(target func() float32, anim ui.Animation, reduced func() bool) *ui.Animated {
	return theme.AnimateToOrJump(target, anim, reduced)
}

// JumpOrAnimate 透传 theme.JumpOrAnimate，在已有 *ui.Animated 上按 instant 瞬切或动画推进。
func JumpOrAnimate(a *ui.Animated, target float32, anim ui.Animation, instant bool) {
	theme.JumpOrAnimate(a, target, anim, instant)
}

// HoverFadeAnimation 转发 theme.HoverFadeAnimation，返回悬停显隐标准 120ms 动画。
func HoverFadeAnimation() ui.Animation {
	return theme.HoverFadeAnimation()
}

// NavStartXAnimation 是更新按钮占位过渡、Mac 进出全屏左上按钮与副窗口标题起点共用的 180ms smoothstep 曲线（峰值斜率 1.5、单帧 <= 24%、零过冲）。
func NavStartXAnimation() ui.Animation {
	return ui.Animation{Duration: 180 * time.Millisecond, Ease: func(t float32) float32 { return t * t * (3 - 2*t) }}
}

// NewNavStartXAnimated 创建跟踪窗口左上按钮起点 X 的响应式动画值；首帧与减弱动效时直达目标。
func NewNavStartXAnimated(target func() float32, reduced func() bool) *ui.Animated {
	return AnimateToOrJump(target, NavStartXAnimation(), reduced)
}

// FadeRevealOpacity 返回常驻占位元素的悬停显隐目标透明度（visible=true 为 1，否则 0）。
func FadeRevealOpacity(visible bool) float32 {
	if visible {
		return 1
	}
	return 0
}

// EaseOutCubic 对齐旧 Plume useFollowBottom.ts 的 1 - (1 - progress)^3，直接委托 ui.EaseOut。
func EaseOutCubic(t float32) float32 {
	return ui.EaseOut(t)
}

// VerticalRollTransition 返回换项先快退再接力落入的过渡规格（旧项 75ms 下落淡出，新项 170ms 从 Y:-9 滑入）。
func VerticalRollTransition() motion.Spec {
	return motion.Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: 170 * time.Millisecond, Ease: motion.EaseOutStrong},
			Colors:       true,
			Opacity:      true,
			Pose:         true,
			ExitDuration: 75 * time.Millisecond,
			ExitEase:     motion.EaseIn,
			AfterExits:   true,
		},
		Enter:    s.Of(s.Y(-9), s.Opacity(0)),
		Exit:     s.Of(s.Y(9), s.Opacity(0)),
		HasEnter: true,
		HasExit:  true,
	}
}

// BackToLatestTransition 对齐旧 Plume BackToLatest.tsx：出现从下方 6px 上浮淡入（200ms），离开原地纯淡出（120ms）。
func BackToLatestTransition() motion.Spec {
	return motion.Spec{
		Transition: ui.Transition{
			Animation:    ui.Animation{Duration: PlumeDurationBase, Ease: EasePlumeOut},
			Colors:       true,
			Opacity:      true,
			Pose:         true,
			ExitDuration: motion.DurationInstant,
			ExitEase:     EasePlumeOut,
		},
		Enter:    s.Of(s.Y(6), s.Opacity(0)),
		Exit:     s.Opacity(0),
		HasEnter: true,
		HasExit:  true,
	}
}

// HoverRevealTransition 用于侧栏悬停操作按钮：120ms 纯淡入、即时退场。
func HoverRevealTransition() motion.Spec {
	return motion.Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut},
			Opacity:   true,
		},
		Enter:    s.Opacity(0),
		HasEnter: true,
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

// DrawActionSpinner 对齐原版 Plume ActionSpinner：0.18 淡圆轨 + 110° 亮弧 1100ms 匀速旋转；
// reduced 时隐藏亮弧并把轨道提亮到 0.5。GPU 走纯 SDF 着色器，软件后端走原生矢量描边。
func DrawActionSpinner[C ColorValue](size float32, colVal C, reduced bool) {
	readCol, _, _ := colorValueReader(colVal)
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
	theme.RepaintOnTheme(box)
	values := spinnerRingShader.NewValues()
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		paintActionSpinner(painter, r, ui.Untrack(readCol), reduced || theme.Peek().Reduced, values)
	})
}

func lerpTransform(from, to s.Transform, k float32) s.Transform {
	out := s.Transform{
		X:        from.X + (to.X-from.X)*k,
		Y:        from.Y + (to.Y-from.Y)*k,
		XPercent: from.XPercent + (to.XPercent-from.XPercent)*k,
		YPercent: from.YPercent + (to.YPercent-from.YPercent)*k,
		Rotate:   from.Rotate + (to.Rotate-from.Rotate)*k,
		OriginX:  to.OriginX,
		OriginY:  to.OriginY,
	}
	if from.Scale != 0 || to.Scale != 0 {
		fs, ts := from.Scale, to.Scale
		if fs == 0 {
			fs = 1
		}
		if ts == 0 {
			ts = 1
		}
		out.Scale = fs + (ts-fs)*k
	}
	if from.ScaleX != 0 || to.ScaleX != 0 {
		fs, ts := from.ScaleX, to.ScaleX
		if fs == 0 {
			fs = 1
		}
		if ts == 0 {
			ts = 1
		}
		out.ScaleX = fs + (ts-fs)*k
	}
	if from.ScaleY != 0 || to.ScaleY != 0 {
		fs, ts := from.ScaleY, to.ScaleY
		if fs == 0 {
			fs = 1
		}
		if ts == 0 {
			ts = 1
		}
		out.ScaleY = fs + (ts-fs)*k
	}
	if _, ok := out.OriginX.Value(); !ok {
		out.OriginX = from.OriginX
	}
	if _, ok := out.OriginY.Value(); !ok {
		out.OriginY = from.OriginY
	}
	return out
}

// AnimateFrom 在元素首次挂载时从 (from, fromOpacity) 按 anim 平滑过渡到 (to, toOpacity)，
// 使用 ui.Keyframes + LivePose/LiveOpacity 在绘制阶段推进，零 layout、零额外信号写入。
func AnimateFrom(el ui.Element, from, to s.Transform, fromOpacity, toOpacity float32, anim ui.Animation) {
	dur := anim.Duration
	if dur <= 0 {
		dur = PlumeDurationBase
	}
	prog := ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 0},
		{At: dur, Value: 1, Ease: anim.Ease},
	}, ui.KeyframeOptions{
		Delay:     anim.Delay,
		NonMotion: anim.NonMotion,
	})
	var attrs []s.Attr
	if from != to {
		attrs = append(attrs, ui.LivePose(func() s.Transform {
			return lerpTransform(from, to, prog.Get())
		}))
	}
	if fromOpacity != toOpacity {
		attrs = append(attrs, ui.LiveOpacity(func() float32 {
			k := prog.Get()
			return fromOpacity + (toOpacity-fromOpacity)*k
		}))
	}
	if len(attrs) > 0 {
		el.Style(attrs...)
	}
}

// FreshMountTracker 追踪容器是否处于首次挂载窗口（首帧内已有历史消息不播到达动画，首帧后转为实时模式）。
type FreshMountTracker struct {
	settled bool
}

// NewFreshMountTracker 在当前组件作用域创建一个首帧挂载追踪器，首帧过后自动切为非 fresh。
func NewFreshMountTracker() *FreshMountTracker {
	tr := &FreshMountTracker{}
	loop := ui.OnFrame(func(ui.Frame) bool {
		tr.settled = true
		return false
	})
	ui.OnCleanup(loop.Stop)
	return tr
}

// IsFresh 返回当前是否仍在首次挂载阶段。
func (t *FreshMountTracker) IsFresh() bool {
	if t == nil {
		return false
	}
	return !t.settled
}

type userBubbleArriveState struct {
	sentAt time.Time
	done   bool
}

// UserBubbleArriveTracker 按窗口维度独立追踪用户消息气泡到达微弹的播放状态，防止虚拟列表重挂重播。
type UserBubbleArriveTracker struct {
	items map[int]*userBubbleArriveState
}

// NewUserBubbleArriveTracker 创建一个用户消息到达动效追踪器。
func NewUserBubbleArriveTracker() *UserBubbleArriveTracker {
	return &UserBubbleArriveTracker{items: map[int]*userBubbleArriveState{}}
}

// UserBubbleArriveTransform 委托 motion.UserBubbleArriveTransform，计算用户消息气泡弹出微弹。
func UserBubbleArriveTransform(elapsed time.Duration) (y, scale float32, done bool) {
	return motion.UserBubbleArriveTransform(elapsed)
}

// ApplyUserBubbleArrive 为新发送的用户消息气泡施加 450ms 原位微弹（变换原点 1, 0.5），
// 仅在实时新消息首次挂载且未开减少动态效果时播放一次，纯 paint 阶段推进零重排。
func ApplyUserBubbleArrive(tracker *UserBubbleArriveTracker, row ui.Element, msgID int, sentAt time.Time, freshMount, reduced bool) {
	if tracker == nil || sentAt.IsZero() {
		return
	}
	if tracker.items == nil {
		tracker.items = map[int]*userBubbleArriveState{}
	}
	if _, exists := tracker.items[msgID]; exists {
		return
	}
	if len(tracker.items) > 32 {
		for id, item := range tracker.items {
			if item.done && time.Since(item.sentAt) >= userBubbleSentWindow {
				delete(tracker.items, id)
			}
		}
	}
	if reduced || theme.Peek().Reduced || freshMount || time.Since(sentAt) >= userBubbleSentWindow {
		tracker.items[msgID] = &userBubbleArriveState{sentAt: sentAt, done: true}
		return
	}
	st := &userBubbleArriveState{sentAt: sentAt}
	tracker.items[msgID] = st
	startAt := ui.Current().Now()
	y0, s0, _ := UserBubbleArriveTransform(0)
	poseSig := ui.NewSignal(s.Transform{
		Y: y0, Scale: s0, OriginX: s.Frac(1), OriginY: s.Frac(0.5),
	})
	row.Style(ui.LivePose(poseSig))
	loop := ui.OnFrame(func(f ui.Frame) bool {
		y, scale, done := UserBubbleArriveTransform(f.Now.Sub(startAt))
		if done || theme.Peek().Reduced {
			st.done = true
			poseSig.Set(s.Transform{})
			return false
		}
		poseSig.Set(s.Transform{Y: y, Scale: scale, OriginX: s.Frac(1), OriginY: s.Frac(0.5)})
		return true
	})
	ui.OnCleanup(func() {
		loop.Stop()
		st.done = true
	})
}

// AnimateArrivalFade 让新出现在实时消息流里的元素按 dur 轻柔淡入；减少动态效果时直接到位。
func AnimateArrivalFade(el ui.Element, dur time.Duration, ease ui.Easing, reduced bool) {
	if reduced || theme.Peek().Reduced {
		return
	}
	if dur <= 0 {
		dur = PlumeDurationBase
	}
	alpha := ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 0},
		{At: dur, Value: 1, Ease: ease},
	}, ui.KeyframeOptions{NonMotion: true})
	el.Style(ui.LiveOpacity(alpha))
}

// AnimateStepArrival 在工具组/步骤行双级高度弹簧基础上叠加无模糊微落定（Y:+4px、Scale:0.96 -> 1，260ms EaseOutStrong）
// 与轻柔淡入；减弱动效时直接到位，动画完毕后停帧回 0fps。
func AnimateStepArrival(el ui.Element, dur time.Duration, ease ui.Easing, reduced bool) {
	if reduced || theme.Peek().Reduced {
		return
	}
	if dur <= 0 {
		dur = PlumeDurationSlow
	}
	const poseDur = 260 * time.Millisecond
	alpha := ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 0},
		{At: dur, Value: 1, Ease: ease},
	}, ui.KeyframeOptions{NonMotion: true})
	pose := ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 0},
		{At: poseDur, Value: 1, Ease: motion.EaseOutStrong},
	})
	el.Style(
		ui.LiveOpacity(alpha),
		ui.LivePose(func() s.Transform {
			k := pose.Get()
			return s.Transform{
				Y:       4 * (1 - k),
				Scale:   0.96 + 0.04*k,
				OriginX: s.Frac(0),
				OriginY: s.Frac(0.5),
			}
		}),
	)
}

// AnimateTileStaggerEnter 为同批新增的附件芯片施加 30ms 逐项错峰弹入（Scale: 0.8 -> 1 + 淡入，上限 8 项）；
// batchIdx < 0（首帧历史挂载）或开启减弱动效时跳过动画直接到位。
func AnimateTileStaggerEnter(el ui.Element, batchIdx int, reduced bool) {
	if batchIdx < 0 || reduced || theme.Peek().Reduced {
		return
	}
	capped := min(batchIdx, motion.MaxTileStaggerIndex)
	delay := time.Duration(capped) * motion.DurationTileStagger
	frames := make([]ui.Keyframe, 0, 3)
	frames = append(frames, ui.Keyframe{At: 0, Value: 0})
	if delay > 0 {
		frames = append(frames, ui.Keyframe{At: delay, Value: 0})
	}
	frames = append(frames, ui.Keyframe{
		At:    delay + PlumeDurationBase,
		Value: 1,
		Ease:  EasePlumeOut,
	})
	prog := ui.Keyframes(frames)
	el.Style(
		ui.LiveOpacity(prog),
		ui.LivePose(func() s.Transform {
			k := prog.Get()
			return s.Transform{
				Scale:   0.8 + 0.2*k,
				OriginX: s.Frac(0.5),
				OriginY: s.Frac(0.5),
			}
		}),
	)
}

// ReplyEntranceTracker 按对话视口维度追踪已播放首帧弹簧上浮的助手消息 ID，防止虚拟列表重挂重播。
type ReplyEntranceTracker struct {
	items map[int]bool
}

// NewReplyEntranceTracker 创建一个助手首帧入场动效追踪器。
func NewReplyEntranceTracker() *ReplyEntranceTracker {
	return &ReplyEntranceTracker{items: map[int]bool{}}
}

// ReplyEntranceSpec 描述无等待指示行交接时，首段实时助手正文纯位移弹簧上浮的触发参数。
type ReplyEntranceSpec struct {
	Tracker    *ReplyEntranceTracker
	MsgID      int
	HasVisible func() bool
	Skip       bool
	Reduced    func() bool
}

// ApplyReplyEntrance 为无等待行交接的实时助手首段正文施加纯 GPU 阻尼弹簧上浮（Y: 10px -> 0），
// 不叠加额外透明淡入以免与流式逐字淡入双重发虚；结束后精确归零停帧回 0fps。
func ApplyReplyEntrance(el ui.Element, spec ReplyEntranceSpec) {
	if spec.Tracker == nil || spec.MsgID <= 0 {
		return
	}
	if spec.Tracker.items == nil {
		spec.Tracker.items = map[int]bool{}
	}
	if spec.Tracker.items[spec.MsgID] {
		return
	}
	isReduced := func() bool {
		return (spec.Reduced != nil && ui.Untrack(spec.Reduced)) || theme.Peek().Reduced
	}
	if spec.Skip || isReduced() {
		spec.Tracker.items[spec.MsgID] = true
		return
	}
	spec.Tracker.items[spec.MsgID] = true

	c := ui.Current()
	poseSig := ui.NewSignal(s.Transform{Y: motion.ReplyEntranceOffsetY})
	el.Style(ui.LivePose(poseSig))

	var startAt time.Time
	running := false
	finished := false
	snapFinish := func() {
		finished = true
		poseSig.Set(s.Transform{})
	}
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if finished {
			return false
		}
		if isReduced() {
			snapFinish()
			return false
		}
		if !running {
			if spec.HasVisible != nil && !ui.Untrack(spec.HasVisible) {
				return false
			}
			running = true
			startAt = f.Now
			return true
		}
		y, done := motion.ReplyEntranceOffset(max(time.Duration(0), f.Now.Sub(startAt)))
		if done {
			snapFinish()
			return false
		}
		poseSig.Set(s.Transform{Y: y})
		return true
	})
	loop.Stop()
	ui.OnCleanup(func() {
		loop.Stop()
		// 因为首帧若在裸 Markdown 暂缓隐藏期内被提前卸载，尚未真正起播，所以释放标记留待下次挂载补播。
		if !running {
			delete(spec.Tracker.items, spec.MsgID)
		}
	})

	beginEntrance := func() {
		if finished {
			return
		}
		if isReduced() {
			loop.Stop()
			c.Post(snapFinish)
			return
		}
		if !running {
			running = true
			startAt = c.Now()
		}
		if !loop.Running() {
			loop.Start()
		}
	}

	if spec.HasVisible != nil {
		ui.Watch(spec.HasVisible, func(visible, _ bool) {
			if visible {
				beginEntrance()
			}
		})
	} else {
		beginEntrance()
	}
}
