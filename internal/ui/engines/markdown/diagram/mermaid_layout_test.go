// mermaid_layout_test.go 核对排版的结果：分组框里没有外人、连线不穿过无关的框、关系符号画对且画在对的一端。
package diagram

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"plume/internal/ui/tokens/theme"
)

// groupedFlows 是几张带分组的流程图；%s 处填方向。
var groupedFlows = map[string]string{
	"备注不在检查里": `flowchart %s
  A[开始] --> B{要不要发布?}
  B -- 要 --> C[(数据库)]
  B -- 不要 --> D([结束])
  subgraph 检查
    E[[通知]] --> F[通过]
  end
  C --> E & G[备注]`,
	"几层分组交错": `flowchart %s
  subgraph 客户端
    Web[网页端]
    App[手机端]
  end
  subgraph 服务层
    Auth[认证服务]
    Order[订单服务]
    subgraph 交易
      Pay[支付服务]
      Stock[库存服务]
    end
  end
  subgraph 数据层
    PG[(PostgreSQL)]
    Redis[(Redis)]
    MQ[[消息队列]]
  end
  Web & App --> GW[接口网关]
  GW --> Auth & Order
  Order --> Pay & Stock & PG & MQ
  Auth --> Redis
  Pay & Stock --> PG
  MQ -->|扣减| Stock
  GW --> Log[日志] --> MQ
  Stock -->|不够| Order`,
	"中间一层没有成员": `flowchart %s
  subgraph 两头
    A --> X
    Z --> D
  end
  X --> Y1 & Y2 & Y3 --> Z
  A --> Q --> D`,
}

func TestGroupBoxesHoldOnlyTheirMembers(t *testing.T) {
	for name, src := range groupedFlows {
		for _, dir := range []string{"TD", "LR", "BT", "RL"} {
			sc, boxes := sceneBoxes(t, fmt.Sprintf(src, dir))
			for _, sg := range sc.graph.subgraphs {
				for _, n := range sc.graph.nodes {
					switch member := sg.contains(n); {
					case member && !inside(boxes[n.id], boxes[sg.id]):
						t.Errorf("%s（%s）：%s 应整个在分组 %s 里面", name, dir, n.label, sg.title)
					case !member && !apart(boxes[n.id], boxes[sg.id]):
						t.Errorf("%s（%s）：分组 %s 的框圈进了外面的 %s", name, dir, sg.title, n.label)
					}
				}
			}
		}
	}
}

func TestFlowLinksStayClearOfOtherNodes(t *testing.T) {
	flows := map[string]string{
		"回头重来": `flowchart %s
  A([开始]) --> B[填写表单] --> C[提交申请] --> D{通过?}
  D -->|否| B
  D -->|是| E{金额大于一万?}
  E -->|是| F[总监审批]
  E -->|否| G[主管审批]
  F -->|驳回| B
  F & G -->|同意| H[归档]
  A --> H`,
	}
	for name, src := range groupedFlows {
		flows[name] = src
	}
	for name, src := range flows {
		for _, dir := range []string{"TD", "LR", "BT", "RL"} {
			sc, boxes := sceneBoxes(t, fmt.Sprintf(src, dir))
			for i, l := range sc.links {
				for _, n := range sc.graph.nodes {
					b := boxes[n.id]
					if n.id == l.from || n.id == l.to {
						continue
					}
					if slices.ContainsFunc(linkPoints(sc, i), func(pt [2]float32) bool {
						return math.Abs(float64(pt[0])-b.x) < b.w/2-0.5 && math.Abs(float64(pt[1])-b.y) < b.h/2-0.5
					}) {
						t.Errorf("%s（%s）：%s 到 %s 的连线穿过了 %s", name, dir, l.from, l.to, n.label)
					}
				}
			}
		}
	}
}

func TestLabelsNeverCoverNodesOrEachOther(t *testing.T) {
	src := `flowchart %s
  A[收到请求] -->|请求头里带着有效的令牌| B[处理业务]
  A -->|没有令牌或者令牌已经过期| C[跳转登录]
  A -->|来源地址在黑名单里| D[拒绝]
  B & C --> E[返回]
  A -->|健康检查| E
  E -->|再来一次| A
  B -->|自己重试| B`
	for _, dir := range []string{"TD", "LR"} {
		sc, boxes := sceneBoxes(t, fmt.Sprintf(src, dir))
		var seen []flowBox
		for i, l := range sc.links {
			if l.label == "" {
				continue
			}
			r := sc.laid.labels[i]
			at := flowBox{x: float64(r.X + r.W/2), y: float64(r.Y + r.H/2), w: float64(r.W), h: float64(r.H)}
			if need := estimateTextWidth(l.label, flowNoteSize, false); at.w < need {
				t.Errorf("%s：%q 的位置只有 %.0f 宽，放不下", dir, l.label, at.w)
			}
			for id, b := range boxes {
				if !apart(at, b) {
					t.Errorf("%s：%q 盖住了 %s", dir, l.label, id)
				}
			}
			for _, o := range seen {
				if !apart(at, o) {
					t.Errorf("%s：%q 盖住了别的文字", dir, l.label)
				}
			}
			seen = append(seen, at)
		}
	}
}

func TestLayoutIsTheSameEveryTime(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	for name, src := range map[string]string{
		"流程图": fmt.Sprintf(groupedFlows["几层分组交错"], "TD"),
		"类图":  relatedClasses,
	} {
		first := ""
		for range 5 {
			ClearCaches()
			res, err := RenderMermaid(src, pal)
			if err != nil {
				t.Fatal(err)
			}
			got := res.RawSVG
			if res.Flow != nil {
				got = fmt.Sprintf("%+v", res.Flow.laid)
			}
			if first == "" {
				first = got
			} else if got != first {
				t.Fatalf("%s 每次排得不一样", name)
			}
			if again, err := RenderMermaid(src, pal); err != nil || again.Flow != res.Flow || again.SVG != res.SVG {
				t.Fatalf("%s 再画一次应直接用缓存", name)
			}
		}
	}
}

const relatedClasses = `classDiagram
  class OrderService {
    -OrderRepository repo
    -PaymentGateway pay
    -EventBus bus
    +place(cart) Order
    +cancel(id)
  }
  class EventBus {
    +publish(event)
  }
  class Order {
    +long id
    +total() Money
  }
  OrderController --> OrderService
  OrderService --> OrderRepository
  OrderService --> PaymentGateway
  OrderService ..> EventBus : 发布事件
  PaymentGateway <|.. WechatPay
  PaymentGateway <|.. Alipay
  OrderRepository ..> Order : 读写
  Order *-- OrderItem : 明细
  Order --> OrderStatus
  Order ..> Money
  OrderItem --> Money
  OrderController ..> Order
  Money --> OrderController : 绕回来`

var (
	reCard     = regexp.MustCompile(`<rect x="([-\d.]+)" y="([-\d.]+)" width="([\d.]+)" height="([\d.]+)" rx="7"`)
	reLine     = regexp.MustCompile(`<line x1="([-\d.]+)" y1="([-\d.]+)" x2="([-\d.]+)" y2="([-\d.]+)"[^>]* stroke-width="1.3"`)
	reCurve    = regexp.MustCompile(`<path d="M([^"A-Z]+)((?:[LQC][^"A-Z]+)+)" fill="none" stroke="[^"]+" stroke-width="1.3"(?: stroke-dasharray="[^"]+")?/>`)
	reCurveBit = regexp.MustCompile(`[LQC][^LQC]+`)
)

func numbers(s string) (out []float64) {
	for _, f := range strings.Fields(s) {
		v, _ := strconv.ParseFloat(f, 64)
		out = append(out, v)
	}
	return out
}

// svgCards 与 svgRelations 从画好的图里读出卡片和关系的连线，不看排版的中间结果。
func svgCards(svg string) (out []flowBox) {
	for _, m := range reCard.FindAllStringSubmatch(svg, -1) {
		v := numbers(strings.Join(m[1:], " "))
		out = append(out, flowBox{x: v[0] + v[2]/2, y: v[1] + v[3]/2, w: v[2], h: v[3]})
	}
	return out
}

func svgRelations(svg string) (out [][][2]float64) {
	const steps = 60
	for _, m := range reLine.FindAllStringSubmatch(svg, -1) {
		v, pts := numbers(strings.Join(m[1:], " ")), [][2]float64{}
		for i := range steps + 1 {
			u := float64(i) / steps
			pts = append(pts, [2]float64{v[0] + (v[2]-v[0])*u, v[1] + (v[3]-v[1])*u})
		}
		out = append(out, pts)
	}
	for _, m := range reCurve.FindAllStringSubmatch(svg, -1) {
		v := numbers(m[1])
		at, pts := [2]float64{v[0], v[1]}, [][2]float64{{v[0], v[1]}}
		for _, bit := range reCurveBit.FindAllString(m[2], -1) {
			line := [][2]float64{at}
			for v := numbers(bit[1:]); len(v) > 1; v = v[2:] {
				line = append(line, [2]float64{v[0], v[1]})
			}
			for i := 1; i <= steps; i++ {
				pts = append(pts, bezier(line, float64(i)/steps))
			}
			at = line[len(line)-1]
		}
		out = append(out, pts)
	}
	return out
}

func bezier(pts [][2]float64, u float64) [2]float64 {
	for len(pts) > 1 {
		next := make([][2]float64, len(pts)-1)
		for i := range next {
			next[i] = [2]float64{pts[i][0] + (pts[i+1][0]-pts[i][0])*u, pts[i][1] + (pts[i+1][1]-pts[i][1])*u}
		}
		pts = next
	}
	return pts[0]
}

func TestRelationsRunBetweenCardsNotThroughThem(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	for name, src := range map[string]string{
		"类图": relatedClasses,
		"实体关系图": `erDiagram
  USER ||--o{ POST : 发布
  USER ||--o{ COMMENT : 评论
  USER ||--o{ LIKE : 点赞
  USER ||--o{ FOLLOW : 关注
  USER ||--|| PROFILE : 资料
  POST ||--o{ COMMENT : 收到
  POST ||--o{ LIKE : 收到
  POST }o--o{ TAG : 打标签
  POST {
    int id PK
    string title
    text body
  }`,
	} {
		ClearCaches()
		doc, err := ParseMermaid(src)
		if err != nil {
			t.Fatal(err)
		}
		cd := doc.Class
		if doc.ER != nil {
			cd = doc.ER.cd
		}
		res, err := RenderMermaid(src, pal)
		if err != nil {
			t.Fatal(err)
		}
		cards, lines := svgCards(res.RawSVG), svgRelations(res.RawSVG)
		if len(cards) != len(cd.classes) || len(lines) != len(cd.rels) {
			t.Fatalf("%s 应画 %d 张卡片、%d 条关系，实际 %d、%d", name, len(cd.classes), len(cd.rels), len(cards), len(lines))
		}
		for i, rel := range cd.rels {
			for k, c := range cards {
				within := func(grow float64) func(pt [2]float64) bool {
					return func(pt [2]float64) bool {
						return math.Abs(pt[0]-c.x) < c.w/2+grow && math.Abs(pt[1]-c.y) < c.h/2+grow
					}
				}
				if slices.ContainsFunc(lines[i], within(-0.5)) {
					t.Errorf("%s：%s 到 %s 的连线画进了卡片 %s 里", name, rel.from, rel.to, cd.classes[k].name)
				}
				ends := map[string][2]float64{rel.from: lines[i][0], rel.to: lines[i][len(lines[i])-1]}
				if pt, ok := ends[cd.classes[k].name]; ok && !within(footLength+2*ringRadius+0.5)(pt) {
					t.Errorf("%s：%s 到 %s 的连线没有挨着 %s 的边", name, rel.from, rel.to, cd.classes[k].name)
				}
			}
		}
	}
}

func TestClassRelationsUseTheirOwnMarks(t *testing.T) {
	marks := map[relMark]string{
		markNone: "", markTriangle: "空心三角", markDiamond: "实心菱形", markHollow: "空心菱形", markArrow: "箭头",
	}
	for op, want := range map[string]string{
		"<|--": "空心三角 实线", "--|>": "实线 空心三角", "*--": "实心菱形 实线", "--*": "实线 实心菱形",
		"o--": "空心菱形 实线", "--o": "实线 空心菱形", "<|..": "空心三角 虚线", "..|>": "虚线 空心三角",
		"..>": "虚线 箭头", "<..": "箭头 虚线", "-->": "实线 箭头", "<--": "箭头 实线", "--": "实线",
	} {
		doc, err := ParseMermaid("classDiagram\n  甲 " + op + " 乙 : 关系")
		if err != nil {
			t.Errorf("%s：%v", op, err)
			continue
		}
		rel := doc.Class.rels[0]
		line := "实线"
		if rel.dashed {
			line = "虚线"
		}
		if got := strings.TrimSpace(marks[rel.tail] + " " + line + " " + marks[rel.head]); got != want {
			t.Errorf("%s 应画成「%s」，得到「%s」", op, want, got)
		}
		svg, _, _ := renderClassSVG(doc.Class, MermaidPalette{Edge: "edge", Series: [5]string{"a", "b"}})
		checkMarks(t, op, svg, rel)
	}
}

// checkMarks 核对画出来的符号：形状对、实心空心对、尖端贴着该贴的那张卡片，连线的虚实也对。
func checkMarks(t *testing.T, op, svg string, rel classRel) {
	t.Helper()
	cards, lines := svgCards(svg), svgRelations(svg)
	if len(cards) != 2 || len(lines) != 1 || strings.Contains(svg, "stroke-dasharray") != rel.dashed {
		t.Fatalf("%s：应有两张卡片和一条%v虚线的连线：%s", op, rel.dashed, svg)
	}
	bottom, top := cards[0].y+cards[0].h/2, cards[1].y-cards[1].h/2
	shapes := regexp.MustCompile(`<path d="(M[^"]+)" fill="([^"]+)"[^>]*stroke-linejoin="round"/>`).FindAllStringSubmatch(svg, -1)
	var want []relMark
	for _, m := range []relMark{rel.tail, rel.head} {
		if m != markNone {
			want = append(want, m)
		}
	}
	if len(shapes) != len(want) {
		t.Fatalf("%s：应画 %d 个符号，实际 %d 个", op, len(want), len(shapes))
	}
	corners := map[relMark]int{markArrow: 3, markTriangle: 3, markDiamond: 4, markHollow: 4}
	for i, m := range want {
		path, fill := shapes[i][1], shapes[i][2]
		if n := strings.Count(path, "M") + strings.Count(path, "L"); n != corners[m] || strings.HasSuffix(path, "Z") != (m != markArrow) {
			t.Errorf("%s：符号的形状不对：%s", op, path)
		}
		if (fill != "none") != (m == markDiamond) {
			t.Errorf("%s：只有组合的菱形是实心的，得到 %s", op, fill)
		}
		edge, away := bottom, 1.0 // 起点在上面那张卡片的下边
		if m == rel.head && (i == 1 || rel.tail == markNone) {
			edge, away = top, -1
		}
		touches, deepest := false, 0.0
		for _, bit := range regexp.MustCompile(`[ML][^MLZ]+`).FindAllString(path, -1) {
			y := numbers(bit[1:])[1]
			touches = touches || math.Abs(y-edge) < 0.02
			deepest = max(deepest, (y-edge)*away)
			if (y-edge)*away < -0.02 {
				t.Errorf("%s：符号画进了卡片里：%s", op, path)
			}
		}
		if !touches || deepest < 8 {
			t.Errorf("%s：符号应贴着卡片的边往外画：%s，边在 %.1f", op, path, edge)
		}
	}
}

func TestERCardinalitiesUseCrowsFeet(t *testing.T) {
	type shape struct{ bars, toes, rings int }
	for op, want := range map[string][2]shape{
		"||--||": {{bars: 2}, {bars: 2}},
		"|o--o|": {{bars: 1, rings: 1}, {bars: 1, rings: 1}},
		"}|--|{": {{bars: 1, toes: 2}, {bars: 1, toes: 2}},
		"}o--o{": {{toes: 2, rings: 1}, {toes: 2, rings: 1}},
		"||..o{": {{bars: 2}, {toes: 2, rings: 1}},
		"}|..o|": {{bars: 1, toes: 2}, {bars: 1, rings: 1}},
	} {
		for _, src := range []string{"甲 " + op + " 乙 : 关系", "甲" + op + "乙 : 关系", "甲 " + op + " 乙"} {
			doc, err := ParseMermaid("erDiagram\n  " + src)
			if err != nil || len(doc.ER.cd.rels) != 1 {
				t.Errorf("%s：没有认出关系：%v", src, err)
				continue
			}
			svg, _, _ := renderClassSVG(doc.ER.cd, MermaidPalette{Edge: "edge", Series: [5]string{"a", "b"}})
			cards := svgCards(svg)
			middle := (cards[0].y + cards[1].y) / 2
			var got [2]shape
			side := func(y float64) *shape {
				if y < middle {
					return &got[0]
				}
				return &got[1]
			}
			for _, m := range regexp.MustCompile(`<path d="(M[^"]+)" fill="none"[^>]*stroke-linejoin="round"/>`).FindAllStringSubmatch(svg, -1) {
				var at []float64
				for _, bit := range regexp.MustCompile(`[ML][^ML]+`).FindAllString(m[1], -1) {
					to := numbers(bit[1:])
					if bit[0] == 'L' {
						switch dx, dy := math.Abs(to[0]-at[0]), math.Abs(to[1]-at[1]); {
						case dy < 0.02:
							side(to[1]).bars++
						case dx > 0.02:
							side(to[1]).toes++
						}
					}
					at = to
				}
			}
			for _, m := range regexp.MustCompile(`<circle cx="[^"]+" cy="([^"]+)"`).FindAllStringSubmatch(svg, -1) {
				side(numbers(m[1])[0]).rings++
			}
			if got != want {
				t.Errorf("%s 两端应是 %+v，画成了 %+v", src, want, got)
			}
			if dashed := strings.Contains(svg, "stroke-dasharray"); dashed != strings.Contains(op, "..") {
				t.Errorf("%s 的虚实不对", src)
			}
		}
	}
}

func TestRelationsShowSourceWhenUnreadableOrTooMany(t *testing.T) {
	var many strings.Builder
	many.WriteString("classDiagram\n")
	for i := range maxMermaidFlowNodes {
		fmt.Fprintf(&many, "A%d --> B%d\n", i, i)
	}
	for name, src := range map[string]string{
		"认不出的数量符号": "erDiagram\n  A one to many B : 有",
		"缺一半的符号":   "erDiagram\n  A |--o{ B : 有",
		"太多":       many.String(),
	} {
		if _, err := ParseMermaid(src); err == nil {
			t.Errorf("%s时应显示源码", name)
		}
	}
}

func TestUnrelatedCardsWrapIntoRows(t *testing.T) {
	src := "classDiagram\n"
	for i := range 11 {
		src += fmt.Sprintf("class C%d {\n+run()\n}\n", i)
	}
	doc, err := ParseMermaid(src)
	if err != nil {
		t.Fatal(err)
	}
	laid := doc.Class.layout()
	if laid.width > cardPageWidth+2*flowMargin || laid.height > laid.width {
		t.Errorf("互不相关的卡片应排成几行，实际 %.0f×%.0f", laid.width, laid.height)
	}
	for i, b := range laid.plan.Boxes {
		for _, o := range laid.plan.Boxes[:i] {
			if b.X < o.X+o.W && o.X < b.X+b.W && b.Y < o.Y+o.H && o.Y < b.Y+b.H {
				t.Errorf("卡片重叠：%+v %+v", b, o)
			}
		}
	}
}

func TestSelfRelationIsVisible(t *testing.T) {
	doc, err := ParseMermaid("erDiagram\n  CATEGORY |o--o{ CATEGORY : 上级")
	if err != nil {
		t.Fatal(err)
	}
	laid := doc.ER.cd.layout()
	box, label := laid.plan.Boxes[0], laid.labels[0]
	far := float32(0)
	for _, pt := range laid.plan.Trace(laid.plan.Routes[0]) {
		far = max(far, pt[0]-box.X-box.W)
	}
	if far < 20 || label.X < box.X+box.W || label.X+label.W > laid.width {
		t.Errorf("连着自己的线应从旁边绕出来，文字在卡片外面：绕出 %.0f，文字 %+v，卡片 %+v", far, label, box)
	}
}
