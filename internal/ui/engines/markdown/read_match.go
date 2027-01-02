// read_match.go 提供朗读高亮在 Markdown 语法树内的句子/焦点词规范化定位与非正文特殊块索引查找。
package markdown

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func clampAnimDT(dt float64) float64 {
	if dt < 0 {
		return 0
	}
	if dt > 0.12 {
		return 0.12
	}
	return dt
}

func clampUnitFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func scaleColorAlpha(c style.Color, factor float32) style.Color {
	if c.A == 0 || factor <= 0 {
		return c.Alpha(0)
	}
	a := min(float32(1), (float32(c.A)/255.0)*factor)
	return style.RGB(c.R, c.G, c.B).Alpha(a)
}

func rectPointDistance(r ui.Rect, pt ui.Point) float64 {
	dx := float64(0)
	if pt.X < r.X {
		dx = float64(r.X - pt.X)
	} else if pt.X > r.X+r.W {
		dx = float64(pt.X - (r.X + r.W))
	}
	dy := float64(0)
	if pt.Y < r.Y {
		dy = float64(r.Y - pt.Y)
	} else if pt.Y > r.Y+r.H {
		dy = float64(pt.Y - (r.Y + r.H))
	}
	// 只要光标纵向落在某行文字带内（dy==0），哪怕停在短标题/短列表项右侧空白处也应优先吸中该行，
	// 避免竖直上下拖动时被上下方更宽的长段落抢走；同一行内多句仍按水平距离 dx 精确分辨。
	if dy == 0 {
		return dx * 0.015
	}
	return 16.0 + math.Hypot(dx*0.12, dy)
}

func highlightMatchesSamePos(a, b ReadHighlight) bool {
	if !a.Active || !b.Active {
		return false
	}
	if a.MessageSeq > 0 && b.MessageSeq > 0 && a.MessageSeq != b.MessageSeq {
		return false
	}
	if a.BlockKind != "" || b.BlockKind != "" {
		return a.BlockKind == b.BlockKind && a.BlockIndex == b.BlockIndex
	}
	return a.Sentence == b.Sentence && a.SentenceOccurrence == b.SentenceOccurrence
}

func (st *viewState) resolveReadTarget(hl ReadHighlight) resolvedReadTarget {
	if hl.BlockKind != "" {
		if idx := st.findNthSpecialBlock(hl.BlockKind, hl.BlockIndex); idx >= 0 {
			return resolvedReadTarget{
				active:      true,
				blockIdx:    idx,
				isBlockOnly: true,
				summary:     true,
				badge:       hl.BlockBadge,
			}
		}
	}
	if strings.TrimSpace(hl.Sentence) == "" {
		return resolvedReadTarget{blockIdx: -1}
	}
	searchOpts := st.readSearchOptions()
	if idx, sStart, sEnd, ok := st.findSentenceInDoc(hl.Sentence, hl.SentenceOccurrence, searchOpts); ok {
		res := resolvedReadTarget{
			active:    true,
			blockIdx:  idx,
			summary:   hl.Summary,
			badge:     hl.BlockBadge,
			sentStart: sStart,
			sentEnd:   sEnd,
		}
		if strings.TrimSpace(hl.Focus) != "" {
			vis := st.visibleBlockText(idx, searchOpts)
			if fStart, fEnd, fok := findSubRuneRange(vis, sStart, sEnd, hl.Focus, hl.FocusOccurrence); fok {
				res.hasFocus = true
				res.focusStart = fStart
				res.focusEnd = fEnd
			}
		}
		return res
	}
	return resolvedReadTarget{blockIdx: -1}
}

func (st *viewState) readSearchOptions() SearchOptions {
	var opts SearchOptions
	if st.o != nil {
		opts.HardBreaks = st.o.HardBreaks
		opts.FileLink = st.o.FileLink
		opts.InlineMath = st.o.InlineMath != nil
	}
	return opts
}

// flattenRenderedRowSpans 从已同步的 r.pieces 组装与屏幕 ui.RichText 逐字符逐像素 1:1 一致的最终 spans
// （包含 FileLink 折叠短文件名、前置文件图标、行内公式与内联对象真实占位尺寸）。
func flattenRenderedRowSpans(r *blockRow, dst []ui.Span) []ui.Span {
	if r == nil {
		return dst[:0]
	}
	if r.pieces != nil {
		rows := r.pieces.Peek()
		if len(rows) > 0 {
			out := dst[:0]
			for _, pr := range rows {
				if pr == nil {
					continue
				}
				if pr.kind&pieceObject != 0 {
					out = append(out, ui.Span{
						Text:          "\uFFFC",
						ObjectWidth:   pr.sz[0],
						ObjectHeight:  pr.sz[1],
						ObjectDescent: pr.sz[2],
					})
					continue
				}
				out = append(out, pr.cur...)
			}
			return out
		}
	}
	return flattenParaSpans(&r.para, dst)
}

func renderedRowText(r *blockRow) string {
	spans := flattenRenderedRowSpans(r, nil)
	if len(spans) == 0 {
		return ""
	}
	n := 0
	for i := range spans {
		n += len(spans[i].Text)
	}
	var b strings.Builder
	b.Grow(n)
	for i := range spans {
		b.WriteString(spans[i].Text)
	}
	return b.String()
}

func (st *viewState) visibleBlockText(j int, opts SearchOptions) string {
	if st.doc == nil || j <= 0 || j >= st.doc.Len() {
		return ""
	}
	b := st.doc.Block(j)
	switch b.Kind {
	case parser.Paragraph, parser.Heading, parser.TableCell:
		if r := st.findBlockRow(j); r != nil {
			if txt := renderedRowText(r); txt != "" {
				return txt
			}
		}
		return inlineVisiblePlainText(st.doc.Inlines(j), opts)
	default:
		return ""
	}
}

func (st *viewState) findBlockRow(j int) *blockRow {
	if r := st.rowOfBlock(st.root, j); r != nil {
		return r
	}
	return st.rowOfBlock(st.footnotes, j)
}

func classifySpecialCodeBlock(lang, raw string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "mermaid", "flowchart", "graphviz", "dot", "plantuml",
		"echarts", "chart", "chartjs", "vega", "vega-lite",
		"svg", "d2", "plot", "plotly":
		return "chart"
	case "choices":
		return "card"
	case "ui":
		if looksLikeChartUIBlock(raw) {
			return "chart"
		}
		return "card"
	default:
		return "code"
	}
}

func looksLikeChartUIBlock(raw string) bool {
	low := strings.ToLower(raw)
	for _, kw := range []string{
		"chart", "figure", "bar", "line", "pie", "area",
		"scatter", "radar", "heatmap", "histogram", "sparkline",
		"series", "xychart", "plot", "graph", "diagram",
	} {
		if containsWordToken(low, kw) {
			return true
		}
	}
	return false
}

func containsWordToken(haystack, word string) bool {
	start := 0
	for start < len(haystack) {
		idx := strings.Index(haystack[start:], word)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(word)
		leftOK := pos == 0 || !isASCIIWordByte(haystack[pos-1])
		rightOK := end == len(haystack) || !isASCIIWordByte(haystack[end])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
	return false
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isDetailsHTMLBlock(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(low, "<details")
}

func (st *viewState) matchSpecialBlock(kind string, j int, b *parser.Block) bool {
	switch kind {
	case "table":
		return b.Kind == parser.Table
	case "code":
		return b.Kind == parser.CodeBlock && classifySpecialCodeBlock(b.Language(), st.doc.Lines(j)) == "code"
	case "chart":
		return b.Kind == parser.CodeBlock && classifySpecialCodeBlock(b.Language(), st.doc.Lines(j)) == "chart"
	case "card":
		if b.Kind == parser.CodeBlock {
			return classifySpecialCodeBlock(b.Language(), st.doc.Lines(j)) == "card"
		}
		return b.Kind == parser.HTMLBlock && isDetailsHTMLBlock(st.doc.Lines(j))
	case "image":
		return b.Kind == parser.Paragraph && st.doc.LineCount(j) > 0 && imagesOnly(st.doc.Inlines(j))
	case "math":
		return b.Kind == parser.MathBlock
	default:
		return false
	}
}

func (st *viewState) findNthSpecialBlock(kind string, wantIdx int) int {
	if st.doc == nil || st.doc.Len() == 0 || wantIdx < 0 {
		return -1
	}
	seen := 0
	var walk func(from, to int) int
	walk = func(from, to int) int {
		for j := from; j < to; j = st.doc.Block(j).Next {
			b := st.doc.Block(j)
			if st.matchSpecialBlock(kind, j, b) {
				if seen == wantIdx {
					return j
				}
				seen++
				continue
			}
			if b.Kind == parser.Quote || b.Kind == parser.List || b.Kind == parser.Item {
				if found := walk(j+1, b.Next); found >= 0 {
					return found
				}
			}
		}
		return -1
	}
	return walk(1, st.doc.Block(0).Next)
}

func (st *viewState) findSentenceInDoc(sentence string, wantOcc int, opts SearchOptions) (blockIdx, startRune, endRune int, ok bool) {
	if st.doc == nil || st.doc.Len() == 0 || strings.TrimSpace(sentence) == "" {
		return -1, 0, 0, false
	}
	if wantOcc < 0 {
		wantOcc = 0
	}
	for _, loose := range []bool{false, true} {
		if bj, bs, be, bok := st.findSentencePass(sentence, wantOcc, opts, loose); bok {
			return bj, bs, be, true
		}
	}
	if collapsed := collapseFilePathsForMatch(sentence); collapsed != sentence {
		for _, loose := range []bool{false, true} {
			if bj, bs, be, bok := st.findSentencePass(collapsed, wantOcc, opts, loose); bok {
				return bj, bs, be, true
			}
		}
	}
	return -1, 0, 0, false
}

func (st *viewState) findSentencePass(sentence string, wantOcc int, opts SearchOptions, loose bool) (int, int, int, bool) {
	seen := 0
	var firstHit [3]int
	hasFirst := false
	checkText := func(j int, vis string) (int, int, int, bool) {
		for _, hit := range findNormalizedRuneRanges(vis, sentence, loose) {
			sStart := expandLeadingInlineIcon(vis, hit[0])
			if !hasFirst {
				firstHit = [3]int{j, sStart, hit[1]}
				hasFirst = true
			}
			if seen == wantOcc {
				return j, sStart, hit[1], true
			}
			seen++
		}
		return -1, 0, 0, false
	}
	var walk func(from, to int) (int, int, int, bool)
	walk = func(from, to int) (int, int, int, bool) {
		for j := from; j < to; j = st.doc.Block(j).Next {
			b := st.doc.Block(j)
			switch b.Kind {
			case parser.FootnoteDefinition, parser.Frontmatter:
				continue
			case parser.Paragraph:
				if st.doc.LineCount(j) == 0 || imagesOnly(st.doc.Inlines(j)) {
					continue
				}
				if bj, bs, be, bok := checkText(j, st.visibleBlockText(j, opts)); bok {
					return bj, bs, be, true
				}
			case parser.Heading, parser.TableCell:
				if bj, bs, be, bok := checkText(j, st.visibleBlockText(j, opts)); bok {
					return bj, bs, be, true
				}
			case parser.Quote, parser.List, parser.Item, parser.Table, parser.TableRow:
				if bj, bs, be, bok := walk(j+1, b.Next); bok {
					return bj, bs, be, true
				}
			}
		}
		return -1, 0, 0, false
	}
	if bj, bs, be, bok := walk(1, st.doc.Block(0).Next); bok {
		return bj, bs, be, true
	}
	if hasFirst {
		return firstHit[0], firstHit[1], firstHit[2], true
	}
	return -1, 0, 0, false
}

func normalizeWithRuneMap(text string, loose bool) ([]rune, []int) {
	norm := make([]rune, 0, len(text))
	rMap := make([]int, 0, len(text))
	runeIdx := 0
	prevSpace := false
	for _, r := range text {
		if r == 0 || r == linkIconJoiner || r == '\uFFFC' {
			runeIdx++
			continue
		}
		if unicode.IsSpace(r) {
			if !loose && len(norm) > 0 && !prevSpace {
				norm = append(norm, ' ')
				rMap = append(rMap, runeIdx)
				prevSpace = true
			}
			runeIdx++
			continue
		}
		if loose && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			runeIdx++
			continue
		}
		prevSpace = false
		norm = append(norm, unicode.ToLower(r))
		rMap = append(rMap, runeIdx)
		runeIdx++
	}
	for len(norm) > 0 && norm[len(norm)-1] == ' ' {
		norm = norm[:len(norm)-1]
		rMap = rMap[:len(rMap)-1]
	}
	return norm, rMap
}

// expandLeadingInlineIcon 在命中起点紧邻文件签前置图标（\uFFFC\u2060）时向左并入图标占位，避免高光劈开图标与文件名。
func expandLeadingInlineIcon(fullText string, start int) int {
	if start <= 0 {
		return start
	}
	runes := []rune(fullText)
	if start > len(runes) {
		return start
	}
	if start >= 2 && runes[start-1] == linkIconJoiner && runes[start-2] == '\uFFFC' {
		return start - 2
	}
	if runes[start-1] == '\uFFFC' {
		return start - 1
	}
	return start
}

// collapseFilePathsForMatch 将路径片段（如 a/b/MatchList.vue）折叠为末段短文件名以兼容文件签展示。
func collapseFilePathsForMatch(s string) string {
	if !strings.Contains(s, "/") {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); {
		if !isPathTokenByte(s[i]) {
			out.WriteByte(s[i])
			i++
			continue
		}
		j := i + 1
		for j < len(s) && isPathTokenByte(s[j]) {
			j++
		}
		tok := s[i:j]
		if base, ok := shortFileBasename(tok); ok {
			out.WriteString(base)
		} else {
			out.WriteString(tok)
		}
		i = j
	}
	return out.String()
}

func isPathTokenByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
		b == '/' || b == '.' || b == '_' || b == '-' || b == ':'
}

func shortFileBasename(tok string) (string, bool) {
	if strings.Contains(tok, "://") || !strings.Contains(tok, "/") {
		return "", false
	}
	slash := strings.LastIndexByte(tok, '/')
	if slash < 0 || slash+1 >= len(tok) {
		return "", false
	}
	base := tok[slash+1:]
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot+1 >= len(base) {
		return "", false
	}
	return base, true
}

func findNormalizedRuneRanges(text, needle string, loose bool) [][2]int {
	qNorm, _ := normalizeWithRuneMap(needle, loose)
	if len(qNorm) == 0 {
		return nil
	}
	tNorm, tMap := normalizeWithRuneMap(text, loose)
	if len(tNorm) < len(qNorm) {
		return nil
	}
	var out [][2]int
	qLen := len(qNorm)
	for i := 0; i <= len(tNorm)-qLen; {
		if tNorm[i] == qNorm[0] && equalRunes(tNorm[i:i+qLen], qNorm) {
			out = append(out, [2]int{tMap[i], tMap[i+qLen-1] + 1})
			i += qLen
			continue
		}
		i++
	}
	return out
}

func findSubRuneRange(fullText string, sentStart, sentEnd int, focus string, wantOcc int) (int, int, bool) {
	runes := []rune(fullText)
	if sentStart < 0 {
		sentStart = 0
	}
	if sentEnd > len(runes) {
		sentEnd = len(runes)
	}
	if sentStart >= sentEnd {
		return 0, 0, false
	}
	sub := string(runes[sentStart:sentEnd])
	if wantOcc < 0 {
		wantOcc = 0
	}
	candidates := []string{focus}
	if collapsed := collapseFilePathsForMatch(focus); collapsed != focus {
		candidates = append(candidates, collapsed)
	}
	for _, cand := range candidates {
		for _, loose := range []bool{false, true} {
			hits := findNormalizedRuneRanges(sub, cand, loose)
			if len(hits) == 0 {
				continue
			}
			idx := wantOcc
			if idx >= len(hits) {
				idx = len(hits) - 1
			}
			start := expandLeadingInlineIcon(fullText, sentStart+hits[idx][0])
			return start, sentStart + hits[idx][1], true
		}
	}
	return 0, 0, false
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (st *viewState) resolveAnchorTarget(a ReadAnchor, searchOpts SearchOptions) resolvedReadTarget {
	if a.BlockKind != "" {
		if idx := st.findNthSpecialBlock(a.BlockKind, a.BlockIndex); idx >= 0 {
			return resolvedReadTarget{active: true, blockIdx: idx, isBlockOnly: true, summary: true, badge: a.Badge}
		}
		return resolvedReadTarget{blockIdx: -1}
	}
	if strings.TrimSpace(a.Sentence) == "" {
		return resolvedReadTarget{blockIdx: -1}
	}
	if idx, sStart, sEnd, ok := st.findSentenceInDoc(a.Sentence, a.Occurrence, searchOpts); ok {
		return resolvedReadTarget{active: true, blockIdx: idx, sentStart: sStart, sentEnd: sEnd}
	}
	return resolvedReadTarget{blockIdx: -1}
}

func mergeSameLineRects(src []ui.Rect) []ui.Rect {
	if len(src) <= 1 {
		return src
	}
	out := make([]ui.Rect, 0, len(src))
	for _, r := range src {
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		if len(out) > 0 {
			last := &out[len(out)-1]
			tol := max(last.H, r.H) * 0.55
			if math.Abs(float64(r.Y-last.Y)) <= float64(tol) {
				minX := min(last.X, r.X)
				minY := min(last.Y, r.Y)
				maxX := max(last.X+last.W, r.X+r.W)
				maxY := max(last.Y+last.H, r.Y+r.H)
				*last = ui.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

func (st *viewState) anchorLocalRects(r *blockRow, tgt resolvedReadTarget) []ui.Rect {
	if !r.textEl.Valid() {
		return nil
	}
	tb := r.textEl.Bounds()
	if tb.W <= 0 || tb.H <= 0 {
		return nil
	}
	lay := st.layoutForReadPara(r, nil, tb.W)
	if lay == nil {
		return nil
	}
	sels := lay.Selection(tgt.sentStart, tgt.sentEnd)
	if len(sels) == 0 {
		return nil
	}
	rects := make([]ui.Rect, 0, len(sels))
	for _, sr := range sels {
		rects = append(rects, ui.Rect{X: sr.X, Y: sr.Y, W: sr.W, H: sr.H})
	}
	return mergeSameLineRects(rects)
}

var _ = utf8.RuneStart
