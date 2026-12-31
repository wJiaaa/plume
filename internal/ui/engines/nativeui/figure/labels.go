// labels.go 排布图中文字：支持 F_A、x^2 这类上下标，并在候选位置中选出不出界、不重叠的一处。
package figure

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type labelRun struct {
	lay  *ui.TextLayout
	x, y float32
}

type labelLayout struct {
	runs []labelRun
	w, h float32
}

const (
	scriptScale = float32(0.74)
	labelInset  = float32(2)
	labelGap    = float32(8) // 并排物体名称之间的最小间距
)

type labelPart struct {
	text   string
	script int // 0 正文，-1 下标，1 上标
}

// splitScripts 把 F_{AB}、x^2 拆成正文与上下标片段；单独的下划线或脱字符按原文保留。
func splitScripts(text string) []labelPart {
	var parts []labelPart
	var plain strings.Builder
	runes := []rune(text)
	flush := func() {
		if plain.Len() > 0 {
			parts = append(parts, labelPart{text: plain.String()})
			plain.Reset()
		}
	}
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if (r != '_' && r != '^') || i == 0 || i+1 >= len(runes) || runes[i+1] == ' ' {
			plain.WriteRune(r)
			continue
		}
		script := -1
		if r == '^' {
			script = 1
		}
		end := i + 2
		body := string(runes[i+1 : end])
		if runes[i+1] == '{' {
			end = i + 2
			for end < len(runes) && runes[end] != '}' {
				end++
			}
			body = string(runes[i+2 : end])
			end = min(len(runes), end+1)
		}
		flush()
		parts = append(parts, labelPart{text: body, script: script})
		i = end - 1
	}
	flush()
	return parts
}

func (c *canvas) layoutLabel(text string, size float32, weight s.Weight) labelLayout {
	var out labelLayout
	parts := splitScripts(text)
	for _, part := range parts {
		fs := size
		if part.script != 0 {
			fs = size * scriptScale
		}
		lay := c.p.ShapeText(part.text, s.Of(s.FontSize(fs), s.FontWeight(weight), s.FontFeatures("tnum")), 0)
		out.runs = append(out.runs, labelRun{lay: lay, x: out.w})
		out.w += lay.Width
		if part.script == 0 {
			out.h = max(out.h, lay.Height)
		}
	}
	for i, part := range parts {
		switch part.script {
		case -1:
			out.runs[i].y = out.h - out.runs[i].lay.Height + size*0.16
		case 1:
			out.runs[i].y = -size * 0.16
		}
	}
	return out
}

// paintLabel 绘制一段标注；show 为显示程度，backed 为真时先垫一层底色，避免压在线条上看不清。
func (c *canvas) paintLabel(lay labelLayout, x, y float32, col s.Color, show float32, backed bool) {
	if show <= 0 {
		return
	}
	col = col.Alpha(show)
	if backed {
		r := ui.Rect{X: x - labelInset, Y: y, W: lay.w + 2*labelInset, H: lay.h}
		c.p.Fill(r, c.pal.Shell.Alpha(0.82*show), 3)
	}
	for _, run := range lay.runs {
		c.p.Text(run.lay, x+run.x, y+run.y, col)
	}
}

func (c *canvas) queueLabel(lay labelLayout, col s.Color, anchor [2]float32, spots [][2]float32) {
	if len(lay.runs) > 0 && len(spots) > 0 {
		c.labels = append(c.labels, queuedLabel{lay: lay, col: col, anchor: anchor, spots: spots})
	}
}

// spreadBodyLabels 把同一高度上挨得太近的物体名称向两侧等量推开，保持它们仍在各自物体上方。
func (c *canvas) spreadBodyLabels() {
	var row []*queuedLabel
	for i := range c.labels {
		if c.labels[i].body {
			row = append(row, &c.labels[i])
		}
	}
	slices.SortStableFunc(row, func(a, b *queuedLabel) int { return cmp.Compare(a.spots[0][0], b.spots[0][0]) })
	for range row {
		for i, left := range row {
			for _, right := range row[i+1:] {
				pushApart(left, right)
			}
		}
	}
}

func pushApart(left, right *queuedLabel) {
	a, b := &left.spots[0], &right.spots[0]
	if absf(a[1]-b[1]) >= max(left.lay.h, right.lay.h) {
		return
	}
	if push := (a[0] + left.lay.w + labelGap - b[0]) / 2; push > 0 {
		a[0] -= push
		b[0] += push
	}
}

// flushLabels 在全部图形画完后统一放置标注：每个标注取与已放文字、物体重叠最少的候选位置；
// 坐标刻度最后放，位置被别的文字占了就不写。
func (c *canvas) flushLabels() {
	c.spreadBodyLabels()
	var ticks []ui.Rect
	for _, l := range c.labels {
		if l.tick {
			ticks = append(ticks, ui.Rect{X: l.spots[0][0], Y: l.spots[0][1], W: l.lay.w, H: l.lay.h})
		}
	}
	at, show := make([]ui.Rect, len(c.labels)), make([]float32, len(c.labels))
	for _, tick := range []bool{false, true} {
		for i, l := range c.labels {
			if l.tick == tick {
				at[i], show[i] = c.placeLabel(l, ticks)
			}
		}
	}
	for _, tick := range []bool{true, false} { // 刻度画在下面，淡出途中不会盖住经过它的名称
		for i, l := range c.labels {
			if l.tick == tick {
				c.paintLabel(l.lay, at[i].X, at[i].Y, l.col, show[i]*max(0, 1-2*l.rest), true) // 图形画到一半时名称才开始淡入
			}
		}
	}
	c.labels = nil
}

// placeLabel 为一个标注选定位置，返回此刻画在哪里、显示多少。
func (c *canvas) placeLabel(l queuedLabel, ticks []ui.Rect) (ui.Rect, float32) {
	pick, least := 0, float32(math.MaxFloat32)
	for i := range l.spots {
		if cost := c.spotCost(l, i, ticks); cost < least {
			pick, least = i, cost
		}
	}
	stay := c.seats.stay(l)
	if stay >= 0 && (l.tick && c.seats.steady || c.spotCost(l, stay, ticks) <= least+stayMargin) {
		pick = stay
	}
	at, show := c.spotRect(l, pick), float32(1)
	if l.tick && (slices.ContainsFunc(c.taken, func(t ui.Rect) bool { return overlapArea(at, t) > 4 }) ||
		slices.ContainsFunc(c.obstacles, func(o obstacle) bool { return o.dot && overlapArea(at, o.rect) > 4 })) {
		show = 0
	} else {
		c.taken = append(c.taken, at)
	}
	if l.owner > 0 && c.flow.arriving() {
		// 后来的图形会让先放好的名称换位置，生成过程中要滑过去而不是跳过去。
		dx, dy := float64(at.X-c.clip.X), float64(at.Y-c.clip.Y)
		c.seats.sit(l, pick, [2]float32{}, show, true)
		at.X = c.clip.X + float32(c.flow.Steer(labelX, l.owner, dx, dx))
		at.Y = c.clip.Y + float32(c.flow.Steer(labelY, l.owner, dy, dy))
		return at, show
	}
	var from [2]float32
	if stay >= 0 {
		old := c.spotRect(l, stay)
		from = [2]float32{old.X - at.X, old.Y - at.Y}
	}
	off, show := c.seats.sit(l, pick, from, show, c.reduced)
	at.X, at.Y = at.X+off[0], at.Y+off[1]
	return at, show
}

// spotRect 是标注放在第 i 个候选位置时占的区域。
func (c *canvas) spotRect(l queuedLabel, i int) ui.Rect {
	r := ui.Rect{X: l.spots[i][0], Y: l.spots[i][1], W: l.lay.w, H: l.lay.h}
	if l.tick {
		return r
	}
	return c.clampLabel(r)
}

// spotCost 评估第 i 个候选位置有多挤：越靠后越不理想，压住文字、物体和线条都要加价。
func (c *canvas) spotCost(l queuedLabel, i int, ticks []ui.Rect) float32 {
	r := c.spotRect(l, i)
	cost := float32(i) + (absf(r.X-l.spots[i][0])+absf(r.Y-l.spots[i][1]))*0.5
	for _, t := range c.taken {
		cost += overlapArea(r, t) * 4
	}
	for _, o := range c.obstacles {
		if !l.free || !o.hollow {
			cost += overlapArea(r, o.rect)
		}
	}
	for _, pt := range c.traces {
		if pt[0] >= r.X-2 && pt[0] <= r.X+r.W+2 && pt[1] >= r.Y && pt[1] <= r.Y+r.H {
			cost += 12
		}
	}
	if !l.tick {
		for _, t := range ticks {
			cost += overlapArea(r, t) * 0.4
		}
	}
	return cost
}

const stayMargin = float32(300) // 别处要比原位空出这么多才换过去；再低就会在两处之间来回换

// seats 记住各标注停在哪里。拖动和播放时图形每帧都在动，标注要贴着自己的图形走：原来的位置还过得去就不换；非换不可时，挪一点就滑过去，挪得远就在新位置淡入。
// 空指针表示不记，每次都取最空的位置。
type seats struct {
	held   map[string]*seat
	last   time.Time
	turn   int
	steady bool // 图形正在连着变化：刻度留在原位，不给经过的线条让来让去
	moving bool
}

type seat struct {
	off  [2]float32 // 所选候选位置相对图形的偏移
	x, y spring     // 画出的位置离所选位置还有多远
	show spring
	turn int
}

// begin 开始新的一帧：推进还没滑到位的标注，忘掉上一帧没出现的。
func (m *seats) begin(now time.Time) {
	dt := min(0.05, max(0, now.Sub(m.last).Seconds()))
	m.last, m.moving = now, false
	for key, at := range m.held {
		if at.turn < m.turn {
			delete(m.held, key)
			continue
		}
		for _, v := range []*spring{&at.x, &at.y, &at.show} {
			v.step(dt)
		}
	}
	m.turn++
}

// stay 返回与上一帧所停位置对应的候选序号：候选的先后次序会随图形转动而变，因此按离图形的偏移认；没有记录时为 -1。
func (m *seats) stay(l queuedLabel) int {
	if m == nil || m.held[l.key] == nil {
		return -1
	}
	was, best, gap := m.held[l.key].off, -1, float32(math.MaxFloat32)
	for i, spot := range l.spots {
		if d := distance(was, [2]float32{spot[0] - l.anchor[0], spot[1] - l.anchor[1]}); d < gap {
			best, gap = i, d
		}
	}
	return best
}

// sit 记下标注停在第 i 个候选位置，返回此刻画出的位置离它多远、显示多少；from 是原位置离它多远，atOnce 为真时直接到位。
func (m *seats) sit(l queuedLabel, i int, from [2]float32, show float32, atOnce bool) ([2]float32, float32) {
	if m == nil || l.key == "" {
		return [2]float32{}, show
	}
	at := m.held[l.key]
	if at == nil || atOnce {
		at = &seat{show: resting(float64(show))}
		m.held[l.key] = at
	}
	at.off, at.turn = [2]float32{l.spots[i][0] - l.anchor[0], l.spots[i][1] - l.anchor[1]}, m.turn
	if distance(from, [2]float32{}) > l.lay.h { // 换到远处时在新位置淡入，滑过去会从别的名称上经过
		at.x, at.y, at.show, from = spring{}, spring{}, spring{}, [2]float32{}
	}
	at.x.at, at.y.at, at.show.to = at.x.at+float64(from[0]), at.y.at+float64(from[1]), float64(show)
	if math.Abs(at.x.at)+math.Abs(at.y.at) < 0.2 && math.Abs(at.show.at-at.show.to) < 0.01 {
		at.x, at.y, at.show = spring{}, spring{}, resting(at.show.to)
	} else {
		m.moving = true
	}
	return [2]float32{float32(at.x.at), float32(at.y.at)}, float32(max(0, min(1, at.show.at)))
}

func (c *canvas) clampLabel(r ui.Rect) ui.Rect {
	r.X = max(c.area.X+labelInset, min(c.area.X+c.area.W-r.W-labelInset, r.X))
	r.Y = max(c.area.Y, min(c.area.Y+c.area.H-r.H, r.Y))
	return r
}

func overlapArea(a, b ui.Rect) float32 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

// freeSpots 给单独写的文字备选位置：先用原位；压住点、线或别的文字时，依次试上下左右和更远一档。
func freeSpots(x, y float32, lay labelLayout) [][2]float32 {
	left, top := x-lay.w/2, y-lay.h/2
	dx, dy := lay.w/2+10, lay.h/2+10
	return [][2]float32{
		{left, top}, {left, top - dy}, {left + dx, top - dy}, {left - dx, top - dy}, {left, top + dy},
		{left + dx, top}, {left - dx, top}, {left + dx, top + dy}, {left - dx, top + dy}, {left, top - 2*dy}, {left, top + 2*dy},
	}
}

// labelCurve 把名称放在曲线平缓处的外侧（峰顶上方、谷底下方），陡峭处容易和曲线、坐标轴挤在一起。
func (c *canvas) labelCurve(sh Shape, dom Range, _ s.Color) {
	type spot struct {
		x, y, steep float32
		below       bool
	}
	lay := c.layoutLabel(sh.Label, labelSize, s.Medium)
	step := dom.span() / 80
	var found []spot
	for i := 75; i >= 5; i -= 5 {
		x := dom.Min + step*float64(i)
		prev, at, next := Vec{x - step, sh.Fn(x - step)}, Vec{x, sh.Fn(x)}, Vec{x + step, sh.Fn(x + step)}
		if !prev.finite() || !at.finite() || !next.finite() || at.Y > c.m.y.Max || at.Y < c.m.y.Min {
			continue
		}
		px, py := c.m.At(at)
		found = append(found, spot{x: px, y: py, below: prev.Y+next.Y > 2*at.Y,
			steep: absf(c.m.lenY(next.Y-prev.Y)) / max(1, c.m.lenX(2*step))})
	}
	slices.SortStableFunc(found, func(a, b spot) int {
		return cmp.Compare(math.Round(float64(a.steep*4)), math.Round(float64(b.steep*4)))
	})
	var spots [][2]float32
	for _, f := range found {
		over, under := [2]float32{f.x - lay.w/2, f.y - lay.h - 8}, [2]float32{f.x - lay.w/2, f.y + 8}
		if f.below {
			over, under = under, over
		}
		spots = append(spots, over, under)
	}
	if len(spots) > 0 {
		c.queueLabel(lay, c.ink(sh.Color, 4.5), [2]float32{}, spots)
	}
}

// labelSegment 把名称放在线段或箭头中点的法线两侧，避开线条本身。
func (c *canvas) labelSegment(sh Shape) {
	a, b := sh.Points[0], sh.Points[len(sh.Points)-1]
	if !a.finite() || !b.finite() {
		return
	}
	x0, y0 := c.m.At(a)
	x1, y1 := c.m.At(b)
	lay := c.layoutLabel(sh.Label, labelSize, s.Medium)
	dx, dy := x1-x0, y1-y0
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length < 0.5 {
		return
	}
	// 横向线条优先标在上方，接近竖直的线条优先标在右侧。
	nx, ny := -dy/length, dx/length
	if (absf(ny) >= 0.3 && ny > 0) || (absf(ny) < 0.3 && nx < 0) {
		nx, ny = -nx, -ny
	}
	reach := func(side float32) float32 {
		return 7 + (absf(nx*side)*lay.w+absf(ny*side)*lay.h)/2
	}
	up, down := reach(1), reach(-1)
	tipX, tipY := x1+dx/length*(8+lay.w/2), y1+dy/length*(8+lay.h/2)
	var spots [][2]float32
	for i, along := range []float32{0.5, 0.72, 0.28} { // 中点两侧都压住别的文字时，沿线往两头挪
		mx, my := x0+dx*along, y0+dy*along
		spots = append(spots,
			[2]float32{mx + nx*up - lay.w/2, my + ny*up - lay.h/2},
			[2]float32{mx - nx*down - lay.w/2, my - ny*down - lay.h/2})
		if i == 0 {
			spots = append(spots, [2]float32{tipX - lay.w/2, tipY - lay.h/2})
		}
	}
	c.queueLabel(lay, c.ink(sh.Color, 4.5), [2]float32{(x0 + x1) / 2, (y0 + y1) / 2}, spots)
}

// drawProbe 在指针处画出竖向参考线，并标出各曲线在该处的坐标读数。
func (c *canvas) drawProbe(sc Scene, px float32) {
	if px < c.area.X || px > c.area.X+c.area.W {
		return
	}
	at := c.m.Value(px, c.area.Y).X
	c.strokeRun([]Vec{{at, c.m.y.Min}, {at, c.m.y.Max}}, 1, c.pal.InkFaint, true)
	for i, sh := range sc.Shapes {
		if sh.Kind != KindCurve || sh.Fn == nil || (sh.Domain.Set && (at < sh.Domain.Min || at > sh.Domain.Max)) {
			continue
		}
		v := Vec{at, sh.Fn(at)}
		if !v.finite() || v.Y < c.m.y.Min || v.Y > c.m.y.Max {
			continue
		}
		c.drawPoint(Shape{Kind: KindPoint, Points: []Vec{v}, Color: sh.Color, Label: "(" + readout(v.X) + ", " + readout(v.Y) + ")"}, -1)
		c.labels[len(c.labels)-1].key = "probe" + strconv.Itoa(i)
	}
	c.flushLabels()
}

func readout(v float64) string {
	text := strconv.FormatFloat(v, 'f', 2, 64)
	if text == "-0.00" {
		text = "0.00"
	}
	return minusText(text)
}
