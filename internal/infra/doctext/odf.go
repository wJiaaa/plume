// odf.go 实现纯 Go OpenDocument（ODT / ODP / ODS）文字层与工作表抽取。
package doctext

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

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
	var sections []string
	var bodyBuf, notesBuf strings.Builder
	inPage, inNotes, inPara := false, false, false
	pageNum := 0

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "page":
				inPage = true
				pageNum++
				bodyBuf.Reset()
				notesBuf.Reset()
			case "notes":
				inNotes = true
			case "p", "h":
				inPara = true
			case "tab":
				if inPara {
					writeODPTarget(&bodyBuf, &notesBuf, inNotes, "\t")
				}
			case "line-break":
				if inPara {
					writeODPTarget(&bodyBuf, &notesBuf, inNotes, "\n")
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p", "h":
				if inPara {
					writeODPTarget(&bodyBuf, &notesBuf, inNotes, "\n")
					inPara = false
				}
			case "notes":
				inNotes = false
			case "page":
				if inPage {
					body := TidyText(bodyBuf.String())
					notes := TidyText(notesBuf.String())
					var sec strings.Builder
					fmt.Fprintf(&sec, "## 第 %d 页", pageNum)
					if body != "" {
						sec.WriteByte('\n')
						sec.WriteString(body)
					}
					if notes != "" {
						sec.WriteString("\n（备注）")
						sec.WriteString(notes)
					}
					if body != "" || notes != "" {
						sections = append(sections, sec.String())
					}
					inPage = false
				}
			}
		case xml.CharData:
			if inPage && inPara {
				writeODPTarget(&bodyBuf, &notesBuf, inNotes, string(t))
			}
		}
	}
	return finalizeResult(strings.Join(sections, "\n\n"), pageNum), nil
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
	var sections []string
	totalChars := 0
	var sc sheetCollector
	var curRow []string
	var cellBuf strings.Builder
	sheetName := ""
	repeatCols := 1
	inTable, inRow, inCell, inP := false, false, false, false

	for totalChars < maxSheetOutputChars {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "table":
				inTable = true
				sc = sheetCollector{}
				sheetName = "Sheet"
				for _, a := range t.Attr {
					if a.Name.Local == "name" && a.Value != "" {
						sheetName = a.Value
					}
				}
			case "table-row":
				if inTable {
					inRow = true
					curRow = nil
				}
			case "table-cell":
				if inRow {
					inCell = true
					cellBuf.Reset()
					repeatCols = 1
					for _, a := range t.Attr {
						if a.Name.Local == "number-columns-repeated" {
							if n, err := strconv.Atoi(a.Value); err == nil && n > 1 && n <= 256 {
								repeatCols = n
							}
						}
					}
				}
			case "p":
				if inCell {
					inP = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p":
				inP = false
			case "table-cell":
				if inCell {
					val := strings.TrimSpace(cellBuf.String())
					if val != "" || repeatCols <= 16 {
						for k := 0; k < repeatCols && len(curRow) < 2048; k++ {
							curRow = append(curRow, val)
						}
					}
					inCell = false
				}
			case "table-row":
				if inRow {
					if !appendODSRowWithLimit(&sc, curRow) {
						if csvBody := sc.CSV(); csvBody != "" {
							sec := fmt.Sprintf("## %s\n%s", sheetName, csvBody)
							sections = append(sections, sec)
							totalChars += len(sec)
						}
						return finalizeResult(strings.Join(sections, "\n\n"), len(sections)), nil
					}
				}
				inRow = false
			case "table":
				if inTable {
					if csvBody := sc.CSV(); csvBody != "" {
						sec := fmt.Sprintf("## %s\n%s", sheetName, csvBody)
						sections = append(sections, sec)
						totalChars += len(sec)
					}
					inTable = false
				}
			}
		case xml.CharData:
			if inCell && inP {
				cellBuf.Write(t)
			}
		}
	}
	return finalizeResult(strings.Join(sections, "\n\n"), len(sections)), nil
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
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p", "h":
				inPara = true
			case "tab":
				if inPara {
					b.WriteByte('\t')
				}
			case "line-break":
				if inPara {
					b.WriteByte('\n')
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p", "h":
				b.WriteByte('\n')
				inPara = false
			}
		case xml.CharData:
			if inPara {
				b.Write(t)
			}
		}
	}
	return b.String()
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
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "header", "footer", "header-left", "footer-left":
				inHF = true
			case "p", "h":
				if inHF {
					inPara = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "header", "footer", "header-left", "footer-left":
				inHF = false
				inPara = false
			case "p", "h":
				if inPara {
					b.WriteByte('\n')
					inPara = false
				}
			}
		case xml.CharData:
			if inHF && inPara {
				b.Write(t)
			}
		}
	}
	return b.String()
}
