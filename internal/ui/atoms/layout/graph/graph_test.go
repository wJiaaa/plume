// graph_test.go 用大量随机的图核对排版的硬约束：节点不重叠、分组不圈外人、连线不穿过无关节点、结果每次一样。
package graph

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
)

var plain = Options{Down: true, NodeGap: 28, LayerGap: 56}

func boxes(n int, w, h float32) []Node {
	out := make([]Node, n)
	for i := range out {
		out[i].Size = Size{w, h}
	}
	return out
}

func inside(inner, outer Rect) bool {
	const slack = 0.05
	return inner.X >= outer.X-slack && inner.Y >= outer.Y-slack &&
		inner.X+inner.W <= outer.X+outer.W+slack && inner.Y+inner.H <= outer.Y+outer.H+slack
}

// faults 列出一次排版违反的硬约束。
func faults(g Graph, p Plan) (out []string) {
	report := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	page := Rect{W: p.W, H: p.H}
	holds := func(outer, inner int) bool {
		for ; inner != 0; inner = g.Groups[inner].Parent {
			if inner == outer {
				return true
			}
		}
		return outer == 0
	}
	for i, b := range p.Boxes {
		if !inside(b, page) {
			report("节点 %d 超出整张图：%v，图 %v", i, b, page)
		}
		for k, o := range p.Boxes[:i] {
			if overlap(b, o) > 0.1 {
				report("节点 %d 与 %d 重叠：%v %v", i, k, b, o)
			}
		}
		for k := 1; k < len(g.Groups); k++ {
			box := p.Groups[k]
			if member := holds(k, g.Nodes[i].Group); member && !inside(b, box) {
				report("节点 %d 应在分组 %d 里面：%v %v", i, k, b, box)
			} else if !member && overlap(b, box) > 0.1 {
				report("分组 %d 圈进了外面的节点 %d：%v %v", k, i, box, b)
			}
		}
	}
	for i := 1; i < len(g.Groups); i++ {
		for k := 1; k < i; k++ {
			a, b := p.Groups[i], p.Groups[k]
			switch {
			case a.W == 0 || b.W == 0:
			case holds(k, i):
				if !inside(a, b) {
					report("分组 %d 应整个在分组 %d 里面：%v %v", i, k, a, b)
				}
			case overlap(a, b) > 0.1:
				report("分组 %d 与 %d 重叠：%v %v", i, k, a, b)
			}
		}
	}
	for i, l := range g.Links {
		pts := p.Trace(p.Routes[i])
		if len(pts) == 0 {
			report("连线 %d 没有走法", i)
		}
		for _, pt := range pts {
			if !inside(Rect{X: pt[0], Y: pt[1]}, page) {
				report("连线 %d 超出整张图：%v", i, pt)
				break
			}
		}
		for k, b := range p.Boxes {
			if k != l.From && k != l.To && hits(pts, grow(b, -0.5)) > 0 {
				report("连线 %d（%d 到 %d）穿过了无关的节点 %d", i, l.From, l.To, k)
			}
		}
	}
	return out
}

// randomGraph 随机造一张图：大小不一的节点、嵌套的分组、回头的线、连着自己和连着分组的线。
func randomGraph(r *rand.Rand, nodes, links, groups int) Graph {
	g := Graph{Groups: make([]Group, 1)}
	for i := range groups {
		pad := Pad{Left: 14, Top: 34, Right: 14, Bottom: 14}
		g.Groups = append(g.Groups, Group{Parent: r.IntN(i + 1), Pad: pad, MinW: float32(r.IntN(120))})
	}
	members := make([]int, groups+1)
	for range nodes {
		n := Node{Size: Size{float32(40 + r.IntN(140)), float32(24 + r.IntN(120))}, Group: r.IntN(groups + 1)}
		g.Nodes = append(g.Nodes, n)
		for at := n.Group; at != 0; at = g.Groups[at].Parent {
			members[at]++
		}
	}
	for range links {
		l := Link{From: r.IntN(nodes), To: r.IntN(nodes)}
		if groups > 0 && r.IntN(8) == 0 {
			at, outside := 1+r.IntN(groups), true
			for in := g.Nodes[l.From].Group; in != 0; in = g.Groups[in].Parent {
				outside = outside && in != at
			}
			if outside && members[at] > 0 {
				l.To = nodes + at
			}
		}
		if r.IntN(3) == 0 {
			l.Label = Size{float32(20 + r.IntN(100)), 18}
		}
		g.Links = append(g.Links, l)
	}
	return g
}

func TestRandomGraphsKeepEveryRule(t *testing.T) {
	options := map[string]Options{
		"流程图从上往下": plain,
		"流程图从左往右": {NodeGap: 28, LayerGap: 56},
		"卡片":      {Down: true, NodeGap: 36, LayerGap: 80, PortGap: 26, Stem: 20},
		"边写边画往下长": {Down: true, NodeGap: 28, LayerGap: 56, Steady: true},
		"边写边画往右长": {NodeGap: 28, LayerGap: 56, Steady: true},
	}
	for name, opt := range options {
		bad := 0
		for seed := range uint64(800) {
			r := rand.New(rand.NewPCG(seed, 7))
			nodes := 2 + r.IntN(14)
			groups := r.IntN(6)
			if opt.PortGap > 0 {
				groups = 0
			}
			g := randomGraph(r, nodes, r.IntN(nodes*2), groups)
			p := Arrange(g, opt)
			if list := faults(g, p); len(list) > 0 {
				t.Errorf("%s，第 %d 张（%d 个节点、%d 条线、%d 个分组）：%v", name, seed, nodes, len(g.Links), groups, list[0])
				if bad++; bad > 5 {
					break
				}
			}
			if again := Arrange(g, opt); !reflect.DeepEqual(p, again) {
				t.Fatalf("%s，第 %d 张：同一张图两次排得不一样", name, seed)
			}
		}
	}
}

func BenchmarkArrange(b *testing.B) {
	for name, size := range map[string][3]int{"小图": {8, 9, 1}, "几十个节点": {60, 90, 8}, "上限": {256, 1024, 128}} {
		g := randomGraph(rand.New(rand.NewPCG(3, 9)), size[0], size[1], size[2])
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				Arrange(g, plain).PlaceLabels(28)
			}
		})
	}
}

// 一条条加上连线时，已经排好的两个节点只要还在同一层，先后就不能变。
func TestGrowingGraphKeepsSeats(t *testing.T) {
	opt := Options{Down: true, NodeGap: 28, LayerGap: 56, Steady: true}
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 21))
		nodes := 3 + r.IntN(12)
		g := randomGraph(r, nodes, 2+r.IntN(nodes*2), r.IntN(5))
		here := make([]bool, nodes)
		var before Plan
		for n := range g.Links {
			part := g
			part.Links = g.Links[:n+1]
			now := Arrange(part, opt)
			for i := range nodes {
				for k := range i {
					level := func(p Plan) bool {
						return absf(p.Boxes[i].Y+p.Boxes[i].H/2-p.Boxes[k].Y-p.Boxes[k].H/2) < 0.5
					}
					if here[i] && here[k] && level(before) && level(now) && (before.Boxes[i].X < before.Boxes[k].X) != (now.Boxes[i].X < now.Boxes[k].X) {
						t.Fatalf("第 %d 张加到第 %d 条连线时，节点 %d 和 %d 换了先后", seed, n+1, k, i)
					}
				}
			}
			for _, end := range [2]int{g.Links[n].From, g.Links[n].To} {
				if end < nodes {
					here[end] = true
					continue
				}
				for i, node := range g.Nodes {
					for in := node.Group; in != 0; in = g.Groups[in].Parent {
						here[i] = here[i] || in == end-nodes
					}
				}
			}
			before = now
		}
	}
}
