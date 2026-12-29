// action_widgets.go 1:1 封装基座原子动作与流式回复组件：
// <PlumeChip>（action.Chip）、<PlumeCopyButton>（action.CopyButton）、<PlumeActionRow>（action.ActionRow）与 <PlumeGrowingReply>（display.GrowingReply）。
package basic

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeChipProps struct {
	Key      string  `json:"key,omitempty"`
	Label    string  `json:"label"`
	Tooltip  string  `json:"tooltip,omitempty"`
	Icon     string  `json:"icon,omitempty"`
	Selected bool    `json:"selected,omitempty"`
	Accent   bool    `json:"accent,omitempty"`
	Height   float64 `json:"height,omitempty"`
	PadX     float64 `json:"padX,omitempty"`
	FontSize float64 `json:"fontSize,omitempty"`
	Disabled bool    `json:"disabled,omitempty"`
	OnClick  func()  `json:"onClick,omitempty"`
}

type plumeCopyButtonProps struct {
	Key           string  `json:"key,omitempty"`
	Icon          string  `json:"icon,omitempty"`
	Label         string  `json:"label,omitempty"`
	Tooltip       string  `json:"tooltip,omitempty"`
	CopiedTooltip string  `json:"copiedTooltip,omitempty"`
	Text          string  `json:"text"`
	Size          float64 `json:"size,omitempty"`
	IconSize      float64 `json:"iconSize,omitempty"`
	Radius        float64 `json:"radius,omitempty"`
	ActionRow     bool    `json:"actionRow,omitempty"`
	OnCopied      func()  `json:"onCopied,omitempty"`
}

type plumeActionRowProps struct {
	Key         string  `json:"key,omitempty"`
	Variant     string  `json:"variant,omitempty"`
	Gap         float64 `json:"gap,omitempty"`
	OffsetX     float64 `json:"offsetX,omitempty"`
	AlwaysShown bool    `json:"alwaysShown,omitempty"`
	Hovered     bool    `json:"hovered,omitempty"`
}

type plumeGrowingReplyProps struct {
	Key               string     `json:"key,omitempty"`
	Live              bool       `json:"live,omitempty"`
	Follow            bool       `json:"follow,omitempty"`
	ClipOverflow      bool       `json:"clipOverflow,omitempty"`
	WatchWhenIdle     bool       `json:"watchWhenIdle,omitempty"`
	StartFromZero     bool       `json:"startFromZero,omitempty"`
	FadeTopOffset     float64    `json:"fadeTopOffset,omitempty"`
	FadeInsetLeft     float64    `json:"fadeInsetLeft,omitempty"`
	MaxReleasePxPerMs float64    `json:"maxReleasePxPerMs,omitempty"`
	OnSettledChange   func(bool) `json:"onSettledChange,omitempty"`
}

type chipRenderKey struct {
	label    string
	tooltip  string
	icon     string
	disabled bool
}

func mountPlumeChip(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-chip")
	}
	labelFn := p.StringFunc("label")
	tipFn := p.StringFunc("tooltip")
	iconFn := p.StringFunc("icon")
	disabledFn := p.BoolFunc("disabled", false)
	var selectedFn func() bool
	if p.Has("selected") {
		selectedFn = p.BoolFunc("selected", false)
	}
	accent := p.Bool("accent", false)
	height := float32(p.Float("height", 0))
	padX := float32(p.Float("padX", 0))
	fontSize := float32(p.Float("fontSize", 0))
	onClick := p.Callback("onClick")

	ui.DynamicOn(func() chipRenderKey {
		return chipRenderKey{
			label:    labelFn(),
			tooltip:  tipFn(),
			icon:     strings.TrimSpace(iconFn()),
			disabled: disabledFn(),
		}
	}, func(st chipRenderKey) {
		var icon *ui.SVG
		if st.icon != "" {
			icon = icons.ByName(st.icon)
		}
		var tip func() string
		if st.tooltip != "" {
			tip = func() string { return st.tooltip }
		}
		el := action.Chip(action.ChipSpec{
			Key:      key,
			Label:    func() string { return st.label },
			Tooltip:  tip,
			Icon:     icon,
			Selected: selectedFn,
			Accent:   accent,
			Height:   height,
			PadX:     padX,
			FontSize: fontSize,
			Disabled: st.disabled,
			OnClick: func() {
				h.markTrustedInput()
				if onClick != nil {
					onClick()
				}
			},
		})
		p.ApplyStyle(el)
	})
}

func mountPlumeCopyButton(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-copy")
	}
	textFn := p.StringFunc("text")
	onCopied := p.Callback("onCopied")
	var labelFn, tipFn, copiedTipFn func() string
	if p.Has("label") {
		labelFn = p.StringFunc("label")
	}
	if p.Has("tooltip") {
		tipFn = p.StringFunc("tooltip")
	}
	if p.Has("copiedTooltip") {
		copiedTipFn = p.StringFunc("copiedTooltip")
	}
	size := float32(p.Float("size", 0))
	iconSize := float32(p.Float("iconSize", 0))
	if p.Bool("actionRow", false) {
		if size <= 0 {
			size = action.ActionRowButtonSize
		}
		if iconSize <= 0 {
			iconSize = action.ActionRowIconSize
		}
	}
	var icon *ui.SVG
	if iconName := strings.TrimSpace(p.String("icon")); iconName != "" {
		icon = icons.ByName(iconName)
	}
	onWrite := func(text string) {
		h.markTrustedInput()
		if h.CopyText != nil {
			h.CopyText(text)
		} else if ctx := theme.TryCurrentUI(); ctx != nil {
			ctx.WriteClipboard(text)
		}
		if onCopied != nil {
			onCopied()
		}
	}
	el, _ := action.CopyButton(action.CopySpec{
		Key:           key,
		Icon:          icon,
		Label:         labelFn,
		Tooltip:       tipFn,
		CopiedTooltip: copiedTipFn,
		Text:          textFn,
		Size:          size,
		IconSize:      iconSize,
		Radius:        float32(p.Float("radius", 0)),
		OnWrite:       onWrite,
	})
	p.ApplyStyle(el)
}

func mountPlumeActionRow(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-action-row")
	}
	gap := float32(p.Float("gap", 0))
	offsetX := float32(p.Float("offsetX", 0))
	switch strings.ToLower(strings.TrimSpace(p.String("variant"))) {
	case "reply":
		if gap <= 0 {
			gap = action.ActionRowReplyGap
		}
		if !p.Has("offsetX") {
			offsetX = action.ActionRowReplyOffsetX
		}
	case "user":
		if gap <= 0 {
			gap = action.ActionRowUserGap
		}
	}
	var alwaysShown, hovered func() bool
	if p.Has("alwaysShown") {
		alwaysShown = p.BoolFunc("alwaysShown", false)
	}
	if p.Has("hovered") {
		hovered = p.BoolFunc("hovered", false)
	}
	el := action.ActionRow(action.ActionRowSpec{
		Key:             key,
		Gap:             gap,
		OffsetX:         offsetX,
		AlwaysShown:     alwaysShown,
		ExternalHovered: hovered,
		Reduced:         h.ReducedMotion,
		Children: func() {
			p.MountChildren()
		},
	})
	p.ApplyStyle(el)
}

func mountPlumeGrowingReply(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-grow-reply")
	}
	liveFn := p.BoolFunc("live", false)
	var followFn func() bool
	if p.Has("follow") {
		followFn = p.BoolFunc("follow", true)
	}
	onSettledChange := p.Callback("onSettledChange")

	settled := display.GrowingReply(display.GrowingReplySpec{
		Key:               key,
		Live:              liveFn,
		Follow:            followFn,
		Reduced:           h.ReducedMotion,
		ClipOverflow:      p.Bool("clipOverflow", true),
		WatchWhenIdle:     p.Bool("watchWhenIdle", false),
		StartFromZero:     p.Bool("startFromZero", false),
		FadeBg:            func(cur theme.Palette) s.Color { return cur.Shell },
		FadeTopOffset:     float32(p.Float("fadeTopOffset", 0)),
		FadeInsetLeft:     float32(p.Float("fadeInsetLeft", 0)),
		MaxReleasePxPerMs: p.Float("maxReleasePxPerMs", 0),
		Body: func() ui.Element {
			body := ui.Column().Style(s.Width(s.Fill))
			p.ApplyStyle(body)
			body.Children(func() {
				p.MountChildren()
			})
			return body
		},
	})
	if onSettledChange != nil && settled != nil {
		first := true
		ui.Watch(settled.Get, func(cur, _ bool) {
			if first {
				first = false
				return
			}
			onSettledChange(cur)
		})
	}
}
