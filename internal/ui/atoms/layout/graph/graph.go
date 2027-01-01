// graph.go 定义排版的输入与结果，核心入口为 Arrange。
package graph

import "slices"

// Size 是一个矩形的宽高。
type Size struct{ W, H float32 }

// Rect 是以图的左上角为原点的矩形；字段与界面库的矩形一致，可以直接转换。
type Rect struct{ X, Y, W, H float32 }

// Pad 是分组外框离里面内容多远。
type Pad struct{ Left, Top, Right, Bottom float32 }

// Node 是一个节点；Group 是它直接所在的分组，为 Graph.Groups 的下标。
type Node struct {
	Size
	Group int
}

// Group 是一个分组；Parent 是外一层分组的下标，必须排在自己前面。MinW 是外框至少多宽，用来放下标题。
type Group struct {
	Parent int
	Pad    Pad
	MinW   float32
}

// Link 是一条有方向的连线。From、To 是节点下标；减去节点总数后得到分组下标的，表示连着整个分组。
// Label 是名称连同留白的大小，没有名称时为零。
type Link struct {
	From, To int
	Label    Size
}

// Graph 是待排版的图。Groups 的第一项代表整张图，没有分组时可以留空。
// Rows 不为空时由调用方指定每个节点在第几层，每一层画成一条横带。
type Graph struct {
	Nodes  []Node
	Links  []Link
	Groups []Group
	Rows   []int
}

// Options 决定图的方向与疏密。
type Options struct {
	Down     bool    // 从上往下；否则从左往右
	NodeGap  float32 // 同层节点之间
	LayerGap float32 // 相邻两层之间
	PortGap  float32 // 同一边上几条连线的出口相隔多远；为 0 时都从正中出发
	Stem     float32 // 连线两端各留一段直的，用来画箭头或菱形
	Steady   bool    // 图会一条条连线地长大：已经排好的尽量不动，见 steady.go
	Band     Band
}

// Band 是横带的尺寸，仅在指定了 Graph.Rows 时使用：Head 放名称，Width 是横带至少铺多宽。
type Band struct{ Head, Pad, Gap, Width float32 }

// Plan 是排版结果，坐标以图的左上角为原点。
type Plan struct {
	Boxes  []Rect
	Groups []Rect // 与 Graph.Groups 对应；整张图和没有成员的分组大小为零
	Bands  []Rect
	Routes []Route
	W, H   float32
	Down   bool
	Pin    float32 // 图会长大时，层内方向上最该固定不动的位置；其余的图为 0

	labels []Size
}

const (
	groupAir   = float32(16) // 分组外框与旁边的东西至少隔开多远
	groupTail  = float32(22) // 相邻两层的分组外框之间，还要露出这么长的连线
	routeWidth = float32(14) // 跨层连线占的过道
	laneGap    = float32(18) // 图会长大时，过道与两边的节点隔开多远
	labelRoom  = float32(12) // 从上往下时，连线带名称就多让出这么多
	labelSide  = float32(22) // 从左往右时，名称两侧露出的连线
	loopStep   = float32(18)
	loopReach  = float32(22)
	twinGap    = float32(16) // 两个节点之间有几条连线时，相邻两条错开的距离
)

// Arrange 排好整张图。
func Arrange(g Graph, opt Options) Plan {
	if len(g.Nodes) == 0 {
		return Plan{Down: opt.Down}
	}
	a := newArranger(g, opt)
	if opt.Steady {
		a.seatAll()
	}
	a.chooseWays()
	for {
		a.buildCells()
		a.orderRows()
		if !a.detour() {
			break
		}
	}
	if a.seat != nil {
		a.settleDown()
	} else {
		a.alignRows()
	}
	return a.place()
}

// Layers 返回每个节点所在的层，与节点大小无关。
func Layers(g Graph) []int { return newArranger(g, Options{}).layer }

// Flip 沿层的推进方向把整张图翻过来，用于从下往上或从右往左的图；要在给名称选位之前调用。
func (p *Plan) Flip() {
	rect := func(r *Rect) {
		if p.Down {
			r.Y = p.H - r.Y - r.H
		} else {
			r.X = p.W - r.X - r.W
		}
	}
	for _, list := range [][]Rect{p.Boxes, p.Groups, p.Bands} {
		for i := range list {
			rect(&list[i])
		}
	}
	for _, rt := range p.Routes {
		for i := range rt.Pts {
			if p.Down {
				rt.Pts[i][1] = p.H - rt.Pts[i][1]
			} else {
				rt.Pts[i][0] = p.W - rt.Pts[i][0]
			}
		}
	}
}

// arranger 持有一次排版的中间结果。cross 指层内方向，main 指层的推进方向。
type arranger struct {
	g           Graph
	opt         Options
	layer       []int
	onward      []pair // 展开到节点的连线；图会长大时已经去掉回头的
	first, last []int  // 每个分组从第几层到第几层；没有成员时 first 大于 last
	ways        []way
	cells       []cell
	rows        [][]int
	turn        []int    // 并排的分组谁先谁后，每一层都一样
	seat        []int    // 每个节点的座次，与 turn 一起比较先后；为空时节点可以随意重排
	absent      []bool   // 还没有连线提到、先不算在内的节点；为空时全部在场
	holds       [][]bool // holds[g][h] 表示分组 g 就是 h，或把 h 包在里面
	near, far   []float32
	fences      fences
	pinned      float32
	room        *nestRoom
}

// cell 是排版中的一格：真实节点，或占位（node 为 -1）：跨层连线经过的过道，以及分组在没有成员的层里占的位置。
type cell struct {
	node, row, group int
	low, high        float32 // 层内方向上，中心往两侧各占多少
	pos              float32 // 层内方向的中心
	prev, next       []int   // 上一层、下一层里相连的格子
}

type wayKind uint8

const (
	wayChain wayKind = iota // 一层一层穿过去
	wayLoop                 // 从侧面绕回
	waySelf                 // 自己连自己
	waySide                 // 两端在同一层
)

// way 是一条连线的走法；step 为 -1 表示往回走，mid 是依次经过的过道。
type way struct {
	kind wayKind
	step int
	mid  []int
}

func newArranger(g Graph, opt Options) *arranger {
	if len(g.Groups) == 0 {
		g.Groups = make([]Group, 1)
	}
	g.Links = slices.Clone(g.Links) // 有的连线会换一个落点，不改动调用方的
	a := &arranger{g: g, opt: opt, room: &nestRoom{}}
	a.near, a.far = make([]float32, len(g.Groups)), make([]float32, len(g.Groups))
	for i, group := range g.Groups {
		a.near[i], a.far[i] = group.Pad.Top, group.Pad.Bottom
		if opt.Down {
			a.near[i], a.far[i] = group.Pad.Left, group.Pad.Right
		}
	}
	a.holds = make([][]bool, len(g.Groups))
	for i := range a.holds {
		a.holds[i] = make([]bool, len(g.Groups))
	}
	for h := range g.Groups {
		for outer := h; ; outer = g.Groups[outer].Parent {
			a.holds[outer][h] = true
			if outer == 0 {
				break
			}
		}
	}
	a.assignLayers()
	a.measureGroups()
	return a
}

// away 报告节点此刻还不算在内。
func (a *arranger) away(node int) bool { return a.absent != nil && a.absent[node] }

func (a *arranger) grouped() bool { return len(a.g.Groups) > 1 }

func (a *arranger) isGroup(end int) bool { return end >= len(a.g.Nodes) }

// span 返回连线一端占着哪几层。
func (a *arranger) span(end int) (first, last int) {
	if a.isGroup(end) {
		g := end - len(a.g.Nodes)
		return a.first[g], a.last[g]
	}
	return a.layer[end], a.layer[end]
}

// home 返回连线从哪个分组里出发；连着整个分组时，线在它外面。
func (a *arranger) home(end int) int {
	if a.isGroup(end) {
		return a.g.Groups[end-len(a.g.Nodes)].Parent
	}
	return a.g.Nodes[end].Group
}

// common 返回同时包含两个分组的最里层分组。分组的下标总比外层大，所以交替往外走必定会合。
func (a *arranger) common(g, h int) int {
	for g != h {
		if g > h {
			g = a.g.Groups[g].Parent
		} else {
			h = a.g.Groups[h].Parent
		}
	}
	return g
}

func (a *arranger) measureGroups() {
	a.first, a.last = make([]int, len(a.g.Groups)), make([]int, len(a.g.Groups))
	for g := range a.first {
		a.first[g], a.last[g] = len(a.g.Nodes), -1
	}
	for i, n := range a.g.Nodes {
		if a.away(i) {
			continue
		}
		for g := n.Group; ; g = a.g.Groups[g].Parent {
			a.first[g], a.last[g] = min(a.first[g], a.layer[i]), max(a.last[g], a.layer[i])
			if g == 0 {
				break
			}
		}
	}
}

// chooseWays 决定每条连线怎么走。
func (a *arranger) chooseWays() {
	a.ways = make([]way, len(a.g.Links))
	circled := make(map[int]bool) // 有线连着自己的节点，那一侧已经占用了
	for _, l := range a.g.Links {
		if l.From == l.To {
			circled[l.From] = true
		}
	}
	for i := range a.g.Links {
		a.landOnMember(&a.g.Links[i])
		l := a.g.Links[i]
		fromFirst, fromLast := a.span(l.From)
		toFirst, toLast := a.span(l.To)
		w := way{kind: waySide}
		switch {
		case l.From == l.To:
			w.kind = waySelf
		case fromLast < toFirst:
			w = way{step: 1}
		case toLast < fromFirst:
			w = way{step: -1}
			// 两端在同一个分组里的线留在框里走，不从框外绕。
			plain := a.g.Rows == nil && a.opt.PortGap == 0 && !a.isGroup(l.From) && !a.isGroup(l.To)
			if plain && !circled[l.From] && !circled[l.To] && a.common(a.home(l.From), a.home(l.To)) == 0 {
				w.kind = wayLoop
			}
		}
		a.ways[i] = w
	}
}

// landOnMember 处理整个分组与对方前后交错的情形：分不出谁在上谁在下，就改成连到里面离得最近的节点。
func (a *arranger) landOnMember(l *Link) {
	fromFirst, fromLast := a.span(l.From)
	toFirst, toLast := a.span(l.To)
	if !a.isGroup(l.From) && !a.isGroup(l.To) || fromLast < toFirst || toLast < fromFirst {
		return
	}
	from, to, nearest := l.From, l.To, len(a.g.Nodes)+1
	for _, u := range a.nodesOf(l.From) {
		for _, v := range a.nodesOf(l.To) {
			away := a.layer[v] - a.layer[u]
			if away = max(away, -away); away > 0 && away < nearest {
				from, to, nearest = u, v, away
			}
		}
	}
	l.From, l.To = from, to
}

// nodesOf 返回连线一端包括哪些节点。
func (a *arranger) nodesOf(end int) []int {
	if !a.isGroup(end) {
		return []int{end}
	}
	var out []int
	for i, n := range a.g.Nodes {
		if a.holds[end-len(a.g.Nodes)][n.Group] && !a.away(i) {
			out = append(out, i)
		}
	}
	return out
}

// detour 找出从侧面绕回时会穿过别的节点的连线，改成一层一层往回走；改了就要重新安排次序。
func (a *arranger) detour() (changed bool) {
	blocked := func(node int) bool {
		seen := false
		for _, c := range a.rows[a.layer[node]] {
			if seen && a.cells[c].node >= 0 {
				return true
			}
			seen = seen || c == node
		}
		return false
	}
	for i, l := range a.g.Links {
		if a.ways[i].kind == wayLoop && (blocked(l.From) || blocked(l.To)) {
			a.ways[i].kind, changed = wayChain, true
		}
	}
	return changed
}
