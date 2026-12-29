// sequence.go 把几方来回收发消息的过程画成时序图：各方并排在上，消息按先后逐行往下。
package figure

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	seqColumnMax = float32(270) // 相邻两方的最大间距，双方对话不会被拉得太开
	seqBoxMax    = float32(150)
	seqTextMin   = float32(132) // 间距很窄时消息文字至少有这么宽
	seqRowGap    = float32(16)
	seqTextGap   = float32(5)
	seqBadge     = float32(8.5) // 序号圆点的半径
	seqSelf      = float32(26)  // 自己发给自己时折返的宽度
	seqStepMark  = "#"
	seqBlockMark = "@"
)

// repeats 返回有多少条连线是同两方之间再次往来。
func (d Diagram) repeats() int {
	pairs := map[[2]int]bool{}
	for _, l := range d.Links {
		pairs[[2]int{min(l.From, l.To), max(l.From, l.To)}] = true
	}
	return len(d.Links) - len(pairs)
}

// answered 报告各方之间是否真有来有回；一路往前的流程和架构写成 sequence 时，仍按流程图、架构图画更清楚。
func (d Diagram) answered() bool { return d.repeats()*4 >= len(d.Links) }

// exchange 报告没写 sequence 的图是否其实是几方来回收发消息：同两方之间反复往来，且按步骤编号。
func (d Diagram) exchange() bool {
	numbered := 0
	for _, l := range d.Links {
		if _, ok := trimStep(l.Label); ok {
			numbered++
		}
	}
	return d.repeats() >= 2 && len(d.Blocks) >= 2 && len(d.Blocks) <= 6 && len(d.groups()) == 0 && (d.Steps || numbered*2 > len(d.Links))
}

// trimStep 去掉消息开头自带的序号（「1. 」「②」「步骤3：」），程序会统一编号。
func trimStep(label string) (string, bool) {
	text := strings.TrimSpace(label)
	for _, lead := range []string{"步骤", "第", "Step ", "step "} {
		text = strings.TrimPrefix(text, lead)
	}
	runes := []rune(text)
	if len(runes) > 1 && runes[0] >= '①' && runes[0] <= '⑳' {
		return strings.TrimSpace(string(runes[1:])), true
	}
	n := 0
	for n < len(runes) && unicode.IsDigit(runes[n]) {
		n++
	}
	if n == 0 || n > 2 || n >= len(runes) || !strings.ContainsRune(".、:：)）步次", runes[n]) {
		return strings.TrimSpace(label), false
	}
	rest := strings.TrimLeft(string(runes[n+1:]), ".、:：)） ")
	// 「3.5 倍」是小数，「2. 302 重定向」是序号，差别在点号后有没有空格。
	if rest == "" || unicode.IsDigit([]rune(rest)[0]) && runes[n+1] != ' ' {
		return strings.TrimSpace(label), false
	}
	return rest, true
}

type seqRow struct {
	lay          *ui.TextLayout
	textX, textY float32
	from, to, y  float32
	top, bottom  float32
}

type seqPlan struct {
	w, h, left float32
	boxes      []ui.Rect
	texts      []*ui.TextLayout
	rows       []seqRow
}

// sequence 持有一张时序图挂载期间的排版与动画，仅在主线程访问。
type sequence struct {
	chart
	plan *ui.Memo[*seqPlan]
}

func (c *chart) mountSequence(width func() float32) {
	q := &sequence{chart: *c}
	for i := range q.d.Links {
		q.d.Links[i].Label, _ = trimStep(q.d.Links[i].Label)
	}
	q.plan = ui.NewMemo(func() *seqPlan { return q.layout(width()) })
	q.walk = ui.NewAnimated(1, ui.Animation{Duration: walkDuration, Ease: ui.EaseInOut})
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		q.mountCanvas()
		// 消息还在一条条增加时，说明与按钮先不出现，免得一路往下挪。
		if q.flow != nil && ui.Untrack(q.spec.Unfinished) || !q.d.Steps && !q.noted() {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space12), ui.LiveOpacity(q.rise)).Children(func() {
			q.mountNote(width)
			if q.d.Steps {
				q.mountWalk()
			}
		})
	})
}

func (q *sequence) layout(width float32) *seqPlan {
	n := len(q.d.Blocks)
	f := &seqPlan{w: width}
	if width <= 0 || n < 2 {
		return f
	}
	boxMax := min(seqBoxMax, width/float32(n)-10)
	tall := float32(0)
	for _, b := range q.d.Blocks {
		inner := max(24, boxMax-2*blockPadX)
		lay := q.shape(b.Label, blockTextStyle(), 0)
		if lay.Width > inner {
			lay = q.evenly(b.Label, blockTextStyle(), inner)
		}
		f.texts = append(f.texts, lay)
		f.boxes = append(f.boxes, ui.Rect{W: max(blockMinWidth, lay.Width+2*blockPadX), H: lay.Height + 2*blockPadY})
		tall = max(tall, lay.Height+2*blockPadY)
	}
	first, last := f.boxes[0].W/2, f.boxes[n-1].W/2
	step := min(seqColumnMax, (width-first-last)/float32(n-1))
	f.left = (width - first - last - step*float32(n-1)) / 2
	center := func(i int) float32 { return f.left + first + step*float32(i) }
	for i := range f.boxes {
		f.boxes[i].X, f.boxes[i].H = center(i)-f.boxes[i].W/2, tall
	}
	y := tall + seqRowGap
	for _, l := range q.d.Links {
		a, b := center(l.From), center(l.To)
		room := max(absf(b-a)-2*seqBadge-16, min(seqTextMin, width*0.45))
		lay := q.shape(l.Label, linkTextStyle(), 0)
		if lay.Width > room {
			lay = q.evenly(l.Label, linkTextStyle(), room)
		}
		row := seqRow{lay: lay, from: a, to: b, top: y - seqRowGap/2}
		mid := (a + b) / 2
		if l.From == l.To {
			mid = a + seqSelf + 8 + lay.Width/2
			if mid+lay.Width/2 > width {
				mid = a - seqSelf - 8 - lay.Width/2
			}
		}
		row.textX = max(0, min(width-lay.Width, mid-lay.Width/2))
		row.textY = y
		row.y = y + lay.Height + seqTextGap
		if row.textX < a+seqBadge && row.textX+lay.Width > a-seqBadge {
			// 窄栏里文字会伸到序号上方，线再往下让开一个序号的高度。
			row.y += seqBadge - seqTextGap + 2
		}
		if l.From == l.To {
			row.y = y + max(lay.Height, 20)
		}
		y = row.y + seqRowGap
		row.bottom = y - seqRowGap/2
		f.rows = append(f.rows, row)
	}
	f.h = y
	return f
}

// step 返回正在看的消息下标，没有时为 -1。
func (q *sequence) step() int {
	if text, ok := strings.CutPrefix(q.spec.Spot(), seqStepMark); ok {
		if i, err := strconv.Atoi(text); err == nil && i >= 0 && i < len(q.d.Links) {
			return i
		}
	}
	return -1
}

func (q *sequence) party() int {
	if id, ok := strings.CutPrefix(q.spec.Spot(), seqBlockMark); ok {
		return q.d.Find(id)
	}
	return -1
}

func (q *sequence) goTo(step int) {
	if step < 0 || step >= len(q.d.Links) {
		q.setSpot("")
		return
	}
	if !ui.Untrack(theme.ReducedOf(q.pal)) {
		q.walk.Jump(0)
		q.walk.Animate(1, ui.Animation{Duration: walkDuration, Ease: ui.EaseInOut})
	}
	q.setSpot(seqStepMark + strconv.Itoa(step))
}

func (q *sequence) mountCanvas() {
	q.el = ui.Box().Key(q.spec.Key+"-canvas").Style(s.Width(s.Fill), s.Height(func() float32 { return q.tall(q.plan.Get().h) })).Role(ui.RoleGroup)
	if q.spec.Label != nil {
		q.el.Label(q.spec.Label)
	}
	theme.RepaintOn(q.el, q.pal)
	first := true
	ui.Watch(func() string { return q.spec.Spot() + strconv.FormatFloat(float64(q.walk.Get()), 'f', 3, 32) }, func(string, string) {
		if first {
			first = false
			return
		}
		q.el.Repaint()
	})
	q.el.Draw(func(p *ui.Painter, r ui.Rect) {
		*q.shown = r.H
		q.flow.Paint(p, func() {
			p.Transform(ui.Translation(r.X, r.Y), func() { q.paint(p, q.pal.Peek(), q.plan.Peek()) })
		})
	})
	area := func(key string, label func() string, box func(f *seqPlan) ui.Rect, click func()) {
		read := func() ui.Rect { return box(q.plan.Get()) }
		q.spec.Press(PressArea{
			Key: q.spec.Key + key, Label: label, Radius: blockRadius,
			Disabled: func() bool { return !q.interactive() }, OnClick: click, OnHover: func(bool) {},
			Style: []s.Attr{
				s.Position(s.Absolute),
				s.Left(func() float32 { return read().X }), s.Top(func() float32 { return read().Y }),
				s.Width(func() float32 { return read().W }), s.Height(func() float32 { return read().H }),
			},
		})
	}
	q.el.Children(func() {
		for i, b := range q.d.Blocks {
			if b.Note == "" {
				continue
			}
			area("-node-"+b.ID, func() string { return b.Label }, func(f *seqPlan) ui.Rect {
				if i >= len(f.boxes) {
					return ui.Rect{}
				}
				return f.boxes[i]
			}, func() {
				if ui.Untrack(q.party) == i {
					q.setSpot("")
					return
				}
				q.setSpot(seqBlockMark + b.ID)
			})
		}
		for i, l := range q.d.Links {
			area("-step-"+strconv.Itoa(i), func() string { return l.Label }, func(f *seqPlan) ui.Rect {
				if i >= len(f.rows) {
					return ui.Rect{}
				}
				row := f.rows[i]
				left := min(row.from, row.to, row.textX) - seqBadge
				right := max(row.from, row.to, row.textX+row.lay.Width) + seqBadge
				return ui.Rect{X: left, Y: row.top, W: right - left, H: row.bottom - row.top}
			}, func() {
				if ui.Untrack(q.step) == i {
					q.setSpot("")
					return
				}
				q.goTo(i)
			})
		}
	})
}

func (q *sequence) paint(p *ui.Painter, pal theme.Palette, f *seqPlan) {
	if len(f.rows) != len(q.d.Links) || len(f.boxes) == 0 {
		return
	}
	step, party := ui.Untrack(q.step), ui.Untrack(q.party)
	line := pal.Shell.Mix(pal.Ink, theme.Lerp(0.42, 0.5, pal.DarkMix))
	accent := ReadableOn(pal.Accent, pal.Shell, 3)
	bottom := float32(q.flow.Steer("\x00life", 0, float64(f.h), float64(f.h)))
	for i, r := range q.glide(q.d.Blocks, &fitted{plan: plan{boxes: f.boxes}, scale: 1}) {
		show := q.flow.Grown(q.d.Blocks[i].ID, 0, 0)
		x := r.X + r.W/2
		life := (&ui.Path{}).MoveTo(x, r.Y+r.H).LineTo(x, bottom)
		life.Dash(0, 3, 4)
		if down := q.flow.Grown("\x00life", 0, flowMove/2); down < 1 {
			life.Trim(0, down)
		}
		p.StrokePath(life, 1, pal.Line)
		busy := i == party || step >= 0 && (q.d.Links[step].From == i || q.d.Links[step].To == i)
		fill := pal.Shell.Mix(pal.Ink, theme.Lerp(0.0, 0.07, pal.DarkMix))
		edge, width := pal.Shell.Mix(pal.Ink, theme.Lerp(0.22, 0.28, pal.DarkMix)), float32(1)
		if busy {
			fill, edge, width = fill.Mix(accent, 0.1), accent, 1.4
		}
		paintBlockShape(p, shapeBox, r, faded(pal.Shell, fill, show), faded(pal.Shell, edge, show), width)
		text := f.texts[i]
		p.Text(text, r.X+(r.W-text.Width)/2, r.Y+(r.H-text.Height)/2, faded(pal.Shell, pal.Ink, show))
	}
	pen := &canvas{p: p, pal: pal}
	for i, row := range f.rows {
		l, show := q.d.Links[i], q.flow.Grown("\x00link", i, flowMove)
		if show <= 0 {
			continue
		}
		col, ink, part := line, pal.InkMuted, show
		related := party < 0 || l.From == party || l.To == party
		switch {
		case i == step:
			col, ink, part = accent, pal.Ink, q.walk.Peek()
		case step >= 0 && i > step, !related:
			col, ink = pal.Shell.Mix(line, 0.45), pal.Shell.Mix(pal.InkMuted, 0.5)
		}
		q.paintMessage(pen, row, l, col, part, i == step)
		// 文字可能横跨别人的竖线，先垫底色。
		p.Fill(ui.Rect{X: row.textX - 3, Y: row.textY - 1, W: row.lay.Width + 6, H: row.lay.Height + 2}, pal.Shell.Alpha(show), 3)
		p.Text(row.lay, row.textX, row.textY, faded(pal.Shell, ink, show))
		q.paintBadge(p, pal, row, i, faded(pal.Shell, col, show), i == step)
	}
}

func (q *sequence) paintMessage(pen *canvas, row seqRow, l Link, col s.Color, part float32, hot bool) {
	width := linkWidth
	if hot {
		width += 0.5
	}
	path := &ui.Path{}
	tipX, dir := row.to, float32(1)
	if l.From == l.To {
		side := seqSelf
		if row.textX < row.from {
			side = -seqSelf
		}
		top := row.y - 14
		path.MoveTo(row.from, top).LineTo(row.from+side, top).LineTo(row.from+side, row.y).LineTo(row.from+side*0.3, row.y).Join(ui.RoundJoin)
		dir = -side / seqSelf
	} else {
		if row.to < row.from {
			dir = -1
		}
		path.MoveTo(row.from+dir*seqBadge, row.y).LineTo(row.to-dir*linkHead*0.8, row.y)
	}
	path.Cap(ui.RoundCap)
	if l.Dash {
		path.Dash(0, 5, 4)
	}
	if part < 1 {
		if part > 0 {
			pen.p.StrokePath(path.Trim(0, part), width, col)
		}
		return
	}
	pen.p.StrokePath(path, width, col)
	pen.fillTriangle(tipX, row.y, dir, 0, linkHead+width, (linkHead+width)*0.86, col)
}

// paintBadge 在发出方的竖线上写序号。
func (q *sequence) paintBadge(p *ui.Painter, pal theme.Palette, row seqRow, i int, col s.Color, hot bool) {
	y := row.y
	if row.from == row.to {
		y -= 14
	}
	r := ui.Rect{X: row.from - seqBadge, Y: y - seqBadge, W: 2 * seqBadge, H: 2 * seqBadge}
	fill, ink := pal.Shell, col
	if hot {
		fill, ink = col, pal.Shell
	}
	p.Fill(r, fill, seqBadge)
	p.Border(r, col, 1.2, seqBadge)
	lay := p.ShapeText(strconv.Itoa(i+1), s.Of(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum")), 0)
	p.Text(lay, row.from-lay.Width/2, y-lay.Height/2, ink)
}

// noted 报告有没有哪一方或哪条消息带说明。
func (q *sequence) noted() bool {
	return slices.ContainsFunc(q.d.Blocks, func(b Block) bool { return b.Note != "" }) ||
		slices.ContainsFunc(q.d.Links, func(l Link) bool { return l.Note != "" })
}

// mountNote 在图下方写出选中一方或当前消息的说明，按最长的一条留高度。
func (q *sequence) mountNote(width func() float32) {
	if !q.noted() {
		return
	}
	texts := make([]string, 0, len(q.d.Blocks)+len(q.d.Links))
	for _, b := range q.d.Blocks {
		texts = append(texts, b.Note)
	}
	for _, l := range q.d.Links {
		texts = append(texts, l.Note)
	}
	noteStyle := s.Of(s.FontSize(theme.FontBody), s.LineHeight(1.6))
	reserve := ui.NewMemo(func() float32 {
		tall := float32(0)
		for _, t := range texts {
			if w := width(); w > 0 && t != "" {
				tall = max(tall, q.shape(t, noteStyle, w).Height)
			}
		}
		return min(noteMaxHeight, tall+theme.Space24)
	})
	ui.Column().Key(q.spec.Key+"-note").Style(s.Width(s.Fill), s.MinHeight(reserve.Get), s.Gap(theme.Space4)).Children(func() {
		ui.DynamicOn(q.spec.Spot, func(string) {
			title, note := "", q.spec.Labels.Hint
			if i := ui.Untrack(q.step); i >= 0 {
				title, note = strconv.Itoa(i+1)+". "+q.d.Links[i].Label, q.d.Links[i].Note
				if to := q.d.Blocks[q.d.Links[i].To]; note == "" {
					note = to.Note
				}
			} else if i := ui.Untrack(q.party); i >= 0 {
				title, note = q.d.Blocks[i].Label, q.d.Blocks[i].Note
			}
			if title == "" {
				ui.Text(note).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.6), s.TextColor(s.Palette.TextMuted))
				return
			}
			ui.Text(title).Style(s.FontSize(theme.FontTitle), s.LineHeight(1.4), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text), s.MinWidth(0))
			if note != "" {
				ui.Text(note).Style(noteStyle, s.TextColor(s.Palette.Text), s.MinWidth(0)).Selectable()
			}
		})
	})
}

func (q *sequence) mountWalk() {
	locked := func() bool { return !q.interactive() }
	ui.Row().Key(q.spec.Key+"-steps").Style(s.Width(s.Fill), s.MinHeight(theme.HeightLG), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
		action.IconButton(action.IconSpec{
			Key: q.spec.Key + "-back", Icon: icons.ArrowLeft, Label: func() string { return q.spec.Labels.Back },
			Size: theme.HeightMD, IconSize: 14, Tone: action.IconToneSubtle, StaticIcon: true,
			Disabled: func() bool { return locked() || q.step() < 0 },
			OnClick:  func() { q.goTo(ui.Untrack(q.step) - 1) },
		})
		ui.DynamicOn(func() bool { return q.step() == len(q.d.Links)-1 }, func(done bool) {
			if done {
				q.stepButton("-restart", q.spec.Labels.Restart, func() { q.setSpot("") })
				return
			}
			q.stepButton("-next", q.spec.Labels.Next, func() { q.goTo(ui.Untrack(q.step) + 1) })
		})
		ui.Text(func() string {
			if i := q.step(); i >= 0 {
				return strconv.Itoa(i+1) + " / " + strconv.Itoa(len(q.d.Links))
			}
			return ""
		}).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted))
	})
}
