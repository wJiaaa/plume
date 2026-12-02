// motion_scroll.go 提供统一滚动条样式、边缘渐隐遮罩、滚动/切换文本动画与数字递增显示。
package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/layout"
	"plume/internal/ui/theme"
)

func plumeScrollbarStyle(p palette) ui.ScrollbarStyle {
	return layout.ScrollbarStyle(p.core)
}

func applyPlumeThemeContext(c *ui.Context, p palette) {
	theme.ApplyContext(c, p.core)
}

func applyPlumeScrollbarWidth(c *ui.Context) {
	th := *c.Theme()
	th.ScrollbarStyle.TrackWidth = 8
	th.ScrollbarStyle.ThumbWidth = 4
	c.SetTheme(&th)
}

func plumeSubtleScrollbarStyle(p palette, trackWidth float32) ui.ScrollbarStyle {
	return layout.SubtleScrollbarStyle(p.core, trackWidth)
}

func plumeScrollThumb(c *ui.Context, key string, st *ui.ScrollState, viewH float32, hostHovered, reduced bool, p palette) {
	layout.VerticalScrollThumb(c, p.core, key, st, viewH, hostHovered, reduced)
}

func plumeEdgeFadeGradient(base ui.Color, angle float32) ui.LinearGradient {
	return layout.EdgeFadeGradient(base, angle)
}

func verticalFadeMask(topFrac, bottomFrac float32) ui.LinearGradient {
	return layout.VerticalFadeMask(topFrac, bottomFrac)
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
