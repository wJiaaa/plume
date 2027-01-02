// route.go 安排每条连线从哪里出发、经过哪些点、怎样到达，并把它换成可以直接画的笔画。
package graph

import (
	"cmp"
	"slices"
)

const (
	loopRadius = float32(9)
	sideDrop   = float32(4)  // 同层隔着别的节点时，线从下方绕过去多远
	selfSpread = float32(16) // 自己连自己的线，两端离侧边正中多远
)

// Route 是一条连线依次经过的点。Loop 为从侧面绕回的线，拐角是圆的；Flat 为同层相邻、直接横穿的线；
// 其余的线沿推进方向出发、沿推进方向到达，中间折成平滑的 S 形。
type Route struct {
	Pts        [][2]float32
	Loop, Flat bool

	stem [2]int // 开头和结尾各有几段是直的线头，名称不放在那里
}

func (a *arranger) routeLinks(out *Plan, f frame) {
	offsets := a.ports()
	loops, selves := 0, make(map[int]int)
	for i, l := range a.g.Links {
		if a.gone(l.From) || a.gone(l.To) {
			continue
		}
		switch a.ways[i].kind {
		case waySelf:
			out.Routes[i] = a.selfRoute(out, l, selves[l.From])
			selves[l.From]++
		case wayLoop:
			out.Routes[i] = a.loopRoute(out, f, l, loops)
			loops++
		case waySide:
			out.Routes[i] = a.sideRoute(out, l, offsets[i])
		default:
			out.Routes[i] = a.chainRoute(out, f, i, offsets[i])
		}
	}
	for i, rt := range out.Routes {
		for _, pt := range rt.Pts {
			out.W, out.H = max(out.W, pt[0]+1), max(out.H, pt[1]+1)
		}
		switch {
		case a.opt.Down && rt.Loop && a.g.Rows == nil:
			out.W = max(out.W, rt.Pts[1][0]+loopRoom(out.labels[i]))
		case !a.opt.Down && a.ways[i].kind == waySelf:
			out.H = max(out.H, rt.Pts[1][1]+out.labels[i].H/2)
		}
	}
}

// gone 报告连线的一端是不是没有成员的分组。
func (a *arranger) gone(end int) bool {
	first, last := a.span(end)
	return first > last
}

// loopRoom 返回竖着绕回的线两侧要留多宽，名称居中放在线上才放得下。
func loopRoom(label Size) float32 {
	if label.W <= 0 {
		return 0
	}
	return label.W/2 + 1
}

func (a *arranger) end(out *Plan, end int) Rect {
	if a.isGroup(end) {
		return out.Groups[end-len(a.g.Nodes)]
	}
	return out.Boxes[end]
}

// port 是一条连线在节点某一边上的出口：end 为 0 是起点、1 是终点；other 是对方，toward 是出来以后先往哪个位置去。
type port struct {
	link, end, other int
	toward           float32
}

// ports 返回每条连线两端离那条边的正中多远。没有要求分开出口时都从正中出发；
// 但两个节点之间有几条连线时会重叠成一条，一条出去、一条回来时会看成双向箭头，这样的边上仍要分开。
func (a *arranger) ports() [][2]float32 {
	out := make([][2]float32, len(a.g.Links))
	for node, both := range a.sidePorts(out) {
		for _, list := range both {
			gap := a.opt.PortGap
			if gap == 0 && tangled(list) {
				gap = twinGap
			}
			if gap == 0 || len(list) < 2 {
				continue
			}
			// 按去向从左到右排，各自的箭头不会叠在一起，出来的线也不会在门口交叉。
			slices.SortStableFunc(list, func(x, y port) int {
				return cmp.Or(cmp.Compare(x.toward, y.toward), cmp.Compare(a.backward(x.link), a.backward(y.link)))
			})
			gap = min(gap, a.wide(node)/float32(len(list)))
			middle := float32(len(list)-1) / 2
			if a.seat != nil && len(list) == 2 { // 先写的那条留在正中不动，后来的让开
				middle = 0
				if list[1].link < list[0].link {
					middle = 1
				}
			}
			for k, p := range list {
				out[p.link][p.end] = (float32(k) - middle) * gap
			}
		}
	}
	return out
}

func (a *arranger) backward(link int) int {
	return cmp.Compare(a.g.Links[link].From, a.g.Links[link].To)
}

// tangled 报告这条边上有没有去往同一个节点的几条线，或者有出有进。
func tangled(list []port) bool {
	for i, p := range list {
		if p.end != list[0].end || slices.ContainsFunc(list[:i], func(o port) bool { return o.other == p.other }) {
			return true
		}
	}
	return false
}

// sidePorts 列出每个节点前后两边各有哪些出口；同一层里横穿的线没有出口，成对时直接错开，写进 out。
func (a *arranger) sidePorts(out [][2]float32) [][2][]port {
	sides := make([][2][]port, len(a.g.Nodes))
	add := func(link, end, node, other, next, side int) {
		if !a.isGroup(node) {
			sides[node][side] = append(sides[node][side], port{link, end, other, a.cells[next].pos})
		}
	}
	for i, l := range a.g.Links {
		w := a.ways[i]
		if a.gone(l.From) || a.gone(l.To) {
			continue
		}
		if w.kind == waySide {
			if slices.ContainsFunc(a.g.Links, func(o Link) bool { return o.From == l.To && o.To == l.From }) {
				at := float32(a.backward(i)) * twinGap / 2
				out[i] = [2]float32{at, at}
			}
			continue
		}
		if w.kind != wayChain {
			continue
		}
		after := a.endCells(l.To, a.edgeRow(l.To, w.step < 0))[0]
		before := a.endCells(l.From, a.edgeRow(l.From, w.step > 0))[0]
		if n := len(w.mid); n > 0 {
			after, before = w.mid[0], w.mid[n-1]
		}
		leave, arrive := 1, 0
		if w.step < 0 {
			leave, arrive = 0, 1
		}
		add(i, 0, l.From, l.To, after, leave)
		add(i, 1, l.To, l.From, before, arrive)
	}
	return sides
}

func (a *arranger) chainRoute(out *Plan, f frame, i int, offset [2]float32) Route {
	l, w := a.g.Links[i], a.ways[i]
	edge := func(end int, leaving bool, offset float32) (cross, main float32) {
		low, high, near, far := a.sides(a.end(out, end))
		if leaving == (w.step > 0) {
			return (low+high)/2 + offset, far
		}
		return (low+high)/2 + offset, near
	}
	c0, m0 := edge(l.From, true, offset[0])
	c1, m1 := edge(l.To, false, offset[1])
	if len(w.mid) > 0 {
		c0 = a.groupDoor(out, i, l.From, l.To, c0, a.cells[w.mid[0]].pos+f.shift)
		c1 = a.groupDoor(out, i, l.To, l.From, c1, a.cells[w.mid[len(w.mid)-1]].pos+f.shift)
	} else {
		c0, c1 = a.groupDoor(out, i, l.From, l.To, c0, c1), a.groupDoor(out, i, l.To, l.From, c1, c0)
	}
	pts := [][2]float32{a.point(c0, m0)}
	for _, c := range w.mid {
		cur := a.cells[c]
		near, far := f.start[cur.row], f.start[cur.row]+f.deep[cur.row]
		if w.step < 0 {
			near, far = far, near
		}
		pts = append(pts, a.point(cur.pos+f.shift, near), a.point(cur.pos+f.shift, far))
	}
	rt := Route{Pts: append(pts, a.point(c1, m1))}
	// 节点比同层的矮时，线要先直着走出这一层再转弯，不然会从旁边高的节点身上切过去。
	// 一头加了直线，弯的那段就变了样，另一头要重新看一遍。
	fromRow, toRow := a.edgeRow(l.From, w.step > 0), a.edgeRow(l.To, w.step < 0)
	for range 2 {
		if rt.stem[0] == 0 {
			if at := a.clearOf(out, f, rt, 0, l, fromRow, m0, w.step); at != m0 {
				rt.Pts = slices.Insert(rt.Pts, 1, a.point(c0, at))
				rt.stem[0] = 1
			}
		}
		if rt.stem[1] == 0 {
			if at := a.clearOf(out, f, rt, len(rt.Pts)-2, l, toRow, m1, -w.step); at != m1 {
				rt.Pts = slices.Insert(rt.Pts, len(rt.Pts)-1, a.point(c1, at))
				rt.stem[1] = 1
			}
		}
	}
	return rt
}

// groupDoor 返回连着整个分组的线从外框的哪里进出：框很宽，正对着线的另一头 facing 最近，不必都挤到正中。
// 连着节点的一端原样返回 at。
func (a *arranger) groupDoor(out *Plan, link, end, other int, at, facing float32) float32 {
	if !a.isGroup(end) {
		return at
	}
	const aside = 2 * twinGap
	low, high, _, _ := a.sides(a.end(out, end))
	// 另一头还连着别处的线时要错开一些，否则会和从框里直接连过去的线重叠成一条。
	for i, l := range a.g.Links {
		if i != link && len(a.ways[link].mid) == 0 && (l.From == other && l.To != end || l.To == other && l.From != end) {
			if facing < (low+high)/2 {
				facing += aside
			} else {
				facing -= aside
			}
			break
		}
	}
	room := min(groupAir, (high-low)/2)
	return min(high-room, max(low+room, facing))
}

// edgeRow 返回连线一端贴着哪一层；连着分组时是它的最后一层或第一层。
func (a *arranger) edgeRow(end int, last bool) int {
	first, bottom := a.span(end)
	if last {
		return bottom
	}
	return first
}

// clearOf 返回线头要直着走到哪里才转弯；step 是离开节点的方向。返回值等于 at 表示不用留直线。
func (a *arranger) clearOf(out *Plan, f frame, rt Route, seg int, l Link, row int, at float32, step int) float32 {
	border := f.start[row]
	if step > 0 {
		border += f.deep[row]
	}
	farther := func(x, y float32) float32 {
		if step > 0 {
			return max(x, y)
		}
		return min(x, y)
	}
	if a.opt.Stem > 0 {
		return farther(at+float32(step)*a.opt.Stem, border)
	}
	if farther(at, border) == at || !a.grazes(out, rt, seg, l, row) {
		return at
	}
	return border
}

// grazes 报告连线的第 seg 段有没有碰到这一层里别的节点。
func (a *arranger) grazes(out *Plan, rt Route, seg int, l Link, row int) bool {
	const near = 3 // 贴得太近也算碰到
	pts := out.traceSegment(nil, rt, seg)
	return slices.ContainsFunc(a.rows[row], func(c int) bool {
		node := a.cells[c].node
		return node >= 0 && node != l.From && node != l.To && hits(pts, grow(out.Boxes[node], near)) > 0
	})
}

// sideRoute 连接同一层的两个节点；中间隔着别的节点时从下方绕过去。
func (a *arranger) sideRoute(out *Plan, l Link, offset [2]float32) Route {
	low0, high0, near0, far0 := a.sides(a.end(out, l.From))
	low1, high1, near1, far1 := a.sides(a.end(out, l.To))
	main := (max(near0, near1)+min(far0, far1))/2 + offset[0]
	between := func(low, high float32) bool {
		return slices.ContainsFunc(out.Boxes, func(b Rect) bool {
			x0, x1, y0, y1 := a.sides(b)
			return x0 >= low && x1 <= high && y0 < main && y1 > main
		})
	}
	switch {
	case high0 <= low1 && !between(high0, low1):
		return Route{Pts: [][2]float32{a.point(high0, main), a.point(low1, main)}, Flat: true}
	case high1 <= low0 && !between(high1, low0):
		return Route{Pts: [][2]float32{a.point(low0, main), a.point(high1, main)}, Flat: true}
	}
	drop := max(far0, far1) + a.opt.Band.Pad/2 + sideDrop
	x0, x1 := (low0+high0)/2+offset[0], (low1+high1)/2+offset[1]
	return Route{Loop: true, Pts: [][2]float32{a.point(x0, far0), a.point(x0, drop), a.point(x1, drop), a.point(x1, far1)}}
}

// loopRoute 让回头的连线从侧面绕回，不与往前走的连线重叠。
func (a *arranger) loopRoute(out *Plan, f frame, l Link, nth int) Route {
	first, last := min(a.layer[l.From], a.layer[l.To]), max(a.layer[l.From], a.layer[l.To])
	reach := float32(0)
	for _, c := range a.cells {
		if c.row >= first && c.row <= last {
			reach = max(reach, c.pos+c.high+f.shift)
		}
	}
	for g := 1; g < len(a.g.Groups); g++ {
		if _, high, _, _ := a.sides(out.Groups[g]); a.first[g] <= last && a.last[g] >= first {
			reach = max(reach, high)
		}
	}
	room := loopReach
	if a.opt.Down {
		room = max(room, loopRoom(l.Label))
	}
	reach += room + loopStep*float32(nth)
	_, high0, near0, far0 := a.sides(out.Boxes[l.From])
	_, high1, near1, far1 := a.sides(out.Boxes[l.To])
	m0, m1 := (near0+far0)/2, (near1+far1)/2
	return Route{Loop: true, Pts: [][2]float32{a.point(high0, m0), a.point(reach, m0), a.point(reach, m1), a.point(high1, m1)}}
}

func (a *arranger) selfRoute(out *Plan, l Link, nth int) Route {
	_, high, near, far := a.sides(a.end(out, l.From))
	mid, half := (near+far)/2, (far-near)/2
	spread := min(half*0.5+float32(nth)*half*0.2, selfSpread*(1+0.6*float32(nth)))
	reach := high + a.selfReach(l, nth)
	return Route{Loop: true, Pts: [][2]float32{
		a.point(high, mid-spread), a.point(reach, mid-spread), a.point(reach, mid+spread), a.point(high, mid+spread),
	}}
}

// controls 返回一段连线的两个控制点：沿推进方向出发、沿推进方向到达，折成平滑的 S 形。
func (p Plan) controls(a, b [2]float32) (c1, c2 [2]float32) {
	if p.Down {
		mid := (a[1] + b[1]) / 2
		return [2]float32{a[0], mid}, [2]float32{b[0], mid}
	}
	mid := (a[0] + b[0]) / 2
	return [2]float32{mid, a[1]}, [2]float32{mid, b[1]}
}

// along 返回连线第 k 段上的一点，t 从 0 到 1。
func (p Plan) along(rt Route, k int, t float32) [2]float32 {
	a, b := rt.Pts[k], rt.Pts[k+1]
	if rt.Loop || rt.Flat {
		return [2]float32{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t}
	}
	c1, c2 := p.controls(a, b)
	u := 1 - t
	mix := func(k int) float32 {
		return u*u*u*a[k] + 3*u*u*t*c1[k] + 3*u*t*t*c2[k] + t*t*t*b[k]
	}
	return [2]float32{mix(0), mix(1)}
}

// Trace 沿连线每隔几像素取一点，用来判断有没有东西压在线上。
func (p Plan) Trace(rt Route) [][2]float32 {
	var out [][2]float32
	for k := range len(rt.Pts) - 1 {
		out = p.traceSegment(out, rt, k)
	}
	return out
}

func (p Plan) traceSegment(out [][2]float32, rt Route, k int) [][2]float32 {
	a, b := rt.Pts[k], rt.Pts[k+1]
	n := int((absf(b[0]-a[0])+absf(b[1]-a[1]))/traceStep) + 1
	for i := range n + 1 {
		out = append(out, p.along(rt, k, float32(i)/float32(n)))
	}
	return out
}

// Heading 返回连线两端各自朝外的方向：tail 从起点指向外面，head 是到达终点时前进的方向。
func (p Plan) Heading(rt Route) (tail, head [2]float32) {
	n := len(rt.Pts)
	return p.toward(rt, rt.Pts[1], rt.Pts[0]), p.toward(rt, rt.Pts[n-2], rt.Pts[n-1])
}

func (p Plan) toward(rt Route, from, to [2]float32) [2]float32 {
	dx, dy := to[0]-from[0], to[1]-from[1]
	if !rt.Loop && !rt.Flat {
		if p.Down {
			dx = 0
		} else {
			dy = 0
		}
	}
	length := max(absf(dx), absf(dy), 0.001)
	return [2]float32{dx / length, dy / length}
}

// Stroke 是连线的一笔：Pts 只有一个点时是直线，两个点时是二次曲线，三个点时是三次曲线，最后一个点是终点。
type Stroke struct {
	N   int
	Pts [3][2]float32
}

// Curve 把连线换成从 start 开始的若干笔；tail、head 是两端各截短多少，截掉的部分留给箭头。
func (p Plan) Curve(rt Route, tail, head float32) (start [2]float32, strokes []Stroke) {
	n := len(rt.Pts)
	out, in := p.Heading(rt)
	back := func(pt, dir [2]float32, by float32) [2]float32 {
		return [2]float32{pt[0] - dir[0]*by, pt[1] - dir[1]*by}
	}
	start, end := back(rt.Pts[0], out, tail), back(rt.Pts[n-1], in, head)
	line := func(to [2]float32) { strokes = append(strokes, Stroke{1, [3][2]float32{to}}) }
	switch {
	case rt.Flat:
		line(end)
	case rt.Loop:
		for k := 1; k < n-1; k++ {
			from, next := rt.Pts[k-1], rt.Pts[k+1]
			if k == n-2 {
				next = end
			}
			turn, leave := roundCorner(from, rt.Pts[k], next)
			line(turn)
			strokes = append(strokes, Stroke{2, [3][2]float32{rt.Pts[k], leave}})
		}
		line(end)
	default:
		for k := 1; k < n; k++ {
			a, b := rt.Pts[k-1], rt.Pts[k]
			if k == 1 {
				a = start
			}
			if k == n-1 {
				b = end
			}
			c1, c2 := p.controls(a, b)
			strokes = append(strokes, Stroke{3, [3][2]float32{c1, c2, b}})
		}
	}
	return start, strokes
}

// roundCorner 返回从 a 走向 corner 再转向 b 时，圆角从哪里开始、到哪里结束。
func roundCorner(a, corner, b [2]float32) (in, out [2]float32) {
	toward := func(from, to [2]float32) [2]float32 {
		dx, dy := to[0]-from[0], to[1]-from[1]
		length := max(absf(dx), absf(dy))
		if length < 0.001 {
			return from
		}
		k := min(loopRadius, length/2) / length
		return [2]float32{from[0] + dx*k, from[1] + dy*k}
	}
	return toward(corner, a), toward(corner, b)
}

// Follow 返回两端各自挪开 from 与 to 之后的连线，中间的转折点按先后次序过渡。
func (r Route) Follow(from, to [2]float32) Route {
	if len(r.Pts) < 2 || from == to && from == [2]float32{} {
		return r
	}
	pts := make([][2]float32, len(r.Pts))
	for i, pt := range r.Pts {
		k := float32(i) / float32(len(r.Pts)-1)
		pts[i] = [2]float32{pt[0] + from[0] + (to[0]-from[0])*k, pt[1] + from[1] + (to[1]-from[1])*k}
	}
	r.Pts = pts
	return r
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
