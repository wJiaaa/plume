// scroll.go 提供全站统一滚动条样式、兼容委托竖向滑块入口以及边缘渐隐遮罩梯度。
package layout

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

var easeOut = ui.CubicBezier(0.22, 1, 0.36, 1)

// Float32Value 接受静态 float32、函数、信号或 Memo，用于布局组件的响应式尺寸/位移参数。
type Float32Value interface {
	float32 | func() float32 | *ui.Signal[float32] | *ui.Memo[float32]
}

func boolValueReader[V ui.BoolValue](v V) (read func() bool, staticVal bool, isStatic bool) {
	switch x := any(v).(type) {
	case bool:
		return func() bool { return x }, x, true
	case func() bool:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x, false, false
	case *ui.Signal[bool]:
		return x.Get, false, false
	case *ui.Memo[bool]:
		return x.Get, false, false
	case *ui.Async[bool]:
		return x.Get, false, false
	default:
		return func() bool { return false }, false, true
	}
}

func float32ValueReader[V Float32Value](v V) (read func() float32, staticVal float32, isStatic bool) {
	switch x := any(v).(type) {
	case float32:
		return func() float32 { return x }, x, true
	case func() float32:
		if x == nil {
			return func() float32 { return 0 }, 0, true
		}
		return x, 0, false
	case *ui.Signal[float32]:
		return x.Get, 0, false
	case *ui.Memo[float32]:
		return x.Get, 0, false
	default:
		return func() float32 { return 0 }, 0, true
	}
}

// ScrollbarStyle 返回标准 4px 细滚动条样式（轨道 8px，悬停/拖动时清晰显出）。
func ScrollbarStyle(p theme.Palette) ui.ScrollbarStyle {
	return ui.ScrollbarStyle{
		TrackWidth: 8,
		ThumbWidth: 4,
		MinLength:  28,
		Thumb:      p.InkFaint.Alpha(0.5),
		Hover:      p.InkFaint.Alpha(0.85),
		Active:     p.InkFaint.Alpha(0.85),
	}
}

// SubtleScrollbarStyle 返回更克制的细滚动条样式，供浮层列表、侧栏与横向滚动区域复用。
func SubtleScrollbarStyle(p theme.Palette, trackWidth float32) ui.ScrollbarStyle {
	if trackWidth <= 0 {
		trackWidth = 8
	}
	return ui.ScrollbarStyle{
		TrackWidth: trackWidth,
		ThumbWidth: 4,
		MinLength:  24,
		Thumb:      p.Ink.Alpha(0.18),
		Hover:      p.Ink.Alpha(0.36),
		Active:     p.Ink.Alpha(0.50),
	}
}

// VerticalScrollThumb 委托独立 OverlayScrollbar 组件绘制 4px→6px 悬停加宽、滚时淡入淡出的统一竖向滑块。
func VerticalScrollThumb[V Float32Value, H ui.BoolValue](p theme.Palette, key string, st *ui.ScrollState, viewH V, hostHovered H, reduced bool) {
	readVH, staticVH, vhStatic := float32ValueReader(viewH)
	readHov, staticHov, hovStatic := boolValueReader(hostHovered)
	spec := OverlayScrollbarSpec{
		Key:         key,
		State:       st,
		ViewHeight:  staticVH,
		HostHovered: staticHov,
		Reduced:     reduced,
	}
	if !vhStatic {
		spec.ViewHeightFunc = readVH
	}
	if !hovStatic {
		spec.HostHoveredFunc = readHov
	}
	OverlayScrollbar(p, spec)
}

// EdgeFadeGradient 返回 8 段 ease-out 边缘渐隐梯度（angle=180 顶缘向下、0 底缘向上、90 左缘向右、270 右缘向左）。
func EdgeFadeGradient(base s.Color, angle float32) ui.LinearGradient {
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

// VerticalFadeMask 生成竖向滚动边缘羽化遮罩，供浮层列表与长滚动容器使用。
func VerticalFadeMask(topFrac, bottomFrac float32) ui.LinearGradient {
	return VerticalFadeMaskWithCutout(0, topFrac, bottomFrac)
}

// VerticalFadeMaskWithCutout 生成带顶部完全透明挖空段（topClearFrac，用于层分离吸顶标题防压字）
// 与上下 ease-out 真正 Alpha 渐隐羽化段的单梯度遮罩（兼容动态毛玻璃且命中 GPU ClipMask 缓存）。
func VerticalFadeMaskWithCutout(topClearFrac, topFadeFrac, bottomFadeFrac float32) ui.LinearGradient {
	return VerticalFadeMaskWithCutouts(topClearFrac, topFadeFrac, bottomFadeFrac, 0)
}

// VerticalFadeMaskWithCutouts 在 VerticalFadeMaskWithCutout 基础上额外支持底部完全透明挖空段（botClearFrac），
// 供全高对话滚动区在底部悬浮输入框下方彻底屏蔽圆角缝漏字，同时在输入框上缘形成自然 Alpha 渐隐过渡。
func VerticalFadeMaskWithCutouts(topClearFrac, topFadeFrac, bottomFadeFrac, bottomClearFrac float32) ui.LinearGradient {
	solid := s.RGB(0, 0, 0)
	topClear := max(float32(0), min(float32(0.95), topClearFrac))
	topFade := max(float32(0), topFadeFrac)
	topEnd := min(float32(1), topClear+topFade)
	botClear := max(float32(0), min(float32(0.95)-topEnd, bottomClearFrac))
	botEnd := max(topEnd, 1-botClear)
	botFade := max(float32(0), bottomFadeFrac)
	bStart := max(topEnd, botEnd-botFade)

	stops := make([]ui.GradientStop, 0, 16)
	if topClear > 0.001 {
		stops = append(stops,
			ui.GradientStop{Color: s.Transparent, At: 0},
			ui.GradientStop{Color: s.Transparent, At: topClear},
		)
	}
	if topEnd-topClear > 0.002 {
		span := topEnd - topClear
		if topClear <= 0.001 {
			stops = append(stops, ui.GradientStop{Color: s.Transparent, At: 0})
		}
		stops = append(stops,
			ui.GradientStop{Color: solid.Alpha(0.19), At: topClear + span*0.26},
			ui.GradientStop{Color: solid.Alpha(0.60), At: topClear + span*0.57},
			ui.GradientStop{Color: solid.Alpha(0.94), At: topClear + span*0.86},
			ui.GradientStop{Color: solid, At: topEnd},
		)
	} else if topClear <= 0.001 {
		stops = append(stops, ui.GradientStop{Color: solid, At: 0})
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: topEnd})
	}
	if botEnd-bStart > 0.002 {
		span := botEnd - bStart
		stops = append(stops,
			ui.GradientStop{Color: solid, At: bStart},
			ui.GradientStop{Color: solid.Alpha(0.94), At: bStart + span*0.14},
			ui.GradientStop{Color: solid.Alpha(0.60), At: bStart + span*0.43},
			ui.GradientStop{Color: solid.Alpha(0.19), At: bStart + span*0.74},
			ui.GradientStop{Color: s.Transparent, At: botEnd},
		)
	} else if botClear > 0.001 {
		stops = append(stops,
			ui.GradientStop{Color: solid, At: botEnd},
			ui.GradientStop{Color: s.Transparent, At: botEnd},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 1})
	}
	if botClear > 0.001 {
		stops = append(stops, ui.GradientStop{Color: s.Transparent, At: 1})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}

// HorizontalFadeMask 生成横向滚动左右两端 ease-out 真 Alpha 渐隐羽化遮罩（兼容动态毛玻璃且命中 GPU ClipMask 缓存）。
func HorizontalFadeMask(leftFadeFrac, rightFadeFrac float32) ui.LinearGradient {
	solid := s.RGB(0, 0, 0)
	leftFade := max(float32(0), min(float32(0.5), leftFadeFrac))
	rightFade := max(float32(0), min(float32(0.5), rightFadeFrac))
	rStart := max(leftFade, 1-rightFade)

	stops := make([]ui.GradientStop, 0, 12)
	if leftFade > 0.002 {
		stops = append(stops,
			ui.GradientStop{Color: s.Transparent, At: 0},
			ui.GradientStop{Color: solid.Alpha(0.19), At: leftFade * 0.26},
			ui.GradientStop{Color: solid.Alpha(0.60), At: leftFade * 0.57},
			ui.GradientStop{Color: solid.Alpha(0.94), At: leftFade * 0.86},
			ui.GradientStop{Color: solid, At: leftFade},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 0})
	}
	if 1-rStart > 0.002 {
		span := 1 - rStart
		stops = append(stops,
			ui.GradientStop{Color: solid, At: rStart},
			ui.GradientStop{Color: solid.Alpha(0.94), At: rStart + span*0.14},
			ui.GradientStop{Color: solid.Alpha(0.60), At: rStart + span*0.43},
			ui.GradientStop{Color: solid.Alpha(0.19), At: rStart + span*0.74},
			ui.GradientStop{Color: s.Transparent, At: 1},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 1})
	}
	return ui.LinearGradient{Angle: 90, Stops: stops}
}

// ApplyHorizontalFadeMask 按视口宽度为横向滚动容器挂载或清除单梯度 GPU 真 Alpha 边缘羽化遮罩。
// 调用方应仅在离散量化键变化时调用，保证滚动稳态 100% 命中 ClipMask 缓存且完美透出毛玻璃底色。
func ApplyHorizontalFadeMask(el ui.Element, viewW, leftFadePx, rightFadePx float32) {
	if !el.Valid() {
		return
	}
	if viewW <= 1 || (leftFadePx <= 0.5 && rightFadePx <= 0.5) {
		el.Mask()
		return
	}
	el.Mask(ui.Mask{Image: HorizontalFadeMask(max(float32(0), leftFadePx)/viewW, max(float32(0), rightFadePx)/viewW)})
}

// ApplyVerticalFadeMask 按视口像素高度为滚动容器挂载或清除单梯度 GPU Alpha 边缘虚化/挖空遮罩。
// 调用方应仅在离散状态键变化时调用，保证滚动期间 100% 命中 ClipMask 缓存。
func ApplyVerticalFadeMask(el ui.Element, viewH, topClearPx, topFadePx, botFadePx float32) {
	ApplyVerticalFadeMaskWithBottomCutout(el, viewH, topClearPx, topFadePx, botFadePx, 0)
}

// ApplyVerticalFadeMaskWithBottomCutout 按视口像素高度挂载含顶/底双向挖空与羽化段的单梯度 GPU Alpha 遮罩。
func ApplyVerticalFadeMaskWithBottomCutout(el ui.Element, viewH, topClearPx, topFadePx, botFadePx, botClearPx float32) {
	if !el.Valid() {
		return
	}
	if viewH <= 1 || (topClearPx <= 0.5 && topFadePx <= 0.5 && botFadePx <= 0.5 && botClearPx <= 0.5) {
		el.Mask()
		return
	}
	topClear := max(float32(0), topClearPx) / viewH
	topFade := max(float32(0), topFadePx) / viewH
	botFade := max(float32(0), botFadePx) / viewH
	botClear := max(float32(0), botClearPx) / viewH
	el.Mask(ui.Mask{Image: VerticalFadeMaskWithCutouts(topClear, topFade, botFade, botClear)})
}

func renderEdgeFadeStrip[V ui.BoolValue](key string, bg s.Color, angle, fadeH float32, show V, atTop, reduced bool) {
	readShow, staticShow, isStatic := boolValueReader(show)
	grad := EdgeFadeGradient(bg, angle)
	posAttr := s.Bottom(0)
	if atTop {
		posAttr = s.Top(0)
	}
	if isStatic {
		if !staticShow {
			return
		}
		ui.Box().Key(key).Style(
			s.Position(s.Absolute), posAttr, s.Left(0), s.Right(0), s.Height(fadeH), s.ZIndex(20),
		).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, grad, 0)
		})
		return
	}
	fadeAnim := ui.Animation{Duration: 140 * time.Millisecond, Ease: easeOut, NonMotion: true}
	alpha := theme.AnimateToOrJump(func() float32 {
		if readShow() {
			return 1
		}
		return 0
	}, fadeAnim, func() bool { return reduced })
	ui.Show(func() bool { return alpha.Get() > 0.004 }, func() {
		ui.Box().Key(key).Style(
			s.Position(s.Absolute), posAttr, s.Left(0), s.Right(0), s.Height(fadeH), s.ZIndex(20),
			ui.LiveOpacity(alpha),
		).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, grad, 0)
		})
	})
}

// VerticalEdgeFade 在滚动容器上下边界绘制纯 GPU 8 段 ease-out 虚化渐隐遮罩，
// 通过 140ms 平滑淡入淡出避免刚滚动 1px 时突兀闪现，全程 IgnoreInput(true) 零输入拦截。
func VerticalEdgeFade[T, B ui.BoolValue](key string, bg s.Color, fadeH float32, showTop T, showBottom B, reduced bool) {
	if !bg.IsSet() || bg.A == 0 {
		return
	}
	if fadeH <= 0 {
		fadeH = 26
	}
	renderEdgeFadeStrip(key+"-fade-top", bg, 180, fadeH, showTop, true, reduced)
	renderEdgeFadeStrip(key+"-fade-bot", bg, 0, fadeH, showBottom, false, reduced)
}
