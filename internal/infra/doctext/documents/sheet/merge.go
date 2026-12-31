// merge.go 把四种表格文件里的合并单元格统一套用到预览网格，支持跨列、跨行和跨行又跨列。
package sheet

import (
	"context"
	"fmt"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	maxMergeRanges = 4096
	// maxMergeScanCells 限制核对合并区域时总共看多少格，防止恶意文件用几千个互相重叠的大区域拖住解析。
	maxMergeScanCells = 4 * ooxml.MaxRows * ooxml.MaxCols
)

// mergeRange 是原表里的一个合并区域：列从 0 数，行从 1 数，两端都包含。
type mergeRange struct {
	startCol, startRow int
	endCol, endRow     int
}

// newMergeRange 校验区域；只有一格的不算合并。
func newMergeRange(startCol, startRow, endCol, endRow int) (mergeRange, bool) {
	valid := startCol >= 0 && endCol >= startCol && startRow > 0 && endRow >= startRow
	if !valid || (startCol == endCol && startRow == endRow) {
		return mergeRange{}, false
	}
	return mergeRange{startCol: startCol, startRow: startRow, endCol: endCol, endRow: endRow}, true
}

func (m mergeRange) ref() string {
	return fmt.Sprintf("%s%d:%s%d", ooxml.ColumnLabel(m.startCol), m.startRow, ooxml.ColumnLabel(m.endCol), m.endRow)
}

func parseXLSXMergeRef(ref string) (mergeRange, bool) {
	from, to, ok := strings.Cut(strings.TrimSpace(ref), ":")
	if !ok {
		return mergeRange{}, false
	}
	startCol, startRow, okFrom := ooxml.ParseCellRef(from)
	endCol, endRow, okTo := ooxml.ParseCellRef(to)
	if !okFrom || !okTo {
		return mergeRange{}, false
	}
	return newMergeRange(startCol, startRow, endCol, endRow)
}

// applyMergeRanges 按行号把合并区域标到网格上。没有列出来的空行不占位置，所以跨行数按实际显示的行计。
func applyMergeRanges(ctx context.Context, tbl ooxml.GridTable, merges []mergeRange) error {
	if len(tbl.Rows) == 0 || len(merges) == 0 {
		return nil
	}
	rowIdxByNum := make(map[int]int, len(tbl.RowNumbers))
	for i, num := range tbl.RowNumbers {
		rowIdxByNum[num] = i
	}
	budget := maxMergeScanCells
	for _, m := range merges {
		if err := ooxml.CheckCtx(ctx); err != nil {
			return err
		}
		if budget <= 0 {
			return nil
		}
		if first, ok := rowIdxByNum[m.startRow]; ok {
			budget -= applyMergeRange(tbl, first, m)
		}
	}
	return nil
}

// applyMergeRange 标记一个区域并返回看过的格数。被盖住的格子里有字时不合并，免得把内容藏起来。
func applyMergeRange(tbl ooxml.GridTable, first int, m mergeRange) int {
	if m.startCol >= len(tbl.Rows[first]) {
		return 0
	}
	last := first
	for last+1 < len(tbl.Rows) && tbl.RowNumbers[last+1] <= m.endRow {
		last++
	}
	endCol := min(m.endCol, len(tbl.Rows[first])-1)
	anchor := &tbl.Rows[first][m.startCol]
	if anchor.MergeCovered || anchor.MergeCols > 1 || anchor.MergeRows > 1 {
		return 1 // 和前面的区域重叠，只认先写的那个
	}
	anchor.MergeRange = m.ref()

	scanned := 0
	for r := first; r <= last; r++ {
		for c := m.startCol; c <= endCol; c++ {
			scanned++
			cell := &tbl.Rows[r][c]
			if cell != anchor && (cell.Text != "" || cell.MergeCovered || cell.MergeCols > 1 || cell.MergeRows > 1) {
				return scanned
			}
		}
	}
	if endCol > m.startCol {
		anchor.MergeCols = endCol - m.startCol + 1
	}
	if last > first {
		anchor.MergeRows = last - first + 1
	}
	for r := first; r <= last; r++ {
		for c := m.startCol; c <= endCol; c++ {
			if cell := &tbl.Rows[r][c]; cell != anchor {
				cell.MergeCovered, cell.MergeRange = true, anchor.MergeRange
			}
		}
	}
	return scanned
}
