// xlsx.go 实现纯 Go 流式 XLSX / XLSM / XLTX / XLTM 工作簿解析：保留行号、A..BL 列标、styles.xml 日期与数字格式化、合并单元格与 32 表 × 2000×64 上限。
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

const maxXLSXMergeCells = 4096

type xlsxSheetRef struct {
	name string
	path string
}

type xlsxMergeRange struct {
	ref      string
	startCol int
	startRow int
	endCol   int
	endRow   int
}

type xlsxSharedStringsParser struct {
	out   []string
	cur   strings.Builder
	inSI  bool
	inT   bool
	inRPh bool
}

type xlsxSheetParser struct {
	shared      []string
	styles      *doctext.ExcelStyleBook
	budgetBytes int

	rows       [][]ooxml.Cell
	rowNums    []int
	merges     []xlsxMergeRange
	curRow     []ooxml.Cell
	curRowNum  int
	nextRowNum int
	maxColSeen int
	totalRows  int
	bytesUsed  int

	inRow    bool
	inCell   bool
	inV      bool
	inT      bool
	colIdx   int
	curCol   int
	cType    string
	styleIdx int
	cellVal  strings.Builder
}

// ParseXLSX 解析 XLSX/XLSM/XLTX/XLTM 工作簿为只读虚拟化网格预览。
func ParseXLSX(ctx context.Context, raw []byte) (*ooxml.Preview, error) {
	za, err := ooxml.OpenZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := ooxml.CheckCtx(ctx); err != nil {
		return nil, err
	}
	shared, err := parseXLSXSharedStrings(ctx, za)
	if err != nil {
		return nil, err
	}
	sheets, date1904, err := parseXLSXWorkbookMeta(ctx, za)
	if err != nil {
		return nil, err
	}
	if len(sheets) == 0 {
		return nil, errors.New("未在工作簿中找到有效工作表")
	}
	styles := parseXLSXStyles(za, date1904)

	totalTables := len(sheets)
	truncatedTables := false
	if len(sheets) > ooxml.MaxSheets {
		sheets = sheets[:ooxml.MaxSheets]
		truncatedTables = true
	}

	tables := make([]ooxml.GridTable, 0, len(sheets))
	outBytes := 0
	for _, sh := range sheets {
		if err := ooxml.CheckCtx(ctx); err != nil {
			return nil, err
		}
		data, err := za.ReadEntry(sh.path, 24*1024*1024)
		if err != nil {
			continue
		}
		tbl, bytesUsed, err := parseXLSXSheet(ctx, sh.name, data, shared, styles, ooxml.MaxOutputBytes-outBytes)
		if err != nil {
			return nil, err
		}
		outBytes += bytesUsed
		if outBytes > ooxml.MaxOutputBytes {
			return nil, ooxml.ErrOutputTooLarge
		}
		tables = append(tables, tbl)
	}
	if len(tables) == 0 {
		return nil, errors.New("未能读取任何工作表内容")
	}
	return &ooxml.Preview{
		Kind:            ooxml.KindGrid,
		Tables:          tables,
		TotalTables:     totalTables,
		TruncatedTables: truncatedTables,
	}, nil
}

func parseXLSXSharedStrings(ctx context.Context, za *ooxml.ZipArchive) ([]string, error) {
	data, err := za.ReadEntry("xl/sharedStrings.xml", 16*1024*1024)
	if err != nil {
		return nil, nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	p := &xlsxSharedStringsParser{}
	for tokCount := 1; ; tokCount++ {
		if tokCount&4095 == 0 {
			if err := ooxml.CheckCtx(ctx); err != nil {
				return nil, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if p.handleToken(tok) {
			return p.out, nil
		}
	}
	return p.out, nil
}

func (p *xlsxSharedStringsParser) handleToken(tok xml.Token) bool {
	switch t := tok.(type) {
	case xml.StartElement:
		p.onStart(t.Name.Local)
	case xml.EndElement:
		return p.onEnd(t.Name.Local)
	case xml.CharData:
		if p.inSI && p.inT && !p.inRPh {
			p.cur.Write(t)
		}
	}
	return false
}

func (p *xlsxSharedStringsParser) onStart(local string) {
	switch local {
	case "si":
		p.inSI = true
		p.cur.Reset()
	case "rPh":
		p.inRPh = true
	case "t":
		if p.inSI && !p.inRPh {
			p.inT = true
		}
	}
}

func (p *xlsxSharedStringsParser) onEnd(local string) bool {
	switch local {
	case "t":
		p.inT = false
	case "rPh":
		p.inRPh = false
	case "si":
		if !p.inSI {
			return false
		}
		p.out = append(p.out, p.cur.String())
		p.inSI = false
		return len(p.out) >= 300_000
	}
	return false
}

func parseXLSXWorkbookMeta(ctx context.Context, za *ooxml.ZipArchive) ([]xlsxSheetRef, bool, error) {
	relTargets := parseXLSXRelTargets(za)
	if err := ooxml.CheckCtx(ctx); err != nil {
		return nil, false, err
	}
	data, err := za.ReadEntry("xl/workbook.xml", 4*1024*1024)
	if err != nil {
		return nil, false, nil
	}
	return parseXLSXSheetEntriesFromXML(data, relTargets), doctext.DetectWorkbookDate1904(data), nil
}

func parseXLSXStyles(za *ooxml.ZipArchive, date1904 bool) *doctext.ExcelStyleBook {
	data, err := za.ReadEntry("xl/styles.xml", 8*1024*1024)
	if err != nil {
		return doctext.ParseExcelStyleBook(nil, date1904)
	}
	return doctext.ParseExcelStyleBook(data, date1904)
}

func parseXLSXRelTargets(za *ooxml.ZipArchive) map[string]string {
	relTargets := map[string]string{}
	data, err := za.ReadEntry("xl/_rels/workbook.xml.rels", 2*1024*1024)
	if err != nil {
		return relTargets
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		id, target := findAttrPair(se.Attr, "Id", "Target")
		if id != "" && target != "" {
			relTargets[id] = ooxml.ResolveOOXMLTarget("xl", target)
		}
	}
	return relTargets
}

func parseXLSXSheetEntriesFromXML(data []byte, relTargets map[string]string) []xlsxSheetRef {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var sheets []xlsxSheetRef
	idx := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "sheet" {
			continue
		}
		idx++
		name, rid := findAttrPair(se.Attr, "name", "id")
		p := relTargets[rid]
		if p == "" {
			p = fmt.Sprintf("xl/worksheets/sheet%d.xml", idx)
		}
		if name == "" {
			name = fmt.Sprintf("Sheet%d", idx)
		}
		sheets = append(sheets, xlsxSheetRef{name: name, path: p})
	}
	return sheets
}

func findAttrPair(attrs []xml.Attr, keyA, keyB string) (string, string) {
	var valA, valB string
	for _, a := range attrs {
		switch a.Name.Local {
		case keyA:
			valA = a.Value
		case keyB:
			valB = a.Value
		}
	}
	return valA, valB
}

func parseXLSXSheet(
	ctx context.Context,
	name string,
	data []byte,
	shared []string,
	styles *doctext.ExcelStyleBook,
	budgetBytes int,
) (ooxml.GridTable, int, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	p := &xlsxSheetParser{
		shared:      shared,
		styles:      styles,
		budgetBytes: budgetBytes,
		nextRowNum:  1,
		styleIdx:    -1,
	}
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := ooxml.CheckCtx(ctx); err != nil {
				return ooxml.GridTable{}, 0, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if err := p.handleToken(tok); err != nil {
			return ooxml.GridTable{}, p.bytesUsed, err
		}
	}
	tbl := ooxml.FinalizeGridTable(name, p.rows, p.rowNums, p.maxColSeen, p.totalRows)
	applyXLSXMergeRanges(&tbl, p.merges)
	return tbl, p.bytesUsed, nil
}

func (p *xlsxSheetParser) handleToken(tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		p.onStart(t)
	case xml.EndElement:
		return p.onEnd(t.Name.Local)
	case xml.CharData:
		if p.inV || p.inT {
			p.cellVal.Write(t)
		}
	}
	return nil
}

func (p *xlsxSheetParser) onStart(se xml.StartElement) {
	switch se.Name.Local {
	case "row":
		p.startRow(se.Attr)
	case "c":
		p.startCell(se.Attr)
	case "v":
		if p.inCell {
			p.inV = true
		}
	case "t":
		if p.inCell {
			p.inT = true
		}
	case "mergeCell":
		if len(p.merges) < maxXLSXMergeCells {
			if m, ok := parseXLSXMergeRef(ooxml.AttrVal(se.Attr, "ref")); ok {
				p.merges = append(p.merges, m)
			}
		}
	}
}

func (p *xlsxSheetParser) onEnd(local string) error {
	switch local {
	case "v":
		p.inV = false
	case "t":
		p.inT = false
	case "c":
		return p.endCell()
	case "row":
		p.endRow()
	}
	return nil
}

func (p *xlsxSheetParser) startRow(attrs []xml.Attr) {
	p.inRow = true
	p.curRowNum = p.nextRowNum
	for _, a := range attrs {
		if a.Name.Local != "r" {
			continue
		}
		if r, err := strconv.Atoi(a.Value); err == nil && r > 0 {
			p.curRowNum = r
		}
	}
	p.nextRowNum = p.curRowNum + 1
	p.colIdx = 0
	p.curRow = nil
}

func (p *xlsxSheetParser) startCell(attrs []xml.Attr) {
	if !p.inRow {
		return
	}
	p.inCell = true
	p.cType = ""
	p.styleIdx = -1
	p.cellVal.Reset()
	refCol := p.colIdx
	for _, a := range attrs {
		switch a.Name.Local {
		case "t":
			p.cType = a.Value
		case "s":
			if idx, err := strconv.Atoi(strings.TrimSpace(a.Value)); err == nil && idx >= 0 {
				p.styleIdx = idx
			}
		case "r":
			refCol = p.applyCellRef(a.Value, refCol)
		}
	}
	p.curCol = refCol
	p.colIdx = refCol + 1
}

func (p *xlsxSheetParser) applyCellRef(rawRef string, fallbackCol int) int {
	c, r, ok := ooxml.ParseCellRef(rawRef)
	if !ok {
		return fallbackCol
	}
	if r > 0 {
		p.curRowNum = r
	}
	return c
}

func (p *xlsxSheetParser) endCell() error {
	if !p.inCell {
		return nil
	}
	p.inCell = false
	cell := decodeXLSXCell(p.cType, p.styleIdx, p.cellVal.String(), p.shared, p.styles)
	if p.curCol < 0 {
		return nil
	}
	if p.curCol+1 > p.maxColSeen && (cell.Text != "" || len(p.rows) < ooxml.MaxRows) {
		p.maxColSeen = p.curCol + 1
	}
	if len(p.rows) >= ooxml.MaxRows || p.curCol >= ooxml.MaxCols || cell.Text == "" {
		return nil
	}
	if p.curCol >= len(p.curRow) {
		next := make([]ooxml.Cell, p.curCol+1)
		copy(next, p.curRow)
		p.curRow = next
	}
	p.curRow[p.curCol] = cell
	p.bytesUsed += len(cell.Text) + 4
	if p.bytesUsed > p.budgetBytes {
		return ooxml.ErrOutputTooLarge
	}
	return nil
}

func (p *xlsxSheetParser) endRow() {
	if !p.inRow {
		return
	}
	p.totalRows++
	if len(p.rows) < ooxml.MaxRows {
		p.rows = append(p.rows, p.curRow)
		p.rowNums = append(p.rowNums, p.curRowNum)
	}
	p.inRow = false
}

func decodeXLSXCell(cType string, styleIdx int, raw string, shared []string, styles *doctext.ExcelStyleBook) ooxml.Cell {
	switch cType {
	case "s":
		if idx, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && idx >= 0 && idx < len(shared) {
			return ooxml.Cell{Text: shared[idx]}
		}
		return ooxml.Cell{Text: raw}
	case "b":
		if strings.TrimSpace(raw) == "1" {
			return ooxml.Cell{Text: "TRUE"}
		}
		return ooxml.Cell{Text: "FALSE"}
	case "str", "inlineStr", "e":
		return ooxml.Cell{Text: raw}
	default:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ooxml.Cell{}
		}
		if styles != nil && styleIdx >= 0 {
			text, isNum := styles.FormatNumber(styleIdx, trimmed)
			return ooxml.Cell{Text: text, Numeric: isNum}
		}
		if _, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return ooxml.Cell{Text: trimmed, Numeric: true}
		}
		return ooxml.Cell{Text: raw}
	}
}

func parseXLSXMergeRef(ref string) (xlsxMergeRange, bool) {
	parts := strings.Split(strings.TrimSpace(ref), ":")
	if len(parts) != 2 {
		return xlsxMergeRange{}, false
	}
	sc, sr, ok1 := ooxml.ParseCellRef(parts[0])
	ec, er, ok2 := ooxml.ParseCellRef(parts[1])
	if !ok1 || !ok2 || sc < 0 || ec < sc || sr <= 0 || er < sr {
		return xlsxMergeRange{}, false
	}
	return xlsxMergeRange{
		ref:      strings.ToUpper(strings.TrimSpace(ref)),
		startCol: sc,
		startRow: sr,
		endCol:   ec,
		endRow:   er,
	}, true
}

func applyXLSXMergeRanges(tbl *ooxml.GridTable, merges []xlsxMergeRange) {
	if tbl == nil || len(tbl.Rows) == 0 || len(merges) == 0 {
		return
	}
	rowIdxByNum := make(map[int]int, len(tbl.RowNumbers))
	for i, rn := range tbl.RowNumbers {
		rowIdxByNum[rn] = i
	}
	for _, m := range merges {
		applyOneXLSXMerge(tbl, rowIdxByNum, m)
	}
}

func applyOneXLSXMerge(tbl *ooxml.GridTable, rowIdxByNum map[int]int, m xlsxMergeRange) {
	if m.startCol >= len(tbl.Headers) {
		return
	}
	rIdx, ok := rowIdxByNum[m.startRow]
	if !ok || rIdx < 0 || rIdx >= len(tbl.Rows) {
		return
	}
	row := tbl.Rows[rIdx]
	if m.startCol >= len(row) {
		return
	}
	row[m.startCol].MergeRange = m.ref
	endCol := min(m.endCol, len(row)-1)
	if endCol <= m.startCol {
		return
	}
	for c := m.startCol + 1; c <= endCol; c++ {
		if row[c].Text != "" || row[c].MergeCovered || row[c].MergeCols > 1 {
			return
		}
	}
	row[m.startCol].MergeCols = endCol - m.startCol + 1
	for c := m.startCol + 1; c <= endCol; c++ {
		row[c].MergeCovered = true
		row[c].MergeRange = m.ref
	}
}
