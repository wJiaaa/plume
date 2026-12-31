// mermaid_flow_layout.go 给流程图与状态图分层并排好位置：先按连线定每个节点在第几层，再逐层摆开。
package diagram

import "slices"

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
	return g.positionLayers(assignFlowLayers(g))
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
	g.eachNodeLink(func(from, to string) {
		adj[from] = append(adj[from], to)
		inDeg[to]++
	})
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

const (
	flowPad      = 28.0
	flowLayerGap = 56.0
	flowNodeGap  = 28.0
)

// positionLayers 给每个节点定下位置，返回整张图的宽高。分组多套一层，留白就多一层，外框才不会压到别的节点或超出图外。
func (g *flowGraph) positionLayers(layers [][]*flowNode) (width, height float64) {
	horiz := g.horizontal()
	depth := 0
	for _, n := range g.nodes {
		depth = max(depth, n.groupDepth())
	}
	side := max(flowPad, float64(depth+1)*flowGroupPad)
	top := side
	if depth > 0 {
		top = float64(depth)*(flowGroupPad+flowGroupTitle) + 18
	}

	// 一行（横向时是一列）里节点排开的长度，和这一行的厚度。
	length, thick := make([]float64, len(layers)), make([]float64, len(layers))
	longest := 0.0
	for l, row := range layers {
		for i, n := range row {
			along, across := n.w, n.h
			if horiz {
				along, across = n.h, n.w
			}
			if i > 0 {
				length[l] += siblingGap(row[i-1], n, horiz)
			}
			length[l] += along
			thick[l] = max(thick[l], across)
		}
		longest = max(longest, length[l])
	}
	gaps := g.layerGaps(layers, horiz)
	depthAt, startAlong := top, side
	if horiz {
		depthAt, startAlong = side, top
	}
	for l, row := range layers {
		if l > 0 {
			depthAt += gaps[l]
		}
		at := startAlong + (longest-length[l])/2
		for i, n := range row {
			if i > 0 {
				at += siblingGap(row[i-1], n, horiz)
			}
			if horiz {
				n.x, n.y = depthAt+(thick[l]-n.w)/2, at
				at += n.h
			} else {
				n.x, n.y = at, depthAt+(thick[l]-n.h)/2
				at += n.w
			}
		}
		depthAt += thick[l]
	}
	if horiz {
		return depthAt + side, longest + top + side
	}
	return longest + side*2, depthAt + side
}
