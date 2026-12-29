// select.go 实现 PlumeSelect 下拉选择菜单及其 JSON/CSV 选项解析。
package form

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	uiform "plume/internal/ui/molecules/form"
)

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
	DimDisabled bool    `json:"dimDisabled,omitempty"`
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

func mountPlumeSelect(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-sel")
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
	dimDisabled := p.Bool("dimDisabled", true)
	onChange := p.Callback("onChange")

	parsedOpts := ui.NewMemoFunc(func() []plumeSelectOption {
		return parsePlumeSelectOptions(optionsFn())
	}, slices.Equal)

	// 同步菜单开关态到宿主活跃子浮层守卫，防止下拉展开期间按 Esc 或点设置遮罩直接关闭外层弹窗/独立页。
	openSig := ui.NewSignal(false)
	overlayEntered := false
	syncOverlay := func(open bool) {
		if open == overlayEntered {
			return
		}
		overlayEntered = open
		if open {
			h.enterOverlay()
			return
		}
		h.leaveOverlay()
	}
	firstOpen := true
	ui.Watch(openSig.Get, func(open, _ bool) {
		if firstOpen {
			firstOpen = false
			return
		}
		syncOverlay(open)
	})
	ui.OnCleanup(func() {
		syncOverlay(false)
	})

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
		el := uiform.SelectMenu(uiform.SelectMenuSpec{
			Open: openSig,
			Select: uiform.SelectSpec{
				Key:         key,
				Label:       st.label,
				Value:       displayFn,
				Placeholder: st.placeholder,
				Width:       width,
				FillWidth:   fillWidth,
				Height:      height,
				Monospace:   mono,
				Disabled:    st.disabled && dimDisabled,
			},
			MenuWidth: menuWidth,
			MinWidth:  minWidth,
			MaxHeight: maxHeight,
			Options: func() []uiform.SelectOption {
				cur := valSig.Peek()
				rawOpts := ui.Untrack(parsedOpts.Get)
				out := make([]uiform.SelectOption, len(rawOpts))
				for i, opt := range rawOpts {
					optID := opt.ID
					out[i] = uiform.SelectOption{
						Key:       fmt.Sprintf("%s-opt-%d", key, i),
						Title:     opt.Label,
						Monospace: mono,
						Selected:  !opt.Separator && optID == cur,
						Disabled:  st.disabled || opt.Disabled,
						Separator: opt.Separator,
						OnClick: func() {
							h.markTrustedInput()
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
		if !dimDisabled {
			el.Disabled(st.disabled).DimDisabled(false)
		}
		p.ApplyStyle(el)
	})
}
