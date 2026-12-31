// office.go 实现纯 Go OOXML 文档抽取：DOCX（含页眉页脚）与 PPTX（按页含备注）。
package doctext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	docxHeaderFooterRe = regexp.MustCompile(`^word/(header|footer)(\d*)\.xml$`)
	pptxSlideRe        = regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)
	naturalNumRe       = regexp.MustCompile(`\d+`)
)

func openZipBytes(raw []byte) (*zip.Reader, map[string]*zip.File, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, err
	}
	byName := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		byName[f.Name] = f
	}
	return zr, byName, nil
}

func extractDOCX(raw []byte) (*Result, error) {
	zr, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	var headers, footers []string
	for _, f := range zr.File {
		if m := docxHeaderFooterRe.FindStringSubmatch(f.Name); len(m) == 3 {
			if m[1] == "header" {
				headers = append(headers, f.Name)
			} else {
				footers = append(footers, f.Name)
			}
		}
	}
	sortNaturalNames(headers)
	sortNaturalNames(footers)

	var parts []string
	totalChars := 0
	appendPart := func(name string) {
		if totalChars >= MaxChars+4096 {
			return
		}
		f, ok := byName[name]
		if !ok {
			return
		}
		data, err := budget.readEntry(f, 16*1024*1024)
		if err != nil {
			return
		}
		if text := TidyText(extractOOXMLText(data)); text != "" {
			parts = append(parts, text)
			totalChars += len([]rune(text))
		}
	}
	for _, h := range headers {
		appendPart(h)
	}
	appendPart("word/document.xml")
	for _, f := range footers {
		appendPart(f)
	}
	return finalizeResult(strings.Join(parts, "\n\n"), 0), nil
}

func extractPPTX(raw []byte) (*Result, error) {
	zr, byName, err := openZipBytes(raw)
	if err != nil {
		return nil, err
	}
	budget := newZipBudget()
	type slideEntry struct {
		num  int
		name string
	}
	var slides []slideEntry
	for _, f := range zr.File {
		if m := pptxSlideRe.FindStringSubmatch(f.Name); len(m) == 2 {
			num, _ := strconv.Atoi(m[1])
			slides = append(slides, slideEntry{num: num, name: f.Name})
		}
	}
	// 文件序号是创建顺序，用户调过页之后和放映顺序不同；没列进顺序表的页排在最后，不丢内容。
	order := pptxSlideOrder(byName, budget)
	sort.Slice(slides, func(i, j int) bool {
		a, aListed := order[slides[i].name]
		b, bListed := order[slides[j].name]
		if aListed && bListed {
			return a < b
		}
		if aListed != bListed {
			return aListed
		}
		return slides[i].num < slides[j].num
	})

	var sections []string
	totalChars := 0
	for idx, sl := range slides {
		if totalChars >= MaxChars+4096 {
			break
		}
		data, err := budget.readEntry(byName[sl.name], 8*1024*1024)
		if err != nil {
			continue
		}
		body := TidyText(extractOOXMLText(data))
		notes := extractPPTXSlideNotes(byName, sl.num, budget)
		var sec strings.Builder
		fmt.Fprintf(&sec, "## 第 %d 页", idx+1)
		if body != "" {
			sec.WriteByte('\n')
			sec.WriteString(body)
		}
		if notes != "" {
			sec.WriteString("\n（备注）")
			sec.WriteString(notes)
		}
		if body != "" || notes != "" {
			s := sec.String()
			sections = append(sections, s)
			totalChars += len([]rune(s))
		}
	}
	return finalizeResult(strings.Join(sections, "\n\n"), len(slides)), nil
}

// pptxSlideOrder 按 presentation.xml 的放映顺序返回「幻灯片路径 -> 次序」；读不到时返回空表。
func pptxSlideOrder(byName map[string]*zip.File, budget *zipBudget) map[string]int {
	order := map[string]int{}
	read := func(name string) []byte {
		f, ok := byName[name]
		if !ok {
			return nil
		}
		data, err := budget.readEntry(f, 4*1024*1024)
		if err != nil {
			return nil
		}
		return data
	}
	targets := map[string]string{}
	eachXMLStart(read("ppt/_rels/presentation.xml.rels"), "Relationship", func(attrs []xml.Attr) {
		targets[xmlAttr(attrs, "Id")] = xmlAttr(attrs, "Target")
	})
	eachXMLStart(read("ppt/presentation.xml"), "sldId", func(attrs []xml.Attr) {
		var relID string
		for _, a := range attrs {
			// 同一元素上还有不带命名空间的数字 id，只认关系命名空间里的那个。
			if a.Name.Local == "id" && a.Name.Space != "" {
				relID = a.Value
			}
		}
		target := targets[relID]
		if target == "" {
			return
		}
		name := strings.TrimPrefix(path.Clean(target), "/")
		if !strings.HasPrefix(target, "/") {
			name = path.Join("ppt", target)
		}
		if _, dup := order[name]; !dup {
			order[name] = len(order)
		}
	})
	return order
}

func eachXMLStart(data []byte, local string, visit func(attrs []xml.Attr)) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == local {
			visit(se.Attr)
		}
	}
}

func xmlAttr(attrs []xml.Attr, local string) string {
	for _, a := range attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func extractPPTXSlideNotes(byName map[string]*zip.File, slideNum int, budget *zipBudget) string {
	relsName := fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", slideNum)
	target := fmt.Sprintf("ppt/notesSlides/notesSlide%d.xml", slideNum)
	if rf, ok := byName[relsName]; ok {
		if data, err := budget.readEntry(rf, 1024*1024); err == nil {
			if relTarget := findRelTarget(data, "notesSlide"); relTarget != "" {
				target = path.Clean(path.Join("ppt/slides", relTarget))
			}
		}
	}
	nf, ok := byName[target]
	if !ok {
		return ""
	}
	data, err := budget.readEntry(nf, 4*1024*1024)
	if err != nil {
		return ""
	}
	return TidyText(extractOOXMLText(data))
}

func extractOOXMLText(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var b strings.Builder
	inText := false
	skipDepth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			// 跳过修订删除块（<w:del>）与兼容性回退块（<mc:Fallback>），避免已删内容或 Choice/Fallback 重复文本混入正文。
			if t.Name.Local == "del" || t.Name.Local == "Fallback" {
				skipDepth = 1
				continue
			}
			switch t.Name.Local {
			case "oMath", "oMathPara":
				b.WriteString(readMathText(dec, t.Name.Local))
			case "t":
				inText = true
			case "tab":
				b.WriteByte('\t')
			case "br", "cr":
				b.WriteByte('\n')
			}
		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			switch t.Name.Local {
			case "t":
				inText = false
			case "p", "tr":
				b.WriteByte('\n')
			case "tc":
				b.WriteByte('\t')
			}
		case xml.CharData:
			if skipDepth == 0 && inText {
				b.Write(t)
			}
		}
	}
	return b.String()
}

func findRelTarget(relsXML []byte, typeContains string) string {
	dec := xml.NewDecoder(bytes.NewReader(relsXML))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		var typ, target string
		for _, a := range se.Attr {
			if a.Name.Local == "Type" {
				typ = a.Value
			} else if a.Name.Local == "Target" {
				target = a.Value
			}
		}
		if strings.Contains(typ, typeContains) && target != "" {
			return target
		}
	}
	return ""
}

func sortNaturalNames(names []string) {
	sort.Slice(names, func(i, j int) bool {
		ni, _ := strconv.Atoi(naturalNumRe.FindString(names[i]))
		nj, _ := strconv.Atoi(naturalNumRe.FindString(names[j]))
		if ni != nj {
			return ni < nj
		}
		return names[i] < names[j]
	})
}
