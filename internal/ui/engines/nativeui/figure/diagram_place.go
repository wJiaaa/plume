// diagram_place.go 把分好层的模块换算成坐标，并安排连线的走法与名称位置。
package figure

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// place 换算坐标：主轴为层的推进方向，另一轴为层内方向。width 仅决定横带铺满的宽度。
func (a *arranger) place(width float32, labelWidth func(string) float32) plan {
	a.alignRows()
	banded := a.d.banded()
	left := a.cells[a.rows[0][0]].pos
	for _, c := range a.cells {
		left = min(left, c.pos-c.cross/2)
	}
	out := plan{boxes: make([]ui.Rect, len(a.d.Blocks)), routes: make([]route, len(a.d.Links)), down: a.down}
	starts := make([]float32, len(a.rows))
	at := float32(0)
	for r, row := range a.rows {
		if banded {
			at += bandHead
		}
		starts[r] = at
		deep := float32(0)
		for _, c := range row {
			deep = max(deep, a.cells[c].main)
		}
		for _, c := range row {
			cur := a.cells[c]
			if cur.block < 0 {
				continue
			}
			main, cross := at+(deep-cur.main)/2, cur.pos-cur.cross/2-left
			if a.down {
				out.boxes[cur.block] = ui.Rect{X: cross, Y: main, W: cur.cross, H: cur.main}
			} else {
				out.boxes[cur.block] = ui.Rect{X: main, Y: cross, W: cur.main, H: cur.cross}
			}
		}
		at += deep
		if banded {
			out.bands = append(out.bands, band{label: a.d.groups()[r], rect: ui.Rect{Y: starts[r] - bandHead, H: bandHead + deep + bandPad}})
			at += bandPad + bandGap
		} else {
			at += a.gapAfter(r, labelWidth)
		}
	}
	for _, b := range out.boxes {
		out.w, out.h = max(out.w, b.X+b.W), max(out.h, b.Y+b.H)
	}
	if banded {
		out.spreadBands(width)
	}
	a.routeLinks(&out, starts, left, labelWidth)
	return out
}

// spreadBands 让横带铺满宽度，并把每层模块在带内居中。
func (p *plan) spreadBands(width float32) {
	inner := p.w
	p.w = max(width, inner+2*bandPad)
	shift := (p.w - inner) / 2
	for i := range p.boxes {
		p.boxes[i].X += shift
	}
	for i := range p.bands {
		p.bands[i].rect.W = p.w
		p.h = max(p.h, p.bands[i].rect.Y+p.bands[i].rect.H)
	}
}

// gapAfter 返回第 r 层之后的间距；横排时名称要横着放进间隔里，因此按最长的名称让位。
func (a *arranger) gapAfter(r int, labelWidth func(string) float32) float32 {
	gap := layerGap
	for i, l := range a.d.Links {
		if a.back[i] || l.Label == "" || min(a.layer[l.From], a.layer[l.To]) != r {
			continue
		}
		if a.down {
			gap = max(gap, layerGap+labelRoom)
		} else {
			gap = max(gap, labelWidth(l.Label)+layerGapText)
		}
	}
	return gap
}

const (
	labelRoom   = float32(12)
	labelAir    = float32(6) // 两个名称之间至少留的空
	boxAir      = float32(5) // 名称与模块之间至少留的空
	tipAir      = float32(2) // 名称与自己的箭头之间至少留的空
	traceStep   = float32(5)
	crossedCost = float32(30) // 名称每压住别的连线一点的代价
)

func (a *arranger) routeLinks(out *plan, starts []float32, left float32, labelWidth func(string) float32) {
	loops := 0
	for i, l := range a.d.Links {
		shift := a.twinOffset(i)
		from, to := out.boxes[l.From], out.boxes[l.To]
		switch {
		case a.back[i]:
			// 名称居中放在回线上，竖排时线要离模块够远，两侧才放得下。
			half := float32(0)
			if a.down && l.Label != "" {
				half = labelWidth(l.Label)/2 + boxAir
			}
			out.routes[i] = a.loopRoute(out, l, loops, half)
			out.w = max(out.w, out.routes[i].pts[1][0]+half)
			loops++
		case a.layer[l.From] == a.layer[l.To]:
			out.routes[i] = a.sameRowRoute(l, from, to, shift)
		default:
			out.routes[i] = a.chainRoute(out, i, starts, left, shift)
		}
	}
	for _, rt := range out.routes {
		for _, pt := range rt.pts {
			out.w, out.h = max(out.w, pt[0]+1), max(out.h, pt[1]+1)
		}
	}
}

// twinOffset 两个模块互相连线时把一去一回错开，否则两条线会重叠成一条。
func (a *arranger) twinOffset(i int) float32 {
	l := a.d.Links[i]
	for k, o := range a.d.Links {
		if k != i && !a.back[k] && !a.back[i] && o.From == l.To && o.To == l.From {
			if l.From < l.To {
				return -twinShift
			}
			return twinShift
		}
	}
	return 0
}

func (a *arranger) chainRoute(out *plan, i int, starts []float32, left, shift float32) route {
	l := a.d.Links[i]
	from, to := out.boxes[l.From], out.boxes[l.To]
	forward := a.layer[l.To] > a.layer[l.From]
	origin := float32(0)
	if len(out.bands) > 0 {
		// 横带把整层平移过，占位格要跟着平移同样的距离。
		first := a.cells[a.rows[a.layer[l.From]][0]]
		for _, c := range a.rows[a.layer[l.From]] {
			if a.cells[c].block >= 0 {
				first = a.cells[c]
				break
			}
		}
		origin = out.boxes[first.block].X - (first.pos - first.cross/2 - left)
	}
	edge := func(r ui.Rect, outgoing bool) [2]float32 {
		far := outgoing == forward
		if a.down {
			y := r.Y
			if far {
				y += r.H
			}
			return [2]float32{r.X + r.W/2 + shift, y}
		}
		x := r.X
		if far {
			x += r.W
		}
		return [2]float32{x, r.Y + r.H/2 + shift}
	}
	pts := [][2]float32{edge(from, true)}
	chain := a.chains[i]
	for _, c := range chain[1 : len(chain)-1] {
		row := 0
		for r, cells := range a.rows {
			for _, o := range cells {
				if o == c {
					row = r
				}
			}
		}
		deep := float32(0)
		for _, o := range a.rows[row] {
			deep = max(deep, a.cells[o].main)
		}
		cross, main := a.cells[c].pos-left+origin+shift, starts[row]
		near, far := main, main+deep
		if !forward {
			near, far = far, near
		}
		if a.down {
			pts = append(pts, [2]float32{cross, near}, [2]float32{cross, far})
		} else {
			pts = append(pts, [2]float32{near, cross}, [2]float32{far, cross})
		}
	}
	return route{pts: append(pts, edge(to, false))}
}

func (a *arranger) sameRowRoute(l Link, from, to ui.Rect, shift float32) route {
	row := a.rows[a.layer[l.From]]
	at := map[int]int{}
	for i, c := range row {
		at[a.cells[c].block] = i
	}
	y := from.Y + from.H/2 + shift
	if d := at[l.To] - at[l.From]; d == 1 {
		return route{pts: [][2]float32{{from.X + from.W, y}, {to.X, y}}, flat: true}
	} else if d == -1 {
		return route{pts: [][2]float32{{from.X, y}, {to.X + to.W, y}}, flat: true}
	}
	// 中间隔着别的模块时，从下方绕过去。
	low := max(from.Y+from.H, to.Y+to.H) + bandPad/2 + 4
	return route{loop: true, pts: [][2]float32{
		{from.X + from.W/2 + shift, from.Y + from.H}, {from.X + from.W/2 + shift, low}, {to.X + to.W/2 + shift, low}, {to.X + to.W/2 + shift, to.Y + to.H},
	}}
}

// loopRoute 让回头的连线从侧面绕回，不与往前走的连线重叠。
func (a *arranger) loopRoute(out *plan, l Link, nth int, half float32) route {
	from, to := out.boxes[l.From], out.boxes[l.To]
	first, last := min(a.layer[l.From], a.layer[l.To]), max(a.layer[l.From], a.layer[l.To])
	reach := float32(0)
	for i, b := range out.boxes {
		if a.layer[i] < first || a.layer[i] > last {
			continue
		}
		if a.down {
			reach = max(reach, b.X+b.W)
		} else {
			reach = max(reach, b.Y+b.H)
		}
	}
	reach += max(loopReach, half) + loopStep*float32(nth)
	if a.down {
		return route{loop: true, pts: [][2]float32{
			{from.X + from.W, from.Y + from.H/2}, {reach, from.Y + from.H/2}, {reach, to.Y + to.H/2}, {to.X + to.W, to.Y + to.H/2},
		}}
	}
	return route{loop: true, pts: [][2]float32{
		{from.X + from.W/2, from.Y + from.H}, {from.X + from.W/2, reach}, {to.X + to.W/2, reach}, {to.X + to.W/2, to.Y + to.H},
	}}
}

// controls 返回一段连线的两个控制点：沿主轴出发、沿主轴到达，折成平滑的 S 形。
func (p plan) controls(a, b [2]float32) (c1, c2 [2]float32) {
	if p.down {
		mid := (a[1] + b[1]) / 2
		return [2]float32{a[0], mid}, [2]float32{b[0], mid}
	}
	mid := (a[0] + b[0]) / 2
	return [2]float32{mid, a[1]}, [2]float32{mid, b[1]}
}

// along 返回连线第 k 段上的一点，t 从 0 到 1。
func (p plan) along(rt route, k int, t float32) [2]float32 {
	a, b := rt.pts[k], rt.pts[k+1]
	if rt.loop || rt.flat {
		return [2]float32{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
	}
	c1, c2 := p.controls(a, b)
	u := 1 - t
	mix := func(k int) float32 {
		return u*u*u*a[k] + 3*u*u*t*c1[k] + 3*u*t*t*c2[k] + t*t*t*b[k]
	}
	return [2]float32{mix(0), mix(1)}
}

// trace 沿连线每隔几像素取一点，用来判断名称有没有压在线上。
func (p plan) trace(rt route) [][2]float32 {
	var out [][2]float32
	for k := range len(rt.pts) - 1 {
		a, b := rt.pts[k], rt.pts[k+1]
		n := int((absf(b[0]-a[0])+absf(b[1]-a[1]))/traceStep) + 1
		for i := range n + 1 {
			out = append(out, p.along(rt, k, float32(i)/float32(n)))
		}
	}
	return out
}

// placeLabels 依次为各条连线的名称选位；sizes 为名称大小，宽度为 0 表示没有名称。
// 名称不压模块、别的名称和别的连线；spare 为图左右两侧还能借用的空白。
// 实在没有空位的名称不画（宽度为 0），点选模块时仍能在说明里看到。
func (p plan) placeLabels(sizes []size, spare float32) []ui.Rect {
	traces := make([][][2]float32, len(p.routes))
	for i, rt := range p.routes {
		traces[i] = p.trace(rt)
	}
	out := make([]ui.Rect, len(p.routes))
	for i, sz := range sizes {
		if sz.w <= 0 || len(p.routes[i].pts) < 2 {
			continue
		}
		cost := func(r ui.Rect) float32 {
			sum := 4 * (r.W*r.H - overlapArea(r, ui.Rect{X: -spare, W: p.w + 2*spare, H: p.h}))
			// 不盖住自己的箭头，否则看不出方向。
			tip := p.routes[i].pts[len(p.routes[i].pts)-1]
			sum += overlapArea(r, grow(ui.Rect{X: tip[0], Y: tip[1]}, linkHead+tipAir))
			for _, o := range p.boxes {
				sum += overlapArea(r, grow(o, boxAir))
			}
			for k, o := range out[:i] {
				if sizes[k].w > 0 {
					// 两条分支的名称贴在一起会读成一句话，之间也要留空。
					sum += overlapArea(r, grow(o, labelAir))
				}
			}
			for k, pts := range traces {
				if k != i {
					sum += crossedCost * float32(hits(pts, r))
				}
			}
			return sum
		}
		spot := p.labelSpot(p.routes[i], sz, cost)
		if !slices.ContainsFunc(p.boxes, func(o ui.Rect) bool { return overlapArea(spot, o) > 0 }) {
			out[i] = spot
		}
	}
	return out
}

func grow(r ui.Rect, by float32) ui.Rect {
	return ui.Rect{X: r.X - by, Y: r.Y - by, W: r.W + 2*by, H: r.H + 2*by}
}

// hits 返回落在矩形里的点数。
func hits(pts [][2]float32, r ui.Rect) int {
	n := 0
	for _, pt := range pts {
		if pt[0] > r.X && pt[0] < r.X+r.W && pt[1] > r.Y && pt[1] < r.Y+r.H {
			n++
		}
	}
	return n
}

// labelSpot 为一个名称挑代价最小的位置：先看线上，再看线旁；跨过几层的长线，后几段往往更空。
func (p plan) labelSpot(rt route, sz size, cost func(ui.Rect) float32) ui.Rect {
	best, bestCost := ui.Rect{}, float32(-1)
	try := func(x, y, extra float32) {
		r := ui.Rect{X: x - sz.w/2, Y: y - sz.h/2, W: sz.w, H: sz.h}
		if sum := cost(r) + extra; bestCost < 0 || sum < bestCost {
			best, bestCost = r, sum
		}
	}
	first, last := 0, len(rt.pts)-2
	if rt.loop {
		first, last = 1, 1
	}
	for k := first; k <= last; k++ {
		for rank, t := range []float32{0.5, 0.4, 0.6, 0.3, 0.7} {
			c, extra := p.along(rt, k, t), float32(rank)+12*float32(min(k-first, 1))
			try(c[0], c[1], extra)
			if p.down {
				try(c[0]+sz.w/2+4, c[1], extra+8)
				try(c[0]-sz.w/2-4, c[1], extra+8)
				if rt.flat && t == 0.5 { // 两个模块紧挨着，名称放到它们的上方或下方
					reach := p.reach(c)
					try(c[0], c[1]-reach-sz.h/2-boxAir, extra+16)
					try(c[0], c[1]+reach+sz.h/2+boxAir, extra+16)
				}
			} else {
				try(c[0], c[1]-sz.h/2-3, extra+8)
				try(c[0], c[1]+sz.h/2+3, extra+8)
			}
		}
	}
	return best
}

// reach 返回与给定点同一排的模块，离这一点上下最远伸出多少。
func (p plan) reach(at [2]float32) float32 {
	far := float32(0)
	for _, b := range p.boxes {
		if at[1] > b.Y && at[1] < b.Y+b.H {
			far = max(far, at[1]-b.Y, b.Y+b.H-at[1])
		}
	}
	return far
}
