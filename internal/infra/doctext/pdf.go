// pdf.go 实现纯 Go 零 cgo PDF 对象表解析、Flate 解压、页序遍历与逐页文字抽取入口（分词见 pdf_stream.go，排版见 pdf_layout.go）。
package doctext

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type pdfObject struct {
	dict      string
	rawStream []byte
	decoded   []byte
	tried     bool
}

// pdfDocument 是一次抽字过程的共享状态。
type pdfDocument struct {
	objs        map[int]*pdfObject
	fonts       map[int]*pdfFont
	budget      int64 // 剩余可解压字节数
	unsupported bool  // 遇到过解不开的流（不认识的压缩方式或数据损坏）
}

// stream 返回对象里解压后的流数据，解不开时返回 nil 并记下来。
func (d *pdfDocument) stream(id int) []byte {
	o := d.objs[id]
	if o == nil || len(o.rawStream) == 0 {
		return nil
	}
	if !o.tried {
		o.tried = true
		var ok bool
		o.decoded, ok = decodePDFStream(o.dict, o.rawStream, &d.budget)
		d.unsupported = d.unsupported || !ok
	}
	return o.decoded
}

var (
	pdfObjHeaderRe  = regexp.MustCompile(`(?m)(\d+)\s+(\d+)\s+obj\b`)
	pdfRefRe        = regexp.MustCompile(`(\d+)\s+\d+\s+R`)
	pdfPageTypeRe   = regexp.MustCompile(`/Type\s*/Page(?:\s|/|>|\]|$)`)
	pdfPagesTypeRe  = regexp.MustCompile(`/Type\s*/Pages\b`)
	pdfFontEntryRe  = regexp.MustCompile(`/([A-Za-z0-9_+.-]+)\s+(\d+)\s+\d+\s+R`)
	pdfToUnicodeRe  = regexp.MustCompile(`/ToUnicode\s+(\d+)\s+\d+\s+R`)
	pdfContentsArr  = regexp.MustCompile(`/Contents\s*\[([^\]]+)\]`)
	pdfContentsRef  = regexp.MustCompile(`/Contents\s+(\d+)\s+\d+\s+R`)
	pdfResourcesRef = regexp.MustCompile(`/Resources\s+(\d+)\s+\d+\s+R`)
	pdfFontDictRef  = regexp.MustCompile(`/Font\s+(\d+)\s+\d+\s+R`)
	pdfStreamRe     = regexp.MustCompile(`>>\s*stream(?:\r\n|\n|\r)?`)
	pdfIntObjectRe  = regexp.MustCompile(`^\s*(\d+)\s*endobj`)
	pdfLengthRe     = regexp.MustCompile(`/Length\s+(\d+)(?:\s+\d+\s+(R)\b)?`)
	pdfFilterRe     = regexp.MustCompile(`/Filter\s*(?:\[([^\]]*)\]|(/[A-Za-z0-9]+))`)
	pdfPredictorRe  = regexp.MustCompile(`/Predictor\s+(?:[2-9]|1\d)\b`)
	pdfXRefTypeRe   = regexp.MustCompile(`/Type\s*/XRef\b`)
	pdfFormTypeRe   = regexp.MustCompile(`/Subtype\s*/Form\b`)
	pdfShowTextRe   = regexp.MustCompile(`\bBT\b[\s\S]*?\bT[jJ]\b`)
)

// pdfPageSlack 是凑满 MaxChars 之后多读的余量，收尾时统一截断。
const pdfPageSlack = 4096

// pdfSections 收集逐页文字，每页带页码标题。
type pdfSections struct {
	pages []string
	chars int
}

func (s *pdfSections) full() bool { return s.chars >= MaxChars+pdfPageSlack }

func (s *pdfSections) add(index int, text string) {
	if cleaned := TidyText(FoldCJKRadicals(text)); cleaned != "" {
		sec := fmt.Sprintf("## 第 %d 页\n%s", index+1, cleaned)
		s.pages = append(s.pages, sec)
		s.chars += len([]rune(sec))
	}
}

// extractPDF 先用自带解析器，读不全时再交给 PDFium。
//
// 两者都读得出的文件文字一样准，而自带解析器不用启动引擎、还认得 LibreOffice 写的「真实文字」标记，所以它在前。
func extractPDF(raw []byte) (*Result, error) {
	if !bytes.Contains(raw[:min(len(raw), 1024)], []byte("%PDF-")) {
		return nil, fmt.Errorf("invalid PDF header")
	}
	res, complete, err := extractPDFBuiltin(raw)
	if complete {
		return res, nil
	}
	better, engineErr := extractPDFWithEngine(raw)
	if engineErr != nil {
		log.Printf("plume: pdf engine could not read the file: %v", engineErr)
		return res, err
	}
	if res != nil && res.Text != "" && visibleRunes(res.Text) >= visibleRunes(better.Text) {
		return res, nil
	}
	return better, nil
}

// visibleRunes 数出去掉空白后的字数，用来比较两种读法谁读到的多。
func visibleRunes(s string) (n int) {
	for _, r := range s {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}

// extractPDFBuiltin 用自带解析器抽字；complete 为 false 表示有内容没读到，值得换引擎再读一遍。
func extractPDFBuiltin(raw []byte) (res *Result, complete bool, err error) {
	doc := &pdfDocument{objs: parsePDFObjects(raw), fonts: map[int]*pdfFont{}, budget: maxArchiveUncompressedBytes}
	if len(doc.objs) == 0 {
		return nil, false, fmt.Errorf("no PDF objects found")
	}

	pageIDs := collectPDFPageOrder(doc.objs)
	if doc.encrypted(raw) {
		return &Result{Unreadable: UnreadableEncrypted, PageCount: len(pageIDs)}, false, nil
	}
	if len(pageIDs) == 0 {
		// 页面信息压在对象流里（PDF 1.5 起的写法）或文件已损坏，都不是「空文件」。
		return &Result{Unreadable: UnreadableUnsupported}, false, nil
	}

	var sections pdfSections
	for idx, pid := range pageIDs {
		if sections.full() || doc.budget <= 0 {
			break
		}
		dict := doc.objs[pid].dict
		// 一页的多段内容流是同一段指令切开存的，字体和坐标要接着用。
		content := bytes.Join(doc.pageContents(dict), []byte{'\n'})
		sections.add(idx, extractTextFromContentStream(content, doc.pageFonts(dict)))
	}

	missing := doc.unsupported || (!sections.full() && (doc.budget <= 0 || doc.hasFormText()))
	if len(sections.pages) == 0 {
		if missing {
			return &Result{Unreadable: UnreadableUnsupported, PageCount: len(pageIDs)}, false, nil
		}
		return &Result{ImageOnly: true, PageCount: len(pageIDs)}, true, nil
	}
	return finalizeResult(strings.Join(sections.pages, "\n\n"), len(pageIDs)), !missing, nil
}

// encrypted 判断文件是否加密。只看文件尾和交叉引用流，正文里写着 /Encrypt 不算。
func (d *pdfDocument) encrypted(raw []byte) bool {
	for rest := raw; ; {
		at := bytes.Index(rest, []byte("trailer"))
		if at < 0 {
			break
		}
		rest = rest[at+len("trailer"):]
		tail := rest
		if end := bytes.Index(tail, []byte("startxref")); end >= 0 {
			tail = tail[:end]
		}
		if bytes.HasPrefix(bytes.TrimSpace(tail), []byte("<<")) && bytes.Contains(tail, []byte("/Encrypt")) {
			return true
		}
	}
	for _, obj := range d.objs {
		if strings.Contains(obj.dict, "/Encrypt") && pdfXRefTypeRe.MatchString(obj.dict) {
			return true
		}
	}
	return false
}

// hasFormText 判断有没有文字画在表单对象里：自带解析器抽不出这种，也不能把它说成扫描件。
func (d *pdfDocument) hasFormText() bool {
	for id, obj := range d.objs {
		if pdfFormTypeRe.MatchString(obj.dict) && pdfShowTextRe.Match(d.stream(id)) {
			return true
		}
	}
	return false
}

func parsePDFObjects(raw []byte) map[int]*pdfObject {
	objs := map[int]*pdfObject{}
	matches := pdfObjHeaderRe.FindAllSubmatchIndex(raw, -1)
	// 流长度常写成对另一个整数对象的引用，而且那个对象排在流后面，所以先收一遍。
	ints := map[int]int{}
	for _, m := range matches {
		if v := pdfIntObjectRe.FindSubmatch(raw[m[1]:min(m[1]+32, len(raw))]); v != nil {
			ints[atoiPDF(string(raw[m[2]:m[3]]))] = atoiPDF(string(v[1]))
		}
	}
	streamEnd := 0
	for idx, m := range matches {
		id, err := strconv.Atoi(string(raw[m[2]:m[3]]))
		if err != nil || m[0] < streamEnd {
			continue // 落在上一个流数据里的「N G obj」只是碰巧长得像
		}
		bodyEnd := len(raw)
		if idx+1 < len(matches) {
			bodyEnd = matches[idx+1][0]
		}
		chunk := raw[m[1]:bodyEnd]
		at := pdfStreamRe.FindIndex(chunk)
		if endObj := bytes.Index(chunk, []byte("endobj")); endObj >= 0 && (at == nil || endObj < at[0]) {
			objs[id] = &pdfObject{dict: string(chunk[:endObj])}
			continue
		}
		if at == nil {
			objs[id] = &pdfObject{dict: string(chunk)}
			continue
		}
		obj := &pdfObject{dict: string(chunk[:at[0]+2])}
		dataStart := m[1] + at[1]
		if n, ok := pdfStreamLength(raw[dataStart:], obj.dict, ints); ok {
			obj.rawStream = raw[dataStart : dataStart+n]
			streamEnd = dataStart + n
		} else {
			// 长度对不上时才去找 endstream。前面的换行不裁：分不清是分隔符还是数据的最后一个字节，
			// 而解压和分词都不受多出来的空白影响。
			data := chunk[at[1]:]
			if end := bytes.LastIndex(data, []byte("endstream")); end >= 0 {
				data = data[:end]
			}
			obj.rawStream = data
		}
		objs[id] = obj
	}
	return objs
}

// pdfStreamLength 取 /Length 写的长度，并确认那个位置之后确实是 endstream。
func pdfStreamLength(data []byte, dict string, ints map[int]int) (int, bool) {
	m := pdfLengthRe.FindStringSubmatch(dict)
	if m == nil {
		return 0, false
	}
	n := atoiPDF(m[1])
	if m[2] != "" {
		n = ints[n]
	}
	if n <= 0 || n > len(data) {
		return 0, false
	}
	after := bytes.TrimLeft(data[n:min(n+32, len(data))], "\r\n\t \x00")
	return n, bytes.HasPrefix(after, []byte("endstream"))
}

// decodePDFStream 解压流数据。解到一半出错时保留已经解出的部分；不认识的压缩方式返回 false，不把原始数据当文字往下传。
func decodePDFStream(dict string, data []byte, budget *int64) ([]byte, bool) {
	if strings.Contains(dict, "/Filter") {
		m := pdfFilterRe.FindStringSubmatch(dict)
		if m == nil {
			return nil, false
		}
		switch strings.TrimSpace(m[1] + m[2]) {
		case "":
			return data, true
		case "/FlateDecode", "/Fl":
		default:
			return nil, false
		}
		if pdfPredictorRe.MatchString(dict) {
			return nil, false
		}
	} else {
		return data, true
	}
	if *budget <= 0 {
		return nil, false
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	decoded, err := io.ReadAll(io.LimitReader(zr, *budget))
	*budget = max(*budget-int64(len(decoded)), 0)
	return decoded, err == nil || len(decoded) > 0
}

func collectPDFPageOrder(objs map[int]*pdfObject) []int {
	var rootPages []int
	for id, obj := range objs {
		if pdfPagesTypeRe.MatchString(obj.dict) && !strings.Contains(obj.dict, "/Parent") {
			rootPages = append(rootPages, id)
		}
	}
	sort.Ints(rootPages)
	seen := map[int]bool{}
	var ordered []int
	var walk func(id int)
	walk = func(id int) {
		if seen[id] {
			return
		}
		seen[id] = true
		obj, ok := objs[id]
		if !ok {
			return
		}
		if pdfPagesTypeRe.MatchString(obj.dict) {
			if kidsStart := strings.Index(obj.dict, "/Kids"); kidsStart >= 0 {
				sub := obj.dict[kidsStart:]
				if open := strings.IndexByte(sub, '['); open >= 0 {
					if closeIdx := strings.IndexByte(sub[open:], ']'); closeIdx >= 0 {
						for _, ref := range pdfRefRe.FindAllStringSubmatch(sub[open:open+closeIdx+1], -1) {
							if kid, err := strconv.Atoi(ref[1]); err == nil {
								walk(kid)
							}
						}
					}
				}
			}
			return
		}
		if pdfPageTypeRe.MatchString(obj.dict) {
			ordered = append(ordered, id)
		}
	}
	for _, r := range rootPages {
		walk(r)
	}
	if len(ordered) > 0 {
		return ordered
	}
	for id, obj := range objs {
		if pdfPageTypeRe.MatchString(obj.dict) && !pdfPagesTypeRe.MatchString(obj.dict) {
			ordered = append(ordered, id)
		}
	}
	sort.Ints(ordered)
	return ordered
}

// pageContents 按顺序取一页的内容流。
func (d *pdfDocument) pageContents(pageDict string) [][]byte {
	var refs [][]string
	if m := pdfContentsArr.FindStringSubmatch(pageDict); m != nil {
		refs = pdfRefRe.FindAllStringSubmatch(m[1], -1)
	} else if m := pdfContentsRef.FindStringSubmatch(pageDict); m != nil {
		refs = [][]string{m}
	}
	var streams [][]byte
	for _, ref := range refs {
		if data := d.stream(atoiPDF(ref[1])); len(data) > 0 {
			streams = append(streams, data)
		}
	}
	return streams
}

// pageFonts 取一页资源里的字体表。
func (d *pdfDocument) pageFonts(pageDict string) map[string]*pdfFont {
	dict := pageDict
	for _, re := range []*regexp.Regexp{pdfResourcesRef, pdfFontDictRef} {
		if m := re.FindStringSubmatch(dict); m != nil {
			if obj := d.objs[atoiPDF(m[1])]; obj != nil {
				dict = obj.dict
			}
		}
	}
	fonts := map[string]*pdfFont{}
	for _, m := range pdfFontEntryRe.FindAllStringSubmatch(dict, -1) {
		if f := d.font(atoiPDF(m[2])); f != nil {
			fonts[m[1]] = f
		}
	}
	return fonts
}
