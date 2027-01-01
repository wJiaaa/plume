// layers.go 决定每个节点在第几层：先找出回头的连线，其余连线都从前一层指向后一层。
package graph

import (
	"cmp"
	"math"
	"slices"
)

// maxPairs 限制把连着整个分组的线展开成节点之间的线后的总数。
const maxPairs = 1 << 16

// pair 是一条从节点到节点的连线；link 是它来自第几条连线。
type pair struct{ from, to, link int }

// pairs 把连着整个分组的线展开：连到分组等于连到里面每个节点，整组才会排在同一侧。
func (a *arranger) pairs() []pair {
	var out []pair
	for i, l := range a.g.Links {
		from, to := a.nodesOf(l.From), a.nodesOf(l.To)
		if len(out)+len(from)*len(to) > maxPairs {
			break
		}
		for _, u := range from {
			for _, v := range to {
				if u != v {
					out = append(out, pair{u, v, i})
				}
			}
		}
	}
	return out
}

func (a *arranger) assignLayers() {
	if a.g.Rows != nil {
		a.layer = a.g.Rows
		return
	}
	n := len(a.g.Nodes)
	a.layer = make([]int, n)
	pairs := a.onward // 逐条加入连线时，由调用方给好前面几条
	if pairs == nil {
		pairs = a.pairs()
		if a.opt.Steady {
			pairs = onward(pairs, n)
		}
		a.onward = pairs
	}
	out, entered := make([][]int, n), make([]bool, n)
	for _, p := range pairs {
		out[p.from] = append(out[p.from], p.to)
		entered[p.to] = true
	}
	for _, i := range towards(out, entered) {
		for _, to := range out[i] {
			if to >= 0 {
				a.layer[to] = max(a.layer[to], a.layer[i]+1)
			}
		}
	}
	// 没有来路的节点靠近它的去向，避免孤零零留在第一层拉出长线。
	for i := range n {
		if entered[i] || len(out[i]) == 0 {
			continue
		}
		nearest := math.MaxInt
		for _, to := range out[i] { // 没有来路就不在回路里，去向都是有效的
			nearest = min(nearest, a.layer[to])
		}
		a.layer[i] = max(0, nearest-1)
	}
	if a.grouped() {
		a.gatherGroups(pairs)
	}
}

// onward 按写出的先后去掉形成回路的连线：后写的那条算回头，先写的方向不会因为多了一条线就反过来。
func onward(pairs []pair, n int) (kept []pair) {
	out := make([][]int, n)
	seen, round := make([]int, n), 0
	for start := 0; start < len(pairs); {
		end := start
		for end < len(pairs) && pairs[end].link == pairs[start].link {
			end++
		}
		// 从这条线的终点出发能走回起点，就是回头的。
		round++
		var queue []int
		for _, p := range pairs[start:end] {
			if seen[p.to] != round {
				seen[p.to] = round
				queue = append(queue, p.to)
			}
		}
		for ; len(queue) > 0; queue = queue[1:] {
			for _, to := range out[queue[0]] {
				if seen[to] != round {
					seen[to] = round
					queue = append(queue, to)
				}
			}
		}
		for _, p := range pairs[start:end] {
			if seen[p.from] != round {
				kept = append(kept, p)
				out[p.from] = append(out[p.from], p.to)
			}
		}
		start = end
	}
	return kept
}

// towards 返回沿连线方向的先后次序，来路总在去向前面；形成回路的连线不参与分层，否则层数会无限增长，
// 因此把 out 里对应的去向改成 -1。先从没有来路的节点出发，回路从哪里进入，就从哪里算起。
func towards(out [][]int, entered []bool) []int {
	n := len(out)
	state := make([]uint8, n) // 0 未访问，1 在当前路径上，2 已完成
	order := make([]int, 0, n)
	var visit func(int)
	visit = func(i int) {
		state[i] = 1
		for k, to := range out[i] {
			switch state[to] {
			case 0:
				visit(to)
			case 1:
				out[i][k] = -1
			}
		}
		state[i] = 2
		order = append(order, i)
	}
	for _, starts := range []bool{true, false} {
		for i := range n {
			if state[i] == 0 && (!starts || !entered[i]) {
				visit(i)
			}
		}
	}
	slices.Reverse(order)
	return order
}

// gatherGroups 把互不相连、只因同属一个分组才有关系的几部分对齐到同一层开始，分组才不会被拉得很长。
func (a *arranger) gatherGroups(pairs []pair) {
	part := make([]int, len(a.g.Nodes)) // 每个节点属于哪一部分，用其中最小的下标代表
	for i := range part {
		part[i] = i
	}
	find := func(i int) int {
		for part[i] != i {
			part[i] = part[part[i]]
			i = part[i]
		}
		return i
	}
	for _, p := range pairs {
		x, y := find(p.from), find(p.to)
		part[max(x, y)] = min(x, y)
	}
	members := make([][]int, len(a.g.Nodes))
	for i := range part {
		if !a.away(i) {
			members[find(i)] = append(members[find(i)], i)
		}
	}
	parts := slices.DeleteFunc(members, func(m []int) bool { return len(m) == 0 })
	slices.SortStableFunc(parts, func(x, y []int) int { return cmp.Compare(len(y), len(x)) })
	if a.opt.Steady { // 图会长大时谁多谁少一直在变，改成先写出的作准
		wrote := make(map[int]int)
		for i, p := range pairs {
			if _, ok := wrote[find(p.from)]; !ok {
				wrote[find(p.from)] = i - len(pairs)
			}
		}
		slices.SortStableFunc(parts, func(x, y []int) int { return cmp.Compare(wrote[find(x[0])], wrote[find(y[0])]) })
	}

	const none = math.MaxInt
	start := make([]int, len(a.g.Groups)) // 已经排好的节点里，各分组从第几层开始
	for g := range start {
		start[g] = none
	}
	lowest := 0
	for _, nodes := range parts {
		own := make(map[int]int)
		shared := 0
		for _, i := range nodes {
			for g := a.g.Nodes[i].Group; g != 0; g = a.g.Groups[g].Parent {
				if at, ok := own[g]; !ok || a.layer[i] < at {
					own[g] = a.layer[i]
				}
				if start[g] != none {
					shared = max(shared, g)
				}
			}
		}
		for _, i := range nodes {
			if shared != 0 {
				a.layer[i] += start[shared] - own[shared]
			}
			lowest = min(lowest, a.layer[i])
			for g := a.g.Nodes[i].Group; g != 0; g = a.g.Groups[g].Parent {
				start[g] = min(start[g], a.layer[i])
			}
		}
	}
	for i := range a.layer {
		a.layer[i] -= lowest
	}
}
