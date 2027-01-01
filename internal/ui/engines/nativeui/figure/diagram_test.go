// diagram_test.go 校验架构图排版：模块不重叠、不出界，回头的连线不打乱次序，分组排成横带。
package figure

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout/graph"
)

func evenSizes(n int) []graph.Size {
	out := make([]graph.Size, n)
	for i := range out {
		out[i] = graph.Size{W: 90, H: 36}
	}
	return out
}

// labelBoxes 返回每条连线名称连同留白的大小。
func labelBoxes(d Diagram) []graph.Size {
	out := make([]graph.Size, len(d.Links))
	for i, l := range d.Links {
		if l.Label != "" {
			out[i] = graph.Size{W: float32(len(l.Label))*5 + 8, H: 16}
		}
	}
	return out
}

func overlap(a, b graph.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func buildDiagram(t *testing.T, ids []string, links [][2]string) Diagram {
	t.Helper()
	var blocks []Block
	var raw []RawLink
	for _, id := range ids {
		blocks = append(blocks, Block{ID: id})
	}
	for _, l := range links {
		raw = append(raw, RawLink{From: l[0], To: l[1], Label: "说明"})
	}
	d, problems := NewDiagram(blocks, raw)
	if len(problems) > 0 {
		t.Fatalf("不应有问题：%v", problems)
	}
	return d
}

func TestDiagramLayoutKeepsBlocksApart(t *testing.T) {
	cases := map[string]Diagram{
		"一条线":  buildDiagram(t, []string{"a", "b", "c"}, [][2]string{{"a", "b"}, {"b", "c"}}),
		"有回头路": buildDiagram(t, []string{"a", "b", "c", "d"}, [][2]string{{"a", "b"}, {"b", "c"}, {"c", "a"}, {"b", "d"}}),
		"互相指向": buildDiagram(t, []string{"a", "b"}, [][2]string{{"a", "b"}, {"b", "a"}}),
		"没有连线": buildDiagram(t, []string{"a", "b", "c"}, nil),
		"全连接": buildDiagram(t, []string{"a", "b", "c", "d", "e"}, [][2]string{
			{"a", "b"}, {"a", "c"}, {"a", "d"}, {"a", "e"}, {"b", "c"}, {"b", "d"}, {"b", "e"}, {"c", "d"}, {"c", "e"}, {"d", "e"},
		}),
	}
	for name, d := range cases {
		for _, down := range []bool{false, true} {
			p := d.arrange(evenSizes(len(d.Blocks)), labelBoxes(d), down, 680)
			if len(p.Boxes) != len(d.Blocks) || len(p.Routes) != len(d.Links) {
				t.Fatalf("%s：模块或连线数量不对：%d %d", name, len(p.Boxes), len(p.Routes))
			}
			for i, a := range p.Boxes {
				if a.X < -0.5 || a.Y < -0.5 || a.X+a.W > p.W+0.5 || a.Y+a.H > p.H+0.5 {
					t.Errorf("%s down=%v：模块 %d 超出画布 %+v（%.0f×%.0f）", name, down, i, a, p.W, p.H)
				}
				for j := i + 1; j < len(p.Boxes); j++ {
					if overlap(a, p.Boxes[j]) {
						t.Errorf("%s down=%v：模块 %d 与 %d 重叠", name, down, i, j)
					}
				}
			}
			for i, rt := range p.Routes {
				for _, pt := range rt.Pts {
					if pt[0] < -0.5 || pt[1] < -0.5 || pt[0] > p.W+0.5 || pt[1] > p.H+0.5 {
						t.Errorf("%s down=%v：连线 %d 超出画布 %v（%.0f×%.0f）", name, down, i, pt, p.W, p.H)
					}
				}
			}
		}
	}
}

func TestDiagramFollowsArrowsAndGroups(t *testing.T) {
	d := buildDiagram(t, []string{"开始", "检查", "完成"}, [][2]string{{"开始", "检查"}, {"检查", "开始"}, {"检查", "完成"}})
	p := d.arrange(evenSizes(3), labelBoxes(d), true, 680)
	if !(p.Boxes[0].Y < p.Boxes[1].Y && p.Boxes[1].Y < p.Boxes[2].Y) {
		t.Fatalf("回头的连线不应打乱先后：%+v", p.Boxes)
	}
	if d.Start() != 0 || len(d.Out(1)) != 2 {
		t.Fatalf("起点或分岔不对：start=%d out=%v", d.Start(), d.Out(1))
	}

	d = buildDiagram(t, []string{"网页", "接口", "库"}, [][2]string{{"网页", "接口"}, {"库", "接口"}})
	for i, group := range []string{"前", "中", "后"} {
		d.Blocks[i].Group = group
	}
	p = d.arrange(evenSizes(3), labelBoxes(d), true, 680)
	if len(p.Bands) != 3 || !(p.Boxes[0].Y < p.Boxes[1].Y && p.Boxes[1].Y < p.Boxes[2].Y) {
		t.Fatalf("分组应按书写次序从上到下排成横带：bands=%d boxes=%+v", len(p.Bands), p.Boxes)
	}
}

func TestDiagramLabelsStayClear(t *testing.T) {
	cases := map[string]Diagram{
		"长线与两条回线": buildDiagram(t, []string{"提交", "主管", "判断", "总监", "人事"}, [][2]string{
			{"提交", "主管"}, {"主管", "判断"}, {"判断", "总监"}, {"判断", "人事"}, {"总监", "人事"}, {"主管", "提交"}, {"总监", "提交"},
		}),
		"一分三":  buildDiagram(t, []string{"a", "b", "c", "d"}, [][2]string{{"a", "b"}, {"a", "c"}, {"a", "d"}}),
		"互相指向": buildDiagram(t, []string{"a", "b"}, [][2]string{{"a", "b"}, {"b", "a"}}),
	}
	for name, d := range cases {
		for _, down := range []bool{false, true} {
			p := d.arrange(evenSizes(len(d.Blocks)), labelBoxes(d), down, 680)
			labels, _ := p.PlaceLabels(60)
			for i, a := range labels {
				for k, b := range p.Boxes {
					if overlap(a, b) {
						t.Errorf("%s down=%v：名称 %d 压住模块 %d：%+v %+v", name, down, i, k, a, b)
					}
				}
				for k, b := range labels[:i] {
					if overlap(a, b) {
						t.Errorf("%s down=%v：名称 %d 与 %d 重叠：%+v %+v", name, down, i, k, a, b)
					}
				}
			}
		}
	}
}

func TestChainStaysOnOneLine(t *testing.T) {
	d, problems := NewDiagram(
		[]Block{{ID: "a", Label: "输入"}, {ID: "b", Label: "查缓存？"}, {ID: "c", Label: "解析"}, {ID: "d", Label: "建立安全连接"}, {ID: "e", Label: "请求"}, {ID: "f", Label: "渲染"}},
		[]RawLink{{From: "a", To: "b"}, {From: "b", To: "c"}, {From: "c", To: "d"}, {From: "d", To: "e"}, {From: "e", To: "f"}, {From: "b", To: "f", Label: "命中"}},
	)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	sizes := []graph.Size{{W: 60, H: 36}, {W: 84, H: 36}, {W: 60, H: 36}, {W: 110, H: 36}, {W: 60, H: 36}, {W: 60, H: 36}}
	p := d.arrange(sizes, []graph.Size{{}, {}, {}, {}, {}, {W: 48, H: 16}}, true, 700)
	mid := func(i int) float32 { return p.Boxes[i].X + p.Boxes[i].W/2 }
	if absf(mid(2)-mid(3)) > 0.01 || absf(mid(3)-mid(4)) > 0.01 {
		t.Fatalf("一对一相连的模块应在一条直线上：%v %v %v", mid(2), mid(3), mid(4))
	}
	for i := range p.Boxes {
		for k := i + 1; k < len(p.Boxes); k++ {
			if overlap(p.Boxes[i], p.Boxes[k]) {
				t.Fatalf("模块 %d 与 %d 重叠", i, k)
			}
		}
	}
}

func TestOrgChartFollowsLevelsNotBands(t *testing.T) {
	d := buildDiagram(t, []string{"ceo", "cto", "cfo", "web", "api", "money", "law"}, [][2]string{
		{"ceo", "cto"}, {"ceo", "cfo"}, {"cto", "web"}, {"cto", "api"}, {"cfo", "money"}, {"cfo", "law"},
	})
	for i, group := range []string{"总部", "技术", "财务", "技术", "技术", "财务", "财务"} {
		d.Blocks[i].Group = group
	}
	if d.banded() {
		t.Fatal("连线大多在组内时应按上下级分层，不排成横带")
	}
}

func TestCrampedLabelIsLeftOutNotCut(t *testing.T) {
	d := buildDiagram(t, []string{"网关", "订单", "支付", "库存"}, [][2]string{{"网关", "订单"}, {"网关", "支付"}, {"网关", "库存"}, {"订单", "支付"}})
	for i, group := range []string{"接入", "服务", "服务", "服务"} {
		d.Blocks[i].Group = group
	}
	for _, w := range []float32{30, 90, 260} {
		f := &fitted{Plan: d.arrange(evenSizes(4), []graph.Size{{}, {}, {}, {W: w, H: 16}}, true, 400)}
		for _, b := range f.Boxes {
			f.boxes = append(f.boxes, ui.Rect(b))
		}
		f.placeLabels()
		for _, r := range f.labels {
			for _, b := range f.boxes {
				if r.W > 0 && overlapArea(r, b) > 0 {
					t.Errorf("宽 %v 的名称压住模块：%+v %+v", w, r, b)
				}
			}
		}
	}
}

// wrapByWord 用等宽字符模拟折行：每字 7 像素、每行 20 像素，放不下的词整个换行。
func wrapByWord(calls *int) func(string, s.Attr, float32) *ui.TextLayout {
	return func(text string, _ s.Attr, box float32) *ui.TextLayout {
		*calls++
		lines, line, widest := 1, float32(0), float32(0)
		for _, word := range strings.Fields(text) {
			w := float32(len(word)) * 7
			if box > 0 && line > 0 && line+7+w > box {
				lines, line = lines+1, 0
			}
			if line > 0 {
				line += 7
			}
			line += w
			widest = max(widest, line)
		}
		return &ui.TextLayout{Width: widest, Height: float32(lines) * 20}
	}
}

func TestEvenlyFindsNarrowestBoxQuickly(t *testing.T) {
	for _, text := range []string{"Order", "Order Service", "Payment Gateway Adapter", "a b c d e f g h i j k l", "Inventory reservation and release worker"} {
		for box := float32(60); box <= 320; box += 13 {
			calls := 0
			c := &chart{shape: wrapByWord(&calls)}
			got := c.evenly(text, s.Attr{}, box)
			used := calls

			// 逐步收窄直到会多折一行，作为对照答案。
			word := c.longestWord(text, s.Attr{})
			wide := max(box, word)
			want := c.shape(text, s.Attr{}, wide)
			for next := wide - 2; next >= max(word, wide/2); next -= 2 {
				lay := c.shape(text, s.Attr{}, next)
				if lay.Height > want.Height || lay.Width > next {
					break
				}
				want = lay
			}
			if got.Width != want.Width || got.Height != want.Height {
				t.Fatalf("%q 宽 %.0f：得到 %.0f×%.0f，应为 %.0f×%.0f", text, box, got.Width, got.Height, want.Width, want.Height)
			}
			if limit := len(strings.Fields(text)) + 9; used > limit {
				t.Fatalf("%q 宽 %.0f：试排了 %d 次，应不超过 %d 次", text, box, used, limit)
			}
		}
	}
}

func TestLinksStayAttachedWhileBlocksMove(t *testing.T) {
	rest := graph.Route{Pts: [][2]float32{{10, 20}, {30, 60}, {50, 100}}}
	if got := rest.Follow([2]float32{}, [2]float32{}); &got.Pts[0] != &rest.Pts[0] {
		t.Fatal("模块没动时应直接用排好的连线")
	}
	got := rest.Follow([2]float32{-8, 4}, [2]float32{20, -30})
	want := [][2]float32{{2, 24}, {36, 47}, {70, 70}}
	for i := range want {
		if got.Pts[i] != want[i] {
			t.Fatalf("第 %d 个点应随模块移到 %v，实际 %v", i, want[i], got.Pts[i])
		}
	}
	if rest.Pts[0] != [2]float32{10, 20} {
		t.Fatal("排好的连线不应被改动")
	}
	from := offCenter(ui.Rect{X: 12, Y: 5, W: 40, H: 20}, ui.Rect{X: 2, Y: 5, W: 40, H: 30})
	if from != [2]float32{10, -5} {
		t.Fatalf("中心偏移应为 (10,-5)，实际 %v", from)
	}
}

func TestReturningLinksGoAroundOtherBlocks(t *testing.T) {
	d := buildDiagram(t, []string{"开始", "检查", "处理", "记录", "完成"}, [][2]string{
		{"开始", "检查"}, {"开始", "处理"}, {"检查", "记录"}, {"处理", "完成"}, {"检查", "开始"}, {"记录", "检查"},
	})
	for _, down := range []bool{false, true} {
		p := d.arrange(evenSizes(5), labelBoxes(d), down, 680)
		for i, l := range d.Links {
			for _, pt := range p.Trace(p.Routes[i]) {
				for k, b := range p.Boxes {
					if k != l.From && k != l.To && overlap(graph.Rect{X: pt[0], Y: pt[1], W: 0.1, H: 0.1}, b) {
						t.Fatalf("down=%v：%s 到 %s 的连线穿过了 %s", down, d.Blocks[l.From].ID, d.Blocks[l.To].ID, d.Blocks[k].ID)
					}
				}
			}
		}
	}
}
