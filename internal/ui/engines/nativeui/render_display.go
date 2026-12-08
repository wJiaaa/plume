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
	p := r.p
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
	attrs := []s.Attr{
		s.FontSize(fontSize),
		s.LineHeight(1.5),
		s.TextColor(toneTextColor(p, propString(n.Props, "tone", "color"), propBool(n.Props, "muted"))),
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
	p := r.p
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
		s.FontSize(size), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.LineHeight(1.35),
	).Selectable()
}

func (r *renderCtx) renderStat(n *ResolvedNode) {
	p := r.p
	lbl := propString(n.Props, "label", "title")
	val := propString(n.Props, "value")
	delta := propString(n.Props, "delta", "change")
	unit := propString(n.Props, "unit")
	tone := propString(n.Props, "tone")

	box := ui.Column().Key(r.nextKey("stat")).Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space12), s.Gap(theme.Space4),
		s.Radius(p.RBtn), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft),
	)
	box.Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true))
		}
		ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
			displayVal := val
			if unit != "" {
				displayVal += " " + unit
			}
			ui.Text(displayVal).Style(
				s.FontSize(theme.FontH1), s.FontWeight(theme.WeightSemibold),
				s.FontFeatures("tnum"), s.TextColor(p.Ink),
			).Selectable()
			if delta != "" {
				col := toneTextColor(p, tone, true)
				if tone == "" {
					if strings.HasPrefix(delta, "+") {
						col = p.Ok
					} else if strings.HasPrefix(delta, "-") {
						col = p.Danger
					}
				}
				ui.Text(delta).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					s.FontFeatures("tnum"), s.TextColor(col),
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
	display.Badge(r.p, display.BadgeSpec{
		Key:  r.nextKey("badge"),
		Text: txt,
		Tone: parseBadgeTone(propString(n.Props, "tone", "variant")),
		Dot:  propBool(n.Props, "dot"),
	})
}

func (r *renderCtx) renderCallout(n *ResolvedNode) {
	p := r.p
	tone := strings.ToLower(propString(n.Props, "tone", "variant"))
	title := propString(n.Props, "title")
	body := propString(n.Props, "text")
	if body == "" {
		body = n.Text
	}
	accent, ic := p.Accent, icons.Info
	switch tone {
	case "success", "ok":
		accent, ic = p.Ok, icons.CheckCircle
	case "warning", "warn":
		accent, ic = p.Warning, icons.TriangleAlert
	case "danger", "error":
		accent, ic = p.Danger, icons.CircleAlert
	}
	box := ui.Row().Key(r.nextKey("callout")).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space10),
		s.Align(s.Start), s.Radius(p.RBtn),
		s.Background(accent.Alpha(theme.Lerp(0.08, 0.12, p.DarkMix))),
		s.BorderWidth(1), s.BorderColor(accent.Alpha(theme.Lerp(0.22, 0.30, p.DarkMix))),
	)
	box.Children(func() {
		ui.Icon(ic).Style(s.Width(15), s.Height(15), s.TextColor(accent), s.Margin(2, 0, 0, 0), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			if title != "" {
				ui.Text(title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			}
			if body != "" {
				ui.Text(body).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.45), s.TextColor(p.InkMuted)).Selectable()
			}
			for _, ch := range n.Children {
				r.renderNode(ch)
			}
		})
	})
}

func (r *renderCtx) renderProgress(n *ResolvedNode) {
	p := r.p
	lbl := propString(n.Props, "label", "title")
	val := propFloat(n.Props, 0, "value")
	maxV := propFloat(n.Props, 100, "max")
	if maxV <= 0 {
		maxV = 100
	}
	ratio := float32(max(0.0, min(1.0, val/maxV)))
	fillCol := p.Accent
	switch strings.ToLower(propString(n.Props, "tone")) {
	case "success", "ok":
		fillCol = p.Ok
	case "warning", "warn":
		fillCol = p.Warning
	case "danger", "error":
		fillCol = p.Danger
	}
	key := r.nextKey("progress")
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			if lbl != "" {
				ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.TextColor(p.InkMuted))
			}
			ui.Text(fmt.Sprintf("%d%%", int(ratio*100+0.5))).Style(
				s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.InkMuted),
			)
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(p.Line), s.Overflow(s.Clip)).Children(func() {
			ui.Box().Style(s.Height(6), s.Width(s.Percent(ratio*100)), s.Radius(3), s.Background(fillCol))
		})
	})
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
