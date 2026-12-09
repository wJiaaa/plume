// chip.go 提供克制的切换芯片按钮（ToggleChip），用于代码主题选择、表单单选选项与筛选标签。
package action

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ChipSpec 描述可切换/可选中芯片按钮的外观与行为。
// 当 SelectedFunc 非空时优先响应式追踪选中态；否则使用静态 Selected 值。
type ChipSpec struct {
	Key          string
	Label        string
	Tooltip      string
	Icon         *ui.SVG
	Selected     bool
	SelectedFunc func() bool // 可选响应式选中判定，传入时优先于 Selected
	Accent       bool        // 选中时使用 AccentDim 底 + Accent 边框与文字；默认使用克制中性 CardHover + Line
	Height       float32
	PadX         float32
	FontSize     float32
	Disabled     bool
	OnClick      func()
}

// Chip 渲染克制圆角芯片按钮，自动处理悬停、选中态与禁用态。
func Chip(spec ChipSpec) ui.Element {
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

	r := theme.Reader()
	attrs := make([]s.Attr, 0, 10)
	attrs = append(attrs,
		s.Height(h),
		s.Padding(0, padX),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.BorderWidth(1),
		s.FontWeight(theme.WeightRegular),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			selBg, selBorder, selFg := cur.CardHover, cur.Line, cur.Ink
			if spec.Accent {
				selBg, selBorder, selFg = cur.AccentDim, cur.Accent, cur.Accent
			}
			selectedLook := s.Of(
				s.Background(selBg),
				s.BorderColor(selBorder),
				s.TextColor(selFg),
				s.FontWeight(theme.WeightMedium),
				s.Hover(s.Background(selBg), s.BorderColor(selBorder), s.TextColor(selFg)),
			)
			parts := make([]s.Attr, 0, 7)
			parts = append(parts,
				s.Radius(cur.RSM),
				s.Background(cur.Input),
				s.BorderColor(cur.LineSoft),
				s.TextColor(cur.InkMuted),
				theme.HoverAttr(cur.Animating),
			)
			if !spec.Disabled {
				parts = append(parts, s.Hover(s.Background(cur.CardHover), s.BorderColor(cur.Line), s.TextColor(cur.Ink)))
			}
			if spec.SelectedFunc != nil {
				parts = append(parts, s.When(spec.SelectedFunc, selectedLook))
			} else if spec.Selected {
				parts = append(parts, selectedLook)
			}
			return s.Of(parts...)
		}),
	)
	if !spec.Disabled {
		attrs = append(attrs, s.Cursor(s.CursorPointer))
	} else {
		attrs = append(attrs, s.Disabled(s.Opacity(0.45)))
	}

	btn := ui.ButtonBase().Key(spec.Key).Style(attrs...).Label(spec.Label).Disabled(spec.Disabled)
	if spec.SelectedFunc != nil {
		btn.Checked(spec.SelectedFunc)
	} else {
		btn.Checked(spec.Selected)
	}
	if spec.Tooltip != "" {
		btn.Tooltip(spec.Tooltip)
	}

	btn.Children(func() {
		if spec.Icon != nil {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
				ui.Icon(spec.Icon).Style(s.Width(12.5), s.Height(12.5), s.NoShrink(true))
				ui.Text(spec.Label).Style(s.FontSize(fontSize), s.SingleLine(true))
			})
			return
		}
		ui.Text(spec.Label).Style(s.FontSize(fontSize), s.SingleLine(true))
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}
