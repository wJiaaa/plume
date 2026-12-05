// ods.go 实现纯 Go 流式 OpenDocument 电子表格（.ods）解析：防重复空行空列膨胀、保留 A..BL 与数字右对齐标记。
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

func parseODS(ctx context.Context, raw []byte) (*Preview, error) {
	za, err := openZipSafe(ctx, raw)
	if err != nil {
		return nil, err
	}
	if err := checkCtx(ctx); err != nil {
		return nil, err
	}
	data, err := za.readEntry("content.xml", 24*1024*1024)
	if err != nil {
		return nil, errors.New("未在 ODS 文档中找到 content.xml")
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		tables          []GridTable
		totalTables     int
		truncatedTables bool
		outBytes        int

		inTable    bool
		skipTable  bool
		sheetName  string
		rows       [][]Cell
		rowNums    []int
		maxColSeen int
		totalRows  int
		nextRowNum int

		inRow       bool
		repeatRows  int
		curRow      []Cell
		curRowCols  int
		rowHasValue bool

		inCell      bool
		inP         bool
		repeatCols  int
		cellNumeric bool
		cellVal     strings.Builder
		tokCnt      int
	)

	for {
		tokCnt++
		if tokCnt&4095 == 0 {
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
			case "table":
				inTable = true
				totalTables++
				if len(tables) >= MaxSheets {
					truncatedTables = true
					skipTable = true
					continue
				}
				skipTable = false
				sheetName = fmt.Sprintf("Sheet%d", totalTables)
				for _, a := range t.Attr {
					if a.Name.Local == "name" && strings.TrimSpace(a.Value) != "" {
						sheetName = a.Value
					}
				}
				rows = nil
				rowNums = nil
				maxColSeen = 0
				totalRows = 0
				nextRowNum = 1
			case "table-row":
				if inTable && !skipTable {
					inRow = true
					repeatRows = 1
					curRow = nil
					curRowCols = 0
					rowHasValue = false
					for _, a := range t.Attr {
						if a.Name.Local == "number-rows-repeated" {
							if n, err := strconv.Atoi(a.Value); err == nil && n > 1 {
								repeatRows = n
							}
						}
					}
				}
			case "table-cell", "covered-table-cell":
				if inRow && !skipTable {
					inCell = true
					cellVal.Reset()
					repeatCols = 1
					cellNumeric = false
					for _, a := range t.Attr {
						switch a.Name.Local {
						case "number-columns-repeated":
							if n, err := strconv.Atoi(a.Value); err == nil && n > 1 {
								repeatCols = n
							}
						case "value-type":
							switch a.Value {
							case "float", "currency", "percentage":
								cellNumeric = true
							}
						}
					}
				}
			case "p":
				if inCell {
					if cellVal.Len() > 0 {
						cellVal.WriteByte('\n')
					}
					inP = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p":
				inP = false
			case "table-cell", "covered-table-cell":
				if inCell {
					val := strings.TrimSpace(cellVal.String())
					// 忽略表格尾部成千上万个重复空单元格，避免生成无意义空列。
					if val == "" && repeatCols > 64 {
						curRowCols += min(repeatCols, MaxCols+1)
						inCell = false
						continue
					}
					if val != "" {
						rowHasValue = true
					}
					cell := Cell{Text: val, Numeric: cellNumeric && val != ""}
					if cell.Text != "" && !cell.Numeric {
						if _, err := strconv.ParseFloat(cell.Text, 64); err == nil {
							cell.Numeric = true
						}
					}
					rep := min(repeatCols, MaxCols+1)
					for k := 0; k < rep; k++ {
						col := curRowCols
						curRowCols++
						if val != "" && col+1 > maxColSeen {
							maxColSeen = col + 1
						}
						if len(rows) < MaxRows && col < MaxCols && val != "" {
							if col >= len(curRow) {
								next := make([]Cell, col+1)
								copy(next, curRow)
								curRow = next
							}
							curRow[col] = cell
							outBytes += len(cell.Text) + 4
							if outBytes > MaxOutputBytes {
								return nil, ErrOutputTooLarge
							}
						}
					}
					inCell = false
				}
			case "table-row":
				if inRow && !skipTable {
					// 忽略工作表末尾超大重复空行（如 LibreOffice 常见的 1048576 尾空行）。
					if !rowHasValue && repeatRows > 64 {
						inRow = false
						continue
					}
					effectiveRepeat := repeatRows
					if !rowHasValue && effectiveRepeat > 16 {
						effectiveRepeat = 16
					}
					rowBytes := 4
					for _, c := range curRow {
						rowBytes += len(c.Text) + 4
					}
					if rem := MaxRows - len(rows); rem > 0 {
						emit := min(effectiveRepeat, rem)
						for k := 0; k < emit; k++ {
							if k&63 == 0 {
								if err := checkCtx(ctx); err != nil {
									return nil, err
								}
							}
							if k > 0 {
								outBytes += rowBytes
								if outBytes > MaxOutputBytes {
									return nil, ErrOutputTooLarge
								}
							}
							rowCopy := make([]Cell, len(curRow))
							copy(rowCopy, curRow)
							rows = append(rows, rowCopy)
							rowNums = append(rowNums, nextRowNum)
							totalRows++
							nextRowNum++
						}
						effectiveRepeat -= emit
					}
					// 超出 MaxRows 后的重复行直接算术累加并退出，绝不执行亿级空转循环。
					if effectiveRepeat > 0 {
						const maxCountCap = 1_000_000_000
						if totalRows < maxCountCap {
							add := min(effectiveRepeat, maxCountCap-totalRows)
							totalRows += add
							nextRowNum += add
						}
					}
					inRow = false
				}
			case "table":
				if inTable {
					if !skipTable {
						tables = append(tables, finalizeGridTable(sheetName, rows, rowNums, maxColSeen, totalRows))
					}
					inTable = false
					skipTable = false
				}
			}
		case xml.CharData:
			if inCell && inP {
				if cellVal.Len()+len(t) > MaxOutputBytes {
					return nil, ErrOutputTooLarge
				}
				cellVal.Write(t)
			}
		}
	}

	if len(tables) == 0 {
		return nil, errors.New("未在 ODS 文档中找到有效工作表")
	}
	return &Preview{
		Kind:            KindGrid,
		Tables:          tables,
		TotalTables:     totalTables,
		TruncatedTables: truncatedTables,
	}, nil
}
