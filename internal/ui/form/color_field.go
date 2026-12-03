// color_field.go 提供带色块预览与 #RRGGBB 等宽编辑的颜色输入控件（不依赖 overlay，浮层由调用方按需锚定）。
package form

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/theme"
)

// CanonicalHex 将 #RGB / #RRGGBB（可省前导 #）规范化为大写 #RRGGBB；无法解析时返回 false。
func CanonicalHex(text string) (string, bool) {
	raw := strings.TrimSpace(text)
	raw = strings.TrimPrefix(raw, "#")
	if len(raw) != 3 && len(raw) != 6 {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return "", false
		}
	}
	if len(raw) == 3 {
		raw = string([]byte{raw[0], raw[0], raw[1], raw[1], raw[2], raw[2]})
	}
	return "#" + strings.ToUpper(raw), true
}

// ColorToHex 将不透明 ui.Color 格式化为大写 #RRGGBB 字符串。
func ColorToHex(col ui.Color) string {
	return fmt.Sprintf("#%02X%02X%02X", col.R, col.G, col.B)
}

// ContrastingHexInk 根据色块相对亮度在深灰与纯白中择优返回可读前景色。
func ContrastingHexInk(hex string) ui.Color {
	norm, ok := CanonicalHex(hex)
	if !ok {
		return ui.Hex("#1a1c1f")
	}
	v, err := strconv.ParseUint(norm[1:], 16, 32)
	if err != nil {
		return ui.Hex("#1a1c1f")
	}
	r := float64((v >> 16) & 0xff)
	g := float64((v >> 8) & 0xff)
	b := float64(v & 0xff)
	lum := (0.2126*r + 0.7152*g + 0.0722*b) / 255.0
	if lum > 0.60 {
		return ui.Hex("#1a1c1f")
	}
	return ui.Hex("#ffffff")
}

// ColorFieldSpec 描述颜色输入控件的配置与交互回调。
type ColorFieldSpec struct {
	Key         string
	Label       string
	Value       string // 目标 Hex 颜色值，如 "#339CFF"
	Width       float32
	ReadOnly    bool
	OnChange    func(hex string)
	OnPickClick func() // 可选：点击左侧色块时通知调用方展开/收起外部选色浮层
}

type colorFieldState struct {
	initialized bool
	draft       string
	lastProp    string
	wasFocused  bool
}

// ColorField 渲染色块触发器 + 等宽 #RRGGBB 输入框，返回外框容器与色块触发按钮（供调用方挂接 overlay.Popover）。
func ColorField(c *ui.Context, p theme.Palette, spec ColorFieldSpec) (box, trigger ui.Element) {
	propNorm, propValid := CanonicalHex(spec.Value)
	displayProp := spec.Value
	if propValid {
		displayProp = propNorm
	}
	width := spec.Width
	if width <= 0 {
		width = 112
	}

	box = ui.Row(c.Key(spec.Key+"-box")).Width(width).Height(theme.HeightDefault).
		Padding(0, theme.Space8, 0, theme.Space6).Gap(theme.Space6).
		Radius(p.RBtn).AlignItems(ui.Center)
	st := ui.Local(box, "color-state", func() colorFieldState { return colorFieldState{} })
	if !st.initialized {
		st.initialized = true
		st.draft = displayProp
		st.lastProp = displayProp
	}
	// 外部值切换（如切换浅/深模式、点选预设或外部 ColorPicker 拖色）时同步显示，但不打断用户半截输入。
	if spec.ReadOnly {
		st.draft = displayProp
		st.lastProp = displayProp
	} else if displayProp != st.lastProp {
		curNorm, curOK := CanonicalHex(st.draft)
		if !st.wasFocused || (curOK && curNorm == st.lastProp) {
			st.draft = displayProp
		}
		st.lastProp = displayProp
	}

	swatchHex, valid := CanonicalHex(st.draft)
	bg := p.Input
	border := p.Line
	textCol := p.Ink
	if !valid {
		border = p.Danger
		textCol = p.Danger
	} else if !spec.ReadOnly && (st.wasFocused || box.Hovered()) {
		border = p.InkFaint.Alpha(0.55)
	}
	p.HoverWith(box.Background(bg).Border(1, border), motion.FieldFocus())
	if spec.ReadOnly {
		box.Opacity(0.75)
	}

	box.Children(func() {
		swatchCol := p.CardHover
		if valid {
			swatchCol = ui.Hex(swatchHex)
		} else if propValid {
			swatchCol = ui.Hex(propNorm)
		}
		trigger = ui.ButtonBase(c.Key(spec.Key+"-swatch")).Size(18, 18).Radius(p.RXS).
			Background(swatchCol).Border(1, p.Ink.Alpha(0.18)).Shrink(0).
			Label(spec.Label + " color")
		if !spec.ReadOnly && spec.OnPickClick != nil {
			trigger.Cursor(ui.CursorPointer)
			trigger.OnClick(spec.OnPickClick)
		} else {
			trigger.Disabled(true)
		}

		prevDraft := st.draft
		input := ui.TextInputBase(c.Key(spec.Key), &st.draft).
			Label(spec.Label).
			Font("monospace").FontSize(theme.FontSmall).TextColor(textCol).
			Disabled(spec.ReadOnly).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		input.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter {
				if norm, ok := CanonicalHex(k.Text()); ok {
					st.draft = norm
					st.lastProp = norm
					k.SetText(norm)
					if !spec.ReadOnly && spec.OnChange != nil {
						spec.OnChange(norm)
					}
				} else {
					st.draft = displayProp
					k.SetText(displayProp)
				}
				return true
			}
			return false
		})

		focused := input.Focused()
		if !spec.ReadOnly && st.draft != prevDraft {
			if norm, ok := CanonicalHex(st.draft); ok {
				if norm != st.lastProp {
					st.lastProp = norm
					if spec.OnChange != nil {
						spec.OnChange(norm)
					}
				}
			}
		}
		if st.wasFocused && !focused {
			if norm, ok := CanonicalHex(st.draft); ok {
				st.draft = norm
				st.lastProp = norm
			} else {
				st.draft = displayProp
			}
		}
		st.wasFocused = focused
	})
	return box, trigger
}
