package diagram

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"plume/internal/ui/atoms/layout/graph"
	"plume/internal/ui/tokens/theme"
)

// flowText 把流程图写成「节点；连线」：线型写在中间，两端是 < > x o，线上的文字放在方括号里。
func flowText(g *flowGraph) string {
	var nodes, links []string
	for _, n := range g.nodes {
		name := n.id
		if n.label != n.id {
			name += "=" + n.label
		}
		nodes = append(nodes, name)
	}
	tips := map[flowTip]string{tipNone: "", tipArrow: ">", tipCross: "x", tipCircle: "o"}
	for _, e := range g.edges {
		line := "-"
		switch {
		case e.thick:
			line = "="
		case e.dashed:
			line = "."
		case e.hidden:
			line = "~"
		}
		text := e.from + " " + strings.ReplaceAll(tips[e.tail], ">", "<") + line + tips[e.head] + " " + e.to
		if e.label != "" {
			text += "[" + e.label + "]"
		}
		links = append(links, text)
	}
	return strings.Join(nodes, ",") + "; " + strings.Join(links, ", ")
}

func TestFlowchartReadsCommonSyntax(t *testing.T) {
	for src, want := range map[string]string{
		"A & B --> C":                          "A,B,C; A -> C, B -> C",
		"A[甲] & B[乙 & 丙] --> C & D":            "A=甲,B=乙 & 丙,C,D; A -> C, A -> D, B -> C, B -> D",
		"A&B --> C":                            "A&B,C; A&B -> C",
		"A --> B & C --> D":                    "A,B,C,D; A -> B, A -> C, B -> D, C -> D",
		"A ----> B":                            "A,B; A -> B",
		"A ---- B ===== C -...- D":             "A,B,C,D; A - B, B = C, C . D",
		"A ====> B -..-> C":                    "A,B,C; A => B, B .> C",
		"A -. 文字 .-> B":                        "A,B; A .> B[文字]",
		"A -. v1.2 .- B":                       "A,B; A . B[v1.2]",
		"A == 文字 ==> B":                        "A,B; A => B[文字]",
		"A -- 有 a-b 和 \"-->\" 的文字 ---> B":      "A,B; A -> B[有 a-b 和 \"-->\" 的文字]",
		"A -- 没有箭头 --- B":                      "A,B; A - B[没有箭头]",
		"A --x B --o C":                        "A,B,C; A -x B, B -o C",
		"A x--x B o--o C <--> D":               "A,B,C,D; A x-x B, B o-o C, C <-> D",
		"A <-. 双向 .-> B":                       "A,B; A <.> B[双向]",
		"foo--xbar":                            "foo,bar; foo -x bar",
		"foo-->|\"是 | 否\"|bar":                 "foo,bar; foo -> bar[是 | 否]",
		"A-->B-->C":                            "A,B,C; A -> B, B -> C",
		"A ~~~ B":                              "A,B; A ~ B",
		"A[User's input] --> B[It's done]":     "A=User's input,B=It's done; A -> B",
		"A[f(x) --> y] --> B{\"a [b\"}":        "A=f(x) --> y,B=a [b; A -> B",
		"A(((双圈))) --> B>旗形]":                  "A=双圈,B=旗形; A -> B",
		"A:::hot --> B[乙]:::cold":              "A,B=乙; A -> B",
		"my-node --> v1.2":                     "my-node,v1.2; my-node -> v1.2",
		"A --> B\nclass A,B hot\naccTitle: 标题": "A,B; A -> B",
		"class --> B":                          "class,B; class -> B",
	} {
		doc, err := ParseMermaid("flowchart TD\n" + src)
		if err != nil {
			t.Errorf("%s：%v", src, err)
			continue
		}
		if got := flowText(doc.Flow); got != want {
			t.Errorf("%s\n得到 %s\n应为 %s", src, got, want)
		}
	}
	if doc, err := ParseMermaid("graph TD; A-->B;\nB-->C;"); err != nil || flowText(doc.Flow) != "A,B,C; A -> B, B -> C" {
		t.Errorf("首行可以带分号：%v", err)
	}
}

func TestFlowchartShowsSourceWhenSyntaxIsUnknown(t *testing.T) {
	for _, src := range []string{
		"A -->", "--> B", "A -- 文字", "A -> B", "A -- B", "A =>> B", "A --> B &", "A &B --> C", "A -->|没写完 B",
		"A[甲 --> B", "A[甲 (乙] --> B[丙]", "A@{ shape: rect } --> B", "A e1@--> B", "随便 一句话", "A[甲] B[乙]",
		"A | B --> C", "A --> B: 说明", "subgraph G\n A --> G2\n subgraph G2\n B\n end\n end\n B --> G",
	} {
		if doc, err := ParseMermaid("flowchart TD\n" + src); err == nil {
			t.Errorf("%q 应显示源码，却画成了 %s", src, flowText(doc.Flow))
		}
	}
}

// 生成时一行一行到达：能画的写法不能中途退回源码，已经画出的节点不能消失。
func TestDraftNeverFallsBackWhileWritingKnownSyntax(t *testing.T) {
	src := `flowchart LR
  %% 说明
  subgraph 平台[数据平台]
    direction TB
    subgraph 接入
      A[采集] & B[导入] --> C{校验}
      C -. 不合格 .-> D[(隔离区)]
    end
    C == 合格 ==> E[[入库]]
    E ----> F([查询])
  end
  G((用户)) x--o 平台
  平台 --> H>报表]
  F ~~~ H
  class A,B hot
  style A fill:#f00`
	lines := strings.Split(src, "\n")
	before := 0
	for n := range lines {
		sc, err := DraftMermaid(strings.Join(lines[:n+1], "\n") + "\n")
		if err != nil {
			t.Fatalf("写完第 %d 行 %q 后退回了源码：%v", n+1, lines[n], err)
		}
		count := 0
		if sc != nil {
			count = len(sc.graph.nodes)
		}
		if count < before {
			t.Fatalf("写完第 %d 行后节点从 %d 个变成 %d 个", n+1, before, count)
		}
		before = count
	}
	doc, err := ParseMermaid(src)
	if err != nil {
		t.Fatal(err)
	}
	if final := newFlowScene(doc.Flow); len(final.graph.nodes) != before || before != 8 {
		t.Errorf("写完后应还是那 8 个节点，草稿 %d 个，成品 %d 个", before, len(final.graph.nodes))
	}
}

func sceneBoxes(t *testing.T, src string) (*FlowScene, map[string]flowBox) {
	t.Helper()
	doc, err := ParseMermaid(src)
	if err != nil {
		t.Fatal(err)
	}
	sc := newFlowScene(doc.Flow)
	boxes := map[string]flowBox{}
	add := func(id string, r graph.Rect) {
		w, h := float64(r.W), float64(r.H)
		boxes[id] = flowBox{x: float64(r.X) + w/2, y: float64(r.Y) + h/2, w: w, h: h}
	}
	for _, n := range sc.graph.nodes {
		add(n.id, n.box)
	}
	for i, sg := range sc.graph.subgraphs {
		add(sg.id, sc.laid.plan.Groups[i+1])
	}
	return sc, boxes
}

// linkPoints 沿第 i 条连线取一串点。
func linkPoints(sc *FlowScene, i int) [][2]float32 {
	return sc.laid.plan.Trace(sc.laid.plan.Routes[i])
}

func inside(inner, outer flowBox) bool {
	return math.Abs(inner.x-outer.x)+inner.w/2 < outer.w/2 && math.Abs(inner.y-outer.y)+inner.h/2 < outer.h/2
}

func apart(a, b flowBox) bool {
	return math.Abs(a.x-b.x) >= (a.w+b.w)/2-0.01 || math.Abs(a.y-b.y) >= (a.h+b.h)/2-0.01
}

func TestNestedGroupsWrapAllDescendants(t *testing.T) {
	for _, dir := range []string{"TD", "LR", "BT", "RL"} {
		sc, boxes := sceneBoxes(t, "flowchart "+dir+`
  subgraph 外层
    subgraph 中层
      subgraph 里层
        A --> B
      end
      C
    end
  end
  subgraph 旁边
    subgraph 旁边里层
      D --> E
    end
  end
  B --> D
  X --> D`)
		for _, pair := range [][2]string{{"A", "里层"}, {"B", "里层"}, {"里层", "中层"}, {"C", "中层"}, {"中层", "外层"}, {"D", "旁边里层"}, {"旁边里层", "旁边"}} {
			if !inside(boxes[pair[0]], boxes[pair[1]]) {
				t.Errorf("%s：%s %+v 应整个在 %s %+v 里面", dir, pair[0], boxes[pair[0]], pair[1], boxes[pair[1]])
			}
		}
		page := flowBox{x: float64(sc.Width) / 2, y: float64(sc.Height) / 2, w: float64(sc.Width), h: float64(sc.Height)}
		for id, b := range boxes {
			if !inside(b, page) {
				t.Errorf("%s：%s 超出了图：%+v，整张图 %+v", dir, id, b, page)
			}
		}
		if !apart(boxes["外层"], boxes["旁边"]) {
			t.Errorf("%s：两个分组的外框不该重叠：%+v %+v", dir, boxes["外层"], boxes["旁边"])
		}
	}
}

func TestLinksToGroupsReachTheGroupBox(t *testing.T) {
	src := "flowchart TD\n  subgraph 服务\n    A[接口]\n    B[任务]\n  end\n  用户 --> 服务\n  服务 --> 库[(数据库)]"
	sc, boxes := sceneBoxes(t, src)
	if ids := flowText(sc.graph); !strings.HasPrefix(ids, "A=接口,B=任务,用户,库=数据库;") {
		t.Errorf("分组名不该多出一个节点：%s", ids)
	}
	if up, down := boxes["用户"], boxes["库"]; up.y+up.h/2 > boxes["服务"].y-boxes["服务"].h/2 || down.y-down.h/2 < boxes["服务"].y+boxes["服务"].h/2 {
		t.Errorf("连着分组的节点应在外框之外：%+v", boxes)
	}
	if len(sc.links) != 2 || sc.links[0].v != len(sc.graph.nodes) || sc.links[1].u != len(sc.graph.nodes) {
		t.Errorf("两条线都应连到分组外框：%+v", sc.links)
	}
	if ink := inkCount(drawFlow(sc, theme.Compute(false, theme.AccentBlue, 0.5), nil)); ink == 0 {
		t.Error("没有画出内容")
	}
	// 分组里有同名节点时，连线指的是那个节点；空分组当作普通节点。
	sc, _ = sceneBoxes(t, "flowchart TD\n  subgraph A\n    A --> B\n  end\n  subgraph 空[空的]\n  end\n  C --> A\n  C --> 空")
	if got := flowText(sc.graph); got != "A,B,C,空=空的; A -> B, C -> A, C -> 空" {
		t.Errorf("得到 %s", got)
	}
}

func TestFlowDrawsEveryLinkEnding(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	ink := func(link string) int {
		sc, _ := sceneBoxes(t, "flowchart TD\n  A "+link+" B")
		return inkCount(drawFlow(sc, pal, nil))
	}
	plain := ink("---")
	for _, link := range []string{"-->", "--x", "--o"} {
		if got := ink(link); got <= plain {
			t.Errorf("%s 的线头没有画出来：%d，不带线头 %d", link, got, plain)
		}
	}
	if hidden := ink("~~~"); hidden >= plain {
		t.Errorf("隐形连线不该画出来：%d，普通线 %d", hidden, plain)
	}
}

func TestClassDiagramReadsRelationsWithoutSpaces(t *testing.T) {
	for src, want := range map[string]string{
		"Foo-->Bar":             "Foo-Bar",
		"Foo<|--Bar:继承":         "Foo-Bar[继承]",
		"Foo..|>Bar":            "Foo.Bar",
		"Foo--other":            "Foo-other",
		"Foo o-- Bar":           "Foo-Bar",
		"Foo --o Bar":           "Foo-Bar",
		"Foo*--Bar":             "Foo-Bar",
		"Foo <--> Bar : a -- b": "Foo-Bar[a -- b]",
		"Foo .. Bar":            "Foo.Bar",
		"Order \"0..*\" --> \"1\" Customer : 属于": "Order-Customer[属于]",
		"Foo : +run() -- 说明\nFoo --> Bar":        "Foo-Bar",
	} {
		doc, err := ParseMermaid("classDiagram\n" + src)
		if err != nil {
			t.Errorf("%s：%v", src, err)
			continue
		}
		var got []string
		for _, r := range doc.Class.rels {
			line := "-"
			if r.dashed {
				line = "."
			}
			text := r.from + line + r.to
			if r.label != "" {
				text += "[" + r.label + "]"
			}
			got = append(got, text)
		}
		if !slices.Equal(got, []string{want}) || len(doc.Class.classes) != 2 {
			t.Errorf("%s 得到 %v、%d 个类，应为 %s、2 个类", src, got, len(doc.Class.classes), want)
		}
	}
	for _, src := range []string{"Foo -->", "--> Bar", "Foo <|--|| Bar"} {
		if _, err := ParseMermaid("classDiagram\n" + src); err == nil {
			t.Errorf("%q 应显示源码", src)
		}
	}
}

func TestFlowchartLimitsHeavyInput(t *testing.T) {
	var deep strings.Builder
	for i := range 200 {
		fmt.Fprintf(&deep, "subgraph G%d\n", i)
	}
	names := func(prefix string) string {
		var out []string
		for i := range 40 {
			out = append(out, fmt.Sprintf("%s%d", prefix, i))
		}
		return strings.Join(out, " & ")
	}
	for name, src := range map[string]string{
		"分组太多": deep.String() + "A --> B\n" + strings.Repeat("end\n", 200),
		"连线太多": names("A") + " --> " + names("B"),
	} {
		if _, err := ParseMermaid("flowchart TD\n" + src); err == nil {
			t.Errorf("%s时应显示源码", name)
		}
	}
}
