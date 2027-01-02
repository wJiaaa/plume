// mermaid_draft_steady_test.go 逐行写出带分支、分组和回头线的图，量已经画好的节点挪动多少，超过写死的上限就算退步。
package diagram

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// drift 是一张图从第一行写到最后、再到成品，已经画好的节点一共挪动了多少。
type drift struct {
	farthest float64 // 一步里挪得最远的一个
	total    float64
	lurches  int // 整体跳位的步数：一步里超过三分之一的节点挪动超过 40 像素
	swaps    int // 同一层里两个节点换了先后的次数
}

// draftLimits 是每张样例的上限，换先后的次数一律为 0。同一张图有先声明后连线、边写边连两种写法。
var draftLimits = map[string]drift{
	"branch_with_group":    {farthest: 470, total: 1000, lurches: 0},
	"nested_groups":        {farthest: 90, total: 650, lurches: 1},
	"approval_loops":       {farthest: 60, total: 150, lurches: 0},
	"layered_architecture": {farthest: 110, total: 1800, lurches: 2},
	"three_level_groups":   {farthest: 360, total: 950, lurches: 1},
	"bottom_up":            {farthest: 20, total: 100, lurches: 0},
	"right_to_left":        {farthest: 40, total: 100, lurches: 0},
	"checkout":             {farthest: 330, total: 2200, lurches: 0},
	"order_states":         {farthest: 310, total: 1000, lurches: 1},
	"long_labels":          {farthest: 110, total: 550, lurches: 2},
	"links_to_group":       {farthest: 60, total: 150, lurches: 0},
	"self_and_parallel":    {farthest: 10, total: 50, lurches: 0},
	"chain":                {farthest: 10, total: 50, lurches: 0},
	"crossing":             {farthest: 120, total: 350, lurches: 1},
	"two_way_group":        {farthest: 10, total: 50, lurches: 0},
	"three_tier_declared":  {farthest: 250, total: 3400, lurches: 3},
	"three_tier_inline":    {farthest: 250, total: 2600, lurches: 4},
	"agent_declared":       {farthest: 110, total: 500, lurches: 2},
	"agent_inline":         {farthest: 110, total: 500, lurches: 2},
	"pipeline_declared":    {farthest: 310, total: 450, lurches: 0},
	"pipeline_inline":      {farthest: 720, total: 3750, lurches: 1},
	"login_declared":       {farthest: 540, total: 950, lurches: 0},
	"login_inline":         {farthest: 540, total: 950, lurches: 0},
	"retry_declared":       {farthest: 350, total: 800, lurches: 0},
	"retry_inline":         {farthest: 410, total: 2950, lurches: 2},
}

// drawnAt 返回各节点画在哪里，以图固定不动的那一点为准，和绘制时一样。
func drawnAt(sc *FlowScene) map[string][2]float64 {
	ax, ay := sc.anchor()
	out := make(map[string][2]float64, len(sc.graph.nodes))
	for _, n := range sc.graph.nodes {
		out[n.id] = [2]float64{float64(n.box.X + n.box.W/2 - sc.Width*ax), float64(n.box.Y + n.box.H/2 - sc.Height*ay)}
	}
	return out
}

// step 把画面从 before 换成 now，计入这一步的挪动。
func (d *drift) step(before, now map[string][2]float64, horizontal bool) (far int) {
	const noticeable = 40
	cross, along := 0, 1
	if horizontal {
		cross, along = 1, 0
	}
	var kept []string
	for id, at := range now {
		was, ok := before[id]
		if !ok {
			continue
		}
		kept = append(kept, id)
		moved := math.Hypot(at[0]-was[0], at[1]-was[1])
		d.total += moved
		d.farthest = max(d.farthest, moved)
		if moved > noticeable {
			far++
		}
	}
	if far*3 > len(kept) {
		d.lurches++
	}
	level := func(at map[string][2]float64, a, b string) bool { return math.Abs(at[a][along]-at[b][along]) < 1 }
	for i, a := range kept {
		for _, b := range kept[:i] {
			if level(before, a, b) && level(now, a, b) && (before[a][cross] < before[b][cross]) != (now[a][cross] < now[b][cross]) {
				d.swaps++
			}
		}
	}
	return far
}

func TestDrawnNodesStayPutWhileWriting(t *testing.T) {
	files, err := filepath.Glob("testdata/draft/*.mmd")
	if err != nil || len(files) != len(draftLimits) {
		t.Fatalf("应有 %d 张样例，实际 %d 张：%v", len(draftLimits), len(files), err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".mmd")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			src := string(raw)
			lines := strings.Split(strings.TrimSpace(src), "\n")
			var d drift
			var last *FlowScene
			for n := range lines {
				sc, err := DraftMermaid(strings.Join(lines[:n+1], "\n") + "\n")
				if err != nil {
					t.Fatalf("写完第 %d 行后退回了源码：%v", n+1, err)
				}
				if sc != nil {
					if last != nil {
						d.step(drawnAt(last), drawnAt(sc), sc.graph.horizontal())
					}
					last = sc
				}
			}
			doc, err := ParseMermaid(src)
			if err != nil {
				t.Fatal(err)
			}
			final := newFlowScene(doc.Flow)
			if far := d.step(drawnAt(last), drawnAt(final), final.graph.horizontal()); far > 0 {
				t.Errorf("写完那一刻有 %d 个节点跳开了", far)
			}
			limit := draftLimits[name]
			if d.farthest > limit.farthest || d.total > limit.total || d.lurches > limit.lurches || d.swaps > 0 {
				t.Errorf("挪动超过上限：%+v，上限 %+v", d, limit)
			}
		})
	}
}

// 重开会话时从头画成品，不经过逐行写出的过程，画出来的必须一模一样。
func TestFinishedFlowDependsOnlyOnSource(t *testing.T) {
	files, _ := filepath.Glob("testdata/draft/*.mmd")
	draw := func(file string, drafts bool) string {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		src := string(raw)
		if lines := strings.SplitAfter(src, "\n"); drafts {
			for n := range lines {
				_, _ = DraftMermaid(strings.Join(lines[:n+1], "")) // 只为走一遍边写边画的过程
			}
		}
		doc, err := ParseMermaid(src)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%+v", newFlowScene(doc.Flow).laid)
	}
	fresh := make([]string, len(files))
	for i, file := range files {
		fresh[i] = draw(file, false)
	}
	for i, file := range slices.Backward(files) {
		if draw(file, true) != fresh[i] {
			t.Errorf("%s 边写边画过之后，成品和直接画的不一样", filepath.Base(file))
		}
	}
}

// 每写完一行都要重排一遍，这里量最大那张样例从头写到尾的开销。
func BenchmarkDraftGrowsByLine(b *testing.B) {
	raw, err := os.ReadFile("testdata/draft/checkout.mmd")
	if err != nil {
		b.Fatal(err)
	}
	lines := strings.SplitAfter(string(raw), "\n")
	for b.Loop() {
		for n := range lines {
			if _, err := DraftMermaid(strings.Join(lines[:n+1], "")); err != nil {
				b.Fatal(err)
			}
		}
	}
}
