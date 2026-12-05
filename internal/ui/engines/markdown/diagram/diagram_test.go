package diagram

import (
	"fmt"
	"strings"
	"testing"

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
			if resLight.Kind != tc.kind || resLight.SVG == nil {
				t.Fatalf("unexpected kind=%q svg=%v", resLight.Kind, resLight.SVG)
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

type stubExternalRenderer struct {
	mathCalls int
}

func (s *stubExternalRenderer) RenderMath(tex string, display bool, fontSize float32) (MathResult, bool, error) {
	s.mathCalls++
	return MathResult{}, false, nil // 回落内置引擎
}

func (s *stubExternalRenderer) RenderMermaid(src string, pal MermaidPalette) (MermaidResult, bool, error) {
	return MermaidResult{}, false, nil
}

func TestExternalRendererHookFallback(t *testing.T) {
	stub := &stubExternalRenderer{}
	SetExternalRenderer(stub)
	defer SetExternalRenderer(nil)

	res, err := RenderMath("a+b", false, 14)
	if err != nil || res.SVG == nil {
		t.Fatalf("expected fallback builtin render to succeed: err=%v", err)
	}
	if stub.mathCalls != 1 {
		t.Fatalf("expected external renderer called once, got %d", stub.mathCalls)
	}
}
