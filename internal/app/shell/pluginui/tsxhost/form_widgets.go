// form_widgets.go 将 Plume 表单分子组件（Slider、TextField/TextArea、SelectMenu、NumberField）注册为强类型 JSX 标签供外部 TSX 插件复用。
package tsxhost

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeSliderProps struct {
	Key      string  `json:"key,omitempty"`
	Label    string  `json:"label,omitempty"`
	Value    float64 `json:"value,omitempty"`
	Min      float64 `json:"min,omitempty"`
	Max      float64 `json:"max,omitempty"`
	Step     float64 `json:"step,omitempty"`
	Width    float64 `json:"width,omitempty"`
	Height   float64 `json:"height,omitempty"`
	Disabled bool    `json:"disabled,omitempty"`
}

type plumeTextFieldProps struct {
	Key         string  `json:"key,omitempty"`
	Value       string  `json:"value,omitempty"`
	Label       string  `json:"label,omitempty"`
	Placeholder string  `json:"placeholder,omitempty"`
	PrefixIcon  string  `json:"prefixIcon,omitempty"`
	Multiline   bool    `json:"multiline,omitempty"`
	Inline      bool    `json:"inline,omitempty"`
	MinLines    int     `json:"minLines,omitempty"`
	MaxLines    int     `json:"maxLines,omitempty"`
	Height      float64 `json:"height,omitempty"`
	MinHeight   float64 `json:"minHeight,omitempty"`
	PadX        float64 `json:"padX,omitempty"`
	PadY        float64 `json:"padY,omitempty"`
	FontSize    float64 `json:"fontSize,omitempty"`
	MaxLength   int     `json:"maxLength,omitempty"`
	CardBg      bool    `json:"cardBg,omitempty"`
	FocusAccent bool    `json:"focusAccent,omitempty"`
	Clearable   bool    `json:"clearable,omitempty"`
	Invalid     bool    `json:"invalid,omitempty"`
	Disabled    bool    `json:"disabled,omitempty"`
	AutoFocus   bool    `json:"autoFocus,omitempty"`
}

type plumeSelectProps struct {
	Key         string  `json:"key,omitempty"`
	Label       string  `json:"label,omitempty"`
	Value       string  `json:"value,omitempty"`
	Placeholder string  `json:"placeholder,omitempty"`
	Options     string  `json:"options,omitempty"`
	Width       float64 `json:"width,omitempty"`
	MenuWidth   float64 `json:"menuWidth,omitempty"`
	MinWidth    float64 `json:"minWidth,omitempty"`
	MaxHeight   float64 `json:"maxHeight,omitempty"`
	Height      float64 `json:"height,omitempty"`
	FillWidth   bool    `json:"fillWidth,omitempty"`
	Monospace   bool    `json:"monospace,omitempty"`
	Disabled    bool    `json:"disabled,omitempty"`
}

type plumeNumberFieldProps struct {
	Key          string  `json:"key,omitempty"`
	Label        string  `json:"label,omitempty"`
	Value        float64 `json:"value,omitempty"`
	Min          float64 `json:"min,omitempty"`
	Max          float64 `json:"max,omitempty"`
	Step         float64 `json:"step,omitempty"`
	Width        float64 `json:"width,omitempty"`
	Height       float64 `json:"height,omitempty"`
	Unit         string  `json:"unit,omitempty"`
	HideSteppers bool    `json:"hideSteppers,omitempty"`
	Disabled     bool    `json:"disabled,omitempty"`
}

func registerPlumeFormWidgets(app *tsx.App, rec *surfaceRecord) {
	tsx.TypedComponent[plumeSliderProps](app, "PlumeSlider", func(p tsx.Props) { mountPlumeSlider(p, rec) })
	tsx.TypedComponent[plumeTextFieldProps](app, "PlumeTextField", func(p tsx.Props) { mountPlumeTextField(p, rec) })
	tsx.TypedComponent[plumeSelectProps](app, "PlumeSelect", func(p tsx.Props) { mountPlumeSelect(p, rec) })
	tsx.TypedComponent[plumeNumberFieldProps](app, "PlumeNumberField", func(p tsx.Props) { mountPlumeNumberField(p, rec) })
}

type sliderRenderState struct {
	label    string
	disabled bool
	minVal   float64
	maxVal   float64
	step     float64
}

func mountPlumeSlider(p tsx.Props, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-slider-%d", widgetKeySeq.Add(1))
	}
	minFn := p.FloatFunc("min", 0)
	maxFn := p.FloatFunc("max", 100)
	stepFn := p.FloatFunc("step", 0)
	width := float32(p.Float("width", 0))
	height := float32(p.Float("height", 0))
	val := p.FloatSignal("value", ui.Untrack(minFn))
	labelFn := p.StringFunc("label")
	disabledFn := p.BoolFunc("disabled", false)

	onChange := p.Callback("onChange")
	onPreview := p.Callback("onPreview")
	onCommit := p.Callback("onCommit")
	onDragState := p.Callback("onDragState")

	var previewCb func(float64)
	if onPreview != nil {
		previewCb = func(v float64) {
			rec.markTrustedInput()
			onPreview(v)
		}
	} else if onChange != nil {
		previewCb = func(v float64) {
			rec.markTrustedInput()
			onChange(v)
		}
	}
	var commitCb func(float64)
	if onCommit != nil {
		commitCb = func(v float64) {
			rec.markTrustedInput()
			onCommit(v)
		}
	}
	var dragCb func(bool)
	if onDragState != nil {
		dragCb = func(dragging bool) {
			onDragState(dragging)
		}
	}

	ui.DynamicOn(func() sliderRenderState {
		return sliderRenderState{
			label:    labelFn(),
			disabled: disabledFn(),
			minVal:   minFn(),
			maxVal:   maxFn(),
			step:     stepFn(),
		}
	}, func(st sliderRenderState) {
		el := form.Slider(form.SliderSpec{
			Key:         key,
			Label:       st.label,
			Value:       val,
			Min:         st.minVal,
			Max:         st.maxVal,
			Step:        st.step,
			Width:       width,
			Height:      height,
			Disabled:    st.disabled,
			OnPreview:   previewCb,
			OnCommit:    commitCb,
			OnDragState: dragCb,
		})
		p.ApplyStyle(el)
	})
}

func mountPlumeTextField(p tsx.Props, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-tf-%d", widgetKeySeq.Add(1))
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
	maxLen := p.Int("maxLength", 0)
	autoFocus := p.Bool("autoFocus", false)

	onChange := p.Callback("onChange")
	onSubmit := p.Callback("onSubmit")
	onBlur := p.Callback("onBlur")
	onClear := p.Callback("onClear")

	if p.Bool("inline", false) {
		mountPlumeInlineTextField(p, rec, key, prefixIconFn, val, labelFn, placeholderFn, disabledFn, maxLen, autoFocus, onChange, onSubmit, onBlur)
		return
	}

	buildTextInput := func(prefixIcon *ui.SVG) {
		var box, input ui.Element
		if p.Bool("multiline", false) {
			box, input = form.TextArea(form.TextAreaSpec{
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
				AutoFocus:   autoFocus,
				OnChange: func(next string) {
					rec.markTrustedInput()
					if onChange != nil {
						onChange(next)
					}
				},
			})
		} else {
			var submitCb func()
			if onSubmit != nil {
				submitCb = func() {
					rec.markTrustedInput()
					onSubmit(val.Peek())
				}
			}
			var clearCb func()
			if onClear != nil {
				clearCb = func() {
					rec.markTrustedInput()
					onClear()
				}
			}
			box, input = form.TextField(form.TextFieldSpec{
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
				AutoFocus:   autoFocus,
				OnChange: func(next string) {
					rec.markTrustedInput()
					if onChange != nil {
						onChange(next)
					}
				},
				OnSubmit: submitCb,
				OnClear:  clearCb,
			})
		}

		// 因为 invalid/disabled 变化不能重建底层输入节点（否则会丢失键入焦点），所以以响应式样式与 Disabled 覆盖。
		r := theme.Reader()
		input.Disabled(disabledFn)
		if onBlur != nil {
			input.OnFocus(func(in bool) {
				if !in {
					rec.markTrustedInput()
					onBlur(val.Peek())
				}
			})
		}
		box.Style(s.Dynamic(func() s.Attr {
			var extra []s.Attr
			if invalidFn() {
				extra = append(extra, s.BorderColor(r.Get().Danger))
			}
			if disabledFn() {
				extra = append(extra, s.Opacity(0.50))
			}
			return s.Of(extra...)
		}))
		p.ApplyStyle(box)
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

func mountPlumeInlineTextField(
	p tsx.Props,
	rec *surfaceRecord,
	key string,
	prefixIconFn func() string,
	val *ui.Signal[string],
	labelFn, placeholderFn func() string,
	disabledFn func() bool,
	maxLen int,
	autoFocus bool,
	onChange, onSubmit, onBlur func(...any),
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
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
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
			rec.markTrustedInput()
			if onChange != nil {
				onChange(val.Peek())
			}
		})
		ti.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter {
				rec.markTrustedInput()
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
		input := ti.Key(key).
			Disabled(disabledFn).
			FocusBind(focusSig, "ed").
			Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(fontSize),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.PlaceholderColor(cur.InkFaint), s.TextColor(cur.Ink))
				}),
			).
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
					rec.markTrustedInput()
					onBlur(val.Peek())
				}
			})
		}
	})
}

type plumeSelectOption struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Disabled  bool   `json:"disabled,omitempty"`
	Separator bool   `json:"separator,omitempty"`
}

func parsePlumeSelectOptions(raw string) []plumeSelectOption {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var parsed []plumeSelectOption
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			for i := range parsed {
				if parsed[i].Label == "" {
					parsed[i].Label = parsed[i].ID
				}
				if parsed[i].ID == "" {
					parsed[i].ID = parsed[i].Label
				}
			}
			return parsed
		}
	}
	parts := strings.Split(trimmed, ",")
	out := make([]plumeSelectOption, 0, len(parts))
	for _, part := range parts {
		lbl := strings.TrimSpace(part)
		if lbl == "" {
			continue
		}
		out = append(out, plumeSelectOption{ID: lbl, Label: lbl})
	}
	return out
}

type selectRenderState struct {
	label       string
	placeholder string
	disabled    bool
}

func mountPlumeSelect(p tsx.Props, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-sel-%d", widgetKeySeq.Add(1))
	}
	valSig := p.StringSignal("value", "")
	optionsFn := p.StringFunc("options")
	labelFn := p.StringFunc("label")
	placeholderFn := p.StringFunc("placeholder")
	disabledFn := p.BoolFunc("disabled", false)
	width := float32(p.Float("width", 0))
	menuWidth := float32(p.Float("menuWidth", 0))
	minWidth := float32(p.Float("minWidth", 0))
	maxHeight := float32(p.Float("maxHeight", 0))
	height := float32(p.Float("height", 0))
	fillWidth := p.Bool("fillWidth", false)
	mono := p.Bool("monospace", false)
	onChange := p.Callback("onChange")

	parsedOpts := ui.NewMemoFunc(func() []plumeSelectOption {
		return parsePlumeSelectOptions(optionsFn())
	}, slices.Equal)

	displayFn := func() string {
		cur := valSig.Get()
		for _, opt := range parsedOpts.Get() {
			if !opt.Separator && opt.ID == cur {
				return opt.Label
			}
		}
		return cur
	}

	ui.DynamicOn(func() selectRenderState {
		return selectRenderState{
			label:       labelFn(),
			placeholder: placeholderFn(),
			disabled:    disabledFn(),
		}
	}, func(st selectRenderState) {
		el := form.SelectMenu(form.SelectMenuSpec{
			Select: form.SelectSpec{
				Key:         key,
				Label:       st.label,
				Value:       displayFn,
				Placeholder: st.placeholder,
				Width:       width,
				FillWidth:   fillWidth,
				Height:      height,
				Monospace:   mono,
				Disabled:    st.disabled,
			},
			MenuWidth: menuWidth,
			MinWidth:  minWidth,
			MaxHeight: maxHeight,
			Options: func() []form.SelectOption {
				cur := valSig.Peek()
				rawOpts := ui.Untrack(parsedOpts.Get)
				out := make([]form.SelectOption, len(rawOpts))
				for i, opt := range rawOpts {
					optID := opt.ID
					out[i] = form.SelectOption{
						Key:       fmt.Sprintf("%s-opt-%d", key, i),
						Title:     opt.Label,
						Monospace: mono,
						Selected:  !opt.Separator && optID == cur,
						Disabled:  st.disabled || opt.Disabled,
						Separator: opt.Separator,
						OnClick: func() {
							rec.markTrustedInput()
							if valSig.Peek() != optID {
								valSig.Set(optID)
							}
							if onChange != nil {
								onChange(optID)
							}
						},
					}
				}
				return out
			},
		})
		p.ApplyStyle(el)
	})
}

type numberFieldRenderState struct {
	label    string
	unit     string
	disabled bool
	minVal   float64
	maxVal   float64
	step     float64
}

func mountPlumeNumberField(p tsx.Props, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-num-%d", widgetKeySeq.Add(1))
	}
	minFn := p.FloatFunc("min", 0)
	maxFn := p.FloatFunc("max", 100)
	stepFn := p.FloatFunc("step", 1)
	width := float32(p.Float("width", 0))
	height := float32(p.Float("height", 0))
	hideSteppers := p.Bool("hideSteppers", false)
	valSig := p.FloatSignal("value", ui.Untrack(minFn))
	labelFn := p.StringFunc("label")
	unitFn := p.StringFunc("unit")
	disabledFn := p.BoolFunc("disabled", false)
	onChange := p.Callback("onChange")

	ui.DynamicOn(func() numberFieldRenderState {
		return numberFieldRenderState{
			label:    labelFn(),
			unit:     unitFn(),
			disabled: disabledFn(),
			minVal:   minFn(),
			maxVal:   maxFn(),
			step:     stepFn(),
		}
	}, func(st numberFieldRenderState) {
		el := form.NumberField(form.NumberFieldSpec{
			Key:          key,
			Label:        st.label,
			Value:        valSig,
			Min:          st.minVal,
			Max:          st.maxVal,
			Step:         st.step,
			Width:        width,
			Height:       height,
			Unit:         st.unit,
			HideSteppers: hideSteppers,
			Disabled:     st.disabled,
			OnChange: func(next float64) {
				rec.markTrustedInput()
				if onChange != nil {
					onChange(next)
				}
			},
		})
		p.ApplyStyle(el)
	})
}
