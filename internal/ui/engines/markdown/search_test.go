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

	hits := FindMatches(src, parser.Default, "plume", SearchOptions{})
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

	zhHits := FindMatches(src, parser.Default, "查找", SearchOptions{})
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
	hits := prep.FindMatches("needle", SearchOptions{})
	if len(hits) != 2 {
		t.Fatalf("期望 2 处分块命中，实际 %d: %+v", len(hits), hits)
	}
	if hits[0].ChunkIdx != 0 || hits[1].ChunkIdx != prep.ChunkCount()-1 {
		t.Fatalf("首尾分块索引应落在 0 与 %d，实际 %+v", prep.ChunkCount()-1, hits)
	}
}

func TestMarkdownViewSearchHighlightsParagraphTableAndCode(t *testing.T) {
	src := "Intro **Alpha** and Alpha.\n\n| K | V |\n|---|---|\n| row | alpha |\n\n```go\nvar alpha = 1\n```\n"
	hits := FindMatches(src, parser.Default, "alpha", SearchOptions{})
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

func TestFindMatchesOptionsMatchesRenderedView(t *testing.T) {
	// 1. HardBreaks 切换时，跨软换行短语与 View 渲染高亮数必须严格一致。
	breakSrc := "alpha\nbeta"
	if hits := FindMatches(breakSrc, parser.Default, "alpha beta", SearchOptions{HardBreaks: false}); len(hits) != 1 {
		t.Fatalf("HardBreaks=false 软换行展开为空格，应命中 1 次，got=%+v", hits)
	}
	if hits := FindMatches(breakSrc, parser.Default, "alpha beta", SearchOptions{HardBreaks: true}); len(hits) != 0 {
		t.Fatalf("HardBreaks=true 软换行展开为换行，不应跨行命中，got=%+v", hits)
	}

	// 2. FileLink 重写可见文本（Label+Line）与 Inert 退化态与 View 高亮数必须完全一致。
	linkSrc := "查看 [full/path/app.go](full/path/app.go#L42) 与 [旧标题](session://archived) 以及 [旧名](session://live)。"
	fileLinkFn := func(dest, label string) (FileLink, bool) {
		switch dest {
		case "full/path/app.go#L42":
			return FileLink{Label: "app.go", Line: ":42"}, true
		case "session://archived":
			return FileLink{Label: "不该替换", Inert: true}, true
		case "session://live":
			return FileLink{Label: "实时新标题"}, true
		default:
			return FileLink{}, false
		}
	}
	opts := SearchOptions{HardBreaks: true, FileLink: fileLinkFn}

	if hits := FindMatches(linkSrc, parser.Default, "app.go:42", opts); len(hits) != 1 {
		t.Fatalf("应命中展开后的 file.Label+file.Line（app.go:42），got=%+v", hits)
	}
	if hits := FindMatches(linkSrc, parser.Default, "full/path", opts); len(hits) != 0 {
		t.Fatalf("文件签重写后的原始路径前缀不应命中，got=%+v", hits)
	}
	if hits := FindMatches(linkSrc, parser.Default, "旧标题", opts); len(hits) != 1 {
		t.Fatalf("Inert 文件签应保留原文「旧标题」，got=%+v", hits)
	}
	if hits := FindMatches(linkSrc, parser.Default, "不该替换", opts); len(hits) != 0 {
		t.Fatalf("Inert 文件签不得展开 file.Label，got=%+v", hits)
	}
	if hits := FindMatches(linkSrc, parser.Default, "实时新标题", opts); len(hits) != 1 {
		t.Fatalf("有效会话签应命中实时标题，got=%+v", hits)
	}

	// PreparedDocument 路径与非分块路径一致。
	prep := PrepareDocument(linkSrc, parser.Default, 1, 1, 4)
	if got := prep.FindMatches("app.go:42", opts); len(got) != 1 {
		t.Fatalf("PreparedDocument.FindMatches 应命中 app.go:42，got=%+v", got)
	}

	// 核对 View 实际高亮切分出的 span 命中数与 FindMatches 一致。
	matchBg := style.RGBA(240, 180, 40, 0.30)
	hlSig := ui.NewSignal(SearchHighlight{Query: "app.go:42", MatchBg: matchBg})
	var ve *ViewElement
	tt := ui.NewTester(func() {
		ve = View(linkSrc, &Options{HardBreaks: true, FileLink: fileLinkFn, Search: hlSig.Get})
	}, 600, 240)
	assertCleanTester(t, tt)

	var joined strings.Builder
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
					joined.WriteString(sp.Text)
				}
			}
		}
		for _, k := range r.kidRows() {
			walk(k)
		}
	}
	walk(ve.st.root)
	renderedHits := len(findFoldByteRanges(joined.String(), "app.go:42"))
	scannedHits := len(FindMatches(linkSrc, parser.Default, "app.go:42", opts))
	if renderedHits != scannedHits || scannedHits != 1 {
		t.Fatalf("View 渲染命中数与 FindMatches 不一致：rendered=%d scanned=%d", renderedHits, scannedHits)
	}
}

func TestSearchStepPreservesNonActivePieceRowIdentity(t *testing.T) {
	src := "First [alpha link](https://example.com) here.\n\nSecond alpha line.\n\nThird alpha line."
	hits := FindMatches(src, parser.Default, "alpha", SearchOptions{})
	if len(hits) != 3 {
		t.Fatalf("期望 3 处命中，实际 %d", len(hits))
	}
	matchBg := style.RGBA(240, 180, 40, 0.30)
	activeBg := style.RGBA(240, 145, 20, 0.72)
	hlSig := ui.NewSignal(SearchHighlight{
		Query:            "alpha",
		ActiveBlockIdx:   hits[1].BlockIdx,
		ActiveOccInBlock: hits[1].OccInBlock,
		MatchBg:          matchBg,
		ActiveBg:         activeBg,
		ScrollGen:        1,
	})
	var ve *ViewElement
	tt := ui.NewTester(func() {
		ve = View(src, &Options{Search: hlSig.Get})
	}, 600, 320)
	assertCleanTester(t, tt)

	firstBlockPieces := func() []*pieceRow {
		kids := ve.st.root.kidRows()
		if len(kids) == 0 || kids[0].pieces == nil {
			return nil
		}
		return append([]*pieceRow(nil), kids[0].pieces.Peek()...)
	}
	before := firstBlockPieces()
	if len(before) == 0 {
		t.Fatal("首段应存在已挂载的 pieceRow")
	}

	// 将激活命中从第 2 段切到第 3 段：第 1 段非激活命中的 style.Attr 指针驻留稳定，pieceRow 不得重建。
	hlSig.Set(SearchHighlight{
		Query:            "alpha",
		ActiveBlockIdx:   hits[2].BlockIdx,
		ActiveOccInBlock: hits[2].OccInBlock,
		MatchBg:          matchBg,
		ActiveBg:         activeBg,
		ScrollGen:        2,
	})
	tt.Frame()
	after := firstBlockPieces()
	if len(after) != len(before) {
		t.Fatalf("非激活段 pieceRow 数量变化：before=%d after=%d", len(before), len(after))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("切换激活命中时非激活段 pieceRow[%d] 被重建", i)
		}
	}
	assertCleanTester(t, tt)
}

func TestFindMatchesInlineMathAndSkippedCodeBlocks(t *testing.T) {
	src := strings.Join([]string{
		"Formula $alpha + beta$ then alpha.",
		"",
		"```mermaid",
		"graph TD; alpha --> beta",
		"```",
		"",
		"```choices",
		"alpha option",
		"```",
		"",
		"```go",
		"const alpha = 1",
		"```",
	}, "\n")

	opts := SearchOptions{
		InlineMath: true,
		SkipCodeBlock: func(lang string) bool {
			return lang == "mermaid" || lang == "choices"
		},
	}
	hits := FindMatches(src, parser.Default|parser.ExtDollarMath, "alpha", opts)
	// 期望仅命中首段公式后的 alpha（OccInBlock=0）与 go 代码块内的 alpha（OccInBlock=0），不产生公式/自定义块幻影命中。
	if len(hits) != 2 {
		t.Fatalf("期望 2 处命中，实际 %d: %+v", len(hits), hits)
	}
	if hits[0].OccInBlock != 0 || hits[1].OccInBlock != 0 {
		t.Fatalf("行内公式占位后正文与代码块的 OccInBlock 均应为 0：%+v", hits)
	}
}
