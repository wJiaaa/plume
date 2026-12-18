// tooltip.go 提供统一 Tooltip 与 MyGo PopoverMenus 视觉样式及锚定原语，
// 供全站（含无法反向依赖 molecules/overlay 的 L2 引擎与 L3 文本编辑右键菜单）共享单一视觉事实源。
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
)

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

// tooltipCardStyle 生成供 Context.SetTooltipStyle 使用的纯常量卡片样式。
// MyGo 原生 Tooltip 经 tip.baseStyle 合入窗口样式，仅允许常量属性，因此由主题同步器在色板变化时推送更新。
func tooltipCardStyle(cur Palette) s.Attr {
	lightBg := cur.Ink.MixOklab(cur.Shell, 0.08)
	bg := lightBg.MixOklab(cur.Float, cur.DarkMix)
	fg := cur.Shell.MixOklab(cur.Ink, cur.DarkMix)
	border := s.Transparent.MixOklab(cur.LineFloat, cur.DarkMix)
	shadowAlpha := Lerp(0.18, 0.36, cur.DarkMix)
	return s.Of(
		s.MaxWidth(320),
		s.Padding(5, 8),
		s.Radius(6),
		s.BorderWidth(1),
		s.FontSize(12),
		s.Background(bg),
		s.TextColor(fg),
		s.BorderColor(border),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, shadowAlpha)}),
	)
}

// AttachTooltip 为锚点控件附加统一视觉样式与指定优先方向的 Tooltip，并同步写入无障碍描述。
func AttachTooltip[V ui.StringValue](anchor ui.Element, text V, placement TooltipPlacement) ui.Element {
	return AttachTooltipWithHover(anchor, text, placement, nil)
}

// AttachTooltipWithHover 为锚点控件附加指定方向 Tooltip，并保留调用方自有的 onHover 回调。
func AttachTooltipWithHover[V ui.StringValue](anchor ui.Element, text V, placement TooltipPlacement, onHover func(bool)) ui.Element {
	// MyGo 原生 Element.Tooltip 由引擎 tipState 直接跟踪悬停与键盘焦点，不占用元素 OnHover 槽位。
	if onHover != nil {
		anchor.OnHover(onHover)
	}
	if sVal, ok := any(text).(string); ok && sVal == "" {
		return anchor
	}
	anchor.Tooltip(text)
	switch placement {
	case TooltipBottom:
		return anchor.TooltipPlacement(ui.Placement{Side: ui.SideBottom, Align: s.Center, Offset: 6, EdgeMargin: 6})
	case TooltipRight:
		return anchor.TooltipPlacement(ui.Placement{Side: ui.SideRight, Align: s.Center, Offset: 8, EdgeMargin: 6})
	case TooltipLeft:
		return anchor.TooltipPlacement(ui.Placement{Side: ui.SideLeft, Align: s.Center, Offset: 8, EdgeMargin: 6})
	default:
		return anchor
	}
}

// StylePopoverMenu 将 MyGo 自绘菜单（PopoverMenus）的面板、条目与分隔线样式对齐到 overlay.Popover 规范。
// 因为 MyGo 的 m.Submenu 仅拷贝调用瞬间父菜单的样式，所以必须在任何 m.Submenu 调用之前执行。
func StylePopoverMenu(m *ui.Menu) {
	if m == nil {
		return
	}
	cur := Peek()
	rowRadius := max(float32(0), cur.RCard-4)
	panelAttrs := []s.Attr{
		s.Padding(4),
		s.MinWidth(160),
		s.Radius(cur.RCard),
		s.Background(cur.Float),
		s.BorderWidth(1),
		s.BorderColor(cur.LineFloat),
		PopoverShadowAttr(cur.DarkMix),
		s.Overflow(s.Scroll),
	}
	if !cur.Reduced && !motion.Peek().Reduced {
		panelAttrs = append(panelAttrs, MotionAttr(motion.OverlayMenu(motion.AnchorBottom)))
	}
	m.Style(panelAttrs...)
	m.ItemStyle(
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(8),
		s.Padding(0, 8),
		s.MinHeight(28),
		s.Radius(rowRadius),
		s.FontSize(FontTitle),
	)
	m.SeparatorStyle(
		s.Height(1),
		s.Margin(5, 8),
		s.NoShrink(true),
		s.Background(cur.LineFloat.Alpha(0.60)),
	)
}

// EditContextMenu 先套用统一 PopoverMenus 样式，再追加 MyGo 内置文本编辑菜单项（剪切/复制/粘贴/全选等）。
func EditContextMenu(m *ui.Menu) {
	if m == nil {
		return
	}
	StylePopoverMenu(m)
	m.EditItems()
}
