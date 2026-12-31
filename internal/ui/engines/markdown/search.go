// search.go 提供 Markdown 视图内的文本查找匹配、行内/代码块 Span 高亮切分与响应式高亮订阅。
package markdown

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// SearchHighlight 描述单篇 Markdown 视图内的文本查找高亮配置与当前激活命中位置。
// Query 为空时关闭高亮；ActiveBlockIdx < 0 表示本视图内仅渲染普通命中高亮，不强调激活项。
type SearchHighlight struct {
	Query            string
	ActiveBlockIdx   int
	ActiveOccInBlock int
	MatchBg          Color
	ActiveBg         Color
	ActiveText       Color
	ScrollGen        uint64
}

// SearchMatch 描述在单篇 Markdown 文档内命中的块索引、块内 0-based 匹配序号与分块序号。
type SearchMatch struct {
	BlockIdx   int
	OccInBlock int
	ChunkIdx   int
}

// SearchOptions 描述 Markdown 文本查找时的可见文本展开选项，用于与视图渲染保持一致。
type SearchOptions struct {
	HardBreaks    bool
	FileLink      func(dest, label string) (FileLink, bool)
	InlineMath    bool
	SkipCodeBlock func(lang string) bool
}

type searchHighlightStyleKey struct {
	base       style.Attr
	bg         style.Color
	activeText style.Color
}

func searchHighlightVisualEqual(a, b SearchHighlight) bool {
	return a.Query == b.Query &&
		a.ActiveBlockIdx == b.ActiveBlockIdx &&
		a.ActiveOccInBlock == b.ActiveOccInBlock &&
		a.MatchBg == b.MatchBg &&
		a.ActiveBg == b.ActiveBg &&
		a.ActiveText == b.ActiveText
}

func searchHighlightEqual(a, b SearchHighlight) bool {
	return searchHighlightVisualEqual(a, b) && a.ScrollGen == b.ScrollGen
}

// FindMatches 在原始 Markdown 文本 src 中按指定渲染一致性选项与可见块顺序查找所有忽略大小写的非重叠命中。
// ext 为 0 时默认使用 parser.Default；未命中或 query 为空返回 nil。
func FindMatches(src string, ext parser.Extensions, query string, opts SearchOptions) []SearchMatch {
	qRunes := lowerRunes(query)
	if len(qRunes) == 0 || src == "" {
		return nil
	}
	if ext == 0 {
		ext = parser.Default
	}
	doc := parser.New(ext)
	doc.SetStreaming(false)
	doc.Set(src)
	if doc.Len() == 0 {
		return nil
	}
	var out []SearchMatch
	rootNext := doc.Block(0).Next
	for j := 1; j < rootNext; j = doc.Block(j).Next {
		b := doc.Block(j)
		if b.Kind == parser.FootnoteDefinition || b.Kind == parser.Frontmatter {
			continue
		}
		collectBlockSearchMatches(doc, j, -1, qRunes, opts, &out)
	}
	collectFootnoteSearchMatches(doc, -1, qRunes, opts, &out)
	return out
}

// FindMatches 复用已完成分块文档的既有语法树，按指定渲染一致性选项与分块顺序查找所有忽略大小写命中。
func (p *PreparedDocument) FindMatches(query string, opts SearchOptions) []SearchMatch {
	qRunes := lowerRunes(query)
	if p == nil || p.doc == nil || len(qRunes) == 0 {
		return nil
	}
	var out []SearchMatch
	for chunkIdx, ch := range p.chunks {
		for _, j := range ch.BlockIndices {
			collectBlockSearchMatches(p.doc, j, chunkIdx, qRunes, opts, &out)
		}
		if ch.IncludeFootnotes {
			collectFootnoteSearchMatches(p.doc, chunkIdx, qRunes, opts, &out)
		}
	}
	return out
}

func collectFootnoteSearchMatches(doc *parser.Document, chunkIdx int, qRunes []rune, opts SearchOptions, out *[]SearchMatch) {
	for i := 1; i < doc.Len(); i++ {
		b := doc.Block(i)
		if b.Kind != parser.FootnoteDefinition {
			continue
		}
		for child := i + 1; child < b.Next; child = doc.Block(child).Next {
			collectBlockSearchMatches(doc, child, chunkIdx, qRunes, opts, out)
		}
	}
}

func collectBlockSearchMatches(doc *parser.Document, j, chunkIdx int, qRunes []rune, opts SearchOptions, out *[]SearchMatch) {
	b := doc.Block(j)
	switch b.Kind {
	case parser.Paragraph:
		if doc.LineCount(j) == 0 {
			return
		}
		in := doc.Inlines(j)
		if imagesOnly(in) || (strings.IndexByte(doc.Source()[b.Start:b.End], '<') >= 0 && isEmptyHTMLAnchorPara(in)) {
			return
		}
		appendPlainMatches(j, chunkIdx, inlineVisiblePlainText(in, opts), qRunes, out)
	case parser.Heading, parser.TableCell:
		appendPlainMatches(j, chunkIdx, inlineVisiblePlainText(doc.Inlines(j), opts), qRunes, out)
	case parser.CodeBlock:
		if opts.SkipCodeBlock != nil && opts.SkipCodeBlock(b.Language()) {
			return
		}
		occ := 0
		for k := 0; k < doc.LineCount(j); k++ {
			line, _ := doc.Line(j, k)
			hits := findFoldByteRangesRunes(line, qRunes)
			for range hits {
				*out = append(*out, SearchMatch{BlockIdx: j, OccInBlock: occ, ChunkIdx: chunkIdx})
				occ++
			}
		}
	case parser.Quote, parser.List, parser.Item, parser.Table, parser.TableRow, parser.FootnoteDefinition:
		for child := j + 1; child < b.Next; child = doc.Block(child).Next {
			collectBlockSearchMatches(doc, child, chunkIdx, qRunes, opts, out)
		}
	}
}

func appendPlainMatches(blockIdx, chunkIdx int, text string, qRunes []rune, out *[]SearchMatch) {
	hits := findFoldByteRangesRunes(text, qRunes)
	for occ := range hits {
		*out = append(*out, SearchMatch{BlockIdx: blockIdx, OccInBlock: occ, ChunkIdx: chunkIdx})
	}
}

func inlineVisiblePlainText(in []parser.Inline, opts SearchOptions) string {
	var b strings.Builder
	var anchors int
	for k := 0; k < len(in); k = in[k].Next {
		writeInlineVisibleText(&b, in, k, &anchors, opts)
	}
	return b.String()
}

func writeInlineVisibleText(b *strings.Builder, in []parser.Inline, k int, anchors *int, opts SearchOptions) {
	n := &in[k]
	switch n.Kind {
	case parser.Text, parser.Code, parser.Mention, parser.Reference:
		b.WriteString(n.Text)
	case parser.Math:
		if opts.InlineMath {
			// 与 highlightPieceSpecs 中的 pieceObject 占位对齐：行内公式以 SVG 对象绘制，不参与文本命中且阻断跨公式拼接。
			b.WriteByte(0)
		} else {
			b.WriteString(n.Text)
		}
	case parser.SoftBreak:
		if opts.HardBreaks {
			b.WriteByte('\n')
		} else {
			b.WriteByte(' ')
		}
	case parser.LineBreak:
		b.WriteByte('\n')
	case parser.FootnoteRef:
		b.WriteString("[" + n.Text + "]")
	case parser.HTML:
		appendHeadingHTML(b, n.Text, anchors)
	case parser.Image:
		alt := parser.PlainText(in[k+1 : n.Next])
		if alt == "" {
			alt = "image"
		}
		b.WriteString("[" + alt + "]")
	case parser.Link:
		// 与 view_inline.go 保持一致：仅非 Inert 且非空 Label 的文件/会话签改写可见文本，退化态仍走原子节点。
		if opts.FileLink != nil && !n.Pending && n.Dest != "" {
			if file, ok := opts.FileLink(n.Dest, inlineLinkLabel(in, k)); ok && !file.Inert && file.Label != "" {
				b.WriteString(file.Label)
				b.WriteString(file.Line)
				return
			}
		}
		for child := k + 1; child < n.Next; child = in[child].Next {
			writeInlineVisibleText(b, in, child, anchors, opts)
		}
	case parser.Emphasis, parser.Strong, parser.Strikethrough:
		for child := k + 1; child < n.Next; child = in[child].Next {
			writeInlineVisibleText(b, in, child, anchors, opts)
		}
	}
}

func lowerRunes(s string) []rune {
	if s == "" {
		return nil
	}
	out := make([]rune, 0, len(s))
	for _, r := range s {
		out = append(out, unicode.ToLower(r))
	}
	return out
}

func findFoldByteRanges(text, query string) [][2]int {
	return findFoldByteRangesRunes(text, lowerRunes(query))
}

func findFoldByteRangesRunes(text string, qRunes []rune) [][2]int {
	if len(qRunes) == 0 || text == "" {
		return nil
	}
	tRunes := make([]rune, 0, len(text))
	byteStarts := make([]int, 0, len(text)+1)
	for off, r := range text {
		tRunes = append(tRunes, unicode.ToLower(r))
		byteStarts = append(byteStarts, off)
	}
	byteStarts = append(byteStarts, len(text))

	qLen := len(qRunes)
	if len(tRunes) < qLen {
		return nil
	}
	var hits [][2]int
	for i := 0; i <= len(tRunes)-qLen; {
		if tRunes[i] == qRunes[0] && slices.Equal(tRunes[i:i+qLen], qRunes) {
			hits = append(hits, [2]int{byteStarts[i], byteStarts[i+qLen]})
			i += qLen
			continue
		}
		i++
	}
	return hits
}

func (st *viewState) searchRev() uint64 {
	if st.searchTick == nil {
		return 0
	}
	return st.searchTick.Peek()
}

func (st *viewState) bindSearchUpdates() {
	if st.o == nil || st.o.Search == nil {
		return
	}
	if st.searchTick == nil {
		st.searchTick = ui.NewSignal[uint64](0)
	}
	initHL := ui.Untrack(st.o.Search)
	st.search = initHL
	if initHL.ScrollGen > 0 && initHL.ActiveBlockIdx >= 0 {
		target := initHL.ActiveBlockIdx
		st.c.Post(func() { st.scrollToBlockAligned(target, style.Center) })
	}
	first := true
	ui.WatchFunc(st.o.Search, func(next, _ SearchHighlight) {
		if first {
			first = false
			return
		}
		if searchHighlightEqual(next, st.search) {
			return
		}
		visualChanged := !searchHighlightVisualEqual(next, st.search)
		scrollChanged := next.ScrollGen != st.search.ScrollGen
		if next.Query != st.search.Query {
			clear(st.searchStyleCache)
		}
		st.search = next
		if visualChanged {
			st.searchTick.Set(st.searchTick.Peek() + 1)
			st.tick.Set(st.tick.Peek() + 1)
		}
		if scrollChanged && next.ScrollGen > 0 && next.ActiveBlockIdx >= 0 {
			target := next.ActiveBlockIdx
			st.c.Post(func() { st.scrollToBlockAligned(target, style.Center) })
		}
	}, searchHighlightEqual)
}

type pieceSpanSlice struct {
	specIdx int
	spanIdx int
	start   int
	end     int
}

func (st *viewState) highlightPieceSpecs(specs []pieceSpec, hl SearchHighlight, isActiveBlock bool) []pieceSpec {
	if hl.Query == "" || len(specs) == 0 {
		return specs
	}
	var joined strings.Builder
	var locs []pieceSpanSlice
	joinerStr := string(linkIconJoiner)
	for si := range specs {
		if specs[si].kind&pieceObject != 0 {
			joined.WriteByte(0)
			continue
		}
		for ti, sp := range specs[si].spans {
			if sp.Text == "" || sp.Text == joinerStr || sp.ObjectWidth > 0 {
				continue
			}
			st := joined.Len()
			joined.WriteString(sp.Text)
			locs = append(locs, pieceSpanSlice{specIdx: si, spanIdx: ti, start: st, end: joined.Len()})
		}
	}
	hits := findFoldByteRanges(joined.String(), hl.Query)
	if len(hits) == 0 {
		return specs
	}
	out := make([]pieceSpec, len(specs))
	copy(out, specs)
	locByKey := make(map[[2]int]pieceSpanSlice, len(locs))
	for _, loc := range locs {
		locByKey[[2]int{loc.specIdx, loc.spanIdx}] = loc
	}
	for si := range out {
		if out[si].kind&pieceObject != 0 || len(out[si].spans) == 0 {
			continue
		}
		rebuilt := make([]ui.Span, 0, len(out[si].spans))
		changed := false
		for ti, sp := range out[si].spans {
			loc, ok := locByKey[[2]int{si, ti}]
			if !ok {
				rebuilt = append(rebuilt, sp)
				continue
			}
			split, touched := st.splitSpanForHits(sp, loc.start, loc.end, hits, 0, hl, isActiveBlock)
			changed = changed || touched
			rebuilt = append(rebuilt, split...)
		}
		if changed {
			out[si].spans = rebuilt
		}
	}
	return out
}

func (st *viewState) splitSpanForHits(
	sp ui.Span,
	spanStart, spanEnd int,
	hits [][2]int,
	baseOcc int,
	hl SearchHighlight,
	isActiveBlock bool,
) ([]ui.Span, bool) {
	firstHit := -1
	for i, h := range hits {
		if h[1] > spanStart && h[0] < spanEnd {
			firstHit = i
			break
		}
	}
	if firstHit < 0 {
		return []ui.Span{sp}, false
	}
	out := make([]ui.Span, 0, 3)
	cur := spanStart
	for i := firstHit; i < len(hits); i++ {
		h := hits[i]
		if h[0] >= spanEnd {
			break
		}
		ovStart := max(cur, h[0])
		ovEnd := min(spanEnd, h[1])
		if ovStart > cur {
			seg := sp
			seg.Text = sp.Text[cur-spanStart : ovStart-spanStart]
			out = append(out, seg)
		}
		if ovEnd > ovStart {
			seg := sp
			seg.Text = sp.Text[ovStart-spanStart : ovEnd-spanStart]
			seg.Box = 0
			seg.Style = st.applySearchHighlightStyle(sp.Style, hl, isActiveBlock && baseOcc+i == hl.ActiveOccInBlock)
			out = append(out, seg)
		}
		cur = ovEnd
	}
	if cur < spanEnd {
		seg := sp
		seg.Text = sp.Text[cur-spanStart : spanEnd-spanStart]
		out = append(out, seg)
	}
	return out, true
}

func (st *viewState) applySearchHighlightStyle(base style.Attr, hl SearchHighlight, active bool) style.Attr {
	bg := hl.MatchBg
	if active && hl.ActiveBg.IsSet() {
		bg = hl.ActiveBg
	}
	var activeText style.Color
	if active && hl.ActiveText.IsSet() {
		activeText = hl.ActiveText
	}
	// 驻留相同 (base, bg, activeText) 的 style.Attr 指针，确保 Cmd+G 切步时未变化的命中 span 满足 sameSpan 零重建。
	key := searchHighlightStyleKey{base: base, bg: bg, activeText: activeText}
	if st != nil {
		if cached, ok := st.searchStyleCache[key]; ok {
			return cached
		}
	}
	out := style.Of(base, style.Background(bg), style.Radius(2))
	if activeText.IsSet() {
		out = style.Of(out, style.TextColor(activeText))
	}
	if st != nil {
		if len(st.searchStyleCache) >= 256 {
			clear(st.searchStyleCache)
		}
		if st.searchStyleCache == nil {
			st.searchStyleCache = make(map[searchHighlightStyleKey]style.Attr, 16)
		}
		st.searchStyleCache[key] = out
	}
	return out
}

func (st *viewState) highlightCodeLineSpans(spans []ui.Span, line string, baseOcc int, hl SearchHighlight, isActiveBlock bool) ([]ui.Span, int) {
	if hl.Query == "" || line == "" || len(spans) == 0 {
		return spans, baseOcc
	}
	hits := findFoldByteRanges(line, hl.Query)
	if len(hits) == 0 {
		return spans, baseOcc
	}
	out := make([]ui.Span, 0, len(spans)+len(hits)*2)
	off := 0
	for _, sp := range spans {
		end := off + len(sp.Text)
		if end > len(line) {
			out = append(out, sp)
			off = end
			continue
		}
		split, _ := st.splitSpanForHits(sp, off, end, hits, baseOcc, hl, isActiveBlock)
		out = append(out, split...)
		off = end
	}
	return out, baseOcc + len(hits)
}

func codeLinesHaveMatch(lines []string, query string) bool {
	qRunes := lowerRunes(query)
	if len(qRunes) == 0 {
		return false
	}
	for _, line := range lines {
		if len(findFoldByteRangesRunes(line, qRunes)) > 0 {
			return true
		}
	}
	return false
}

func countCodeMatchesBeforeLine(lines []string, before int, qRunes []rune) int {
	if len(qRunes) == 0 || before <= 0 {
		return 0
	}
	total := 0
	limit := min(before, len(lines))
	for i := 0; i < limit; i++ {
		total += len(findFoldByteRangesRunes(lines[i], qRunes))
	}
	return total
}

// utf8SafeSplitCheck 仅用于辅助说明：所有命中切分均按 rune 起始字节表生成，保证合法 UTF-8 切片边界。
var _ = utf8.RuneStart
