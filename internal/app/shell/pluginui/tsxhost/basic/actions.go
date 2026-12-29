// actions.go 实现 PlumeButton、PlumeIconButton（含 outline 变体）、PlumeButtonGroup、PlumeSwitch 与 PlumeSegmented。
package basic

import (
	"encoding/json"
	"fmt"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type plumeButtonProps struct {
	Key      string  `json:"key,omitempty"`
	Text     string  `json:"text"`
	Icon     string  `json:"icon,omitempty"`
	IconSize float64 `json:"iconSize,omitempty"`
	Tooltip  string  `json:"tooltip,omitempty"`
	Tone     string  `json:"tone,omitempty"`
	Size     string  `json:"size,omitempty"`
	Pill     bool    `json:"pill,omitempty"`
	Disabled bool    `json:"disabled,omitempty"`
}

type plumeIconButtonProps struct {
	Key      string  `json:"key,omitempty"`
	Icon     string  `json:"icon"`
	Label    string  `json:"label,omitempty"`
	Tooltip  string  `json:"tooltip,omitempty"`
	Tone     string  `json:"tone,omitempty"`
	Size     float64 `json:"size,omitempty"`
	IconSize float64 `json:"iconSize,omitempty"`
	Active   bool    `json:"active,omitempty"`
	Badge    int     `json:"badge,omitempty"`
	Disabled bool    `json:"disabled,omitempty"`
}

type plumeSwitchProps struct {
	Key      string `json:"key,omitempty"`
	Label    string `json:"label,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type plumeButtonGroupProps struct {
	Labels string `json:"labels"`
	Pill   bool   `json:"pill,omitempty"`
}

type plumeSegmentedProps struct {
	Key       string `json:"key,omitempty"`
	Labels    string `json:"labels"`
	Icons     string `json:"icons,omitempty"`
	IconOnly  bool   `json:"iconOnly,omitempty"`
	Selected  int    `json:"selected,omitempty"`
	Compact   bool   `json:"compact,omitempty"`
	FillWidth bool   `json:"fillWidth,omitempty"`
}

type buttonRenderKey struct {
	tone action.ButtonTone
	icon string
}

func mountPlumeButton(p tsx.Props, h Hooks) {
	onClick := p.Callback("onClick")
	iconFn := p.StringFunc("icon")
	var tipFn func() string
	if p.Has("tooltip") {
		tipFn = p.StringFunc("tooltip")
	}
	key := strings.TrimSpace(p.String("key"))
	labelFn := p.StringFunc("text")
	toneFn := p.StringFunc("tone")
	size := parseButtonSize(p.String("size"))
	iconSize := float32(p.Float("iconSize", 0))
	pill := p.Bool("pill", false)
	disabledFn := p.BoolFunc("disabled", false)

	ui.DynamicOn(func() buttonRenderKey {
		return buttonRenderKey{
			tone: parseButtonTone(toneFn()),
			icon: strings.TrimSpace(iconFn()),
		}
	}, func(st buttonRenderKey) {
		var icon *ui.SVG
		if st.icon != "" {
			icon = icons.ByName(st.icon)
		}
		el := action.Button(action.ButtonSpec{
			Key:      key,
			Label:    labelFn,
			Tooltip:  tipFn,
			Icon:     icon,
			IconSize: iconSize,
			Tone:     st.tone,
			Size:     size,
			Pill:     pill,
			Disabled: disabledFn,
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

type iconButtonRenderKey struct {
	icon string
	tone string
}

func mountPlumeIconButton(p tsx.Props, h Hooks) {
	onClick := p.Callback("onClick")
	iconFn := p.StringFunc("icon")
	toneFn := p.StringFunc("tone")
	labelFn := p.StringFunc("label")
	var tipFn func() string
	if p.Has("tooltip") {
		tipFn = p.StringFunc("tooltip")
	}
	disabledFn := p.BoolFunc("disabled", false)
	var activeFn func() bool
	if p.Has("active") {
		activeFn = p.BoolFunc("active", false)
	}
	var badgeFn func() int
	if p.Has("badge") {
		rawBadge := p.FloatFunc("badge", 0)
		badgeFn = func() int { return int(rawBadge()) }
	}
	key := strings.TrimSpace(p.String("key"))
	size := float32(p.Float("size", 28))
	iconSize := float32(p.Float("iconSize", 0))

	ui.DynamicOn(func() iconButtonRenderKey {
		return iconButtonRenderKey{
			icon: strings.TrimSpace(iconFn()),
			tone: strings.ToLower(strings.TrimSpace(toneFn())),
		}
	}, func(st iconButtonRenderKey) {
		icon := icons.ByName(st.icon)
		if st.tone == "outline" {
			mountOutlineIconButton(p, h, icon, labelFn, tipFn, disabledFn, onClick)
			return
		}
		el := action.IconButton(action.IconSpec{
			Key:        key,
			Icon:       icon,
			Label:      labelFn,
			Tooltip:    tipFn,
			Tone:       parseIconTone(st.tone),
			Size:       size,
			IconSize:   iconSize,
			Active:     activeFn,
			Badge:      badgeFn,
			Disabled:   disabledFn,
			ShrinkZero: true,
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

// mountOutlineIconButton 渲染与声明式次级图标按钮完全一致的 1px 线框透明底图标按钮（用于页头「+」等操作）。
func mountOutlineIconButton(
	p tsx.Props,
	h Hooks,
	icon *ui.SVG,
	labelFn, tipFn func() string,
	disabledFn func() bool,
	onClick func(...any),
) {
	r := theme.Reader()
	size := float32(p.Float("size", float64(theme.HeightCompact)))
	iconSize := float32(p.Float("iconSize", 13))
	if iconSize <= 0 {
		iconSize = 13
	}
	el := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        strings.TrimSpace(p.String("key")),
		Label:      labelFn,
		Tooltip:    tipFn,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusBtn,
		Width:      size,
		Height:     size,
		Align:      s.Center,
		Justify:    s.Center,
		ShrinkZero: true,
		Disabled:   disabledFn,
		ExtraStyle: []s.Attr{
			s.Background(s.Transparent), s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.BorderColor(cur.Line),
					s.TextColor(cur.Ink),
					s.Hover(s.Background(cur.CardHover), s.BorderColor(cur.InkFaint)),
					s.Pressed(s.Background(cur.Elevated), s.BorderColor(cur.InkFaint)),
				)
			}),
		},
		OnClick: func() {
			h.markTrustedInput()
			if onClick != nil {
				onClick()
			}
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(iconSize), s.Height(iconSize))
		},
	})
	p.ApplyStyle(el)
}

func mountPlumeSwitch(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-sw")
	}
	checked := p.BoolSignal("checked", false)
	onChange := p.Callback("onChange")
	disabledFn := p.BoolFunc("disabled", false)
	sw := form.Switch(key, p.StringFunc("label"), checked, func(v bool) {
		h.markTrustedInput()
		if onChange != nil {
			onChange(v)
		}
	})
	sw.Disabled(disabledFn)
	p.ApplyStyle(sw)
}

func mountPlumeButtonGroup(p tsx.Props, h Hooks) {
	labelsFn := p.StringFunc("labels")
	onSelect := p.Callback("onSelect")
	pill := p.Bool("pill", true)

	ui.DynamicOn(labelsFn, func(raw string) {
		labels := parseLabelList(raw)
		segs := make([]action.ButtonGroupSegment, 0, len(labels))
		for i, lbl := range labels {
			idx := i
			// 用信号承载静态标签，避免 action.ButtonGroup 的 ui.Watch 在单测中触发静态 Effect 告警。
			lblSig := ui.NewSignal(lbl)
			segs = append(segs, action.ButtonGroupSegment{
				ID:    fmt.Sprintf("seg-%d", idx),
				Label: lblSig.Get,
				OnClick: func() {
					h.markTrustedInput()
					if onSelect != nil {
						onSelect(idx)
					}
				},
			})
		}
		if len(segs) == 0 {
			return
		}
		el := action.ButtonGroup(action.ButtonGroupSpec{
			Variant:  action.ButtonGroupOutline,
			Pill:     pill,
			Height:   28,
			PadX:     12,
			FontSize: 12,
			Segments: segs,
		})
		p.ApplyStyle(el)
	})
}

func mountPlumeSegmented(p tsx.Props, h Hooks) {
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-seg")
	}
	labelsFn := p.StringFunc("labels")
	iconsRaw := strings.TrimSpace(p.String("icons"))
	iconNames := parseLabelList(iconsRaw)
	iconOnly := p.Bool("iconOnly", false)
	onChange := p.Callback("onChange")
	compact := p.Bool("compact", false)
	fillWidth := p.Bool("fillWidth", !iconOnly)
	sel := p.IntSignal("selected", 0)

	ui.DynamicOn(labelsFn, func(raw string) {
		labels := parseLabelList(raw)
		opts := make([]form.SegmentedOption, 0, len(labels))
		for i, lbl := range labels {
			text := lbl
			opt := form.SegmentedOption{
				Key:      fmt.Sprintf("opt-%d", i),
				Label:    func() string { return text },
				IconOnly: iconOnly,
			}
			if i < len(iconNames) && iconNames[i] != "" {
				opt.Icon = icons.ByName(iconNames[i])
				opt.IconSize = 12
				if iconOnly {
					opt.Tooltip = opt.Label
				}
			}
			opts = append(opts, opt)
		}
		if len(opts) == 0 {
			return
		}
		el := form.SegmentedWithSpec(form.SegmentedSpec{
			Key:       baseKey,
			Selected:  sel,
			Options:   opts,
			Compact:   compact,
			FillWidth: fillWidth,
			OnChange: func(idx int) {
				h.markTrustedInput()
				if onChange != nil {
					onChange(idx)
				}
			},
		})
		p.ApplyStyle(el)
	})
}

func parseButtonTone(t string) action.ButtonTone {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "card":
		return action.ToneCard
	case "soft":
		return action.ToneSoft
	case "secondary":
		return action.ToneSecondary
	case "primary":
		return action.TonePrimary
	case "accent":
		return action.ToneAccent
	case "danger":
		return action.ToneDanger
	case "danger-outline", "danger_outline":
		return action.ToneDangerOutline
	case "ghost":
		return action.ToneGhost
	default:
		return action.ToneOutline
	}
}

func parseIconTone(t string) action.IconTone {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "muted":
		return action.IconToneMuted
	case "active", "active-accent", "active_accent":
		return action.IconToneActiveAccent
	case "danger", "danger-hover", "danger_hover":
		return action.IconToneDangerHover
	case "accent":
		return action.IconToneAccent
	case "subtle":
		return action.IconToneSubtle
	default:
		return action.IconToneGhost
	}
}

func parseButtonSize(sz string) action.ButtonSize {
	switch strings.ToLower(strings.TrimSpace(sz)) {
	case "xs":
		return action.SizeXS
	case "sm":
		return action.SizeSM
	case "lg":
		return action.SizeLG
	case "xl":
		return action.SizeXL
	default:
		return action.SizeMD
	}
}

// parseLabelList 解析分段器与按钮组的标签列表：优先支持 JSON 字符串/对象数组（允许标签含逗号），并向后兼容逗号分隔串。
func parseLabelList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var strs []string
		if json.Unmarshal([]byte(trimmed), &strs) == nil {
			out := make([]string, 0, len(strs))
			for _, item := range strs {
				if lbl := strings.TrimSpace(item); lbl != "" {
					out = append(out, lbl)
				}
			}
			return out
		}
		var objs []struct {
			Label string `json:"label"`
			Title string `json:"title"`
			ID    string `json:"id"`
		}
		if json.Unmarshal([]byte(trimmed), &objs) == nil {
			out := make([]string, 0, len(objs))
			for _, obj := range objs {
				lbl := strings.TrimSpace(obj.Label)
				if lbl == "" {
					lbl = strings.TrimSpace(obj.Title)
				}
				if lbl == "" {
					lbl = strings.TrimSpace(obj.ID)
				}
				if lbl != "" {
					out = append(out, lbl)
				}
			}
			return out
		}
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if lbl := strings.TrimSpace(part); lbl != "" {
			out = append(out, lbl)
		}
	}
	return out
}
