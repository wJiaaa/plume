// sheet_sparse.go 实现电子表格（XLSX/XLSB/ODS）有界稀疏行收集与三重内存早停，抵御百 GB 级稀疏矩阵 OOM 炸弹。
package doctext

import (
	"sort"
	"strings"
)

const (
	maxSheetRows        = 50_000
	maxSheetTotalCells  = 500_000
	maxSparseColGap     = 64
	maxSheetOutputChars = MaxChars + 4096
)

type sparseCell struct {
	col int
	val string
}

// sheetCollector 有界收集工作表非空稀疏行，超出行数/槽位数/字符预算后立即通知解析循环早停。
type sheetCollector struct {
	rows       [][]string
	totalCells int
	totalChars int
	stopped    bool
}

func (sc *sheetCollector) AddRow(cells []sparseCell) bool {
	if sc.stopped {
		return false
	}
	nonEmpty := cells[:0]
	for _, c := range cells {
		if c.val != "" && c.col >= 0 && c.col <= 16384 {
			nonEmpty = append(nonEmpty, c)
		}
	}
	if len(nonEmpty) == 0 {
		return true
	}
	sort.SliceStable(nonEmpty, func(i, j int) bool { return nonEmpty[i].col < nonEmpty[j].col })

	// 压缩列间距：相邻非空列间距 <= maxSparseColGap 时保留精确对齐，超出则折叠为单空列，避免单格 XFD1 分配 16384 槽。
	dense := make([]string, 0, len(nonEmpty)+4)
	prevCol := -1
	rowChars := 0
	for _, c := range nonEmpty {
		if c.col == prevCol && len(dense) > 0 {
			dense[len(dense)-1] = c.val
			continue
		}
		gap := c.col - prevCol - 1
		if gap > 0 {
			if gap > maxSparseColGap {
				gap = 1
			}
			for g := 0; g < gap && len(dense) < 2048; g++ {
				dense = append(dense, "")
			}
		}
		if len(dense) >= 2048 {
			break
		}
		dense = append(dense, c.val)
		rowChars += len(c.val) + 1
		prevCol = c.col
	}
	if len(dense) == 0 {
		return true
	}
	sc.rows = append(sc.rows, dense)
	sc.totalCells += len(dense)
	sc.totalChars += rowChars + 1
	if len(sc.rows) >= maxSheetRows || sc.totalCells >= maxSheetTotalCells || sc.totalChars >= maxSheetOutputChars {
		sc.stopped = true
		return false
	}
	return true
}

func (sc *sheetCollector) CSV() string {
	return encodeCSVRows(sc.rows)
}

// appendODSRowWithLimit 对 ODS table-row 施加同样的总单元格与字符上限，避免 number-columns-repeated 内存放大。
func appendODSRowWithLimit(sc *sheetCollector, curRow []string) bool {
	if sc.stopped || len(curRow) == 0 {
		return !sc.stopped
	}
	// 裁去尾部全空列，统计是否非空。
	end := len(curRow)
	for end > 0 && strings.TrimSpace(curRow[end-1]) == "" {
		end--
	}
	if end == 0 {
		return true
	}
	trimmed := curRow[:end]
	if len(trimmed) > 2048 {
		trimmed = trimmed[:2048]
	}
	rowChars := 0
	for _, s := range trimmed {
		rowChars += len(s) + 1
	}
	sc.rows = append(sc.rows, trimmed)
	sc.totalCells += len(trimmed)
	sc.totalChars += rowChars + 1
	if len(sc.rows) >= maxSheetRows || sc.totalCells >= maxSheetTotalCells || sc.totalChars >= maxSheetOutputChars {
		sc.stopped = true
		return false
	}
	return true
}
