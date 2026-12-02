// motion_scroll.go 提供统一滚动条样式、边缘渐隐遮罩、滚动/切换文本动画与数字递增显示。
package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/theme"
)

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
// applyPlumeThemeContext 委托给 internal/ui/theme.ApplyContext 同步滚动条宽度与原生 ui.Theme 语义色。
func applyPlumeThemeContext(c *ui.Context, p palette) {
	theme.ApplyContext(c, p.core)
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
