// pdf.go 实现纯 Go 零 cgo PDF 对象表解析、Flate 解压、页序遍历与逐页文字抽取入口（流/CMap 解析见 pdf_stream.go）。
package doctext

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type pdfObject struct {
	dict      string
	rawStream []byte
	decoded   []byte
	tried     bool
}

func (o *pdfObject) streamBytes(remainBudget *int64) []byte {
	if o == nil || len(o.rawStream) == 0 {
		return nil
	}
	if !o.tried {
		o.tried = true
		o.decoded = decodePDFStreamBudget(o.dict, o.rawStream, remainBudget)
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
)

func extractPDF(raw []byte) (*Result, error) {
	if !bytes.Contains(raw[:min(len(raw), 1024)], []byte("%PDF-")) {
		return nil, fmt.Errorf("invalid PDF header")
	}
	objs := parsePDFObjects(raw)
	if len(objs) == 0 {
		return nil, fmt.Errorf("no PDF objects found")
	}

	pageIDs := collectPDFPageOrder(objs)
	if len(pageIDs) == 0 {
		return &Result{Text: "", ImageOnly: false, PageCount: 0}, nil
	}

	var sections []string
	nonEmptyPages := 0
	totalChars := 0
	remainBudget := int64(maxArchiveUncompressedBytes)
	for idx, pid := range pageIDs {
		if totalChars >= MaxChars+4096 || remainBudget <= 0 {
			break
		}
		obj := objs[pid]
		cmaps := resolvePageFontCMaps(objs, obj.dict, &remainBudget)
		contentStreams := collectPageContentStreams(objs, obj.dict, &remainBudget)
		var pageText strings.Builder
		for _, stream := range contentStreams {
			if extracted := extractTextFromContentStream(stream, cmaps); extracted != "" {
				if pageText.Len() > 0 {
					pageText.WriteByte('\n')
				}
				pageText.WriteString(extracted)
			}
		}
		cleaned := TidyText(FoldCJKRadicals(pageText.String()))
		if cleaned != "" {
			nonEmptyPages++
			sec := fmt.Sprintf("## 第 %d 页\n%s", idx+1, cleaned)
			sections = append(sections, sec)
			totalChars += len([]rune(sec))
		}
	}

	if nonEmptyPages == 0 {
		return &Result{Text: "", ImageOnly: true, PageCount: len(pageIDs)}, nil
	}
	return finalizeResult(strings.Join(sections, "\n\n"), len(pageIDs)), nil
}

func parsePDFObjects(raw []byte) map[int]*pdfObject {
	objs := map[int]*pdfObject{}
	matches := pdfObjHeaderRe.FindAllSubmatchIndex(raw, -1)
	for idx, m := range matches {
		id, err := strconv.Atoi(string(raw[m[2]:m[3]]))
		if err != nil {
			continue
		}
		bodyStart := m[1]
		bodyEnd := len(raw)
		if idx+1 < len(matches) {
			bodyEnd = matches[idx+1][0]
		}
		chunk := raw[bodyStart:bodyEnd]
		if endIdx := bytes.Index(chunk, []byte("endobj")); endIdx >= 0 {
			chunk = chunk[:endIdx]
		}
		obj := &pdfObject{}
		if streamPos := bytes.Index(chunk, []byte("stream")); streamPos >= 0 {
			obj.dict = string(chunk[:streamPos])
			data := chunk[streamPos+len("stream"):]
			if bytes.HasPrefix(data, []byte("\r\n")) {
				data = data[2:]
			} else if bytes.HasPrefix(data, []byte("\n")) || bytes.HasPrefix(data, []byte("\r")) {
				data = data[1:]
			}
			if endStream := bytes.LastIndex(data, []byte("endstream")); endStream >= 0 {
				data = data[:endStream]
			}
			// 仅剥除 endstream 前的单个 EOL（严禁 TrimRight 误裁合法 Flate 流尾的 0x0a/0x0d 字节）。
			if bytes.HasSuffix(data, []byte("\r\n")) {
				data = data[:len(data)-2]
			} else if bytes.HasSuffix(data, []byte("\n")) || bytes.HasSuffix(data, []byte("\r")) {
				data = data[:len(data)-1]
			}
			obj.rawStream = data
		} else {
			obj.dict = string(chunk)
		}
		objs[id] = obj
	}
	return objs
}

func decodePDFStreamBudget(dict string, data []byte, remainBudget *int64) []byte {
	if !strings.Contains(dict, "/FlateDecode") {
		return data
	}
	if remainBudget == nil || *remainBudget <= 0 {
		return nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return data
	}
	defer zr.Close()
	decoded, err := io.ReadAll(io.LimitReader(zr, *remainBudget))
	*remainBudget -= int64(len(decoded))
	if *remainBudget < 0 {
		*remainBudget = 0
	}
	if err != nil || len(decoded) == 0 {
		return data
	}
	return decoded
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

func collectPageContentStreams(objs map[int]*pdfObject, pageDict string, remainBudget *int64) [][]byte {
	var streams [][]byte
	if m := pdfContentsArr.FindStringSubmatch(pageDict); len(m) == 2 {
		for _, ref := range pdfRefRe.FindAllStringSubmatch(m[1], -1) {
			if id, err := strconv.Atoi(ref[1]); err == nil {
				if data := objs[id].streamBytes(remainBudget); len(data) > 0 {
					streams = append(streams, data)
				}
			}
		}
		return streams
	}
	if m := pdfContentsRef.FindStringSubmatch(pageDict); len(m) == 2 {
		if id, err := strconv.Atoi(m[1]); err == nil {
			if data := objs[id].streamBytes(remainBudget); len(data) > 0 {
				streams = append(streams, data)
			}
		}
	}
	return streams
}

func resolvePageFontCMaps(objs map[int]*pdfObject, pageDict string, remainBudget *int64) map[string]*pdfCMap {
	resDict := pageDict
	if m := pdfResourcesRef.FindStringSubmatch(pageDict); len(m) == 2 {
		if id, err := strconv.Atoi(m[1]); err == nil && objs[id] != nil {
			resDict = objs[id].dict
		}
	}
	fontDict := resDict
	if m := pdfFontDictRef.FindStringSubmatch(resDict); len(m) == 2 {
		if id, err := strconv.Atoi(m[1]); err == nil && objs[id] != nil {
			fontDict = objs[id].dict
		}
	}
	cmaps := map[string]*pdfCMap{}
	for _, m := range pdfFontEntryRe.FindAllStringSubmatch(fontDict, -1) {
		fontID, err := strconv.Atoi(m[2])
		if err != nil || objs[fontID] == nil {
			continue
		}
		if tu := pdfToUnicodeRe.FindStringSubmatch(objs[fontID].dict); len(tu) == 2 {
			if cmapID, err := strconv.Atoi(tu[1]); err == nil {
				if data := objs[cmapID].streamBytes(remainBudget); len(data) > 0 {
					cmaps[m[1]] = parsePDFCMap(string(data))
				}
			}
		}
	}
	return cmaps
}
