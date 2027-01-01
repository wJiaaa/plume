// steady.go 让边写边画的图稳稳地长大。先按连线写出的先后逐条安排座次：已经坐下的不换先后，新来的找交叉最少的空当；
// 再按同样的先后定位置：先来的坐在想坐的地方，后来的在剩下的空里尽量靠近。
//
// 两步都只看连线写出的先后，不记上一次画成什么样，所以写完后、重新打开时排出来的，都和边写边画时最后看到的一样。
package graph

import (
	"math"
	"slices"
)

// carefulStep 是写到多少条连线以后，新来的直接坐在相连的节点旁边，不再逐个空当比较。
const carefulStep = 160

// seating 记着每个分组里依次坐着谁：小于节点总数的是节点，其余减去节点总数得到分组。
type seating struct {
	a     *arranger
	lists [][]int
	here  []bool    // 哪些节点已经坐下
	part  *arranger // 只写了前几条连线时的图
}

// seatAll 从头到尾逐条加入连线，定下全部节点与分组的座次。
func (a *arranger) seatAll() {
	s := &seating{a: a, lists: make([][]int, len(a.g.Groups)), here: make([]bool, len(a.g.Nodes))}
	s.part = &arranger{g: a.g, opt: a.opt, near: a.near, far: a.far, holds: a.holds, room: a.room, absent: make([]bool, len(a.g.Nodes))}
	s.part.g.Links = nil
	known := 0 // a.onward 里有多少条属于已经写出的连线
	for step, link := range a.g.Links {
		for known < len(a.onward) && a.onward[known].link <= step {
			known++
		}
		ends := [2]int{link.From, link.To}
		var b *arranger
		for i, end := range ends {
			for _, node := range a.nodesOf(end) {
				if s.here[node] {
					continue
				}
				if b == nil { // 两头都坐下了的线不影响座次，不必为它重排
					b = s.upTo(step+1, known)
				}
				s.take(b, node, ends[1-i], step < carefulStep)
			}
		}
	}
	var alone []int
	for i := range a.g.Nodes {
		if !s.here[i] {
			alone = append(alone, i)
		}
	}
	for _, node := range alone {
		s.seatAlone(node)
	}
	a.seat, a.turn = s.number()
}

// upTo 返回只写了前几条连线时的图；还没有连线提到的节点不算在内。哪条线算回头只看它前面写了什么，所以直接取前一段。
// 每次都用同一个 part，省得反复申请空间。
func (s *seating) upTo(links, known int) *arranger {
	a, b := s.a, s.part
	b.g.Links = append(b.g.Links[:0], a.g.Links[:links]...)
	b.onward = a.onward[:known:known]
	for i := range b.absent {
		b.absent[i] = !s.here[i]
	}
	last := a.g.Links[links-1]
	for _, end := range [2]int{last.From, last.To} {
		for _, node := range a.nodesOf(end) {
			b.absent[node] = false
		}
	}
	b.assignLayers()
	b.measureGroups()
	b.chooseWays()
	b.seat, b.turn = s.number()
	b.buildCells()
	return b
}

// number 从外到里、从前到后给全部节点与分组编号；同一个分组里的编号是连续的。
func (s *seating) number() (seat, turn []int) {
	seat, turn = make([]int, len(s.a.g.Nodes)), make([]int, len(s.a.g.Groups))
	next := 0
	var walk func(group int)
	walk = func(group int) {
		for _, it := range s.lists[group] {
			next++
			if g := it - len(seat); g >= 0 {
				turn[g] = next
				walk(g)
			} else {
				seat[it] = next
			}
		}
	}
	walk(0)
	return seat, turn
}

// settle 让节点坐进自己的分组，放在最后；外层分组第一次有人时，分组本身也跟着坐下。返回新坐下的那一项和它所在的分组。
func (s *seating) settle(node int) (item, group int) {
	s.here[node] = true
	item, group = node, s.a.g.Nodes[node].Group
	for {
		fresh := group != 0 && len(s.lists[group]) == 0
		s.lists[group] = append(s.lists[group], item)
		if !fresh {
			return item, group
		}
		item, group = len(s.a.g.Nodes)+group, s.a.g.Groups[group].Parent
	}
}

// seatAlone 安顿始终没有连线的节点。它们要到写完才画出来，坐在分组外面人少的那一侧，才不会把已经画好的往外推。
func (s *seating) seatAlone(node int) {
	item, group := s.settle(node)
	seat, turn := s.number()
	ahead, behind := 0, 0
	for i, n := range s.a.g.Nodes {
		if s.here[i] && group != 0 && !s.a.holds[group][n.Group] {
			if seat[i] < turn[group] {
				ahead++
			} else {
				behind++
			}
		}
	}
	if behind > ahead {
		list := s.lists[group]
		s.lists[group] = append([]int{item}, list[:len(list)-1]...)
	}
}

// take 给新来的节点找座位：先看哪个空当交叉最少，一样多时排在已经坐下的后面，并尽量挨着和它相连的 other。
func (s *seating) take(b *arranger, node, other int, careful bool) {
	item, group := s.settle(node)
	list := s.lists[group]
	list = list[:len(list)-1]
	beside := len(list)
	if at := slices.Index(list, s.lift(other, group)); at >= 0 {
		beside = at + 1
	}
	// 座位按同层有没有人分成几段，同一段里坐在哪儿图都一样。
	type span struct{ from, to int }
	spans := []span{{0, 0}}
	first, last := b.span(item)
	for i, it := range list {
		from, to := b.span(it)
		if from <= last && to >= first {
			spans = append(spans, span{i + 1, i + 1})
		} else {
			spans[len(spans)-1].to = i + 1
		}
	}
	best := spans[len(spans)-1]
	if careful && len(spans) > 1 {
		b.seat, b.turn = s.number()
		b.nestAll(b.bySeat())
		b.sweep(false)
		rank := b.ranks()
		least := math.MaxInt
		for _, sp := range spans {
			// 空当的两边是谁，就把新来的摆在谁和谁中间数交叉；已经坐下的彼此不动，它们之间的交叉不用再数。
			n := b.tangles(rank, item, func(c int) bool {
				at := slices.Index(list, s.lift(b.cells[c].node, group))
				return at >= 0 && at < sp.from
			})
			if n <= least {
				best, least = sp, n
			}
		}
	}
	s.lists[group] = slices.Insert(slices.Clone(list), min(best.to, max(best.from, beside)), item)
}

// tangles 数出新来的 item 坐在某个空当里时，它的连线与别的线交叉多少次；before 报告已经坐下的节点是不是在它前面。
func (a *arranger) tangles(rank []float64, item int, before func(c int) bool) int {
	n := 0
	for _, v := range a.nodesOf(item) {
		for _, c := range a.rows[a.cells[v].row] {
			if a.isGroup(item) && a.holds[item-len(a.g.Nodes)][a.cells[c].group] || c == v {
				continue
			}
			ahead := false
			if a.cells[c].node >= 0 {
				ahead = before(c)
			} else if o := a.cells[c]; len(o.prev) > 0 && len(a.cells[v].prev) > 0 { // 过道可以自己挪，按它从哪边来算
				ahead = rank[o.prev[0]] < rank[a.cells[v].prev[0]]
			}
			if ahead {
				n += a.pairCrossings(rank, c, v)
			} else {
				n += a.pairCrossings(rank, v, c)
			}
		}
	}
	return n
}

// lift 返回 group 的直属成员里，哪一个就是 end 或把它包在里面；没有时为 -1。
func (s *seating) lift(end, group int) int {
	n := len(s.a.g.Nodes)
	item := end
	for {
		in := s.a.home(item)
		if in == group {
			return item
		}
		if in == 0 {
			return -1
		}
		item = n + in
	}
}

// bySeat 返回每格按座次想去的位置：过道落在它连着的两头之间。
func (a *arranger) bySeat() []float64 {
	want := make([]float64, len(a.cells))
	place := func(end int) float64 {
		if a.isGroup(end) {
			return float64(a.turn[end-len(a.g.Nodes)])
		}
		return float64(a.seat[end])
	}
	for i, c := range a.cells {
		if c.node >= 0 {
			want[i] = float64(a.seat[c.node])
		} else {
			want[i] = float64(a.turn[c.group])
		}
	}
	for i, w := range a.ways {
		from, to := place(a.g.Links[i].From), place(a.g.Links[i].To)
		for k, c := range w.mid {
			want[c] = from + (to-from)*float64(k+1)/float64(len(w.mid)+1)
		}
	}
	return want
}

// settleDown 按先来后到定下每格在层内方向的位置：先来的坐在想坐的地方，后来的在剩下的空里尽量靠近想去的位置。
// 每坐下一个，就按 fences 把别人还能坐的范围收窄，所以后来的总有地方坐，也不会把先来的挤走。
func (a *arranger) settleDown() {
	a.sitAll()
	if a.widenTitles() {
		a.sitAll()
	}
}

func (a *arranger) sitAll() {
	a.buildFences()
	n := len(a.fences.after)
	t := &settling{
		a: a, low: make([]float64, n), high: make([]float64, n), done: make([]bool, n), waiting: make([]bool, len(a.g.Nodes)),
	}
	for i := range t.low {
		t.low[i], t.high[i] = math.Inf(-1), math.Inf(1)
	}
	t.readLinks()
	for _, node := range t.arrivals {
		t.sit(node)
	}
	for i := range a.g.Nodes {
		if !t.done[i] {
			t.fix(i, t.nearGroup(i))
		}
	}
	for i, w := range a.ways {
		t.layLane(a.g.Links[i], w)
	}
	centers := a.groupCenters()
	for c, cur := range a.cells {
		if !t.done[c] { // 分组在没有成员的层里占的位置
			t.fix(c, centers[cur.group])
		}
	}
	a.pinned = t.pin()
}

// settling 是落座过程中的记录：low、high 是每格（以及分组外框的两条边）还能坐的范围。
type settling struct {
	a         *arranger
	low, high []float64
	done      []bool
	waiting   []bool   // 正等着来路先坐下
	arrivals  []int    // 节点按最早被连线提到的先后
	born      []int    // 每个节点第一次有连线出去是第几条；没有时很大
	into      [][]pair // 连到每个节点的线，按写出的先后
	from      [][]pair
}

func (t *settling) readLinks() {
	n := len(t.a.g.Nodes)
	t.born, t.into, t.from = make([]int, n), make([][]pair, n), make([][]pair, n)
	here := make([]bool, n)
	for i := range t.born {
		t.born[i] = math.MaxInt
	}
	arrive := func(node int) {
		if !here[node] {
			here[node] = true
			t.arrivals = append(t.arrivals, node)
		}
	}
	for _, p := range t.a.onward {
		arrive(p.from)
		arrive(p.to)
		// 连着整个分组的线只管挨着外框的那一层，里面的先后由里面的线说了算。
		l := t.a.g.Links[p.link]
		if t.a.isGroup(l.From) && t.a.layer[p.from] != t.a.edgeRow(l.From, true) || t.a.isGroup(l.To) && t.a.layer[p.to] != t.a.edgeRow(l.To, false) {
			continue
		}
		t.born[p.from] = min(t.born[p.from], p.link)
		t.into[p.to] = append(t.into[p.to], p)
		t.from[p.from] = append(t.from[p.from], p)
	}
}

// sit 让一个节点坐下。它想去几条来路的正中，几个兄弟一起到来时平分两侧。
// 只认它自己还没有下文时写出的来路：后来补的线不会把已经长出来的一整片拖走。
func (t *settling) sit(node int) {
	if t.done[node] || t.waiting[node] {
		return
	}
	t.waiting[node] = true
	parents := t.parents(node)
	if len(parents) == 0 {
		t.fix(node, t.beside(node))
		return
	}
	want := 0.0
	for _, p := range parents {
		t.sit(p)
		want += float64(t.a.cells[p].pos)
	}
	want /= float64(len(parents))
	litter := t.litter(node)
	alike := !slices.ContainsFunc(litter, func(c int) bool { return !slices.Equal(t.parents(c), parents) })
	if len(parents) == 1 || alike {
		want += t.offset(node, litter)
	}
	t.fix(node, want)
}

func (t *settling) parents(node int) []int {
	var out []int
	for _, p := range t.into[node] {
		if p.link < t.born[node] && !slices.Contains(out, p.from) {
			out = append(out, p.from)
		}
	}
	return out
}

// litter 返回和节点一起到来的兄弟，含它自己：由同一个节点引出来，并且写出时谁都还没有下文。
// 有一个长出下文以后再来的，不算一起到来，直接排到后面去。兄弟后来被别的线推到更深的层，也仍然算数：
// 空出来的位置正好给它的过道，其余的不必再挪回去。
func (t *settling) litter(node int) []int {
	var out []int
	open := math.MaxInt
	for _, p := range t.from[t.into[node][0].from] {
		if p.link < open && t.into[p.to][0].from == p.from && !slices.Contains(out, p.to) {
			out = append(out, p.to)
			open = min(open, t.born[p.to])
		}
	}
	slices.SortFunc(out, func(x, y int) int { return t.a.seat[x] - t.a.seat[y] })
	return out
}

// offset 返回节点在几个并排的兄弟里偏离正中多少；不在里面时为 0。
func (t *settling) offset(node int, litter []int) float64 {
	at, wide := math.NaN(), 0.0
	for i, c := range litter {
		if i > 0 {
			wide += float64(t.a.apart(litter[i-1], c))
		}
		if c == node {
			at = wide
		}
	}
	if math.IsNaN(at) {
		return 0
	}
	return at - wide/2
}

// pin 返回整张图最该固定不动的位置：第一条连线的起点；几条来路汇到同一处时，是汇合的地方。
func (t *settling) pin() float32 {
	if len(t.a.onward) == 0 {
		return 0
	}
	first := t.a.onward[0]
	if len(t.parents(first.to)) > 1 {
		sum, litter := float32(0), t.litter(first.to)
		for _, c := range litter {
			sum += t.a.cells[c].pos
		}
		return sum / float32(len(litter))
	}
	return t.a.cells[first.from].pos
}

// beside 返回没有来路的节点该坐哪里：挨着它要去的那个节点的其他来路，否则正对着去向。
func (t *settling) beside(node int) float64 {
	for _, p := range t.from[node] {
		for _, o := range t.into[p.to] {
			if o.from != node && t.done[o.from] {
				return float64(t.a.cells[o.from].pos)
			}
		}
		if t.done[p.to] {
			return float64(t.a.cells[p.to].pos)
		}
	}
	return 0
}

// nearGroup 返回没有连线的节点该坐哪里：挨着同一个分组里已经坐下的。
func (t *settling) nearGroup(node int) float64 {
	a := t.a
	for g := a.g.Nodes[node].Group; ; g = a.g.Groups[g].Parent {
		for i := len(a.g.Nodes) - 1; i >= 0; i-- {
			if i != node && t.done[i] && a.holds[g][a.g.Nodes[i].Group] {
				return float64(a.cells[i].pos)
			}
		}
		if g == 0 {
			return 0
		}
	}
}

// layLane 给一条跨层的连线铺过道：能一路笔直就笔直，优先对着终点，其次对着起点。
func (t *settling) layLane(l Link, w way) {
	if len(w.mid) == 0 {
		return
	}
	low, high := math.Inf(-1), math.Inf(1)
	for _, c := range w.mid {
		low, high = max(low, t.low[c]), min(high, t.high[c])
	}
	spot := func(end int) float64 {
		sum, cells := 0.0, t.a.nodesOf(end)
		for _, c := range cells {
			sum += float64(t.a.cells[c].pos)
		}
		return sum / float64(max(1, len(cells)))
	}
	want := spot(l.To)
	if from := spot(l.From); (want < low || want > high) && from >= low && from <= high {
		want = from
	}
	if low <= high {
		want = min(high, max(low, want))
	}
	for _, c := range w.mid {
		t.fix(c, want)
	}
}

// fix 让一格坐在离 want 最近的空处，并收窄别人还能坐的范围。
func (t *settling) fix(c int, want float64) {
	at := min(t.high[c], max(t.low[c], want))
	t.a.cells[c].pos, t.done[c] = float32(at), true
	t.low[c], t.high[c] = at, at
	t.push(c)
	t.pull(c)
}

func (t *settling) push(i int) {
	for _, f := range t.a.fences.after[i] {
		if at := t.low[i] + float64(f.gap); at > t.low[f.to] {
			t.low[f.to] = at
			t.push(f.to)
		}
	}
}

func (t *settling) pull(i int) {
	for _, f := range t.a.fences.before[i] {
		if at := t.high[i] - float64(f.gap); at < t.high[f.to] {
			t.high[f.to] = at
			t.pull(f.to)
		}
	}
}
