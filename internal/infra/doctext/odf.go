// odf.go 实现纯 Go OpenDocument（ODT / ODP / ODS）文字层与工作表抽取。
package doctext

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

type odpExtractor struct {
	sections []string
	bodyBuf  strings.Builder
	notesBuf strings.Builder
	inPage   bool
	inNotes  bool
	inPara   bool
	pageNum  int
}

type odsExtractor struct {
	sections     []string
	totalChars   int
	sc           sheetCollector
	curRow       []string
	cellBuf      strings.Builder
	sheetName    string
	formula      string
	nextRow      int // 当前行在原表里的行号
	repeatRows   int
	repeatCols   int
	pendingEmpty int
	inTable      bool
	inRow        bool
	inCell       bool
	inP          bool
	stopped      bool
}

func extractODT(raw []byte) (*Result, error) {
	_, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	var parts []string
	if sf, ok := byName["styles.xml"]; ok {
		if data, err := budget.readEntry(sf, 8*1024*1024); err == nil {
			if hdr := TidyText(extractODFHeaderFooterText(data)); hdr != "" {
				parts = append(parts, hdr)
			}
		}
	}
	if cf, ok := byName["content.xml"]; ok {
		if data, err := budget.readEntry(cf, 16*1024*1024); err == nil {
			if body := TidyText(extractODFText(data)); body != "" {
				parts = append(parts, body)
			}
		}
	}
	return finalizeResult(strings.Join(parts, "\n\n"), 0), nil
}

func extractODP(raw []byte) (*Result, error) {
	_, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	cf, ok := byName["content.xml"]
	if !ok {
		return finalizeResult("", 0), nil
	}
	data, err := budget.readEntry(cf, 16*1024*1024)
	if err != nil {
		return nil, err
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	ex := &odpExtractor{}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		ex.handleToken(tok)
	}
	return finalizeResult(strings.Join(ex.sections, "\n\n"), ex.pageNum), nil
}

func (e *odpExtractor) handleToken(tok xml.Token) {
	switch t := tok.(type) {
	case xml.StartElement:
		e.onStart(t.Name.Local)
	case xml.EndElement:
		e.onEnd(t.Name.Local)
	case xml.CharData:
		if e.inPage && e.inPara {
			writeODPTarget(&e.bodyBuf, &e.notesBuf, e.inNotes, string(t))
		}
	}
}

func (e *odpExtractor) onStart(local string) {
	switch local {
	case "page":
		e.inPage = true
		e.pageNum++
		e.bodyBuf.Reset()
		e.notesBuf.Reset()
	case "notes":
		e.inNotes = true
	case "p", "h":
		e.inPara = true
	case "tab":
		if e.inPara {
			writeODPTarget(&e.bodyBuf, &e.notesBuf, e.inNotes, "\t")
		}
	case "line-break":
		if e.inPara {
			writeODPTarget(&e.bodyBuf, &e.notesBuf, e.inNotes, "\n")
		}
	}
}

func (e *odpExtractor) onEnd(local string) {
	switch local {
	case "p", "h":
		if e.inPara {
			writeODPTarget(&e.bodyBuf, &e.notesBuf, e.inNotes, "\n")
			e.inPara = false
		}
	case "notes":
		e.inNotes = false
	case "page":
		e.finishPage()
	}
}

func (e *odpExtractor) finishPage() {
	if !e.inPage {
		return
	}
	e.inPage = false
	body := TidyText(e.bodyBuf.String())
	notes := TidyText(e.notesBuf.String())
	if body == "" && notes == "" {
		return
	}
	var sec strings.Builder
	fmt.Fprintf(&sec, "## 第 %d 页", e.pageNum)
	if body != "" {
		sec.WriteByte('\n')
		sec.WriteString(body)
	}
	if notes != "" {
		sec.WriteString("\n（备注）")
		sec.WriteString(notes)
	}
	e.sections = append(e.sections, sec.String())
}

func extractODS(raw []byte) (*Result, error) {
	_, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	cf, ok := byName["content.xml"]
	if !ok {
		return finalizeResult("", 0), nil
	}
	data, err := budget.readEntry(cf, 16*1024*1024)
	if err != nil {
		return nil, err
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	ex := &odsExtractor{repeatCols: 1}
	for ex.totalChars < maxSheetOutputChars && !ex.stopped {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		ex.handleToken(tok)
	}
	return finalizeResult(strings.Join(ex.sections, "\n\n"), len(ex.sections)), nil
}

func (e *odsExtractor) handleToken(tok xml.Token) {
	switch t := tok.(type) {
	case xml.StartElement:
		e.onStart(t)
	case xml.EndElement:
		e.onEnd(t.Name.Local)
	case xml.CharData:
		if e.inCell && e.inP {
			e.cellBuf.Write(t)
		}
	}
}

func (e *odsExtractor) onStart(se xml.StartElement) {
	switch se.Name.Local {
	case "table":
		e.startTable(se.Attr)
	case "table-row":
		if e.inTable {
			e.inRow = true
			e.curRow = nil
			e.pendingEmpty = 0
			e.repeatRows = parseODSRepeat(se.Attr, "number-rows-repeated", maxODSRepeatRows)
		}
	case "table-cell":
		e.startCell(se.Attr)
	case "covered-table-cell":
		if e.inRow {
			e.pendingEmpty = min(e.pendingEmpty+parseODSRepeat(se.Attr, "number-columns-repeated", 2048), 2048)
		}
	case "p":
		if e.inCell {
			e.inP = true
		}
	}
}

func (e *odsExtractor) onEnd(local string) {
	switch local {
	case "p":
		e.inP = false
	case "table-cell":
		e.endCell()
	case "table-row":
		e.endRow()
	case "table":
		e.endTable()
	}
}

func (e *odsExtractor) startTable(attrs []xml.Attr) {
	e.inTable = true
	e.sc = sheetCollector{}
	e.sheetName = "Sheet"
	e.nextRow = 1
	for _, a := range attrs {
		if a.Name.Local == "name" && a.Value != "" {
			e.sheetName = a.Value
		}
	}
}

// maxODSRepeatRows 是一次重复行数的上限，等于 ODS 表格的最大行数。
const maxODSRepeatRows = 1 << 20

func parseODSRepeat(attrs []xml.Attr, local string, limit int) int {
	if n, err := strconv.Atoi(xmlAttr(attrs, local)); err == nil && n > 1 {
		return min(n, limit)
	}
	return 1
}

func (e *odsExtractor) startCell(attrs []xml.Attr) {
	if !e.inRow {
		return
	}
	e.inCell = true
	e.cellBuf.Reset()
	e.repeatCols = parseODSRepeat(attrs, "number-columns-repeated", 2048)
	e.formula = ODFFormulaText(attrs)
}

func (e *odsExtractor) endCell() {
	if !e.inCell {
		return
	}
	e.inCell = false
	val := strings.TrimSpace(e.cellBuf.String())
	if val == "" {
		val = e.formula
	}
	if val == "" {
		// 延迟累加空列计数，仅在后续出现非空单元格时回填，既保住行中列对齐又丢弃行尾 LibreOffice 大片填充空列。
		e.pendingEmpty = min(e.pendingEmpty+e.repeatCols, 2048)
		return
	}
	for e.pendingEmpty > 0 && len(e.curRow) < 2048 {
		e.curRow = append(e.curRow, "")
		e.pendingEmpty--
	}
	e.pendingEmpty = 0
	for k := 0; k < e.repeatCols && len(e.curRow) < 2048; k++ {
		e.curRow = append(e.curRow, val)
	}
}

func (e *odsExtractor) endRow() {
	if !e.inRow {
		return
	}
	e.inRow = false
	e.pendingEmpty = 0
	first := e.nextRow
	e.nextRow += e.repeatRows
	if len(e.curRow) == 0 {
		return
	}
	for k := range e.repeatRows {
		if !appendODSRowWithLimit(&e.sc, first+k, e.curRow) {
			e.flushSection()
			e.stopped = true
			return
		}
	}
}

func (e *odsExtractor) endTable() {
	if !e.inTable {
		return
	}
	e.flushSection()
	e.inTable = false
}

func (e *odsExtractor) flushSection() {
	csvBody := e.sc.CSV()
	if csvBody == "" {
		return
	}
	sec := fmt.Sprintf("## %s\n%s", e.sheetName, csvBody)
	e.sections = append(e.sections, sec)
	e.totalChars += len(sec)
}

func writeODPTarget(body, notes *strings.Builder, inNotes bool, s string) {
	if inNotes {
		notes.WriteString(s)
	} else {
		body.WriteString(s)
	}
}

func extractODFText(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var b strings.Builder
	inPara := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		inPara = stepODFTextToken(&b, inPara, tok)
	}
	return b.String()
}

func stepODFTextToken(b *strings.Builder, inPara bool, tok xml.Token) bool {
	switch t := tok.(type) {
	case xml.StartElement:
		return stepODFTextStart(b, inPara, t.Name.Local)
	case xml.EndElement:
		if t.Name.Local == "p" || t.Name.Local == "h" {
			b.WriteByte('\n')
			return false
		}
	case xml.CharData:
		if inPara {
			b.Write(t)
		}
	}
	return inPara
}

func stepODFTextStart(b *strings.Builder, inPara bool, local string) bool {
	switch local {
	case "p", "h":
		return true
	case "tab":
		if inPara {
			b.WriteByte('\t')
		}
	case "line-break":
		if inPara {
			b.WriteByte('\n')
		}
	}
	return inPara
}

func extractODFHeaderFooterText(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var b strings.Builder
	inHF, inPara := false, false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		inHF, inPara = stepODFHeaderFooterToken(&b, inHF, inPara, tok)
	}
	return b.String()
}

func stepODFHeaderFooterToken(b *strings.Builder, inHF, inPara bool, tok xml.Token) (bool, bool) {
	switch t := tok.(type) {
	case xml.StartElement:
		return stepODFHeaderFooterStart(inHF, inPara, t.Name.Local)
	case xml.EndElement:
		return stepODFHeaderFooterEnd(b, inHF, inPara, t.Name.Local)
	case xml.CharData:
		if inHF && inPara {
			b.Write(t)
		}
	}
	return inHF, inPara
}

func stepODFHeaderFooterStart(inHF, inPara bool, local string) (bool, bool) {
	switch local {
	case "header", "footer", "header-left", "footer-left":
		return true, inPara
	case "p", "h":
		if inHF {
			return inHF, true
		}
	}
	return inHF, inPara
}

func stepODFHeaderFooterEnd(b *strings.Builder, inHF, inPara bool, local string) (bool, bool) {
	switch local {
	case "header", "footer", "header-left", "footer-left":
		return false, false
	case "p", "h":
		if inPara {
			b.WriteByte('\n')
			return inHF, false
		}
	}
	return inHF, inPara
}
