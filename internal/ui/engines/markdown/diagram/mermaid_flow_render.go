// mermaid_flow_render.go 实现 flowchart/stateDiagram 分层拓扑自动布局与矢量 SVG 绘制。
package diagram

import (
	"fmt"
	"math"
	"strings"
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

func renderFlowSVG(g *flowGraph, pal MermaidPalette) (string, float64, float64) {
	const fontSize = 13.0
	for _, n := range g.nodes {
		switch n.shape {
		case shapeStateStart, shapeStateEnd:
			n.w, n.h = 22, 22
		case shapeCircle:
			d := max(48.0, estimateTextWidth(n.label, fontSize, false)+24)
			n.w, n.h = d, d
		case shapeDiamond:
			n.w = max(92.0, estimateTextWidth(n.label, fontSize, false)+46)
			n.h = max(56.0, min(88.0, n.w*0.52))
		default:
			n.w = max(84.0, estimateTextWidth(n.label, fontSize, false)+32)
			n.h = 40
		}
	}

	layers := assignFlowLayers(g)
	horiz := g.dir == "LR" || g.dir == "RL"
	totalW, totalH := positionFlowLayers(layers, horiz, len(g.subgraphs) > 0)

	var sb strings.Builder
	sb.Grow(2048)
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`,
		fmtF(totalW), fmtF(totalH), fmtF(totalW), fmtF(totalH))
	fmt.Fprintf(&sb, `<rect x="0" y="0" width="%s" height="%s" rx="10" fill="%s"/>`,
		fmtF(totalW), fmtF(totalH), pal.Surface)

	for idx, sg := range g.subgraphs {
		drawFlowSubgraphSVG(&sb, g, sg, pal.Series[idx%len(pal.Series)], pal)
	}
	for _, e := range g.edges {
		if u, v := g.nodeMap[e.from], g.nodeMap[e.to]; u != nil && v != nil {
			drawFlowEdgeSVG(&sb, u, v, e, horiz, pal)
		}
	}
	for i, n := range g.nodes {
		drawFlowNodeSVG(&sb, n, pal.Series[i%len(pal.Series)], pal)
	}
	sb.WriteString(`</svg>`)
	return sb.String(), totalW, totalH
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

func drawFlowSubgraphSVG(sb *strings.Builder, g *flowGraph, sg *flowSubgraph, stroke string, pal MermaidPalette) {
	if len(sg.nodes) == 0 {
		return
	}
	minX, minY := math.MaxFloat64, math.MaxFloat64
	maxX, maxY := -math.MaxFloat64, -math.MaxFloat64
	for _, id := range sg.nodes {
		if n := g.nodeMap[id]; n != nil {
			minX, minY = min(minX, n.x), min(minY, n.y)
			maxX, maxY = max(maxX, n.x+n.w), max(maxY, n.y+n.h)
		}
	}
	if minX >= maxX {
		return
	}
	const sgPad, titleH = 14.0, 20.0
	fmt.Fprintf(sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="8" fill="%s" stroke="%s" stroke-width="1.2" stroke-dasharray="5 3"/>`,
		fmtF(minX-sgPad), fmtF(minY-sgPad-titleH), fmtF(maxX-minX+sgPad*2), fmtF(maxY-minY+sgPad*2+titleH), pal.Subtle, stroke)
	fmt.Fprintf(sb, `<text x="%s" y="%s" font-family="sans-serif" font-size="11.5" font-weight="600" fill="%s">%s</text>`,
		fmtF(minX-sgPad+10), fmtF(minY-sgPad-4), pal.Muted, escapeXML(sg.title))
}

func drawFlowEdgeSVG(sb *strings.Builder, u, v *flowNode, e flowEdge, horiz bool, pal MermaidPalette) {
	ux, uy := u.x+u.w/2, u.y+u.h/2
	vx, vy := v.x+v.w/2, v.y+v.h/2
	var x1, y1, x2, y2 float64
	if !horiz {
		if vy >= uy {
			x1, y1, x2, y2 = ux, u.y+u.h, vx, v.y
		} else {
			x1, y1, x2, y2 = ux, u.y, vx, v.y+v.h
		}
	} else {
		if vx >= ux {
			x1, y1, x2, y2 = u.x+u.w, uy, v.x, vy
		} else {
			x1, y1, x2, y2 = u.x, uy, v.x+v.w, vy
		}
	}
	sw := 1.4
	if e.thick {
		sw = 2.4
	}
	dash := ""
	if e.dashed {
		dash = ` stroke-dasharray="5 4"`
	}
	var pathD string
	var midX, midY float64
	if !horiz {
		cy := (y1 + y2) / 2
		pathD = fmt.Sprintf("M %s %s C %s %s %s %s %s %s", fmtF(x1), fmtF(y1), fmtF(x1), fmtF(cy), fmtF(x2), fmtF(cy), fmtF(x2), fmtF(y2))
		midX, midY = (x1+x2)/2, cy
	} else {
		cx := (x1 + x2) / 2
		pathD = fmt.Sprintf("M %s %s C %s %s %s %s %s %s", fmtF(x1), fmtF(y1), fmtF(cx), fmtF(y1), fmtF(cx), fmtF(y2), fmtF(x2), fmtF(y2))
		midX, midY = cx, (y1+y2)/2
	}
	fmt.Fprintf(sb, `<path d="%s" fill="none" stroke="%s" stroke-width="%s"%s/>`, pathD, pal.Edge, fmtF(sw), dash)
	if !e.noArrow {
		drawArrowHeadSVG(sb, x1, y1, x2, y2, horiz, pal.Edge)
	}
	if e.bidir {
		drawArrowHeadSVG(sb, x2, y2, x1, y1, horiz, pal.Edge)
	}
	if e.label != "" {
		lw := estimateTextWidth(e.label, 11.5, false) + 10
		fmt.Fprintf(sb, `<rect x="%s" y="%s" width="%s" height="18" rx="4" fill="%s"/>`, fmtF(midX-lw/2), fmtF(midY-9), fmtF(lw), pal.Surface)
		fmt.Fprintf(sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="11.5" fill="%s">%s</text>`, fmtF(midX), fmtF(midY+4), pal.Muted, escapeXML(e.label))
	}
}

func drawArrowHeadSVG(sb *strings.Builder, x1, y1, x2, y2 float64, horiz bool, col string) {
	dx, dy := x2-x1, y2-y1
	if !horiz {
		dx = 0
	} else {
		dy = 0
	}
	if dx == 0 && dy == 0 {
		dy = 1
	}
	ang := math.Atan2(dy, dx)
	const sz = 7.5
	a1, a2 := ang+math.Pi*0.82, ang-math.Pi*0.82
	fmt.Fprintf(sb, `<polygon points="%s,%s %s,%s %s,%s" fill="%s"/>`,
		fmtF(x2), fmtF(y2), fmtF(x2+sz*math.Cos(a1)), fmtF(y2+sz*math.Sin(a1)), fmtF(x2+sz*math.Cos(a2)), fmtF(y2+sz*math.Sin(a2)), col)
}

func drawFlowNodeSVG(sb *strings.Builder, n *flowNode, accent string, pal MermaidPalette) {
	cx, cy := n.x+n.w/2, n.y+n.h/2
	switch n.shape {
	case shapeStateStart:
		fmt.Fprintf(sb, `<circle cx="%s" cy="%s" r="9" fill="%s"/>`, fmtF(cx), fmtF(cy), pal.Text)
		return
	case shapeStateEnd:
		fmt.Fprintf(sb, `<circle cx="%s" cy="%s" r="10" fill="none" stroke="%s" stroke-width="1.6"/><circle cx="%s" cy="%s" r="5.5" fill="%s"/>`,
			fmtF(cx), fmtF(cy), pal.Text, fmtF(cx), fmtF(cy), pal.Text)
		return
	case shapeCircle:
		fmt.Fprintf(sb, `<circle cx="%s" cy="%s" r="%s" fill="%s" stroke="%s" stroke-width="1.4"/>`, fmtF(cx), fmtF(cy), fmtF(n.w/2), pal.Card, accent)
	case shapeDiamond:
		fmt.Fprintf(sb, `<polygon points="%s,%s %s,%s %s,%s %s,%s" fill="%s" stroke="%s" stroke-width="1.4"/>`,
			fmtF(cx), fmtF(n.y), fmtF(n.x+n.w), fmtF(cy), fmtF(cx), fmtF(n.y+n.h), fmtF(n.x), fmtF(cy), pal.Card, accent)
	case shapeHexagon:
		dx := min(14.0, n.w*0.18)
		fmt.Fprintf(sb, `<polygon points="%s,%s %s,%s %s,%s %s,%s %s,%s %s,%s" fill="%s" stroke="%s" stroke-width="1.4"/>`,
			fmtF(n.x+dx), fmtF(n.y), fmtF(n.x+n.w-dx), fmtF(n.y), fmtF(n.x+n.w), fmtF(cy),
			fmtF(n.x+n.w-dx), fmtF(n.y+n.h), fmtF(n.x+dx), fmtF(n.y+n.h), fmtF(n.x), fmtF(cy), pal.Card, accent)
	case shapeStadium:
		fmt.Fprintf(sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="%s" fill="%s" stroke="%s" stroke-width="1.4"/>`,
			fmtF(n.x), fmtF(n.y), fmtF(n.w), fmtF(n.h), fmtF(n.h/2), pal.Card, accent)
	case shapeCylinder:
		fmt.Fprintf(sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="8" fill="%s" stroke="%s" stroke-width="1.4"/><line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1"/>`,
			fmtF(n.x), fmtF(n.y), fmtF(n.w), fmtF(n.h), pal.Card, accent, fmtF(n.x+4), fmtF(n.y+8), fmtF(n.x+n.w-4), fmtF(n.y+8), accent)
	case shapeSubroutine:
		fmt.Fprintf(
			sb,
			`<rect x="%s" y="%s" width="%s" height="%s" rx="5" fill="%s" stroke="%s" stroke-width="1.4"/>`+
				`<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1.2"/>`+
				`<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1.2"/>`,
			fmtF(n.x), fmtF(n.y), fmtF(n.w), fmtF(n.h), pal.Card, accent,
			fmtF(n.x+7), fmtF(n.y), fmtF(n.x+7), fmtF(n.y+n.h), accent,
			fmtF(n.x+n.w-7), fmtF(n.y), fmtF(n.x+n.w-7), fmtF(n.y+n.h), accent,
		)
	case shapeRound:
		fmt.Fprintf(sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="10" fill="%s" stroke="%s" stroke-width="1.4"/>`,
			fmtF(n.x), fmtF(n.y), fmtF(n.w), fmtF(n.h), pal.Card, accent)
	default:
		fmt.Fprintf(sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="6" fill="%s" stroke="%s" stroke-width="1.4"/>`,
			fmtF(n.x), fmtF(n.y), fmtF(n.w), fmtF(n.h), pal.Card, accent)
	}
	fmt.Fprintf(sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="13" fill="%s">%s</text>`,
		fmtF(cx), fmtF(cy+4.5), pal.Text, escapeXML(n.label))
}
