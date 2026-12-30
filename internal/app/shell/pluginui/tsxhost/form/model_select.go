// model_select.go 实现跨插件复用的原生模型与推理思考选择器 <PlumeModelSelect>，
// 直接组合宿主 state/kit/modelpicker 原语，支持跟随默认、隐藏外部引擎与思考强度切换。
package form

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
)

// ModelCatalogSnapshot 描述宿主向 <PlumeModelSelect> 提供的响应式模型目录与默认配置快照。
type ModelCatalogSnapshot struct {
	Models        []kit.ModelPickerOption
	DefaultModel  string
	DefaultEffort string
}

type plumeModelSelectProps struct {
	Key                string       `json:"key,omitempty"`
	Value              string       `json:"value,omitempty"`
	ThinkingEffort     string       `json:"thinkingEffort,omitempty"`
	ShowThinking       bool         `json:"showThinking,omitempty"`
	FollowDefault      bool         `json:"followDefault,omitempty"`
	FollowDefaultLabel string       `json:"followDefaultLabel,omitempty"`
	FollowDefaultHint  string       `json:"followDefaultHint,omitempty"`
	Placeholder        string       `json:"placeholder,omitempty"`
	Label              string       `json:"label,omitempty"`
	NoEngines          bool         `json:"noEngines,omitempty"`
	Compact            bool         `json:"compact,omitempty"`
	PreferTop          bool         `json:"preferTop,omitempty"`
	Align              string       `json:"align,omitempty"`
	Width              float64      `json:"width,omitempty"`
	Disabled           bool         `json:"disabled,omitempty"`
	OnChange           func(string) `json:"onChange,omitempty"`
	OnSelect           func(string) `json:"onSelect,omitempty"`
	OnThinkingChange   func(string) `json:"onThinkingChange,omitempty"`
	OnOpenChange       func(bool)   `json:"onOpenChange,omitempty"`
}

func parseModelPickerAlign(raw string) overlay.PopoverAlign {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "start":
		return overlay.AlignStart
	case "center":
		return overlay.AlignCenter
	default:
		return overlay.AlignEnd
	}
}

func buildModelSelectThinkingHooks(
	p tsx.Props,
	h Hooks,
	selectedFn, thinkingFn func() string,
	noEngines bool,
	readCatalog func() ModelCatalogSnapshot,
	readLocale func() string,
	onThinkingChange func(...any),
) (optsFn func() []modelpicker.ThinkingOption, selectedThinkingFn func() string, onSelectThinkingFn func(string)) {
	if !p.Bool("showThinking", false) && !p.Has("thinkingEffort") && onThinkingChange == nil {
		return nil, nil, nil
	}
	resolveInfo := func() modelpicker.ModelThinkingInfo {
		cat := readCatalog()
		var fallbacks, fallbackEffs []string
		if cat.DefaultModel != "" {
			fallbacks = []string{cat.DefaultModel}
		}
		if cat.DefaultEffort != "" {
			fallbackEffs = []string{cat.DefaultEffort}
		}
		return modelpicker.ResolveModelThinking(modelpicker.ThinkingResolveRequest{
			Models:           modelpicker.FilterOptions(cat.Models, noEngines),
			ModelID:          strings.TrimSpace(selectedFn()),
			FallbackModelIDs: fallbacks,
			FallbackEfforts:  fallbackEffs,
			Locale:           readLocale(),
		})
	}
	optsFn = func() []modelpicker.ThinkingOption { return resolveInfo().Options }
	selectedThinkingFn = func() string { return modelpicker.EffectiveThinkingSelection(thinkingFn(), resolveInfo()) }
	onSelectThinkingFn = func(effortID string) {
		h.markTrustedInput()
		if onThinkingChange != nil {
			onThinkingChange(strings.TrimSpace(effortID))
		}
	}
	return optsFn, selectedThinkingFn, onSelectThinkingFn
}

func mountPlumeModelSelect(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-model")
	}
	selectedFn := p.StringFunc("value")
	thinkingFn := p.StringFunc("thinkingEffort")
	disabledFn := p.BoolFunc("disabled", false)
	noEngines := p.Bool("noEngines", false)
	followDefault := p.Bool("followDefault", false)
	compact := p.Bool("compact", false)
	preferTop := p.Bool("preferTop", false)
	width := float32(p.Float("width", 0))
	align := parseModelPickerAlign(p.String("align"))

	onChange := p.Callback("onChange")
	if onChange == nil {
		onChange = p.Callback("onSelect")
	}
	onThinkingChange := p.Callback("onThinkingChange")
	onOpenChange := p.Callback("onOpenChange")

	readCatalog := func() ModelCatalogSnapshot {
		if h.ModelCatalog == nil {
			return ModelCatalogSnapshot{}
		}
		return h.ModelCatalog()
	}
	readLocale := func() string {
		if h.Locale != nil {
			return h.Locale()
		}
		return locales.ActiveLocale()
	}

	var followLabelFn, followHintFn, placeholderFn, labelFn func() string
	if p.Has("followDefaultLabel") {
		followLabelFn = p.StringFunc("followDefaultLabel")
	}
	if p.Has("followDefaultHint") {
		followHintFn = p.StringFunc("followDefaultHint")
	} else if followDefault || followLabelFn != nil {
		followHintFn = func() string {
			cat := readCatalog()
			if cat.DefaultModel == "" {
				return ""
			}
			if opt, ok := modelpicker.FindOption(cat.Models, cat.DefaultModel); ok {
				if name := strings.TrimSpace(opt.Name); name != "" {
					return name
				}
				return strings.TrimSpace(opt.ModelID)
			}
			return ""
		}
	}
	if p.Has("placeholder") {
		placeholderFn = p.StringFunc("placeholder")
	}
	if p.Has("label") {
		labelFn = p.StringFunc("label")
	}

	thinkingOptsFn, selectedThinkingFn, onSelectThinkingFn := buildModelSelectThinkingHooks(
		p, h, selectedFn, thinkingFn, noEngines, readCatalog, readLocale, onThinkingChange,
	)

	overlayEntered := false
	setOverlay := func(open bool) {
		if overlayEntered == open {
			return
		}
		overlayEntered = open
		if open {
			h.enterOverlay()
		} else {
			h.leaveOverlay()
		}
		if onOpenChange != nil {
			onOpenChange(open)
		}
	}
	ui.OnCleanup(func() { setOverlay(false) })

	st := &modelpicker.State{}
	ui.OnCleanup(st.Close)

	// 常驻保活页切入后台隐藏态时主动收起已展开的模型选择弹层并归还浮层计数。
	if h.SurfaceVisible != nil {
		firstVis := true
		ui.Watch(h.SurfaceVisible, func(vis, prev bool) {
			if firstVis {
				firstVis = false
				return
			}
			if !vis && prev && st.IsOpen() {
				st.Close()
				setOverlay(false)
			}
		})
	}

	reduced := h.ReducedMotion != nil && ui.Untrack(h.ReducedMotion)
	render := func() {
		modelpicker.BuildPicker(modelpicker.Options{
			Key:                key,
			State:              st,
			Selected:           selectedFn,
			Models:             func() []kit.ModelPickerOption { return readCatalog().Models },
			Compact:            compact,
			Width:              width,
			PreferTop:          preferTop,
			Align:              align,
			Label:              labelFn,
			FollowDefault:      followDefault,
			FollowDefaultLabel: followLabelFn,
			FollowDefaultHint:  followHintFn,
			Placeholder:        placeholderFn,
			NoEngines:          noEngines,
			ThinkingOptions:    thinkingOptsFn,
			SelectedThinking:   selectedThinkingFn,
			OnSelectThinking:   onSelectThinkingFn,
			Disabled:           disabledFn,
			Reduced:            reduced,
			OnOpenChange:       setOverlay,
			OnSelect: func(modelID string) {
				h.markTrustedInput()
				if onChange != nil {
					onChange(modelID)
				}
			},
		})
	}
	if p.Has("style") {
		wrap := ui.Box()
		p.ApplyStyle(wrap)
		wrap.Children(render)
		return
	}
	render()
}
