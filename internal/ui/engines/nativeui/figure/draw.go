// draw.go 把一帧画面绘制到画布：坐标轴与网格、曲线、几何图形、箭头，以及保证可读的配色和标注避让。
package figure

import (
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	labelSize     = theme.FontSmall
	tickSize      = theme.FontMicro
	canvasPad     = float32(10)
	axisArrow     = float32(6)
	defaultStroke = float32(2)
	arrowStroke   = float32(2.6)
	pointRadius   = float32(4.5)
	handleRadius  = float32(7)
)

type queuedLabel struct {
	lay    labelLayout
	col    s.Color
	spots  [][2]float32
	anchor [2]float32 // 所标图形此刻的位置，标注贴着它走
	key    string     // 前后两帧认出同一个标注；为空时不记
	body   bool       // 物体名称：与相邻物体的名称先左右让开，再参与避让
	free   bool       // 单独写的文字：可以写在方块等物体里面，不必让开它们
	tick   bool       // 坐标刻度：最后放，和别的文字撞上时不写
	owner  int        // 所属图形的序号加一；0 为坐标轴等固定文字
	rest   float32
}

// obstacle 是标注要让开的区域；hollow 为方块、球、小车等内部可以写字的物体，dot 为单独的点，刻度压住它时不写。
type obstacle struct {
	rect        ui.Rect
	hollow, dot bool
}

// canvas 保存一帧绘制所需的画笔、映射、色板与已占用的标注区域。
type canvas struct {
	p         *ui.Painter
	pal       theme.Palette
	m         Mapper
	clip      ui.Rect // 画布可见区域
	area      ui.Rect // 坐标系所在的内区
	time      float64
	playing   bool
	reduced   bool
	activeIdx int
	labels    []queuedLabel
	taken     []ui.Rect
	obstacles []obstacle
	traces    [][2]float32 // 曲线与线段经过的像素点，标注会尽量绕开
	flow      *Flow
	seats     *seats
	grown     []float32 // 各图形画出了多少
	rest      float32   // 当前图形还有多少没画出来：0 为完整，接近 1 为刚开始画
}

func (c *canvas) tint() float32 { return theme.Lerp(0.14, 0.22, c.pal.DarkMix) * (1 - c.rest) }

// ink 返回图形颜色，并在与底色对比不足 minRatio 时加深（浅色底）或提亮（深色底），保持原有色相。
func (c *canvas) ink(name string, minRatio float64) s.Color {
	// 浅灰只用于参考线；文字仍须达到正文对比度。
	if strings.EqualFold(strings.TrimSpace(name), "faint") && minRatio < 4.5 {
		minRatio = 1.6
	}
	return ReadableOn(namedColor(c.pal, name), c.pal.Shell, minRatio)
}

// ReadableOn 逐步调整颜色明暗直到与底色达到指定对比度；只改明暗不混灰，避免彩色变浑。
func ReadableOn(col, bg s.Color, minRatio float64) s.Color {
	base := col
	darken := theme.RelativeLuminance(bg) > 0.18
	for step := 1; step <= 20 && theme.ContrastRatio(col, bg) < minRatio; step++ {
		k := float32(step) / 20
		if darken {
			col = s.RGB(uint8(float32(base.R)*(1-k)), uint8(float32(base.G)*(1-k)), uint8(float32(base.B)*(1-k)))
		} else {
			col = base.Mix(s.RGB(255, 255, 255), k)
		}
	}
	return col
}

// namedColor 把模型使用的颜色名对应到图表色板，未知名称退回正文墨色。
func namedColor(pal theme.Palette, name string) s.Color {
	cols := theme.ChartColors(pal)
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "blue", "a":
		return cols[0]
	case "teal", "cyan":
		return cols[1]
	case "purple", "violet":
		return cols[2]
	case "orange", "coral", "b":
		return cols[3]
	case "sky":
		return cols[4]
	case "amber", "yellow", "gold":
		return cols[5]
	case "pink":
		return cols[6]
	case "green", "success":
		return cols[7]
	case "red", "danger":
		return pal.Danger
	case "accent", "primary":
		return pal.Accent
	case "gray", "grey", "muted":
		return pal.InkMuted
	case "faint":
		return pal.InkFaint
	}
	return pal.Ink
}

func (c *canvas) drawScene(sc Scene) {
	c.p.Clip(c.clip, 0, func() {
		if sc.Grid {
			c.drawGrid()
		}
		if sc.Axes {
			c.drawAxes(sc)
		}
		// 出场次序按书写的先后，不按下面的层次。
		c.grown = make([]float32, len(sc.Shapes))
		for i := range sc.Shapes {
			c.grown[i] = c.flow.Grown(shapeBorn, i, 0)
		}
		// 先铺填充与物体，再画线条和点，避免箭头与可拖动点被遮住。
		for _, layer := range [][]Kind{{KindPolygon, KindCircle, KindArc}, {KindBody}, {KindCurve, KindLine}, {KindArrow}, {KindPoint, KindLabel}} {
			for i, sh := range sc.Shapes {
				if slices.Contains(layer, sh.Kind) {
					c.reveal(sh, i)
				}
			}
		}
		c.flushLabels()
	})
}

// reveal 按画出的进度绘制一个图形；生成过程中新到的图形不会一下子蹦出来。
func (c *canvas) reveal(sh Shape, idx int) {
	c.rest = 1 - c.grown[idx]
	if c.rest >= 1 {
		return
	}
	first := len(c.labels)
	c.drawShape(sh, idx)
	for i := first; i < len(c.labels); i++ {
		c.labels[i].owner, c.labels[i].rest, c.labels[i].key = idx+1, c.rest, "shape"+strconv.Itoa(idx)
	}
	c.rest = 0
}

func (c *canvas) drawShape(sh Shape, idx int) {
	switch sh.Kind {
	case KindBody:
		c.drawBody(sh)
	case KindCurve:
		c.drawCurve(sh)
	case KindLine:
		c.drawLine(sh)
	case KindArrow:
		c.drawArrow(sh)
	case KindPoint:
		c.drawPoint(sh, idx)
	case KindCircle:
		c.drawCircle(sh)
	case KindArc:
		c.drawArc(sh)
	case KindPolygon:
		c.drawPolygon(sh)
	case KindLabel:
		if len(sh.Points) == 0 || !sh.Points[0].finite() {
			return
		}
		x, y := c.m.At(sh.Points[0])
		lay := c.layoutLabel(sh.Label, labelSize, theme.WeightRegular)
		c.labels = append(c.labels, queuedLabel{lay: lay, col: c.ink(sh.Color, 4.5), free: true, anchor: [2]float32{x, y}, spots: freeSpots(x, y, lay)})
	}
}

func (c *canvas) gridTicks() (xs, ys []Tick) {
	return Ticks(c.m.x, c.area.W, 56), Ticks(c.m.y, c.area.H, 36)
}

func (c *canvas) drawGrid() {
	xs, ys := c.gridTicks()
	for _, t := range xs {
		x, _ := c.m.At(Vec{t.Value, 0})
		c.p.Line(x, c.area.Y, x, c.area.Y+c.area.H, 1, c.pal.LineSoft)
	}
	for _, t := range ys {
		_, y := c.m.At(Vec{0, t.Value})
		c.p.Line(c.area.X, y, c.area.X+c.area.W, y, 1, c.pal.LineSoft)
	}
}

func (c *canvas) drawAxes(sc Scene) {
	ax, ay := c.m.At(Vec{0, 0})
	ax = max(c.area.X+1, min(c.area.X+c.area.W-1, ax))
	ay = max(c.area.Y+1, min(c.area.Y+c.area.H-1, ay))
	col := c.pal.InkFaint
	right, top := c.area.X+c.area.W, c.area.Y
	c.p.Line(c.area.X, ay, right, ay, 1.2, col)
	c.p.Line(ax, top, ax, c.area.Y+c.area.H, 1.2, col)
	c.fillTriangle(right, ay, 1, 0, axisArrow, axisArrow*0.8, col)
	c.fillTriangle(ax, top, 0, -1, axisArrow, axisArrow*0.8, col)
	c.obstacles = append(c.obstacles,
		obstacle{rect: ui.Rect{X: c.area.X, Y: ay - 1, W: c.area.W, H: 2}}, obstacle{rect: ui.Rect{X: ax - 1, Y: top, W: 2, H: c.area.H}})

	xs, ys := c.gridTicks()
	below := ay+20 < c.clip.Y+c.clip.H
	for _, t := range xs {
		x, _ := c.m.At(Vec{t.Value, 0})
		if math.Abs(float64(x-ax)) < 6 || x > right-14 {
			continue
		}
		c.p.Line(x, ay-3, x, ay+3, 1.2, col)
		lay := c.layoutLabel(t.Text, tickSize, theme.WeightRegular)
		y := ay + 5
		if !below {
			y = ay - 5 - lay.h
		}
		c.labels = append(c.labels, queuedLabel{lay: lay, col: c.pal.InkMuted, tick: true, key: "x" + t.Text, spots: tickSpots(x, y, lay.w)})
	}
	leftRoom := ax-28 > c.clip.X
	for _, t := range ys {
		_, y := c.m.At(Vec{0, t.Value})
		if math.Abs(float64(y-ay)) < 6 || y < top+12 {
			continue
		}
		c.p.Line(ax-3, y, ax+3, y, 1.2, col)
		lay := c.layoutLabel(t.Text, tickSize, theme.WeightRegular)
		near, far := ax+6, ax-6-lay.w
		if leftRoom {
			near, far = far, near
		}
		c.labels = append(c.labels, queuedLabel{lay: lay, col: c.pal.InkMuted, tick: true, key: "y" + t.Text, spots: [][2]float32{
			{near, y - lay.h/2}, {near, y - lay.h - 1}, {near, y + 1}, {far, y - lay.h/2},
		}})
	}
	if sc.XLabel != "" {
		lay := c.layoutLabel(sc.XLabel, labelSize, theme.WeightRegular)
		c.queueLabel(lay, c.pal.InkMuted, [2]float32{}, [][2]float32{{right - lay.w - 2, ay - lay.h - 6}, {right - lay.w - 2, ay + 8}})
	}
	if sc.YLabel != "" {
		lay := c.layoutLabel(sc.YLabel, labelSize, theme.WeightRegular)
		c.queueLabel(lay, c.pal.InkMuted, [2]float32{}, [][2]float32{{ax + 8, top}, {ax - lay.w - 8, top}})
	}
}

// tickSpots 给横轴刻度文字三个候选位置：正对刻度，或让到刻度一侧，避免被穿过横轴的曲线压住。
func tickSpots(x, y, w float32) [][2]float32 {
	return [][2]float32{{x - w/2, y}, {x + 5, y}, {x - w - 5, y}}
}

func (c *canvas) strokeWidth(sh Shape, fallback float32) float32 {
	if sh.Width > 0 {
		return min(8, sh.Width)
	}
	return fallback
}

func (c *canvas) drawCurve(sh Shape) {
	col := c.ink(sh.Color, 3)
	width := c.strokeWidth(sh, defaultStroke)
	if sh.Fn == nil {
		c.strokePoints(sh.Points, width, col, sh.Dash)
		return
	}
	dom := c.m.x
	if sh.Domain.Set {
		dom = Range{Min: max(dom.Min, sh.Domain.Min), Max: min(dom.Max, sh.Domain.Max), Set: true}
	}
	if dom.span() <= 0 {
		return
	}
	n := int(max(48, min(420, c.m.lenX(dom.span())/2)))
	var run []Vec
	var last Vec
	flush := func() {
		if len(run) > 1 {
			c.strokeRun(run, width, col, sh.Dash)
			if sh.Fill {
				c.fillUnder(run, col)
			}
		}
		run = run[:0]
	}
	jump := c.m.y.span()
	for i := 0; i <= n; i++ {
		x := dom.Min + dom.span()*float64(i)/float64(n)
		v := Vec{x, sh.Fn(x)}
		// 间断点（如 tan 的渐近线、除以零）处断开，不画出虚假的竖线。
		if !v.finite() || (len(run) > 0 && math.Abs(v.Y-last.Y) > jump && math.Signbit(v.Y) != math.Signbit(last.Y)) {
			flush()
			if !v.finite() {
				continue
			}
		}
		v.Y = max(c.m.y.Min-jump, min(c.m.y.Max+jump, v.Y))
		run = append(run, v)
		last = v
	}
	end := last
	flush()
	if sh.Label != "" && end.finite() {
		c.labelCurve(sh, dom, col)
	}
}

func (c *canvas) toPixels(pts []Vec) [][2]float32 {
	out := make([][2]float32, 0, len(pts))
	for _, v := range pts {
		if v.finite() {
			x, y := c.m.At(v)
			out = append(out, [2]float32{x, y})
		}
	}
	return out
}

func (c *canvas) strokePoints(pts []Vec, width float32, col s.Color, dash bool) {
	if len(pts) > 1 {
		c.strokeRun(pts, width, col, dash)
	}
}

func (c *canvas) strokeRun(pts []Vec, width float32, col s.Color, dash bool) {
	px := c.toPixels(pts)
	if len(px) < 2 {
		return
	}
	c.traces = appendTrace(c.traces, px)
	if !dash {
		c.p.StrokePolyline(leading(px, 1-c.rest), width, col)
		return
	}
	path := polyPath(px)
	path.Dash(0, 6, 5).Cap(ui.RoundCap).Join(ui.RoundJoin)
	c.stroke(path, width, col)
}

// stroke 描出路径已经画到的部分。
func (c *canvas) stroke(path *ui.Path, width float32, col s.Color) {
	if c.rest > 0 {
		path.Trim(0, 1-c.rest)
	}
	c.p.StrokePath(path, width, col)
}

// leading 返回折线从头开始、占总长 part 的一段。
func leading(px [][2]float32, part float32) [][2]float32 {
	if part >= 1 {
		return px
	}
	total := float32(0)
	for i := 1; i < len(px); i++ {
		total += distance(px[i-1], px[i])
	}
	left := total * max(0, part)
	for i := 1; i < len(px); i++ {
		step := distance(px[i-1], px[i])
		if step >= left {
			k := left / max(step, 1e-3)
			tip := [2]float32{theme.Lerp(px[i-1][0], px[i][0], k), theme.Lerp(px[i-1][1], px[i][1], k)}
			return append(slices.Clone(px[:i]), tip)
		}
		left -= step
	}
	return px
}

func distance(a, b [2]float32) float32 {
	return float32(math.Hypot(float64(b[0]-a[0]), float64(b[1]-a[1])))
}

// appendTrace 以约 6 像素间隔记录线条经过的位置。
func appendTrace(out, px [][2]float32) [][2]float32 {
	const spacing = 6
	for i := 1; i < len(px); i++ {
		dx, dy := px[i][0]-px[i-1][0], px[i][1]-px[i-1][1]
		n := min(200, int(math.Hypot(float64(dx), float64(dy))/spacing)+1)
		for k := range n {
			f := float32(k) / float32(n)
			out = append(out, [2]float32{px[i-1][0] + dx*f, px[i-1][1] + dy*f})
		}
	}
	return out
}

func polyPath(px [][2]float32) *ui.Path {
	path := &ui.Path{}
	for i, pt := range px {
		if i == 0 {
			path.MoveTo(pt[0], pt[1])
		} else {
			path.LineTo(pt[0], pt[1])
		}
	}
	return path
}

func (c *canvas) fillUnder(run []Vec, col s.Color) {
	base := max(c.m.y.Min, min(c.m.y.Max, 0))
	pts := append([]Vec{{run[0].X, base}}, run...)
	pts = append(pts, Vec{run[len(run)-1].X, base})
	path := polyPath(c.toPixels(pts))
	path.Close()
	c.p.FillPath(path, col.Alpha(c.tint()))
}

func (c *canvas) drawLine(sh Shape) {
	if len(sh.Points) < 2 {
		return
	}
	c.strokeRun(sh.Points, c.strokeWidth(sh, 1.5), c.ink(sh.Color, 3), sh.Dash)
	if sh.Label != "" {
		c.labelSegment(sh)
	}
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func (c *canvas) drawArrow(sh Shape) {
	if len(sh.Points) < 2 || !sh.Points[0].finite() || !sh.Points[1].finite() {
		return
	}
	x0, y0 := c.m.At(sh.Points[0])
	x1, y1 := c.m.At(sh.Points[1])
	x1, y1 = theme.Lerp(x1, x0, c.rest), theme.Lerp(y1, y0, c.rest)
	length := float32(math.Hypot(float64(x1-x0), float64(y1-y0)))
	if length < 2 {
		return
	}
	col := c.ink(sh.Color, 3)
	width := c.strokeWidth(sh, arrowStroke)
	defer func(rest float32) { c.rest = rest }(c.rest)
	c.rest = 0 // 箭尖已经停在画到的位置，箭杆不再截短
	ux, uy := (x1-x0)/length, (y1-y0)/length
	head := min(5+width*2.4, length)
	shaft := []Vec{sh.Points[0], c.m.Value(x1-ux*head*0.9, y1-uy*head*0.9)}
	if length > head+1 {
		c.strokeRun(shaft, width, col, sh.Dash)
	}
	c.fillTriangle(x1, y1, ux, uy, head, head*0.86, col)
	c.obstacles = append(c.obstacles, obstacle{rect: segmentRect(x0, y0, x1, y1, width)})
	if sh.Label != "" {
		c.labelSegment(sh)
	}
}

func segmentRect(x0, y0, x1, y1, width float32) ui.Rect {
	left, top := min(x0, x1)-width/2, min(y0, y1)-width/2
	return ui.Rect{X: left, Y: top, W: absf(x1-x0) + width, H: absf(y1-y0) + width}
}

func (c *canvas) fillTriangle(tipX, tipY, ux, uy, length, width float32, col s.Color) {
	bx, by := tipX-ux*length, tipY-uy*length
	var path ui.Path
	path.MoveTo(tipX, tipY)
	path.LineTo(bx-uy*width/2, by+ux*width/2)
	path.LineTo(bx+uy*width/2, by-ux*width/2)
	path.Close()
	c.p.FillPath(&path, col)
}

func (c *canvas) drawPoint(sh Shape, idx int) {
	if len(sh.Points) == 0 || !sh.Points[0].finite() {
		return
	}
	x, y := c.m.At(sh.Points[0])
	col := c.ink(sh.Color, 3)
	disc := func(r float32, fill s.Color) {
		c.p.Fill(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, fill, r)
	}
	r, grown := pointRadius, 1-c.rest
	if sh.Drag.Active() {
		r = handleRadius
		halo := float32(4)
		if idx == c.activeIdx {
			halo = 7
		}
		disc((r+halo)*grown, col.Alpha(0.2))
		disc(r*grown, col)
		disc((r-2.5)*grown, c.pal.Shell)
	} else {
		disc((r+1.5)*grown, c.pal.Shell)
		disc(r*grown, col)
	}
	c.obstacles = append(c.obstacles, obstacle{rect: ui.Rect{X: x - r - 2, Y: y - r - 2, W: 2*r + 4, H: 2*r + 4}, dot: true})
	if sh.Label == "" {
		return
	}
	lay := c.layoutLabel(sh.Label, labelSize, s.Medium)
	gap := r + 6
	c.queueLabel(lay, c.ink(sh.Color, 4.5), [2]float32{x, y}, [][2]float32{
		{x + gap, y - lay.h - 2},
		{x - gap - lay.w, y - lay.h - 2},
		{x - lay.w/2, y - gap - lay.h},
		{x + gap, y + 4},
		{x - gap - lay.w, y + 4},
		{x - lay.w/2, y + gap},
	})
}

func (c *canvas) drawCircle(sh Shape) {
	if len(sh.Points) == 0 || sh.R <= 0 {
		return
	}
	cx, cy := c.m.At(sh.Points[0])
	r := c.m.lenX(sh.R)
	if c.flow != nil {
		r = min(r, c.m.lenY(sh.R)) // 视野正在过渡到等比时按小的一轴画，圆不会先大后小
	}
	col := c.ink(sh.Color, 3)
	var path ui.Path
	path.Circle(cx, cy, r)
	if sh.Fill {
		c.p.FillPath(&path, col.Alpha(c.tint()))
	}
	if sh.Dash {
		path.Dash(0, 6, 5)
	}
	c.stroke(&path, c.strokeWidth(sh, defaultStroke), col)
	c.traces = appendTrace(c.traces, ringPoints(cx, cy, r))
	if sh.Label != "" {
		lay := c.layoutLabel(sh.Label, labelSize, s.Medium)
		c.queueLabel(lay, c.ink(sh.Color, 4.5), [2]float32{cx, cy}, [][2]float32{{cx - lay.w/2, cy - r - lay.h - 6}, {cx - lay.w/2, cy + r + 6}})
	}
}

func (c *canvas) drawArc(sh Shape) {
	if len(sh.Points) == 0 || sh.R <= 0 || math.IsNaN(sh.To-sh.From) {
		return
	}
	center := sh.Points[0]
	sweep := max(-360, min(360, sh.To-sh.From))
	n := int(max(8, math.Abs(sweep)/4))
	pts := make([]Vec, 0, n+2)
	for i := 0; i <= n; i++ {
		sin, cos := math.Sincos((sh.From + sweep*float64(i)/float64(n)) * math.Pi / 180)
		pts = append(pts, Vec{center.X + sh.R*cos, center.Y + sh.R*sin})
	}
	col := c.ink(sh.Color, 3)
	if sh.Fill {
		path := polyPath(c.toPixels(append(pts[:len(pts):len(pts)], center)))
		path.Close()
		c.p.FillPath(path, col.Alpha(c.tint()))
	}
	c.strokeRun(pts, c.strokeWidth(sh, 1.8), col, sh.Dash)
	if sh.Label == "" {
		return
	}
	lay := c.layoutLabel(sh.Label, labelSize, s.Medium)
	sin, cos := math.Sincos((sh.From + sweep/2) * math.Pi / 180)
	cx, cy := c.m.At(center)
	reach := c.m.lenX(sh.R) + 6 + max(lay.w, lay.h)/2
	x, y := cx+float32(cos)*reach, cy-float32(sin)*reach
	c.queueLabel(lay, c.ink(sh.Color, 4.5), [2]float32{x, y}, [][2]float32{{x - lay.w/2, y - lay.h/2}})
}

// ringPoints 沿圆周取点，首尾相接。
func ringPoints(cx, cy, r float32) [][2]float32 {
	const parts = 48
	out := make([][2]float32, parts+1)
	for i := range out {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / parts)
		out[i] = [2]float32{cx + r*float32(cos), cy + r*float32(sin)}
	}
	return out
}

func (c *canvas) drawPolygon(sh Shape) {
	px := c.toPixels(sh.Points)
	if len(px) < 3 {
		return
	}
	c.traces = appendTrace(c.traces, append(slices.Clone(px), px[0]))
	col := c.ink(sh.Color, 3)
	path := polyPath(px)
	path.Close().Join(ui.RoundJoin)
	if sh.Fill {
		c.p.FillPath(path, col.Alpha(c.tint()))
	}
	if sh.Dash {
		path.Dash(0, 6, 5)
	}
	c.stroke(path, c.strokeWidth(sh, defaultStroke), col)
	if sh.Label != "" {
		var cx, cy float32
		for _, pt := range px {
			cx, cy = cx+pt[0], cy+pt[1]
		}
		lay := c.layoutLabel(sh.Label, labelSize, s.Medium)
		n := float32(len(px))
		c.queueLabel(lay, c.ink(sh.Color, 4.5), [2]float32{cx / n, cy / n}, [][2]float32{{cx/n - lay.w/2, cy/n - lay.h/2}})
	}
}
