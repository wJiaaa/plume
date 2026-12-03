// motion_scroll.go 提供统一滚动条样式、边缘渐隐遮罩、换句防闪保持与数字递增显示。
package anim

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

func PlumeScrollbarStyle(p theme.Palette) ui.ScrollbarStyle {
	return layout.ScrollbarStyle(p)
}

func applyPlumeThemeContext(c *ui.Context, p theme.Palette) {
	ApplyPlumeThemeContextWithFont(c, p, "")
}

func ApplyPlumeThemeContextWithFont(c *ui.Context, p theme.Palette, uiFont string) {
	theme.ApplyContextWithFont(c, p, uiFont)
	*ui.Local(c.Root(), "plume-shell-bg", func() ui.Color { return p.Shell }) = p.Shell
}

// plumeCurrentShellColor 返回当前帧对话主画布底色，供纯 GPU 边缘渐隐条贴合背景（单测未设时回退主题背景）。
func plumeCurrentShellColor(c *ui.Context) ui.Color {
	bg := *ui.Local(c.Root(), "plume-shell-bg", func() ui.Color { return ui.Color{} })
	if bg.A != 0 {
		return bg
	}
	return c.Theme().Background
}

func applyPlumeScrollbarWidth(c *ui.Context) {
	th := *c.Theme()
	th.ScrollbarStyle.TrackWidth = 8
	th.ScrollbarStyle.ThumbWidth = 4
	c.SetTheme(&th)
}

func PlumeSubtleScrollbarStyle(p theme.Palette, trackWidth float32) ui.ScrollbarStyle {
	return layout.SubtleScrollbarStyle(p, trackWidth)
}

func PlumeScrollThumb(c *ui.Context, key string, st *ui.ScrollState, viewH float32, hostHovered, reduced bool, p theme.Palette) {
	layout.VerticalScrollThumb(c, p, key, st, viewH, hostHovered, reduced)
}

func PlumeEdgeFadeGradient(base ui.Color, angle float32) ui.LinearGradient {
	return layout.EdgeFadeGradient(base, angle)
}

type heldKeyState struct {
	shown   string
	since   time.Time
	pending string
}

// plumeHeldKey 对齐旧 Plume useHeldKey：短语变化后至少保持 hold（650ms）再切，避免连续快工具引起运行行/组标题频闪。
func PlumeHeldKey(c *ui.Context, el ui.Element, slot, current string, hold time.Duration, reduced bool) string {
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
func PlumeCountUp(c *ui.Context, el ui.Element, slot string, target float32, dur time.Duration, bidirectional, reduced bool) float32 {
	if reduced || dur <= 0 {
		return target
	}
	prev := ui.Local(el, slot+"-max", func() float32 { return target })
	if !bidirectional && target < *prev {
		target = *prev
	}
	*prev = target
	return el.AnimateTo(slot, target, ui.Animation{Duration: dur, Ease: EasePlumeOut})
}
