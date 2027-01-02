// mermaid_flow_render.go 实现 flowchart/stateDiagram 的绘制：
// 生成中一行行往下长，写完后停在同一画面，不必换成另一张图。
package diagram

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout/graph"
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
	id, label string
	group     *flowSubgraph // 直接所在的分组；不在分组里为 nil
	shape     flowShape
	tone      int // 出现的先后，决定描边颜色；生成中先不显示的节点也占一个，后来的颜色才不会变
	box       graph.Rect
}

type flowEdge struct {
	from, to, label       string
	dashed, thick, hidden bool
	tail, head            flowTip // 起点一端和终点一端的样子
}

type flowGraph struct {
	dir       string
	nodes     []*flowNode
	nodeMap   map[string]*flowNode
	edges     []flowEdge
	subgraphs []*flowSubgraph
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

// flowLink 是两端都已找到节点或分组的连线；key 是它在源码里的次序，继续往后写也不变。
// u、v 是 FlowScene.place 返回的下标：节点在前，分组接在后面。
type flowLink struct {
	flowEdge
	key, u, v int
}

// FlowScene 是一张排好位置的流程图或状态图；颜色在绘制时按当前色板取，明暗切换不用重新排版。
type FlowScene struct {
	Width, Height float32
	graph         *flowGraph
	links         []flowLink // 含不画出来、只影响位置的隐形连线
	laid          laidOut
}

func newFlowScene(g *flowGraph) *FlowScene {
	sc := &FlowScene{graph: g}
	at := make(map[string]int, len(g.nodes)+len(g.subgraphs))
	for i, n := range g.nodes {
		at[n.id] = i
	}
	for i, sg := range g.subgraphs {
		if sg.linked && sg.members > 0 {
			at[sg.id] = len(g.nodes) + i
		}
	}
	for key, e := range g.edges {
		u, hasU := at[e.from]
		v, hasV := at[e.to]
		if hasU && hasV {
			sc.links = append(sc.links, flowLink{flowEdge: e, key: key, u: u, v: v})
		}
	}
	sc.laid = g.layoutFlow(sc.links)
	for i, n := range g.nodes {
		n.box = sc.laid.plan.Boxes[i]
	}
	sc.Width, sc.Height = sc.laid.width, sc.laid.height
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
	seen   ui.Rect // 此刻看得见的范围，之外的图形不画
}

// Draw 把图画进 r。r 可以正在变大：图从起点一侧贴住 r，另一个方向居中，已画好的部分不会跟着晃动。
func (sc *FlowScene) Draw(p *ui.Painter, r ui.Rect, pal theme.Palette, motion FlowMotion) {
	pen := &flowPen{p: p, ink: inkFromTheme(pal), motion: motion, seen: p.Visible()}
	p.Fill(r, pen.ink.surface, flowCorner)
	p.Clip(r, flowCorner, func() {
		boxes, moved := sc.place(pen, r)
		shown, grown := sc.cue(pen)
		for i := range sc.graph.subgraphs {
			sc.drawGroup(pen, i, boxes)
		}
		for i, l := range sc.links {
			sc.drawLink(pen, i, moved[l.u], moved[l.v], grown[i])
		}
		for i := range sc.graph.subgraphs {
			sc.drawTitle(pen, i, boxes)
		}
		for i, n := range sc.graph.nodes {
			pen.node(n, boxes[i], shown[i])
		}
	})
}

// anchor 返回图固定在哪一点：从起点一侧贴住画布，另一个方向居中。
func (sc *FlowScene) anchor() (x, y float32) {
	switch sc.graph.dir {
	case "BT":
		return 0.5, 1
	case "LR":
		return 0, 0.5
	case "RL":
		return 1, 0.5
	}
	return 0.5, 0
}

// place 返回各节点此刻画在哪里，后面接着各分组的外框；moved 是它们离排好的坐标有多远，连线与名称据此跟着走。
func (sc *FlowScene) place(pen *flowPen, r ui.Rect) (boxes []flowBox, moved [][2]float32) {
	ax, ay := sc.anchor()
	baseX, baseY := float64(sc.Width*ax), float64(sc.Height*ay)
	left, top := float64(r.X+r.W*ax), float64(r.Y+r.H*ay)
	// 图变大时坐标会整体平移，因此动画记的是离固定点多远，已画好的部分不会跟着晃动。
	add := func(name string, i int, b graph.Rect) {
		rest := flowBox{x: float64(b.X+b.W/2) - baseX, y: float64(b.Y+b.H/2) - baseY, w: float64(b.W), h: float64(b.H)}
		at := pen.steer(name, i, rest)
		boxes = append(boxes, flowBox{x: left + at.x, y: top + at.y, w: at.w, h: at.h})
		off := settled(at.x-rest.x, at.y-rest.y)
		moved = append(moved, [2]float32{float32(left-baseX) + off[0], float32(top-baseY) + off[1]})
	}
	for _, n := range sc.graph.nodes {
		add(flowNodeName, n.tone, n.box)
	}
	for i := range sc.graph.subgraphs {
		add(flowGroupName, i, sc.laid.plan.Groups[i+1])
	}
	return boxes, moved
}

// settled 略去换算坐标留下的浮点误差，到位后与成品逐像素一致。
func settled(dx, dy float64) [2]float32 {
	const still = 0.05
	if math.Abs(dx) < still && math.Abs(dy) < still {
		return [2]float32{}
	}
	return [2]float32{float32(dx), float32(dy)}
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
		if i < len(queued) && !queued[i] {
			queued[i], shown[i] = true, pen.grown(flowNodeName, sc.graph.nodes[i].tone)
		}
	}
	for i, l := range sc.links {
		if l.hidden {
			continue
		}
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
	if sc.graph.subgraphs[i].members == 0 {
		return
	}
	show := pen.grown(flowGroupName, i)
	r := boxes[len(sc.graph.nodes)+i].rect(0)
	tint := pen.ink.series[i%len(pen.ink.series)]
	pen.p.Fill(r, pen.ink.subtle.Alpha(show), 8)
	pen.p.StrokeDashed(r, tint.Alpha(show), 8, 1.2)
}

// drawTitle 写出分组的标题；有连线从上面穿过时先垫一层底色，字才看得清。
func (sc *FlowScene) drawTitle(pen *flowPen, i int, boxes []flowBox) {
	if sc.graph.subgraphs[i].members == 0 {
		return
	}
	show := pen.grown(flowGroupName, i)
	r := boxes[len(sc.graph.nodes)+i].rect(0)
	lay := pen.p.ShapeText(sc.graph.subgraphs[i].title, style.Of(style.FontSize(flowNoteSize), style.FontWeight(600)), 0)
	at := ui.Rect{X: r.X + 10, Y: r.Y + flowGroupPad - 2 - lay.Height/2, W: lay.Width, H: lay.Height}
	if sc.laid.struck[i] {
		pen.p.Fill(ui.Rect{X: at.X - 3, Y: at.Y, W: at.W + 6, H: at.H}, pen.ink.surface.Alpha(show), 4)
	}
	pen.p.Text(lay, at.X, at.Y, pen.ink.muted.Alpha(show))
}

// drawLink 画出第 i 条连线的前 part 部分；线到了终点，箭头才出现。from、to 是两端离排好的坐标有多远。
func (sc *FlowScene) drawLink(pen *flowPen, i int, from, to [2]float32, part float32) {
	l, plan := sc.links[i], sc.laid.plan
	rt := plan.Routes[i].Follow(from, to)
	if part <= 0 || len(rt.Pts) < 2 {
		return
	}
	low, high := rt.Pts[0], rt.Pts[0]
	for _, pt := range rt.Pts {
		low = [2]float32{min(low[0], pt[0]), min(low[1], pt[1])}
		high = [2]float32{max(high[0], pt[0]), max(high[1], pt[1])}
	}
	spot := ui.Rect(sc.laid.labels[i])
	spot.X, spot.Y = spot.X+(from[0]+to[0])/2, spot.Y+(from[1]+to[1])/2
	if !pen.visible(ui.Rect{X: low[0] - 12, Y: low[1] - 12, W: high[0] - low[0] + 24, H: high[1] - low[1] + 24}) && !pen.visible(spot) {
		return
	}
	width := flowStroke
	if l.thick {
		width = flowThick
	}
	path := flowPath(plan, rt)
	if l.dashed {
		path.Dash(0, 5, 4)
	}
	if part < 1 {
		path.Trim(0, part)
	}
	pen.p.StrokePath(path, width, pen.ink.edge)
	show := max(0, part*4-3)
	tail, head := plan.Heading(rt)
	pen.tip(l.head, rt.Pts[len(rt.Pts)-1], head, show)
	pen.tip(l.tail, rt.Pts[0], tail, show)
	if show := max(0, 2*part-1); l.label != "" && show > 0 {
		lay := pen.p.ShapeText(l.label, style.FontSize(flowNoteSize), 0)
		pen.p.Fill(spot, pen.ink.surface.Alpha(show), 4)
		pen.p.Text(lay, spot.X+(spot.W-lay.Width)/2, spot.Y+(spot.H-lay.Height)/2, pen.ink.muted.Alpha(show))
	}
}

func flowPath(plan graph.Plan, rt graph.Route) *ui.Path {
	start, strokes := plan.Curve(rt, 0, 0)
	path := &ui.Path{}
	path.MoveTo(start[0], start[1])
	for _, st := range strokes {
		p := st.Pts
		switch st.N {
		case 1:
			path.LineTo(p[0][0], p[0][1])
		case 2:
			path.QuadTo(p[0][0], p[0][1], p[1][0], p[1][1])
		default:
			path.CubeTo(p[0][0], p[0][1], p[1][0], p[1][1], p[2][0], p[2][1])
		}
	}
	return path
}

// tip 在 at 处画出线头，dir 是线头朝外的方向。
func (pen *flowPen) tip(kind flowTip, at, dir [2]float32, show float32) {
	if show <= 0 || kind == tipNone {
		return
	}
	x, y := float64(at[0]), float64(at[1])
	angle := math.Atan2(float64(dir[1]), float64(dir[0]))
	const mark = 4.0 // 叉和圆点的半径
	cx, cy := x-mark*math.Cos(angle), y-mark*math.Sin(angle)
	switch kind {
	case tipCircle:
		pen.p.Fill(flowBox{x: cx, y: cy, w: 2 * mark, h: 2 * mark}.rect(0), pen.ink.edge.Alpha(show), mark)
		return
	case tipCross:
		cross := &ui.Path{}
		for _, side := range []float64{-mark, mark} {
			cross.MoveTo(float32(cx-mark), float32(cy-side)).LineTo(float32(cx+mark), float32(cy+side))
		}
		pen.p.StrokePath(cross, flowStroke, pen.ink.edge.Alpha(show))
		return
	}
	corner := func(turn float64) (float32, float32) {
		return float32(x + flowArrow*math.Cos(angle+turn)), float32(y + flowArrow*math.Sin(angle+turn))
	}
	ax, ay := corner(math.Pi * 0.82)
	bx, by := corner(-math.Pi * 0.82)
	head := &ui.Path{}
	head.MoveTo(at[0], at[1]).LineTo(ax, ay).LineTo(bx, by).Close()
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
