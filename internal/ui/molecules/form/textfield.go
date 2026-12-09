// textfield.go 提供统一单行文本输入框（收口全库分散的 TextInputBase，统一高度档位、描边、聚焦态与清除钮）。
package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// TextFieldSpec 描述标准单行文本输入框的外观、状态与交互回调。
type TextFieldSpec struct {
	BoxKey          string
	InputKey        string
	ClearKey        string
	Value           *ui.Signal[string]
	Label           string
	LabelFunc       func() string // 可选响应式无障碍标签（非空时优先于 Label）
	Placeholder     string
	PlaceholderFunc func() string // 可选响应式占位文案（非空时优先于 Placeholder）
	ClearLabel      string
	ClearLabelFunc  func() string // 可选响应式清除按钮标签（非空时优先于 ClearLabel）
	PrefixIcon      *ui.SVG
	Height          float32 // 0 时默认 HeightDefault(30)；常用 28 / 30 / 32 / 34
	FontSize        float32
	PadX            float32
	Radius          float32
	BorderWidth     float32 // 0 时默认 1px
	CardBg          bool    // true 时使用 Card 底色（工具栏/搜索）；false 使用 Input 底色（表单/弹窗）
	FocusAccent     bool    // true 时聚焦态使用主题强调色边框（如胶囊 Omnibox 搜索框）
	Invalid         bool
	Clearable       bool
	AutoFocus       bool
	Disabled        bool
	Ref             *ui.Element // 可选输入框元素引用捕获（替代 0.x 的 Handle *ui.Handle）
	OnChange        func(string)
	OnSubmit        func()
	OnTextKey       func(ui.TextKey) bool
	OnClear         func()
}

// TextField 渲染统一视觉与交互契约的单行输入框，返回外框容器与内部输入元素。
func TextField(spec TextFieldSpec) (box, input ui.Element) {
	r := theme.Reader()
	h := spec.Height
	if h <= 0 {
		h = theme.HeightDefault
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontControl
	}
	padX := spec.PadX
	if padX <= 0 {
		padX = theme.Space8
	}
	boxKey := spec.BoxKey
	if boxKey == "" {
		boxKey = spec.InputKey + "-box"
	}
	clearKey := spec.ClearKey
	if clearKey == "" {
		clearKey = spec.InputKey + "-clear"
	}
	clearLabel := spec.ClearLabel
	if clearLabel == "" {
		clearLabel = "Clear"
	}
	label := spec.Label
	if label == "" {
		label = spec.Placeholder
	}
	val := spec.Value
	if val == nil {
		val = ui.NewSignal("")
	}

	bw := spec.BorderWidth
	if bw <= 0 {
		bw = 1
	}

	boxAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(h),
		s.Padding(0, padX),
		s.Gap(theme.Space6),
		s.BorderWidth(bw),
		s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			rad := spec.Radius
			if rad <= 0 {
				rad = cur.RBtn
			}
			bg, border := cur.Input, cur.Line
			if spec.CardBg {
				bg, border = cur.Card, cur.LineSoft
			}
			if spec.Invalid {
				border = cur.Danger
			}
			base := []s.Attr{
				s.Radius(rad), s.Background(bg), s.BorderColor(border),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			}
			if !spec.Disabled && !spec.Invalid {
				focusBorder := cur.InkFaint.Alpha(0.55)
				base = append(base, s.Hover(s.BorderColor(focusBorder)))
				if spec.FocusAccent {
					focusAttrs := []s.Attr{s.BorderColor(cur.Accent.Alpha(0.75))}
					if spec.BorderWidth <= 0 {
						focusAttrs = append(focusAttrs, s.BorderWidth(1.5))
					}
					base = append(base, s.FocusWithin(focusAttrs...))
				} else {
					base = append(base, s.FocusWithin(s.BorderColor(focusBorder)))
				}
			}
			return s.Of(base...)
		}),
	}
	if spec.Disabled {
		boxAttrs = append(boxAttrs, s.Opacity(0.50))
	}

	box = ui.Row().Key(boxKey).Style(boxAttrs...)
	box.Children(func() {
		if spec.PrefixIcon != nil {
			ui.Icon(spec.PrefixIcon).Style(s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
		}
		ti := ui.TextInputBase(val)
		if spec.PlaceholderFunc != nil {
			ti.Placeholder(spec.PlaceholderFunc)
		} else {
			ti.Placeholder(spec.Placeholder)
		}
		if spec.OnTextKey != nil {
			ti.OnTextKey(spec.OnTextKey)
		}
		if spec.OnSubmit != nil {
			ti.OnSubmit(spec.OnSubmit)
		}
		if spec.OnChange != nil {
			ti.OnChange(func() { spec.OnChange(val.Peek()) })
		}
		input = ti.Key(spec.InputKey)
		if spec.LabelFunc != nil {
			input.Label(spec.LabelFunc)
		} else if spec.Label == "" && spec.PlaceholderFunc != nil {
			input.Label(spec.PlaceholderFunc)
		} else {
			input.Label(label)
		}
		input.
			Style(
				s.FontSize(fontSize), s.Grow(1), s.MinWidth(0),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
				}),
			).
			Disabled(spec.Disabled).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.Ref != nil {
			input.Ref(spec.Ref)
		}
		if spec.AutoFocus {
			input.AutoFocus()
		}
		if spec.Clearable && !spec.Disabled {
			ui.Show(func() bool { return val.Get() != "" }, func() {
				action.IconButton(action.IconSpec{
					Key:       clearKey,
					Icon:      icons.Close,
					Label:     clearLabel,
					LabelFunc: spec.ClearLabelFunc,
					Size:      18,
					IconSize:  11,
					OnClick: func() {
						val.Set("")
						if spec.OnChange != nil {
							spec.OnChange("")
						}
						if spec.OnClear != nil {
							spec.OnClear()
						}
						if input.Valid() {
							input.Focus()
						}
					},
				})
			})
		}
	})
	return box, input
}
