// chart_draw.go 绘制柱状图的各种排法（并排、堆叠、横向、双轴折线）与悬停时的数值卡。
package figure

import (
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	scales "github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/tokens/theme"
)

const (
	chartTop      = float32(10)
	chartValueTop = float32(20) // 柱顶写数值时多留的高度
	chartValueLow = float32(14) // 负值的数值写在柱子下方，底部也多留一行，不压住横轴名称
	chartBottom   = float32(24)
	chartGap      = float32(8)
	maxBarWidth   = float32(46)
	groupShare    = float32(0.68) // 一组柱子占一格的比例
	barRadius     = float32(3.5)
	flatNameShare = float32(0.36) // 横向柱的名称最多占的宽度
	tickCount     = 4
	tipPad        = float32(10)
	tipLine       = float32(19)
)

type chartDraw struct {
	p      *ui.Painter
	pal    theme.Palette
	c      *Chart
	rect   ui.Rect
	colors [8]s.Color
	prog   float32
	active int
	hover  bool
	format func(float64, string) string
	spots  []ui.Rect
	flow   *Flow
}

func (d *chartDraw) draw() {
	switch {
	case d.c.Kind == ChartScatter:
		d.drawScatter()
	case d.c.Kind == ChartRadar:
		d.drawRadar()
	case d.c.Flat:
		d.drawFlat()
	default:
		d.drawColumns()
	}
}

func (d *chartDraw) color(i int) s.Color { return d.colors[d.c.ColorIndex(i)%len(d.colors)] }

func (d *chartDraw) text(text string, size float32, weight s.Weight, width float32) *ui.TextLayout {
	st := s.Of(s.FontSize(size), s.FontWeight(weight), s.FontFeatures("tnum"))
	if width > 0 {
		st = s.Of(st, s.SingleLine(true))
	}
	return d.p.ShapeText(text, st, width)
}

func (d *chartDraw) tick(text string) *ui.TextLayout {
	return d.text(text, theme.FontMicro, theme.WeightRegular, 0)
}

// valueExtent 返回柱子（或折线）需要覆盖的数值范围，始终包含 0；堆叠时正负分别累加。
func (d *chartDraw) valueExtent(line bool) (lo, hi float64) {
	for i := range d.c.Labels {
		up, down := 0.0, 0.0
		if !line {
			up = d.lead(i)
		}
		for _, se := range d.c.Series {
			if se.Line != line || i >= len(se.Values) || math.IsNaN(se.Values[i]) {
				continue
			}
			v := se.Values[i]
			if d.c.Stacked && !line {
				up, down = up+max(0, v), down+min(0, v)
			} else {
				up, down = max(up, v), min(down, v)
			}
		}
		lo, hi = min(lo, down), max(hi, up)
	}
	if lo == hi {
		hi = 1
	}
	return lo, hi
}

func (d *chartDraw) scale(line bool) (scales.Linear, []scales.Tick) {
	unit := d.c.Unit
	if line {
		unit = d.c.LineUnit
	}
	lin := scales.NewLinear(d.valueExtent(line)).Nice(tickCount)
	ticks := AxisTicks(lin, unit, d.format)
	name := "columns"
	if line {
		name = "line"
	}
	return d.glide(name, lin, ticks)
}

// glide 让数轴范围随新到的数据平滑伸缩，刻度线跟着移动；移出绘图区的刻度不画。
func (d *chartDraw) glide(name string, lin scales.Linear, ticks []scales.Tick) (scales.Linear, []scales.Tick) {
	lo, hi := d.flow.Steer(name, 0, lin.Lo, lin.Lo), d.flow.Steer(name, 1, lin.Hi, lin.Hi)
	if lo == lin.Lo && hi == lin.Hi {
		return lin, ticks
	}
	lin.Lo, lin.Hi = lo, hi
	shown := ticks[:0]
	for _, t := range ticks {
		if t.At = lin.At(t.Value); t.At > -0.01 && t.At < 1.01 {
			shown = append(shown, t)
		}
	}
	return lin, shown
}

// steer 返回名为 name 的长度此刻的取值。
func (d *chartDraw) steer(name string, to float32) float32 {
	return float32(d.flow.Steer(name, 0, float64(to), float64(to)))
}

// AxisTicks 生成纵轴刻度：百分号与度数每条都写，其余单位只写在最上面一条，避免一列重复的字。
func AxisTicks(lin scales.Linear, unit string, format func(float64, string) string) []scales.Tick {
	ticks := lin.Ticks(tickCount)
	for i := range ticks {
		mark := ""
		if i == len(ticks)-1 || symbolUnit(unit) {
			mark = unit
		}
		ticks[i].Label = format(math.Round(ticks[i].Value*100)/100, mark)
	}
	return ticks
}

func symbolUnit(unit string) bool {
	return unit == "%" || strings.HasPrefix(unit, "°") || unit == "℃" || unit == "‰"
}

func (d *chartDraw) bars() (list []int) {
	for i, se := range d.c.Series {
		if !se.Line {
			list = append(list, i)
		}
	}
	return list
}

func (d *chartDraw) value(series, i int) (float64, bool) {
	vals := d.c.Series[series].Values
	if i >= len(vals) || math.IsNaN(vals[i]) {
		return 0, false
	}
	return vals[i], true
}

// lead 返回第 i 条从哪里开始画。
func (d *chartDraw) lead(i int) float64 {
	if !d.c.Stacked || i >= len(d.c.Lead) || math.IsNaN(d.c.Lead[i]) {
		return 0
	}
	return d.c.Lead[i]
}

// showValues 报告能否把数值直接写在柱子上：只有一组柱子、没有折线，且每个数值都放得下。
func (d *chartDraw) showValues(slot float32) bool {
	if len(d.c.Series) != 1 {
		return false
	}
	for i := range d.c.Labels {
		if v, ok := d.value(0, i); ok && d.text(d.format(v, d.shortUnit()), theme.FontCaption, theme.WeightMedium, 0).Width > slot-4 {
			return false
		}
	}
	return true
}

// shortUnit 是写在柱顶的单位：只带百分号这类符号，文字单位在刻度上已写过一次。
func (d *chartDraw) shortUnit() string {
	if symbolUnit(d.c.Unit) {
		return d.c.Unit
	}
	return ""
}

func (d *chartDraw) drawColumns() {
	n := len(d.c.Labels)
	hasLine := len(d.bars()) < len(d.c.Series)
	left, yTicks := d.scale(false)
	var right scales.Linear
	var lineTicks []scales.Tick
	padL, padR := d.gutter(yTicks), chartGap
	if hasLine {
		right, lineTicks = d.scale(true)
		padR = d.gutter(lineTicks)
	}
	padL, padR = d.steer("left", padL), d.steer("right", padR)
	plot := ui.Rect{X: d.rect.X + padL, Y: d.rect.Y + chartTop, W: max(1, d.rect.W-padL-padR), H: max(1, d.rect.H-chartTop-chartBottom)}
	slot := plot.W / d.steer("count", float32(n)) // 新的一项从右边移进来，原有的逐渐让位
	values := d.showValues(plot.W / float32(n))
	if values {
		plot.Y, plot.H = plot.Y+chartValueTop-chartTop, plot.H-chartValueTop+chartTop
		if left.Lo < 0 {
			plot.H -= chartValueLow
		}
	}
	for _, t := range yTicks {
		y := scales.Y(plot, t.At)
		d.p.Line(plot.X, y, plot.X+plot.W, y, 1, d.pal.LineSoft)
		lay := d.tick(t.Label)
		d.p.Text(lay, plot.X-chartGap-lay.Width, y-lay.Height/2, d.pal.InkFaint)
	}
	for _, t := range lineTicks {
		lay := d.tick(t.Label)
		d.p.Text(lay, plot.X+plot.W+chartGap, scales.Y(plot, t.At)-lay.Height/2, d.pal.InkFaint)
	}
	if left.Lo < 0 {
		y := scales.Y(plot, left.At(0))
		d.p.Line(plot.X, y, plot.X+plot.W, y, 1, d.pal.InkFaint)
	}
	for i := range n {
		d.spots = append(d.spots, ui.Rect{X: plot.X + slot*float32(i), Y: d.rect.Y, W: slot, H: d.rect.H})
	}
	if d.active >= 0 && d.active < n {
		r := d.spots[d.active]
		d.p.Fill(ui.Rect{X: r.X + 2, Y: plot.Y - 4, W: r.W - 4, H: plot.H + 4}, d.colors[0].Alpha(theme.Lerp(0.07, 0.13, d.pal.DarkMix)), 6)
	}
	draw := func() {
		d.categoryNames(plot, slot)
		for i := range n {
			d.columnGroup(plot, left, i, slot, values)
		}
		if hasLine {
			d.overlayLines(plot, right, slot)
		}
	}
	if d.flow == nil {
		draw()
	} else {
		d.p.Clip(d.rect, 0, draw)
	}
	if d.hover && !values {
		d.bucketTip(d.active)
	}
}

func (d *chartDraw) gutter(ticks []scales.Tick) float32 {
	w := float32(0)
	for _, t := range ticks {
		w = max(w, d.tick(t.Label).Width)
	}
	return w + chartGap
}

// categoryNames 写横轴名称：放得下就全写；放不下时，少量分类截短，较多的隔几个写一个。
func (d *chartDraw) categoryNames(plot ui.Rect, slot float32) {
	widest := float32(0)
	for _, l := range d.c.Labels {
		widest = max(widest, d.tick(l).Width)
	}
	step, limit := 1, float32(0)
	if widest > slot-6 {
		if len(d.c.Labels) <= 8 {
			limit = max(12, slot-6)
		} else {
			step = int(math.Ceil(float64((widest + 12) / slot)))
		}
	}
	for i := 0; i < len(d.c.Labels); i += step {
		lay := d.tick(d.c.Labels[i])
		if limit > 0 && lay.Width > limit {
			lay = d.text(d.c.Labels[i], theme.FontMicro, theme.WeightRegular, limit)
		}
		x := plot.X + slot*(float32(i)+0.5) - lay.Width/2
		x = max(d.rect.X, min(d.rect.X+d.rect.W-lay.Width, x))
		d.p.Text(lay, x, d.rect.Y+d.rect.H-chartBottom+7, d.pal.InkMuted.Alpha(d.flow.Grown("item", i, 0)))
	}
}

// grow 返回第 i 项的入场进度，从左到右略有先后。
func (d *chartDraw) grow(i int) float32 {
	n, own := len(d.c.Labels), d.flow.Grown("item", i, 0)
	if d.prog >= 1 || n < 2 {
		return min(d.prog, own)
	}
	delay := float32(i) / float32(n-1) * 0.32
	return max(0, min(own, (d.prog-delay)/(1-delay)))
}

// barColor 返回第 i 项的柱色；需要突出的项用暖色。
func (d *chartDraw) barColor(si, i int) s.Color {
	if slices.Contains(d.c.Marked, i) {
		return d.dim(d.colors[lineColor], i)
	}
	return d.dim(d.color(si), i)
}

func (d *chartDraw) dim(col s.Color, i int) s.Color {
	if d.hover && d.active != i {
		return col.Alpha(0.4)
	}
	return col
}

func (d *chartDraw) columnGroup(plot ui.Rect, y scales.Linear, i int, slot float32, values bool) {
	bars := d.bars()
	if len(bars) == 0 {
		return
	}
	lanes := float32(len(bars))
	if d.c.Stacked {
		lanes = 1
	}
	width := min(maxBarWidth, slot*groupShare/lanes)
	x := plot.X + slot*(float32(i)+0.5) - width*lanes/2
	grow := d.grow(i)
	up, down := d.lead(i), 0.0
	for k, si := range bars {
		v, ok := d.value(si, i)
		if !ok || v == 0 {
			continue
		}
		from, to := 0.0, v
		if d.c.Stacked && v > 0 {
			from, to = up, up+v
			up = to
		} else if d.c.Stacked {
			from, to = down, down+v
			down = to
		}
		bx := x
		if !d.c.Stacked {
			bx += float32(k) * width
		}
		base := scales.Y(plot, y.At(0))
		y0, y1 := base+(scales.Y(plot, y.At(from))-base)*grow, base+(scales.Y(plot, y.At(to))-base)*grow
		tip := !d.c.Stacked || d.lastPiece(bars[k+1:], i, v > 0)
		d.bar(ui.Rect{X: bx + 0.5, Y: min(y0, y1), W: max(1, width-1), H: absf(y1 - y0)}, d.barColor(si, i), v > 0, tip)
		if values {
			lay := d.text(d.format(v, d.shortUnit()), theme.FontCaption, theme.WeightMedium, 0)
			ty := y1 - lay.Height - 3
			if v < 0 {
				ty = y1 + 3
			}
			d.p.Text(lay, bx+width/2-lay.Width/2, ty, d.dim(d.pal.Ink, i).Alpha(grow))
		}
	}
}

// lastPiece 报告堆叠中后面是否再没有同方向的一段；只有最外一段带圆角。
func (d *chartDraw) lastPiece(rest []int, i int, positive bool) bool {
	for _, si := range rest {
		if v, ok := d.value(si, i); ok && v != 0 && (v > 0) == positive {
			return false
		}
	}
	return true
}

func (d *chartDraw) bar(r ui.Rect, col s.Color, up, tip bool) {
	if r.H < 0.5 {
		return
	}
	rad := min(barRadius, min(r.W, r.H)*0.45)
	if !tip {
		rad = 0
		if up {
			r.Y, r.H = r.Y+1, max(0.5, r.H-1)
		}
	}
	radii := [4]float32{rad, rad, 0, 0}
	if !up {
		radii = [4]float32{0, 0, rad, rad}
	}
	d.p.FillRadii(r, radii, col)
}

// overlayLines 画右侧刻度的折线；缺失的点断开。
func (d *chartDraw) overlayLines(plot ui.Rect, y scales.Linear, slot float32) {
	for si, se := range d.c.Series {
		if !se.Line {
			continue
		}
		col := d.color(si)
		var xs, ys []float32
		flush := func() {
			if len(xs) > 1 {
				path := scales.Line(plot, xs, ys, scales.CurveMonotone)
				path.Cap(ui.RoundCap).Join(ui.RoundJoin)
				d.p.StrokePath(path, 2.4, col)
			}
			xs, ys = nil, nil
		}
		d.p.Clip(ui.Rect{X: plot.X - 6, Y: plot.Y - 12, W: (plot.W + 12) * d.prog, H: plot.H + 24}, 0, func() {
			for i := range d.c.Labels {
				v, ok := d.value(si, i)
				if !ok {
					flush()
					continue
				}
				xs, ys = append(xs, slot*(float32(i)+0.5)/plot.W), append(ys, y.At(v))
			}
			flush()
			for i := range d.c.Labels {
				if v, ok := d.value(si, i); ok {
					d.knob(plot.X+slot*(float32(i)+0.5), scales.Y(plot, y.At(v)), 3.5*d.flow.Grown("item", i, 0), col)
				}
			}
		})
	}
}

// knob 画一个带底色描边的圆点，压在线条或柱子上也看得清。
func (d *chartDraw) knob(x, y, r float32, col s.Color) {
	d.p.Fill(ui.Rect{X: x - r - 1.5, Y: y - r - 1.5, W: 2*r + 3, H: 2*r + 3}, d.pal.Shell, r+1.5)
	d.p.Fill(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, col, r)
}

// drawFlat 画横向柱：左边写名称，柱端写数值，不需要刻度。
func (d *chartDraw) drawFlat() {
	names, numbers := float32(0), float32(0)
	for i, l := range d.c.Labels {
		names = max(names, d.text(l, theme.FontCaption, theme.WeightRegular, 0).Width)
		numbers = max(numbers, d.flatNumber(i).Width)
	}
	names, numbers = d.steer("left", min(names, d.rect.W*flatNameShare)), d.steer("right", numbers)
	lo, hi := d.valueExtent(false)
	lo, hi = d.flow.Steer("columns", 0, lo, lo), d.flow.Steer("columns", 1, hi, hi)
	plot := ui.Rect{X: d.rect.X + names + 12, Y: d.rect.Y + 2, W: max(1, d.rect.W-names-12-numbers-10)}
	at := func(v float64) float32 { return plot.X + plot.W*float32((v-lo)/(hi-lo)) }
	bars, row := d.bars(), d.c.rowHeight()
	for i, label := range d.c.Labels {
		top := plot.Y + row*float32(i)
		d.spots = append(d.spots, ui.Rect{X: d.rect.X, Y: top, W: d.rect.W, H: row})
		if i == d.active {
			d.p.Fill(ui.Rect{X: d.rect.X - 6, Y: top + 1, W: d.rect.W + 12, H: row - 2}, d.colors[0].Alpha(theme.Lerp(0.07, 0.13, d.pal.DarkMix)), 6)
		}
		name := d.text(label, theme.FontCaption, theme.WeightRegular, names+1)
		show := d.flow.Grown("item", i, 0)
		d.p.Text(name, plot.X-12-name.Width, top+(row-name.Height)/2, d.pal.InkMuted.Alpha(show))
		thick := flatBarHeight
		if len(bars) > 1 && !d.c.Stacked {
			thick = flatThinHeight
		}
		y := top + (row-float32(len(bars))*(thick+2)+2)/2
		if d.c.Stacked {
			y = top + (row-thick)/2
		}
		end, sum := at(0), d.lead(i)
		for k, si := range bars {
			v, ok := d.value(si, i)
			if !ok {
				continue
			}
			from, by := 0.0, y+float32(k)*(thick+2)
			if d.c.Stacked {
				from, by = sum, y
				sum += v
			}
			x0, x1 := at(from), at(from)+(at(from+v)-at(from))*d.grow(i)
			d.flatBar(ui.Rect{X: min(x0, x1), Y: by, W: absf(x1 - x0), H: thick}, d.barColor(si, i), v > 0, !d.c.Stacked || k == len(bars)-1)
			end = max(end, x1)
			if len(bars) > 1 && !d.c.Stacked {
				lay := d.tick(d.format(v, d.c.Unit))
				d.p.Text(lay, max(x0, x1)+6, by+(thick-lay.Height)/2, d.pal.InkMuted.Alpha(show))
			}
		}
		if len(bars) == 1 || d.c.Stacked {
			lay := d.flatNumber(i)
			d.p.Text(lay, end+8, top+(row-lay.Height)/2, d.pal.Ink.Alpha(show))
		}
	}
	if d.hover && len(bars) > 1 && d.c.Stacked {
		d.bucketTip(d.active)
	}
}

// flatNumber 返回一行末尾的数值文字：单组为该值，堆叠为合计，并排时取最宽的一个用来留位。
func (d *chartDraw) flatNumber(i int) *ui.TextLayout {
	sum, widest := 0.0, 0.0
	for _, si := range d.bars() {
		if v, ok := d.value(si, i); ok {
			sum += v
			widest = max(widest, math.Abs(v))
		}
	}
	if len(d.c.Series) > 1 && !d.c.Stacked {
		return d.tick(d.format(widest, d.c.Unit))
	}
	return d.text(d.format(sum, d.c.Unit), theme.FontCaption, theme.WeightMedium, 0)
}

func (d *chartDraw) flatBar(r ui.Rect, col s.Color, right, tip bool) {
	if r.W < 0.5 {
		return
	}
	rad := min(barRadius, min(r.W, r.H)*0.45)
	if !tip {
		rad, r.W = 0, max(0.5, r.W-1)
	}
	radii := [4]float32{0, rad, rad, 0}
	if !right {
		radii = [4]float32{rad, 0, 0, rad}
	}
	d.p.FillRadii(r, radii, col)
}

// tipRow 是数值卡中的一行；没有名称时只写数值。
type tipRow struct {
	name, value string
	color       s.Color
}

func (d *chartDraw) bucketTip(i int) {
	if i < 0 || i >= len(d.c.Labels) || i >= len(d.spots) {
		return
	}
	var rows []tipRow
	for si, se := range d.c.Series {
		v, ok := d.value(si, i)
		if !ok {
			continue
		}
		unit := d.c.Unit
		if se.Line {
			unit = d.c.LineUnit
		}
		rows = append(rows, tipRow{name: se.Name, value: d.format(v, unit), color: d.color(si)})
	}
	spot := d.spots[i]
	d.tip(d.c.Labels[i], rows, spot.X, spot.X+spot.W, spot.Y+chartTop)
}

// tip 在 left–right 之外的一侧画数值卡，右边放不下时换到左边。
func (d *chartDraw) tip(title string, rows []tipRow, left, right, y float32) {
	head := d.text(title, theme.FontCaption, theme.WeightSemibold, 0)
	names, vals := make([]*ui.TextLayout, len(rows)), make([]*ui.TextLayout, len(rows))
	w := head.Width
	for i, r := range rows {
		names[i] = d.text(r.name, theme.FontCaption, theme.WeightRegular, 0)
		vals[i] = d.text(r.value, theme.FontCaption, theme.WeightMedium, 0)
		w = max(w, 14+names[i].Width+18+vals[i].Width)
	}
	box := ui.Rect{W: w + 2*tipPad, H: tipLine*float32(len(rows)+1) + 2*tipPad - 6}
	box.X = right + 6
	if box.X+box.W > d.rect.X+d.rect.W {
		box.X = max(d.rect.X, left-6-box.W)
	}
	box.Y = max(d.rect.Y, min(d.rect.Y+d.rect.H-box.H, y))
	d.p.Shadow(box, 8, 0, 4, 16, 0, s.RGB(0, 0, 0).Alpha(theme.Lerp(0.12, 0.4, d.pal.DarkMix)))
	d.p.Fill(box, d.pal.Card, 8)
	d.p.Border(box, d.pal.Line, 1, 8)
	d.p.Text(head, box.X+tipPad, box.Y+tipPad-2, d.pal.Ink)
	for i, r := range rows {
		top := box.Y + tipPad - 2 + tipLine*float32(i+1)
		d.p.Fill(ui.Rect{X: box.X + tipPad, Y: top + names[i].Height/2 - 4, W: 8, H: 8}, r.color, 4)
		d.p.Text(names[i], box.X+tipPad+14, top, d.pal.InkMuted)
		d.p.Text(vals[i], box.X+box.W-tipPad-vals[i].Width, top, d.pal.Ink)
	}
}

// Missing 报告该点是否缺失。
func Missing(v float32) bool { return math.IsNaN(float64(v)) }

// PaintSeries 画一组折线或面积；缺失的点把线断开，孤立的单点画成圆点。
func PaintSeries(painter *ui.Painter, rect ui.Rect, xs, ys []float32, col s.Color, area bool, zero, darkMix float32) {
	for from := 0; from < len(ys); {
		if Missing(ys[from]) {
			from++
			continue
		}
		to := from
		for to < len(ys) && !Missing(ys[to]) {
			to++
		}
		px, py := xs[from:to], ys[from:to]
		from = to
		if len(px) == 1 {
			x, y := scales.X(rect, px[0]), scales.Y(rect, py[0])
			painter.Fill(ui.Rect{X: x - 3, Y: y - 3, W: 6, H: 6}, col, 3)
			continue
		}
		if area {
			grad := ui.LinearGradient{From: col.Alpha(theme.Lerp(0.20, 0.28, darkMix)), To: col.Alpha(0.02), Angle: 180}
			base := slices.Repeat([]float32{max(0, min(1, zero))}, len(px))
			painter.FillPathGradient(scales.Area(rect, px, base, py, scales.CurveMonotone), grad)
		}
		line := scales.Line(rect, px, py, scales.CurveMonotone)
		line.Cap(ui.RoundCap).Join(ui.RoundJoin)
		painter.StrokePath(line, 2.2, col)
	}
}
