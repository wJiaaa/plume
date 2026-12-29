// textfield.go 实现 PlumeTextField（单行、多行 TextArea 与行内编辑模式）及其键控回调。
package form

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	uiform "plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeTextFieldProps struct {
	Key         string `json:"key,omitempty"`
	Value       string `json:"value,omitempty"`
	Label       string `json:"label,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	PrefixIcon  string `json:"prefixIcon,omitempty"`
	Multiline   bool   `json:"multiline,omitempty"`
	Inline      bool   `json:"inline,omitempty"`
	// SubmitOnEnter 让多行输入框像聊天框一样回车提交、Shift+Enter 换行；默认只有 ⌘/Ctrl+Enter 提交。
	SubmitOnEnter bool    `json:"submitOnEnter,omitempty"`
	MinLines      int     `json:"minLines,omitempty"`
	MaxLines      int     `json:"maxLines,omitempty"`
	Height        float64 `json:"height,omitempty"`
	MinHeight     float64 `json:"minHeight,omitempty"`
	PadX          float64 `json:"padX,omitempty"`
	PadY          float64 `json:"padY,omitempty"`
	FontSize      float64 `json:"fontSize,omitempty"`
	FontWeight    string  `json:"fontWeight,omitempty"`
	Muted         bool    `json:"muted,omitempty"`
	MaxLength     int     `json:"maxLength,omitempty"`
	CardBg        bool    `json:"cardBg,omitempty"`
	FocusAccent   bool    `json:"focusAccent,omitempty"`
	Clearable     bool    `json:"clearable,omitempty"`
	Password      bool    `json:"password,omitempty"`
	Monospace     bool    `json:"monospace,omitempty"`
	Invalid       bool    `json:"invalid,omitempty"`
	Disabled      bool    `json:"disabled,omitempty"`
	AutoFocus     bool    `json:"autoFocus,omitempty"`
}

func mountPlumeTextField(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-tf")
	}
	val := p.StringSignal("value", "")
	var labelFn func() string
	if p.Has("label") {
		labelFn = p.StringFunc("label")
	}
	var placeholderFn func() string
	if p.Has("placeholder") {
		placeholderFn = p.StringFunc("placeholder")
	}
	hasPrefixIcon := p.Has("prefixIcon")
	var prefixIconFn func() string
	if hasPrefixIcon {
		prefixIconFn = p.StringFunc("prefixIcon")
	}
	disabledFn := p.BoolFunc("disabled", false)
	invalidFn := p.BoolFunc("invalid", false)
	mono := p.Bool("monospace", false)
	maxLen := p.Int("maxLength", 0)
	autoFocus := p.Bool("autoFocus", false)

	onChange := p.Callback("onChange")
	onSubmit := p.Callback("onSubmit")
	onBlur := p.Callback("onBlur")
	onClear := p.Callback("onClear")
	textKeyFn := buildPlumeTextFieldKeyHandler(
		h,
		p.Bool("multiline", false),
		p.Bool("submitOnEnter", false),
		onSubmit,
		val,
		p.Callback("onEscape"),
		p.Callback("onArrowDown"),
		p.Callback("onArrowUp"),
	)

	if p.Bool("inline", false) {
		mountPlumeInlineTextField(p, h, key, prefixIconFn, val, labelFn, placeholderFn, disabledFn, maxLen, autoFocus, onChange, onSubmit, onBlur, textKeyFn)
		return
	}

	buildTextInput := func(prefixIcon *ui.SVG) {
		var box, input ui.Element
		if p.Bool("multiline", false) {
			box, input = uiform.TextArea(uiform.TextAreaSpec{
				InputKey:    key,
				Value:       val,
				Label:       labelFn,
				Placeholder: placeholderFn,
				MinLines:    p.Int("minLines", 3),
				MaxLines:    p.Int("maxLines", 0),
				Height:      float32(p.Float("height", 0)),
				MinHeight:   float32(p.Float("minHeight", 0)),
				PadX:        float32(p.Float("padX", 0)),
				PadY:        float32(p.Float("padY", 0)),
				FontSize:    float32(p.Float("fontSize", 0)),
				CardBg:      p.Bool("cardBg", false),
				FocusAccent: p.Bool("focusAccent", false),
				Monospace:   mono,
				AutoFocus:   autoFocus,
				CaretEnd:    true,
				OnChange: func(next string) {
					h.markTrustedInput()
					if onChange != nil {
						onChange(next)
					}
				},
				OnTextKey: textKeyFn,
			})
		} else {
			var submitCb func()
			if onSubmit != nil {
				submitCb = func() {
					h.markTrustedInput()
					onSubmit(val.Peek())
				}
			}
			var clearCb func()
			if onClear != nil {
				clearCb = func() {
					h.markTrustedInput()
					onClear()
				}
			}
			box, input = uiform.TextField(uiform.TextFieldSpec{
				InputKey:    key,
				Value:       val,
				Label:       labelFn,
				Placeholder: placeholderFn,
				PrefixIcon:  prefixIcon,
				Height:      float32(p.Float("height", 0)),
				FontSize:    float32(p.Float("fontSize", 0)),
				MaxLength:   maxLen,
				CardBg:      p.Bool("cardBg", false),
				FocusAccent: p.Bool("focusAccent", false),
				Clearable:   p.Bool("clearable", false),
				Password:    p.Bool("password", false),
				Monospace:   mono,
				AutoFocus:   autoFocus,
				CaretEnd:    true,
				OnChange: func(next string) {
					h.markTrustedInput()
					if onChange != nil {
						onChange(next)
					}
				},
				OnSubmit:  submitCb,
				OnTextKey: textKeyFn,
				OnClear:   clearCb,
			})
		}

		applyPlumeTextFieldState(p, box, input, val, disabledFn, invalidFn, onBlur)
	}
	if !p.Bool("multiline", false) && hasPrefixIcon {
		ui.DynamicOn(prefixIconFn, func(iconName string) {
			var icon *ui.SVG
			if trimmed := strings.TrimSpace(iconName); trimmed != "" {
				icon = icons.ByName(trimmed)
			}
			buildTextInput(icon)
		})
		return
	}
	buildTextInput(nil)
}

func applyPlumeTextFieldState(
	p tsx.Props,
	box, input ui.Element,
	val *ui.Signal[string],
	disabledFn, invalidFn func() bool,
	onBlur func(...any),
) {
	// 因为 invalid/disabled 变化不能重建底层输入节点（否则会丢失键入焦点），所以以响应式样式与 Disabled 覆盖。
	r := theme.Reader()
	input.Disabled(disabledFn)
	if onBlur != nil {
		input.OnFocus(func(in bool) {
			if !in {
				onBlur(val.Peek())
			}
		})
	}
	box.Style(s.Dynamic(func() s.Attr {
		var extra []s.Attr
		if invalidFn() {
			// 同步覆写 Hover/Focused/FocusWithin 描边，避免聚焦或悬停态覆盖红色错误边框。
			danger := r.Get().Danger
			extra = append(extra,
				s.BorderColor(danger),
				s.Hover(s.BorderColor(danger)),
				s.Focused(s.BorderColor(danger)),
				s.FocusWithin(s.BorderColor(danger)),
			)
		}
		if disabledFn() {
			extra = append(extra, s.Opacity(0.50))
		}
		return s.Of(extra...)
	}))
	p.ApplyStyle(box)
}

func buildPlumeTextFieldKeyHandler(
	h Hooks,
	multiline, submitOnEnter bool,
	onSubmit func(...any),
	val *ui.Signal[string],
	onEscape, onArrowDown, onArrowUp func(...any),
) func(ui.TextKey) bool {
	hasModSubmit := multiline && onSubmit != nil
	if !hasModSubmit && onEscape == nil && onArrowDown == nil && onArrowUp == nil {
		return nil
	}
	return func(k ui.TextKey) bool {
		if hasModSubmit && k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Ctrl || submitOnEnter && k.Mods == 0) {
			h.markTrustedInput()
			onSubmit(val.Peek())
			return true
		}
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyEscape:
			if onEscape != nil {
				h.markTrustedInput()
				onEscape(k.Text())
				return true
			}
		case ui.KeyDown:
			if onArrowDown != nil {
				h.markTrustedInput()
				onArrowDown(k.Text())
				return true
			}
		case ui.KeyUp:
			if onArrowUp != nil {
				h.markTrustedInput()
				onArrowUp(k.Text())
				return true
			}
		}
		return false
	}
}

func mountPlumeInlineTextField(
	p tsx.Props,
	h Hooks,
	key string,
	prefixIconFn func() string,
	val *ui.Signal[string],
	labelFn, placeholderFn func() string,
	disabledFn func() bool,
	maxLen int,
	autoFocus bool,
	onChange, onSubmit, onBlur func(...any),
	textKeyFn func(ui.TextKey) bool,
) {
	r := theme.Reader()
	focusSig := ui.NewSignal("")
	fontSize := float32(p.Float("fontSize", float64(theme.FontBody)))
	if fontSize <= 0 {
		fontSize = theme.FontBody
	}
	row := ui.Row().Key(key+"-inline").Style(
		s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space8),
		s.Dynamic(func() s.Attr {
			if disabledFn() {
				return s.Opacity(0.50)
			}
			return s.Of()
		}),
	)
	p.ApplyStyle(row)
	row.Children(func() {
		if prefixIconFn != nil {
			ui.DynamicOn(prefixIconFn, func(iconName string) {
				if trimmed := strings.TrimSpace(iconName); trimmed != "" {
					ui.Icon(icons.ByName(trimmed)).Style(
						s.Width(14), s.Height(14), s.NoShrink(true),
						s.TextColor(s.Palette.TextMuted),
					)
				}
			})
		}
		ti := ui.TextInputBase(val)
		if placeholderFn != nil {
			ti.Placeholder(placeholderFn)
		} else {
			ti.Placeholder("")
		}
		if maxLen > 0 {
			ti.MaxLength(maxLen)
		}
		ti.OnChange(func() {
			h.markTrustedInput()
			if onChange != nil {
				onChange(val.Peek())
			}
		})
		ti.OnTextKey(func(k ui.TextKey) bool {
			if textKeyFn != nil && textKeyFn(k) {
				return true
			}
			if k.Key == ui.KeyEnter {
				h.markTrustedInput()
				next := k.Text()
				if val.Peek() != next {
					val.Set(next)
					if onChange != nil {
						onChange(next)
					}
				}
				if onSubmit != nil {
					onSubmit(next)
				}
				focusSig.Set("")
				return true
			}
			return false
		})
		mutedText := p.Bool("muted", false)
		inAttrs := []s.Attr{
			s.Grow(1), s.MinWidth(0), s.FontSize(fontSize),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				if mutedText {
					return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.InkMuted))
				}
				return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
			}),
		}
		switch strings.ToLower(strings.TrimSpace(p.String("fontWeight"))) {
		case "medium":
			inAttrs = append(inAttrs, s.FontWeight(theme.WeightMedium))
		case "semibold":
			inAttrs = append(inAttrs, s.FontWeight(theme.WeightSemibold))
		case "bold":
			inAttrs = append(inAttrs, s.FontWeight(s.Bold))
		}
		if p.Bool("monospace", false) {
			inAttrs = append(inAttrs, s.Font("monospace"))
		}
		input := ti.Key(key).
			Disabled(disabledFn).
			FocusBind(focusSig, "ed").
			Style(inAttrs...).
			ContextMenu(theme.EditContextMenu)
		if labelFn != nil {
			input.Label(labelFn)
		} else if placeholderFn != nil {
			input.Label(placeholderFn)
		} else {
			input.Label("")
		}
		if autoFocus {
			input.AutoFocus()
		}
		if onBlur != nil {
			input.OnFocus(func(in bool) {
				if !in {
					onBlur(val.Peek())
				}
			})
		}
	})
}
