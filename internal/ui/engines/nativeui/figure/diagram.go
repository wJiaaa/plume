// diagram.go 定义架构图与流程图的内容，并计算分层、次序、位置和连线走向（纯计算，不绘制）。
package figure

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// 架构图内容问题的稳定诊断码。
const (
	ProblemDiagramEmpty = "diagram_empty"
	ProblemNodeID       = "diagram_node_id"
	ProblemEdgeEnd      = "diagram_edge"
)

// Block 是图中的一个模块或步骤；Note 在选中后显示在图下方。
type Block struct {
	ID, Label, Note, Group, Kind, Color string
}

// Link 是一条有方向的连线。
type Link struct {
	From, To int // 模块下标
	Label    string
	Note     string // 时序图中这条消息的说明
	Dash     bool
}

// Diagram 是一张架构图或流程图；Steps 为真时可以沿连线一步步往下走。
type Diagram struct {
	Blocks []Block
	Links  []Link
	Down   bool // 指定从上往下；否则宽度够时从左往右
	Steps  bool

	Sequence bool // 按时序图排：各方并排，消息逐行往下
}

// RawLink 是模型填写的连线，两端为模块 id。
type RawLink struct {
	From, To, Label, Note string

	Dash bool
}

// NewDiagram 归一模块与连线，丢弃接不上的连线，并返回「诊断码: 说明」形式的内容问题。
func NewDiagram(blocks []Block, links []RawLink) (Diagram, []string) {
	var d Diagram
	var problems []string
	index := map[string]int{}
	for _, b := range blocks {
		b.ID = strings.TrimSpace(b.ID)
		b.Label = strings.TrimSpace(b.Label)
		b.Note = strings.TrimSpace(b.Note)
		b.Group = strings.TrimSpace(b.Group)
		if b.ID == "" {
			b.ID = b.Label
		}
		if b.Label == "" {
			b.Label = b.ID
		}
		if _, dup := index[b.ID]; dup || b.ID == "" {
			problems = append(problems, ProblemNodeID+": every <Node> needs its own id, got \""+b.ID+"\"")
			continue
		}
		index[b.ID] = len(d.Blocks)
		d.Blocks = append(d.Blocks, b)
	}
	if len(d.Blocks) == 0 {
		return d, append(problems, ProblemDiagramEmpty+": <Diagram> has no <Node>")
	}
	for _, l := range links {
		from, okFrom := index[strings.TrimSpace(l.From)]
		to, okTo := index[strings.TrimSpace(l.To)]
		if !okFrom || !okTo {
			problems = append(problems, ProblemEdgeEnd+": <Edge> from \""+l.From+"\" to \""+l.To+"\" does not join two nodes")
			continue
		}
		d.Links = append(d.Links, Link{From: from, To: to, Label: strings.TrimSpace(l.Label), Note: strings.TrimSpace(l.Note), Dash: l.Dash})
	}
	return d, problems
}

// Unfold 处理还没写完的图：声明为时序图时，消息从上往下依次增加、位置不再变动，写出一条就能画一条；
// 其他图要等连线都写完才能排版，先当作普通图。模块分成几组的多半是错标成时序图的架构图，写完就会改排法，途中也不按时序图画。
func (d Diagram) Unfold(sequence bool) Diagram {
	d.Sequence = sequence && len(d.Links) > 0 && len(d.Blocks) > 1 && len(d.groups()) < 2
	return d
}

// Settle 在步骤、方向等设置齐备后确定排法；自己连自己的线只有时序图画得出来，其余排法略去。
func (d Diagram) Settle(sequence bool) Diagram {
	d.Sequence = (sequence && d.answered() || d.exchange()) && len(d.Links) > 0 && len(d.Blocks) > 1
	if !d.Sequence {
		d.Links = slices.DeleteFunc(d.Links, func(l Link) bool { return l.From == l.To })
	}
	return d
}

// Find 返回指定 id 的模块下标，找不到时为 -1。
func (d Diagram) Find(id string) int {
	return slices.IndexFunc(d.Blocks, func(b Block) bool { return b.ID == id })
}

// Out 返回从指定模块出发的连线下标。
func (d Diagram) Out(block int) []int {
	var out []int
	for i, l := range d.Links {
		if l.From == block {
			out = append(out, i)
		}
	}
	return out
}

// Start 返回流程的起点：第一个没有来路的模块。
func (d Diagram) Start() int {
	for i := range d.Blocks {
		if !slices.ContainsFunc(d.Links, func(l Link) bool { return l.To == i }) {
			return i
		}
	}
	return 0
}

// banded 报告是否按分组排成一层层横带：全部模块都标了分组且不止一组。
// 连线大多在组内时（组织架构、目录树）横带会把上下级排成一行，仍按先后关系分层。
func (d Diagram) banded() bool {
	if d.Steps || len(d.groups()) < 2 || slices.ContainsFunc(d.Blocks, func(b Block) bool { return b.Group == "" }) {
		return false
	}
	inside := 0
	for _, l := range d.Links {
		if d.Blocks[l.From].Group == d.Blocks[l.To].Group {
			inside++
		}
	}
	return inside*2 <= len(d.Links)
}

func (d Diagram) groups() []string {
	var out []string
	for _, b := range d.Blocks {
		if b.Group != "" && !slices.Contains(out, b.Group) {
			out = append(out, b.Group)
		}
	}
	return out
}

type size struct{ w, h float32 }

// band 是一个分组占据的横带。
type band struct {
	label string
	rect  ui.Rect
}

// route 是一条连线经过的点与名称位置；弯曲方向沿主轴，loop 为从侧面绕回的线。
type route struct {
	pts  [][2]float32
	loop bool
	flat bool // 同层相邻，直接横穿
}

// plan 是排版结果，坐标以图的左上角为原点。
type plan struct {
	boxes  []ui.Rect
	routes []route
	bands  []band
	w, h   float32
	down   bool
}

const (
	blockGap     = float32(20) // 同层模块之间
	layerGap     = float32(44) // 相邻两层之间
	layerGapText = float32(30) // 连线带名称时额外让出
	routeWidth   = float32(14) // 跨层连线占的过道
	bandHead     = float32(24) // 分组名称占的高度
	bandPad      = float32(12)
	bandGap      = float32(26)
	loopStep     = float32(18)
	loopReach    = float32(22)
	twinShift    = float32(8) // 两个模块互相连线时，一去一回错开的距离
	orderSweeps  = 6
	alignSweeps  = 10
)

// cell 是排版中的一格：真实模块，或跨层连线在中间层的占位（block 为 -1）。
type cell struct {
	block      int
	main       float32 // 沿主轴的尺寸
	cross      float32 // 沿层内方向的尺寸
	pos        float32 // 层内方向的中心
	prev, next []int
}

type arranger struct {
	d      Diagram
	sizes  []size
	down   bool
	layer  []int
	back   []bool // 逆着主方向、需要从侧面绕回的连线
	cells  []cell
	rows   [][]int
	chains [][]int // 每条连线依次经过的格子
}

// arrange 按给定模块尺寸排版；down 为真时从上往下，否则从左往右。
func (d Diagram) arrange(sizes []size, down bool, width float32, labelWidth func(string) float32) plan {
	if len(d.Blocks) == 0 {
		return plan{}
	}
	return newArranger(d, sizes, down).place(width, labelWidth)
}

func newArranger(d Diagram, sizes []size, down bool) *arranger {
	a := &arranger{d: d, sizes: sizes, down: down, back: make([]bool, len(d.Links))}
	if d.banded() {
		names := d.groups()
		a.layer = make([]int, len(d.Blocks))
		for i, b := range d.Blocks {
			a.layer[i] = slices.Index(names, b.Group)
		}
	} else {
		a.markBackLinks()
		a.assignLayers()
	}
	a.buildCells()
	a.orderRows()
	return a
}

// markBackLinks 深度优先找出形成回路的连线；它们不参与分层，否则层数会无限增长。
func (a *arranger) markBackLinks() {
	state := make([]int, len(a.d.Blocks)) // 0 未访问，1 在当前路径上，2 已完成
	var visit func(int)
	visit = func(i int) {
		state[i] = 1
		for _, l := range a.d.Out(i) {
			switch to := a.d.Links[l].To; state[to] {
			case 0:
				visit(to)
			case 1:
				a.back[l] = true
			}
		}
		state[i] = 2
	}
	visit(a.d.Start())
	for i := range state {
		if state[i] == 0 {
			visit(i)
		}
	}
}

func (a *arranger) assignLayers() {
	n := len(a.d.Blocks)
	a.layer = make([]int, n)
	for range n {
		for i, l := range a.d.Links {
			if !a.back[i] {
				a.layer[l.To] = max(a.layer[l.To], a.layer[l.From]+1)
			}
		}
	}
	// 没有来路的模块靠近它的去向，避免孤零零留在第一层拉出长线。
	for i := range n {
		if slices.ContainsFunc(a.d.Links, func(l Link) bool { return l.To == i }) {
			continue
		}
		nearest := math.MaxInt
		for _, l := range a.d.Out(i) {
			nearest = min(nearest, a.layer[a.d.Links[l].To])
		}
		if nearest != math.MaxInt {
			a.layer[i] = max(0, nearest-1)
		}
	}
}

func (a *arranger) buildCells() {
	depth := 0
	for _, l := range a.layer {
		depth = max(depth, l+1)
	}
	a.rows = make([][]int, depth)
	for i := range a.d.Blocks {
		c := cell{block: i, main: a.sizes[i].w, cross: a.sizes[i].h}
		if a.down {
			c.main, c.cross = a.sizes[i].h, a.sizes[i].w
		}
		a.cells = append(a.cells, c)
		a.rows[a.layer[i]] = append(a.rows[a.layer[i]], i)
	}
	a.chains = make([][]int, len(a.d.Links))
	for i, l := range a.d.Links {
		if a.back[i] || a.layer[l.From] == a.layer[l.To] {
			continue
		}
		step := 1
		if a.layer[l.To] < a.layer[l.From] {
			step = -1
		}
		chain := []int{l.From}
		for at := a.layer[l.From] + step; at != a.layer[l.To]; at += step {
			a.cells = append(a.cells, cell{block: -1, cross: routeWidth})
			a.rows[at] = append(a.rows[at], len(a.cells)-1)
			chain = append(chain, len(a.cells)-1)
		}
		a.chains[i] = append(chain, l.To)
		for k := 1; k < len(a.chains[i]); k++ {
			upper, lower := a.chains[i][k-1], a.chains[i][k]
			if step < 0 {
				upper, lower = lower, upper
			}
			a.cells[upper].next = append(a.cells[upper].next, lower)
			a.cells[lower].prev = append(a.cells[lower].prev, upper)
		}
	}
}

// orderRows 反复按相邻层的平均次序重排每一层，保留交叉最少的一次。
func (a *arranger) orderRows() {
	rank := make([]float64, len(a.cells))
	rerank := func() {
		for _, row := range a.rows {
			for i, c := range row {
				rank[c] = float64(i)
			}
		}
	}
	rerank()
	best, bestCross := cloneRows(a.rows), a.crossings(rank)
	for sweep := range orderSweeps {
		for k := range a.rows {
			row := a.rows[k]
			if sweep%2 == 1 {
				row = a.rows[len(a.rows)-1-k]
			}
			want := make(map[int]float64, len(row))
			for _, c := range row {
				near := a.cells[c].prev
				if sweep%2 == 1 {
					near = a.cells[c].next
				}
				want[c] = rank[c]
				if len(near) > 0 {
					sum := 0.0
					for _, o := range near {
						sum += rank[o]
					}
					want[c] = sum / float64(len(near))
				}
			}
			slices.SortStableFunc(row, func(x, y int) int { return cmp.Compare(want[x], want[y]) })
			for i, c := range row {
				rank[c] = float64(i)
			}
		}
		if n := a.crossings(rank); n < bestCross {
			best, bestCross = cloneRows(a.rows), n
		}
	}
	a.rows = best
}

func cloneRows(rows [][]int) [][]int {
	out := make([][]int, len(rows))
	for i, r := range rows {
		out[i] = slices.Clone(r)
	}
	return out
}

func (a *arranger) crossings(rank []float64) int {
	n := 0
	for _, row := range a.rows {
		for i, x := range row {
			for _, y := range row[i+1:] {
				n += a.crossed(rank, x, y)
			}
		}
	}
	return n
}

// crossed 统计同一行两格各自通往下一行的连线互相交叉的次数。
func (a *arranger) crossed(rank []float64, x, y int) int {
	n := 0
	for _, p := range a.cells[x].next {
		for _, q := range a.cells[y].next {
			if (rank[x]-rank[y])*(rank[p]-rank[q]) < 0 {
				n++
			}
		}
	}
	return n
}

// alignRows 让每格尽量对齐相连格子的平均位置，同时保持次序和最小间距。
func (a *arranger) alignRows() {
	settle := func(row []int, want []float64) {
		if len(row) == 0 {
			return
		}
		offset := make([]float64, len(row))
		for i := 1; i < len(row); i++ {
			prev, cur := a.cells[row[i-1]], a.cells[row[i]]
			offset[i] = offset[i-1] + float64(prev.cross/2+blockGap+cur.cross/2)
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
	for sweep := range alignSweeps {
		for k := range a.rows {
			row := a.rows[k]
			if sweep%2 == 1 {
				row = a.rows[len(a.rows)-1-k]
			}
			want := make([]float64, len(row))
			for i, c := range row {
				sum, n := 0.0, 0
				for _, near := range [][]int{a.cells[c].prev, a.cells[c].next} {
					for _, o := range near {
						sum += float64(a.cells[o].pos)
						n++
					}
				}
				want[i] = float64(a.cells[c].pos)
				if n > 0 {
					want[i] = sum / float64(n)
				}
			}
			settle(row, want)
		}
	}
	a.straighten()
}

// straighten 把一对一相连的一串格子（以及长连线经过的占位格）摆到同一条直线上，前提是不挤到同层的邻居。
func (a *arranger) straighten() {
	var runs [][]int
	for c, cur := range a.cells {
		if cur.block < 0 || len(cur.prev) == 1 && a.single(cur.prev[0], c) {
			continue
		}
		run := []int{c}
		for at := c; len(a.cells[at].next) == 1 && a.single(at, a.cells[at].next[0]); at = a.cells[at].next[0] {
			run = append(run, a.cells[at].next[0])
		}
		runs = append(runs, run)
	}
	for _, chain := range a.chains {
		if len(chain) > 3 {
			runs = append(runs, chain[1:len(chain)-1])
		}
	}
	for range 2 { // 占位格让开后，模块还能再靠拢一次
		for _, run := range runs {
			a.lineUp(run)
		}
	}
}

// single 报告两个模块是否只与对方相连。
func (a *arranger) single(upper, lower int) bool {
	up, low := a.cells[upper], a.cells[lower]
	return up.block >= 0 && low.block >= 0 && len(up.next) == 1 && len(low.prev) == 1
}

func (a *arranger) lineUp(run []int) {
	sum, lo, hi := float32(0), float32(math.Inf(-1)), float32(math.Inf(1))
	for _, c := range run {
		cur := a.cells[c]
		sum += cur.pos
		for _, row := range a.rows {
			i := slices.Index(row, c)
			if i > 0 {
				left := a.cells[row[i-1]]
				lo = max(lo, left.pos+left.cross/2+blockGap+cur.cross/2)
			}
			if i >= 0 && i+1 < len(row) {
				right := a.cells[row[i+1]]
				hi = min(hi, right.pos-right.cross/2-blockGap-cur.cross/2)
			}
		}
	}
	if len(run) < 2 || lo > hi {
		return
	}
	for _, c := range run {
		a.cells[c].pos = min(hi, max(lo, sum/float32(len(run))))
	}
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
