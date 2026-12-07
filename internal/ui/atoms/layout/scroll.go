// scroll.go 提供全站统一滚动条样式、兼容委托竖向滑块入口以及边缘渐隐遮罩梯度。
package layout

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

var easeOut = ui.CubicBezier(0.22, 1, 0.36, 1)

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
func VerticalScrollThumb(c *ui.Context, p theme.Palette, key string, st *ui.ScrollState, viewH float32, hostHovered, reduced bool) {
	OverlayScrollbar(c, p, OverlayScrollbarSpec{
		Key:         key,
		State:       st,
		ViewHeight:  viewH,
		HostHovered: hostHovered,
		Reduced:     reduced,
	})
}

// EdgeFadeGradient 返回 8 段 ease-out 边缘渐隐梯度（angle=180 顶缘向下、0 底缘向上、90 左缘向右、270 右缘向左）。
func EdgeFadeGradient(base ui.Color, angle float32) ui.LinearGradient {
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
		span := max(0.0, 1-bStart)
		stops = append(stops,
			ui.GradientStop{Color: solid, At: bStart},
			ui.GradientStop{Color: solid.Alpha(0.94), At: bStart + span*0.14},
			ui.GradientStop{Color: solid.Alpha(0.60), At: bStart + span*0.43},
			ui.GradientStop{Color: solid.Alpha(0.19), At: bStart + span*0.74},
			ui.GradientStop{Color: ui.Transparent, At: 1},
		)
	} else {
		stops = append(stops, ui.GradientStop{Color: solid, At: 1})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}

// VerticalEdgeFade 在滚动容器上下边界绘制纯 GPU 8 段 ease-out 虚化渐隐遮罩，
// 通过 140ms 平滑淡入淡出避免刚滚动 1px 时突兀闪现，全程 IgnoreInput(true) 零输入拦截。
func VerticalEdgeFade(c *ui.Context, key string, bg ui.Color, fadeH float32, showTop, showBottom, reduced bool) {
	if bg.A == 0 {
		return
	}
	if fadeH <= 0 {
		fadeH = 26
	}
	topTarget, botTarget := float32(0), float32(0)
	if showTop {
		topTarget = 1
	}
	if showBottom {
		botTarget = 1
	}
	fadeAnim := ui.Animation{Duration: 140 * time.Millisecond, Ease: easeOut, NonMotion: true}
	topEl := ui.Box(c.Key(key + "-fade-top")).Absolute().Top(0).Left(0).Right(0).Height(fadeH).
		IgnoreInput(true).ZIndex(20)
	if topAlpha := theme.AnimateToOrJump(topEl, "edge-fade-top", topTarget, fadeAnim, reduced); topAlpha > 0.004 {
		grad := EdgeFadeGradient(bg, 180)
		topEl.Opacity(topAlpha).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, grad, 0)
		})
	}
	botEl := ui.Box(c.Key(key + "-fade-bot")).Absolute().Bottom(0).Left(0).Right(0).Height(fadeH).
		IgnoreInput(true).ZIndex(20)
	if botAlpha := theme.AnimateToOrJump(botEl, "edge-fade-bot", botTarget, fadeAnim, reduced); botAlpha > 0.004 {
		grad := EdgeFadeGradient(bg, 0)
		botEl.Opacity(botAlpha).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, grad, 0)
		})
	}
}
