// widgets.go 将 Plume 真实的 internal/ui 公共组件（action、display、engines/markdown）注册为强类型 JSX 标签供外部 TSX 插件复用。
package tsxhost

import (
	"fmt"
	"strings"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	plumeMD "plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var widgetKeySeq atomic.Uint64

type plumeButtonProps struct {
	Key      string `json:"key,omitempty"`
	Text     string `json:"text"`
	Icon     string `json:"icon,omitempty"`
	Tooltip  string `json:"tooltip,omitempty"`
	Tone     string `json:"tone,omitempty"`
	Size     string `json:"size,omitempty"`
	Pill     bool   `json:"pill,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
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
	Disabled bool    `json:"disabled,omitempty"`
}

type plumeBadgeProps struct {
	Text     string `json:"text"`
	Tone     string `json:"tone,omitempty"`
	Dot      bool   `json:"dot,omitempty"`
	Outlined bool   `json:"outlined,omitempty"`
}

type plumeCardProps struct {
	Key      string  `json:"key,omitempty"`
	Variant  string  `json:"variant,omitempty"`
	PadX     float64 `json:"padX,omitempty"`
	PadY     float64 `json:"padY,omitempty"`
	Gap      float64 `json:"gap,omitempty"`
	Dividers bool    `json:"dividers,omitempty"`
	Flush    bool    `json:"flush,omitempty"`
	Focused  bool    `json:"focused,omitempty"`
}

type plumeCalloutProps struct {
	Tone  string `json:"tone,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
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
	Selected  int    `json:"selected,omitempty"`
	Compact   bool   `json:"compact,omitempty"`
	FillWidth bool   `json:"fillWidth,omitempty"`
}

type plumeSegmentedBarProps struct {
	Value float64 `json:"value"`
	Total float64 `json:"total,omitempty"`
	Tone  string  `json:"tone,omitempty"`
}

type plumeMarkdownProps struct {
	Source string `json:"source"`
}

// RegisterPlumeWidgets 向指定 tsx.App 暴露跨插件高复用 Plume 原生公共组件（无宿主媒体上下文版本）。
func RegisterPlumeWidgets(app *tsx.App) {
	registerPlumeWidgets(app, nil, nil)
}

func registerPlumeWidgets(app *tsx.App, host *Host, rec *surfaceRecord) {
	tsx.TypedComponent[plumeButtonProps](app, "PlumeButton", func(p tsx.Props) { mountPlumeButton(p, rec) })
	tsx.TypedComponent[plumeIconButtonProps](app, "PlumeIconButton", func(p tsx.Props) { mountPlumeIconButton(p, rec) })
	tsx.TypedComponent[plumeBadgeProps](app, "PlumeBadge", mountPlumeBadge)
	tsx.TypedComponent[plumeCardProps](app, "PlumeCard", mountPlumeCard)
	tsx.TypedComponent[plumeCalloutProps](app, "PlumeCallout", mountPlumeCallout)
	tsx.TypedComponent[plumeSwitchProps](app, "PlumeSwitch", func(p tsx.Props) { mountPlumeSwitch(p, rec) })
	tsx.TypedComponent[plumeButtonGroupProps](app, "PlumeButtonGroup", func(p tsx.Props) { mountPlumeButtonGroup(p, rec) })
	tsx.TypedComponent[plumeSegmentedProps](app, "PlumeSegmented", func(p tsx.Props) { mountPlumeSegmented(p, rec) })
	tsx.TypedComponent[plumeSegmentedBarProps](app, "PlumeSegmentedBar", mountPlumeSegmentedBar)
	tsx.TypedComponent[plumeMarkdownProps](app, "PlumeMarkdown", mountPlumeMarkdown)
	registerPlumeFormWidgets(app, rec)
	registerPlumeDialogWidgets(app, rec)
	registerPlumeMediaWidgets(app, host, rec)
}

func mountPlumeButton(p tsx.Props, rec *surfaceRecord) {
	onClick := p.Callback("onClick")
	var icon *ui.SVG
	if iconName := strings.TrimSpace(p.String("icon")); iconName != "" {
		icon = icons.ByName(iconName)
	}
	var tipFn func() string
	if p.Has("tooltip") {
		tipFn = p.StringFunc("tooltip")
	}
	key := strings.TrimSpace(p.String("key"))
	labelFn := p.StringFunc("text")
	toneFn := p.StringFunc("tone")
	size := parseButtonSize(p.String("size"))
	pill := p.Bool("pill", false)
	disabledFn := p.BoolFunc("disabled", false)

	ui.DynamicOn(func() action.ButtonTone {
		return parseButtonTone(toneFn())
	}, func(tone action.ButtonTone) {
		el := action.Button(action.ButtonSpec{
			Key:      key,
			Label:    labelFn,
			Tooltip:  tipFn,
			Icon:     icon,
			Tone:     tone,
			Size:     size,
			Pill:     pill,
			Disabled: disabledFn,
			OnClick: func() {
				rec.markTrustedInput()
				if onClick != nil {
					onClick()
				}
			},
		})
		p.ApplyStyle(el)
	})
}

func mountPlumeIconButton(p tsx.Props, rec *surfaceRecord) {
	onClick := p.Callback("onClick")
	icon := icons.ByName(strings.TrimSpace(p.String("icon")))
	labelFn := p.StringFunc("label")
	var tipFn func() string
	if p.Has("tooltip") {
		tipFn = p.StringFunc("tooltip")
	}
	disabledFn := p.BoolFunc("disabled", false)
	if strings.EqualFold(strings.TrimSpace(p.String("tone")), "outline") {
		mountOutlineIconButton(p, rec, icon, labelFn, tipFn, disabledFn, onClick)
		return
	}
	var activeFn func() bool
	if p.Has("active") {
		activeFn = p.BoolFunc("active", false)
	}
	el := action.IconButton(action.IconSpec{
		Key:        strings.TrimSpace(p.String("key")),
		Icon:       icon,
		Label:      labelFn,
		Tooltip:    tipFn,
		Tone:       parseIconTone(p.String("tone")),
		Size:       float32(p.Float("size", 28)),
		IconSize:   float32(p.Float("iconSize", 0)),
		Active:     activeFn,
		Disabled:   disabledFn,
		ShrinkZero: true,
		OnClick: func() {
			rec.markTrustedInput()
			if onClick != nil {
				onClick()
			}
		},
	})
	p.ApplyStyle(el)
}

func mountPlumeBadge(p tsx.Props) {
	textFn := p.StringFunc("text")
	toneFn := p.StringFunc("tone")
	dot := p.Bool("dot", true)
	outlined := p.Bool("outlined", false)
	ui.DynamicOn(func() display.BadgeTone {
		return parseBadgeTone(toneFn())
	}, func(tone display.BadgeTone) {
		el := display.Badge(display.BadgeSpec{
			Text:     textFn,
			Tone:     tone,
			Dot:      dot,
			Outlined: outlined,
		})
		p.ApplyStyle(el)
	})
}

func mountPlumeCard(p tsx.Props) {
	if p.Bool("flush", false) || p.Has("focused") || strings.EqualFold(strings.TrimSpace(p.String("variant")), "settings") {
		mountPlumeSectionCard(p)
		return
	}
	el := display.Card(display.CardSpec{
		Key:      strings.TrimSpace(p.String("key")),
		Variant:  parseCardVariant(p.String("variant")),
		PadX:     float32(p.Float("padX", 14)),
		PadY:     float32(p.Float("padY", 14)),
		Gap:      float32(p.Float("gap", 10)),
		Dividers: p.Bool("dividers", false),
	}, func() {
		p.MountChildren()
	})
	p.ApplyStyle(el)
}

func mountPlumeCallout(p tsx.Props) {
	r := theme.Reader()
	toneFn := p.StringFunc("tone")
	iconFn := p.StringFunc("icon")
	titleFn := p.StringFunc("title")
	textFn := p.StringFunc("text")

	row := ui.Row().Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space8),
		s.Align(s.Start), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			_, bg, border := parseCalloutColors(cur, toneFn())
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderColor(border))
		}),
	)
	p.ApplyStyle(row)
	row.Children(func() {
		accentFn := theme.ColorOf(r, func(cur theme.Palette) s.Color {
			accent, _, _ := parseCalloutColors(cur, toneFn())
			return accent
		})
		ui.DynamicOn(iconFn, func(iconName string) {
			if trimmed := strings.TrimSpace(iconName); trimmed != "" {
				ui.Icon(icons.ByName(trimmed)).Style(
					s.Width(14), s.Height(14), s.Margin(2, 0, 0, 0), s.NoShrink(true),
					s.TextColor(accentFn),
				)
				return
			}
			ui.Box().Style(
				s.Width(6), s.Height(6), s.Radius(3), s.Margin(5, 0, 0, 0), s.NoShrink(true),
				s.Background(accentFn),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Show(func() bool { return strings.TrimSpace(titleFn()) != "" }, func() {
				ui.Text(titleFn).Style(
					s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightSemibold),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
			})
			ui.Show(func() bool { return strings.TrimSpace(textFn()) != "" }, func() {
				ui.Text(textFn).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.45),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
			})
			p.MountChildren()
		})
	})
}

func mountPlumeSwitch(p tsx.Props, rec *surfaceRecord) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = fmt.Sprintf("plume-sw-%d", widgetKeySeq.Add(1))
	}
	checked := p.BoolSignal("checked", false)
	onChange := p.Callback("onChange")
	disabledFn := p.BoolFunc("disabled", false)
	sw := form.Switch(key, p.StringFunc("label"), checked, func(v bool) {
		rec.markTrustedInput()
		if onChange != nil {
			onChange(v)
		}
	})
	sw.Disabled(disabledFn)
	p.ApplyStyle(sw)
}

func mountPlumeButtonGroup(p tsx.Props, rec *surfaceRecord) {
	raw := p.String("labels")
	onSelect := p.Callback("onSelect")
	parts := strings.Split(raw, ",")
	segs := make([]action.ButtonGroupSegment, 0, len(parts))
	for i, part := range parts {
		idx := i
		lbl := strings.TrimSpace(part)
		if lbl == "" {
			continue
		}
		// 用信号承载静态标签，避免 action.ButtonGroup 的 ui.Watch 在单测中触发静态 Effect 告警。
		lblSig := ui.NewSignal(lbl)
		segs = append(segs, action.ButtonGroupSegment{
			ID:    fmt.Sprintf("seg-%d", idx),
			Label: lblSig.Get,
			OnClick: func() {
				rec.markTrustedInput()
				if onSelect != nil {
					onSelect(idx)
				}
			},
		})
	}
	el := action.ButtonGroup(action.ButtonGroupSpec{
		Variant:  action.ButtonGroupOutline,
		Pill:     p.Bool("pill", true),
		Height:   28,
		PadX:     12,
		FontSize: 12,
		Segments: segs,
	})
	p.ApplyStyle(el)
}

func mountPlumeSegmented(p tsx.Props, rec *surfaceRecord) {
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = fmt.Sprintf("plume-seg-%d", widgetKeySeq.Add(1))
	}
	labelsFn := p.StringFunc("labels")
	onChange := p.Callback("onChange")
	compact := p.Bool("compact", false)
	fillWidth := p.Bool("fillWidth", true)
	sel := p.IntSignal("selected", 0)

	ui.DynamicOn(labelsFn, func(raw string) {
		parts := strings.Split(raw, ",")
		opts := make([]form.SegmentedOption, 0, len(parts))
		for i, part := range parts {
			lbl := strings.TrimSpace(part)
			if lbl == "" {
				continue
			}
			text := lbl
			opts = append(opts, form.SegmentedOption{
				Key:   fmt.Sprintf("opt-%d", i),
				Label: func() string { return text },
			})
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
				rec.markTrustedInput()
				if onChange != nil {
					onChange(idx)
				}
			},
		})
		p.ApplyStyle(el)
	})
}

type segBarRenderState struct {
	value      float32
	total      float32
	barColor   s.Color
	trackColor s.Color
}

func mountPlumeSegmentedBar(p tsx.Props) {
	valFn := p.FloatFunc("value", 0)
	totalFn := p.FloatFunc("total", 100)
	toneFn := p.StringFunc("tone")
	box := ui.Column().Style(s.Width(s.Fill))
	p.ApplyStyle(box)
	box.Children(func() {
		ui.DynamicOn(func() segBarRenderState {
			pl := theme.Reader().Get()
			tot := float32(totalFn())
			if tot <= 0 {
				tot = 100
			}
			v := float32(valFn())
			if v < 0 {
				v = 0
			}
			if v > tot {
				v = tot
			}
			col := pl.Accent
			switch strings.ToLower(toneFn()) {
			case "warning":
				col = pl.Warning
			case "success":
				col = pl.Ok
			case "danger":
				col = pl.Danger
			}
			return segBarRenderState{
				value:      v,
				total:      tot,
				barColor:   col,
				trackColor: pl.LineSoft,
			}
		}, func(st segBarRenderState) {
			display.SegmentedBar(display.SegmentedBarSpec{
				Height:     7,
				Gap:        2,
				TrackColor: st.trackColor,
				Total:      st.total,
				Segments:   []display.BarSegment{{Key: "used", Value: st.value, Color: st.barColor}},
			})
		})
	})
}

func mountPlumeMarkdown(p tsx.Props) {
	ctx := ui.Current()
	opts := &plumeMD.Options{
		Theme: func() *plumeMD.Theme {
			pl := theme.Reader().Get()
			base := plumeMD.DefaultTheme(ui.Untrack(ctx.Theme))
			th := *base
			th.Text = pl.Ink
			th.Muted = pl.InkMuted
			th.Link = pl.Accent
			th.Rule = pl.Line
			th.TableBorder = pl.Line
			th.TableHeader = pl.Card
			th.CodeColors = codetheme.SyntaxColors(pl, pl.CodeBg, codetheme.DefaultLightID, codetheme.DefaultDarkID)
			return &th
		},
	}
	box := ui.Column().Style(s.Width(s.Fill))
	p.ApplyCommon(box)
	box.Children(func() {
		// 隔离初始化阶段对 ctx.Theme 的同步读取，防止泄漏至外层动态容器导致切主题重挂载。
		ui.Untrack(func() *plumeMD.ViewElement {
			return plumeMD.View(p.StringFunc("source"), opts)
		})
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

func parseCalloutColors(p theme.Palette, tone string) (accent, bg, border s.Color) {
	switch strings.ToLower(strings.TrimSpace(tone)) {
	case "info":
		accent = p.Accent
	case "success":
		accent = p.Ok
	case "warning":
		accent = p.Warning
	case "danger":
		accent = p.Danger
	default:
		return p.InkMuted, p.Elevated, p.LineSoft
	}
	bg = accent.Alpha(theme.Lerp(0.08, 0.12, p.DarkMix))
	border = accent.Alpha(theme.Lerp(0.22, 0.30, p.DarkMix))
	return accent, bg, border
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

func parseBadgeTone(t string) display.BadgeTone {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "info":
		return display.BadgeInfo
	case "success":
		return display.BadgeSuccess
	case "warning":
		return display.BadgeWarning
	case "danger":
		return display.BadgeDanger
	default:
		return display.BadgeNeutral
	}
}

func parseCardVariant(v string) display.CardVariant {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "elevated":
		return display.CardElevated
	case "subtle":
		return display.CardSubtle
	default:
		return display.CardSurface
	}
}
