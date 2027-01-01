// mermaid_class_render.go 排好类图与实体关系图的卡片和连线，画成 SVG；连线两端的符号见 mermaid_class_marks.go。
package diagram

import (
	"fmt"
	"strings"

	"plume/internal/ui/atoms/layout/graph"
)

const (
	cardNodeGap   = 36
	cardPortGap   = 26 // 同一边上几条关系的出口相隔多远，符号才不会叠在一起
	cardMinWidth  = 124
	cardLabelSize = 11.0
	cardPageWidth = 760 // 互不相连的几部分并排放，超过这么宽就换行
	cardPartGap   = 40
)

func (n *classNode) size() graph.Size {
	w := max(cardMinWidth, estimateTextWidth(n.name, 13.5, true)+28)
	for _, m := range n.members {
		w = max(w, monoTextWidth(m, 11.5)+20)
	}
	return graph.Size{W: float32(w), H: float32(34 + len(n.members)*20 + 8)}
}

// layout 排好全部卡片。互不相连的几部分各排各的，再一行行摆开，没有关系的卡片放在最后。
func (c *classDiagram) layout() laidOut {
	index := make(map[*classNode]int, len(c.classes))
	for i, n := range c.classes {
		index[n] = i
	}
	links := make([]graph.Link, len(c.rels))
	stem := float32(0)
	for i, rel := range c.rels {
		links[i] = graph.Link{From: index[c.classMap[rel.from]], To: index[c.classMap[rel.to]]}
		if rel.label != "" {
			links[i].Label = graph.Size{W: float32(estimateTextWidth(rel.label, cardLabelSize, false) + 10), H: 18}
		}
		stem = max(stem, rel.tail.length()+markAir, rel.head.length()+markAir)
	}
	out := laidOut{plan: graph.Plan{Down: true, Boxes: make([]graph.Rect, len(c.classes)), Routes: make([]graph.Route, len(links))}}
	out.labels = make([]graph.Rect, len(links))
	x, y, tall := float32(0), float32(0), float32(0)
	for _, part := range splitParts(len(c.classes), links) {
		at := make(map[int]int, len(part.nodes))
		var g graph.Graph
		for k, i := range part.nodes {
			at[i] = k
			g.Nodes = append(g.Nodes, graph.Node{Size: c.classes[i].size()})
		}
		for _, i := range part.links {
			g.Links = append(g.Links, graph.Link{From: at[links[i].From], To: at[links[i].To], Label: links[i].Label})
		}
		laid := arrangeRoomy(g, graph.Options{
			Down: true, NodeGap: cardNodeGap, LayerGap: 2*stem + cardNodeGap, PortGap: cardPortGap, Stem: stem,
		}, false, nil)
		laid.frame(0)
		if x > 0 && x+laid.width > cardPageWidth {
			x, y, tall = 0, y+tall+cardPartGap, 0
		}
		laid.move(x, y)
		x, tall = x+laid.width+cardPartGap, max(tall, laid.height)
		for k, i := range part.nodes {
			out.plan.Boxes[i] = laid.plan.Boxes[k]
		}
		for k, i := range part.links {
			out.plan.Routes[i], out.labels[i] = laid.plan.Routes[k], laid.labels[k]
		}
	}
	out.frame(flowMargin)
	return out
}

// graphPart 是图里互相连着的一部分，记的是节点与连线的下标。
type graphPart struct{ nodes, links []int }

// splitParts 把图拆成互不相连的几部分，按书写次序排列，单独的节点放在最后。
func splitParts(nodes int, links []graph.Link) []graphPart {
	near := make([][]int, nodes)
	for _, l := range links {
		near[l.From], near[l.To] = append(near[l.From], l.To), append(near[l.To], l.From)
	}
	part := make([]int, nodes) // 从 1 起；0 表示还没归类
	var parts []graphPart
	for i := range nodes {
		if part[i] != 0 {
			continue
		}
		parts = append(parts, graphPart{})
		part[i] = len(parts)
		for queue := []int{i}; len(queue) > 0; queue = queue[1:] {
			for _, to := range near[queue[0]] {
				if part[to] == 0 {
					part[to] = len(parts)
					queue = append(queue, to)
				}
			}
		}
	}
	for i, p := range part {
		parts[p-1].nodes = append(parts[p-1].nodes, i)
	}
	for i, l := range links {
		p := &parts[part[l.From]-1]
		p.links = append(p.links, i)
	}
	var linked, single []graphPart
	for _, p := range parts {
		if len(p.links) > 0 {
			linked = append(linked, p)
		} else {
			single = append(single, p)
		}
	}
	return append(linked, single...)
}

func renderClassSVG(cd *classDiagram, pal MermaidPalette) (string, float64, float64) {
	laid := cd.layout()
	w, h := fmtF(float64(laid.width)), fmtF(float64(laid.height))
	var sb strings.Builder
	sb.Grow(4096)
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`, w, h, w, h)
	fmt.Fprintf(&sb, `<rect x="0" y="0" width="%s" height="%s" rx="10" fill="%s"/>`, w, h, pal.Surface)
	for i, rel := range cd.rels {
		writeRelation(&sb, laid.plan, laid.plan.Routes[i], rel, pal)
	}
	for i, rel := range cd.rels {
		if spot := laid.labels[i]; rel.label != "" {
			fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" fill="%s"/>`, svgNum(spot.X), svgNum(spot.Y), svgNum(spot.W), svgNum(spot.H), pal.Surface)
			fmt.Fprintf(&sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="11" fill="%s">%s</text>`,
				svgNum(spot.X+spot.W/2), svgNum(spot.Y+spot.H/2+4), pal.Muted, escapeXML(rel.label))
		}
	}
	for i, n := range cd.classes {
		writeCard(&sb, n, laid.plan.Boxes[i], pal, pal.Series[i%len(pal.Series)])
	}
	sb.WriteString(`</svg>`)
	return sb.String(), float64(laid.width), float64(laid.height)
}

func writeCard(sb *strings.Builder, n *classNode, box graph.Rect, pal MermaidPalette, accent string) {
	fmt.Fprintf(sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="7" fill="%s" stroke="%s" stroke-width="1.4"/>`,
		svgNum(box.X), svgNum(box.Y), svgNum(box.W), svgNum(box.H), pal.Card, accent)
	fmt.Fprintf(sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="13" font-weight="600" fill="%s">%s</text>`,
		svgNum(box.X+box.W/2), svgNum(box.Y+21), pal.Text, escapeXML(n.name))
	fmt.Fprintf(sb, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1"/>`,
		svgNum(box.X), svgNum(box.Y+30), svgNum(box.X+box.W), svgNum(box.Y+30), pal.Border)
	for i, m := range n.members {
		fmt.Fprintf(sb, `<text x="%s" y="%s" font-family="monospace" font-size="11.5" fill="%s">%s</text>`,
			svgNum(box.X+10), svgNum(box.Y+47+float32(i)*20), pal.Muted, escapeXML(m))
	}
}

// monoTextWidth 估算等宽字体的文字宽度：西文每字占 0.61 个字号，汉字占整格。
func monoTextWidth(s string, size float64) float64 {
	var w float64
	for _, r := range s {
		if r < 0x2e80 {
			w += 0.61
		} else {
			w++
		}
	}
	return w * size
}

func svgNum(v float32) string { return fmtF(float64(v)) }
