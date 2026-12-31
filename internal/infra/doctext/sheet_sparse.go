// sheet_sparse.go 实现电子表格（XLSX/XLSB/ODS）有界稀疏行收集与三重内存早停，抵御百 GB 级稀疏矩阵 OOM 炸弹。
package doctext

import (
	"sort"
	"strconv"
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
	rowNums    []int // 每一行在原表里的行号；空行不收，所以不连续
	folded     bool  // 有的行折叠过列间距，列号对不上原表
	totalCells int
	totalChars int
	stopped    bool
}

// AddRow 收下一行；rowNum 是它在原表里的行号（从 1 数）。
func (sc *sheetCollector) AddRow(rowNum int, cells []sparseCell) bool {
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
				gap, sc.folded = 1, true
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
	return sc.push(rowNum, dense, rowChars)
}

func (sc *sheetCollector) push(rowNum int, cells []string, rowChars int) bool {
	sc.rows = append(sc.rows, cells)
	sc.rowNums = append(sc.rowNums, rowNum)
	sc.totalCells += len(cells)
	sc.totalChars += rowChars + 1
	if len(sc.rows) >= maxSheetRows || sc.totalCells >= maxSheetTotalCells || sc.totalChars >= maxSheetOutputChars {
		sc.stopped = true
		return false
	}
	return true
}

// CSV 输出收下的行：第一列是原表行号，表头是原表列号，模型说的「第 5 行」「C2」才对得上原表。
func (sc *sheetCollector) CSV() string {
	if len(sc.rows) == 0 {
		return ""
	}
	header := []string{"行"}
	if !sc.folded {
		width := 0
		for _, row := range sc.rows {
			width = max(width, len(row))
		}
		for col := range width {
			header = append(header, excelColName(col))
		}
	}
	out := make([][]string, 0, len(sc.rows)+1)
	out = append(out, header)
	for i, row := range sc.rows {
		out = append(out, append([]string{strconv.Itoa(sc.rowNums[i])}, row...))
	}
	return encodeCSVRows(out)
}

// appendODSRowWithLimit 对 ODS table-row 施加同样的总单元格与字符上限，避免 number-columns-repeated 内存放大。
func appendODSRowWithLimit(sc *sheetCollector, rowNum int, curRow []string) bool {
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
	return sc.push(rowNum, trimmed, rowChars)
}
