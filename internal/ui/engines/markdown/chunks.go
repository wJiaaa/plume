// chunks.go 提供已完成长 Markdown 文档的一次性解析分块（PreparedDocument）与 1.0 Retained 分块渲染入口（ViewChunk），
// 配合外层虚拟列表实现块级虚拟化，同时保持跨块引用链接、脚注编号与标题/块间距逐像素一致。
package markdown

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// BlockChunk 描述 PreparedDocument 中一个可独立挂载到外层列表的顶层块分组。
type BlockChunk struct {
	BlockIndices      []int
	PrevHeadingLevel  int
	FirstBlockKind    parser.Kind
	FirstHeadingLevel int
	IncludeFootnotes  bool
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
	prep := &PreparedDocument{src: src, ext: ext, doc: doc, notes: notes}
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
		if b.Kind == parser.FootnoteDefinition || b.Kind == parser.Frontmatter || (b.Kind == parser.Paragraph && doc.LineCount(j) == 0) {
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
func (p *PreparedDocument) ChunkTopGap(idx int, th *Theme) float32 {
	if p == nil || idx <= 0 || idx >= len(p.chunks) {
		return 0
	}
	ch := p.chunks[idx]
	resolved := resolve(th, DefaultTheme(ui.Untrack(ui.Current().Theme)))
	top := resolved.Em(resolved.BlockSpacing)
	if ch.PrevHeadingLevel > 0 && ch.PrevHeadingLevel <= 6 {
		top = resolved.Em(resolved.Headings[ch.PrevHeadingLevel-1].Bottom)
	}
	if ch.FirstBlockKind == parser.Heading && ch.FirstHeadingLevel > 0 && ch.FirstHeadingLevel <= 6 {
		top = max(top, resolved.Em(resolved.Headings[ch.FirstHeadingLevel-1].Top))
	}
	return top
}

type chunkInput struct {
	tick    int
	imgTick uint64
}

// ViewChunk 渲染 PreparedDocument 的第 chunkIdx 个分块（1.0 Retained Mode），
// 复用共享 parser.Document 与脚注编号，并与 ShareSelection 协同支持跨分块划词与复制。
func ViewChunk(prep *PreparedDocument, chunkIdx int, o *Options) *ViewElement {
	c := ui.Current()
	if prep == nil || chunkIdx < 0 || chunkIdx >= len(prep.chunks) {
		return &ViewElement{Element: ui.Column(), revealed: ui.NewSignal(true)}
	}
	if o == nil {
		o = &defaultOptions
	}
	ic := o.imageCache(true)
	ch := prep.chunks[chunkIdx]
	st := &viewState{
		c:          c,
		o:          o,
		doc:        prep.doc,
		ext:        prep.ext,
		th:         ui.Untrack(func() Theme { return resolveViewTheme(c, o) }),
		docVersion: 1,
		lastRaw:    prep.src,
		notes:      prep.notes,
		root:       newRow(blockKey{kind: parser.Root}),
		footnotes:  newRow(blockKey{kind: parser.Root}),
		revealed:   ui.NewSignal(true),
		tick:       ui.NewSignal(0).OwnedWrite(),
		imgTick:    ui.NewSignal(ic.Revision()),
		themeTick:  ui.NewSignal[uint64](0),
	}
	kidsSignal(st.root)
	kidsSignal(st.footnotes)
	st.reveal.SnapTo(prep.src)
	st.sb.Doc, st.sb.Theme = st.doc, &st.th
	root := ui.Column()
	st.mountRoot(root)
	st.mountChildren(root)
	st.refreshResolverSnapshot()
	st.snapshotResolvers()
	st.followResolvers()
	st.bindThemeUpdates()
	st.bindSearchUpdates()
	st.bindReadHighlightUpdates()

	hasImages := chunkContainsImages(prep.doc, ch.BlockIndices)
	ui.Watch(func() chunkInput {
		if !hasImages {
			return chunkInput{tick: st.tick.Get()}
		}
		return chunkInput{tick: st.tick.Get(), imgTick: st.imgTick.Get()}
	}, func(_, _ chunkInput) {
		st.refreshResolverSnapshot()
		st.pass++
		st.texts = st.texts[:0]
		st.syncBlockIndices(ch.BlockIndices, spanStyle{})
		if ch.IncludeFootnotes {
			st.syncFootnotes()
		}
		st.snapshotResolvers()
		if st.needTextResolverWatch() {
			st.synced.Set(st.pass)
		}
	})
	return &ViewElement{Element: root, revealed: st.revealed, st: st}
}

func (st *viewState) syncBlockIndices(indices []int, base spanStyle) {
	d := st.doc
	th := &st.th
	kids := st.kidsOf(st.root)
	first := true
	prevHeading := 0
	for _, j := range indices {
		b := d.Block(j)
		top := float32(0)
		if !first {
			top = th.Em(th.BlockSpacing)
			if prevHeading > 0 {
				top = th.Em(th.Headings[prevHeading-1].Bottom)
			}
			if b.Kind == parser.Heading {
				top = max(top, th.Em(th.Headings[b.Level-1].Top))
			}
		}
		row := st.setLook(st.root, st.rowOf(st.root, j, 0), blockLook{top: top, alpha: 1})
		st.syncRow(row, j, 0, base)
		kids.add(row)
		prevHeading = 0
		if b.Kind == parser.Heading {
			prevHeading = b.Level
		}
		first = false
	}
	st.setKids(st.root, &kids)
}

func chunkContainsImages(doc *parser.Document, indices []int) bool {
	for _, j := range indices {
		end := doc.Block(j).Next
		for k := j; k < end; k++ {
			for _, in := range doc.Inlines(k) {
				if in.Kind == parser.Image {
					return true
				}
			}
		}
	}
	return false
}

func rowSliceEqual(a, b []*blockRow) bool { return slices.Equal(a, b) }

// kidsSignal 按需为容器块创建子行列表信号，避免普通段落、标题等叶子块白白分配信号。
func kidsSignal(r *blockRow) *ui.Signal[[]*blockRow] {
	if r.kids == nil {
		r.kids = ui.NewSignalFunc[[]*blockRow](nil, rowSliceEqual)
	}
	return r.kids
}

func (r *blockRow) kidRows() []*blockRow {
	if r.kids == nil {
		return nil
	}
	return r.kids.Peek()
}

// settled 报告当前视图是否已处于静态稳态（非流式且无淡入或流式特效），
// 此时新挂载的块、列表项与文本片段可直接省去细粒度信号。
func (st *viewState) settled() bool {
	return !st.doc.Streaming() && st.fade == nil && st.streamEffect == nil && !st.streamOverlayActive
}

// setLook 更新块外观；对稳态无信号挂载的 fixed 行，若顶距或透明度发生变化则替换为新行触发重建。
func (st *viewState) setLook(parent, row *blockRow, l blockLook) *blockRow {
	switch {
	case row.lookSig != nil:
		row.lookSig.Set(l)
	case row.fixed && l != row.look:
		row = st.renewRow(parent, row)
	}
	row.look = l
	return row
}

func (st *viewState) renewRow(parent, row *blockRow) *blockRow {
	n := newRow(row.key)
	n.i = row.i
	n.pass = row.pass
	if parent.kidMap == nil {
		parent.kidMap = map[blockKey]*blockRow{}
	}
	parent.kidMap[row.key] = n
	return n
}

type kidList struct {
	cur, out []*blockRow
	n        int
	changed  bool
}

func (st *viewState) kidsOf(r *blockRow) kidList { return kidList{cur: r.kidRows()} }

func (k *kidList) add(row *blockRow) {
	if !k.changed {
		if k.n < len(k.cur) && k.cur[k.n] == row {
			k.n++
			return
		}
		k.out = make([]*blockRow, k.n, len(k.cur)+1)
		copy(k.out, k.cur[:k.n])
		k.changed = true
	}
	k.out = append(k.out, row)
	k.n++
}

func (st *viewState) setKids(r *blockRow, kids *kidList) {
	for k, row := range r.kidMap {
		if row.pass != st.pass {
			delete(r.kidMap, k)
		}
	}
	publishKids(r, kids)
}

func publishKids(r *blockRow, kids *kidList) {
	switch {
	case kids.changed:
		if r.kids == nil {
			r.kids = ui.NewSignalFunc(kids.out, rowSliceEqual)
			return
		}
		kidsSignal(r).Set(kids.out)
	case kids.n < len(kids.cur):
		kidsSignal(r).Set(slices.Clone(kids.cur[:kids.n]))
	}
}
