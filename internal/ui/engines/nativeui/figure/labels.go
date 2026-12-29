// labels.go 排布图中文字：支持 F_A、x^2 这类上下标，并在候选位置中选出不出界、不重叠的一处。
package figure

import (
	"cmp"
	"math"
	"slices"
	"strings"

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

// paintLabel 绘制一段标注；backed 为真时先垫一层底色，避免压在线条上看不清。图形画到一半时名称才开始淡入。
func (c *canvas) paintLabel(lay labelLayout, x, y float32, col s.Color, backed bool) {
	show := max(0, 1-2*c.rest)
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

func (c *canvas) queueLabel(lay labelLayout, col s.Color, spots [][2]float32) {
	if len(lay.runs) > 0 && len(spots) > 0 {
		c.labels = append(c.labels, queuedLabel{lay: lay, col: col, spots: spots})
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
	for _, tick := range []bool{false, true} {
		for _, l := range c.labels {
			if l.tick == tick {
				c.placeLabel(l, ticks)
			}
		}
	}
	c.labels = nil
}

func (c *canvas) placeLabel(l queuedLabel, ticks []ui.Rect) {
	best, bestCost := ui.Rect{}, float32(math.MaxFloat32)
	for rank, spot := range l.spots {
		r := ui.Rect{X: spot[0], Y: spot[1], W: l.lay.w, H: l.lay.h}
		if !l.tick {
			r = c.clampLabel(r)
		}
		cost := float32(rank) + (absf(r.X-spot[0])+absf(r.Y-spot[1]))*0.5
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
		if cost < bestCost {
			best, bestCost = r, cost
		}
	}
	if l.tick && slices.ContainsFunc(c.taken, func(t ui.Rect) bool { return overlapArea(best, t) > 4 }) {
		return
	}
	c.taken = append(c.taken, best)
	if l.owner > 0 {
		// 后来的图形会让先放好的名称换位置，生成过程中要滑过去而不是跳过去。
		dx, dy := float64(best.X-c.clip.X), float64(best.Y-c.clip.Y)
		best.X = c.clip.X + float32(c.flow.Steer("label-x", l.owner, dx, dx))
		best.Y = c.clip.Y + float32(c.flow.Steer("label-y", l.owner, dy, dy))
	}
	c.rest = l.rest
	c.paintLabel(l.lay, best.X, best.Y, l.col, true)
	c.rest = 0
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
		c.queueLabel(lay, c.ink(sh.Color, 4.5), spots)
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
	c.queueLabel(lay, c.ink(sh.Color, 4.5), spots)
}
