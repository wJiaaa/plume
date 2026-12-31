// view_inline_match.go 负责段落行内片段的跨编辑链接保焦匹配、链接视觉快照比对、解析器新鲜度判定与单纯文本快路径。
package markdown

import (
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type linkVisualSnap struct {
	pieceIdx        int
	hasIcon         bool
	iconW           float32
	iconH           float32
	iconD           float32
	iconSize        float32
	hasFile         bool
	inert           bool
	suppressTooltip bool
	label           string
	line            string
	tooltip         string
	choicePaths     []string
	actionCount     int
}

func inlineLinkLabel(inlines []parser.Inline, linkIdx int) string {
	in := inlines[linkIdx]
	first := linkIdx
	if in.Kind == parser.Link || in.Kind == parser.Image {
		first++
	}
	if in.Next == first+1 {
		return inlines[first].Text
	}
	return parser.PlainText(inlines[first:in.Next])
}

func pieceLinkIconMetrics(pc *piece, defaultSize float32) (hasIcon bool, w, h, d, size float32) {
	if len(pc.Spans) >= 2 && pc.Spans[0].ObjectWidth > 0 && pc.Spans[0].Text == "\uFFFC" && pc.Spans[1].Text == string(linkIconJoiner) {
		size = style.Resolve(pc.Spans[0].Style).FontSize()
		if size <= 0 {
			size = defaultSize
		}
		return true, pc.Spans[0].ObjectWidth, pc.Spans[0].ObjectHeight, pc.Spans[0].ObjectDescent, size
	}
	size = defaultSize
	for i := range pc.Spans {
		if pc.Spans[i].ObjectWidth == 0 {
			if fs := style.Resolve(pc.Spans[i].Style).FontSize(); fs > 0 {
				size = fs
				break
			}
		}
	}
	return false, 0, 0, 0, size
}

func makeLinkVisualSnap(pieceIdx int, pc *piece, defaultSize float32, file *FileLink) linkVisualSnap {
	hasIcon, w, h, d, size := pieceLinkIconMetrics(pc, defaultSize)
	snap := linkVisualSnap{
		pieceIdx: pieceIdx,
		hasIcon:  hasIcon,
		iconW:    w,
		iconH:    h,
		iconD:    d,
		iconSize: size,
	}
	if file != nil {
		snap.hasFile = true
		snap.inert = file.Inert
		snap.suppressTooltip = file.SuppressTooltip
		snap.label = file.Label
		snap.line = file.Line
		snap.tooltip = file.Tooltip
		snap.actionCount = len(file.Actions)
		if len(file.Choices) > 0 {
			snap.choicePaths = make([]string, len(file.Choices))
			for i, ch := range file.Choices {
				snap.choicePaths[i] = ch.Path
			}
		}
	}
	return snap
}

func sameChoicePaths(choices []FileLinkChoice, paths []string) bool {
	if len(choices) != len(paths) {
		return false
	}
	for i, ch := range choices {
		if ch.Path != paths[i] {
			return false
		}
	}
	return true
}

func (st *viewState) paraResolversFresh(r *blockRow, j int, resolveFresh bool) bool {
	if st.curResolveTracked && r.resolveScope != st.curResolveScope {
		return false
	}
	if (!resolveFresh || st.o.LinkColor != nil) && !st.sameResolved(j, r) {
		return false
	}
	needVisual := (r.para.QueriedLinkIcon || len(r.linkSnaps) > 0) && (r.linkIconRev != st.curLinkIconRev || !resolveFresh)
	if needVisual && !st.sameLinkVisuals(j, r) {
		return false
	}
	// 全局索引或会话列表修订号递增但本段链接解析与视觉结果未变，原地推进版本避免重排与销毁选区。
	r.resolveRev = st.curResolveRev
	r.resolveScope = st.curResolveScope
	r.linkIconRev = st.curLinkIconRev
	return true
}

func (st *viewState) captureLinkSnap(in parser.Inline, pc *piece, pieceIdx int, file *FileLink, recordSnap bool) (linkVisualSnap, bool) {
	if !recordSnap || in.Kind == parser.Image || in.Pending || in.Dest == "" {
		return linkVisualSnap{}, false
	}
	if st.o.LinkIcon == nil && st.o.FileLink == nil {
		return linkVisualSnap{}, false
	}
	return makeLinkVisualSnap(pieceIdx, pc, st.th.FontSize, file), true
}

func sameFileLinkSnap(fl FileLink, snap *linkVisualSnap) bool {
	return fl.Inert == snap.inert &&
		fl.SuppressTooltip == snap.suppressTooltip &&
		fl.Label == snap.label &&
		fl.Line == snap.line &&
		fl.Tooltip == snap.tooltip &&
		len(fl.Actions) == snap.actionCount &&
		sameChoicePaths(fl.Choices, snap.choicePaths)
}

func (st *viewState) sameLinkIconSnap(dest string, snap *linkVisualSnap) bool {
	if st.o.LinkIcon == nil {
		return true
	}
	obj, ok := st.o.LinkIcon(dest, snap.iconSize)
	nowHasIcon := ok && obj.Width > 0
	if nowHasIcon != snap.hasIcon {
		return false
	}
	if !nowHasIcon {
		return true
	}
	return obj.Width == snap.iconW && max(obj.Height, 0) == snap.iconH && max(obj.Depth, 0) == snap.iconD
}

func (st *viewState) sameLinkVisualSnap(inlines []parser.Inline, r *blockRow, snap *linkVisualSnap) bool {
	if snap.pieceIdx < 0 || snap.pieceIdx >= len(r.para.Pieces) {
		return false
	}
	pc := &r.para.Pieces[snap.pieceIdx]
	if pc.Link < 0 || pc.Link >= len(inlines) {
		return false
	}
	dest := inlines[pc.Link].Dest
	if pc.Dest != "" {
		dest = pc.Dest
	}
	if !st.sameLinkIconSnap(dest, snap) {
		return false
	}
	if st.o.FileLink == nil {
		return true
	}
	fl, ok := st.o.FileLink(dest, inlineLinkLabel(inlines, pc.Link))
	if ok != snap.hasFile {
		return false
	}
	return !ok || sameFileLinkSnap(fl, snap)
}

func (st *viewState) sameLinkVisuals(i int, r *blockRow) bool {
	if (!r.para.QueriedLinkIcon && st.o.FileLink == nil) || len(r.linkSnaps) == 0 {
		return true
	}
	inlines := st.doc.Inlines(i)
	for k := range r.linkSnaps {
		if !st.sameLinkVisualSnap(inlines, r, &r.linkSnaps[k]) {
			return false
		}
	}
	return true
}

func pieceRowKey(row *pieceRow) *pieceRow { return row }

// plainPiece 在段落仅含单个普通纯文本片段时返回该片段，否则返回 nil：
// 单纯文本段落可绕过 ui.For 的键表与行分组开销，含链接、内联对象或多片段的段落则经 ui.For 保活节点焦点。
func plainPiece(pieces []*pieceRow) *pieceRow {
	if len(pieces) == 1 && pieces[0].kind == 0 {
		return pieces[0]
	}
	return nil
}

// assignPieceSpecPositions 为当前段落的全部 pieceSpec 计算起止 rune 位置（at 为距段首，tail 为距段尾），
// 供 matchPieces 在段落前后增删文本时按位置优先找回同一链接节点。
func assignPieceSpecPositions(specs []pieceSpec) {
	total := 0
	for i := range specs {
		total += pieceSpecRuneCount(specs[i])
	}
	at := 0
	for i := range specs {
		specs[i].at = at
		specs[i].tail = total - at
		at += pieceSpecRuneCount(specs[i])
	}
}

func pieceSpecRuneCount(sp pieceSpec) int {
	if sp.kind&pieceObject != 0 {
		return 1
	}
	n := 0
	for i := range sp.spans {
		n += utf8.RuneCountInString(sp.spans[i].Text)
	}
	return n
}

// matchPieces 按链接优先策略将 cur 中可复用的 pieceRow 填入 rows，
// 保证流式追加或段落编辑时已聚焦链接保活原节点，且已删除链接的行不会被不同目标的新链接顶替串焦。
func matchPieces(rows, cur []*pieceRow, specs []pieceSpec, fixed bool) {
	var usedBuf [16]bool
	used := usedBuf[:0]
	if len(cur) <= len(usedBuf) {
		used = usedBuf[:len(cur)]
	} else {
		used = make([]bool, len(cur))
	}

	if hasLinkSpec(specs) && hasLinkRow(cur) {
		matchLinkPieces(rows, cur, specs, used)
	}
	fillRemainingPieces(rows, cur, specs, used, fixed)
}

func hasLinkSpec(specs []pieceSpec) bool {
	for i := range specs {
		if specs[i].kind&pieceLink != 0 {
			return true
		}
	}
	return false
}

func hasLinkRow(cur []*pieceRow) bool {
	for _, old := range cur {
		if old.kind&pieceLink != 0 {
			return true
		}
	}
	return false
}

// matchLinkPieces 按匹配强度分 4 轮配对链接：段首位置+同文案 -> 段尾位置+同文案 -> 顺序同文案 -> 同目标改文案（仅非 fixed）。
func matchLinkPieces(rows, cur []*pieceRow, specs []pieceSpec, used []bool) {
	for pass := range 4 {
		for k := range specs {
			sp := specs[k]
			if sp.kind&pieceLink == 0 || rows[k] != nil {
				continue
			}
			if idx := findMatchingLinkRow(cur, used, sp, pass); idx >= 0 {
				rows[k] = cur[idx]
				used[idx] = true
			}
		}
	}
}

func findMatchingLinkRow(cur []*pieceRow, used []bool, sp pieceSpec, pass int) int {
	for i, old := range cur {
		if used[i] || !canReusePiece(old, sp) {
			continue
		}
		if pass < 3 && !samePieceContent(old, sp) {
			continue
		}
		if pass == 0 && old.at != sp.at {
			continue
		}
		if pass == 1 && old.tail != sp.tail {
			continue
		}
		return i
	}
	return -1
}

func fillRemainingPieces(rows, cur []*pieceRow, specs []pieceSpec, used []bool, fixed bool) {
	for k := range specs {
		if rows[k] != nil {
			continue
		}
		sp := specs[k]
		if sp.kind&pieceLink == 0 && k < len(cur) && !used[k] && canReusePiece(cur[k], sp) {
			rows[k] = cur[k]
			used[k] = true
			continue
		}
		rows[k] = newPieceRow(sp.kind, fixed)
	}
}

func canReusePiece(row *pieceRow, sp pieceSpec) bool {
	if row.kind != sp.kind {
		return false
	}
	if sp.kind&pieceLink != 0 && !sameLinkTarget(row.link, sp.link) {
		return false
	}
	return !row.fixed || row.shows(sp)
}

func sameLinkTarget(a, b paraLink) bool {
	return a.dest == b.dest && a.note == b.note && a.isImage == b.isImage
}

func samePieceContent(row *pieceRow, sp pieceSpec) bool {
	if sp.kind&pieceObject != 0 {
		return true
	}
	return sameSpansText(row.cur, sp.spans)
}

func sameSpansText(a, b []ui.Span) bool {
	i, ai, j, bj := 0, 0, 0, 0
	for {
		for i < len(a) && ai == len(a[i].Text) {
			i++
			ai = 0
		}
		for j < len(b) && bj == len(b[j].Text) {
			j++
			bj = 0
		}
		if i == len(a) || j == len(b) {
			return i == len(a) && j == len(b)
		}
		n := min(len(a[i].Text)-ai, len(b[j].Text)-bj)
		if a[i].Text[ai:ai+n] != b[j].Text[bj:bj+n] {
			return false
		}
		ai += n
		bj += n
	}
}
