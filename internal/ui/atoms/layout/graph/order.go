// order.go 安排每一层里的先后：给跨层的连线留过道，反复按相邻层的平均位置重排，再逐对对调，直到交叉不再减少。
package graph

import (
	"cmp"
	"slices"
)

const (
	orderSweeps = 6
	swapRounds  = 8
	maxSwapped  = 24   // 并排分组超过这么多时，不再逐对试着对调
	bigGraph    = 4000 // 格子超过这么多时只粗排，省去逐对尝试，免得卡住界面
)

func (a *arranger) buildCells() {
	depth := 0
	for _, l := range a.layer {
		depth = max(depth, l+1)
	}
	a.cells, a.rows = a.cells[:0], make([][]int, depth)
	add := func(c cell) int {
		a.cells = append(a.cells, c)
		a.rows[c.row] = append(a.rows[c.row], len(a.cells)-1)
		return len(a.cells) - 1
	}
	for i, n := range a.g.Nodes {
		c := cell{node: i, row: a.layer[i], group: n.Group, low: n.W / 2, high: n.W / 2}
		if !a.opt.Down {
			c.low, c.high = n.H/2, n.H/2
		}
		add(c)
	}
	loops := make([]int, len(a.g.Nodes))
	for i, l := range a.g.Links {
		if w := &a.ways[i]; w.kind == wayChain {
			a.addChain(l, w, add)
		} else if w.kind == waySelf && !a.isGroup(l.From) {
			// 自己连自己的线绕在节点后侧，那一侧要多占些地方。
			c := &a.cells[l.From]
			c.high = max(c.high, c.low+a.selfReach(l, loops[l.From])+a.across(l.Label)/2)
			loops[l.From]++
		}
	}
	a.turn = make([]int, len(a.g.Groups))
	if a.grouped() {
		for g := 1; g < len(a.g.Groups); g++ {
			a.turn[g] = g
			a.holdPlace(g, add)
		}
		a.nestAll(a.ranks())
	}
}

// across 返回名称在层内方向上占多少。
func (a *arranger) across(label Size) float32 {
	if a.opt.Down {
		return label.W
	}
	return label.H
}

// selfReach 返回第 nth 条自己连自己的线离节点边缘多远；名称居中放在线上，线要离得够远才放得下，也不会盖住两端的符号。
func (a *arranger) selfReach(l Link, nth int) float32 {
	return max(loopReach, a.opt.Stem+max(loopRadius, a.across(l.Label)/2+boxAir)) + loopStep*float32(nth)
}

// addChain 给一条跨层的连线在途经的每一层留出过道，并把沿途相邻的格子连起来。
func (a *arranger) addChain(l Link, w *way, add func(cell) int) {
	upper, lower := l.From, l.To
	if w.step < 0 {
		upper, lower = lower, upper
	}
	_, top := a.span(upper)
	bottom, _ := a.span(lower)
	w.mid = nil
	above := a.endCells(upper, top)
	tie := func(below []int) {
		for _, u := range above {
			for _, v := range below {
				a.cells[u].next = append(a.cells[u].next, v)
				a.cells[v].prev = append(a.cells[v].prev, u)
			}
		}
		above = below
	}
	for row := top + 1; row < bottom; row++ {
		c := add(cell{node: -1, row: row, group: a.lane(a.home(upper), a.home(lower), row), low: routeWidth / 2, high: routeWidth / 2})
		w.mid = append(w.mid, c)
		tie([]int{c})
	}
	tie(a.endCells(lower, bottom))
	if w.step < 0 {
		slices.Reverse(w.mid)
	}
}

// endCells 返回连线一端对着的格子：节点自己，或分组在这一层的全部节点。
func (a *arranger) endCells(end, row int) []int {
	if !a.isGroup(end) {
		return []int{end}
	}
	return slices.DeleteFunc(a.nodesOf(end), func(i int) bool { return a.layer[i] != row })
}

// lane 返回连线经过某一层时走在哪个分组里：还没走出起点的分组就留在里面，已经到了终点分组的层就先进去。
// 与它无关的分组不在这条路上，过道自然落在那些外框之外。
func (a *arranger) lane(upper, lower, row int) int {
	top := a.common(upper, lower)
	for g := upper; g != top; g = a.g.Groups[g].Parent {
		if a.last[g] >= row {
			return g
		}
	}
	for g := lower; g != top; g = a.g.Groups[g].Parent {
		if a.first[g] <= row {
			return g
		}
	}
	return top
}

// holdPlace 在分组跨过却没有成员的层里占住位置，别的节点才知道该让到哪一侧。
func (a *arranger) holdPlace(g int, add func(cell) int) {
	for row := a.first[g]; row <= a.last[g]; row++ {
		if !slices.ContainsFunc(a.rows[row], func(c int) bool { return a.holds[g][a.cells[c].group] }) {
			add(cell{node: -1, row: row, group: g})
		}
	}
}

func (a *arranger) ranks() []float64 {
	rank := make([]float64, len(a.cells))
	for _, row := range a.rows {
		number(rank, row)
	}
	return rank
}

func number(rank []float64, row []int) {
	for i, c := range row {
		rank[c] = float64(i)
	}
}

// orderRows 反复按相邻层的平均次序重排每一层，保留交叉最少的一次。
func (a *arranger) orderRows() {
	best, bestTurn := cloneRows(a.rows), slices.Clone(a.turn)
	bestCross := a.crossings()
	keep := func() bool {
		n := a.crossings()
		if n >= bestCross {
			return false
		}
		best, bestTurn, bestCross = cloneRows(a.rows), slices.Clone(a.turn), n
		return true
	}
	sweeps := orderSweeps
	if len(a.cells) > bigGraph {
		sweeps = 2
	}
	for sweep := range sweeps {
		if a.grouped() {
			a.turnGroups()
		}
		a.sweep(sweep%2 == 1)
		keep()
	}
	if len(a.cells) <= bigGraph {
		a.rows, a.turn = cloneRows(best), slices.Clone(bestTurn)
		for _, pair := range a.neighborGroups() {
			a.turn[pair[0]], a.turn[pair[1]] = a.turn[pair[1]], a.turn[pair[0]]
			a.nestAll(a.ranks())
			a.sweep(false)
			a.sweep(true)
			if !keep() {
				a.rows, a.turn = cloneRows(best), slices.Clone(bestTurn)
			}
		}
		a.swapNeighbors()
		return
	}
	a.rows, a.turn = best, bestTurn
}

func cloneRows(rows [][]int) [][]int {
	out := make([][]int, len(rows))
	for i, r := range rows {
		out[i] = slices.Clone(r)
	}
	return out
}

// sweep 逐层重排一遍：up 为假时从前往后看上一层，为真时从后往前看下一层。
func (a *arranger) sweep(up bool) {
	rank := a.ranks()
	want := make([]float64, len(a.cells))
	for k := range a.rows {
		row := a.rows[k]
		if up {
			row = a.rows[len(a.rows)-1-k]
		}
		for _, c := range row {
			near := a.cells[c].prev
			if up {
				near = a.cells[c].next
			}
			want[c] = rank[c]
			if len(near) > 0 {
				want[c] = mean(rank, near)
			}
		}
		a.sortRow(row, want)
		number(rank, row)
	}
}

func mean(rank []float64, cells []int) float64 {
	sum := 0.0
	for _, c := range cells {
		sum += rank[c]
	}
	return sum / float64(len(cells))
}

func (a *arranger) sortRow(row []int, want []float64) {
	if a.grouped() {
		copy(row, a.nest(0, row, want))
		return
	}
	slices.SortStableFunc(row, func(x, y int) int { return cmp.Compare(want[x], want[y]) })
}

func (a *arranger) nestAll(want []float64) {
	for _, row := range a.rows {
		a.sortRow(row, want)
	}
}

// nest 返回 group 在这一层的格子的新次序：直属的格子和下一级分组按想去的位置排，每个分组占连续的一段，
// 并排的分组保持 turn 里的先后，这样上下几层拼起来才是一个完整的框，不会把别的节点圈进去。
func (a *arranger) nest(group int, cells []int, want []float64) []int {
	type item struct {
		key   float64
		group int
		cells []int
	}
	items := make([]item, 0, len(cells))
	var inner []int // items 里哪些是分组
	for i, c := range cells {
		g, one := a.cells[c].group, cells[i:i+1:i+1]
		if g == group {
			items = append(items, item{key: want[c], cells: one})
			continue
		}
		for a.g.Groups[g].Parent != group {
			g = a.g.Groups[g].Parent
		}
		if k := slices.IndexFunc(inner, func(k int) bool { return items[k].group == g }); k >= 0 {
			items[inner[k]].cells = append(items[inner[k]].cells, c)
			continue
		}
		inner = append(inner, len(items))
		items = append(items, item{group: g, cells: one})
	}
	if len(inner) > 0 {
		groups := make([]item, len(inner))
		for i, k := range inner {
			groups[i] = items[k]
			groups[i].cells = a.nest(groups[i].group, groups[i].cells, want)
		}
		slices.SortFunc(groups, func(x, y item) int { return cmp.Compare(a.turn[x.group], a.turn[y.group]) })
		keys := make([]float64, len(groups))
		for i, g := range groups {
			keys[i] = mean(want, g.cells)
		}
		for i, key := range isotonic(keys) {
			groups[i].key = key
			items[inner[i]] = groups[i]
		}
	}
	slices.SortStableFunc(items, func(x, y item) int { return cmp.Compare(x.key, y.key) })
	out := make([]int, 0, len(cells))
	for _, it := range items {
		out = append(out, it.cells...)
	}
	return out
}

// turnGroups 按分组外面与它相连的格子的平均位置，重新决定并排分组的先后。
func (a *arranger) turnGroups() {
	place := make([]float64, len(a.cells)) // 在自己那一层的相对位置，0–1
	for _, row := range a.rows {
		for i, c := range row {
			place[c] = (float64(i) + 0.5) / float64(len(row))
		}
	}
	type tally struct {
		sum float64
		n   int
	}
	outside, own := make([]tally, len(a.g.Groups)), make([]tally, len(a.g.Groups))
	for c, cur := range a.cells {
		for g := cur.group; g != 0; g = a.g.Groups[g].Parent {
			own[g] = tally{own[g].sum + place[c], own[g].n + 1}
			for _, near := range [][]int{cur.prev, cur.next} {
				for _, o := range near {
					if !a.holds[g][a.cells[o].group] {
						outside[g] = tally{outside[g].sum + place[o], outside[g].n + 1}
					}
				}
			}
		}
	}
	key := func(g int) float64 {
		t := outside[g]
		if t.n == 0 {
			t = own[g]
		}
		return t.sum / float64(max(1, t.n))
	}
	order := make([]int, len(a.g.Groups))
	for g := range order {
		order[g] = g
	}
	slices.SortStableFunc(order, func(x, y int) int {
		return cmp.Or(cmp.Compare(key(x), key(y)), cmp.Compare(a.turn[x], a.turn[y]))
	})
	for i, g := range order {
		a.turn[g] = i
	}
	a.nestAll(a.ranks())
}

// neighborGroups 列出同一个外框里、占着同一层、先后相邻的分组，逐对试着对调。
func (a *arranger) neighborGroups() [][2]int {
	order := make([]int, 0, len(a.g.Groups))
	for g := 1; g < len(a.g.Groups); g++ {
		if a.first[g] <= a.last[g] {
			order = append(order, g)
		}
	}
	slices.SortFunc(order, func(x, y int) int { return cmp.Compare(a.turn[x], a.turn[y]) })
	var out [][2]int
	for i, g := range order {
		for _, h := range order[i+1:] {
			if a.g.Groups[g].Parent == a.g.Groups[h].Parent && a.first[g] <= a.last[h] && a.first[h] <= a.last[g] {
				out = append(out, [2]int{g, h})
				break
			}
		}
	}
	return out[:min(len(out), maxSwapped)]
}

// swapNeighbors 逐对对调同一层里相邻的两格，只留下让交叉变少的。
func (a *arranger) swapNeighbors() {
	rank := a.ranks()
	for range swapRounds {
		changed := false
		for _, row := range a.rows {
			for i := 1; i < len(row); i++ {
				x, y := row[i-1], row[i]
				if a.cells[x].group != a.cells[y].group || a.pairCrossings(rank, x, y) <= a.pairCrossings(rank, y, x) {
					continue
				}
				row[i-1], row[i], changed = y, x, true
				rank[x], rank[y] = rank[y], rank[x]
			}
		}
		if !changed {
			return
		}
	}
}

// pairCrossings 返回 x 排在 y 前面时，两格各自的连线互相交叉的次数。
func (a *arranger) pairCrossings(rank []float64, x, y int) int {
	n := 0
	for _, near := range [][2][]int{{a.cells[x].prev, a.cells[y].prev}, {a.cells[x].next, a.cells[y].next}} {
		for _, p := range near[0] {
			for _, q := range near[1] {
				if rank[p] > rank[q] {
					n++
				}
			}
		}
	}
	return n
}

// crossings 统计相邻两层之间交叉的次数；连线从无关分组的框里横穿过去也算交叉。
func (a *arranger) crossings() int {
	rank, total := a.ranks(), 0
	for r := 1; r < len(a.rows); r++ {
		// 从左到右依次放进连线的下端，已经放进去、又落在右边的都与它交叉；用树状数组计数。
		tree, placed := make([]int, len(a.rows[r])+1), 0
		for _, x := range a.rows[r-1] {
			for _, y := range a.cells[x].next {
				before := 0
				for i := int(rank[y]) + 1; i > 0; i &= i - 1 {
					before += tree[i]
				}
				total += placed - before
			}
			for _, y := range a.cells[x].next {
				for i := int(rank[y]) + 1; i < len(tree); i += i & -i {
					tree[i]++
				}
				placed++
			}
		}
	}
	if a.grouped() && len(a.cells) <= bigGraph {
		total += a.trespasses(rank)
	}
	return total
}

// trespasses 数出两层之间有多少段连线从无关分组的一侧跳到另一侧，横穿它的框。
func (a *arranger) trespasses(rank []float64) int {
	n := 0
	at := func(row, g int) float64 {
		for _, c := range a.rows[row] {
			if a.holds[g][a.cells[c].group] {
				return rank[c]
			}
		}
		return 0
	}
	for g := 1; g < len(a.g.Groups); g++ {
		inside := a.holds[g]
		for r := a.first[g]; r < a.last[g]; r++ {
			here, there := at(r, g), at(r+1, g)
			for _, x := range a.rows[r] {
				if inside[a.cells[x].group] {
					continue
				}
				for _, y := range a.cells[x].next {
					if !inside[a.cells[y].group] && (rank[x] < here) != (rank[y] < there) {
						n += 2
					}
				}
			}
		}
	}
	return n
}
