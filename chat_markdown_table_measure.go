// chat_markdown_table_measure.go 维护 Markdown 表格单元格自然宽度测量与多维版本失效缓存。
package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/markdown"
)

type tableRowData struct {
	header     bool
	cellsStart int
}

type tableMeasureCache struct {
	valid       bool
	tableIdx    int
	nextIdx     int
	cols        int
	fontSize    float32
	codeSize    float32
	padX        float32
	font        string
	codeFont    string
	cwd         string
	resolveRev  uint64
	linkIconRev uint64
	imageRev    uint64
	src         string
	colWidths   []float32
	rows        []tableRowData
	cellsFlat   []int
}

func (a *app) measureMarkdownTable(
	c *ui.Context,
	wrapBox ui.Element,
	d *parser.Document,
	tableIdx int,
	th *markdown.Theme,
	padX, minCellW float32,
	cwd string,
	imageRev uint64,
) *tableMeasureCache {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	mc := ui.Local(wrapBox, "mdtbl-measure", func() tableMeasureCache { return tableMeasureCache{} })
	src := d.Source()[b.Start:b.End]
	resolveRev := a.workspaceResolveRevision()
	linkIconRev := markdownWorkspaceIndexes.revision.Load()
	if mc.valid &&
		mc.tableIdx == tableIdx &&
		mc.nextIdx == b.Next &&
		mc.cols == cols &&
		mc.fontSize == th.FontSize &&
		mc.codeSize == th.CodeSize &&
		mc.padX == padX &&
		mc.font == th.Font &&
		mc.codeFont == th.CodeFont &&
		mc.cwd == cwd &&
		mc.resolveRev == resolveRev &&
		mc.linkIconRev == linkIconRev &&
		mc.imageRev == imageRev &&
		mc.src == src {
		return mc
	}
	if cap(mc.colWidths) < cols {
		mc.colWidths = make([]float32, cols)
	} else {
		mc.colWidths = mc.colWidths[:cols]
		clear(mc.colWidths)
	}
	mc.rows = mc.rows[:0]
	mc.cellsFlat = mc.cellsFlat[:0]
	for r := tableIdx + 1; r < b.Next; r = d.Block(r).Next {
		rb := d.Block(r)
		base := len(mc.cellsFlat)
		for range cols {
			mc.cellsFlat = append(mc.cellsFlat, -1)
		}
		k := 0
		for cell := r + 1; cell < rb.Next && k < cols; cell = d.Block(cell).Next {
			w := markdown.MeasureCell(c, cell, rb.Header)
			mc.cellsFlat[base+k] = cell
			mc.colWidths[k] = max(mc.colWidths[k], w+2*padX+2)
			k++
		}
		mc.rows = append(mc.rows, tableRowData{header: rb.Header, cellsStart: base})
	}
	for k := range mc.colWidths {
		if mc.colWidths[k] < minCellW {
			mc.colWidths[k] = minCellW
		}
	}
	mc.valid = true
	mc.tableIdx = tableIdx
	mc.nextIdx = b.Next
	mc.cols = cols
	mc.fontSize = th.FontSize
	mc.codeSize = th.CodeSize
	mc.padX = padX
	mc.font = th.Font
	mc.codeFont = th.CodeFont
	mc.cwd = cwd
	mc.resolveRev = resolveRev
	mc.linkIconRev = linkIconRev
	mc.imageRev = imageRev
	mc.src = src
	return mc
}
