// market_grid_window.go 为插件市场大卡片网格提供按视口裁剪的窗口化渲染：
// 当网格超过 6 行时仅构建可见行与上下过扫缓冲行，借助同滚动坐标系 LayoutBounds 差值免疫橡皮筋、拖拽滚动条与筛选收缩，
// 并以逐行实测高度与均值估算保持总高度与 Overlay 滚动条稳定。
package market

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const defaultMarketGridRowH = float32(118)

type gridWindowState struct {
	cols          int
	count         int
	gridW         int
	rowHeights    []float32
	defaultRowH   float32
	contentTop    float32
	hasContentTop bool
}

// BuildCardGridWindowed 在大网格（> 6 行）下按外层滚动视口裁剪只构建可见行与上下过扫缓冲，
// 通过 grid.LayoutBounds().Y - scrollContentTop 的同系差值精确得出网格内容偏移（完全免疫拖拽滚动条、多 Pass、Clamp 与橡皮筋 Translate）。
func BuildCardGridWindowed(c *ui.Context, key string, cols, count int, scrollY, scrollContentTop float32, hasContentTop bool, viewH float32, render func(idx int)) {
	if count <= 0 || render == nil {
		return
	}
	if cols < 1 {
		cols = 1
	}
	totalRows := (count + cols - 1) / cols
	if totalRows <= 6 || viewH <= 0 {
		BuildCardGrid(c, key, cols, count, render)
		return
	}

	grid := ui.Column(c.Key(key)).FillWidth().Gap(theme.Space12)
	ws := ui.Local(grid, "card-grid-win", func() gridWindowState {
		return gridWindowState{defaultRowH: defaultMarketGridRowH}
	})
	gb := grid.LayoutBounds()
	gridW := int(gb.W + 0.5)
	if ws.cols != cols || ws.count != count || (gridW > 0 && ws.gridW > 0 && ws.gridW != gridW) || len(ws.rowHeights) != totalRows {
		ws.cols, ws.count, ws.gridW = cols, count, gridW
		ws.rowHeights = make([]float32, totalRows)
		if ws.defaultRowH < 60 {
			ws.defaultRowH = defaultMarketGridRowH
		}
	} else if gridW > 0 && ws.gridW == 0 {
		ws.gridW = gridW
	}
	if hasContentTop && gb.H > 0 {
		ws.contentTop = gb.Y - scrollContentTop
		ws.hasContentTop = true
	}

	relTop := scrollY
	if ws.hasContentTop {
		relTop = scrollY - ws.contentTop
	}
	const overscan = float32(260)
	visMin, visMax := relTop-overscan, relTop+viewH+overscan
	gap := float32(theme.Space12)
	rowHeightAt := func(r int) float32 {
		if h := ws.rowHeights[r]; h >= 60 {
			return h
		}
		return ws.defaultRowH
	}

	firstRow, lastRow := -1, -1
	var y, topTotal, botTotal float32
	for r := 0; r < totalRows; r++ {
		h := rowHeightAt(r)
		rowEnd := y + h
		if rowEnd >= visMin && y <= visMax {
			if firstRow < 0 {
				firstRow = r
			}
			lastRow = r
		}
		y = rowEnd + gap
	}
	if firstRow < 0 {
		if relTop > y {
			firstRow, lastRow = max(0, totalRows-8), totalRows-1
		} else {
			firstRow, lastRow = 0, min(totalRows-1, 7)
		}
	}
	for r := 0; r < firstRow; r++ {
		topTotal += rowHeightAt(r) + gap
	}
	for r := lastRow + 1; r < totalRows; r++ {
		botTotal += rowHeightAt(r) + gap
	}

	grid.Children(func() {
		if firstRow > 0 && topTotal > gap {
			ui.Box(c.Key(key + "-win-top")).FillWidth().Height(topTotal - gap)
		}
		for rowIdx := firstRow; rowIdx <= lastRow; rowIdx++ {
			rowEl := buildCardGridRow(c, key, cols, count, rowIdx, render)
			if h := rowEl.LayoutBounds().H; h >= 60 {
				ws.rowHeights[rowIdx] = h
			}
		}
		if lastRow < totalRows-1 && botTotal > gap {
			ui.Box(c.Key(key + "-win-bot")).FillWidth().Height(botTotal - gap)
		}
	})

	// 使用全部已实测行的均值更新默认行高，避免首行短/长描述一次性锁死偏差。
	var sumH float32
	var measured int
	for _, h := range ws.rowHeights {
		if h >= 60 {
			sumH += h
			measured++
		}
	}
	if measured > 0 {
		ws.defaultRowH = sumH / float32(measured)
	}
}

func buildCardGridRow(c *ui.Context, key string, cols, count, rowIdx int, render func(idx int)) ui.Element {
	start := rowIdx * cols
	row := ui.Row(c.Key(fmt.Sprintf("%s-r%d", key, rowIdx))).FillWidth().Gap(theme.Space12).AlignItems(ui.Stretch)
	row.Children(func() {
		for col := 0; col < cols; col++ {
			idx := start + col
			if idx < count {
				ui.Box(c.Key(fmt.Sprintf("%s-c%d", key, idx))).Grow(1).MinWidth(0).Children(func() {
					render(idx)
				})
			} else {
				ui.Box(c.Key(fmt.Sprintf("%s-pad-%d-%d", key, rowIdx, col))).Grow(1).MinWidth(0)
			}
		}
	})
	return row
}
