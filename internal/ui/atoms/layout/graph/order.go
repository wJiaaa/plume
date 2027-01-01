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
	// 边写边画时每多一行就要重建一遍，所以连同里面的切片一起沿用上次的空间。
	a.cells, a.rows = a.cells[:0], slices.Grow(a.rows[:0], depth)[:depth]
	for r := range a.rows {
		a.rows[r] = a.rows[r][:0]
	}
	add := func(c cell) int {
		c.prev, c.next = a.spareLinks()
		a.cells = append(a.cells, c)
		a.rows[c.row] = append(a.rows[c.row], len(a.cells)-1)
		return len(a.cells) - 1
	}
	for i, n := range a.g.Nodes {
		c := cell{node: i, row: a.layer[i], group: n.Group, low: n.W / 2, high: n.W / 2}
		if !a.opt.Down {
			c.low, c.high = n.H/2, n.H/2
		}
		if a.seat != nil {
			c.low = max(c.low, a.labelReach(i))
			c.high = max(c.high, c.low)
		}
		if a.away(i) {
			c.prev, c.next = a.spareLinks()
			a.cells = append(a.cells, c) // 占住编号，不排进层里
			continue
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
			c.high = max(c.high, a.wide(l.From)/2+a.selfReach(l, loops[l.From])+a.across(l.Label)/2)
			loops[l.From]++
		}
	}
	for g := 1; g < len(a.g.Groups); g++ {
		a.holdPlace(g, add)
	}
	if a.seat != nil {
		a.nestAll(a.bySeat())
		return
	}
	a.turn = make([]int, len(a.g.Groups))
	for g := range a.turn {
		a.turn[g] = g
	}
	if a.grouped() {
		a.nestAll(a.ranks())
	}
}

// spareLinks 取出下一格上次用过的空间。
func (a *arranger) spareLinks() (prev, next []int) {
	n := len(a.cells)
	if n == cap(a.cells) {
		return nil, nil
	}
	old := a.cells[:n+1][n]
	return old.prev[:0], old.next[:0]
}

// wide 返回节点在层内方向上的大小。
func (a *arranger) wide(node int) float32 { return a.across(a.g.Nodes[node].Size) }

// labelReach 返回连到节点的线带着名称时，节点两侧各要留多宽。图会长大时不能等挤了再把所有间距放宽，
// 那样会让整张图一起挪；所以谁带着名称来，谁就先占好地方。
func (a *arranger) labelReach(node int) float32 {
	const slant = 1.2 // 名称放在线的中段，那里两条线还没有完全分开
	reach := float32(0)
	for i, l := range a.g.Links {
		if a.opt.Down && l.To == node && len(a.ways[i].mid) == 0 {
			reach = max(reach, l.Label.W/2*slant)
		}
	}
	return reach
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
	if a.seat != nil && a.opt.Down && len(w.mid) > 0 && l.Label.W > 0 {
		// 名称放在离起点最近的一段，那一格要放得下它。
		first := &a.cells[w.mid[0]]
		first.low = max(first.low, l.Label.W/2+labelAir-laneGap)
		first.high = first.low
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
		if a.grouped() && a.seat == nil {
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
	if a.grouped() || a.seat != nil {
		a.nest(0, row, want)
		return
	}
	slices.SortStableFunc(row, func(x, y int) int { return cmp.Compare(want[x], want[y]) })
}

func (a *arranger) nestAll(want []float64) {
	for _, row := range a.rows {
		a.sortRow(row, want)
	}
}

// nested 是排一层时的一项：一格，或一整个下级分组。
type nested struct {
	key         float64
	group, turn int
	cells       []int
}

// nestRoom 是排次序用的空间，按先进后出取用；边写边画时要反复排很多遍，不能每次都重新申请。
type nestRoom struct {
	items []nested
	ints  []int
}

// nest 把 cells 按新次序排好写回原处：直属的格子和下一级分组按想去的位置排，每个分组占连续的一段，
// 并排的分组保持 turn 里的先后，这样上下几层拼起来才是一个完整的框，不会把别的节点圈进去。
// 节点有座次时同样保持先后，只有过道可以随意挪。
func (a *arranger) nest(group int, cells []int, want []float64) {
	room := a.room
	base, ints := len(room.items), len(room.ints)
	defer func() { room.items, room.ints = room.items[:base], room.ints[:ints] }()
	kept := 0 // 有几项要保持先后
	for i, c := range cells {
		g := a.cells[c].group
		if g == group {
			it := nested{key: want[c], cells: cells[i : i+1 : i+1]}
			if node := a.cells[c].node; node >= 0 && a.seat != nil {
				it.turn = a.seat[node]
				kept++
			}
			room.items = append(room.items, it)
			continue
		}
		for a.g.Groups[g].Parent != group {
			g = a.g.Groups[g].Parent
		}
		if k := slices.IndexFunc(room.items[base:], func(it nested) bool { return it.group == g }); k >= 0 {
			it := &room.items[base+k]
			it.cells = append(it.cells, c)
			continue
		}
		room.items = append(room.items, nested{group: g, turn: a.turn[g], cells: cells[i : i+1 : i+1]})
		kept++
	}
	items := room.items[base:len(room.items):len(room.items)]
	for i := range items {
		if it := items[i]; it.group != 0 && len(it.cells) > 1 {
			a.nest(it.group, it.cells, want)
		}
	}
	if kept > 0 {
		a.keepTurns(items, want)
	}
	slices.SortStableFunc(items, func(x, y nested) int { return cmp.Compare(x.key, y.key) })
	for _, it := range items {
		room.ints = append(room.ints, it.cells...)
	}
	copy(cells, room.ints[ints:])
}

// keepTurns 让分组和有座次的节点按先后排开：它们想去的位置与先后不符时，取最接近的折中。
func (a *arranger) keepTurns(items []nested, want []float64) {
	room := a.room
	base := len(room.ints)
	defer func() { room.ints = room.ints[:base] }()
	for i, it := range items {
		if it.group != 0 || a.seat != nil && a.cells[it.cells[0]].node >= 0 {
			room.ints = append(room.ints, i)
		}
	}
	slots := room.ints[base:]
	for i := 1; i < len(slots); i++ { // 一层没有几项，而且多半已经排好
		for k := i; k > 0 && items[slots[k]].turn < items[slots[k-1]].turn; k-- {
			items[slots[k]], items[slots[k-1]] = items[slots[k-1]], items[slots[k]]
		}
	}
	for i, k := range slots {
		items[k].key = mean(want, items[k].cells)
		// 与前面的次序冲突时，连同前面冲突的一起取平均，直到整体不降。
		from, sum := i, items[k].key
		for from > 0 && items[slots[from-1]].key > sum/float64(i-from+1) {
			from--
			sum += items[slots[from]].key
		}
		for _, m := range slots[from : i+1] {
			items[m].key = sum / float64(i-from+1)
		}
	}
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

// neighborGroups 列出同一个外框里、占着同一层、先后相邻的分组，逐对试着对调；座次已经定下时一对也没有。
func (a *arranger) neighborGroups() [][2]int {
	if a.seat != nil {
		return nil
	}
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
				seated := a.seat != nil && a.cells[x].node >= 0 && a.cells[y].node >= 0
				if seated || a.cells[x].group != a.cells[y].group || a.pairCrossings(rank, x, y) <= a.pairCrossings(rank, y, x) {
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
