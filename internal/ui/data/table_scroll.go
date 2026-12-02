// table_scroll.go 提供横向溢出容器底边的 4px→6px 悬停加宽拖拽横滚滑块（表格与代码块共用）。
package data

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/theme"
)

// HorizontalScrollThumb 在横向溢出的容器底边自绘 4px 细横滚滑块：
// 悬停容器淡入，悬停滑块或拖动时加深并加宽至 6px，支持直接拖拽水平滚动。
func HorizontalScrollThumb(c *ui.Context, p theme.Palette, key string, st *ui.ScrollState, viewW, contentW float32, hostHovered, reduced bool) {
	if st == nil {
		return
	}
	maxX := st.MaxX
	if maxX <= 1 && contentW > viewW+1 {
		maxX = contentW - viewW
	}
	if viewW <= 16 || maxX <= 1 {
		return
	}
	const inset float32 = 4
	trackW := max(float32(0), viewW-2*inset)
	if trackW <= 0 {
		return
	}
	thumbW := min(trackW, max(float32(28), viewW/(maxX+viewW)*trackW))
	travel := max(float32(0), trackW-thumbW)
	left := inset + travel*min(1, max(0, st.X/maxX))

	grab := ui.Box(c.Key(key)).Absolute().Left(left - 4).Bottom(0).Width(thumbW + 8).Height(14).ZIndex(20)
	dx, _, dragging := grab.Dragged()
	if dragging && dx != 0 && travel > 0 {
		st.X = min(maxX, max(0, st.X+dx*maxX/travel))
		left = inset + travel*min(1, max(0, st.X/maxX))
		grab.Left(left - 4)
	}
	hot := grab.Hovered() || grab.Pressed() || dragging
	targetOpacity := float32(0.28)
	if hostHovered {
		targetOpacity = 0.60
	}
	targetHeight := float32(4)
	if hot {
		targetOpacity = 0.88
		targetHeight = 6
	}
	opacity := targetOpacity
	height := targetHeight
	if !reduced {
		opacity = grab.AnimateTo("hthumb-opacity", targetOpacity, ui.Animation{Duration: collapseDurationBase, Ease: collapseEaseOut})
		height = grab.AnimateTo("hthumb-height", targetHeight, ui.Animation{Duration: motion.DurationInstant, Ease: collapseEaseOut})
	}
	grab.Children(func() {
		ui.Box(c).Absolute().Left(4).Bottom(2 - (height-4)/2).Width(thumbW).Height(height).
			Radius(height / 2).Background(p.InkFaint).Opacity(opacity).IgnoreInput(true)
	})
}
