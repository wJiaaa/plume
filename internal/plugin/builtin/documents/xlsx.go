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
	var (
		out      []string
		cur      strings.Builder
		inSI     bool
		inT      bool
		inRPh    bool
		tokCount int
	)
	for {
		tokCount++
		if tokCount&4095 == 0 {
			if err := checkCtx(ctx); err != nil {
				return nil, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "rPh":
				inRPh = true
			case "t":
				if inSI && !inRPh {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "rPh":
				inRPh = false
			case "si":
				if inSI {
					out = append(out, cur.String())
					inSI = false
					if len(out) >= 300_000 {
						return out, nil
					}
				}
			}
		case xml.CharData:
			if inSI && inT && !inRPh {
				cur.Write(t)
			}
		}
	}
	return out, nil
}

func parseXLSXWorkbookSheets(ctx context.Context, za *zipArchive) ([]xlsxSheetRef, error) {
	relTargets := map[string]string{}
	if data, err := za.readEntry("xl/_rels/workbook.xml.rels", 2*1024*1024); err == nil {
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
			var id, target string
			for _, a := range se.Attr {
				if a.Name.Local == "Id" {
					id = a.Value
				} else if a.Name.Local == "Target" {
					target = a.Value
				}
			}
			if id != "" && target != "" {
				relTargets[id] = resolveOOXMLTarget("xl", target)
			}
		}
	}
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	var sheets []xlsxSheetRef
	if data, err := za.readEntry("xl/workbook.xml", 4*1024*1024); err == nil {
		dec := xml.NewDecoder(bytes.NewReader(data))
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
			var name, rid string
			for _, a := range se.Attr {
				if a.Name.Local == "name" {
					name = a.Value
				} else if a.Name.Local == "id" {
					rid = a.Value
				}
			}
			p := relTargets[rid]
			if p == "" {
				p = fmt.Sprintf("xl/worksheets/sheet%d.xml", idx)
			}
			if name == "" {
				name = fmt.Sprintf("Sheet%d", idx)
			}
			sheets = append(sheets, xlsxSheetRef{name: name, path: p})
		}
	}
	return sheets, nil
}

func parseXLSXSheet(ctx context.Context, name string, data []byte, shared []string, budgetBytes int) (GridTable, int, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		rows       [][]Cell
		rowNums    []int
		curRow     []Cell
		curRowNum  int
		nextRowNum = 1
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
		tokCnt  int
	)

	for {
		tokCnt++
		if tokCnt&4095 == 0 {
			if err := checkCtx(ctx); err != nil {
				return GridTable{}, 0, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				inRow = true
				curRowNum = nextRowNum
				for _, a := range t.Attr {
					if a.Name.Local == "r" {
						if r, err := strconv.Atoi(a.Value); err == nil && r > 0 {
							curRowNum = r
						}
					}
				}
				nextRowNum = curRowNum + 1
				colIdx = 0
				curRow = nil
			case "c":
				if inRow {
					inCell = true
					cType = ""
					cellVal.Reset()
					refCol := colIdx
					for _, a := range t.Attr {
						if a.Name.Local == "t" {
							cType = a.Value
						} else if a.Name.Local == "r" {
							if c, r, ok := parseCellRef(a.Value); ok {
								refCol = c
								if r > 0 {
									curRowNum = r
								}
							}
						}
					}
					curCol = refCol
					colIdx = refCol + 1
				}
			case "v":
				if inCell {
					inV = true
				}
			case "t":
				if inCell {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "t":
				inT = false
			case "c":
				if inCell {
					cell := decodeXLSXCell(cType, cellVal.String(), shared)
					if curCol >= 0 {
						if curCol+1 > maxColSeen && (cell.Text != "" || len(rows) < MaxRows) {
							if curCol+1 > maxColSeen {
								maxColSeen = curCol + 1
							}
						}
						if len(rows) < MaxRows && curCol < MaxCols && cell.Text != "" {
							if curCol >= len(curRow) {
								next := make([]Cell, curCol+1)
								copy(next, curRow)
								curRow = next
							}
							curRow[curCol] = cell
							bytesUsed += len(cell.Text) + 4
							if bytesUsed > budgetBytes {
								return GridTable{}, bytesUsed, ErrOutputTooLarge
							}
						}
					}
					inCell = false
				}
			case "row":
				if inRow {
					totalRows++
					if len(rows) < MaxRows {
						rows = append(rows, curRow)
						rowNums = append(rowNums, curRowNum)
					}
					inRow = false
				}
			}
		case xml.CharData:
			if inV || inT {
				cellVal.Write(t)
			}
		}
	}
	return finalizeGridTable(name, rows, rowNums, maxColSeen, totalRows), bytesUsed, nil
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
