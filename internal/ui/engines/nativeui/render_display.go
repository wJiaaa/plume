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
	recordNodeBuild("text", n.Path)
	pal := r.reader()
	readNode := r.nodeReader(n)
	textFn := func() string {
		cur := readNode()
		txt := propString(cur.Props, "text", "value")
		if txt == "" {
			txt = cur.Text
		}
		if txt == "" && cur.Error != "" {
			return r.labels.NodeError
		}
		return txt
	}
	if r.live == nil && textFn() == "" {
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
		s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
			node := readNode()
			if node.Error != "" {
				return cur.Danger
			}
			return toneTextColor(cur, propString(node.Props, "tone", "color"), propBool(node.Props, "muted"))
		})),
	}
	if propBool(n.Props, "bold") {
		attrs = append(attrs, s.FontWeight(theme.WeightSemibold))
	} else if propBool(n.Props, "medium") {
		attrs = append(attrs, s.FontWeight(theme.WeightMedium))
	}
	if propBool(n.Props, "mono") {
		attrs = append(attrs, s.Font("monospace"))
	}
	el := ui.Text(textFn).Key(r.nodeKey(n, "text")).Style(attrs...).Selectable()
	r.applyEnter(el, n)
}

func (r *renderCtx) renderHeading(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	textFn := func() string {
		cur := readNode()
		if txt := propString(cur.Props, "text", "title"); txt != "" {
			return txt
		}
		return cur.Text
	}
	if r.live == nil && textFn() == "" {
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
	el := ui.Text(textFn).Key(r.nodeKey(n, "heading")).Style(
		s.FontSize(size), s.FontWeight(theme.WeightSemibold),
		s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
		s.LineHeight(1.35),
	).Selectable()
	r.applyEnter(el, n)
}

func (r *renderCtx) renderStat(n *ResolvedNode) {
	recordNodeBuild("stat", n.Path)
	pal := r.reader()
	readNode := r.nodeReader(n)
	lblFn := func() string { return propString(readNode().Props, "label", "title") }
	valFn := func() string {
		cur := readNode()
		val := propString(cur.Props, "value")
		if unit := propString(cur.Props, "unit"); unit != "" {
			return val + " " + unit
		}
		return val
	}
	deltaFn := func() string { return propString(readNode().Props, "delta", "change") }

	box := ui.Column().Key(r.nodeKey(n, "stat")).Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space12), s.Gap(theme.Space4),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	)
	r.applyEnter(box, n)
	box.Children(func() {
		ui.Show(func() bool { return lblFn() != "" }, func() {
			ui.Text(lblFn).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				s.SingleLine(true),
			)
		})
		ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
			ui.Text(valFn).Style(
				s.FontSize(theme.FontH1), s.FontWeight(theme.WeightSemibold),
				s.FontFeatures("tnum"), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
			).Selectable()
			ui.Show(func() bool { return deltaFn() != "" }, func() {
				colFn := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					node := readNode()
					tone := propString(node.Props, "tone")
					delta := propString(node.Props, "delta", "change")
					if tone == "" {
						if strings.HasPrefix(delta, "+") {
							return cur.Ok
						} else if strings.HasPrefix(delta, "-") {
							return cur.Danger
						}
					}
					return toneTextColor(cur, tone, true)
				})
				ui.Text(deltaFn).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					s.FontFeatures("tnum"), s.TextColor(colFn),
				)
			})
		})
	})
}

type badgeStyleKey struct {
	tone string
	dot  bool
}

func (r *renderCtx) renderBadge(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	txtFn := func() string {
		cur := readNode()
		if txt := propString(cur.Props, "label", "text", "value"); txt != "" {
			return txt
		}
		return cur.Text
	}
	if r.live == nil && txtFn() == "" {
		return
	}
	key := r.nodeKey(n, "badge")
	keyFn := func() badgeStyleKey {
		cur := readNode()
		return badgeStyleKey{
			tone: strings.ToLower(propString(cur.Props, "tone", "variant")),
			dot:  propBool(cur.Props, "dot"),
		}
	}
	wrap := ui.Box().Key(key + "-wrap")
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(keyFn, func(bk badgeStyleKey) {
			recordNodeBuild("badge", n.Path)
			display.Badge(display.BadgeSpec{
				Key:  key,
				Text: txtFn,
				Tone: parseBadgeTone(bk.tone),
				Dot:  bk.dot,
			})
		})
	})
}

func calloutIcon(tone string) *ui.SVG {
	switch tone {
	case "success", "ok":
		return icons.CheckCircle
	case "warning", "warn":
		return icons.TriangleAlert
	case "danger", "error":
		return icons.CircleAlert
	default:
		return icons.Info
	}
}

func (r *renderCtx) renderCallout(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	toneFn := func() string { return strings.ToLower(propString(readNode().Props, "tone", "variant")) }
	titleFn := func() string { return propString(readNode().Props, "title") }
	bodyFn := func() string {
		cur := readNode()
		if body := propString(cur.Props, "text"); body != "" {
			return body
		}
		return cur.Text
	}
	box := ui.Row().Key(r.nodeKey(n, "callout")).Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space10),
		s.Align(s.Start), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			accent := toneAccentColor(cur, toneFn())
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(accent.Alpha(theme.Lerp(0.08, 0.12, cur.DarkMix))),
				s.BorderColor(accent.Alpha(theme.Lerp(0.22, 0.30, cur.DarkMix))),
			)
		}),
	)
	r.applyEnter(box, n)
	box.Children(func() {
		ui.DynamicOn(toneFn, func(tone string) {
			recordNodeBuild("callout-icon", n.Path)
			ui.Icon(calloutIcon(tone)).Style(
				s.Width(15),
				s.Height(15),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return toneAccentColor(cur, tone) })),
				s.Margin(2, 0, 0, 0),
				s.NoShrink(true),
			)
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Show(func() bool { return titleFn() != "" }, func() {
				ui.Text(titleFn).Style(
					s.FontSize(theme.FontControl),
					s.FontWeight(theme.WeightSemibold),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
			})
			ui.Show(func() bool { return bodyFn() != "" }, func() {
				ui.Text(bodyFn).Style(
					s.FontSize(theme.FontSmall),
					s.LineHeight(1.45),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				).Selectable()
			})
			r.renderChildren(n)
		})
	})
}

func (r *renderCtx) renderProgress(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	lblFn := func() string { return propString(readNode().Props, "label", "title") }
	ratioFn := func() float32 {
		cur := readNode()
		val := propFloat(cur.Props, 0, "value")
		maxV := propFloat(cur.Props, 100, "max")
		if maxV <= 0 {
			maxV = 100
		}
		return float32(max(0.0, min(1.0, val/maxV)))
	}
	toneFn := func() string { return strings.ToLower(propString(readNode().Props, "tone")) }
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	box := ui.Column().Key(r.nodeKey(n, "progress")).Style(s.Width(s.Fill), s.Gap(theme.Space4))
	r.applyEnter(box, n)
	box.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Show(func() bool { return lblFn() != "" }, func() {
				ui.Text(lblFn).Style(s.FontSize(theme.FontSmall), s.TextColor(mutedCol))
			})
			ui.Text(func() string { return fmt.Sprintf("%d%%", int(ratioFn()*100+0.5)) }).Style(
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
			ui.Box().Style(
				s.Height(6),
				s.Radius(3),
				s.Dynamic(func() s.Attr {
					return s.Width(s.Percent(ratioFn() * 100))
				}),
				s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return toneAccentColor(cur, toneFn()) })),
			)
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
