// paint.go 提供自绘控件共用的底层绘制原语：滑杆白色旋钮 DrawWhiteKnob 与 12 点钟方向闭合圆路径 CirclePathFromTop。
package primitive

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// DrawWhiteKnob 在自绘滑杆控件上绘制统一投影与描边的白色旋钮，阴影与描边随 DarkMix 平滑插值。
func DrawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius, darkMix float32) {
	painter.Shadow(rect, radius, 0, 1, theme.Lerp(2.5, 3, darkMix), 0, s.RGBA(0, 0, 0, theme.Lerp(0.16, 0.55, darkMix)))
	painter.Fill(rect, s.RGB(255, 255, 255), radius)
	painter.Border(rect, s.RGBA(0, 0, 0, theme.Lerp(0.14, 0.32, darkMix)), 1, radius)
}

// CirclePathFromTop 构造从 12 点钟方向顺时针起笔的闭合圆路径，用于环形进度条与表盘指示器绘制。
func CirclePathFromTop(cx, cy, r float32) *ui.Path {
	const k = 0.5522847498
	p := &ui.Path{}
	p.MoveTo(cx, cy-r)
	p.CubeTo(cx+r*k, cy-r, cx+r, cy-r*k, cx+r, cy)
	p.CubeTo(cx+r, cy+r*k, cx+r*k, cy+r, cx, cy+r)
	p.CubeTo(cx-r*k, cy+r, cx-r, cy+r*k, cx-r, cy)
	p.CubeTo(cx-r, cy-r*k, cx-r*k, cy-r, cx, cy-r)
	return p.Close()
}
