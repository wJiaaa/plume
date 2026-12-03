// chip.go 提供克制的切换芯片按钮（ToggleChip），用于代码主题选择、表单单选选项与筛选标签。
package action

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ChipSpec 描述可切换/可选中芯片按钮的外观与行为。
type ChipSpec struct {
	Key      string
	Label    string
	Tooltip  string
	Icon     *ui.SVG
	Selected bool
	Accent   bool // 选中时使用 AccentDim 底 + Accent 边框与文字；默认使用克制中性 CardHover + Line
	Height   float32
	PadX     float32
	FontSize float32
	Disabled bool
	OnClick  func()
}

// Chip 渲染克制圆角芯片按钮，自动处理悬停、选中态与禁用态。
func Chip(c *ui.Context, p theme.Palette, spec ChipSpec) ui.Element {
	h := spec.Height
	if h <= 0 {
		h = theme.HeightCompact
	}
	padX := spec.PadX
	if padX <= 0 {
		padX = 9
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontCaption
	}

	btn := ui.ButtonBase(c.Key(spec.Key)).Height(h).Padding(0, padX).Radius(p.RSM).
		Center().Label(spec.Label).Disabled(spec.Disabled)
	if !spec.Disabled {
		btn.Cursor(ui.CursorPointer)
	}
	if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}

	bg := p.Input
	border := p.LineSoft
	fg := p.InkMuted
	weight := theme.WeightRegular

	switch {
	case spec.Selected && spec.Accent:
		bg = p.AccentDim
		border = p.Accent
		fg = p.Accent
		weight = theme.WeightMedium
	case spec.Selected:
		bg = p.CardHover
		border = p.Line
		fg = p.Ink
		weight = theme.WeightMedium
	case !spec.Disabled && btn.Hovered():
		bg = p.CardHover
		border = p.Line
		fg = p.Ink
	}
	if spec.Disabled {
		btn.Opacity(0.45)
	}

	p.Hover(btn.Background(bg).Border(1, border)).Children(func() {
		if spec.Icon != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
				ui.Icon(c, spec.Icon).Size(12.5, 12.5).TextColor(fg).Shrink(0)
				ui.Text(c, spec.Label).FontSize(fontSize).FontWeight(weight).TextColor(fg).SingleLine()
			})
			return
		}
		ui.Text(c, spec.Label).FontSize(fontSize).FontWeight(weight).TextColor(fg).SingleLine()
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}
