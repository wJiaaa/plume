// chat_markdown_table_measure.go 维护 Markdown 表格单元格自然宽度测量与多维版本失效缓存。
package markdown

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/chat/filelink"
	"plume/internal/ui/engines/markdown"
)

type tableRowData struct {
	header     bool
	cellsStart int
}

type TableMeasureCache struct {
	valid       bool
	tableIdx    int
	nextIdx     int
	cols        int
	fontSize    float32
	codeSize    float32
	padX        float32
	font        string
	codeFont    string
	Cwd         string
	resolveRev  uint64
	linkIconRev uint64
	ImageRev    uint64
	src         string
	ColWidths   []float32
	rows        []tableRowData
	cellsFlat   []int
}

func (a *view) measureMarkdownTable(
	c *ui.Context,
	wrapBox ui.Element,
	d *parser.Document,
	tableIdx int,
	th *markdown.Theme,
	padX, minCellW float32,
	cwd string,
	imageRev uint64,
) *TableMeasureCache {
	return a.measureMarkdownTableFor(c, wrapBox, d, tableIdx, th, padX, minCellW, cwd, a.ActiveSessionID(), imageRev)
}

func (a *view) measureMarkdownTableFor(
	c *ui.Context,
	wrapBox ui.Element,
	d *parser.Document,
	tableIdx int,
	th *markdown.Theme,
	padX, minCellW float32,
	cwd, sessionID string,
	imageRev uint64,
) *TableMeasureCache {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	mc := ui.Local(wrapBox, "mdtbl-measure", func() TableMeasureCache { return TableMeasureCache{} })
	src := d.Source()[b.Start:b.End]
	resolveRev := filelink.WorkspaceResolveRevisionFor(a.App, sessionID)
	linkIconRev := filelink.MarkdownWorkspaceIndexes.Revision.Load()
	if mc.valid &&
		mc.tableIdx == tableIdx &&
		mc.nextIdx == b.Next &&
		mc.cols == cols &&
		mc.fontSize == th.FontSize &&
		mc.codeSize == th.CodeSize &&
		mc.padX == padX &&
		mc.font == th.Font &&
		mc.codeFont == th.CodeFont &&
		mc.Cwd == cwd &&
		mc.resolveRev == resolveRev &&
		mc.linkIconRev == linkIconRev &&
		mc.ImageRev == imageRev &&
		mc.src == src {
		return mc
	}
	if cap(mc.ColWidths) < cols {
		mc.ColWidths = make([]float32, cols)
	} else {
		mc.ColWidths = mc.ColWidths[:cols]
		clear(mc.ColWidths)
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
			mc.ColWidths[k] = max(mc.ColWidths[k], w+2*padX+2)
			k++
		}
		mc.rows = append(mc.rows, tableRowData{header: rb.Header, cellsStart: base})
	}
	for k := range mc.ColWidths {
		if mc.ColWidths[k] < minCellW {
			mc.ColWidths[k] = minCellW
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
	mc.Cwd = cwd
	mc.resolveRev = resolveRev
	mc.linkIconRev = linkIconRev
	mc.ImageRev = imageRev
	mc.src = src
	return mc
}
