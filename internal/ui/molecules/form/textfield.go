// textfield.go 提供统一单行文本输入框（收口全库分散的 TextInputBase，统一高度档位、描边、聚焦态与清除钮）。
package form

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// TextFieldSpec 描述标准单行文本输入框的外观、状态与交互回调。
type TextFieldSpec struct {
	BoxKey      string
	InputKey    string
	ClearKey    string
	Value       *string
	Label       string
	Placeholder string
	ClearLabel  string
	PrefixIcon  *ui.SVG
	Height      float32 // 0 时默认 HeightDefault(30)；常用 28 / 30 / 32 / 34
	FontSize    float32
	PadX        float32
	Radius      float32
	BorderWidth float32 // 0 时默认 1px
	CardBg      bool    // true 时使用 Card 底色（工具栏/搜索）；false 使用 Input 底色（表单/弹窗）
	FocusAccent bool    // true 时聚焦态使用主题强调色边框（如胶囊 Omnibox 搜索框）
	Invalid     bool
	Clearable   bool
	AutoFocus   bool
	Disabled    bool
	Handle      *ui.Handle
	OnTextKey   func(ui.TextKey) bool
	OnClear     func()
}

// TextField 渲染统一视觉与交互契约的单行输入框，返回外框容器与内部输入元素。
func TextField(c *ui.Context, p theme.Palette, spec TextFieldSpec) (box, input ui.Element) {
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
	radius := spec.Radius
	if radius <= 0 {
		radius = p.RBtn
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

	bg := p.Input
	border := p.Line
	if spec.CardBg {
		bg = p.Card
		border = p.LineSoft
	}
	if spec.Invalid {
		border = p.Danger
	}

	box = ui.Row(c.Key(boxKey)).FillWidth().Height(h).Padding(0, padX).Gap(theme.Space6).
		Radius(radius).Background(bg).AlignItems(ui.Center)
	focused := spec.Handle != nil && spec.Handle.Focused(c)
	bw := spec.BorderWidth
	if bw <= 0 {
		bw = 1
	}
	if !spec.Invalid && !spec.Disabled {
		if focused && spec.FocusAccent {
			border = p.Accent.Alpha(0.75)
			if spec.BorderWidth <= 0 {
				bw = 1.5
			}
		} else if focused || box.Hovered() {
			border = p.InkFaint.Alpha(0.55)
		}
	}
	p.HoverWith(box.Border(bw, border), motion.FieldFocus())
	if spec.Disabled {
		box.Opacity(0.50)
	}
	box.Children(func() {
		if spec.PrefixIcon != nil {
			ui.Icon(c, spec.PrefixIcon).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		}
		input = ui.TextInputBase(c.Key(spec.InputKey), spec.Value).
			Label(label).Placeholder(spec.Placeholder).PlaceholderColor(p.InkFaint).
			FontSize(fontSize).TextColor(p.Ink).Disabled(spec.Disabled).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if spec.Handle != nil {
			input.Bind(spec.Handle)
		}
		if spec.AutoFocus {
			input.AutoFocus()
		}
		if spec.OnTextKey != nil {
			input.OnTextKey(spec.OnTextKey)
		}
		if spec.Clearable && !spec.Disabled && spec.Value != nil && *spec.Value != "" {
			action.IconButton(c, p, action.IconSpec{
				Key:      clearKey,
				Icon:     icons.Close,
				Label:    clearLabel,
				Size:     18,
				IconSize: 11,
				Radius:   p.RSM,
				OnClick: func() {
					*spec.Value = ""
					if spec.OnClear != nil {
						spec.OnClear()
					}
					if spec.Handle != nil {
						spec.Handle.Focus(c)
					}
				},
			})
		}
	})
	return box, input
}
