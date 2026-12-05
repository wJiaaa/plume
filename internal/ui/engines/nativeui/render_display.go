// render_display.go 实现 6 类展示组件渲染（Text、Heading、Stat、Badge、Callout、Progress）。
package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (r *renderCtx) renderText(c *ui.Context, n *ResolvedNode) {
	p := r.p
	txt := propString(n.Props, "text", "value")
	if txt == "" {
		txt = n.Text
	}
	if txt == "" {
		return
	}
	el := ui.Text(c.Key(r.nextKey("text")), txt).LineHeight(1.5).Selectable()
	switch propString(n.Props, "size") {
	case "xs", "caption":
		el.FontSize(theme.FontCaption)
	case "sm", "small":
		el.FontSize(theme.FontSmall)
	case "lg":
		el.FontSize(theme.FontH3)
	default:
		el.FontSize(theme.FontBody)
	}
	if propBool(n.Props, "bold") {
		el.FontWeight(theme.WeightSemibold)
	} else if propBool(n.Props, "medium") {
		el.FontWeight(theme.WeightMedium)
	}
	if propBool(n.Props, "mono") {
		el.Font("monospace")
	}
	el.TextColor(toneTextColor(p, propString(n.Props, "tone", "color"), propBool(n.Props, "muted")))
}

func (r *renderCtx) renderHeading(c *ui.Context, n *ResolvedNode) {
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
	ui.Text(c.Key(r.nextKey("heading")), txt).FontSize(size).FontWeight(theme.WeightSemibold).
		TextColor(p.Ink).LineHeight(1.35).Selectable()
}

func (r *renderCtx) renderStat(c *ui.Context, n *ResolvedNode) {
	p := r.p
	lbl := propString(n.Props, "label", "title")
	val := propString(n.Props, "value")
	delta := propString(n.Props, "delta", "change")
	unit := propString(n.Props, "unit")
	tone := propString(n.Props, "tone")

	box := ui.Column(c.Key(r.nextKey("stat"))).FillWidth().Padding(theme.Space12, theme.Space12).Gap(theme.Space4).
		Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft)
	box.Children(func() {
		if lbl != "" {
			ui.Text(c, lbl).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine()
		}
		ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space6).Wrap().Children(func() {
			displayVal := val
			if unit != "" {
				displayVal += " " + unit
			}
			ui.Text(c, displayVal).FontSize(theme.FontH1).FontWeight(theme.WeightSemibold).
				FontFeatures("tnum").TextColor(p.Ink).Selectable()
			if delta != "" {
				col := toneTextColor(p, tone, true)
				if tone == "" {
					if strings.HasPrefix(delta, "+") {
						col = p.Ok
					} else if strings.HasPrefix(delta, "-") {
						col = p.Danger
					}
				}
				ui.Text(c, delta).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
					FontFeatures("tnum").TextColor(col)
			}
		})
	})
}

func (r *renderCtx) renderBadge(c *ui.Context, n *ResolvedNode) {
	txt := propString(n.Props, "label", "text", "value")
	if txt == "" {
		txt = n.Text
	}
	if txt == "" {
		return
	}
	display.Badge(c, r.p, display.BadgeSpec{
		Key:  r.nextKey("badge"),
		Text: txt,
		Tone: parseBadgeTone(propString(n.Props, "tone", "variant")),
		Dot:  propBool(n.Props, "dot"),
	})
}

func (r *renderCtx) renderCallout(c *ui.Context, n *ResolvedNode) {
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
	box := ui.Row(c.Key(r.nextKey("callout"))).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space10).
		AlignItems(ui.Start).Radius(p.RBtn).Background(accent.Alpha(theme.Lerp(0.08, 0.12, p.DarkMix))).
		Border(1, accent.Alpha(theme.Lerp(0.22, 0.30, p.DarkMix)))
	box.Children(func() {
		ui.Icon(c, ic).Size(15, 15).TextColor(accent).Margin(2, 0, 0, 0).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			if title != "" {
				ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			}
			if body != "" {
				ui.Text(c, body).FontSize(theme.FontSmall).LineHeight(1.45).TextColor(p.InkMuted).Selectable()
			}
			for _, ch := range n.Children {
				r.renderNode(c, ch)
			}
		})
	})
}

func (r *renderCtx) renderProgress(c *ui.Context, n *ResolvedNode) {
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
	ui.Column(c.Key(key)).FillWidth().Gap(theme.Space4).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			if lbl != "" {
				ui.Text(c, lbl).FontSize(theme.FontSmall).TextColor(p.InkMuted)
			}
			ui.Text(c, fmt.Sprintf("%d%%", int(ratio*100+0.5))).FontSize(theme.FontCaption).
				FontFeatures("tnum").TextColor(p.InkMuted)
		})
		ui.Box(c).FillWidth().Height(6).Radius(3).Background(p.Line).Clip().Children(func() {
			ui.Box(c).Height(6).WidthPercent(ratio * 100).Radius(3).Background(fillCol)
		})
	})
}

func toneTextColor(p theme.Palette, tone string, muted bool) ui.Color {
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
