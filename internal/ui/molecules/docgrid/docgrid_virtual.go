// docgrid_virtual.go 提供虚拟化数据网格的可见行窗口计算与列宽估算纯函数（零业务依赖）。
package docgrid

import (
	"math"
	"unicode/utf8"
)

const (
	// RowHeight 是数据行的固定高度（DIP），用于精确虚拟化偏移与零抖动滚动。
	RowHeight float32 = 28
	// HeaderHeight 是列头行的固定高度（DIP）。
	HeaderHeight float32 = 30
	// RowNumColWidth 是左侧等宽行号列的固定宽度（DIP）。
	RowNumColWidth float32 = 52
	// MinColWidth 是数据列的最小宽度（DIP）。
	MinColWidth float32 = 84
	// MaxColWidth 是数据列的最大宽度（DIP）。
	MaxColWidth float32 = 240
	// VirtualOverscan 是可见视口上下额外预渲染的缓冲行数。
	VirtualOverscan = 8
)

// VisibleRange 返回在给定滚动偏移 scrollY 与视口高度 viewH 下应当渲染的行索引区间 [start, end)。
func VisibleRange(scrollY, viewH, rowH float32, totalRows, overscan int) (start, end int) {
	if totalRows <= 0 {
		return 0, 0
	}
	if rowH <= 0 {
		rowH = RowHeight
	}
	if viewH <= 0 {
		viewH = 600
	}
	if scrollY < 0 {
		scrollY = 0
	}
	first := int(math.Floor(float64(scrollY/rowH))) - overscan
	if first < 0 {
		first = 0
	}
	visCount := int(math.Ceil(float64(viewH/rowH))) + overscan*2 + 2
	last := first + visCount
	if last > totalRows {
		last = totalRows
	}
	if first > last {
		first = last
	}
	return first, last
}

// ComputeColumnWidths 结合表头与前 40 行样本文本宽度估算各列合理显示宽度，并钳制在 [MinColWidth, MaxColWidth]。
func ComputeColumnWidths(headers []string, rows [][]Cell) []float32 {
	colCount := len(headers)
	if colCount == 0 {
		return nil
	}
	widths := make([]float32, colCount)
	sampleRows := len(rows)
	if sampleRows > 40 {
		sampleRows = 40
	}
	for c := 0; c < colCount; c++ {
		bestUnits := textDisplayUnits(headers[c])
		for r := 0; r < sampleRows; r++ {
			if c < len(rows[r]) {
				if u := textDisplayUnits(rows[r][c].Text); u > bestUnits {
					bestUnits = u
				}
			}
		}
		w := float32(bestUnits)*7.6 + 24
		if w < MinColWidth {
			w = MinColWidth
		}
		if w > MaxColWidth {
			w = MaxColWidth
		}
		widths[c] = w
	}
	return widths
}

func textDisplayUnits(s string) int {
	if s == "" {
		return 0
	}
	units := 0
	for _, r := range s {
		if r == '\n' || r == '\r' {
			break
		}
		if r > 0x7F {
			units += 2
		} else {
			units++
		}
		if units >= 34 {
			return 34
		}
	}
	return max(units, min(utf8.RuneCountInString(s), 34))
}
