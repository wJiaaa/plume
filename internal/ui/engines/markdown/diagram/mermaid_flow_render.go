// mermaid_flow_render.go 实现 flowchart/stateDiagram 分层拓扑自动布局与绘制：
// 生成中一行行往下长，写完后停在同一画面，不必换成另一张图。
package diagram

import (
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

type flowShape uint8

const (
	shapeRect flowShape = iota
	shapeRound
	shapeStadium
	shapeDiamond
	shapeCircle
	shapeCylinder
	shapeHexagon
	shapeSubroutine
	shapeStateStart
	shapeStateEnd
)

type flowNode struct {
	id, label, subgraph string
	shape               flowShape
	tone                int // 出现的先后，决定描边颜色；生成中先不显示的节点也占一个，后来的颜色才不会变
	layer, order        int
	x, y, w, h          float64
}

type flowEdge struct {
	from, to, label               string
	dashed, thick, noArrow, bidir bool
}

type flowSubgraph struct {
	id, title string
	nodes     []string
}

type flowGraph struct {
	dir       string
	nodes     []*flowNode
	nodeMap   map[string]*flowNode
	edges     []flowEdge
	subgraphs []*flowSubgraph
}

// layoutFlow 量出每个节点的大小并排好位置，返回整张图的宽高。
func layoutFlow(g *flowGraph) (width, height float64) {
	for _, n := range g.nodes {
		switch n.shape {
		case shapeStateStart, shapeStateEnd:
			n.w, n.h = 22, 22
		case shapeCircle:
			d := max(48.0, estimateTextWidth(n.label, flowFontSize, false)+24)
			n.w, n.h = d, d
		case shapeDiamond:
			n.w = max(92.0, estimateTextWidth(n.label, flowFontSize, false)+46)
			n.h = max(56.0, min(88.0, n.w*0.52))
		default:
			n.w = max(84.0, estimateTextWidth(n.label, flowFontSize, false)+32)
			n.h = 40
		}
	}
	return positionFlowLayers(assignFlowLayers(g), g.horizontal(), len(g.subgraphs) > 0)
}

func (g *flowGraph) horizontal() bool { return g.dir == "LR" || g.dir == "RL" }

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
		delete(g.nodeMap, n.id)
		return true
	})
}

func assignFlowLayers(g *flowGraph) [][]*flowNode {
	nNodes := len(g.nodes)
	if nNodes == 0 {
		return nil
	}
	adj := make(map[string][]string, nNodes)
	inDeg := make(map[string]int, nNodes)
	for _, n := range g.nodes {
		n.layer = 0
		inDeg[n.id] = 0
	}
	for _, e := range g.edges {
		if e.from == e.to || g.nodeMap[e.from] == nil || g.nodeMap[e.to] == nil {
			continue
		}
		adj[e.from] = append(adj[e.from], e.to)
		inDeg[e.to]++
	}
	// 三色 DFS 剥离环回边，避免有环图反复推高层级导致 O(N^2) 切片 OOM。
	state := make(map[string]uint8, nNodes) // 0=未访问, 1=递归栈中, 2=已完成
	dagAdj := make(map[string][]string, nNodes)
	dagInDeg := make(map[string]int, nNodes)
	var dfs func(u string)
	dfs = func(u string) {
		state[u] = 1
		for _, v := range adj[u] {
			if state[v] == 1 {
				continue // 回边不参与层高推升
			}
			dagAdj[u] = append(dagAdj[u], v)
			dagInDeg[v]++
			if state[v] == 0 {
				dfs(v)
			}
		}
		state[u] = 2
	}
	for _, n := range g.nodes {
		if inDeg[n.id] == 0 && state[n.id] == 0 {
			dfs(n.id)
		}
	}
	for _, n := range g.nodes {
		if state[n.id] == 0 {
			dfs(n.id)
		}
	}
	queue := make([]string, 0, nNodes)
	for _, n := range g.nodes {
		if dagInDeg[n.id] == 0 {
			queue = append(queue, n.id)
		}
	}
	for head := 0; head < len(queue); head++ {
		u := queue[head]
		un := g.nodeMap[u]
		for _, v := range dagAdj[u] {
			vn := g.nodeMap[v]
			if vn != nil && un.layer+1 < nNodes && vn.layer < un.layer+1 {
				vn.layer = un.layer + 1
			}
			dagInDeg[v]--
			if dagInDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	maxLayer := 0
	for _, n := range g.nodes {
		maxLayer = max(maxLayer, n.layer)
	}
	if g.dir == "BT" || g.dir == "RL" {
		for _, n := range g.nodes {
			n.layer = maxLayer - n.layer
		}
	}
	layers := make([][]*flowNode, maxLayer+1)
	for _, n := range g.nodes {
		n.order = len(layers[n.layer])
		layers[n.layer] = append(layers[n.layer], n)
	}
	return layers
}

func positionFlowLayers(layers [][]*flowNode, horiz, hasSubgraph bool) (float64, float64) {
	const pad, layerGap, nodeGap = 28.0, 56.0, 28.0
	topPad := pad
	if hasSubgraph {
		// 为顶层 subgraph 边框与标题（sgPad=14 + titleH=20）预留顶部空间，避免 y<0 被裁切。
		topPad = pad + 24.0
	}
	if !horiz {
		layerW, layerH := make([]float64, len(layers)), make([]float64, len(layers))
		maxW := 0.0
		for l, row := range layers {
			for i, n := range row {
				if i > 0 {
					layerW[l] += nodeGap
				}
				layerW[l] += n.w
				layerH[l] = max(layerH[l], n.h)
			}
			maxW = max(maxW, layerW[l])
		}
		curY := topPad
		for l, row := range layers {
			curX := pad + (maxW-layerW[l])/2
			for _, n := range row {
				n.x, n.y = curX, curY+(layerH[l]-n.h)/2
				curX += n.w + nodeGap
			}
			curY += layerH[l] + layerGap
		}
		return maxW + pad*2, curY - layerGap + pad
	}
	colW, colH := make([]float64, len(layers)), make([]float64, len(layers))
	maxH := 0.0
	for l, col := range layers {
		for i, n := range col {
			if i > 0 {
				colH[l] += nodeGap
			}
			colH[l] += n.h
			colW[l] = max(colW[l], n.w)
		}
		maxH = max(maxH, colH[l])
	}
	curX := pad
	for l, col := range layers {
		curY := topPad + (maxH-colH[l])/2
		for _, n := range col {
			n.x, n.y = curX+(colW[l]-n.w)/2, curY
			curY += n.h + nodeGap
		}
		curX += colW[l] + layerGap
	}
	return curX - layerGap + pad, maxH + topPad + pad
}

const (
	flowFontSize   = 13.0
	flowCorner     = float32(10) // 整张图底色的圆角
	flowStroke     = float32(1.4)
	flowThick      = float32(2.4)
	flowArrow      = 7.5
	flowNoteSize   = 11.5 // 连线文字与分组标题的字号
	flowGroupPad   = 14.0
	flowGroupTitle = 20.0
)

// 各类图形在 FlowMotion 里的名字。
const (
	flowNodeName  = "node"
	flowLinkName  = "link"
	flowGroupName = "group"
)

// FlowMotion 给出生成中的图此刻画到哪里；为 nil 时直接画成品。
type FlowMotion interface {
	// Steer 返回第 i 个名为 name 的数此刻该显示多少；目标改变时平滑移过去，首次出现从 born 出发。
	Steer(name string, i int, to, born float64) float64
	// Grown 返回第 i 个名为 name 的图形画出了多少（0–1）；同时到达的几个按调用次序先后开始。
	Grown(name string, i int) float32
}

// flowLink 是两端都已找到节点的连线；key 是它在源码里的次序，继续往后写也不变。
type flowLink struct {
	flowEdge
	key, u, v int
}

// FlowScene 是一张排好位置的流程图或状态图；颜色在绘制时按当前色板取，明暗切换不用重新排版。
type FlowScene struct {
	Width, Height float32
	graph         *flowGraph
	links         []flowLink
	groups        [][]int // 各分组里的节点下标
}

func newFlowScene(g *flowGraph) *FlowScene {
	w, h := layoutFlow(g)
	sc := &FlowScene{Width: float32(w), Height: float32(h), graph: g, groups: make([][]int, len(g.subgraphs))}
	at := make(map[string]int, len(g.nodes))
	for i, n := range g.nodes {
		at[n.id] = i
	}
	for key, e := range g.edges {
		u, hasU := at[e.from]
		v, hasV := at[e.to]
		if hasU && hasV {
			sc.links = append(sc.links, flowLink{flowEdge: e, key: key, u: u, v: v})
		}
	}
	for i, sg := range g.subgraphs {
		for _, id := range sg.nodes {
			if k, ok := at[id]; ok {
				sc.groups[i] = append(sc.groups[i], k)
			}
		}
	}
	return sc
}

// Shapes 依次报告各类图形的名字与编号上限，供动画把已有的图形记为早已画好。
func (sc *FlowScene) Shapes(each func(name string, n int)) {
	last := 0
	for _, n := range sc.graph.nodes {
		last = max(last, n.tone+1)
	}
	each(flowNodeName, last)
	each(flowLinkName, len(sc.graph.edges))
	each(flowGroupName, len(sc.graph.subgraphs))
}

// flowBox 是图形此刻的中心与大小，单位与元素坐标相同。
type flowBox struct{ x, y, w, h float64 }

func (b flowBox) rect(grow float64) ui.Rect {
	return ui.Rect{
		X: float32(b.x - b.w/2 - grow), Y: float32(b.y - b.h/2 - grow),
		W: float32(b.w + 2*grow), H: float32(b.h + 2*grow),
	}
}

// flowPen 是一次绘制的画笔。
type flowPen struct {
	p      *ui.Painter
	ink    mermaidInk
	motion FlowMotion
	horiz  bool
	seen   ui.Rect // 此刻看得见的范围，之外的图形不画
}

// Draw 把图画进 r。r 可以正在变大：图从起点一侧贴住 r，另一个方向居中，已画好的部分不会跟着晃动。
func (sc *FlowScene) Draw(p *ui.Painter, r ui.Rect, pal theme.Palette, motion FlowMotion) {
	pen := &flowPen{p: p, ink: inkFromTheme(pal), motion: motion, horiz: sc.graph.horizontal(), seen: p.Visible()}
	p.Fill(r, pen.ink.surface, flowCorner)
	p.Clip(r, flowCorner, func() {
		boxes := sc.place(pen, r)
		shown, grown := sc.cue(pen)
		for i := range sc.graph.subgraphs {
			sc.drawGroup(pen, i, boxes)
		}
		for i, l := range sc.links {
			pen.link(l, boxes[l.u], boxes[l.v], grown[i])
		}
		for i, n := range sc.graph.nodes {
			pen.node(n, boxes[i], shown[i])
		}
	})
}

// place 返回各节点此刻的位置。
func (sc *FlowScene) place(pen *flowPen, r ui.Rect) []flowBox {
	ax, ay := 0.5, 0.0
	switch sc.graph.dir {
	case "BT":
		ay = 1
	case "LR":
		ax, ay = 0, 0.5
	case "RL":
		ax, ay = 1, 0.5
	}
	baseX, baseY := float64(sc.Width)*ax, float64(sc.Height)*ay
	left, top := float64(r.X)+float64(r.W)*ax, float64(r.Y)+float64(r.H)*ay
	out := make([]flowBox, len(sc.graph.nodes))
	for i, n := range sc.graph.nodes {
		at := pen.steer(flowNodeName, n.tone, flowBox{x: n.x + n.w/2 - baseX, y: n.y + n.h/2 - baseY, w: n.w, h: n.h})
		out[i] = flowBox{x: left + at.x, y: top + at.y, w: at.w, h: at.h}
	}
	return out
}

func (pen *flowPen) steer(name string, i int, to flowBox) flowBox {
	if pen.motion == nil {
		return to
	}
	for k, v := range []*float64{&to.x, &to.y, &to.w, &to.h} {
		*v = pen.motion.Steer(name, i*4+k, *v, *v)
	}
	return to
}

func (pen *flowPen) grown(name string, i int) float32 {
	if pen.motion == nil {
		return 1
	}
	return pen.motion.Grown(name, i)
}

// cue 返回节点与连线各画出了多少。按源码里的次序排队：先有起点，再画连线，然后出现它通到的节点。
func (sc *FlowScene) cue(pen *flowPen) (shown, grown []float32) {
	shown, grown = make([]float32, len(sc.graph.nodes)), make([]float32, len(sc.links))
	queued := make([]bool, len(shown))
	node := func(i int) {
		if !queued[i] {
			queued[i], shown[i] = true, pen.grown(flowNodeName, sc.graph.nodes[i].tone)
		}
	}
	for i, l := range sc.links {
		node(l.u)
		grown[i] = pen.grown(flowLinkName, l.key)
		node(l.v)
	}
	for i := range shown {
		node(i)
	}
	return shown, grown
}

func (sc *FlowScene) drawGroup(pen *flowPen, i int, boxes []flowBox) {
	if len(sc.groups[i]) == 0 {
		return
	}
	x0, y0, x1, y1 := math.MaxFloat64, math.MaxFloat64, -math.MaxFloat64, -math.MaxFloat64
	for _, k := range sc.groups[i] {
		b := boxes[k]
		x0, y0 = min(x0, b.x-b.w/2), min(y0, b.y-b.h/2)
		x1, y1 = max(x1, b.x+b.w/2), max(y1, b.y+b.h/2)
	}
	x0, y0 = x0-flowGroupPad, y0-flowGroupPad-flowGroupTitle
	x1, y1 = x1+flowGroupPad, y1+flowGroupPad
	show := pen.grown(flowGroupName, i)
	r := ui.Rect{X: float32(x0), Y: float32(y0), W: float32(x1 - x0), H: float32(y1 - y0)}
	tint := pen.ink.series[i%len(pen.ink.series)]
	pen.p.Fill(r, pen.ink.subtle.Alpha(show), 8)
	pen.p.StrokeDashed(r, tint.Alpha(show), 8, 1.2)
	lay := pen.p.ShapeText(sc.graph.subgraphs[i].title, style.Of(style.FontSize(flowNoteSize), style.FontWeight(600)), 0)
	pen.p.Text(lay, r.X+10, r.Y+flowGroupPad-2-lay.Height/2, pen.ink.muted.Alpha(show))
}

// link 画出连线的前 part 部分；线到了终点，箭头才出现。
func (pen *flowPen) link(l flowLink, u, v flowBox, part float32) {
	if part <= 0 {
		return
	}
	x1, y1, x2, y2 := flowPorts(u, v, pen.horiz)
	area := ui.Rect{
		X: float32(min(x1, x2)) - 80, Y: float32(min(y1, y2)) - 12,
		W: float32(math.Abs(x2-x1)) + 160, H: float32(math.Abs(y2-y1)) + 24,
	}
	if !pen.visible(area) {
		return
	}
	width := flowStroke
	if l.thick {
		width = flowThick
	}
	midX, midY := (x1+x2)/2, (y1+y2)/2
	path := &ui.Path{}
	path.MoveTo(float32(x1), float32(y1))
	if pen.horiz {
		path.CubeTo(float32(midX), float32(y1), float32(midX), float32(y2), float32(x2), float32(y2))
	} else {
		path.CubeTo(float32(x1), float32(midY), float32(x2), float32(midY), float32(x2), float32(y2))
	}
	if l.dashed {
		path.Dash(0, 5, 4)
	}
	if part < 1 {
		path.Trim(0, part)
	}
	pen.p.StrokePath(path, width, pen.ink.edge)
	tip := max(0, part*4-3)
	if !l.noArrow {
		pen.arrow(x1, y1, x2, y2, tip)
	}
	if l.bidir {
		pen.arrow(x2, y2, x1, y1, tip)
	}
	if show := max(0, 2*part-1); l.label != "" && show > 0 {
		w := float32(estimateTextWidth(l.label, flowNoteSize, false) + 10)
		lay := pen.p.ShapeText(l.label, style.FontSize(flowNoteSize), 0)
		box := ui.Rect{X: float32(midX) - w/2, Y: float32(midY) - 9, W: w, H: 18}
		pen.p.Fill(box, pen.ink.surface.Alpha(show), 4)
		pen.p.Text(lay, float32(midX)-lay.Width/2, float32(midY)-lay.Height/2, pen.ink.muted.Alpha(show))
	}
}

// flowPorts 返回连线从 u 出发与到达 v 的位置：顺着排列方向取相对的两条边。
func flowPorts(u, v flowBox, horiz bool) (x1, y1, x2, y2 float64) {
	if horiz {
		if v.x >= u.x {
			return u.x + u.w/2, u.y, v.x - v.w/2, v.y
		}
		return u.x - u.w/2, u.y, v.x + v.w/2, v.y
	}
	if v.y >= u.y {
		return u.x, u.y + u.h/2, v.x, v.y - v.h/2
	}
	return u.x, u.y - u.h/2, v.x, v.y + v.h/2
}

func (pen *flowPen) arrow(x1, y1, x2, y2 float64, show float32) {
	if show <= 0 {
		return
	}
	dx, dy := 0.0, y2-y1
	if pen.horiz {
		dx, dy = x2-x1, 0
	}
	if dx == 0 && dy == 0 {
		dy = 1
	}
	angle := math.Atan2(dy, dx)
	corner := func(turn float64) (float32, float32) {
		return float32(x2 + flowArrow*math.Cos(angle+turn)), float32(y2 + flowArrow*math.Sin(angle+turn))
	}
	ax, ay := corner(math.Pi * 0.82)
	bx, by := corner(-math.Pi * 0.82)
	head := &ui.Path{}
	head.MoveTo(float32(x2), float32(y2)).LineTo(ax, ay).LineTo(bx, by).Close()
	pen.p.FillPath(head, pen.ink.edge.Alpha(show))
}

func (pen *flowPen) node(n *flowNode, b flowBox, show float32) {
	if show <= 0 || !pen.visible(b.rect(4)) {
		return
	}
	pen.outline(n.shape, b, pen.ink.series[n.tone%len(pen.ink.series)].Alpha(show), show)
	if n.shape == shapeStateStart || n.shape == shapeStateEnd {
		return
	}
	lay := pen.p.ShapeText(n.label, style.FontSize(flowFontSize), 0)
	pen.p.Text(lay, float32(b.x)-lay.Width/2, float32(b.y)-lay.Height/2, pen.ink.text.Alpha(show))
}

// outline 画出节点的外形；描边压在边线正中，与 SVG 图表的画法一致。
func (pen *flowPen) outline(shape flowShape, b flowBox, edge style.Color, show float32) {
	card, text := pen.ink.card.Alpha(show), pen.ink.text.Alpha(show)
	half := float64(flowStroke / 2)
	round := func(radius float32) {
		pen.p.Fill(b.rect(0), card, radius)
		pen.p.Border(b.rect(half), edge, flowStroke, radius+flowStroke/2)
	}
	polygon := func(pts ...[2]float64) {
		path := &ui.Path{}
		for i, pt := range pts {
			if i == 0 {
				path.MoveTo(float32(pt[0]), float32(pt[1]))
			} else {
				path.LineTo(float32(pt[0]), float32(pt[1]))
			}
		}
		path.Close().Join(ui.MiterJoin)
		pen.p.FillPath(path, card)
		pen.p.StrokePath(path, flowStroke, edge)
	}
	x0, y0, x1, y1 := b.x-b.w/2, b.y-b.h/2, b.x+b.w/2, b.y+b.h/2
	rule := func(ax, ay, bx, by float64) {
		pen.p.Line(float32(ax), float32(ay), float32(bx), float32(by), 1.2, edge)
	}
	switch shape {
	case shapeStateStart:
		pen.p.Fill(flowBox{x: b.x, y: b.y, w: 18, h: 18}.rect(0), text, 9)
	case shapeStateEnd:
		pen.p.Border(flowBox{x: b.x, y: b.y, w: 20, h: 20}.rect(0.8), text, 1.6, 10.8)
		pen.p.Fill(flowBox{x: b.x, y: b.y, w: 11, h: 11}.rect(0), text, 5.5)
	case shapeDiamond:
		polygon([2]float64{b.x, y0}, [2]float64{x1, b.y}, [2]float64{b.x, y1}, [2]float64{x0, b.y})
	case shapeHexagon:
		in := min(14.0, b.w*0.18)
		polygon(
			[2]float64{x0 + in, y0}, [2]float64{x1 - in, y0}, [2]float64{x1, b.y},
			[2]float64{x1 - in, y1}, [2]float64{x0 + in, y1}, [2]float64{x0, b.y},
		)
	case shapeCircle, shapeStadium:
		round(float32(b.h / 2))
	case shapeCylinder:
		round(8)
		rule(x0+4, y0+8, x1-4, y0+8)
	case shapeSubroutine:
		round(5)
		rule(x0+7, y0, x0+7, y1)
		rule(x1-7, y0, x1-7, y1)
	case shapeRound:
		round(10)
	default:
		round(6)
	}
}

func (pen *flowPen) visible(r ui.Rect) bool {
	v := pen.seen
	return r.X < v.X+v.W && r.X+r.W > v.X && r.Y < v.Y+v.H && r.Y+r.H > v.Y
}

// DraftMermaid 排出还没写完的 Mermaid 此刻能画的部分；src 只应包含已经写完整的行。
// 返回 nil 图与 nil 错误表示还画不出来（或这类图要写完才画）；返回错误表示这段写法画不成图，应显示源码。
func DraftMermaid(src string) (*FlowScene, error) {
	lines, err := preprocessMermaidLines(src)
	if err != nil {
		if err == errEmptyMermaid {
			return nil, nil
		}
		return nil, err
	}
	kind, dir, err := mermaidHead(lines[0])
	if err != nil || kind != MermaidFlowchart && kind != MermaidState {
		return nil, err
	}
	g, err := parseFlow(kind, dir, lines[1:], true)
	if err != nil {
		return nil, err
	}
	if g.dropUnlinked(); len(g.nodes) == 0 {
		return nil, nil
	}
	return newFlowScene(g), nil
}
