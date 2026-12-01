// Plume 动效曲线、安全过渡预设、元素入场/旋转箭头与可折叠容器原语。
package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/theme"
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
			theme.ApplyMotion(inner, transition)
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
