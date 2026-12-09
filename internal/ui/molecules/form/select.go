// select.go 提供扁平克制的标准下拉选择触发器（Select），采用全站统一 DropdownChevron（0°↔180° 对称旋转），
// 与 overlay.Popover / overlay.Dropdown 组合承载选项菜单。
package form

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

// SelectSpec 描述下拉选择框触发按钮的展示与交互状态。
type SelectSpec struct {
	Key              string
	Label            string
	Value            string
	ValueFunc        func() string // 可选响应式当前展示文案，非空时优先于 Value
	Placeholder      string
	LeadingImage     ui.ImageSource // 可选前置应用/品牌图标，nil 时不占宽
	LeadingImageSize float32        // 0 时默认 15
	Width            float32        // >0 固定宽，否则按内容自适应或填满父容器
	FillWidth        bool
	Height           float32          // 0 时默认 HeightDefault (30)
	Open             *ui.Signal[bool] // 可选响应式弹层展开信号
	OpenFunc         func() bool      // 可选响应式弹层展开判定，非空时优先于 Open
	Disabled         bool
	Ref              *ui.Element // 可选触发按钮元素引用捕获
	OnClick          func()
}

func hasValidImage(src ui.ImageSource) bool {
	if src == nil {
		return false
	}
	switch img := src.(type) {
	case *ui.Bitmap:
		return img != nil
	case *ui.SVG:
		return img != nil
	default:
		w, h := ui.ImageSize(src)
		return w > 0 && h > 0
	}
}

// Select 渲染标准单行下拉选择触发器，遵循 Satin 扁平实面、悬停/按下/展开态反馈与统一 DropdownChevron 0°↔180° 旋转规范。
func Select(p theme.Palette, spec SelectSpec) ui.Element {
	h := spec.Height
	if h <= 0 {
		h = theme.HeightDefault
	}
	readValue := func() string {
		if spec.ValueFunc != nil {
			return spec.ValueFunc()
		}
		return spec.Value
	}
	initDisplay := ui.Untrack(readValue)
	if initDisplay == "" {
		initDisplay = spec.Placeholder
	}
	label := spec.Label
	if label == "" {
		label = initDisplay
	}

	var readOpen func() bool
	if spec.OpenFunc != nil {
		readOpen = spec.OpenFunc
	} else if spec.Open != nil {
		readOpen = spec.Open.Get
	}

	openBorder := p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))
	attrs := []style.Attr{
		style.Height(h),
		style.Padding(0, theme.Space8, 0, theme.Space10),
		style.Radius(p.RBtn),
		style.Align(style.Center),
		style.Background(p.Card),
		style.BorderWidth(1),
		style.BorderColor(p.Line),
		theme.HoverAttr(p.Animating),
	}
	if spec.FillWidth {
		attrs = append(attrs, style.Width(style.Fill))
	} else if spec.Width > 0 {
		attrs = append(attrs, style.Width(spec.Width))
	}
	if spec.Disabled {
		attrs = append(attrs, style.Opacity(0.45))
	} else {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(p.CardHover)),
			style.Pressed(style.Background(p.Elevated)),
		)
	}
	if readOpen != nil {
		attrs = append(attrs, style.When(readOpen,
			style.Background(p.CardHover),
			style.BorderColor(openBorder),
		))
	}

	btn := ui.ButtonBase().Key(spec.Key).Style(attrs...).Label(label).Disabled(spec.Disabled)
	if !spec.Disabled {
		btn.Group()
	}
	if readOpen != nil {
		btn.Expanded(readOpen)
	}
	if spec.Ref != nil {
		btn.Ref(spec.Ref)
	}

	btn.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(theme.Space6), style.MinWidth(0)).Children(func() {
			if hasValidImage(spec.LeadingImage) {
				imgSize := spec.LeadingImageSize
				if imgSize <= 0 {
					imgSize = 15
				}
				src := spec.LeadingImage
				ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Style(style.Width(imgSize), style.Height(imgSize), style.NoShrink(true))
			}
			if spec.ValueFunc != nil {
				ui.Text(func() string {
					if v := spec.ValueFunc(); v != "" {
						return v
					}
					return spec.Placeholder
				}).Style(
					style.FontSize(theme.FontControl),
					style.TextColor(func() style.Color {
						if spec.ValueFunc() == "" {
							return p.InkFaint
						}
						return p.Ink
					}),
					style.SingleLine(true), style.Grow(1), style.MinWidth(0),
				)
			} else {
				textCol := p.Ink
				if spec.Value == "" {
					textCol = p.InkFaint
				}
				ui.Text(initDisplay).Style(style.FontSize(theme.FontControl), style.TextColor(textCol), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			}
			chevKey := spec.Key
			if chevKey == "" {
				chevKey = spec.Label
			}
			if !spec.Disabled && readOpen != nil {
				action.DropdownChevron(chevKey+"-chev", readOpen, 14, p.IconMuted, p.Reduced)
			} else {
				action.DropdownChevron(chevKey+"-chev", false, 14, p.IconMuted, true)
			}
		})
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}
