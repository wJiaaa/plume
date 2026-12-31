// mermaid_flow_groups.go 处理流程图的分组：嵌套关系、指向整个分组的连线、外框的大小和给外框留的间距。
package diagram

import (
	"fmt"
	"math"
	"slices"
)

// maxFlowNodeLinks 限制把「指向分组的连线」展开成节点之间的连线后的总数。
const maxFlowNodeLinks = 1 << 16

type flowSubgraph struct {
	id, title string
	parent    *flowSubgraph
	members   int  // 框住的节点数，含里层分组的
	linked    bool // 有连线指着整个分组
}

func (sg *flowSubgraph) contains(n *flowNode) bool {
	for at := n.group; at != nil; at = at.parent {
		if at == sg {
			return true
		}
	}
	return false
}

func (n *flowNode) groupDepth() int {
	depth := 0
	for sg := n.group; sg != nil; sg = sg.parent {
		depth++
	}
	return depth
}

func (g *flowGraph) countMembers() {
	for _, sg := range g.subgraphs {
		sg.members = 0
	}
	for _, n := range g.nodes {
		for sg := n.group; sg != nil; sg = sg.parent {
			sg.members++
		}
	}
}

// resolveGroups 在全部语句读完后认出指着分组名字的连线。读的时候分不清它是节点还是分组，先当成节点记着。
func (g *flowGraph) resolveGroups() error {
	g.countMembers()
	for _, sg := range g.subgraphs {
		n := g.nodeMap[sg.id]
		switch {
		case n == nil || sg.contains(n): // 分组里有个同名节点，连线指的是它
		case sg.members == 0:
			if n.label == n.id {
				n.label = sg.title
			}
		default:
			sg.linked = true
			delete(g.nodeMap, sg.id)
			g.nodes = slices.DeleteFunc(g.nodes, func(other *flowNode) bool { return other == n })
		}
	}
	g.countMembers()
	for _, e := range g.edges {
		if g.insideOwnGroup(e.from, e.to) || g.insideOwnGroup(e.to, e.from) {
			return fmt.Errorf("flowchart link between %q and the subgraph around it", e.from)
		}
	}
	return nil
}

func (g *flowGraph) linkedGroup(id string) *flowSubgraph {
	for _, sg := range g.subgraphs {
		if sg.linked && sg.id == id {
			return sg
		}
	}
	return nil
}

func (g *flowGraph) insideOwnGroup(inner, outer string) bool {
	around := g.linkedGroup(outer)
	if around == nil {
		return false
	}
	if n := g.nodeMap[inner]; n != nil {
		return around.contains(n)
	}
	for sg := g.linkedGroup(inner); sg != nil; sg = sg.parent {
		if sg == around {
			return true
		}
	}
	return false
}

// eachNodeLink 逐条给出决定上下层的节点连线。指向分组的连线等于指向里面的每个节点，整组才会排在同一侧。
func (g *flowGraph) eachNodeLink(visit func(from, to string)) {
	ends := map[string][]string{}
	nodesOf := func(id string) []string {
		if g.nodeMap[id] != nil {
			return []string{id}
		}
		if ids, ok := ends[id]; ok {
			return ids
		}
		var ids []string
		if sg := g.linkedGroup(id); sg != nil {
			for _, n := range g.nodes {
				if sg.contains(n) {
					ids = append(ids, n.id)
				}
			}
		}
		ends[id] = ids
		return ids
	}
	budget := maxFlowNodeLinks
	for _, e := range g.edges {
		if e.from == e.to {
			continue
		}
		from, to := nodesOf(e.from), nodesOf(e.to)
		if budget -= len(from) * len(to); budget < 0 {
			return
		}
		for _, u := range from {
			for _, v := range to {
				visit(u, v)
			}
		}
	}
}

// groupBoxes 按节点此刻的位置算出各分组的外框，包住自己的节点和里层的分组；没有节点的分组大小为 0。
func (g *flowGraph) groupBoxes(nodes []flowBox) []flowBox {
	type extent struct{ x0, y0, x1, y1 float64 }
	index := make(map[*flowSubgraph]int, len(g.subgraphs))
	around := make([]extent, len(g.subgraphs))
	for i, sg := range g.subgraphs {
		index[sg] = i
		around[i] = extent{math.MaxFloat64, math.MaxFloat64, -math.MaxFloat64, -math.MaxFloat64}
	}
	cover := func(sg *flowSubgraph, b extent) {
		if sg != nil {
			e := &around[index[sg]]
			*e = extent{min(e.x0, b.x0), min(e.y0, b.y0), max(e.x1, b.x1), max(e.y1, b.y1)}
		}
	}
	for i, n := range g.nodes {
		b := nodes[i]
		cover(n.group, extent{b.x - b.w/2, b.y - b.h/2, b.x + b.w/2, b.y + b.h/2})
	}
	out := make([]flowBox, len(g.subgraphs))
	for i := len(g.subgraphs) - 1; i >= 0; i-- { // 里层的分组写在外层后面，倒着算才能先有里层
		if g.subgraphs[i].members == 0 {
			continue
		}
		e := around[i]
		e = extent{e.x0 - flowGroupPad, e.y0 - flowGroupPad - flowGroupTitle, e.x1 + flowGroupPad, e.y1 + flowGroupPad}
		cover(g.subgraphs[i].parent, e)
		out[i] = flowBox{x: (e.x0 + e.x1) / 2, y: (e.y0 + e.y1) / 2, w: e.x1 - e.x0, h: e.y1 - e.y0}
	}
	return out
}

// groupBorders 数出从 a 走到 b 要跨出几个分组、再跨进几个分组。
func groupBorders(a, b *flowNode) (leave, enter int) {
	for sg := a.group; sg != nil; sg = sg.parent {
		if !sg.contains(b) {
			leave++
		}
	}
	for sg := b.group; sg != nil; sg = sg.parent {
		if !sg.contains(a) {
			enter++
		}
	}
	return leave, enter
}

// siblingGap 返回同一层相邻两个节点的间距；隔着分组外框时，每个外框都要占地方。
func siblingGap(a, b *flowNode, horiz bool) float64 {
	leave, enter := groupBorders(a, b)
	room := float64(leave+enter) * flowGroupPad
	if horiz { // 横向的图里同一层是上下排的，下面那个分组还有标题
		room += float64(enter) * flowGroupTitle
	}
	return max(flowNodeGap, room)
}

// layerGaps 返回每一层与上一层的间距；有分组在这里结束或开始时，留出外框和标题的位置。
func (g *flowGraph) layerGaps(layers [][]*flowNode, horiz bool) []float64 {
	first, last := map[*flowSubgraph]int{}, map[*flowSubgraph]int{}
	for l, row := range layers {
		for _, n := range row {
			for sg := n.group; sg != nil; sg = sg.parent {
				if _, ok := first[sg]; !ok {
					first[sg] = l
				}
				last[sg] = l
			}
		}
	}
	borders := func(row []*flowNode, at int, edge map[*flowSubgraph]int) int {
		most := 0
		for _, n := range row {
			count := 0
			for sg := n.group; sg != nil; sg = sg.parent {
				if edge[sg] == at {
					count++
				}
			}
			most = max(most, count)
		}
		return most
	}
	title := flowGroupTitle
	if horiz {
		title = 0
	}
	const room = 22.0 // 外框之外还要露出一截连线
	gaps := make([]float64, len(layers))
	for l := 1; l < len(layers); l++ {
		ends, starts := borders(layers[l-1], l-1, last), borders(layers[l], l, first)
		gaps[l] = max(flowLayerGap, float64(ends)*flowGroupPad+float64(starts)*(flowGroupPad+title)+room)
	}
	return gaps
}
