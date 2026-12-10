// render_display.go 实现 6 类展示组件渲染（Text、Heading、Stat、Badge、Callout、Progress）。
package nativeui

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (r *renderCtx) renderText(n *ResolvedNode) {
	pal := r.reader()
	txt := propString(n.Props, "text", "value")
	if txt == "" {
		txt = n.Text
	}
	if txt == "" {
		return
	}
	fontSize := theme.FontBody
	switch propString(n.Props, "size") {
	case "xs", "caption":
		fontSize = theme.FontCaption
	case "sm", "small":
		fontSize = theme.FontSmall
	case "lg":
		fontSize = theme.FontH3
	}
	tone := propString(n.Props, "tone", "color")
	muted := propBool(n.Props, "muted")
	attrs := []s.Attr{
		s.FontSize(fontSize),
		s.LineHeight(1.5),
		s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return toneTextColor(cur, tone, muted) })),
	}
	if propBool(n.Props, "bold") {
		attrs = append(attrs, s.FontWeight(theme.WeightSemibold))
	} else if propBool(n.Props, "medium") {
		attrs = append(attrs, s.FontWeight(theme.WeightMedium))
	}
	if propBool(n.Props, "mono") {
		attrs = append(attrs, s.Font("monospace"))
	}
	ui.Text(txt).Key(r.nextKey("text")).Style(attrs...).Selectable()
}

func (r *renderCtx) renderHeading(n *ResolvedNode) {
	pal := r.reader()
	txt := propString(n.Props, "text", "title")
	if txt == "" {
		txt = n.Text
	}
	if txt == "" {
		return
	}
	level := int(propFloat(n.Props, 2, "level"))
	size := theme.FontH2
	switch {
	case level <= 1:
		size = theme.FontH1
	case level == 2:
		size = theme.FontH2
	default:
		size = theme.FontH3
	}
	ui.Text(txt).Key(r.nextKey("heading")).Style(
		s.FontSize(size), s.FontWeight(theme.WeightSemibold),
		s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
		s.LineHeight(1.35),
	).Selectable()
}

func (r *renderCtx) renderStat(n *ResolvedNode) {
	pal := r.reader()
	lbl := propString(n.Props, "label", "title")
	val := propString(n.Props, "value")
	delta := propString(n.Props, "delta", "change")
	unit := propString(n.Props, "unit")
	tone := propString(n.Props, "tone")

	box := ui.Column().Key(r.nextKey("stat")).Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space12), s.Gap(theme.Space4),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	)
	box.Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.SingleLine(true))
		}
		ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
			displayVal := val
			if unit != "" {
				displayVal += " " + unit
			}
			ui.Text(displayVal).Style(
				s.FontSize(theme.FontH1), s.FontWeight(theme.WeightSemibold),
				s.FontFeatures("tnum"), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
			).Selectable()
			if delta != "" {
				colFn := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					if tone == "" {
						if strings.HasPrefix(delta, "+") {
							return cur.Ok
						} else if strings.HasPrefix(delta, "-") {
							return cur.Danger
						}
					}
					return toneTextColor(cur, tone, true)
				})
				ui.Text(delta).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					s.FontFeatures("tnum"), s.TextColor(colFn),
				)
			}
		})
	})
}

func (r *renderCtx) renderBadge(n *ResolvedNode) {
	txt := propString(n.Props, "label", "text", "value")
	if txt == "" {
		txt = n.Text
	}
	if txt == "" {
		return
	}
	display.Badge(display.BadgeSpec{
		Key:  r.nextKey("badge"),
		Text: func() string { return txt },
		Tone: parseBadgeTone(propString(n.Props, "tone", "variant")),
		Dot:  propBool(n.Props, "dot"),
	})
}

func (r *renderCtx) renderCallout(n *ResolvedNode) {
	pal := r.reader()
	tone := strings.ToLower(propString(n.Props, "tone", "variant"))
	title := propString(n.Props, "title")
	body := propString(n.Props, "text")
	if body == "" {
		body = n.Text
	}
	ic := icons.Info
	switch tone {
	case "success", "ok":
		ic = icons.CheckCircle
	case "warning", "warn":
		ic = icons.TriangleAlert
	case "danger", "error":
		ic = icons.CircleAlert
	}
	box := ui.Row().Key(r.nextKey("callout")).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space10),
		s.Align(s.Start), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			accent := toneAccentColor(cur, tone)
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(accent.Alpha(theme.Lerp(0.08, 0.12, cur.DarkMix))),
				s.BorderColor(accent.Alpha(theme.Lerp(0.22, 0.30, cur.DarkMix))),
			)
		}),
	)
	box.Children(func() {
		ui.Icon(ic).Style(
			s.Width(15),
			s.Height(15),
			s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return toneAccentColor(cur, tone) })),
			s.Margin(2, 0, 0, 0),
			s.NoShrink(true),
		)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if title != "" {
				ui.Text(title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })))
			}
			if body != "" {
				ui.Text(body).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.45), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted }))).Selectable()
			}
			for _, ch := range n.Children {
				r.renderNode(ch)
			}
		})
	})
}

func (r *renderCtx) renderProgress(n *ResolvedNode) {
	pal := r.reader()
	lbl := propString(n.Props, "label", "title")
	val := propFloat(n.Props, 0, "value")
	maxV := propFloat(n.Props, 100, "max")
	if maxV <= 0 {
		maxV = 100
	}
	ratio := float32(max(0.0, min(1.0, val/maxV)))
	tone := strings.ToLower(propString(n.Props, "tone"))
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	key := r.nextKey("progress")
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			if lbl != "" {
				ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.TextColor(mutedCol))
			}
			ui.Text(fmt.Sprintf("%d%%", int(ratio*100+0.5))).Style(
				s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(mutedCol),
			)
		})
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(6),
			s.Radius(3),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Line })),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.Box().Style(s.Height(6), s.Width(s.Percent(ratio*100)), s.Radius(3), s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return toneAccentColor(cur, tone) })))
		})
	})
}

func toneAccentColor(p theme.Palette, tone string) s.Color {
	switch tone {
	case "success", "ok":
		return p.Ok
	case "warning", "warn":
		return p.Warning
	case "danger", "error":
		return p.Danger
	default:
		return p.Accent
	}
}

func toneTextColor(p theme.Palette, tone string, muted bool) s.Color {
	switch strings.ToLower(tone) {
	case "muted", "secondary":
		return p.InkMuted
	case "faint":
		return p.InkFaint
	case "accent", "info":
		return p.Accent
	case "success", "ok":
		return p.Ok
	case "warning", "warn":
		return p.Warning
	case "danger", "error":
		return p.Danger
	}
	if muted {
		return p.InkMuted
	}
	return p.Ink
}

func parseBadgeTone(tone string) display.BadgeTone {
	switch strings.ToLower(tone) {
	case "info", "accent":
		return display.BadgeInfo
	case "success", "ok":
		return display.BadgeSuccess
	case "warning", "warn":
		return display.BadgeWarning
	case "danger", "error":
		return display.BadgeDanger
	default:
		return display.BadgeNeutral
	}
}
