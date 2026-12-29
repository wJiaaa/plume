// xlsx.go 实现纯 Go 流式 XLSX / XLSM / XLTX / XLTM 工作簿解析：保留行号与 A..BL 列标、标记数字右对齐、限制 32 表 × 2000×64。
package documents

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type xlsxSheetRef struct {
	name string
	path string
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
	budgetBytes int

	rows       [][]Cell
	rowNums    []int
	curRow     []Cell
	curRowNum  int
	nextRowNum int
	maxColSeen int
	totalRows  int
	bytesUsed  int

	inRow   bool
	inCell  bool
	inV     bool
	inT     bool
	colIdx  int
	curCol  int
	cType   string
	cellVal strings.Builder
}

func parseXLSX(ctx context.Context, raw []byte) (*Preview, error) {
	za, err := openZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	shared, err := parseXLSXSharedStrings(ctx, za)
	if err != nil {
		return nil, err
	}
	sheets, err := parseXLSXWorkbookSheets(ctx, za)
	if err != nil {
		return nil, err
	}
	if len(sheets) == 0 {
		return nil, errors.New("未在工作簿中找到有效工作表")
	}

	totalTables := len(sheets)
	truncatedTables := false
	if len(sheets) > MaxSheets {
		sheets = sheets[:MaxSheets]
		truncatedTables = true
	}

	tables := make([]GridTable, 0, len(sheets))
	outBytes := 0
	for _, sh := range sheets {
		if err := checkCtx(ctx); err != nil {
			return nil, err
		}
		data, err := za.readEntry(sh.path, 24*1024*1024)
		if err != nil {
			continue
		}
		tbl, bytesUsed, err := parseXLSXSheet(ctx, sh.name, data, shared, MaxOutputBytes-outBytes)
		if err != nil {
			return nil, err
		}
		outBytes += bytesUsed
		if outBytes > MaxOutputBytes {
			return nil, ErrOutputTooLarge
		}
		tables = append(tables, tbl)
	}
	if len(tables) == 0 {
		return nil, errors.New("未能读取任何工作表内容")
	}
	return &Preview{
		Kind:            KindGrid,
		Tables:          tables,
		TotalTables:     totalTables,
		TruncatedTables: truncatedTables,
	}, nil
}

func parseXLSXSharedStrings(ctx context.Context, za *zipArchive) ([]string, error) {
	data, err := za.readEntry("xl/sharedStrings.xml", 16*1024*1024)
	if err != nil {
		return nil, nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	p := &xlsxSharedStringsParser{}
	for tokCount := 1; ; tokCount++ {
		if tokCount&4095 == 0 {
			if err := checkCtx(ctx); err != nil {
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

func parseXLSXWorkbookSheets(ctx context.Context, za *zipArchive) ([]xlsxSheetRef, error) {
	relTargets := parseXLSXRelTargets(za)
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	return parseXLSXSheetEntries(za, relTargets), nil
}

func parseXLSXRelTargets(za *zipArchive) map[string]string {
	relTargets := map[string]string{}
	data, err := za.readEntry("xl/_rels/workbook.xml.rels", 2*1024*1024)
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
			relTargets[id] = resolveOOXMLTarget("xl", target)
		}
	}
	return relTargets
}

func parseXLSXSheetEntries(za *zipArchive, relTargets map[string]string) []xlsxSheetRef {
	data, err := za.readEntry("xl/workbook.xml", 4*1024*1024)
	if err != nil {
		return nil
	}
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

func parseXLSXSheet(ctx context.Context, name string, data []byte, shared []string, budgetBytes int) (GridTable, int, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	p := &xlsxSheetParser{
		shared:      shared,
		budgetBytes: budgetBytes,
		nextRowNum:  1,
	}
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&4095 == 0 {
			if err := checkCtx(ctx); err != nil {
				return GridTable{}, 0, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if err := p.handleToken(tok); err != nil {
			return GridTable{}, p.bytesUsed, err
		}
	}
	return finalizeGridTable(name, p.rows, p.rowNums, p.maxColSeen, p.totalRows), p.bytesUsed, nil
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
	p.cellVal.Reset()
	refCol := p.colIdx
	for _, a := range attrs {
		switch a.Name.Local {
		case "t":
			p.cType = a.Value
		case "r":
			refCol = p.applyCellRef(a.Value, refCol)
		}
	}
	p.curCol = refCol
	p.colIdx = refCol + 1
}

func (p *xlsxSheetParser) applyCellRef(rawRef string, fallbackCol int) int {
	c, r, ok := parseCellRef(rawRef)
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
	cell := decodeXLSXCell(p.cType, p.cellVal.String(), p.shared)
	if p.curCol < 0 {
		return nil
	}
	if p.curCol+1 > p.maxColSeen && (cell.Text != "" || len(p.rows) < MaxRows) {
		p.maxColSeen = p.curCol + 1
	}
	if len(p.rows) >= MaxRows || p.curCol >= MaxCols || cell.Text == "" {
		return nil
	}
	if p.curCol >= len(p.curRow) {
		next := make([]Cell, p.curCol+1)
		copy(next, p.curRow)
		p.curRow = next
	}
	p.curRow[p.curCol] = cell
	p.bytesUsed += len(cell.Text) + 4
	if p.bytesUsed > p.budgetBytes {
		return ErrOutputTooLarge
	}
	return nil
}

func (p *xlsxSheetParser) endRow() {
	if !p.inRow {
		return
	}
	p.totalRows++
	if len(p.rows) < MaxRows {
		p.rows = append(p.rows, p.curRow)
		p.rowNums = append(p.rowNums, p.curRowNum)
	}
	p.inRow = false
}

func decodeXLSXCell(cType, raw string, shared []string) Cell {
	switch cType {
	case "s":
		if idx, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && idx >= 0 && idx < len(shared) {
			return Cell{Text: shared[idx]}
		}
		return Cell{Text: raw}
	case "b":
		if strings.TrimSpace(raw) == "1" {
			return Cell{Text: "TRUE"}
		}
		return Cell{Text: "FALSE"}
	case "str", "inlineStr", "e":
		return Cell{Text: raw}
	default:
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return Cell{}
		}
		if _, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return Cell{Text: trimmed, Numeric: true}
		}
		return Cell{Text: raw}
	}
}
