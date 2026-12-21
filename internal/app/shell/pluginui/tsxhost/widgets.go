// widgets.go 将 Plume 真实的 internal/ui 公共组件（action、display、engines/markdown）注册为强类型 JSX 标签供外部 TSX 插件复用。
package tsxhost

import (
	"fmt"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	plumeMD "plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

type plumeButtonProps struct {
	Text     string `json:"text"`
	Tone     string `json:"tone,omitempty"`
	Size     string `json:"size,omitempty"`
	Pill     bool   `json:"pill,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

type plumeBadgeProps struct {
	Text     string `json:"text"`
	Tone     string `json:"tone,omitempty"`
	Dot      bool   `json:"dot,omitempty"`
	Outlined bool   `json:"outlined,omitempty"`
}

type plumeCardProps struct {
	Variant  string  `json:"variant,omitempty"`
	PadX     float64 `json:"padX,omitempty"`
	PadY     float64 `json:"padY,omitempty"`
	Gap      float64 `json:"gap,omitempty"`
	Dividers bool    `json:"dividers,omitempty"`
}

type plumeButtonGroupProps struct {
	Labels string `json:"labels"`
	Pill   bool   `json:"pill,omitempty"`
}

type plumeSegmentedProps struct {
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

// RegisterPlumeWidgets 向指定 tsx.App 暴露首批跨插件高复用 Plume 原生公共组件。
func RegisterPlumeWidgets(app *tsx.App) {
	tsx.TypedComponent[plumeButtonProps](app, "PlumeButton", mountPlumeButton)
	tsx.TypedComponent[plumeBadgeProps](app, "PlumeBadge", mountPlumeBadge)
	tsx.TypedComponent[plumeCardProps](app, "PlumeCard", mountPlumeCard)
	tsx.TypedComponent[plumeButtonGroupProps](app, "PlumeButtonGroup", mountPlumeButtonGroup)
	tsx.TypedComponent[plumeSegmentedProps](app, "PlumeSegmented", mountPlumeSegmented)
	tsx.TypedComponent[plumeSegmentedBarProps](app, "PlumeSegmentedBar", mountPlumeSegmentedBar)
	tsx.TypedComponent[plumeMarkdownProps](app, "PlumeMarkdown", mountPlumeMarkdown)
}

func mountPlumeButton(p tsx.Props) {
	onClick := p.Callback("onClick")
	el := action.Button(action.ButtonSpec{
		Label:    p.StringFunc("text"),
		Tone:     parseButtonTone(p.String("tone")),
		Size:     parseButtonSize(p.String("size")),
		Pill:     p.Bool("pill", false),
		Disabled: p.BoolFunc("disabled", false),
		OnClick: func() {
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
	el := display.Card(display.CardSpec{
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

func mountPlumeButtonGroup(p tsx.Props) {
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

func mountPlumeSegmented(p tsx.Props) {
	raw := p.String("labels")
	onChange := p.Callback("onChange")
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
	sel := p.IntSignal("selected", 0)
	el := form.SegmentedWithSpec(form.SegmentedSpec{
		Key:       "plume-seg-" + raw,
		Selected:  sel,
		Options:   opts,
		Compact:   p.Bool("compact", false),
		FillWidth: p.Bool("fillWidth", true),
		OnChange: func(idx int) {
			if onChange != nil {
				onChange(idx)
			}
		},
	})
	p.ApplyStyle(el)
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
	case "ghost":
		return action.ToneGhost
	default:
		return action.ToneOutline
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
