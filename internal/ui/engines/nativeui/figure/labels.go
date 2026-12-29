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

// paintLabel 绘制一段标注；backed 为真时先垫一层底色，避免压在线条上看不清。
func (c *canvas) paintLabel(lay labelLayout, x, y float32, col s.Color, backed bool) {
	if backed {
		r := ui.Rect{X: x - labelInset, Y: y, W: lay.w + 2*labelInset, H: lay.h}
		c.p.Fill(r, c.pal.Shell.Alpha(0.82), 3)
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
	c.paintLabel(l.lay, best.X, best.Y, l.col, true)
	c.taken = append(c.taken, best)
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
