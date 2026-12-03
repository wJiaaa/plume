package markdown

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func buildChunkTestDoc(sections int) string {
	var b strings.Builder
	b.WriteString("# 总览标题\n\n")
	b.WriteString("开篇段落引用了一个底部链接 [参考文档][ref-doc] 和一条脚注[^note-1]。\n\n")
	for i := 1; i <= sections; i++ {
		fmt.Fprintf(&b, "## 第 %d 节：模块边界与实现细节\n\n", i)
		fmt.Fprintf(&b, "第 %d 节正文第一段，用来模拟真实长回答中的多段架构拆解与文字折行，并再次引用 [参考文档][ref-doc]。\n\n", i)
		fmt.Fprintf(&b, "第 %d 节正文第二段，包含 `inlineCode_%d` 与 **强调说明**，验证分块前后排版一致。\n\n", i, i)
		fmt.Fprintf(&b, "```go\nfunc section%d() int { return %d }\n```\n\n", i, i)
		fmt.Fprintf(&b, "| 列A | 列B |\n| --- | ---: |\n| item-%d | %d |\n\n", i, i*10)
	}
	b.WriteString("[ref-doc]: https://example.com/spec\n\n")
	b.WriteString("[^note-1]: 这是共享文档中的全局脚注定义。\n")
	return b.String()
}

func TestPrepareDocumentThresholdsAndOrphanHeadingGuard(t *testing.T) {
	short := "## 短标题\n\n第一段。\n\n第二段。\n"
	prepShort := PrepareDocument(short, parser.Default, 2500, 8, 4)
	if prepShort.ChunkCount() != 1 {
		t.Fatalf("短文档不应切分，实际 ChunkCount=%d", prepShort.ChunkCount())
	}

	longSrc := buildChunkTestDoc(6)
	prep := PrepareDocument(longSrc, parser.Default, 500, 6, 4)
	if prep.ChunkCount() <= 1 {
		t.Fatalf("长文档应切分为多个分块，实际 ChunkCount=%d", prep.ChunkCount())
	}
	for i := 0; i < prep.ChunkCount(); i++ {
		ch := prep.Chunk(i)
		if len(ch.BlockIndices) == 0 {
			t.Fatalf("分块 %d 不应为空", i)
		}
		lastIdx := ch.BlockIndices[len(ch.BlockIndices)-1]
		if i < prep.ChunkCount()-1 && prep.doc.Block(lastIdx).Kind == parser.Heading {
			t.Fatalf("非末尾分块 %d 不应以孤立标题收尾（block=%d）", i, lastIdx)
		}
		wantNotes := i == prep.ChunkCount()-1
		if ch.IncludeFootnotes != wantNotes {
			t.Fatalf("分块 %d IncludeFootnotes=%v，期望 %v", i, ch.IncludeFootnotes, wantNotes)
		}
	}
}

func TestViewChunkMatchesUnsplitLayoutLinksFootnotesAndRevealed(t *testing.T) {
	src := buildChunkTestDoc(4)
	prep := PrepareDocument(src, parser.Default, 200, 4, 4)
	if prep.ChunkCount() < 3 {
		t.Fatalf("测试文档应至少切出 3 个分块，实际 %d", prep.ChunkCount())
	}

	var clicked []string
	opts := &Options{
		ShareSelection: true,
		WrapCode:       true,
		OnLink: func(url string) {
			clicked = append(clicked, url)
		},
	}

	var fullH, chunkedH float32
	var allRevealed, anyStreaming bool
	allRevealed = true

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Children(func() {
			fullCol := ui.Column(c.Key("full-col")).Width(600).Shrink(0)
			fullCol.Children(func() {
				View(c.Key("full-md"), src, opts)
			})
			fullH = fullCol.Bounds().H

			chunkCol := ui.Column(c.Key("chunk-col")).Width(600).Shrink(0).Selectable()
			chunkCol.Children(func() {
				for idx := 0; idx < prep.ChunkCount(); idx++ {
					gap := prep.ChunkTopGap(c, idx, opts.Theme)
					row := ui.Column(c.Key(fmt.Sprintf("chunk-row-%d", idx))).FillWidth()
					if gap > 0 {
						row.Margin(gap, 0, 0, 0)
					}
					row.Children(func() {
						el := ViewChunk(c.Key(fmt.Sprintf("chunk-md-%d", idx)), prep, idx, opts)
						if !Revealed(el) {
							allRevealed = false
						}
						if StreamingActive(c) {
							anyStreaming = true
						}
					})
				}
			})
			chunkedH = chunkCol.Bounds().H
		})
	}, 1280, 4000)
	tester.Frame()

	if !allRevealed {
		t.Fatal("所有静态 ViewChunk 的 Revealed() 应为 true")
	}
	if anyStreaming {
		t.Fatal("静态 ViewChunk 的 StreamingActive() 应为 false")
	}
	if fullH <= 0 || chunkedH <= 0 {
		t.Fatalf("布局高度应为正值：fullH=%.2f chunkedH=%.2f", fullH, chunkedH)
	}
	if diff := math.Abs(float64(fullH - chunkedH)); diff > 1.5 {
		t.Fatalf("分块总高度与整篇渲染高度偏差过大：fullH=%.2f chunkedH=%.2f diff=%.2f", fullH, chunkedH, diff)
	}
	if !tester.HasText("这是共享文档中的全局脚注定义。") {
		t.Fatalf("最后一个分块应渲染共享文档的脚注定义")
	}
	if !tester.HasText("func section4() int { return 4 }") {
		t.Fatalf("末尾分块的代码块应正常渲染")
	}
	if !tester.HasText("item-4") {
		t.Fatalf("末尾分块的表格应正常渲染")
	}
	// 点击跨块引用链接（[参考文档][ref-doc] 定义在文末，引用在首块与后续块）。
	if err := tester.Click("参考文档"); err != nil {
		t.Fatalf("点击引用链接失败：%v", err)
	}
	tester.Frame()
	if len(clicked) == 0 || clicked[0] != "https://example.com/spec" {
		t.Fatalf("跨块引用链接应解析到文末定义 URL，实际 clicked=%v", clicked)
	}
}

func TestResolveRevisionSkipsSteadyFrameCodeLinkChecks(t *testing.T) {
	calls := 0
	opts := &Options{
		ResolveScope:    "/ws",
		ResolveRevision: 1,
		CodeLink: func(code string) (string, bool) {
			calls++
			if code == "app.go" {
				return "plume-file:app.go", true
			}
			return "", false
		},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		View(c.Key("rev-md"), "查看 `app.go` 与 `other.go` 的实现。", opts)
	}, 600, 120)
	initialCalls := calls
	if initialCalls == 0 {
		t.Fatal("首帧应调用 CodeLink 解析行内代码")
	}
	// 修订号与作用域不变时，后续稳定帧不应再次触发 CodeLink。
	tt.Frame()
	tt.Frame()
	if calls != initialCalls {
		t.Fatalf("稳定帧不应重复调用 CodeLink：initial=%d after=%d", initialCalls, calls)
	}
	// 修订号递增后，下一帧应立刻重新解析。
	opts.ResolveRevision = 2
	tt.Frame()
	if calls <= initialCalls {
		t.Fatalf("ResolveRevision 变化后应重新调用 CodeLink：initial=%d after=%d", initialCalls, calls)
	}
}
