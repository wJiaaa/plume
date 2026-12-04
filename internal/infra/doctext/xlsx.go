// xlsx.go 实现纯 Go XLSX/XLSM 工作表 CSV 抽取、ZIP 类压缩包清单列举及通用 CSV 编码辅助。
package doctext

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"path"
	"strconv"
	"strings"
)

type xlsxSheetRef struct {
	name string
	path string
}

func extractXLSX(raw []byte) (*Result, error) {
	_, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	shared := parseXLSXSharedStrings(byName["xl/sharedStrings.xml"], budget)
	sheets := parseXLSXWorkbookSheets(byName, budget)
	var sections []string
	totalChars := 0
	for _, sh := range sheets {
		if totalChars >= MaxChars+4096 {
			break
		}
		f, ok := byName[sh.path]
		if !ok {
			continue
		}
		data, err := budget.readEntry(f, 16*1024*1024)
		if err != nil {
			continue
		}
		if csvBody := parseXLSXSheetCSV(data, shared); csvBody != "" {
			sec := fmt.Sprintf("## %s\n%s", sh.name, csvBody)
			sections = append(sections, sec)
			totalChars += len([]rune(sec))
		}
	}
	return finalizeResult(strings.Join(sections, "\n\n"), len(sheets)), nil
}

func parseXLSXSharedStrings(f *zip.File, budget *zipBudget) []string {
	if f == nil {
		return nil
	}
	data, err := budget.readEntry(f, 16*1024*1024)
	if err != nil {
		return nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var out []string
	var cur strings.Builder
	inSI, inT := false, false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "si" {
				inSI = true
				cur.Reset()
			} else if t.Name.Local == "t" && inSI {
				inT = true
			}
		case xml.EndElement:
			if t.Name.Local == "t" {
				inT = false
			} else if t.Name.Local == "si" && inSI {
				out = append(out, cur.String())
				inSI = false
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		}
	}
	return out
}

func parseXLSXWorkbookSheets(byName map[string]*zip.File, budget *zipBudget) []xlsxSheetRef {
	relTargets := map[string]string{}
	if rf, ok := byName["xl/_rels/workbook.xml.rels"]; ok {
		if data, err := budget.readEntry(rf, 2*1024*1024); err == nil {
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
					clean := strings.TrimPrefix(path.Clean(path.Join("xl", strings.TrimPrefix(target, "/"))), "/")
					if strings.HasPrefix(target, "/xl/") {
						clean = strings.TrimPrefix(target, "/")
					}
					relTargets[id] = clean
				}
			}
		}
	}
	var sheets []xlsxSheetRef
	if wf, ok := byName["xl/workbook.xml"]; ok {
		if data, err := budget.readEntry(wf, 4*1024*1024); err == nil {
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
	}
	return sheets
}

func parseXLSXSheetCSV(data []byte, shared []string) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var sc sheetCollector
	var curCells []sparseCell
	var cellType string
	var cellVal strings.Builder
	inRow, inCell, inV, inT := false, false, false, false
	colIdx := 0
	curCol := 0

	for !sc.stopped {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				inRow = true
				curCells = curCells[:0]
				colIdx = 0
			case "c":
				if inRow {
					inCell = true
					cellType = ""
					cellVal.Reset()
					refCol := colIdx
					for _, a := range t.Attr {
						if a.Name.Local == "t" {
							cellType = a.Value
						} else if a.Name.Local == "r" {
							if c := parseExcelColIndex(a.Value); c >= 0 {
								refCol = c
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
					val := cellVal.String()
					if cellType == "s" {
						if idx, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && idx >= 0 && idx < len(shared) {
							val = shared[idx]
						}
					} else if cellType == "b" {
						if strings.TrimSpace(val) == "1" {
							val = "TRUE"
						} else {
							val = "FALSE"
						}
					}
					if val != "" && len(curCells) < 2048 {
						curCells = append(curCells, sparseCell{col: curCol, val: val})
					}
					inCell = false
				}
			case "row":
				if inRow {
					if !sc.AddRow(curCells) {
						return sc.CSV()
					}
				}
				inRow = false
			}
		case xml.CharData:
			if inV || inT {
				cellVal.Write(t)
			}
		}
	}
	return sc.CSV()
}

func extractZipListing(raw []byte) (*Result, error) {
	zr, _, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	var lines []string
	fileCount := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		fileCount++
		lines = append(lines, fmt.Sprintf("%s  (%s)", f.Name, formatByteSize(f.UncompressedSize64)))
	}
	header := fmt.Sprintf("共 %d 个文件", fileCount)
	if len(lines) > 0 {
		header += "\n" + strings.Join(lines, "\n")
	}
	return finalizeResult(header, 0), nil
}

func encodeCSVRows(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	for _, r := range rows {
		end := len(r)
		for end > 0 && strings.TrimSpace(r[end-1]) == "" {
			end--
		}
		if end == 0 {
			continue
		}
		_ = w.Write(r[:end])
	}
	w.Flush()
	return strings.TrimRight(buf.String(), "\n")
}

func isAllEmptyCells(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

func parseExcelColIndex(cellRef string) int {
	col := 0
	seen := false
	for i := 0; i < len(cellRef); i++ {
		ch := cellRef[i]
		if ch >= 'A' && ch <= 'Z' {
			col = col*26 + int(ch-'A'+1)
			seen = true
		} else if ch >= 'a' && ch <= 'z' {
			col = col*26 + int(ch-'a'+1)
			seen = true
		} else {
			break
		}
		// 严格遵循 Excel 最大列数上限（XFD = 16384），杜绝畸形列引用（如 ZZZZZZ1）触发 OOM。
		if col > 16384 {
			return -1
		}
	}
	if !seen {
		return -1
	}
	return col - 1
}

func formatByteSize(n uint64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
