// motion_scroll.go 提供统一滚动条样式、边缘渐隐遮罩、换句防闪保持与数字递增显示。
package anim

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// PlumeScrollbarStyle 透传 layout.ScrollbarStyle。
func PlumeScrollbarStyle(p theme.Palette) ui.ScrollbarStyle {
	return layout.ScrollbarStyle(p)
}

// ApplyPlumeThemeContextWithFont 透传 theme.ApplyContextWithFont 同步窗口主题与字体。
func ApplyPlumeThemeContextWithFont(p theme.Palette, uiFont string) {
	theme.ApplyContextWithFont(p, uiFont)
}

// PlumeSubtleScrollbarStyle 透传 layout.SubtleScrollbarStyle。
func PlumeSubtleScrollbarStyle(p theme.Palette, trackWidth float32) ui.ScrollbarStyle {
	return layout.SubtleScrollbarStyle(p, trackWidth)
}

// NativeScrollOptions 透传 L2 原子层原生滚动与独立 Overlay 滚动块配置。
type NativeScrollOptions = layout.NativeScrollOptions

// ResizeScrollAnchor 透传 L2 原子层虚拟列表宽度拖拽重排阅读锚点锁定器。
type ResizeScrollAnchor = layout.ResizeScrollAnchor

// NewResizeScrollAnchor 创建用于虚拟列表宽度拖拽重排的阅读锚点锁定器。
func NewResizeScrollAnchor() *ResizeScrollAnchor { return layout.NewResizeScrollAnchor() }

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
func NativeScroll(p theme.Palette, key string, st *ui.ScrollState, opts NativeScrollOptions, children func()) ui.Element {
	return layout.NativeScroll(p, key, st, opts, children)
}

// AttachNativeHorizontalPhysics 为横向滚动容器挂载「触控板橡皮筋回弹 + 鼠标滚轮零回弹」物理，返回水平越界位移 Reader。
func AttachNativeHorizontalPhysics(sc ui.Element, st *ui.ScrollState, opts NativeScrollHorizontalOptions) ui.Reader[float32] {
	return layout.AttachNativeHorizontalPhysics(sc, st, opts)
}

// NativeScrollHorizontal 构建带横向原生滚动物理的水平滚动容器。
func NativeScrollHorizontal(key string, st *ui.ScrollState, opts NativeScrollHorizontalOptions, configure func(sc ui.Element), children func()) ui.Element {
	return layout.NativeScrollHorizontal(key, st, opts, configure, children)
}

// AttachNativeListPhysics 为虚拟列表（ui.List）挂载纯 GPU 橡皮筋弹性回弹、平滑滚轮与独立 Overlay 滚动条。
func AttachNativeListPhysics(p theme.Palette, key string, wrap, listEl ui.Element, st *ui.ScrollState, opts NativeScrollOptions) ui.Reader[float32] {
	return layout.AttachNativeListPhysics(p, key, wrap, listEl, st, opts)
}

// ProtectInnerScroll 为嵌在原生滚动容器内的可滚控件（如 TextAreaBase）声明滚动优先权。
func ProtectInnerScroll(el ui.Element) {
	layout.ProtectInnerScroll(el)
}

// OverlayScrollbar 独立绘制全端统一 Overlay 滚动条与滚动块。
func OverlayScrollbar(p theme.Palette, spec OverlayScrollbarSpec) {
	layout.OverlayScrollbar(p, spec)
}

// PlumeScrollThumb 委托绘制统一竖向 Overlay 滚动滑块。
func PlumeScrollThumb[V layout.Float32Value, H ui.BoolValue](p theme.Palette, key string, st *ui.ScrollState, viewH V, hostHovered H, reduced bool) {
	layout.VerticalScrollThumb(p, key, st, viewH, hostHovered, reduced)
}

// PlumeEdgeFadeGradient 透传 layout.EdgeFadeGradient。
func PlumeEdgeFadeGradient(base s.Color, angle float32) ui.LinearGradient {
	return layout.EdgeFadeGradient(base, angle)
}

// ApplyVerticalFadeMask 透传 layout.ApplyVerticalFadeMask 为滚动视口挂载 GPU Alpha 挖空与边缘虚化遮罩。
func ApplyVerticalFadeMask(el ui.Element, viewH, topClearPx, topFadePx, botFadePx float32) {
	layout.ApplyVerticalFadeMask(el, viewH, topClearPx, topFadePx, botFadePx)
}

// StickyBand、StickyLayout、StickyMaskKey、StickyPair 与 TwoLevelStickyController 透传 L2 两级透明吸顶与羽化原语。
type (
	StickyBand               = layout.StickyBand
	StickyLayout             = layout.StickyLayout
	StickyMaskKey            = layout.StickyMaskKey
	StickyPair               = layout.StickyPair
	TwoLevelStickyController = layout.TwoLevelStickyController
)

// NewTwoLevelStickyController 透传 layout.NewTwoLevelStickyController 创建两级透明吸顶控制器。
func NewTwoLevelStickyController(scroll *ui.ScrollState, revFn func() uint64) *TwoLevelStickyController {
	return layout.NewTwoLevelStickyController(scroll, revFn)
}

// ComputeTwoLevelSticky 透传 layout.ComputeTwoLevelSticky 计算两级透明吸顶布局与遮罩参数。
func ComputeTwoLevelSticky(topY, scrollY, maxY float32, l1s, l2s []StickyBand) StickyLayout {
	return layout.ComputeTwoLevelSticky(topY, scrollY, maxY, l1s, l2s)
}

// ApplyStickyFadeMask 透传 layout.ApplyStickyFadeMask 按量化键防抖更新 GPU Alpha 遮罩。
func ApplyStickyFadeMask(el ui.Element, key *StickyMaskKey, viewH, topClearPx, topFadePx, botFadePx float32) {
	layout.ApplyStickyFadeMask(el, key, viewH, topClearPx, topFadePx, botFadePx)
}

// ApplyStickyFadeMaskWithBottomCutout 透传 layout.ApplyStickyFadeMaskWithBottomCutout 支持底部悬浮输入区挖空。
func ApplyStickyFadeMaskWithBottomCutout(el ui.Element, key *StickyMaskKey, viewH, topClearPx, topFadePx, botFadePx, botClearPx float32) {
	layout.ApplyStickyFadeMaskWithBottomCutout(el, key, viewH, topClearPx, topFadePx, botFadePx, botClearPx)
}

// PaintVerticalEdgeFade 在可滚动容器上下边界绘制纯 GPU 8 段 ease-out 虚化渐隐条。
func PaintVerticalEdgeFade[T, B ui.BoolValue](key string, bg s.Color, fadeH float32, showTop T, showBottom B, reduced bool) {
	layout.VerticalEdgeFade(key, bg, fadeH, showTop, showBottom, reduced)
}

// PlumeHeldKey 对齐旧 Plume useHeldKey：短语变化后至少保持 hold（650ms）再切，避免连续快工具引起运行行/组标题频闪。
// 返回响应式 Reader[string]，在组件卸载时自动取消挂起定时器。
func PlumeHeldKey[T ui.StringValue](current T, hold time.Duration, reduced bool) ui.Reader[string] {
	readCurrent, staticCurrent, isStatic := stringValueReader(current)
	if isStatic || hold <= 0 || reduced {
		if isStatic {
			return ui.NewSignal(staticCurrent)
		}
		return ui.NewMemo(readCurrent)
	}
	c := ui.Current()
	initVal := ui.Untrack(readCurrent)
	shown := ui.NewSignal(initVal)
	since := c.Now()
	pending := ""
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stopTimer)

	ui.Watch(readCurrent, func(next, _ string) {
		now := c.Now()
		cur := shown.Peek()
		if cur == "" || next == "" {
			stopTimer()
			pending = ""
			since = now
			shown.Set(next)
			return
		}
		if next == cur {
			stopTimer()
			pending = ""
			return
		}
		elapsed := now.Sub(since)
		if elapsed >= hold {
			stopTimer()
			pending = ""
			since = now
			shown.Set(next)
			return
		}
		pending = next
		stopTimer()
		cancel = c.After(hold-elapsed, func() {
			cancel = nil
			since = c.Now()
			shown.Set(pending)
			pending = ""
		})
	})
	return shown
}

// PlumeCountUp 对齐旧 Plume useCountUp：驱动 token 数单调缓走（520ms）与 tok/s 双向缓走（240ms）。
func PlumeCountUp[V layout.Float32Value](target V, dur time.Duration, bidirectional, reduced bool) ui.Reader[float32] {
	readTarget, staticTarget, isStatic := float32ValueReader(target)
	if isStatic || reduced || dur <= 0 {
		if isStatic {
			return ui.NewSignal(staticTarget)
		}
		return ui.NewMemo(readTarget)
	}
	high := ui.Untrack(readTarget)
	return theme.AnimateToOrJump(func() float32 {
		v := readTarget()
		if !bidirectional {
			if v < high {
				return high
			}
			high = v
		}
		return v
	}, ui.Animation{Duration: dur, Ease: EasePlumeOut, NonMotion: true}, func() bool { return false })
}
