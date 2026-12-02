// scroll.go 提供全站统一滚动条样式、自绘悬停加宽竖向滑块以及边缘渐隐遮罩梯度。
package layout

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/theme"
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

// VerticalScrollThumb 在关闭内置滚动条的滚动容器外层绘制 4px→6px 悬停加宽竖滑块，支持直接拖拽。
func VerticalScrollThumb(c *ui.Context, p theme.Palette, key string, st *ui.ScrollState, viewH float32, hostHovered, reduced bool) {
	if viewH <= 0 || st == nil || st.MaxY <= 1 {
		return
	}
	thumbH := max(float32(28), viewH/(st.MaxY+viewH)*viewH)
	travel := viewH - thumbH
	top := travel * min(1, max(0, st.Y/st.MaxY))
	grab := ui.Box(c.Key(key)).Absolute().Top(top - 4).Right(0).Width(15).Height(thumbH + 8).ZIndex(20)
	if _, dy, dragging := grab.Dragged(); dragging && dy != 0 && travel > 0 {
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
	opacity := grab.AnimateTo("thumb-opacity", targetOpacity, theme.AnimOrInstant(ui.Animation{Duration: 200 * time.Millisecond, Ease: easeOut}, reduced))
	width := grab.AnimateTo("thumb-width", targetWidth, theme.AnimOrInstant(ui.Animation{Duration: motion.DurationInstant, Ease: easeOut}, reduced))
	grab.Children(func() {
		ui.Box(c).Absolute().Top(4).Right(2 - (width-4)/2).Width(width).Height(thumbH).
			Radius(width / 2).Background(p.InkFaint).Opacity(opacity).IgnoreInput(true)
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
