// gallery_lineage.go 实现画廊作品衍生谱系家族提取（FamilyOf）与单列拓扑连线排布（BuildLineageTree）。
package image

import (
	"sort"
	"strings"
	"time"
)

// FamilyNode 描述谱系图中的单个图片节点。
type FamilyNode struct {
	ID      string
	At      time.Time
	Index   int
	Parents []string
}

// TreeLink 描述谱系单列排布中从父行指向子行的向下连线。
// Lane == -1 表示相邻两行直接竖线连接；Lane >= 0 表示左侧折线槽道号（从列向外 0, 1, ...）。
type TreeLink struct {
	From   int
	To     int
	Lane   int
	OnPath bool
}

// LineageTree 描述单个作品家族排布后的节点顺序、所有连线及所需左侧槽道总数。
type LineageTree struct {
	Order []FamilyNode
	Links []TreeLink
	Lanes int
}

func compareFamilyNode(a, b FamilyNode) int {
	if a.At.Before(b.At) {
		return -1
	}
	if a.At.After(b.At) {
		return 1
	}
	if a.Index != b.Index {
		if a.Index < b.Index {
			return -1
		}
		return 1
	}
	return strings.Compare(a.ID, b.ID)
}

func cloneFamilyNode(n FamilyNode) FamilyNode {
	out := n
	if len(n.Parents) > 0 {
		out.Parents = append([]string(nil), n.Parents...)
	}
	return out
}

// FamilyOf 从全量谱系节点中提取与目标 ID 连通的整个家族，按时间与批次顺序升序返回。
func FamilyOf(id string, nodes map[string]FamilyNode) []FamilyNode {
	if _, ok := nodes[id]; !ok {
		return nil
	}
	children := make(map[string][]string, len(nodes))
	for _, node := range nodes {
		for _, parent := range node.Parents {
			children[parent] = append(children[parent], node.ID)
		}
	}
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, next := range nodes[cur].Parents {
			if !seen[next] {
				if _, exists := nodes[next]; exists {
					seen[next] = true
					queue = append(queue, next)
				}
			}
		}
		for _, next := range children[cur] {
			if !seen[next] {
				if _, exists := nodes[next]; exists {
					seen[next] = true
					queue = append(queue, next)
				}
			}
		}
	}
	family := make([]FamilyNode, 0, len(seen))
	for memberID := range seen {
		family = append(family, cloneFamilyNode(nodes[memberID]))
	}
	sort.Slice(family, func(i, j int) bool {
		return compareFamilyNode(family[i], family[j]) < 0
	})
	return family
}

// BuildLineageTree 按深度优先拓扑顺序排布单个家族（多父合流等待全部父节点出现以确保所有连线向下），
// 标记当前节点的祖先路径并贪心分配互不重叠的左侧槽道。
func BuildLineageTree(family []FamilyNode, current string) LineageTree {
	members := make(map[string]FamilyNode, len(family))
	for _, node := range family {
		members[node.ID] = cloneFamilyNode(node)
	}
	parentsOf := func(node FamilyNode) []string {
		if len(node.Parents) == 0 {
			return nil
		}
		seen := make(map[string]bool, len(node.Parents))
		out := make([]string, 0, len(node.Parents))
		for _, p := range node.Parents {
			if p == node.ID || seen[p] {
				continue
			}
			if _, ok := members[p]; !ok {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
		return out
	}

	children := make(map[string][]FamilyNode, len(family))
	for _, node := range family {
		for _, p := range parentsOf(node) {
			children[p] = append(children[p], members[node.ID])
		}
	}
	for parentID := range children {
		list := children[parentID]
		sort.Slice(list, func(i, j int) bool {
			return compareFamilyNode(list[i], list[j]) < 0
		})
		children[parentID] = list
	}

	sortedFamily := make([]FamilyNode, 0, len(family))
	for _, node := range family {
		sortedFamily = append(sortedFamily, members[node.ID])
	}
	sort.Slice(sortedFamily, func(i, j int) bool {
		return compareFamilyNode(sortedFamily[i], sortedFamily[j]) < 0
	})

	order := make([]FamilyNode, 0, len(family))
	seen := make(map[string]bool, len(family))
	visit := func(start FamilyNode) {
		// 使用显式栈防止深链路递归爆栈；子节点逆序压栈使最早分支先展开。
		stack := []FamilyNode{start}
		for len(stack) > 0 {
			node := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[node.ID] {
				continue
			}
			seen[node.ID] = true
			order = append(order, node)
			var ready []FamilyNode
			for _, child := range children[node.ID] {
				if seen[child.ID] {
					continue
				}
				allReady := true
				for _, p := range parentsOf(child) {
					if !seen[p] {
						allReady = false
						break
					}
				}
				if allReady {
					ready = append(ready, child)
				}
			}
			for i := len(ready) - 1; i >= 0; i-- {
				stack = append(stack, ready[i])
			}
		}
	}
	for _, node := range sortedFamily {
		if len(parentsOf(node)) == 0 {
			visit(node)
		}
	}
	// 极端异常环兜底：保证所有家族成员都被列出而不丢失。
	for _, node := range sortedFamily {
		visit(node)
	}

	row := make(map[string]int, len(order))
	for i, node := range order {
		row[node.ID] = i
	}
	path := make(map[string]bool)
	climb := []string{current}
	for len(climb) > 0 {
		id := climb[len(climb)-1]
		climb = climb[:len(climb)-1]
		if path[id] {
			continue
		}
		node, ok := members[id]
		if !ok {
			continue
		}
		path[id] = true
		climb = append(climb, parentsOf(node)...)
	}

	links := make([]TreeLink, 0)
	for _, node := range order {
		for _, p := range parentsOf(node) {
			from, to := row[p], row[node.ID]
			if from > to {
				from, to = to, from
			}
			links = append(links, TreeLink{
				From:   from,
				To:     to,
				Lane:   -1,
				OnPath: path[p] && path[node.ID],
			})
		}
	}

	// 非相邻连线按区间端点闭区间判冲突，贪心分配最近空槽以保证折线不重叠也不共用端点折臂。
	type span struct{ from, to int }
	var taken [][]span
	bentIdx := make([]int, 0, len(links))
	for i, link := range links {
		if link.To != link.From+1 {
			bentIdx = append(bentIdx, i)
		}
	}
	sort.Slice(bentIdx, func(i, j int) bool {
		a, b := links[bentIdx[i]], links[bentIdx[j]]
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})
	for _, idx := range bentIdx {
		link := links[idx]
		lane := -1
		for l, spans := range taken {
			free := true
			for _, sp := range spans {
				if !(sp.to < link.From || sp.from > link.To) {
					free = false
					break
				}
			}
			if free {
				lane = l
				break
			}
		}
		if lane == -1 {
			lane = len(taken)
			taken = append(taken, nil)
		}
		taken[lane] = append(taken[lane], span{from: link.From, to: link.To})
		links[idx].Lane = lane
	}

	return LineageTree{
		Order: order,
		Links: links,
		Lanes: len(taken),
	}
}
