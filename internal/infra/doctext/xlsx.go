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

type xlsxCSVParser struct {
	shared   []string
	styles   *ExcelStyleBook
	sc       sheetCollector
	curCells []sparseCell
	cellType string
	styleIdx int
	cellVal  strings.Builder
	inRow    bool
	inCell   bool
	inV      bool
	inT      bool
	inF      bool
	rPhDepth int
	colIdx   int
	curCol   int
	rowNum   int
	formulas SheetFormulas
	formula  strings.Builder
	shareID  string
}

func extractXLSX(raw []byte) (*Result, error) {
	_, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	shared := parseXLSXSharedStrings(byName["xl/sharedStrings.xml"], budget)
	sheets, date1904 := parseXLSXWorkbookMeta(byName, budget)
	styles := parseXLSXStyleBook(byName["xl/styles.xml"], date1904, budget)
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
		if csvBody := parseXLSXSheetCSV(data, shared, styles); csvBody != "" {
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
	inSI, inT, rPhDepth := false, false, 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				inT = false
				rPhDepth = 0
				cur.Reset()
			case "rPh":
				if inSI {
					rPhDepth++
				}
			case "t":
				if inSI && rPhDepth == 0 {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "rPh":
				if rPhDepth > 0 {
					rPhDepth--
				}
			case "t":
				inT = false
			case "si":
				if inSI {
					out = append(out, cur.String())
					inSI = false
					inT = false
					rPhDepth = 0
				}
			}
		case xml.CharData:
			if inSI && inT && rPhDepth == 0 {
				cur.Write(t)
			}
		}
	}
	return out
}

func parseXLSXWorkbookMeta(byName map[string]*zip.File, budget *zipBudget) ([]xlsxSheetRef, bool) {
	relTargets := parseXLSXRelTargets(byName["xl/_rels/workbook.xml.rels"], budget)
	wf := byName["xl/workbook.xml"]
	if wf == nil {
		return nil, false
	}
	data, err := budget.readEntry(wf, 4*1024*1024)
	if err != nil {
		return nil, false
	}
	return parseXLSXSheetEntriesFromData(data, relTargets), DetectWorkbookDate1904(data)
}

func parseXLSXStyleBook(sf *zip.File, date1904 bool, budget *zipBudget) *ExcelStyleBook {
	if sf == nil {
		return ParseExcelStyleBook(nil, date1904)
	}
	data, err := budget.readEntry(sf, 8*1024*1024)
	if err != nil {
		return ParseExcelStyleBook(nil, date1904)
	}
	return ParseExcelStyleBook(data, date1904)
}

func parseXLSXRelTargets(rf *zip.File, budget *zipBudget) map[string]string {
	relTargets := map[string]string{}
	if rf == nil {
		return relTargets
	}
	data, err := budget.readEntry(rf, 2*1024*1024)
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
		id, target := findXMLAttrPair(se.Attr, "Id", "Target")
		if id != "" && target != "" {
			relTargets[id] = cleanXLSXRelTarget(target)
		}
	}
	return relTargets
}

func cleanXLSXRelTarget(target string) string {
	if strings.HasPrefix(target, "/xl/") {
		return strings.TrimPrefix(target, "/")
	}
	return strings.TrimPrefix(path.Clean(path.Join("xl", strings.TrimPrefix(target, "/"))), "/")
}

func parseXLSXSheetEntriesFromData(data []byte, relTargets map[string]string) []xlsxSheetRef {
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
		name, rid := findXMLAttrPair(se.Attr, "name", "id")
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

func findXMLAttrPair(attrs []xml.Attr, keyA, keyB string) (string, string) {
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

func parseXLSXSheetCSV(data []byte, shared []string, styles *ExcelStyleBook) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	p := &xlsxCSVParser{shared: shared, styles: styles, styleIdx: -1}
	for !p.sc.stopped {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if !p.handleToken(tok) {
			return p.sc.CSV()
		}
	}
	return p.sc.CSV()
}

func (p *xlsxCSVParser) handleToken(tok xml.Token) bool {
	switch t := tok.(type) {
	case xml.StartElement:
		p.onStart(t)
	case xml.EndElement:
		return p.onEnd(t.Name.Local)
	case xml.CharData:
		if p.inV || p.inT {
			p.cellVal.Write(t)
		} else if p.inF {
			p.formula.Write(t)
		}
	}
	return true
}

func (p *xlsxCSVParser) onStart(se xml.StartElement) {
	switch se.Name.Local {
	case "row":
		p.inRow = true
		p.curCells = p.curCells[:0]
		p.colIdx = 0
		p.rowNum++
		if r, err := strconv.Atoi(xmlAttr(se.Attr, "r")); err == nil && r > 0 {
			p.rowNum = r
		}
	case "f":
		if p.inCell {
			p.inF = true
			if xmlAttr(se.Attr, "t") == "shared" {
				p.shareID = xmlAttr(se.Attr, "si")
			}
		}
	case "c":
		p.startCell(se.Attr)
	case "rPh":
		if p.inCell {
			p.rPhDepth++
		}
	case "v":
		if p.inCell {
			p.inV = true
		}
	case "t":
		if p.inCell && p.rPhDepth == 0 {
			p.inT = true
		}
	}
}

func (p *xlsxCSVParser) onEnd(local string) bool {
	switch local {
	case "rPh":
		if p.rPhDepth > 0 {
			p.rPhDepth--
		}
	case "v":
		p.inV = false
	case "f":
		p.inF = false
	case "t":
		p.inT = false
	case "c":
		p.endCell()
	case "row":
		return p.endRow()
	}
	return true
}

func (p *xlsxCSVParser) startCell(attrs []xml.Attr) {
	if !p.inRow {
		return
	}
	p.inCell = true
	p.rPhDepth = 0
	p.cellType = ""
	p.styleIdx = -1
	p.cellVal.Reset()
	p.formula.Reset()
	p.shareID = ""
	refCol := p.colIdx
	for _, a := range attrs {
		switch a.Name.Local {
		case "t":
			p.cellType = a.Value
		case "s":
			if idx, err := strconv.Atoi(strings.TrimSpace(a.Value)); err == nil && idx >= 0 {
				p.styleIdx = idx
			}
		case "r":
			if c := parseExcelColIndex(a.Value); c >= 0 {
				refCol = c
			}
		}
	}
	p.curCol = refCol
	p.colIdx = refCol + 1
}

func (p *xlsxCSVParser) endCell() {
	if !p.inCell {
		return
	}
	p.inCell = false
	val := decodeXLSXCSVCell(p.cellType, p.styleIdx, p.cellVal.String(), p.shared, p.styles)
	formula := p.formulas.Text(p.formula.String(), p.shareID, p.rowNum-1, p.curCol)
	// str 类型的空结果是算出来的空文字，不是没算过。
	if formula != "" && p.cellType != "str" && strings.TrimSpace(p.cellVal.String()) == "" {
		val = formula
	}
	if val != "" && len(p.curCells) < 2048 {
		p.curCells = append(p.curCells, sparseCell{col: p.curCol, val: val})
	}
}

func (p *xlsxCSVParser) endRow() bool {
	if !p.inRow {
		return true
	}
	p.inRow = false
	return p.sc.AddRow(p.rowNum, p.curCells)
}

func decodeXLSXCSVCell(cellType string, styleIdx int, val string, shared []string, styles *ExcelStyleBook) string {
	switch cellType {
	case "s":
		if idx, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && idx >= 0 && idx < len(shared) {
			return shared[idx]
		}
		return val
	case "b":
		if strings.TrimSpace(val) == "1" {
			return "TRUE"
		}
		return "FALSE"
	case "str", "inlineStr", "e":
		return val
	default:
		if styles != nil && styleIdx >= 0 {
			formatted, _ := styles.FormatNumber(styleIdx, val)
			return formatted
		}
		return val
	}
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
