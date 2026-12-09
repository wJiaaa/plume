// toolbar_buttons.go 封装浮动标注工具条的深色玻璃图标按钮、取消/确认按钮样式及工具图标与文案映射。
package annotate

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	glassBtnBaseStyle = s.Of(
		s.Width(toolbarBtnSize), s.Height(toolbarBtnSize),
		s.Radius(8), s.Align(s.Center), s.Justify(s.Center),
	)
	glassBtnIdleStyle = s.Of(
		s.Background(s.Transparent), s.TextColor(glassIconIdle), s.Opacity(1),
		s.Hover(s.Background(glassHoverBg), s.TextColor(glassIconHover)),
	)
	glassBtnActiveStyle = s.Of(
		s.Background(glassActiveBg), s.TextColor(glassActiveFg), s.Opacity(1),
	)
	glassBtnDisabledStyle = s.Of(
		s.Background(s.Transparent), s.TextColor(glassIconIdle), s.Opacity(0.30),
	)
	cancelBtnBaseStyle = s.Of(
		s.Height(toolbarBtnSize), s.Padding(0, 10), s.Radius(8),
		s.Align(s.Center), s.Justify(s.Center),
		s.TextColor(glassIconIdle), s.Hover(s.TextColor(glassIconHover)),
	)
	confirmBtnEnabledStyle = s.Of(
		s.Background(glassActiveBg), s.Opacity(1), s.Hover(s.Opacity(0.90)),
	)
	confirmBtnDisabledStyle = s.Of(
		s.Background(glassActiveBg), s.Opacity(0.35),
	)
)

func buildBarDivider() {
	ui.Box().Style(s.Width(1), s.Height(20), s.Margin(0, 6), s.Background(glassDivider))
}

func buildGlassIconBtn(pal ui.Reader[theme.Palette], key string, ic *ui.SVG, iconSz float32, label string, activeFn, disabledFn, grabbingFn func() bool, onClick func()) {
	isDisabled := func() bool { return disabledFn != nil && disabledFn() }
	btn := ui.ButtonBase().Key(key).KeepFocus().Label(label).Tooltip(label).Disabled(isDisabled).Style(
		glassBtnBaseStyle,
		theme.HoverOf(pal),
		s.Cursor(func() s.CursorShape {
			if grabbingFn != nil && grabbingFn() {
				return s.CursorGrabbing
			}
			if !isDisabled() {
				return s.CursorPointer
			}
			return 0
		}),
		s.Dynamic(func() s.Attr {
			if isDisabled() {
				return glassBtnDisabledStyle
			}
			if activeFn != nil && activeFn() {
				return glassBtnActiveStyle
			}
			return glassBtnIdleStyle
		}),
	)
	btn.Children(func() {
		ui.Icon(ic).Style(s.Width(iconSz), s.Height(iconSz))
	})
	btn.OnClick(onClick)
}

func buildCancelBtn(pal ui.Reader[theme.Palette], key, label string, grabbingFn func() bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).KeepFocus().Label(label).Tooltip(label).Style(
		cancelBtnBaseStyle,
		theme.HoverOf(pal),
		s.Cursor(func() s.CursorShape {
			if grabbingFn != nil && grabbingFn() {
				return s.CursorGrabbing
			}
			return s.CursorPointer
		}),
	)
	btn.Children(func() {
		ui.Icon(icons.Close).Style(s.Width(17), s.Height(17))
	})
	btn.OnClick(onClick)
}

func buildConfirmBtn(pal ui.Reader[theme.Palette], key string, ic *ui.SVG, label string, disabledFn, grabbingFn func() bool, onClick func()) {
	isDisabled := func() bool { return disabledFn != nil && disabledFn() }
	btn := ui.ButtonBase().Key(key).KeepFocus().Label(label).Tooltip(label).Disabled(isDisabled).Style(
		glassBtnBaseStyle,
		theme.HoverOf(pal),
		s.Cursor(func() s.CursorShape {
			if grabbingFn != nil && grabbingFn() {
				return s.CursorGrabbing
			}
			if !isDisabled() {
				return s.CursorPointer
			}
			return 0
		}),
		s.Dynamic(func() s.Attr {
			if isDisabled() {
				return confirmBtnDisabledStyle
			}
			return confirmBtnEnabledStyle
		}),
	)
	btn.Children(func() {
		ui.Icon(ic).Style(s.Width(17), s.Height(17), s.TextColor(glassActiveFg))
	})
	btn.OnClick(onClick)
}

func toolIcon(k ToolKind) *ui.SVG {
	switch k {
	case ToolPen:
		return icons.Pencil
	case ToolArrow:
		return icons.ArrowUpRight
	case ToolLine:
		return icons.Minus
	case ToolRect:
		return icons.Square
	case ToolEllipse:
		return icons.Circle
	case ToolStep:
		return icons.ListOrdered
	case ToolText:
		return icons.Type
	case ToolMosaic:
		return icons.Grid2x2
	default:
		return icons.Pencil
	}
}

func (l ToolbarLabels) toolLabel(k ToolKind) string {
	switch k {
	case ToolPen:
		return nonEmpty(l.Pen, "Pen")
	case ToolArrow:
		return nonEmpty(l.Arrow, "Arrow")
	case ToolLine:
		return nonEmpty(l.Line, "Line")
	case ToolRect:
		return nonEmpty(l.Rect, "Rect")
	case ToolEllipse:
		return nonEmpty(l.Ellipse, "Ellipse")
	case ToolStep:
		return nonEmpty(l.Step, "Step")
	case ToolText:
		return nonEmpty(l.Text, "Text")
	case ToolMosaic:
		return nonEmpty(l.Mosaic, "Mosaic")
	default:
		return string(k)
	}
}

func nonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}
