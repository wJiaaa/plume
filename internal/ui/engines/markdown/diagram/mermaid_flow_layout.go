// mermaid_flow_layout.go 量出流程图与状态图里每个节点的大小，交给共享排版包排好位置，再换算成整张图的坐标。
package diagram

import (
	"math"
	"slices"

	"plume/internal/ui/atoms/layout/graph"
)

const (
	flowNodeGap  = 28
	flowLayerGap = 56
	flowMargin   = 28  // 节点离整张图的边多远
	flowEdgeRoom = 16  // 分组外框、连线和名称离整张图的边多远
	flowEvenMost = 200 // 为了让起点大致居中，窄的一侧最多补这么宽，差得越多补得越慢
	flowEvenSpan = 720 // 补完不超过这么宽，再宽就放不进对话了
)

// laidOut 是排好的图：plan 与 labels 已经算上四周的留白。
type laidOut struct {
	plan          graph.Plan
	labels        []graph.Rect
	struck        []bool // 每个分组的标题有没有被连线穿过
	pinned        bool   // 四周留白时要不要让 plan.Pin 大致居中
	width, height float32
}

// arrangeRoomy 排版并给连线名称选位；名称挤不下时把节点间距放宽再排，留下最不挤的一次。
// 名称不能像内置图表那样省略，因为这里没有别的地方能看到它。
func arrangeRoomy(g graph.Graph, opt graph.Options, flip bool, heads func(graph.Plan) []graph.Rect) laidOut {
	const wider, manyLinks = 1.4, 200
	tries := 4
	// 边写边画的图已经按名称留好了地方，再放宽会让整张图一起挪；线特别多的图放宽也腾不出空位，只会拖慢界面。
	if opt.Steady || len(g.Links) > manyLinks {
		tries = 1
	}
	var best laidOut
	least := math.MaxInt
	for range tries {
		plan := graph.Arrange(g, opt)
		if flip {
			plan.Flip()
		}
		var avoid []graph.Rect
		if heads != nil {
			avoid = heads(plan)
		}
		labels, crowded := plan.PlaceLabels(flowMargin, avoid...)
		if crowded < least {
			best, least = laidOut{plan: plan, labels: labels}, crowded
		}
		if crowded == 0 {
			break
		}
		opt.NodeGap *= wider
	}
	return best
}

// frame 给整张图四周留白，并把全部坐标挪到留白以内；margin 是节点离边多远，外框、连线和名称可以再近一些。
func (l *laidOut) frame(margin float32) {
	left, top := float32(math.Inf(1)), float32(math.Inf(1))
	right, bottom := float32(math.Inf(-1)), float32(math.Inf(-1))
	cover := func(r graph.Rect, margin float32) {
		left, top = min(left, r.X-margin), min(top, r.Y-margin)
		right, bottom = max(right, r.X+r.W+margin), max(bottom, r.Y+r.H+margin)
	}
	for _, b := range l.plan.Boxes {
		cover(b, margin)
	}
	for _, list := range [][]graph.Rect{l.plan.Groups, l.labels} {
		for _, r := range list {
			if r.W > 0 {
				cover(r, min(margin, flowEdgeRoom))
			}
		}
	}
	for _, rt := range l.plan.Routes {
		for _, pt := range rt.Pts {
			cover(graph.Rect{X: pt[0], Y: pt[1]}, min(margin, flowEdgeRoom))
		}
	}
	if l.pinned {
		at, low, high := l.plan.Pin, &left, &right
		if !l.plan.Down {
			low, high = &top, &bottom
		}
		// 窄的一侧多留些白，起点就大致留在正中；图往一边长时，已经画好的部分不会跟着往另一边挪那么多。
		short := (at - *low) - (*high - at)
		room := flowEvenMost * float32(1-math.Exp(-math.Abs(float64(short))/flowEvenMost))
		room = min(room, max(0, flowEvenSpan-(*high-*low)))
		if short > 0 {
			*high += room
		} else {
			*low -= room
		}
	}
	l.move(-left, -top)
	l.width, l.height = right-left, bottom-top
}

func (l *laidOut) move(dx, dy float32) {
	for _, list := range [][]graph.Rect{l.plan.Boxes, l.plan.Groups, l.labels} {
		for i := range list {
			list[i].X, list[i].Y = list[i].X+dx, list[i].Y+dy
		}
	}
	for _, rt := range l.plan.Routes {
		for i := range rt.Pts {
			rt.Pts[i][0], rt.Pts[i][1] = rt.Pts[i][0]+dx, rt.Pts[i][1]+dy
		}
	}
}

func (g *flowGraph) horizontal() bool { return g.dir == "LR" || g.dir == "RL" }

// reversed 报告图是不是从下往上或从右往左。
func (g *flowGraph) reversed() bool { return g.dir == "BT" || g.dir == "RL" }

// dropUnlinked 去掉还没连上线的节点。先列节点、后写连线时，位置要等连线写到才定得下，提前摆出来就得再挪开。
func (g *flowGraph) dropUnlinked() {
	linked := make(map[string]bool, len(g.nodes))
	for _, e := range g.edges {
		linked[e.from], linked[e.to] = true, true
	}
	g.nodes = slices.DeleteFunc(g.nodes, func(n *flowNode) bool {
		if linked[n.id] {
			return false
		}
		for sg := n.group; sg != nil; sg = sg.parent {
			if sg.linked { // 连线指着整个分组，里面的节点就都定得下位置
				return false
			}
		}
		delete(g.nodeMap, n.id)
		return true
	})
	g.countMembers()
}

// size 返回节点外形的大小。
func (n *flowNode) size() graph.Size {
	text := func(room float64) float32 { return float32(estimateTextWidth(n.label, flowFontSize, false) + room) }
	switch n.shape {
	case shapeStateStart, shapeStateEnd:
		return graph.Size{W: 22, H: 22}
	case shapeCircle:
		d := max(48, text(24))
		return graph.Size{W: d, H: d}
	case shapeDiamond:
		w := max(92, text(46))
		return graph.Size{W: w, H: max(56, min(88, w*0.52))}
	default:
		return graph.Size{W: max(84, text(32)), H: 40}
	}
}

// layoutFlow 排好整张图；返回的连线与 links 一一对应。
func (g *flowGraph) layoutFlow(links []flowLink) laidOut {
	in := graph.Graph{Nodes: make([]graph.Node, len(g.nodes)), Groups: g.groupTree()}
	for i, n := range g.nodes {
		in.Nodes[i] = graph.Node{Size: n.size(), Group: g.groupIndex(n.group)}
	}
	for _, l := range links {
		link := graph.Link{From: g.endIndex(l.u), To: g.endIndex(l.v)}
		if l.label != "" {
			link.Label = graph.Size{W: float32(estimateTextWidth(l.label, flowNoteSize, false) + 10), H: 18}
		}
		in.Links = append(in.Links, link)
	}
	opt := graph.Options{Down: !g.horizontal(), NodeGap: flowNodeGap, LayerGap: flowLayerGap, Steady: true}
	out := arrangeRoomy(in, opt, g.reversed(), g.titles)
	out.struck = make([]bool, len(g.subgraphs))
	heads := g.titles(out.plan)
	for i, l := range links {
		if l.hidden {
			continue
		}
		g.meetShape(&out.plan, i, l.u, 0)
		g.meetShape(&out.plan, i, l.v, 1)
		for _, pt := range out.plan.Trace(out.plan.Routes[i]) {
			for k, h := range heads {
				out.struck[k] = out.struck[k] || pt[0] > h.X && pt[0] < h.X+h.W && pt[1] > h.Y && pt[1] < h.Y+h.H
			}
		}
	}
	out.pinned = true
	out.frame(flowMargin)
	return out
}

// titles 返回每个分组标题占的地方；没有成员的分组为零。
func (g *flowGraph) titles(p graph.Plan) []graph.Rect {
	out := make([]graph.Rect, len(g.subgraphs))
	for i, sg := range g.subgraphs {
		if box := p.Groups[i+1]; sg.members > 0 {
			out[i] = graph.Rect{X: box.X, Y: box.Y, W: sg.titleWidth(), H: flowGroupTitle + flowGroupPad/2}
		}
	}
	return out
}

// endIndex 把连线一端换成排版用的下标：节点在前，后面依次是整张图和各个分组。
func (g *flowGraph) endIndex(end int) int {
	if end >= len(g.nodes) {
		return end + 1
	}
	return end
}

// meetShape 让连线的一端贴到节点真正的轮廓上：菱形和圆形只有正中的尖顶才碰到外框，出口偏一点就要往里伸。
func (g *flowGraph) meetShape(plan *graph.Plan, link, end, which int) {
	rt := plan.Routes[link]
	n := len(rt.Pts)
	if end >= len(g.nodes) || n < 2 {
		return
	}
	at, next := &rt.Pts[0], rt.Pts[1]
	if which == 1 {
		at, next = &rt.Pts[n-1], rt.Pts[n-2]
	}
	box := plan.Boxes[end]
	axis := 1 // 线头沿哪个方向碰到节点
	if rt.Loop == !g.horizontal() {
		axis = 0
	}
	half := [2]float32{box.W / 2, box.H / 2}
	mid := [2]float32{box.X + half[0], box.Y + half[1]}
	off := min(1, math.Abs(float64((at[1-axis]-mid[1-axis])/half[1-axis])))
	in := g.nodes[end].shape.inset(off, float64(half[axis]), float64(half[1-axis]))
	if next[axis] > at[axis] {
		in = -in
	}
	at[axis] += float32(in)
}

// inset 返回离边的正中 off（0–1）处，轮廓比外框缩进去多少；half 是缩进方向上的半径，side 是沿着这条边的半径。
func (s flowShape) inset(off, half, side float64) float64 {
	round := func(r float64) float64 { return r - math.Sqrt(max(0, r*r-(off*side)*(off*side))) }
	switch s {
	case shapeDiamond:
		return off * half
	case shapeCircle, shapeStateStart, shapeStateEnd:
		return round(half)
	case shapeStadium:
		if half > side { // 左右两头是半圆，上下是直边
			return round(side)
		}
	case shapeHexagon:
		if half > side {
			return off * min(14, half*0.36)
		}
	}
	return 0
}
