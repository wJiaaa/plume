// tooltip.go 提供可控锚定方向（上/下/右/左）的统一 Tooltip 附加原语，避免边缘按钮遮挡系统红绿灯或相邻控件。
package theme

import "github.com/egoist/mygo/ui"

// TooltipPlacement 定义 Tooltip 相对锚点控件的优先弹出方向。
type TooltipPlacement uint8

const (
	// TooltipTop 默认优先显示在锚点上方（上方无空间时由 MyGo 自动翻到下方）。
	TooltipTop TooltipPlacement = iota
	// TooltipBottom 优先显示在锚点正下方（适用于顶栏导航、分栏开关与顶边按钮）。
	TooltipBottom
	// TooltipRight 优先显示在锚点正右侧（适用于左侧竖向活动栏按钮）。
	TooltipRight
	// TooltipLeft 优先显示在锚点正左侧（适用于右侧边缘按钮）。
	TooltipLeft
)

// AttachTooltip 为锚点控件附加统一视觉样式与指定优先方向的 Tooltip，并同步写入无障碍描述。
func AttachTooltip(c *ui.Context, anchor ui.Element, text string, placement TooltipPlacement) ui.Element {
	if text == "" {
		return anchor
	}
	if placement == TooltipTop {
		return anchor.Tooltip(text)
	}
	anchor.Description(text)
	t := c.Theme()
	fill, fg := t.Inverse, t.InverseText
	if fill == ui.Transparent {
		fill = t.Text
	}
	if fg == ui.Transparent {
		fg = t.Background
	}
	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		tip.MaxWidth(t.Space(80)).Padding(t.Space(1.25), t.Space(2)).Radius(t.Space(1.25)).
			Background(fill).TextColor(fg).FontSize(t.FontSize-1).
			Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.2)).
			AttachEdgeMargin(6)
		tip.Children(func() { ui.Text(c, text) })
		switch placement {
		case TooltipBottom:
			tip.AttachTo(anchor, ui.AnchorBottom, ui.AnchorTop).Margin(t.Space(1.5), 0, 0, 0)
		case TooltipRight:
			tip.AttachTo(anchor, ui.AnchorRight, ui.AnchorLeft).Margin(0, 0, 0, t.Space(2))
		case TooltipLeft:
			tip.AttachTo(anchor, ui.AnchorLeft, ui.AnchorRight).Margin(0, t.Space(2), 0, 0)
		default:
			tip.AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, t.Space(1.5), 0)
		}
	})
	return anchor
}
