// model_control.go 承载 spawnsession 三个视图共享的合体模型与推理强度选择器接线及无注入回退触发器。
package spawnsession

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildSpawnModelPicker(
	deps Deps,
	key, sessionID, selected string,
	_ *ui.Signal[string], effortSig *ui.Signal[string],
	disabledFn func() bool,
	preferTop bool,
	onChoose func(string),
	onEffortChoose func(string),
) {
	selModel := strings.TrimSpace(selected)
	thinkingOptsFn := func() []ThinkingOption {
		supports, _, opts := resolveThinkingOptionsForModel(deps.ResolveThinking, sessionID, selModel)
		if !supports || len(opts) <= 1 {
			return nil
		}
		return opts
	}
	selectedThinkingFn := func() string {
		if effortSig != nil {
			if eff := normalizeEffort(effortSig.Get()); eff != "" {
				return eff
			}
		}
		supports, defEff, opts := resolveThinkingOptionsForModel(deps.ResolveThinking, sessionID, selModel)
		if !supports {
			return "off"
		}
		if defEff != "" {
			return defEff
		}
		if len(opts) > 0 {
			return strings.TrimSpace(opts[0].ID)
		}
		return ""
	}
	selectThinking := func(val string) {
		norm := normalizeEffort(val)
		if effortSig != nil {
			effortSig.Set(norm)
		}
		if onEffortChoose != nil {
			onEffortChoose(norm)
		}
	}
	if deps.ModelPicker == nil {
		buildSpawnFallbackModelTrigger(key, selModel, disabledFn, preferTop, thinkingOptsFn, selectedThinkingFn, selectThinking)
		return
	}
	var defaultHint func() string
	if deps.ResolveThinking != nil {
		defaultHint = func() string {
			return strings.TrimSpace(deps.ResolveThinking(sessionID, "").DefaultModelName)
		}
	}
	deps.ModelPicker(ModelPickerOptions{
		Key:                key,
		Selected:           selModel,
		Compact:            true,
		Width:              240,
		FollowDefaultLabel: textModelDefault,
		FollowDefaultHint:  defaultHint,
		ThinkingOptions:    thinkingOptsFn,
		SelectedThinking:   selectedThinkingFn,
		OnSelectThinking:   selectThinking,
		Disabled:           disabledFn,
		PreferTop:          preferTop,
		OnSelect:           onChoose,
	})
}

func buildSpawnFallbackModelTrigger(
	key, selected string,
	disabledFn func() bool,
	preferTop bool,
	thinkingOptsFn func() []ThinkingOption,
	selectedThinkingFn func() string,
	onEffortChoose func(string),
) {
	opts := thinkingOptsFn()
	if selected == "" && len(opts) <= 1 {
		return
	}
	r := theme.Reader()
	c := ui.Current()
	openSig := ui.NewSignal(false)
	var anchor ui.Element
	modelLbl := func() string {
		if selected != "" {
			return selected
		}
		return textModelDefault()
	}
	type fallbackEffSnap struct {
		idx   int
		lbl   string
		lit   int
		isMax bool
	}
	effMemo := ui.NewMemo(func() fallbackEffSnap {
		if len(opts) <= 1 {
			return fallbackEffSnap{}
		}
		idx := 0
		cur := selectedThinkingFn()
		for i, opt := range opts {
			if strings.EqualFold(strings.TrimSpace(opt.ID), cur) {
				idx = i
				break
			}
		}
		picked := opts[idx]
		lbl := picked.Label
		if lbl == "" {
			lbl = effortLabel(picked.ID)
		}
		isOff := strings.EqualFold(strings.TrimSpace(picked.ID), "off")
		return fallbackEffSnap{
			idx:   idx,
			lbl:   lbl,
			lit:   overlay.EffortInlineBarLitCount(idx, len(opts), isOff),
			isMax: idx == len(opts)-1,
		}
	})
	dotCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.65) })
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      key + "-fallback",
		Label:    modelLbl,
		Tone:     primitive.ToneGhost,
		Radius:   primitive.RadiusBtn,
		Height:   theme.HeightMD,
		MaxWidth: 240,
		Padding:  s.Padding(0, theme.Space6, 0, theme.Space8),
		Align:    s.Center,
		Expanded: openSig.Get,
		Active:   openSig.Get,
		Disabled: disabledFn,
		Ref:      &anchor,
		OnClick: func() {
			if len(opts) > 1 {
				openSig.Set(!openSig.Peek())
			}
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.MinWidth(0)).Children(func() {
				ui.Text(modelLbl).Style(
					s.FontSize(theme.FontControl), s.TextColor(inkCol),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				if len(opts) > 1 {
					ui.Text("·").Style(s.FontSize(11), s.TextColor(dotCol), s.SingleLine(true), s.NoShrink(true))
					ui.Row().Style(s.Gap(3.5), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						overlay.InlineEffortBars(
							r,
							func() int { return effMemo.Get().lit },
							func() bool { return effMemo.Get().isMax },
						)
						ui.Text(func() string { return effMemo.Get().lbl }).Style(
							s.FontSize(theme.FontCaption), s.SingleLine(true), s.TextColor(mutedCol),
						)
					})
					ui.Icon(icons.ChevronDown).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(mutedCol))
				}
			})
		},
	})
	if len(opts) <= 1 {
		return
	}
	placement := overlay.PlacementBottom
	if preferTop {
		placement = overlay.PlacementTop
	}
	stops := make([]overlay.EffortStop, len(opts))
	for i, opt := range opts {
		id, lbl := opt.ID, opt.Label
		if lbl == "" {
			lbl = effortLabel(id)
		}
		stops[i] = overlay.EffortStop{
			ID:    id,
			Label: func() string { return lbl },
			IsOff: strings.EqualFold(strings.TrimSpace(id), "off"),
		}
	}
	overlay.PopoverHost(openSig.Get, overlay.PopoverHostOptions{}, func() {
		overlay.Popover(overlay.PopoverSpec{
			Key:             key + "-fallback-pop",
			Anchor:          anchor,
			Placement:       placement,
			Width:           272,
			NoFooterDivider: true,
			OnClose:         func() { openSig.Set(false) },
			Body:            func(_ ui.Element) {},
			Footer: func() {
				overlay.BuildEffortFooter(overlay.EffortFooterSpec{
					Key:          key + "-fallback-eff",
					Title:        func() string { return locales.In(c.Locale()).EffortTitle() },
					SliderLabel:  func() string { return locales.In(c.Locale()).EffortSliderLabel() },
					Stops:        stops,
					CurrentIndex: func() int { return effMemo.Get().idx },
					Reduced:      theme.ReducedOf(r),
					OnSelect: func(_ int, id string) {
						onEffortChoose(id)
					},
				})
			},
		})
	})
}

func resolveThinkingOptionsForModel(
	resolveThinking func(sessionID, modelID string) ModelThinkingInfo,
	sessionID, modelID string,
) (supports bool, defaultEffort string, opts []ThinkingOption) {
	if resolveThinking == nil {
		out := make([]ThinkingOption, 0, len(thinkingEffortOptions))
		for _, opt := range thinkingEffortOptions {
			out = append(out, ThinkingOption{ID: opt.value, Label: ui.Untrack(opt.label)})
		}
		return true, "", out
	}
	info := resolveThinking(sessionID, strings.TrimSpace(modelID))
	defEff := normalizeEffort(info.DefaultEffort)
	if !info.SupportsThinking {
		return false, "off", []ThinkingOption{{ID: "off", Label: effortLabel("off")}}
	}
	if len(info.Options) == 0 {
		out := make([]ThinkingOption, 0, len(thinkingEffortOptions))
		for _, opt := range thinkingEffortOptions {
			out = append(out, ThinkingOption{ID: opt.value, Label: ui.Untrack(opt.label)})
		}
		return true, defEff, out
	}
	return true, defEff, info.Options
}

func clampEffortForModel(
	currentEffort string,
	resolveThinking func(sessionID, modelID string) ModelThinkingInfo,
	sessionID, modelID string,
) (string, bool) {
	cur := normalizeEffort(currentEffort)
	if resolveThinking == nil || cur == "" {
		return cur, false
	}
	supports, _, opts := resolveThinkingOptionsForModel(resolveThinking, sessionID, modelID)
	if !supports {
		return "", cur != ""
	}
	for _, opt := range opts {
		if strings.EqualFold(strings.TrimSpace(opt.ID), cur) {
			return cur, false
		}
	}
	return "", true
}
