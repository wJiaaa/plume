// render_display.go 实现 6 类展示组件渲染（Text、Heading、Stat、Badge、Callout、Progress）。
package nativeui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (r *renderCtx) renderText(n *ResolvedNode) {
	recordNodeBuild("text", n.Path)
	pal := r.reader()
	readNode := r.nodeReader(n)
	textFn := func() string {
		cur := readNode()
		txt := dsl.PropString(cur.Props, "text", "value")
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
	switch dsl.PropString(n.Props, "size") {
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
			return toneTextColor(cur, dsl.PropString(node.Props, "tone", "color"), dsl.PropBool(node.Props, "muted"))
		})),
	}
	if dsl.PropBool(n.Props, "bold") {
		attrs = append(attrs, s.FontWeight(theme.WeightSemibold))
	} else if dsl.PropBool(n.Props, "medium") {
		attrs = append(attrs, s.FontWeight(theme.WeightMedium))
	}
	if dsl.PropBool(n.Props, "mono") {
		attrs = append(attrs, s.Font("monospace"))
	}
	el := ui.Text(textFn).Key(r.nodeKey(n, "text")).Style(attrs...).Selectable()
	r.applyEnter(el, n)
}

func (r *renderCtx) renderHeading(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	textFn := func() string {
		cur := readNode()
		if txt := dsl.PropString(cur.Props, "text", "title"); txt != "" {
			return txt
		}
		return cur.Text
	}
	if r.live == nil && textFn() == "" {
		return
	}
	level := int(dsl.PropFloat(n.Props, 2, "level"))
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
		s.TextColor(s.Palette.Text),
		s.LineHeight(1.35),
	).Selectable()
	r.applyEnter(el, n)
}

// statRowWidth 是数值并排时的起始宽度，窄窗里三个数值也能放在一行。
const statRowWidth float32 = 88

func (r *renderCtx) renderStat(n *ResolvedNode) {
	recordNodeBuild("stat", n.Path)
	pal := r.reader()
	readNode := r.nodeReader(n)
	lblFn := func() string { return dsl.PropString(readNode().Props, "label", "title") }
	textFn := func() statText { return statTextOf(readNode().Props) }
	var places figure.Decimals
	valFn := func() string { return minusSign(places.Hold(textFn().value)) }
	deltaFn := func() string { return textFn().note }

	box := ui.Column().Key(r.nodeKey(n, "stat")).Style(s.MinWidth(0), s.Gap(theme.Space2))
	fit := r.statFit
	switch {
	case fit != nil && r.inRow:
		box.Style(s.Basis(func() float32 { return max(statRowWidth, fit().width) }), s.Grow(func() float32 {
			if fit().width > 0 {
				return 0 // 每格已定宽，末行不足时也和上一行对齐
			}
			return 1
		}))
	default:
		box.Style(s.Width(s.Fill))
	}
	longest := float32(0) // 只增不减，拖动时字号不来回跳
	fontFn := func() float32 {
		if fit != nil {
			return fit().font
		}
		longest = max(longest, textEms(valFn()))
		return soloStatFont(longest, 320)
	}
	r.applyEnter(box, n)
	box.Children(func() {
		ui.Show(func() bool { return lblFn() != "" }, func() {
			ui.Text(lblFn).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(s.Palette.TextMuted),
				s.MinWidth(0),
			)
		})
		ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6), s.Wrap(true), s.MinWidth(0)).Children(func() {
			ui.DynamicOn(fontFn, func(size float32) {
				c, font := ui.Current(), []s.Attr{s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum")}
				face, widest := s.Of(append([]s.Attr{s.FontSize(size)}, font...)...), float32(0)
				figure.Morph(figure.MorphSpec{
					Key: r.nodeKey(n, "stat-value"), Text: valFn, Size: size, Ink: func(cur theme.Palette) s.Color { return cur.Ink },
					Font: font, Still: r.still, Selectable: true,
				}).Style(s.MinWidth(func() float32 {
					if deltaFn() == "" {
						return 0
					}
					widest = max(widest, c.ShapeText(valFn(), face, 0).Width) // 只增不减，位数变化时旁边的变化量不跟着移位
					return widest
				}))
			})
			colFn := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
				text := textFn()
				tone := cmp.Or(dsl.PropString(readNode().Props, "tone"), text.tone)
				switch {
				case tone != "":
				case text.trend > 0 || strings.HasPrefix(text.note, "+"):
					return cur.Ok
				case text.trend < 0 || strings.HasPrefix(text.note, "-"):
					return cur.Danger
				}
				return toneTextColor(cur, tone, true)
			})
			ui.DynamicOn(func() int { return textFn().trend }, func(trend int) {
				if trend == 0 {
					return
				}
				arrow := icons.Send
				if trend < 0 {
					arrow = icons.ArrowDown
				}
				ui.Icon(arrow).Style(s.Width(13), s.Height(13), s.TextColor(colFn), s.NoShrink(true))
			})
			ui.Show(func() bool { return deltaFn() != "" }, func() {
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
		if txt := dsl.PropString(cur.Props, "label", "text", "value"); txt != "" {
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
			tone: strings.ToLower(dsl.PropString(cur.Props, "tone", "variant")),
			dot:  dsl.PropBool(cur.Props, "dot"),
		}
	}
	wrap := ui.Row().Key(key + "-wrap").Style(s.Align(s.Center)) // 横向容器让标签保持自身宽度，不被竖排的父级拉满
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
	toneFn := func() string { return strings.ToLower(dsl.PropString(readNode().Props, "tone", "variant")) }
	titleFn := func() string { return dsl.PropString(readNode().Props, "title") }
	bodyFn := func() string {
		cur := readNode()
		if body := dsl.PropString(cur.Props, "text"); body != "" {
			return body
		}
		return cur.Text
	}
	box := ui.Row().Key(r.nodeKey(n, "callout")).Style(
		s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Start),
	)
	r.applyEnter(box, n)
	box.Children(func() {
		// 图标与标题的第一行对齐，不随正文行数往下移。
		ui.Column().Style(s.AlignSelf(s.Start), s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() {
			ui.DynamicOn(toneFn, func(tone string) {
				recordNodeBuild("callout-icon", n.Path)
				ui.Icon(calloutIcon(tone)).Style(
					s.Width(15),
					s.Height(15),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return toneAccentColor(cur, tone) })),
					s.NoShrink(true),
				)
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Show(func() bool { return titleFn() != "" }, func() {
				ui.Text(titleFn).Style(
					s.FontSize(theme.FontControl),
					s.FontWeight(theme.WeightSemibold),
					s.TextColor(s.Palette.Text),
				)
			})
			ui.Show(func() bool { return bodyFn() != "" }, func() {
				ui.Text(bodyFn).Style(
					s.FontSize(theme.FontSmall),
					s.LineHeight(1.45),
					s.TextColor(s.Palette.TextMuted),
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
	maxV := dsl.PropFloat(props, 100, "max")
	if maxV <= 0 || math.IsNaN(maxV) || math.IsInf(maxV, 0) {
		maxV = 100
	}
	return progressState{
		hasFrom: hasFrom,
		from:    dsl.PropFloat(props, 0, "from"),
		val:     dsl.PropFloat(props, 0, "value"),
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
	lblFn := func() string { return dsl.PropString(readNode().Props, "label", "title") }
	toneFn := func() string { return strings.ToLower(dsl.PropString(readNode().Props, "tone")) }
	targetFn := func() progressState { return readProgressState(readNode().Props) }
	palReduced := theme.ReducedOf(pal)
	isReduced := func() bool { return r.opts.ReducedMotion || palReduced() }

	curPS := ui.Untrack(targetFn)
	curTone := ui.Untrack(toneFn)
	animGen := 0
	var bar ui.Element
	var pace figure.Pace
	c := ui.Current()

	firstPS := true
	ui.Watch(targetFn, func(next, _ progressState) {
		if firstPS {
			firstPS = false
			return
		}
		animGen++
		gen := animGen
		if pace.Rapid(c.Now()) || ui.Untrack(r.still) || ui.Untrack(isReduced) || next == curPS {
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

	box := ui.Column().Key(r.nodeKey(n, "progress")).Style(s.Width(s.Fill), s.Gap(theme.Space4))
	r.applyEnter(box, n)
	box.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Show(func() bool { return lblFn() != "" }, func() {
				ui.Text(lblFn).Style(s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted), s.MinWidth(0))
			})
			ui.Show(func() bool { return !targetFn().hasFrom }, func() {
				figure.Morph(figure.MorphSpec{
					Key: r.nodeKey(n, "progress-value"), Text: func() string { return fmt.Sprintf("%d%%", progressPercent(targetFn())) },
					Size: theme.FontCaption, Ink: func(cur theme.Palette) s.Color { return cur.InkMuted },
					Font: []s.Attr{s.FontFeatures("tnum")}, Still: r.still, End: true,
				}).Style(s.NoShrink(true))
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

// renderFormula 渲染块级公式；宿主未提供公式排版时以等宽文字显示原文。
func (r *renderCtx) renderFormula(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	texFn := func() string { return formulaTeX(readNode()) }
	box := ui.Box().Key(r.nodeKey(n, "formula")).Style(s.Width(s.Fill), s.MinWidth(0))
	r.applyEnter(box, n)
	box.Children(func() {
		ui.DynamicOn(texFn, func(tex string) {
			if tex == "" {
				return
			}
			if r.opts.RenderFormula != nil {
				r.opts.RenderFormula(tex)
				return
			}
			ui.Text(tex).Style(s.Font("monospace"), s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted)).Selectable()
		})
	})
}

// formulaTeX 取出公式节点的 TeX 源码，去掉模型多写的 $ 定界符。
func formulaTeX(n *ResolvedNode) string {
	tex := dsl.PropString(n.Props, "tex", "text", "value")
	if tex == "" {
		tex = n.Text
	}
	return strings.Trim(restoreTeX(tex), "$ \n")
}

// restoreTeX 还原被字符串转义吃掉的公式命令，例如 \frac 写成 "\f"+"rac"、\theta 写成制表符加 heta。
func restoreTeX(tex string) string {
	if !strings.ContainsAny(tex, "\f\t\b\r\n") {
		return tex
	}
	var b strings.Builder
	for i := 0; i < len(tex); i++ {
		letter := i+1 < len(tex) && dsl.IsASCIIAlpha(tex[i+1])
		cmd := map[byte]string{'\f': "\\f", '\t': "\\t", '\b': "\\b", '\r': "\\r", '\n': "\\n"}[tex[i]]
		if cmd != "" && letter {
			b.WriteString(cmd)
			continue
		}
		b.WriteByte(tex[i])
	}
	return b.String()
}

// restoreInlineTeX 仅还原 $…$ 之间的公式命令，其余文字里的换行与制表符保持不变。
func restoreInlineTeX(text string) string {
	if !strings.Contains(text, "$") {
		return text
	}
	parts := strings.Split(text, "$")
	for i := 1; i < len(parts); i += 2 {
		parts[i] = restoreTeX(parts[i])
	}
	return strings.Join(parts, "$")
}

func checkValueOn(state any, hasVal bool, valStr string) bool {
	if !hasVal {
		return dsl.IsTruthy(state)
	}
	return slices.ContainsFunc(dsl.ToSlice(state), func(it any) bool { return dsl.FormatAny(it) == valStr })
}

// statFit 是一组并排数值共用的排法；width 为 0 表示不指定每格宽度。
type statFit struct{ font, width float32 }

func onlyStats(kids []*ResolvedNode) bool {
	return len(kids) > 0 && !slices.ContainsFunc(kids, func(ch *ResolvedNode) bool { return ch == nil || ch.Type != CompStat })
}

// fitStats 按容器宽度和当前的数值决定共用的排法；数值会随生成和拖动变化，因此每次重新读取。
func fitStats(kids func() []*ResolvedNode, box ui.Element, arrange func(width, ems float32, count int) statFit) func() statFit {
	size := box.Size()
	longest := float32(0) // 只增不减，拖动时字号不来回跳
	return func() statFit {
		all := kids()
		width := size.Get().Width
		if width <= 0 || !onlyStats(all) {
			return statFit{font: theme.FontDisplay}
		}
		for _, kid := range all {
			longest = max(longest, textEms(statTextOf(kid.Props).value))
		}
		return arrange(width, longest, len(all))
	}
}

// arrangeStats 给一排数值选字号和每行个数：先保证数字和单位在同一行，再尽量少占行；四个放不下时排成两排两列。
func arrangeStats(width, gap, ems float32, count int) statFit {
	per := func(n int) float32 { return (width - gap*float32(n-1)) / float32(n) }
	for n := count; n > 1; n-- {
		if count == 4 && n == 3 {
			continue
		}
		for _, font := range []float32{theme.FontDisplay, theme.FontH1} {
			if per(n) >= max(statRowWidth, ems*font) {
				return statFit{font: font, width: per(n) - 0.5}
			}
		}
	}
	return statFit{font: soloStatFont(ems, width), width: width}
}

// soloStatFont 是独占一行的数值的字号：写成一句话的数值用小一些的字。
func soloStatFont(ems, width float32) float32 {
	for _, font := range []float32{theme.FontDisplay, theme.FontH1} {
		if ems*font <= width {
			return font
		}
	}
	return theme.FontH2
}

// timeTextWidth 估算时间文字所占的宽度：数字与标点约半个汉字宽。
func timeTextWidth(text string) float32 {
	wide := float32(8)
	for _, r := range text {
		if r < 0x2E80 {
			wide += 6.6
		} else {
			wide += theme.FontCaption
		}
	}
	return wide
}
