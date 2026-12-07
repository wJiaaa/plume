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

// NativeScrollOptions 透传 L2 原子层原生滚动与独立 Overlay 滚动块配置。
type NativeScrollOptions = layout.NativeScrollOptions

// NativeScrollHorizontalOptions 透传 L2 原子层横向原生滚动配置。
type NativeScrollHorizontalOptions = layout.NativeScrollHorizontalOptions

// ScrollPhase 与 ScrollGestureInfo 透传 L2 原子层滚动手势阶段类型与常量，供壳层桥接平台监听器。
type (
	ScrollPhase           = layout.ScrollPhase
	ScrollGestureInfo     = layout.ScrollGestureInfo
	ScrollGestureResolver = layout.ScrollGestureResolver
)

const (
	ScrollPhaseNone       = layout.ScrollPhaseNone
	ScrollPhaseBegan      = layout.ScrollPhaseBegan
	ScrollPhaseStationary = layout.ScrollPhaseStationary
	ScrollPhaseChanged    = layout.ScrollPhaseChanged
	ScrollPhaseEnded      = layout.ScrollPhaseEnded
	ScrollPhaseCancelled  = layout.ScrollPhaseCancelled
	ScrollPhaseMayBegin   = layout.ScrollPhaseMayBegin
)

// SetScrollGestureResolver 注册全局只读滚动手势解析器并返回恢复函数。
func SetScrollGestureResolver(fn ScrollGestureResolver) func() {
	return layout.SetScrollGestureResolver(fn)
}

// OverlayScrollbarSpec 透传独立 Overlay 滚动条外观与联动配置。
type OverlayScrollbarSpec = layout.OverlayScrollbarSpec

// NativeScroll 构建带 macOS 原生滚动物理与独立统一 Overlay 滚动条的竖向滚动容器。
func NativeScroll(c *ui.Context, p theme.Palette, key string, st *ui.ScrollState, opts NativeScrollOptions, children func()) ui.Element {
	return layout.NativeScroll(c, p, key, st, opts, children)
}

// AttachNativeHorizontalPhysics 为横向滚动容器挂载「触控板橡皮筋回弹 + 鼠标滚轮零回弹」物理，返回水平越界位移。
func AttachNativeHorizontalPhysics(c *ui.Context, sc ui.Element, st *ui.ScrollState, opts NativeScrollHorizontalOptions) float32 {
	return layout.AttachNativeHorizontalPhysics(c, sc, st, opts)
}

// NativeScrollHorizontal 构建带横向原生滚动物理的水平滚动容器。
func NativeScrollHorizontal(c *ui.Context, key string, st *ui.ScrollState, opts NativeScrollHorizontalOptions, configure func(sc ui.Element), children func()) ui.Element {
	return layout.NativeScrollHorizontal(c, key, st, opts, configure, children)
}

// AttachNativeListPhysics 为虚拟列表（ui.List）挂载纯 GPU 橡皮筋弹性回弹、平滑滚轮与独立 Overlay 滚动条。
func AttachNativeListPhysics(c *ui.Context, p theme.Palette, key string, wrap, listEl ui.Element, st *ui.ScrollState, opts NativeScrollOptions) float32 {
	return layout.AttachNativeListPhysics(c, p, key, wrap, listEl, st, opts)
}

// ProtectInnerScroll 为嵌在原生滚动容器内的可滚控件（如 TextAreaBase）声明滚动优先权，避免被外层橡皮筋抢跑。
func ProtectInnerScroll(c *ui.Context, el ui.Element) {
	layout.ProtectInnerScroll(c, el)
}

// OverlayScrollbar 独立绘制全端统一 Overlay 滚动条与滚动块。
func OverlayScrollbar(c *ui.Context, p theme.Palette, spec OverlayScrollbarSpec) {
	layout.OverlayScrollbar(c, p, spec)
}

func PlumeScrollThumb(c *ui.Context, key string, st *ui.ScrollState, viewH float32, hostHovered, reduced bool, p theme.Palette) {
	layout.VerticalScrollThumb(c, p, key, st, viewH, hostHovered, reduced)
}

func PlumeEdgeFadeGradient(base ui.Color, angle float32) ui.LinearGradient {
	return layout.EdgeFadeGradient(base, angle)
}

// PaintVerticalEdgeFade 在可滚动容器（含 editor.View / DiffView）上下边界绘制纯 GPU 8 段 ease-out 虚化渐隐条。
func PaintVerticalEdgeFade(c *ui.Context, key string, bg ui.Color, fadeH float32, showTop, showBottom, reduced bool) {
	layout.VerticalEdgeFade(c, key, bg, fadeH, showTop, showBottom, reduced)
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
