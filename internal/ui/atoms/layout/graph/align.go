// align.go 定下每格在层内方向的位置：尽量对齐相连的格子，同时保持次序、最小间距和分组外框的范围。
package graph

import (
	"math"
	"slices"
)

const alignSweeps = 10

// alignRows 让每格尽量对齐相连格子的平均位置。
func (a *arranger) alignRows() {
	a.buildFences()
	settle := func(row []int, want []float64) {
		if len(row) == 0 {
			return
		}
		offset := make([]float64, len(row))
		for i := 1; i < len(row); i++ {
			offset[i] = offset[i-1] + float64(a.apart(row[i-1], row[i]))
		}
		for i := range want {
			want[i] -= offset[i]
		}
		for i, v := range isotonic(want) {
			a.cells[row[i]].pos = float32(v + offset[i])
		}
	}
	for _, row := range a.rows {
		settle(row, make([]float64, len(row)))
	}
	a.fenceIn()
	for sweep := range alignSweeps {
		centers := a.groupCenters()
		for k := range a.rows {
			row := a.rows[k]
			if sweep%2 == 1 {
				row = a.rows[len(a.rows)-1-k]
			}
			want := make([]float64, len(row))
			for i, c := range row {
				want[i] = a.wish(c, centers)
			}
			settle(row, want)
		}
		a.fenceIn()
	}
	if len(a.cells) <= bigGraph {
		a.straighten()
	}
	if a.widenTitles() {
		a.buildFences()
		a.fenceIn()
	}
}

// wish 返回一格最想去的位置：相连格子的平均位置；替分组占位的格子跟着分组的成员走。
func (a *arranger) wish(c int, centers []float64) float64 {
	cur := a.cells[c]
	if n := len(cur.prev) + len(cur.next); n > 0 {
		sum := 0.0
		for _, near := range [][]int{cur.prev, cur.next} {
			for _, o := range near {
				sum += float64(a.cells[o].pos)
			}
		}
		return sum / float64(n)
	}
	if cur.node < 0 && centers != nil {
		return centers[cur.group]
	}
	return float64(cur.pos)
}

// groupCenters 返回各分组成员的平均位置。
func (a *arranger) groupCenters() []float64 {
	if !a.grouped() {
		return nil
	}
	sum, n := make([]float64, len(a.g.Groups)), make([]float64, len(a.g.Groups))
	for i, node := range a.g.Nodes {
		for g := node.Group; g != 0; g = a.g.Groups[g].Parent {
			sum[g], n[g] = sum[g]+float64(a.cells[i].pos), n[g]+1
		}
	}
	for g := range sum {
		sum[g] /= max(1, n[g])
	}
	return sum
}

// apart 返回同一层相邻两格的中心至少相隔多远；隔着分组外框时，每个外框都要占地方。
func (a *arranger) apart(x, y int) float32 {
	cx, cy := a.cells[x], a.cells[y]
	gap := a.beside(x, y)
	if top := a.common(cx.group, cy.group); cx.group != cy.group {
		gap = a.air()
		for g := cx.group; g != top; g = a.g.Groups[g].Parent {
			gap += a.far[g]
		}
		for g := cy.group; g != top; g = a.g.Groups[g].Parent {
			gap += a.near[g]
		}
	}
	return cx.high + gap + cy.low
}

// beside 返回同一个分组里相邻两格之间的间距。图会长大时过道两边窄一些，中间插进一条线时别的节点少挪一点。
func (a *arranger) beside(x, y int) float32 {
	if a.seat != nil && (a.cells[x].node < 0 || a.cells[y].node < 0) {
		return min(laneGap, a.opt.NodeGap)
	}
	return a.opt.NodeGap
}

// air 返回分组外框与外面的东西隔开多远。
func (a *arranger) air() float32 { return max(groupAir, a.opt.NodeGap/2) }

// straighten 把一对一相连的一串格子（以及长连线经过的过道）摆到同一条直线上，前提是不挤到同层的邻居。
func (a *arranger) straighten() {
	var runs [][]int
	for c, cur := range a.cells {
		if cur.node < 0 || len(cur.prev) > 0 && a.single(cur.prev[0], c) {
			continue
		}
		run := []int{c}
		for at := c; len(a.cells[at].next) > 0 && a.single(at, a.cells[at].next[0]); at = a.cells[at].next[0] {
			run = append(run, a.cells[at].next[0])
		}
		runs = append(runs, run)
	}
	for _, w := range a.ways {
		if len(w.mid) > 1 {
			runs = append(runs, w.mid)
		}
	}
	for range 2 { // 过道让开后，节点还能再靠拢一次
		for _, run := range runs {
			a.lineUp(run)
		}
	}
}

// single 报告相邻两层的两个节点是否只与对方相连。
func (a *arranger) single(upper, lower int) bool {
	other := func(cells []int, only int) bool {
		return slices.ContainsFunc(cells, func(c int) bool { return c != only })
	}
	up, low := a.cells[upper], a.cells[lower]
	return up.node >= 0 && low.node >= 0 && !other(up.next, lower) && !other(low.prev, upper)
}

func (a *arranger) lineUp(run []int) {
	if len(run) < 2 {
		return
	}
	sum, lo, hi := float32(0), float32(math.Inf(-1)), float32(math.Inf(1))
	free := a.slack()
	for _, c := range run {
		sum += a.cells[c].pos
		from, to := free.room(c)
		lo, hi = max(lo, from), min(hi, to)
	}
	if lo > hi {
		return
	}
	at := min(hi, max(lo, sum/float32(len(run))))
	was := make([]float32, len(run))
	for i, c := range run {
		was[i], a.cells[c].pos = a.cells[c].pos, at
	}
	if !a.grouped() {
		return
	}
	// 上面逐格算范围时别的格子都当作不动；分组里外的两格一起挪可能互相挤到，挤到了就放回去。
	free = a.slack()
	const still = 0.01
	if slices.ContainsFunc(run, func(c int) bool {
		from, to := free.room(c)
		return at < from-still || at > to+still
	}) {
		for i, c := range run {
			a.cells[c].pos = was[i]
		}
	}
}

// widenTitles 给放不下标题的分组外框加宽两侧的留白；有加宽的返回真，位置要重新排开。
func (a *arranger) widenTitles() (widened bool) {
	if !a.grouped() || !a.opt.Down {
		return false
	}
	low, high := a.borders()
	for g := len(a.g.Groups) - 1; g > 0; g-- {
		if a.first[g] > a.last[g] {
			continue
		}
		if short := a.g.Groups[g].MinW - (high[g] - low[g]); short > 0 {
			a.near[g] += short / 2
			a.far[g] += short / 2
			widened = true
		}
	}
	return widened
}

// isotonic 返回与目标最接近（平方和最小）的不降序列，用于在保持次序的前提下排开位置。
func isotonic(want []float64) []float64 {
	type pool struct {
		sum float64
		n   int
	}
	var pools []pool
	for _, v := range want {
		pools = append(pools, pool{v, 1})
		for len(pools) > 1 {
			a, b := pools[len(pools)-2], pools[len(pools)-1]
			if a.sum/float64(a.n) <= b.sum/float64(b.n) {
				break
			}
			pools = append(pools[:len(pools)-2], pool{a.sum + b.sum, a.n + b.n})
		}
	}
	out := make([]float64, 0, len(want))
	for _, p := range pools {
		for range p.n {
			out = append(out, p.sum/float64(p.n))
		}
	}
	return out
}
