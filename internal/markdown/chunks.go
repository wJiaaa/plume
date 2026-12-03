// chunks.go 提供已完成长 Markdown 文档的一次性解析分块（PreparedDocument）与按块渲染入口（ViewChunk），
// 配合外层 ui.List 实现块级虚拟化，同时保持跨块引用链接、脚注编号与标题/块间距逐像素一致。
package markdown

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	defaultBlockSpacingEm  float32 = 0.75
	defaultHeadingTopEm    float32 = 1.4
	defaultHeadingBottomEm float32 = 0.55
)

// BlockChunk 描述 PreparedDocument 中一个可独立挂载到 ui.List 的顶层块分组。
type BlockChunk struct {
	// BlockIndices 是共享 parser.Document 中的顶层块索引序列。
	BlockIndices []int
	// PrevHeadingLevel 记录紧邻当前分块之前那一个顶层块的标题级别（非标题时为 0），用于计算精确块间距。
	PrevHeadingLevel int
	// FirstBlockKind 与 FirstHeadingLevel 记录本分块首块类型与标题级别。
	FirstBlockKind    parser.Kind
	FirstHeadingLevel int
	// IncludeFootnotes 为真时在该分块末尾绘制全文脚注列表（仅最后一个分块置真）。
	IncludeFootnotes bool
}

// PreparedDocument 保存已解析的静态 Markdown 语法树、预计算脚注序号和顶层块分组，
// 可在多个 ViewChunk 之间只读复用，避免每块重复解析或丢失引用链接/脚注上下文。
type PreparedDocument struct {
	src    string
	ext    parser.Extensions
	doc    *parser.Document
	notes  map[string]int
	chunks []BlockChunk
}

type chunkVisBlock struct {
	index        int
	kind         parser.Kind
	headingLevel int
	weight       int
}

// PrepareDocument 解析静态 Markdown 文本 src 并按权重切分为多个顶层 BlockChunk。
// 当文本字节数小于 minBytes 或可见顶层块数小于 minBlocks 时保持为单个分块不切分；
// 切分时会避免把标题孤立留在分块末尾。
func PrepareDocument(src string, ext parser.Extensions, minBytes, minBlocks, targetWeight int) *PreparedDocument {
	if ext == 0 {
		ext = parser.Default
	}
	if targetWeight <= 0 {
		targetWeight = 4
	}
	doc := parser.New(ext)
	doc.SetStreaming(false)
	doc.Set(src)

	notes := collectDocNotes(doc)
	vis := collectTopLevelBlocks(doc)
	prep := &PreparedDocument{
		src:   src,
		ext:   ext,
		doc:   doc,
		notes: notes,
	}
	if len(vis) == 0 {
		if len(notes) > 0 {
			prep.chunks = []BlockChunk{{IncludeFootnotes: true}}
		}
		return prep
	}
	if len(src) < minBytes || len(vis) < minBlocks {
		indices := make([]int, len(vis))
		for i, v := range vis {
			indices[i] = v.index
		}
		prep.chunks = []BlockChunk{{
			BlockIndices:      indices,
			FirstBlockKind:    vis[0].kind,
			FirstHeadingLevel: vis[0].headingLevel,
			IncludeFootnotes:  true,
		}}
		return prep
	}

	var chunks []BlockChunk
	for i := 0; i < len(vis); {
		start := i
		weight := 0
		for i < len(vis) {
			if i > start && weight+vis[i].weight > targetWeight {
				break
			}
			weight += vis[i].weight
			i++
			if weight >= targetWeight {
				break
			}
		}
		i = adjustTrailingHeadings(vis, start, i)

		indices := make([]int, i-start)
		for k := start; k < i; k++ {
			indices[k-start] = vis[k].index
		}
		prevHeading := 0
		if start > 0 && vis[start-1].kind == parser.Heading {
			prevHeading = vis[start-1].headingLevel
		}
		chunks = append(chunks, BlockChunk{
			BlockIndices:      indices,
			PrevHeadingLevel:  prevHeading,
			FirstBlockKind:    vis[start].kind,
			FirstHeadingLevel: vis[start].headingLevel,
			IncludeFootnotes:  i == len(vis),
		})
	}
	prep.chunks = chunks
	return prep
}

// adjustTrailingHeadings 防止标题被孤立留在非末尾分块的尾部：
// 若当前分块前面已有非标题内容，则把尾部连续标题退回下一分块；
// 若当前分块全由标题组成且后面还有正文块，则顺手带入紧跟的一个正文块。
func adjustTrailingHeadings(vis []chunkVisBlock, start, end int) int {
	if end >= len(vis) || end <= start || vis[end-1].kind != parser.Heading {
		return end
	}
	firstTrailingHeading := end - 1
	for firstTrailingHeading > start && vis[firstTrailingHeading-1].kind == parser.Heading {
		firstTrailingHeading--
	}
	if firstTrailingHeading > start {
		return firstTrailingHeading
	}
	for end < len(vis) && vis[end].kind == parser.Heading {
		end++
	}
	if end < len(vis) {
		end++
	}
	return end
}

func collectDocNotes(doc *parser.Document) map[string]int {
	var notes map[string]int
	n := 0
	for i := 1; i < doc.Len(); i++ {
		if b := doc.Block(i); b.Kind == parser.FootnoteDefinition {
			if notes == nil {
				notes = map[string]int{}
			}
			key := parser.NormalizeLabel(b.Label())
			if _, ok := notes[key]; !ok {
				n++
				notes[key] = n
			}
		}
	}
	return notes
}

func collectTopLevelBlocks(doc *parser.Document) []chunkVisBlock {
	if doc.Len() == 0 {
		return nil
	}
	var vis []chunkVisBlock
	rootNext := doc.Block(0).Next
	for j := 1; j < rootNext; j = doc.Block(j).Next {
		b := doc.Block(j)
		if b.Kind == parser.FootnoteDefinition || (b.Kind == parser.Paragraph && doc.LineCount(j) == 0) {
			continue
		}
		vis = append(vis, chunkVisBlock{
			index:        j,
			kind:         b.Kind,
			headingLevel: b.Level,
			weight:       topLevelBlockWeight(doc, j, b),
		})
	}
	return vis
}

func topLevelBlockWeight(doc *parser.Document, idx int, b *parser.Block) int {
	switch b.Kind {
	case parser.CodeBlock, parser.Table:
		return 2
	case parser.Paragraph:
		if b.End-b.Start >= 500 {
			return 2
		}
		return 1
	case parser.List:
		items := 0
		for k := idx + 1; k < b.Next; k = doc.Block(k).Next {
			items++
		}
		return max(1, min(4, (items+1)/2))
	case parser.Quote:
		children := 0
		for k := idx + 1; k < b.Next; k = doc.Block(k).Next {
			children++
		}
		return max(1, min(3, children))
	default:
		return 1
	}
}

// Source 返回准备该文档时使用的原始 Markdown 字符串。
func (p *PreparedDocument) Source() string {
	if p == nil {
		return ""
	}
	return p.src
}

// ChunkCount 返回切分后的顶层分块数量。
func (p *PreparedDocument) ChunkCount() int {
	if p == nil {
		return 0
	}
	return len(p.chunks)
}

// Chunk 返回第 idx 个分块的元信息副本。
func (p *PreparedDocument) Chunk(idx int) BlockChunk {
	if p == nil || idx < 0 || idx >= len(p.chunks) {
		return BlockChunk{}
	}
	return p.chunks[idx]
}

// ChunkTopGap 返回第 idx 个分块（idx > 0）与其前一分块之间的顶部像素间距，
// 与完整 Markdown 视图在 view_blocks.go 中计算的块间距、标题上下间距完全一致。
func (p *PreparedDocument) ChunkTopGap(c *ui.Context, idx int, th *Theme) float32 {
	if p == nil || idx <= 0 || idx >= len(p.chunks) {
		return 0
	}
	ch := p.chunks[idx]
	fontSize := float32(0)
	blockSpacing := float32(0)
	if th != nil {
		fontSize = th.FontSize
		blockSpacing = th.BlockSpacing
	}
	if fontSize == 0 {
		if c != nil && c.Theme().FontSize > 0 {
			fontSize = c.Theme().FontSize
		} else {
			fontSize = 14
		}
	}
	if blockSpacing == 0 {
		blockSpacing = defaultBlockSpacingEm
	}
	top := fontSize * blockSpacing
	if ch.PrevHeadingLevel > 0 && ch.PrevHeadingLevel <= 6 {
		bottom := float32(0)
		if th != nil {
			bottom = th.Headings[ch.PrevHeadingLevel-1].Bottom
		}
		if bottom == 0 {
			bottom = defaultHeadingBottomEm
		}
		top = fontSize * bottom
	}
	if ch.FirstBlockKind == parser.Heading && ch.FirstHeadingLevel > 0 && ch.FirstHeadingLevel <= 6 {
		hTop := float32(0)
		if th != nil {
			hTop = th.Headings[ch.FirstHeadingLevel-1].Top
		}
		if hTop == 0 {
			hTop = defaultHeadingTopEm
		}
		top = max(top, fontSize*hTop)
	}
	return top
}

// ViewChunk 渲染 PreparedDocument 的第 chunkIdx 个分块。
// 所有分块共享已解析的 parser.Document 与脚注编号；外层 ui.List 负责按视口挂载和卸载各分块，
// 且与 ShareSelection 协同支持跨分块划词选择与复制。
func ViewChunk(c *ui.Context, prep *PreparedDocument, chunkIdx int, o *Options) ui.Element {
	if prep == nil || chunkIdx < 0 || chunkIdx >= len(prep.chunks) {
		return ui.Column(c)
	}
	if o == nil {
		o = &defaultOptions
	}
	ch := prep.chunks[chunkIdx]
	root := ui.Column(c)
	st := *ui.Local(root, stateKey{}, newState)
	st.o = o
	if st.doc != prep.doc {
		st.doc = prep.doc
		st.ext = prep.ext
		st.paras, st.tasks = st.paras[:0], st.tasks[:0]
		st.forget()
		st.docVersion++
	}
	st.reveal.src = prep.src
	st.reveal.shown = len(prep.src)
	st.reveal.visibleShown = len(prep.src)
	st.reveal.revealing = false
	st.reveal.marks = st.reveal.marks[:0]
	st.fade = nil
	st.lastRaw = prep.src
	st.theme(c)
	th := &st.th

	root.FontSize(th.FontSize).LineHeight(th.LineHeight).TextColor(th.Text)
	if th.Font != "" {
		root.Font(th.Font)
	}
	if th.LetterSpacing != 0 {
		root.LetterSpacing(th.em(th.LetterSpacing))
	}
	if o.ShareSelection {
		if outer := outerView(c); outer != nil {
			outer.nested = append(outer.nested, nestedView{st, outer.cur})
		}
	} else {
		root.Selectable()
		root.CopyData(st.copyData)
		root.ContextMenu(func(m *ui.Menu) {
			m.EditItems()
			if m.Item(stringsForLocale(c.Locale()).CopyAsMarkdown()).Chosen() {
				c.Services().WriteClipboardData(markdownData(st.copyMarkdown(root.SelectedTexts())))
			}
		})
		if root.FocusWithin() && root.Shortcut(ui.Cmd|ui.Shift, ui.KeyC) {
			c.Services().WriteClipboardData(markdownData(st.copyMarkdown(root.SelectedTexts())))
		}
	}
	st.elems = st.elems[:0]
	clear(st.nested)
	st.nested, st.cur, st.listDepth = st.nested[:0], 0, 0
	// 只读复用预计算脚注映射，禁止在 ViewChunk 内写回 st.notes。
	st.notes = prep.notes
	root.Children(func() {
		prev := outerView(c)
		setBuilding(c, st)
		defer setBuilding(c, prev)
		st.buildBlockIndices(c, ch.BlockIndices, spanStyle{})
		if ch.IncludeFootnotes {
			st.footnotes(c)
		}
	})
	return root
}

func (st *viewState) buildBlockIndices(c *ui.Context, indices []int, base spanStyle) {
	d := st.doc
	th := &st.th
	first := true
	prevHeading := 0
	for _, j := range indices {
		b := d.Block(j)
		top := float32(0)
		if !first {
			top = th.em(th.BlockSpacing)
			if prevHeading > 0 {
				top = th.em(th.Headings[prevHeading-1].Bottom)
			}
			if b.Kind == parser.Heading {
				top = max(top, th.em(th.Headings[b.Level-1].Top))
			}
		}
		el := st.block(c, j, false, base)
		if top > 0 {
			el.Margin(top, 0, 0, 0)
		}
		if st.scrollTo == j {
			el.ScrollIntoView()
			st.scrollTo = -1
		}
		prevHeading = 0
		if b.Kind == parser.Heading {
			prevHeading = b.Level
		}
		first = false
	}
}
