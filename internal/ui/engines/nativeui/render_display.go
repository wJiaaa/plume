// render_display.go 实现 6 类展示组件渲染（Text、Heading、Stat、Badge、Callout、Progress）。
package nativeui

import (
	"fmt"
	"math"
	"strings"
	"time"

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
		val := formatNumericText(propString(cur.Props, "value"))
		if unit := propString(cur.Props, "unit"); unit != "" {
			return formatUnitValue(val, unit)
		}
		return val
	}
	deltaFn := func() string { return propString(readNode().Props, "delta", "change") }

	box := ui.Column().Key(r.nodeKey(n, "stat")).Style(
		s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space4),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg := cur.SettingsCard
			border := cur.SettingsCardBorder
			if r.inCard {
				bg = cur.Ink.Alpha(theme.Lerp(0.025, 0.045, cur.DarkMix))
				border = cur.LineSoft
			}
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderColor(border))
		}),
	)
	r.applyEnter(box, n)
	box.Children(func() {
		ui.Show(func() bool { return lblFn() != "" }, func() {
			ui.Text(lblFn).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				s.MinWidth(0),
			)
		})
		ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6), s.Wrap(true), s.MinWidth(0)).Children(func() {
			ui.Text(valFn).Style(
				s.FontSize(theme.FontDisplay), s.FontWeight(theme.WeightSemibold),
				s.FontFeatures("tnum"), s.MinWidth(0),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })),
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

const progressAnimDuration = 200 * time.Millisecond

type progressState struct {
	hasFrom bool
	from    float64
	val     float64
	maxV    float64
}

func readProgressState(props map[string]any) progressState {
	_, hasFrom := props["from"]
	maxV := propFloat(props, 100, "max")
	if maxV <= 0 || math.IsNaN(maxV) || math.IsInf(maxV, 0) {
		maxV = 100
	}
	return progressState{
		hasFrom: hasFrom,
		from:    propFloat(props, 0, "from"),
		val:     propFloat(props, 0, "value"),
		maxV:    maxV,
	}
}

func progressSegments(ps progressState) [][2]float32 {
	if ps.maxV <= 0 {
		return nil
	}
	if !ps.hasFrom {
		r := float32(max(0.0, min(1.0, ps.val/ps.maxV)))
		if r <= 0 {
			return nil
		}
		return [][2]float32{{0, r}}
	}
	span := ps.val - ps.from
	if span <= 0 {
		return nil
	}
	if span >= ps.maxV {
		return [][2]float32{{0, 1}}
	}
	start := math.Mod(ps.from, ps.maxV)
	if start < 0 {
		start += ps.maxV
	}
	s0 := float32(start / ps.maxV)
	l := float32(span / ps.maxV)
	if s0+l <= 1.0001 {
		return [][2]float32{{s0, min(float32(1), s0+l)}}
	}
	return [][2]float32{{s0, 1}, {0, min(float32(1), s0+l-1)}}
}

func progressPercent(ps progressState) int {
	if ps.maxV <= 0 {
		return 0
	}
	span := ps.val
	if ps.hasFrom {
		span = ps.val - ps.from
	}
	return int(max(0.0, min(1.0, span/ps.maxV))*100 + 0.5)
}

func (r *renderCtx) renderProgress(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	lblFn := func() string { return propString(readNode().Props, "label", "title") }
	toneFn := func() string { return strings.ToLower(propString(readNode().Props, "tone")) }
	targetFn := func() progressState { return readProgressState(readNode().Props) }
	palReduced := theme.ReducedOf(pal)
	isReduced := func() bool { return r.opts.ReducedMotion || palReduced() }

	curPS := ui.Untrack(targetFn)
	curTone := ui.Untrack(toneFn)
	animGen := 0
	var bar ui.Element

	firstPS := true
	ui.Watch(targetFn, func(next, _ progressState) {
		if firstPS {
			firstPS = false
			return
		}
		animGen++
		gen := animGen
		if ui.Untrack(isReduced) || next == curPS {
			curPS = next
			if bar.Valid() {
				bar.Repaint()
			}
			return
		}
		start := curPS
		var elapsed time.Duration
		ui.OnFrame(func(f ui.Frame) bool {
			if gen != animGen || ui.Untrack(isReduced) {
				if gen == animGen {
					curPS = next
					if bar.Valid() {
						bar.Repaint()
					}
				}
				return false
			}
			if f.Delta > 0 {
				elapsed += f.Delta
			}
			u := float32(elapsed.Seconds() / progressAnimDuration.Seconds())
			if u >= 1 {
				curPS = next
				if bar.Valid() {
					bar.Repaint()
				}
				return false
			}
			t := float64(chartEaseOut(u))
			curPS = progressState{
				hasFrom: next.hasFrom,
				from:    start.from + (next.from-start.from)*t,
				val:     start.val + (next.val-start.val)*t,
				maxV:    next.maxV,
			}
			if bar.Valid() {
				bar.Repaint()
			}
			return true
		})
	})

	firstTone := true
	ui.Watch(toneFn, func(next, _ string) {
		if firstTone {
			firstTone = false
			return
		}
		curTone = next
		if bar.Valid() {
			bar.Repaint()
		}
	})

	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	box := ui.Column().Key(r.nodeKey(n, "progress")).Style(s.Width(s.Fill), s.Gap(theme.Space4))
	r.applyEnter(box, n)
	box.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Show(func() bool { return lblFn() != "" }, func() {
				ui.Text(lblFn).Style(s.FontSize(theme.FontSmall), s.TextColor(mutedCol), s.MinWidth(0))
			})
			ui.Show(func() bool { return !targetFn().hasFrom }, func() {
				ui.Text(func() string { return fmt.Sprintf("%d%%", progressPercent(targetFn())) }).Style(
					s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(mutedCol), s.NoShrink(true),
				)
			})
		})
		bar = ui.Box().Style(s.Width(s.Fill), s.Height(8))
		theme.RepaintOn(bar, pal)
		bar.Draw(func(painter *ui.Painter, rect ui.Rect) {
			curPal := pal.Peek()
			rad := rect.H / 2
			painter.Fill(rect, curPal.Line, rad)
			col := toneAccentColor(curPal, curTone)
			for _, seg := range progressSegments(curPS) {
				x0 := rect.X + rect.W*seg[0]
				x1 := rect.X + rect.W*seg[1]
				if x1-x0 < 0.5 {
					continue
				}
				painter.Fill(ui.Rect{X: x0, Y: rect.Y, W: max(float32(3), x1-x0), H: rect.H}, col, rad)
			}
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
