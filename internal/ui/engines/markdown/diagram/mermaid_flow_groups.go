// mermaid_flow_groups.go 处理流程图的分组：嵌套关系、指向整个分组的连线和外框的留白。
package diagram

import (
	"fmt"
	"slices"

	"plume/internal/ui/atoms/layout/graph"
)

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

// groupTree 把分组换成排版用的写法，第一项是整张图；外框四周的留白里，上方要放标题。
func (g *flowGraph) groupTree() []graph.Group {
	out := make([]graph.Group, 1, len(g.subgraphs)+1)
	for _, sg := range g.subgraphs {
		pad := graph.Pad{Left: flowGroupPad, Top: flowGroupPad + flowGroupTitle, Right: flowGroupPad, Bottom: flowGroupPad}
		if g.reversed() && !g.horizontal() { // 从下往上的图排好后要翻过来，标题先留在另一头
			pad.Top, pad.Bottom = pad.Bottom, pad.Top
		}
		out = append(out, graph.Group{Parent: g.groupIndex(sg.parent), Pad: pad, MinW: sg.titleWidth() + 10})
	}
	return out
}

func (g *flowGraph) groupIndex(sg *flowSubgraph) int {
	return slices.Index(g.subgraphs, sg) + 1
}

// titleWidth 返回标题连同左边留白的宽度。
func (sg *flowSubgraph) titleWidth() float32 {
	return float32(estimateTextWidth(sg.title, flowNoteSize, true) + 10)
}
