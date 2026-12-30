package diagram

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestMathRenderCoverageAndSVGValidity(t *testing.T) {
	ClearCaches()
	cases := []struct {
		name    string
		tex     string
		display bool
	}{
		{"inline_sub_sup", `x_i^2 + y_{i+1}`, false},
		{"fraction", `\frac{a + b}{c^2 + d^2}`, true},
		{"sqrt_and_nth", `\sqrt{x^2+1} + \sqrt[3]{8}`, true},
		{"big_ops", `\sum_{i=1}^{n} i^2 = \frac{n(n+1)(2n+1)}{6}`, true},
		{"integral_limit", `\lim_{x \to 0} \int_0^x \frac{\sin t}{t} \, dt`, true},
		{"product_greek", `\prod_{k=1}^{\infty} (1 - \alpha_k) \leq \epsilon`, true},
		{"pmatrix", `\begin{pmatrix} a & b \\ c & d \end{pmatrix}`, true},
		{"bmatrix_cases", `f(x) = \begin{cases} x^2 & \text{if } x \ge 0 \\ -x & \text{otherwise} \end{cases}`, true},
		{"fonts", `\mathbf{v} \in \mathbb{R}^n, \text{norm } \left\| \vec{x} \right\|`, false},
		{"left_right_binom", `\left( \frac{1}{1-x} \right) = \binom{n}{k}`, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := RenderMath(tc.tex, tc.display, 15)
			if err != nil {
				t.Fatalf("RenderMath(%q) failed: %v", tc.tex, err)
			}
			if res.SVG == nil {
				t.Fatalf("expected non-nil *ui.SVG")
			}
			if unsup := res.SVG.Unsupported(); len(unsup) > 0 {
				t.Fatalf("SVG contains unsupported features for MyGo: %v\n%s", unsup, res.RawSVG)
			}
			if !strings.Contains(res.RawSVG, `currentColor`) {
				t.Fatalf("math SVG must use currentColor for theme transition:\n%s", res.RawSVG)
			}
			if res.Width <= 0 || res.Height <= 0 || res.Ascent <= 0 {
				t.Fatalf("invalid metrics: %+v", res)
			}
		})
	}
}

func TestMathTrustFalseRejectsUnsafeCommands(t *testing.T) {
	ClearCaches()
	unsafe := []string{
		`\href{javascript:alert(1)}{click}`,
		`\url{https://evil.example}`,
		`\includegraphics{secret.png}`,
		`\htmlClass{x}{y}`,
		`\def\foo{bar}\foo`,
		`\input{/etc/passwd}`,
	}
	for _, expr := range unsafe {
		if _, err := RenderMath(expr, false, 14); err == nil {
			t.Fatalf("expected unsafe math %q to fail under trust:false", expr)
		}
	}
}

func TestMathLRUCacheAndNegativeCache(t *testing.T) {
	ClearCaches()
	// 验证失败负缓存也入缓存表
	if _, err := RenderMath(`\frac{1`, false, 14); err == nil {
		t.Fatal("expected unclosed frac to fail")
	}
	if MathCacheLen() != 1 {
		t.Fatalf("expected negative cache entry to be stored, len=%d", MathCacheLen())
	}
	// 压测超过 400 条容量上限，确保精准裁剪到 400
	for i := 0; i < DefaultCacheCapacity+50; i++ {
		if _, err := RenderMath(fmt.Sprintf(`x_{%d} + 1`, i), false, 14); err != nil {
			t.Fatalf("unexpected error at %d: %v", i, err)
		}
	}
	if got := MathCacheLen(); got != DefaultCacheCapacity {
		t.Fatalf("MathCacheLen() = %d, want %d", got, DefaultCacheCapacity)
	}
}

func TestMermaidSevenDiagramTypesAndDarkMixPalette(t *testing.T) {
	ClearCaches()
	light := theme.Compute(false, theme.AccentBlue, 0.5)
	dark := theme.Compute(true, theme.AccentBlue, 0.5)

	cases := []struct {
		name string
		kind MermaidKind
		src  string
	}{
		{"flowchart_td_subgraph", MermaidFlowchart, "flowchart TD\n  subgraph Core[核心链路]\n    A([开始]) --> B{判断}\n    B -->|是| C[(数据库)]\n    B -.->|否| D((结束))\n  end"},
		{"flowchart_lr", MermaidFlowchart, "graph LR\n  A[输入] ==> B[[处理]] --> C{{输出}}"},
		{"sequence", MermaidSequence, "sequenceDiagram\n  participant U as 用户\n  participant S as 服务\n  U->>S: 请求\n  Note over U,S: 鉴权校验\n  alt 成功\n    S-->>U: 200 OK\n  else 失败\n    S-->>U: 401\n  end"},
		{"state", MermaidState, "stateDiagram-v2\n  [*] --> Idle\n  Idle --> Running: start\n  Running --> [*]: done"},
		{"class", MermaidClass, "classDiagram\n  class Animal {\n    +string name\n    +speak()\n  }\n  Animal <|-- Dog : inherits"},
		{"pie", MermaidPie, "pie showData\n  title 占比\n  \"Go\" : 65\n  \"Rust\" : 20\n  \"TS\" : 15"},
		{"gantt", MermaidGantt, "gantt\n  title 迭代排期\n  section 设计\n  架构评审 :a1, 2026-01-01, 3d\n  section 实现\n  编码联调 :a2, after a1, 5d"},
		{"er", MermaidER, "erDiagram\n  USER ||--o{ ORDER : places\n  USER {\n    string id\n    string email\n  }"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resLight, err := RenderMermaid(tc.src, light)
			if err != nil {
				t.Fatalf("light RenderMermaid failed: %v", err)
			}
			if resLight.Kind != tc.kind || (resLight.SVG == nil) == (resLight.Flow == nil) {
				t.Fatalf("unexpected kind=%q svg=%v flow=%v", resLight.Kind, resLight.SVG, resLight.Flow)
			}
			if resLight.Flow != nil {
				lit, unlit := drawFlow(resLight.Flow, light, nil), drawFlow(resLight.Flow, dark, nil)
				if inkCount(lit) == 0 || slices.Equal(lit.Pix, unlit.Pix) {
					t.Fatalf("流程图应画出内容，且明暗两套颜色不同")
				}
				return
			}
			if unsup := resLight.SVG.Unsupported(); len(unsup) > 0 {
				t.Fatalf("mermaid SVG has unsupported features: %v", unsup)
			}
			if strings.Contains(strings.ToLower(resLight.RawSVG), "<foreignobject") {
				t.Fatalf("mermaid SVG must not contain foreignObject")
			}

			resDark, err := RenderMermaid(tc.src, dark)
			if err != nil {
				t.Fatalf("dark RenderMermaid failed: %v", err)
			}
			if resDark.RawSVG == resLight.RawSVG {
				t.Fatalf("darkMix=1.0 SVG should differ from darkMix=0.0 palette")
			}
		})
	}
}

func TestMermaidStrictSecurityAndIncompleteParse(t *testing.T) {
	ClearCaches()
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	if _, err := RenderMermaid("flowchart TD\nA[<script>alert(1)</script>] --> B", p); err == nil {
		t.Fatal("expected <script> payload to be rejected")
	}
	if _, err := RenderMermaid("flowchart TD\nclick A \"javascript:alert(1)\"\nA --> B", p); err == nil {
		t.Fatal("expected javascript: payload to be rejected")
	}
	// 流式残缺：未闭合 subgraph 必须报错退回代码块
	if _, err := ParseMermaid("flowchart TD\n  subgraph Unclosed\n    A --> B"); err == nil {
		t.Fatal("expected unclosed subgraph to fail ParseMermaid")
	}
	// 无头残缺输入必须报错
	if _, err := ParseMermaid("flowchart TD\n"); err == nil {
		t.Fatal("expected empty flowchart to fail ParseMermaid")
	}
}

func TestMathEdgeCasesNoPanicAndDepthBudget(t *testing.T) {
	ClearCaches()
	// L3-01: 悬挂反斜杠 + array 残缺参数 + 非法 UTF-8 字节不得越界 panic
	malformed := []string{
		`\text{abc\`,
		`\begin{array}{c\`,
		`\begin{array}{c`,
		"a + \xff",
		"\\\xff",
		`\text{ok}` + "\xfe\xff",
	}
	for _, expr := range malformed {
		_, _ = RenderMath(expr, false, 14)
	}
	// array 未闭合列定义必须报错而非吞掉错误
	if _, err := parseMathAST(`\begin{array}{c\`); err == nil {
		t.Fatal("expected unclosed array column spec to fail")
	}

	// L3-05: 无花括号深递归 \sqrt\sqrt...\sqrt x 必须触发深度上限而非栈溢出或 O(depth^2) 卡顿
	deepSqrt := strings.Repeat(`\sqrt`, 60) + "x"
	if _, err := RenderMath(deepSqrt, true, 14); err == nil {
		t.Fatal("expected deep brace-less \\sqrt recursion to fail depth guard")
	}

	// 节点总数上限守卫
	manyAtoms := strings.Repeat("x+", maxMathASTNodes) + "x"
	if _, err := parseMathAST(manyAtoms); err == nil {
		t.Fatal("expected excessive AST node count to fail")
	}
}

func TestMermaidCyclicFlowchartLimitsSubgraphAndCacheKey(t *testing.T) {
	ClearCaches()
	p := theme.Compute(false, theme.AccentBlue, 0.5)

	// L3-01: 大规模有环图不得出现 O(N^2) 层数切片 OOM
	var sb strings.Builder
	sb.WriteString("flowchart TD\n")
	const ringSize = 180
	for i := 0; i < ringSize; i++ {
		fmt.Fprintf(&sb, "N%d --> N%d\n", i, (i+1)%ringSize)
	}
	doc, err := ParseMermaid(sb.String())
	if err != nil {
		t.Fatalf("ParseMermaid ring failed: %v", err)
	}
	layers := assignFlowLayers(doc.Flow)
	if len(layers) > ringSize {
		t.Fatalf("cyclic layers = %d, must be <= %d", len(layers), ringSize)
	}
	if _, err := RenderMermaid(sb.String(), p); err != nil {
		t.Fatalf("RenderMermaid ring failed: %v", err)
	}

	// 节点数硬上限校验
	var huge strings.Builder
	huge.WriteString("flowchart TD\n")
	for i := 0; i < maxMermaidFlowNodes+10; i++ {
		fmt.Fprintf(&huge, "A%d --> A%d\n", i, i+1)
	}
	if _, err := ParseMermaid(huge.String()); err == nil {
		t.Fatal("expected flowchart exceeding node limit to fail")
	}

	// L3-15: 顶层 subgraph 边框与标题 y 坐标不得为负（不被 viewBox 裁切）
	subRes, err := RenderMermaid("flowchart TD\n  subgraph Core[核心链路]\n    A --> B\n  end", p)
	if err != nil {
		t.Fatalf("subgraph render failed: %v", err)
	}
	for _, n := range subRes.Flow.graph.nodes {
		if top := n.y - flowGroupPad - flowGroupTitle; top < 0 {
			t.Fatalf("分组边框与标题超出图的顶边：y=%v", top)
		}
	}

	// L3-15: Pie / Gantt 过滤 NaN / Inf
	pieRes, err := RenderMermaid("pie\n  \"A\" : NaN\n  \"B\" : Inf\n  \"C\" : 10", p)
	if err != nil {
		t.Fatalf("pie with NaN/Inf failed: %v", err)
	}
	if strings.Contains(pieRes.RawSVG, "NaN") || strings.Contains(pieRes.RawSVG, "Inf") {
		t.Fatalf("pie SVG contains NaN/Inf:\n%s", pieRes.RawSVG)
	}
	ganttRes, err := RenderMermaid("gantt\n  T1 :a1, 2026-01-01, NaNd\n  T2 :a2, after a1, Infd", p)
	if err != nil {
		t.Fatalf("gantt with NaN/Inf failed: %v", err)
	}
	if strings.Contains(ganttRes.RawSVG, "NaN") || strings.Contains(ganttRes.RawSVG, "Inf") {
		t.Fatalf("gantt SVG contains NaN/Inf:\n%s", ganttRes.RawSVG)
	}

	// L3-15: Mermaid 缓存键包含 Surface/Card/Border/Series[1..4]
	ClearCaches()
	src := "classDiagram\n  A <|-- B\n  B <|-- C"
	p1 := theme.Compute(false, theme.AccentBlue, 0.5)
	p2 := p1
	p2.Ok = style.Hex("#11aa22")
	p2.Card = style.Hex("#f5f0e8")
	p2.Line = style.Hex("#445566")
	r1, err := RenderMermaid(src, p1)
	if err != nil {
		t.Fatalf("render p1 failed: %v", err)
	}
	r2, err := RenderMermaid(src, p2)
	if err != nil {
		t.Fatalf("render p2 failed: %v", err)
	}
	if r1.RawSVG == r2.RawSVG {
		t.Fatal("expected Mermaid cache key to distinguish Card/Line/Series[1..4] changes")
	}
}

func TestDiagramRenderInMyGo1Tester(t *testing.T) {
	ClearCaches()
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	mathRes, err := RenderMath(`\frac{a + b}{c^2 + d^2}`, true, 16)
	if err != nil || mathRes.SVG == nil {
		t.Fatalf("RenderMath failed: %v", err)
	}
	mermRes, err := RenderMermaid("sequenceDiagram\n  A->>B: Start\n  B->>A: End", p)
	if err != nil || mermRes.SVG == nil {
		t.Fatalf("RenderMermaid failed: %v", err)
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.Shell), style.Gap(8), style.Padding(8)).Children(func() {
			ui.Image(mathRes.SVG).Fit(ui.Contain).Style(style.Width(mathRes.Width), style.Height(mathRes.Height), style.TextColor(p.Ink))
			ui.Box().Style(style.Width(mermRes.Width), style.Height(mermRes.Height)).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Image(mermRes.SVG, r, ui.Contain)
				painter.Border(r, p.Line, 1, 6)
			})
		})
	}, 420, 260)
	tester.Frame()

	img := tester.Image()
	bg := img.RGBAAt(2, 2)
	diffPixels := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			if img.RGBAAt(x, y) != bg {
				diffPixels++
			}
		}
	}
	if diffPixels < 20 {
		t.Fatalf("期望 1.0 Tester 真渲染出 Math/Mermaid 非空像素，实际差异采样点=%d", diffPixels)
	}
	if len(tester.Untracked()) > 0 || len(tester.OwnedWrites()) > 0 || len(tester.StaticEffects()) > 0 {
		t.Fatalf("diagram 1.0 渲染出现响应式违规: untracked=%v ownedWrites=%v static=%v",
			tester.Untracked(), tester.OwnedWrites(), tester.StaticEffects())
	}
}

func TestERDiagramHidesSyntaxAndFitsText(t *testing.T) {
	for op, want := range map[string]string{"||--o{": "1 : N", "}|..|{": "N : N", "||--o|": "1 : 0..1", "||--||": "1 : 1"} {
		if got := erCardinality(op); got != want {
			t.Errorf("%s 应显示为 %q，得到 %q", op, want, got)
		}
	}
	er, err := parseERDiagram([]string{"USER ||--o{ ORDERS : 下单", "ORDERS {", `tinyint status "0待付款 1已付款 2已发货 3已完成"`, "}"})
	if err != nil {
		t.Fatal(err)
	}
	svg, _, _ := renderClassSVG(er.cd, MermaidPalette{Series: [5]string{"#339cff"}})
	if strings.Contains(svg, "||--") || !strings.Contains(svg, "1 : N  下单") {
		t.Errorf("连线上不该露出画图语法：%s", svg)
	}
	user, orders := er.cd.classMap["USER"], er.cd.classMap["ORDERS"]
	if need := monoTextWidth(orders.members[0], 11.5) + 20; orders.w < need {
		t.Errorf("框宽 %.0f 装不下最长的字段（需要 %.0f）", orders.w, need)
	}
	x, _ := labelSpot(user, orders)
	if half := estimateTextWidth("1 : N  下单", 11, false) / 2; x-half < user.x+user.w || x+half > orders.x {
		t.Errorf("连线文字被框挡住：中心 %.0f，空档 %.0f 到 %.0f", x, user.x+user.w, orders.x)
	}
}

func TestMermaidTilesCoverOversizedDiagram(t *testing.T) {
	ClearCaches()
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	// 时序图消息越多越高，参与者越多越宽。
	talk := func(people, messages int) string {
		var sb strings.Builder
		sb.WriteString("sequenceDiagram\n")
		for i := range people {
			fmt.Fprintf(&sb, "  participant P%d\n", i)
		}
		for i := range messages {
			fmt.Fprintf(&sb, "  P%d->>P%d: 第 %d 条\n", i%people, (i+1)%people, i)
		}
		return sb.String()
	}

	small, err := RenderMermaid(talk(2, 3), p)
	if err != nil {
		t.Fatal(err)
	}
	if small.Tiles != nil {
		t.Fatalf("常规尺寸的图应整张直绘，实际切成 %d 行", len(small.Tiles))
	}

	for name, src := range map[string]string{"竖长": talk(2, 60), "横宽": talk(20, 3)} {
		res, err := RenderMermaid(src, p)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Tiles) == 0 {
			t.Fatalf("%s图 %.0f x %.0f 应切片", name, res.Width, res.Height)
		}
		var height float32
		for _, row := range res.Tiles {
			var width float32
			for _, tile := range row {
				if tile.SVG == nil || tile.Width > mermaidTileSide+1 || tile.Height > mermaidTileSide+1 {
					t.Fatalf("单片超限: %+v", tile)
				}
				width += tile.Width
			}
			if d := width - res.Width; d > 0.01 || d < -0.01 {
				t.Fatalf("%s图一行切片总宽 %.2f，整图宽 %.2f", name, width, res.Width)
			}
			height += row[0].Height
		}
		if d := height - res.Height; d > 0.01 || d < -0.01 {
			t.Fatalf("%s图切片总高 %.2f，整图高 %.2f", name, height, res.Height)
		}
	}

	for _, total := range []float64{1, 1000, 1000.6, 1001, 2000.4, 4180.9} {
		var sum float64
		for _, span := range mermaidTileSpans(total) {
			if span < 1 {
				t.Fatalf("边长 %.1f 切出不足 1 DIP 的片", total)
			}
			sum += span
		}
		if math.Abs(sum-total) > 1e-6 {
			t.Fatalf("边长 %.1f 切片合计 %.4f", total, sum)
		}
	}
}
