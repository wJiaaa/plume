// xlsx_format.go 实现纯 Go Excel styles.xml 数字与日期时间格式化引擎，供抽字与只读表格预览共享。
package doctext

import (
	"bytes"
	"encoding/xml"
	"math"
	"strconv"
	"strings"
)

// ExcelStyleBook 保存工作簿的 1904 日期基准、自定义数字格式表与 cellXfs 样式映射。
type ExcelStyleBook struct {
	date1904    bool
	customFmts  map[int]string
	xfNumFmtIDs []int
}

// NewExcelStyleBook 用已经读好的数字格式表与单元格样式映射建立样式表，供 XLS、XLSB 这类二进制工作簿使用。
func NewExcelStyleBook(date1904 bool, customFmts map[int]string, xfNumFmtIDs []int) *ExcelStyleBook {
	return &ExcelStyleBook{date1904: date1904, customFmts: customFmts, xfNumFmtIDs: xfNumFmtIDs}
}

// DetectWorkbookDate1904 检测 xl/workbook.xml 是否声明了 Mac 1904 日期系统。
func DetectWorkbookDate1904(workbookXML []byte) bool {
	if len(workbookXML) == 0 {
		return false
	}
	dec := xml.NewDecoder(bytes.NewReader(workbookXML))
	for {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "workbookPr" {
			continue
		}
		for _, a := range se.Attr {
			if a.Name.Local == "date1904" {
				v := strings.TrimSpace(a.Value)
				return v == "1" || strings.EqualFold(v, "true")
			}
		}
	}
}

// ParseExcelStyleBook 流式解析 xl/styles.xml 中的 numFmts 与 cellXfs，供单元格数值按格式渲染。
func ParseExcelStyleBook(stylesXML []byte, date1904 bool) *ExcelStyleBook {
	book := &ExcelStyleBook{
		date1904:   date1904,
		customFmts: map[int]string{},
	}
	if len(stylesXML) == 0 {
		return book
	}
	dec := xml.NewDecoder(bytes.NewReader(stylesXML))
	inNumFmts, inCellXfs := false, false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			inNumFmts, inCellXfs = handleStyleStartElem(book, t, inNumFmts, inCellXfs)
		case xml.EndElement:
			inNumFmts, inCellXfs = handleStyleEndElem(t.Name.Local, inNumFmts, inCellXfs)
		}
	}
	return book
}

func handleStyleStartElem(book *ExcelStyleBook, se xml.StartElement, inNumFmts, inCellXfs bool) (bool, bool) {
	switch se.Name.Local {
	case "numFmts":
		return true, inCellXfs
	case "cellXfs":
		return inNumFmts, true
	case "numFmt":
		if inNumFmts && len(book.customFmts) < 4096 {
			recordExcelNumFmt(book, se.Attr)
		}
	case "xf":
		if inCellXfs && len(book.xfNumFmtIDs) < 65536 {
			recordExcelXF(book, se.Attr)
		}
	}
	return inNumFmts, inCellXfs
}

func handleStyleEndElem(local string, inNumFmts, inCellXfs bool) (bool, bool) {
	switch local {
	case "numFmts":
		return false, inCellXfs
	case "cellXfs":
		return inNumFmts, false
	}
	return inNumFmts, inCellXfs
}

func recordExcelNumFmt(book *ExcelStyleBook, attrs []xml.Attr) {
	idStr, code := findXMLAttrPair(attrs, "numFmtId", "formatCode")
	if id, err := strconv.Atoi(strings.TrimSpace(idStr)); err == nil && code != "" {
		book.customFmts[id] = code
	}
}

func recordExcelXF(book *ExcelStyleBook, attrs []xml.Attr) {
	numFmtID := 0
	for _, a := range attrs {
		if a.Name.Local == "numFmtId" {
			if id, err := strconv.Atoi(strings.TrimSpace(a.Value)); err == nil {
				numFmtID = id
			}
			break
		}
	}
	book.xfNumFmtIDs = append(book.xfNumFmtIDs, numFmtID)
}

// FormatNumber 按单元格样式索引格式化原始数字字符串，返回展示文本与是否保持数值右对齐语义。
func (b *ExcelStyleBook) FormatNumber(styleIdx int, raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	val, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return raw, false
	}
	code := b.resolveFormatCode(styleIdx)
	if code == "" || strings.EqualFold(code, "general") {
		return formatGeneralFloat(trimmed, val), true
	}
	if code == "@" {
		return trimmed, false
	}

	section, isNeg, hasNegSection := pickExcelFormatSection(code, val)
	cleaned := cleanExcelFormatSection(section)
	if cleaned == "" || strings.EqualFold(cleaned, "general") {
		return formatGeneralFloat(trimmed, val), true
	}
	if isExcelDateTimeFormat(cleaned) {
		if formatted, ok := formatExcelSerialDateTime(val, b != nil && b.date1904, cleaned); ok {
			return formatted, false
		}
	}
	return formatExcelNumeric(val, isNeg, hasNegSection, cleaned), true
}

func (b *ExcelStyleBook) resolveFormatCode(styleIdx int) string {
	if b == nil || styleIdx < 0 || styleIdx >= len(b.xfNumFmtIDs) {
		return ""
	}
	fmtID := b.xfNumFmtIDs[styleIdx]
	if custom, ok := b.customFmts[fmtID]; ok && strings.TrimSpace(custom) != "" {
		return strings.TrimSpace(custom)
	}
	return builtinExcelNumFmt(fmtID)
}

func formatGeneralFloat(trimmed string, val float64) string {
	// 保留本身简洁的小数或整数；对常见 IEEE754 尾噪（如 0.30000000000000004）做紧凑收敛。
	if len(trimmed) <= 12 && !strings.ContainsAny(trimmed, "eE") {
		return trimmed
	}
	// 订单号这类长整数写成科学计数法会丢掉后几位；15 位以内的整数浮点数能精确表示，照原样写。
	if val == math.Trunc(val) && math.Abs(val) < 1e15 {
		return strconv.FormatFloat(val, 'f', -1, 64)
	}
	return strconv.FormatFloat(val, 'g', 12, 64)
}

var builtinExcelNumFmts = map[int]string{
	0:  "General",
	1:  "0",
	2:  "0.00",
	3:  "#,##0",
	4:  "#,##0.00",
	9:  "0%",
	10: "0.00%",
	11: "0.00E+00",
	14: "yyyy-mm-dd",
	15: "dd-mmm-yy",
	16: "dd-mmm",
	17: "mmm-yy",
	18: "h:mm AM/PM",
	19: "h:mm:ss AM/PM",
	20: "h:mm",
	21: "h:mm:ss",
	22: "yyyy-mm-dd h:mm",
	27: "yyyy-mm-dd",
	28: "yyyy-mm-dd",
	29: "yyyy-mm-dd",
	30: "yyyy-mm-dd",
	31: "yyyy-mm-dd",
	32: "yyyy-mm-dd",
	33: "yyyy-mm-dd",
	36: "yyyy-mm-dd",
	37: "#,##0 ;(#,##0)",
	38: "#,##0 ;[Red](#,##0)",
	39: "#,##0.00;(#,##0.00)",
	40: "#,##0.00;[Red](#,##0.00)",
	45: "mm:ss",
	46: "[h]:mm:ss",
	47: "mm:ss.0",
	48: "##0.0E+0",
	49: "@",
	50: "yyyy-mm-dd",
	51: "yyyy-mm-dd",
	52: "yyyy-mm-dd",
	53: "yyyy-mm-dd",
	54: "yyyy-mm-dd",
	55: "yyyy-mm-dd",
	56: "yyyy-mm-dd",
	57: "yyyy-mm-dd",
	58: "yyyy-mm-dd",
}

func builtinExcelNumFmt(id int) string {
	return builtinExcelNumFmts[id]
}

func splitExcelFormatSections(code string) []string {
	var parts []string
	var cur strings.Builder
	inQuote := false
	escaped := false
	for i := 0; i < len(code); i++ {
		ch := code[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && !inQuote {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '"' {
			inQuote = !inQuote
			cur.WriteByte(ch)
			continue
		}
		if ch == ';' && !inQuote {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	parts = append(parts, cur.String())
	return parts
}

func pickExcelFormatSection(code string, val float64) (section string, isNeg, hasNegSection bool) {
	parts := splitExcelFormatSections(code)
	isNeg = val < 0
	hasNegSection = len(parts) >= 2 && strings.TrimSpace(parts[1]) != ""
	if val == 0 && len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
		return parts[2], false, hasNegSection
	}
	if isNeg && hasNegSection {
		return parts[1], true, true
	}
	return parts[0], isNeg, false
}

// cleanExcelFormatSection 剥离颜色与区域代码方括号，并保留 [$¥-804] 中的货币符号与 [h]/[m]/[s] 累计时长标记。
func cleanExcelFormatSection(sec string) string {
	var out strings.Builder
	inQuote := false
	for i := 0; i < len(sec); i++ {
		ch := sec[i]
		if ch == '"' {
			inQuote = !inQuote
			out.WriteByte(ch)
			continue
		}
		if inQuote {
			out.WriteByte(ch)
			continue
		}
		if ch == '_' && i+1 < len(sec) {
			out.WriteByte(' ')
			i++
			continue
		}
		if ch == '*' && i+1 < len(sec) {
			i++
			continue
		}
		if ch == '[' {
			end := strings.IndexByte(sec[i+1:], ']')
			if end >= 0 {
				token := sec[i+1 : i+1+end]
				out.WriteString(normalizeExcelBracketToken(token))
				i += end + 1
				continue
			}
		}
		out.WriteByte(ch)
	}
	return strings.TrimSpace(out.String())
}

func normalizeExcelBracketToken(token string) string {
	low := strings.ToLower(strings.TrimSpace(token))
	if low == "h" || low == "hh" || low == "m" || low == "mm" || low == "s" || low == "ss" {
		return "[" + low + "]"
	}
	if strings.HasPrefix(token, "$") {
		cur := token[1:]
		if dash := strings.IndexByte(cur, '-'); dash >= 0 {
			cur = cur[:dash]
		}
		if cur != "" {
			return `"` + cur + `"`
		}
	}
	return ""
}

type numFmtSpec struct {
	prefix     string
	suffix     string
	decimals   int
	hasDot     bool
	useCommas  bool
	scaleDiv   float64
	isPercent  bool
	isSci      bool
	hasNumeric bool
}

func parseExcelNumericSpec(cleaned string) numFmtSpec {
	sp := numFmtSpec{scaleDiv: 1}
	var pre, suf strings.Builder
	seenNum, inDec, inQuote, escaped := false, false, false, false

	for i := 0; i < len(cleaned); i++ {
		ch := cleaned[i]
		if escaped || inQuote {
			if escaped {
				escaped = false
				appendNumLiteral(&pre, &suf, seenNum, ch)
				continue
			}
			if ch == '"' {
				inQuote = false
			} else {
				appendNumLiteral(&pre, &suf, seenNum, ch)
			}
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuote = true
			continue
		}
		i += applyNumericFormatChar(&sp, &pre, &suf, &seenNum, &inDec, cleaned, i)
	}
	sp.prefix = pre.String()
	sp.suffix = suf.String()
	return sp
}

func applyNumericFormatChar(
	sp *numFmtSpec,
	pre, suf *strings.Builder,
	seenNum, inDec *bool,
	cleaned string,
	i int,
) int {
	ch := cleaned[i]
	switch ch {
	case '0', '#', '?':
		*seenNum = true
		sp.hasNumeric = true
		if *inDec {
			sp.decimals++
		}
	case '.':
		if *seenNum && !*inDec {
			sp.hasDot = true
			*inDec = true
		} else {
			appendNumLiteral(pre, suf, *seenNum, ch)
		}
	case ',':
		if *seenNum && !*inDec {
			if nextIsNumPlaceholder(cleaned[i+1:]) {
				sp.useCommas = true
			} else {
				sp.scaleDiv *= 1000
			}
		}
	case '%':
		sp.isPercent = true
		appendNumLiteral(pre, suf, true, '%')
	case 'E', 'e':
		if *seenNum && i+1 < len(cleaned) && (cleaned[i+1] == '+' || cleaned[i+1] == '-') {
			sp.isSci = true
			// 因为指数位占位符不属于尾数小数位，所以重置 inDec 防止科学计数法多计小数位数。
			*inDec = false
			return 1
		}
		appendNumLiteral(pre, suf, *seenNum, ch)
	default:
		appendNumLiteral(pre, suf, *seenNum, ch)
	}
	return 0
}

func appendNumLiteral(pre, suf *strings.Builder, seenNum bool, ch byte) {
	if seenNum {
		suf.WriteByte(ch)
	} else {
		pre.WriteByte(ch)
	}
}

func nextIsNumPlaceholder(rest string) bool {
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '0', '#', '?':
			return true
		case ',':
			continue
		default:
			return false
		}
	}
	return false
}

func formatExcelNumeric(val float64, isNeg, hasNegSection bool, cleaned string) string {
	sp := parseExcelNumericSpec(cleaned)
	if !sp.hasNumeric {
		return strings.TrimSpace(sp.prefix + sp.suffix)
	}
	v := val
	if isNeg && hasNegSection {
		v = math.Abs(v)
	}
	if sp.isPercent {
		v *= 100
	}
	if sp.scaleDiv > 1 {
		v /= sp.scaleDiv
	}
	sign := ""
	if v < 0 {
		sign = "-"
		v = math.Abs(v)
	}
	var core string
	if sp.isSci {
		core = strconv.FormatFloat(v, 'E', sp.decimals, 64)
	} else {
		core = strconv.FormatFloat(v, 'f', sp.decimals, 64)
		if sp.useCommas {
			core = insertThousandsCommas(core)
		}
	}
	// 避免展示 "-0" 或 "-0.00"
	if sign == "-" && isFormattedZero(core) {
		sign = ""
	}
	if sign != "" && sp.prefix != "" && !strings.Contains(sp.prefix, "-") {
		return strings.TrimSpace(sign + sp.prefix + core + sp.suffix)
	}
	return strings.TrimSpace(sp.prefix + sign + core + sp.suffix)
}

func insertThousandsCommas(num string) string {
	dot := strings.IndexByte(num, '.')
	intPart := num
	fracPart := ""
	if dot >= 0 {
		intPart = num[:dot]
		fracPart = num[dot:]
	}
	if len(intPart) <= 3 {
		return num
	}
	var b strings.Builder
	rem := len(intPart) % 3
	if rem > 0 {
		b.WriteString(intPart[:rem])
		if len(intPart) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(intPart); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(intPart[i : i+3])
	}
	b.WriteString(fracPart)
	return b.String()
}

func isFormattedZero(core string) bool {
	for i := 0; i < len(core); i++ {
		if core[i] >= '1' && core[i] <= '9' {
			return false
		}
	}
	return true
}
