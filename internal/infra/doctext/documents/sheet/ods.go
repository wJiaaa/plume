// ods.go 实现纯 Go 流式 OpenDocument 电子表格（.ods）解析：防重复空行空列膨胀、保留 A..BL、合并单元格与数字右对齐标记。
package sheet

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"plume/internal/infra/doctext"
	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	// maxShownBlankRows 是内容之间的连续空行最多显示的行数，其余只推进行号。
	maxShownBlankRows = 16
	maxODSRowCount    = 1_000_000_000
)

type odsParser struct {
	tables          []ooxml.GridTable
	totalTables     int
	truncatedTables bool
	outBytes        int

	inTable    bool
	skipTable  bool
	sheetName  string
	rows       [][]ooxml.Cell
	rowNums    []int
	maxColSeen int
	totalRows  int
	nextRowNum int

	inRow       bool
	repeatRows  int
	blankRows   int // 还没输出的连续空行
	curRow      []ooxml.Cell
	curRowCols  int
	rowHasValue bool

	inCell      bool
	inP         bool
	repeatCols  int
	cellNumeric bool
	cellFormula string
	cellVal     strings.Builder
	merges      []mergeRange
}

// ParseODS 解析 OpenDocument 电子表格（.ods）为只读虚拟化网格预览。
func ParseODS(ctx context.Context, raw []byte) (*ooxml.Preview, error) {
	za, err := ooxml.OpenZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := ooxml.CheckCtx(ctx); err != nil {
		return nil, err
	}
	data, err := za.ReadEntry("content.xml", 24*1024*1024)
	if err != nil {
		return nil, errors.New("未在 ODS 文档中找到 content.xml")
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	p := &odsParser{}
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := ooxml.CheckCtx(ctx); err != nil {
				return nil, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if err := p.handleToken(ctx, tok); err != nil {
			return nil, err
		}
	}

	if len(p.tables) == 0 {
		return nil, errors.New("未在 ODS 文档中找到有效工作表")
	}
	return &ooxml.Preview{
		Kind:            ooxml.KindGrid,
		Tables:          p.tables,
		TotalTables:     p.totalTables,
		TruncatedTables: p.truncatedTables,
	}, nil
}

func (p *odsParser) handleToken(ctx context.Context, tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		p.onStart(t)
	case xml.EndElement:
		return p.onEnd(ctx, t)
	case xml.CharData:
		return p.onChar(t)
	}
	return nil
}

func (p *odsParser) onStart(se xml.StartElement) {
	switch se.Name.Local {
	case "table":
		p.startTable(se.Attr)
	case "table-row":
		p.startRow(se.Attr)
	case "table-cell", "covered-table-cell":
		p.startCell(se.Attr)
	case "p":
		p.startParagraph()
	}
}

func (p *odsParser) onEnd(ctx context.Context, ee xml.EndElement) error {
	switch ee.Name.Local {
	case "p":
		p.inP = false
	case "table-cell", "covered-table-cell":
		return p.endCell()
	case "table-row":
		return p.endRow(ctx)
	case "table":
		return p.endTable(ctx)
	}
	return nil
}

func (p *odsParser) onChar(data xml.CharData) error {
	if !p.inCell || !p.inP {
		return nil
	}
	if p.cellVal.Len()+len(data) > ooxml.MaxOutputBytes {
		return ooxml.ErrOutputTooLarge
	}
	p.cellVal.Write(data)
	return nil
}

func (p *odsParser) startTable(attrs []xml.Attr) {
	p.inTable = true
	p.totalTables++
	if len(p.tables) >= ooxml.MaxSheets {
		p.truncatedTables = true
		p.skipTable = true
		return
	}
	p.skipTable = false
	p.sheetName = fmt.Sprintf("Sheet%d", p.totalTables)
	for _, a := range attrs {
		if a.Name.Local == "name" && strings.TrimSpace(a.Value) != "" {
			p.sheetName = a.Value
		}
	}
	p.rows = nil
	p.rowNums = nil
	p.blankRows = 0
	p.maxColSeen = 0
	p.totalRows = 0
	p.nextRowNum = 1
	p.merges = nil
}

func (p *odsParser) startRow(attrs []xml.Attr) {
	if !p.inTable || p.skipTable {
		return
	}
	p.inRow = true
	p.repeatRows = parsePositiveAttrInt(attrs, "number-rows-repeated", 1)
	p.curRow = nil
	p.curRowCols = 0
	p.rowHasValue = false
}

func (p *odsParser) startCell(attrs []xml.Attr) {
	if !p.inRow || p.skipTable {
		return
	}
	p.inCell = true
	p.cellVal.Reset()
	p.repeatCols = parsePositiveAttrInt(attrs, "number-columns-repeated", 1)
	p.cellNumeric = isODSNumericAttr(attrs)
	p.cellFormula = doctext.ODFFormulaText(attrs)
	cols := parsePositiveAttrInt(attrs, "number-columns-spanned", 1)
	rows := parsePositiveAttrInt(attrs, "number-rows-spanned", 1)
	startRow := p.nextRowNum + p.blankRows
	if m, ok := newMergeRange(p.curRowCols, startRow, p.curRowCols+cols-1, startRow+rows-1); ok && len(p.merges) < maxMergeRanges {
		p.merges = append(p.merges, m)
	}
}

func (p *odsParser) startParagraph() {
	if !p.inCell {
		return
	}
	if p.cellVal.Len() > 0 {
		p.cellVal.WriteByte('\n')
	}
	p.inP = true
}

func (p *odsParser) endCell() error {
	if !p.inCell {
		return nil
	}
	p.inCell = false
	val := strings.TrimSpace(p.cellVal.String())
	if val == "" {
		val = p.cellFormula
	}
	if val == "" && p.repeatCols > 64 {
		p.curRowCols += min(p.repeatCols, ooxml.MaxCols+1)
		return nil
	}
	if val != "" {
		p.rowHasValue = true
	}
	cell := buildODSCell(val, p.cellNumeric)
	return p.appendRepeatedCell(cell, min(p.repeatCols, ooxml.MaxCols+1))
}

func (p *odsParser) appendRepeatedCell(cell ooxml.Cell, rep int) error {
	for k := 0; k < rep; k++ {
		col := p.curRowCols
		p.curRowCols++
		if cell.Text == "" {
			continue
		}
		if col+1 > p.maxColSeen {
			p.maxColSeen = col + 1
		}
		if len(p.rows) >= ooxml.MaxRows || col >= ooxml.MaxCols {
			continue
		}
		p.setRowCell(col, cell)
		p.outBytes += len(cell.Text) + 4
		if p.outBytes > ooxml.MaxOutputBytes {
			return ooxml.ErrOutputTooLarge
		}
	}
	return nil
}

func (p *odsParser) setRowCell(col int, cell ooxml.Cell) {
	if col >= len(p.curRow) {
		next := make([]ooxml.Cell, col+1)
		copy(next, p.curRow)
		p.curRow = next
	}
	p.curRow[col] = cell
}

func (p *odsParser) endRow(ctx context.Context) error {
	if !p.inRow || p.skipTable {
		return nil
	}
	p.inRow = false
	if !p.rowHasValue {
		// 表尾常有上百万空行，所以先攒着，等后面真的还有内容再补。
		p.blankRows = min(p.blankRows+p.repeatRows, maxODSRowCount)
		return nil
	}
	if err := p.flushBlankRows(ctx); err != nil {
		return err
	}
	emitted, err := p.emitVisibleRows(ctx, p.curRow, p.repeatRows)
	if err != nil {
		return err
	}
	p.accountOverflowRows(p.repeatRows - emitted)
	return nil
}

// flushBlankRows 补上内容之间的空行：最多显示 maxShownBlankRows 行，行号按真实数量推进。
func (p *odsParser) flushBlankRows(ctx context.Context) error {
	blank := p.blankRows
	p.blankRows = 0
	if blank == 0 {
		return nil
	}
	shown, err := p.emitVisibleRows(ctx, nil, min(blank, maxShownBlankRows))
	if err != nil {
		return err
	}
	p.nextRowNum = min(p.nextRowNum+blank-shown, maxODSRowCount)
	return nil
}

func (p *odsParser) emitVisibleRows(ctx context.Context, row []ooxml.Cell, repeat int) (int, error) {
	rem := ooxml.MaxRows - len(p.rows)
	if rem <= 0 {
		return 0, nil
	}
	rowBytes := estimateRowBytes(row)
	emit := min(repeat, rem)
	for k := 0; k < emit; k++ {
		if k&63 == 0 {
			if err := ooxml.CheckCtx(ctx); err != nil {
				return k, err
			}
		}
		if k > 0 {
			p.outBytes += rowBytes
			if p.outBytes > ooxml.MaxOutputBytes {
				return k, ooxml.ErrOutputTooLarge
			}
		}
		rowCopy := make([]ooxml.Cell, len(row))
		copy(rowCopy, row)
		p.rows = append(p.rows, rowCopy)
		p.rowNums = append(p.rowNums, p.nextRowNum)
		p.totalRows++
		p.nextRowNum++
	}
	return emit, nil
}

func (p *odsParser) accountOverflowRows(remaining int) {
	if remaining <= 0 {
		return
	}
	if p.totalRows >= maxODSRowCount {
		return
	}
	add := min(remaining, maxODSRowCount-p.totalRows)
	p.totalRows += add
	p.nextRowNum += add
}

func (p *odsParser) endTable(ctx context.Context) error {
	if !p.inTable {
		return nil
	}
	if !p.skipTable {
		tbl := ooxml.FinalizeGridTable(p.sheetName, p.rows, p.rowNums, p.maxColSeen, p.totalRows)
		if err := applyMergeRanges(ctx, tbl, p.merges); err != nil {
			return err
		}
		p.tables = append(p.tables, tbl)
	}
	p.inTable = false
	p.skipTable = false
	return nil
}

func parsePositiveAttrInt(attrs []xml.Attr, localName string, def int) int {
	for _, a := range attrs {
		if a.Name.Local != localName {
			continue
		}
		if n, err := strconv.Atoi(a.Value); err == nil && n > 1 {
			return n
		}
	}
	return def
}

func isODSNumericAttr(attrs []xml.Attr) bool {
	for _, a := range attrs {
		if a.Name.Local != "value-type" {
			continue
		}
		switch a.Value {
		case "float", "currency", "percentage":
			return true
		}
	}
	return false
}

func buildODSCell(val string, numericHint bool) ooxml.Cell {
	cell := ooxml.Cell{Text: val, Numeric: numericHint && val != ""}
	if cell.Text != "" && !cell.Numeric {
		if _, err := strconv.ParseFloat(cell.Text, 64); err == nil {
			cell.Numeric = true
		}
	}
	return cell
}

func estimateRowBytes(row []ooxml.Cell) int {
	total := 4
	for _, c := range row {
		total += len(c.Text) + 4
	}
	return total
}
