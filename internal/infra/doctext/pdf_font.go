// pdf_font.go 解析 PDF 字体的字符映射和字宽：字宽用来判断两段文字之间到底有没有空隙。
package doctext

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	pdfFirstCharRe   = regexp.MustCompile(`/FirstChar\s+(\d+)`)
	pdfWidthsRe      = regexp.MustCompile(`/Widths\s*\[([^\]]*)\]`)
	pdfWidthsRefRe   = regexp.MustCompile(`/Widths\s+(\d+)\s+\d+\s+R`)
	pdfFontMatrixRe  = regexp.MustCompile(`/FontMatrix\s*\[\s*([-+.\d]+)`)
	pdfDescendantRe  = regexp.MustCompile(`/DescendantFonts\s*\[?\s*(\d+)\s+\d+\s+R`)
	pdfCIDWidthsRe   = regexp.MustCompile(`/W\s*\[`)
	pdfCIDWidthRefRe = regexp.MustCompile(`/W\s+(\d+)\s+\d+\s+R`)
	pdfCIDDefaultRe  = regexp.MustCompile(`/DW\s+(\d+)`)
)

// pdfFont 是一页里用到的一个字体。字宽单位是字号的倍数。
type pdfFont struct {
	cmap      *pdfCMap
	composite bool // Type0 字体，两个字节一个字
	first     int
	widths    []float64
	cidList   map[int]float64
	cidRanges []pdfWidthRange
	cidWidth  float64
}

type pdfWidthRange struct {
	from, to int
	width    float64
}

// font 解析并缓存一个字体对象；多页共用同一字体时只解析一次。
func (d *pdfDocument) font(id int) *pdfFont {
	if f, ok := d.fonts[id]; ok {
		return f
	}
	obj := d.objs[id]
	if obj == nil {
		return nil
	}
	f := &pdfFont{}
	if ref := pdfToUnicodeRe.FindStringSubmatch(obj.dict); ref != nil {
		if data := d.stream(atoiPDF(ref[1])); len(data) > 0 {
			f.cmap = parsePDFCMap(string(data))
		}
	}
	if desc := pdfDescendantRe.FindStringSubmatch(obj.dict); desc != nil {
		f.composite = true
		f.loadCIDWidths(d, atoiPDF(desc[1]))
	} else {
		f.loadSimpleWidths(d, obj.dict)
	}
	d.fonts[id] = f
	return f
}

func (f *pdfFont) loadSimpleWidths(d *pdfDocument, dict string) {
	if m := pdfFirstCharRe.FindStringSubmatch(dict); m != nil {
		f.first = atoiPDF(m[1])
	}
	list := ""
	if m := pdfWidthsRe.FindStringSubmatch(dict); m != nil {
		list = m[1]
	} else if m := pdfWidthsRefRe.FindStringSubmatch(dict); m != nil {
		if obj := d.objs[atoiPDF(m[1])]; obj != nil {
			list = strings.Trim(obj.dict, " \t\r\n[]")
		}
	}
	unit := 0.001
	if m := pdfFontMatrixRe.FindStringSubmatch(dict); m != nil && strings.Contains(dict, "/Type3") {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v != 0 {
			unit = v
		}
	}
	for _, field := range strings.Fields(list) {
		if len(f.widths) >= 256 {
			break
		}
		v, _ := strconv.ParseFloat(field, 64)
		f.widths = append(f.widths, v*unit)
	}
}

func (f *pdfFont) loadCIDWidths(d *pdfDocument, id int) {
	f.cidWidth = 1
	obj := d.objs[id]
	if obj == nil {
		return
	}
	if ref := pdfRefRe.FindStringSubmatch(obj.dict); ref != nil && strings.HasPrefix(strings.TrimSpace(obj.dict), "[") {
		if obj = d.objs[atoiPDF(ref[1])]; obj == nil {
			return
		}
	}
	if m := pdfCIDDefaultRe.FindStringSubmatch(obj.dict); m != nil {
		f.cidWidth = float64(atoiPDF(m[1])) / 1000
	}
	list := ""
	if at := pdfCIDWidthsRe.FindStringIndex(obj.dict); at != nil {
		list = obj.dict[at[1]:]
	} else if m := pdfCIDWidthRefRe.FindStringSubmatch(obj.dict); m != nil {
		if ref := d.objs[atoiPDF(m[1])]; ref != nil {
			list = strings.TrimPrefix(strings.TrimSpace(ref.dict), "[")
		}
	}
	f.cidList = map[int]float64{}
	f.parseCIDWidths(list)
	sort.SliceStable(f.cidRanges, func(i, j int) bool { return f.cidRanges[i].from < f.cidRanges[j].from })
}

// parseCIDWidths 读 /W 数组：「起始 [宽 宽 …]」和「起始 结束 宽」两种写法混排，读到数组结尾为止。
func (f *pdfFont) parseCIDWidths(list string) {
	lx := pdfLexer{b: []byte(list)}
	var nums []float64
	for lx.pos < len(lx.b) {
		if lx.b[lx.pos] == ']' {
			return
		}
		op, arg, ok := lx.next()
		if !ok || op != "" {
			return
		}
		switch {
		case arg.kind == pdfOperandNumber:
			if nums = append(nums, arg.num); len(nums) == 3 {
				f.cidRanges = append(f.cidRanges, pdfWidthRange{int(nums[0]), int(nums[1]), nums[2] / 1000})
				nums = nums[:0]
			}
		case arg.kind == pdfOperandArray && len(nums) == 1:
			for i, item := range arg.items {
				f.cidList[int(nums[0])+i] = item.num / 1000
			}
			nums = nums[:0]
		}
		for lx.pos < len(lx.b) && lx.b[lx.pos] <= ' ' {
			lx.pos++
		}
	}
}

func (f *pdfFont) decode(raw []byte) string {
	if f == nil {
		return decodePDFRawString(raw)
	}
	return f.cmap.decodeBytes(raw)
}

// advance 返回一段文字的总宽（字号的倍数）和字数；没有字宽表时按字符类别估算，exact 为 false。
func (f *pdfFont) advance(raw []byte, text string) (width float64, count int, exact bool) {
	if f != nil && f.composite {
		for i := 0; i+1 < len(raw); i += 2 {
			width += f.cidAdvance(int(raw[i])<<8 | int(raw[i+1]))
			count++
		}
		return width, count, true
	}
	if f != nil && len(f.widths) > 0 {
		for _, c := range raw {
			if at := int(c) - f.first; at >= 0 && at < len(f.widths) {
				width += f.widths[at]
			}
		}
		return width, len(raw), true
	}
	for _, r := range text {
		width += estimatePDFGlyphWidth(r)
	}
	return width, len(raw), false
}

func (f *pdfFont) cidAdvance(code int) float64 {
	if w, ok := f.cidList[code]; ok {
		return w
	}
	at := sort.Search(len(f.cidRanges), func(i int) bool { return f.cidRanges[i].from > code }) - 1
	if at >= 0 && code <= f.cidRanges[at].to {
		return f.cidRanges[at].width
	}
	return f.cidWidth
}

// estimatePDFGlyphWidth 估算常见无衬线字体的字宽，只在文件没给字宽时用。
func estimatePDFGlyphWidth(r rune) float64 {
	switch {
	case isWidePDFRune(r):
		return 1
	case strings.ContainsRune("iljtfI.,;:'|!()[] ", r):
		return 0.28
	case strings.ContainsRune("mwMW@%", r):
		return 0.85
	case unicode.IsUpper(r):
		return 0.68
	}
	return 0.54
}

func isWidePDFRune(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) ||
		(r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF60)
}

func atoiPDF(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// decodePDFTextString 解码字典里的文字（ActualText）：带 BOM 的 UTF-16/UTF-8，否则按单字节西文。
func decodePDFTextString(raw []byte) string {
	if len(raw) >= 3 && raw[0] == 0xEF && raw[1] == 0xBB && raw[2] == 0xBF {
		return strings.ToValidUTF8(string(raw[3:]), "")
	}
	text := decodePDFRawString(raw)
	if utf8.ValidString(text) {
		return text
	}
	runes := make([]rune, len(raw))
	for i, c := range raw {
		runes[i] = rune(c)
	}
	return string(runes)
}
