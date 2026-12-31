package diagram

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// drawFlow 按图的原始大小画在纯色底上。
func drawFlow(sc *FlowScene, p theme.Palette, motion FlowMotion) *image.RGBA {
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.Shell)).Children(func() {
			ui.Box().Style(style.Width(sc.Width), style.Height(sc.Height), style.NoShrink(true)).Draw(func(painter *ui.Painter, r ui.Rect) {
				sc.Draw(painter, r, p, motion)
			})
		})
	}, sc.Width, sc.Height)
	defer tt.Close()
	tt.Frame()
	return tt.Image()
}

// inkCount 数出与左上角底色明显不同的像素。
func inkCount(img *image.RGBA) int {
	return inkIn(img, img.Rect)
}

func inkIn(img *image.RGBA, area image.Rectangle) int {
	mid := img.Rect.Dx() / 2
	paper, n := img.RGBAAt(mid, 3), 0
	for y := max(area.Min.Y, 0); y < min(area.Max.Y, img.Rect.Max.Y); y++ {
		for x := max(area.Min.X, 0); x < min(area.Max.X, img.Rect.Max.X); x++ {
			c := img.RGBAAt(x, y)
			if d := math.Abs(float64(c.R)-float64(paper.R)) + math.Abs(float64(c.G)-float64(paper.G)) + math.Abs(float64(c.B)-float64(paper.B)); d > 60 {
				n++
			}
		}
	}
	return n
}

func TestFlowDrawsEveryShapeAndLink(t *testing.T) {
	src := `flowchart TD
  A([开始]) --> B{判断}
  B -->|是| C[(数据库)]
  B -.->|否| D((结束))
  C ==> E{{输出}}
  C <--> F[[子程序]]
  D --- G(圆角)
  subgraph Core[核心链路]
    E --> H[收尾]
  end`
	doc, err := ParseMermaid(src)
	if err != nil {
		t.Fatal(err)
	}
	sc := newFlowScene(doc.Flow)
	img := drawFlow(sc, theme.Compute(false, theme.AccentBlue, 0.5), nil)
	around := func(x, y, w, h float64) image.Rectangle {
		return image.Rect(int(x), int(y), int(math.Ceil(x+w)), int(math.Ceil(y+h)))
	}
	for _, n := range sc.graph.nodes {
		if inkIn(img, around(n.x-1, n.y-1, n.w+2, n.h+2)) < 60 {
			t.Errorf("节点 %q 没有画出来", n.label)
		}
	}
	for _, l := range sc.links {
		u, v := sc.graph.nodes[l.u], sc.graph.nodes[l.v]
		midX, midY := (u.x+u.w/2+v.x+v.w/2)/2, (u.y+u.h+v.y)/2
		if l.to == "F" || v.layer != u.layer+1 {
			continue
		}
		if inkIn(img, around(midX-12, midY-12, 24, 24)) == 0 {
			t.Errorf("连线 %s 到 %s 没有画出来", l.from, l.to)
		}
	}
}

func TestDraftGrowsWithoutMovingWhatIsDrawn(t *testing.T) {
	var lines []string
	lines = append(lines, "flowchart TD")
	for i := 1; i < 30; i++ {
		lines = append(lines, fmt.Sprintf("  S%d[第 %d 步] --> S%d[第 %d 步]", i, i, i+1, i+1))
	}
	type spot struct{ x, y float64 }
	seen := map[string]spot{}
	height := float32(0)
	for n := 1; n <= len(lines); n++ {
		sc, err := DraftMermaid(strings.Join(lines[:n], "\n") + "\n")
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			if sc != nil {
				t.Fatal("只有首行时还没有能画的内容")
			}
			continue
		}
		if sc == nil || len(sc.graph.nodes) != n {
			t.Fatalf("写完 %d 行应画出 %d 个节点：%+v", n, n, sc)
		}
		if sc.Height <= height {
			t.Fatalf("第 %d 行写完后图没有变高：%.0f 到 %.0f", n, height, sc.Height)
		}
		height = sc.Height
		for _, node := range sc.graph.nodes {
			at := spot{x: node.x + node.w/2 - float64(sc.Width)/2, y: node.y}
			if was, ok := seen[node.id]; ok && math.Abs(was.x-at.x)+math.Abs(was.y-at.y) > 0.01 {
				t.Fatalf("第 %d 行写完后，已画好的 %s 从 %v 挪到了 %v", n, node.id, was, at)
			}
			seen[node.id] = at
		}
	}
}

func TestDraftWaitsForLinksAndRejectsUnknownSyntax(t *testing.T) {
	for name, tc := range map[string]struct {
		src     string
		nodes   int // 0 表示还不该画
		invalid bool
	}{
		"空":         {src: ""},
		"先列节点":      {src: "flowchart TD\n  A[甲]\n  B[乙]\n  C[丙]\n"},
		"连上的才画":     {src: "flowchart TD\n  A[甲]\n  B[乙]\n  C[丙]\n  A --> B\n", nodes: 2},
		"分组还没写完":    {src: "flowchart TD\n  subgraph G[组]\n    A --> B\n", nodes: 2},
		"状态图":       {src: "stateDiagram-v2\n  [*] --> Idle\n", nodes: 2},
		"时序图写完才画":   {src: "sequenceDiagram\n  A->>B: hi\n"},
		"不支持的图":     {src: "mindmap\n  root\n", invalid: true},
		"不支持的方向":    {src: "flowchart XY\n", invalid: true},
		"画不出来的节点写法": {src: "flowchart TD\n  A[甲 --> B\n", invalid: true},
	} {
		t.Run(name, func(t *testing.T) {
			sc, err := DraftMermaid(tc.src)
			if (err != nil) != tc.invalid {
				t.Fatalf("错误不符：%v", err)
			}
			if got := 0; sc != nil {
				if got = len(sc.graph.nodes); got != tc.nodes {
					t.Fatalf("应画 %d 个节点，实际 %d 个", tc.nodes, got)
				}
			} else if tc.nodes != 0 {
				t.Fatalf("应画 %d 个节点，实际还没画", tc.nodes)
			}
		})
	}
}

// halfway 让每个图形都停在画到一半的样子。
type halfway struct{ part float32 }

func (halfway) Steer(_ string, _ int, to, _ float64) float64 { return to }

func (h halfway) Grown(string, int) float32 { return h.part }

func TestFlowInkGrowsWithProgress(t *testing.T) {
	doc, err := ParseMermaid("flowchart TD\n  A[开始] -->|然后| B{判断}\n  B --> C((结束))")
	if err != nil {
		t.Fatal(err)
	}
	sc, pal := newFlowScene(doc.Flow), theme.Compute(false, theme.AccentBlue, 0.5)
	if n := inkCount(drawFlow(sc, pal, halfway{0})); n != 0 {
		t.Fatalf("还没开始画时不应有笔画，实际 %d 个像素", n)
	}
	half, full := inkCount(drawFlow(sc, pal, halfway{0.5})), inkCount(drawFlow(sc, pal, nil))
	if half == 0 || half >= full {
		t.Fatalf("画到一半的笔画应少于成品：%d 与 %d", half, full)
	}
}

func TestRenderMermaidFlowAndStateShareCacheAcrossThemes(t *testing.T) {
	ClearCaches()
	light := theme.Compute(false, theme.AccentBlue, 0.0)
	mid := theme.Compute(false, theme.AccentBlue, 0.5)
	dark := theme.Compute(true, theme.AccentBlue, 1.0)

	flowSrc := "flowchart TD\n  A[Start] --> B[End]\n"
	f1, err := RenderMermaid(flowSrc, light)
	if err != nil || f1.Flow == nil {
		t.Fatalf("flowchart render failed: %v", err)
	}
	f2, err := RenderMermaid(flowSrc, mid)
	if err != nil || f2.Flow != f1.Flow {
		t.Fatalf("flowchart 跨 DarkMix 应命中同一缓存 FlowScene：%p vs %p err=%v", f1.Flow, f2.Flow, err)
	}
	f3, err := RenderMermaid(flowSrc, dark)
	if err != nil || f3.Flow != f1.Flow {
		t.Fatalf("flowchart 跨明暗主题应命中同一缓存 FlowScene：%p vs %p err=%v", f1.Flow, f3.Flow, err)
	}
	if got := defaultMermaidCache.Len(); got != 1 {
		t.Fatalf("flowchart 跨 3 个主题只应占 1 条缓存，实际=%d", got)
	}

	stateSrc := "stateDiagram-v2\n  [*] --> Idle\n  Idle --> Done\n"
	s1, err := RenderMermaid(stateSrc, light)
	if err != nil || s1.Flow == nil {
		t.Fatalf("stateDiagram render failed: %v", err)
	}
	s2, err := RenderMermaid(stateSrc, dark)
	if err != nil || s2.Flow != s1.Flow {
		t.Fatalf("stateDiagram 跨明暗主题应命中同一缓存 FlowScene：%p vs %p err=%v", s1.Flow, s2.Flow, err)
	}
	if got := defaultMermaidCache.Len(); got != 2 {
		t.Fatalf("flowchart + stateDiagram 应仅占 2 条缓存，实际=%d", got)
	}

	// 非流程图（如 sequenceDiagram）依赖主题着色 SVG，明暗主题应各自缓存。
	seqSrc := "sequenceDiagram\n  Alice->>Bob: Hi\n"
	q1, err := RenderMermaid(seqSrc, light)
	if err != nil || q1.RawSVG == "" {
		t.Fatalf("sequenceDiagram light render failed: %v", err)
	}
	q2, err := RenderMermaid(seqSrc, dark)
	if err != nil || q2.RawSVG == "" || q1.RawSVG == q2.RawSVG {
		t.Fatalf("sequenceDiagram 明暗主题应产出不同着色 SVG")
	}
	if got := defaultMermaidCache.Len(); got != 4 {
		t.Fatalf("sequenceDiagram 明暗两版后总缓存应为 4，实际=%d", got)
	}
}
