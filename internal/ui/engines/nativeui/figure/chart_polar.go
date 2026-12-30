// chart_polar.go 绘制雷达图与散点图。
package figure

import (
	"math"

	"github.com/egoist/mygo/ui"
	scales "github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/tokens/theme"
)

const (
	radarRings   = 4
	radarSpot    = float32(64)
	scatterReach = float32(18) // 指针离点多近算指着它
	scatterDot   = float32(4.5)
)

func (d *chartDraw) drawRadar() {
	n := len(d.c.Labels)
	if n < 3 {
		return
	}
	names := make([]*ui.TextLayout, n)
	widest := float32(0)
	for i, l := range d.c.Labels {
		names[i] = d.text(l, theme.FontCaption, theme.WeightMedium, 0)
		widest = max(widest, names[i].Width)
	}
	single := len(d.c.Series) == 1
	labelH := float32(18)
	if single {
		labelH = 32
	}
	cx, cy := d.rect.X+d.rect.W/2, d.rect.Y+d.rect.H/2
	radius := max(40, min(d.rect.H/2-labelH-4, d.rect.W/2-widest-12))
	top := d.c.Max
	if top <= 0 {
		_, hi := d.valueExtent(false)
		top = scales.NewLinear(0, hi).Nice(radarRings).Hi
	}
	top, radius = d.flow.Steer("columns", 1, top, top), d.steer("radius", radius)
	dirs := make([][2]float32, n)
	for i := range dirs {
		turn := d.flow.Steer("spoke", i, float64(i)/float64(n), 1) // 新的一条轴从末尾转进来
		sin, cos := math.Sincos(2*math.Pi*turn - math.Pi/2)
		dirs[i] = [2]float32{float32(cos), float32(sin)}
	}
	dir := func(i int) (float32, float32) { return dirs[i][0], dirs[i][1] }
	ring := func(at func(i int) float32) *ui.Path {
		px := make([][2]float32, 0, n+1)
		for i := range n + 1 {
			dx, dy := dir(i % n)
			r := at(i % n)
			px = append(px, [2]float32{cx + dx*r, cy + dy*r})
		}
		return polyPath(px).Join(ui.RoundJoin)
	}
	for k := 1; k <= radarRings; k++ {
		r := radius * float32(k) / radarRings
		col := d.pal.LineSoft
		if k == radarRings {
			col = d.pal.Line
		}
		d.p.StrokePath(ring(func(int) float32 { return r }), 1, col)
	}
	for i := range n {
		dx, dy := dir(i)
		d.p.StrokePolyline([][2]float32{{cx, cy}, {cx + dx*radius, cy + dy*radius}}, 1, d.pal.LineSoft)
		d.radarName(names[i], i, cx+dx*(radius+10), cy+dy*(radius+10), dx, dy, single)
		reach := radius * 0.62
		d.spots = append(d.spots, ui.Rect{X: cx + dx*reach - radarSpot, Y: cy + dy*reach - radarSpot, W: 2 * radarSpot, H: 2 * radarSpot})
	}
	for si := range d.c.Series {
		col := d.color(si)
		at := func(i int) float32 {
			v, _ := d.value(si, i)
			return radius * min(d.prog, d.flow.Grown("item", i, 0)) * float32(max(0, min(1, v/top)))
		}
		path := ring(at)
		d.p.FillPath(path, col.Alpha(theme.Lerp(0.14, 0.2, d.pal.DarkMix)))
		d.p.StrokePath(path, 2, col)
		for i := range n {
			if dx, dy := dir(i); d.c.Series[si].Values != nil {
				size := float32(3)
				if i == d.active {
					size = 4.5
				}
				d.knob(cx+dx*at(i), cy+dy*at(i), size, col)
			}
		}
	}
	if d.hover && !single && d.active >= 0 && d.active < n {
		dx, dy := dir(d.active)
		x := cx + dx*radius
		d.bucketTipAt(d.active, x, cy+dy*radius)
	}
}

func (d *chartDraw) bucketTipAt(i int, x, y float32) {
	saved := d.spots[i]
	d.spots[i] = ui.Rect{X: x, Y: y - chartTop, W: 0, H: 0}
	d.bucketTip(i)
	d.spots[i] = saved
}

// radarName 写一条轴的名称；只有一组数据时，名称下面直接写数值。
func (d *chartDraw) radarName(lay *ui.TextLayout, i int, x, y, dx, dy float32, value bool) {
	h := lay.Height
	var num *ui.TextLayout
	if value {
		v, _ := d.value(0, i)
		num = d.text(d.format(v, d.c.Unit), theme.FontCaption, theme.WeightRegular, 0)
		h += num.Height
	}
	left := func(w float32) float32 { return x - w/2 + dx*w/2 }
	top := y - h/2 + dy*h/2
	d.p.Text(lay, left(lay.Width), top, d.pal.Ink)
	if num != nil {
		mid := left(lay.Width) + lay.Width/2
		d.p.Text(num, mid-num.Width/2, top+lay.Height, d.pal.InkMuted)
	}
}

func (d *chartDraw) drawScatter() {
	xs, ys := make([]float64, 0, len(d.c.Dots)), make([]float64, 0, len(d.c.Dots))
	for _, dot := range d.c.Dots {
		xs, ys = append(xs, dot.X), append(ys, dot.Y)
	}
	xScale, yScale := looseScale(xs), looseScale(ys)
	xTicks, yTicks := xScale.Ticks(6), AxisTicks(yScale, d.c.Unit, d.format)
	padL := d.steer("left", d.gutter(yTicks))
	xScale, xTicks = d.glide("across", xScale, xTicks)
	yScale, yTicks = d.glide("columns", yScale, yTicks)
	head := float32(0)
	if d.c.YName != "" {
		lay := d.tick(d.c.YName)
		d.p.Text(lay, d.rect.X, d.rect.Y, d.pal.InkMuted)
		head = lay.Height + 4
	}
	plot := ui.Rect{X: d.rect.X + padL, Y: d.rect.Y + chartTop + head, W: max(1, d.rect.W-padL-chartGap)}
	plot.H = max(1, d.rect.H-chartTop-head-chartBottom)
	for _, t := range yTicks {
		y := scales.Y(plot, t.At)
		d.p.Line(plot.X, y, plot.X+plot.W, y, 1, d.pal.LineSoft)
		lay := d.tick(t.Label)
		d.p.Text(lay, plot.X-chartGap-lay.Width, y-lay.Height/2, d.pal.InkFaint)
	}
	edge := plot.X + plot.W
	if d.c.XName != "" {
		lay := d.tick(d.c.XName)
		edge -= lay.Width
		d.p.Text(lay, edge, plot.Y+plot.H+7, d.pal.InkMuted)
	}
	for _, t := range xTicks {
		x := scales.X(plot, t.At)
		d.p.Line(x, plot.Y, x, plot.Y+plot.H, 1, d.pal.LineSoft)
		if lay := d.tick(t.Label); x+lay.Width/2 < edge-8 {
			d.p.Text(lay, x-lay.Width/2, plot.Y+plot.H+7, d.pal.InkFaint)
		}
	}
	for i, dot := range d.c.Dots {
		x, y := scales.X(plot, xScale.At(dot.X)), scales.Y(plot, yScale.At(dot.Y))
		d.spots = append(d.spots, ui.Rect{X: x - scatterReach, Y: y - scatterReach, W: 2 * scatterReach, H: 2 * scatterReach})
		if i != d.active {
			r := scatterDot * min(d.prog, d.flow.Grown("item", i, 0))
			d.p.Fill(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, d.color(dot.Group).Alpha(0.72), r)
		}
	}
	if d.active < 0 || d.active >= len(d.c.Dots) {
		return
	}
	dot, r := d.c.Dots[d.active], d.spots[d.active]
	d.knob(r.X+scatterReach, r.Y+scatterReach, scatterDot+1.5, d.color(dot.Group))
	if !d.hover {
		return
	}
	title := dot.Name
	if title == "" && dot.Group < len(d.c.Series) {
		title = d.c.Series[dot.Group].Name
	}
	col := d.color(dot.Group)
	d.tip(title, []tipRow{{d.c.XName, d.format(dot.X, ""), col}, {d.c.YName, d.format(dot.Y, d.c.Unit), col}}, r.X+scatterReach/2, r.X+1.5*scatterReach, r.Y)
}

// looseScale 按数据范围取刻度，两端略留空，不强制从 0 开始。
func looseScale(values []float64) scales.Linear {
	lo, hi := scales.Extent(values...)
	if hi-lo < 1e-9 {
		lo, hi = lo-1, hi+1
	}
	pad := (hi - lo) * 0.06
	if lo >= 0 && lo-pad < 0 {
		return scales.NewLinear(0, hi+pad).Nice(tickCount)
	}
	return scales.NewLinear(lo-pad, hi+pad).Nice(tickCount)
}
