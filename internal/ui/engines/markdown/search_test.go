package markdown

import (
	"bytes"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestFindMatchesCaseFoldAndUnicode(t *testing.T) {
	src := strings.Join([]string{
		"# Plume 查找标题",
		"",
		"这里有 **Plume** 与 [plume 链接](https://plume.example.com/plume) 以及 `PLUME`。",
		"",
		"| 列 | 内容 |",
		"|---|---|",
		"| 1 | 表格中的 plume 值 |",
		"",
		"```go",
		"const app = \"plume\"",
		"const again = \"PLUME\"",
		"```",
	}, "\n")

	hits := FindMatches(src, parser.Default, "plume")
	// 期望命中：标题 1 + 段落 3（不含链接隐藏 URL）+ 表格 1 + 代码块 2 = 7 处。
	if len(hits) != 7 {
		t.Fatalf("期望 7 处命中，实际 %d: %+v", len(hits), hits)
	}
	if hits[0].OccInBlock != 0 {
		t.Fatalf("标题首处命中序号应为 0，实际 %+v", hits[0])
	}
	if hits[1].BlockIdx != hits[2].BlockIdx || hits[2].BlockIdx != hits[3].BlockIdx {
		t.Fatalf("同段落内 3 处命中应归属同一块：%+v", hits[1:4])
	}
	if hits[1].OccInBlock != 0 || hits[2].OccInBlock != 1 || hits[3].OccInBlock != 2 {
		t.Fatalf("同段落命中序号应为 0,1,2，实际 %+v", hits[1:4])
	}
	if hits[5].BlockIdx != hits[6].BlockIdx || hits[5].OccInBlock != 0 || hits[6].OccInBlock != 1 {
		t.Fatalf("代码块跨两行命中应同块递增：%+v", hits[5:7])
	}

	zhHits := FindMatches(src, parser.Default, "查找")
	if len(zhHits) != 1 || zhHits[0].BlockIdx != hits[0].BlockIdx {
		t.Fatalf("中文命中异常：%+v", zhHits)
	}
}

func TestPreparedDocumentFindMatchesChunks(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 12; i++ {
		if i == 0 || i == 11 {
			b.WriteString("Section paragraph containing needle token and enough prose to build multiple blocks.\n\n")
		} else {
			b.WriteString("Filler paragraph with plain prose that should be split across prepared document chunks.\n\n")
		}
	}
	prep := PrepareDocument(b.String(), parser.Default, 100, 3, 2)
	if prep.ChunkCount() < 2 {
		t.Fatalf("前置条件需产出 >=2 个分块，实际 %d", prep.ChunkCount())
	}
	hits := prep.FindMatches("needle")
	if len(hits) != 2 {
		t.Fatalf("期望 2 处分块命中，实际 %d: %+v", len(hits), hits)
	}
	if hits[0].ChunkIdx != 0 || hits[1].ChunkIdx != prep.ChunkCount()-1 {
		t.Fatalf("首尾分块索引应落在 0 与 %d，实际 %+v", prep.ChunkCount()-1, hits)
	}
}

func TestMarkdownViewSearchHighlightsParagraphTableAndCode(t *testing.T) {
	src := "Intro **Alpha** and Alpha.\n\n| K | V |\n|---|---|\n| row | alpha |\n\n```go\nvar alpha = 1\n```\n"
	hits := FindMatches(src, parser.Default, "alpha")
	if len(hits) != 4 {
		t.Fatalf("期望 4 处命中，实际 %d: %+v", len(hits), hits)
	}
	matchBg := style.RGBA(240, 180, 40, 0.30)
	activeBg := style.RGBA(240, 145, 20, 0.72)
	hlSig := ui.NewSignal(SearchHighlight{})
	var ve *ViewElement
	tt := ui.NewTester(func() {
		ve = View(src, &Options{Search: hlSig.Get})
	}, 600, 500)
	assertCleanTester(t, tt)

	collectAlphaSpans := func() []ui.Span {
		var out []ui.Span
		var walk func(r *blockRow)
		walk = func(r *blockRow) {
			if r == nil {
				return
			}
			if r.pieces != nil {
				for _, p := range r.pieces.Peek() {
					spans := p.cur
					if p.spans != nil {
						spans = p.spans.Peek()
					}
					for _, sp := range spans {
						if strings.EqualFold(sp.Text, "alpha") {
							out = append(out, sp)
						}
					}
				}
			}
			if r.code != nil {
				for _, ch := range r.code.chunks {
					for _, sp := range ch.spans.Peek() {
						if strings.EqualFold(sp.Text, "alpha") {
							out = append(out, sp)
						}
					}
				}
			}
			for _, k := range r.kidRows() {
				walk(k)
			}
		}
		walk(ve.st.root)
		return out
	}

	baseImg := append([]byte(nil), tt.Image().Pix...)

	// 激活第 2 处（段落第 2 个 Alpha）。
	hlSig.Set(SearchHighlight{
		Query:            "alpha",
		ActiveBlockIdx:   hits[1].BlockIdx,
		ActiveOccInBlock: hits[1].OccInBlock,
		MatchBg:          matchBg,
		ActiveBg:         activeBg,
		ScrollGen:        1,
	})
	tt.Frame()
	spans1 := collectAlphaSpans()
	if len(spans1) != 4 {
		t.Fatalf("开启高亮后应拆出 4 个独立匹配 span，实际 %d", len(spans1))
	}
	img1 := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(baseImg, img1) {
		t.Fatal("开启高亮后实际渲染像素应与无高亮基线不同")
	}

	// 切换到代码块内的命中项：样式与渲染像素均应变化。
	hlSig.Set(SearchHighlight{
		Query:            "alpha",
		ActiveBlockIdx:   hits[3].BlockIdx,
		ActiveOccInBlock: hits[3].OccInBlock,
		MatchBg:          matchBg,
		ActiveBg:         activeBg,
		ScrollGen:        2,
	})
	tt.Frame()
	spans2 := collectAlphaSpans()
	if len(spans2) != 4 {
		t.Fatalf("切换激活命中后仍应保持 4 个匹配 span，实际 %d", len(spans2))
	}
	if spans1[1].Style == spans2[1].Style || spans1[3].Style == spans2[3].Style {
		t.Fatal("激活命中从段落切至代码块时，两处 span 样式均应随激活态切换")
	}
	img2 := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(img1, img2) {
		t.Fatal("切换激活命中后渲染像素应随之更新")
	}

	// 清空查找后恢复无高亮基线像素。
	hlSig.Set(SearchHighlight{})
	tt.Frame()
	if !bytes.Equal(baseImg, tt.Image().Pix) {
		t.Fatal("关闭查找后渲染像素应完全恢复至无高亮基线")
	}
	assertCleanTester(t, tt)
}
