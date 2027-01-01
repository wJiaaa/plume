// labels.go 给连线的名称选位：不压节点、别的名称和别的连线，也不盖住自己的箭头。
package graph

import "slices"

const (
	labelAir    = float32(6) // 两个名称之间至少留的空
	boxAir      = float32(5) // 名称与节点之间至少留的空
	tipAir      = float32(9) // 名称与自己的箭头尖之间至少留的空
	traceStep   = float32(5)
	crossedCost = float32(30) // 名称每压住别的连线一点的代价
	pressedCost = 1000        // 压住节点或别的名称，抵得上压住这么多条连线
	maxSegments = 8           // 很长的线只看前面这么多段，名称离起点太远也认不出是谁的
)

// PlaceLabels 依次给各条连线的名称选位，没有名称的为零。spare 是图左右两侧还能借用的空白，avoid 是另外不能压住的地方。
// crowded 说明有多挤：压住节点或别的名称的最要紧，其次是压住别的连线；都没有时为 0。
func (p Plan) PlaceLabels(spare float32, avoid ...Rect) (spots []Rect, crowded int) {
	if !slices.ContainsFunc(p.labels, func(l Size) bool { return l.W > 0 }) {
		return make([]Rect, len(p.Routes)), 0
	}
	ink := make(inkGrid)
	for i, rt := range p.Routes {
		ink.add(i, p.Trace(rt))
	}
	// 先尽量放在线的正中；一个节点分出好几条线时正中挤在一起，改成靠近终点，那里线已经散开了。
	spots, crowded = p.placeAlong([]float32{0.5, 0.4, 0.6, 0.3, 0.7}, ink, spare, avoid)
	if crowded > 0 {
		if late, n := p.placeAlong([]float32{0.7, 0.65, 0.6, 0.55, 0.5, 0.4, 0.3}, ink, spare, avoid); n < crowded {
			return late, n
		}
	}
	return spots, crowded
}

// placeAlong 按 stops 的次序在每段线上依次试着放。
func (p Plan) placeAlong(stops []float32, ink inkGrid, spare float32, avoid []Rect) (spots []Rect, crowded int) {
	spots = make([]Rect, len(p.Routes))
	page := Rect{X: -spare, W: p.W + 2*spare, H: p.H}
	for i, sz := range p.labels {
		if sz.W <= 0 || len(p.Routes[i].Pts) < 2 {
			continue
		}
		cost := func(r Rect) float32 {
			sum := 4 * (r.W*r.H - overlap(r, page))
			// 不盖住自己的箭头，否则看不出方向。
			tip := p.Routes[i].Pts[len(p.Routes[i].Pts)-1]
			sum += overlap(r, grow(Rect{X: tip[0], Y: tip[1]}, tipAir))
			for _, o := range p.Boxes {
				sum += overlap(r, grow(o, boxAir))
			}
			for _, o := range avoid {
				sum += overlap(r, o)
			}
			for k, o := range spots[:i] {
				if p.labels[k].W > 0 {
					// 两条分支的名称贴在一起会读成一句话，之间也要留空。
					sum += overlap(r, grow(o, labelAir))
				}
			}
			marks, _ := ink.others(i, r)
			return sum + crossedCost*float32(marks)
		}
		spots[i] = p.labelSpot(p.Routes[i], sz, stops, cost)
		pressed := func(o Rect) bool { return overlap(spots[i], o) > 0 }
		if slices.ContainsFunc(p.Boxes, pressed) || slices.ContainsFunc(spots[:i], pressed) {
			crowded += pressedCost
		}
		_, links := ink.others(i, spots[i])
		crowded += links
	}
	return spots, crowded
}

// inkGrid 把连线上的点按方格存放，查一小块地方压着哪些线时不必看遍整张图。
type inkGrid map[[2]int][]inkMark

type inkMark struct {
	link int
	at   [2]float32
}

const inkCell = float32(64)

func (g inkGrid) add(link int, pts [][2]float32) {
	for _, pt := range pts {
		key := [2]int{int(pt[0] / inkCell), int(pt[1] / inkCell)}
		g[key] = append(g[key], inkMark{link, pt})
	}
}

// others 数出矩形里有多少个点属于 link 以外的连线，以及它们来自几条线。
func (g inkGrid) others(link int, r Rect) (marks, links int) {
	var seen []int
	for x := int((r.X - 1) / inkCell); x <= int((r.X+r.W)/inkCell); x++ {
		for y := int((r.Y - 1) / inkCell); y <= int((r.Y+r.H)/inkCell); y++ {
			for _, m := range g[[2]int{x, y}] {
				if m.link == link || !holdsPoint(r, m.at) {
					continue
				}
				marks++
				if !slices.Contains(seen, m.link) {
					seen = append(seen, m.link)
				}
			}
		}
	}
	return marks, len(seen)
}

func holdsPoint(r Rect, pt [2]float32) bool {
	return pt[0] > r.X && pt[0] < r.X+r.W && pt[1] > r.Y && pt[1] < r.Y+r.H
}

func overlap(a, b Rect) float32 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	return w * h
}

func grow(r Rect, by float32) Rect {
	return Rect{X: r.X - by, Y: r.Y - by, W: r.W + 2*by, H: r.H + 2*by}
}

// hits 返回落在矩形里的点数。
func hits(pts [][2]float32, r Rect) int {
	n := 0
	for _, pt := range pts {
		if holdsPoint(r, pt) {
			n++
		}
	}
	return n
}

// labelSpot 为一个名称挑代价最小的位置：先看线上，再看线旁；跨过几层的长线，后几段往往更空。
func (p Plan) labelSpot(rt Route, sz Size, stops []float32, cost func(Rect) float32) Rect {
	best, bestCost := Rect{}, float32(-1)
	try := func(x, y, extra float32) {
		if bestCost >= 0 && extra >= bestCost { // 代价不会是负的，已经不可能更好
			return
		}
		r := Rect{X: x - sz.W/2, Y: y - sz.H/2, W: sz.W, H: sz.H}
		if sum := cost(r) + extra; bestCost < 0 || sum < bestCost {
			best, bestCost = r, sum
		}
	}
	first, last := rt.stem[0], len(rt.Pts)-2-rt.stem[1]
	if rt.Loop {
		first, last = 1, 1
	}
	for k := first; k <= min(last, first+maxSegments); k++ {
		for rank, t := range stops {
			c, extra := p.along(rt, k, t), float32(rank)+12*float32(min(k-first, 1))
			try(c[0], c[1], extra)
			if p.Down {
				try(c[0]+sz.W/2+4, c[1], extra+8)
				try(c[0]-sz.W/2-4, c[1], extra+8)
				if rt.Flat && t == 0.5 { // 两个节点紧挨着，名称放到它们的上方或下方
					reach := p.reach(c)
					try(c[0], c[1]-reach-sz.H/2-boxAir, extra+16)
					try(c[0], c[1]+reach+sz.H/2+boxAir, extra+16)
				}
			} else {
				try(c[0], c[1]-sz.H/2-3, extra+8)
				try(c[0], c[1]+sz.H/2+3, extra+8)
			}
		}
	}
	return best
}

// reach 返回与给定点同一排的节点，离这一点上下最远伸出多少。
func (p Plan) reach(at [2]float32) float32 {
	far := float32(0)
	for _, b := range p.Boxes {
		if at[1] > b.Y && at[1] < b.Y+b.H {
			far = max(far, at[1]-b.Y, b.Y+b.H-at[1])
		}
	}
	return far
}
