// view_inline_match.go 负责段落行内片段的跨编辑链接保焦匹配、位置计算与单纯文本快路径判定。
package markdown

import (
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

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
