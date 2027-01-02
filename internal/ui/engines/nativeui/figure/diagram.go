// diagram.go 定义架构图与流程图的内容，并把它换成共享排版包的输入（纯计算，不绘制）。
package figure

import (
	"slices"
	"strings"

	"plume/internal/ui/atoms/layout/graph"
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

const (
	blockGap = float32(20) // 同层模块之间
	layerGap = float32(44) // 相邻两层之间
	bandHead = float32(24) // 分组名称占的高度
	bandPad  = float32(12)
	bandGap  = float32(26)
)

// graph 把图换成排版用的节点与连线；sizes 是各模块的大小，labels 是各条连线名称连同留白的大小。
func (d Diagram) graph(sizes, labels []graph.Size) graph.Graph {
	g := graph.Graph{Nodes: make([]graph.Node, len(d.Blocks)), Links: make([]graph.Link, len(d.Links))}
	for i, sz := range sizes {
		g.Nodes[i].Size = sz
	}
	for i, l := range d.Links {
		g.Links[i] = graph.Link{From: l.From, To: l.To}
		if len(labels) > 0 {
			g.Links[i].Label = labels[i]
		}
	}
	if d.banded() {
		names := d.groups()
		g.Rows = make([]int, len(d.Blocks))
		for i, b := range d.Blocks {
			g.Rows[i] = slices.Index(names, b.Group)
		}
	}
	return g
}

// arrange 按给定大小排版；down 为真时从上往下，否则从左往右。width 仅决定横带铺满的宽度。
func (d Diagram) arrange(sizes, labels []graph.Size, down bool, width float32) graph.Plan {
	return graph.Arrange(d.graph(sizes, labels), graph.Options{
		Down: down, NodeGap: blockGap, LayerGap: layerGap,
		Band: graph.Band{Head: bandHead, Pad: bandPad, Gap: bandGap, Width: width},
	})
}
