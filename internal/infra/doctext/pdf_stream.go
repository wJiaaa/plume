// pdf_stream.go 实现 PDF ToUnicode 映射表解析，以及内容流的分词（字符串、数组、标记字典、内嵌图片）。
package doctext

import (
	"bytes"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

type pdfCMap struct {
	single map[string]string
	ranges []pdfCMapRange
	wide   bool // 码空间全是双字节：查不到的编码按两个字节整体跳过，避免后面全部错位
}

type pdfCMapRange struct {
	start uint32
	end   uint32
	width int
	dest  []uint16
}

var (
	pdfBFCharRe   = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	pdfBFRangeRe  = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	pdfWideCodeRe = regexp.MustCompile(`begincodespacerange\s*<[0-9A-Fa-f]{4}>\s*<[0-9A-Fa-f]{4}>\s*endcodespacerange`)
)

func parsePDFCMap(src string) *pdfCMap {
	cm := &pdfCMap{single: map[string]string{}, wide: pdfWideCodeRe.MatchString(src)}
	rem := src
	for {
		s := strings.Index(rem, "beginbfchar")
		if s < 0 {
			break
		}
		rem = rem[s+len("beginbfchar"):]
		e := strings.Index(rem, "endbfchar")
		if e < 0 {
			break
		}
		for _, m := range pdfBFCharRe.FindAllStringSubmatch(rem[:e], -1) {
			cm.single[strings.ToUpper(m[1])] = decodeUTF16Hex(m[2])
		}
		rem = rem[e+len("endbfchar"):]
	}
	rem = src
	for {
		s := strings.Index(rem, "beginbfrange")
		if s < 0 {
			break
		}
		rem = rem[s+len("beginbfrange"):]
		e := strings.Index(rem, "endbfrange")
		if e < 0 {
			break
		}
		for _, m := range pdfBFRangeRe.FindAllStringSubmatch(rem[:e], -1) {
			st, err1 := strconv.ParseUint(m[1], 16, 32)
			en, err2 := strconv.ParseUint(m[2], 16, 32)
			if err1 != nil || err2 != nil || en < st {
				continue
			}
			if destBytes, err := hex.DecodeString(m[3]); err == nil && len(destBytes) >= 2 {
				u16 := make([]uint16, len(destBytes)/2)
				for i := range u16 {
					u16[i] = uint16(destBytes[2*i])<<8 | uint16(destBytes[2*i+1])
				}
				cm.ranges = append(cm.ranges, pdfCMapRange{
					start: uint32(st), end: uint32(en), width: len(m[1]) / 2, dest: u16,
				})
			}
		}
		rem = rem[e+len("endbfrange"):]
	}
	return cm
}

func (c *pdfCMap) decodeBytes(raw []byte) string {
	if c == nil {
		return decodePDFRawString(raw)
	}
	var b strings.Builder
	for i := 0; i < len(raw); {
		matched := false
		for _, w := range []int{2, 1} {
			if i+w > len(raw) {
				continue
			}
			key := strings.ToUpper(hex.EncodeToString(raw[i : i+w]))
			if s, ok := c.single[key]; ok {
				b.WriteString(s)
				i += w
				matched = true
				break
			}
			var code uint32
			for k := 0; k < w; k++ {
				code = (code << 8) | uint32(raw[i+k])
			}
			for _, rg := range c.ranges {
				if rg.width == w && code >= rg.start && code <= rg.end {
					out := make([]uint16, len(rg.dest))
					copy(out, rg.dest)
					out[len(out)-1] += uint16(code - rg.start)
					b.WriteString(string(utf16.Decode(out)))
					i += w
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			if c.wide {
				i += 2
				continue
			}
			b.WriteByte(raw[i])
			i++
		}
	}
	return b.String()
}

func readPDFLiteralString(b []byte, start int) ([]byte, int) {
	var out []byte
	depth := 1
	i := start + 1
	for i < len(b) && depth > 0 {
		ch := b[i]
		if ch == '\\' && i+1 < len(b) {
			i++
			switch b[i] {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case '(', ')', '\\':
				out = append(out, b[i])
			default:
				if b[i] >= '0' && b[i] <= '7' {
					oct := int(b[i] - '0')
					for k := 0; k < 2 && i+1 < len(b) && b[i+1] >= '0' && b[i+1] <= '7'; k++ {
						i++
						oct = oct*8 + int(b[i]-'0')
					}
					out = append(out, byte(oct))
				} else {
					out = append(out, b[i])
				}
			}
			i++
			continue
		}
		if ch == '(' {
			depth++
			out = append(out, ch)
		} else if ch == ')' {
			depth--
			if depth > 0 {
				out = append(out, ch)
			}
		} else {
			out = append(out, ch)
		}
		i++
	}
	return out, i
}

func readPDFHexString(b []byte, start int) ([]byte, int) {
	var digits []byte
	i := start + 1
	for i < len(b) && b[i] != '>' {
		if b[i] > ' ' {
			digits = append(digits, b[i])
		}
		i++
	}
	if i < len(b) && b[i] == '>' {
		i++
	}
	if len(digits)%2 == 1 {
		digits = append(digits, '0')
	}
	decoded, err := hex.DecodeString(string(digits))
	if err != nil {
		return nil, i
	}
	return decoded, i
}

func decodePDFRawString(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, (len(raw)-2)/2)
		for i := range u16 {
			u16[i] = uint16(raw[2+2*i])<<8 | uint16(raw[2+2*i+1])
		}
		return string(utf16.Decode(u16))
	}
	return string(raw)
}

func decodeUTF16Hex(hexStr string) string {
	raw, err := hex.DecodeString(hexStr)
	if err != nil || len(raw) == 0 {
		return ""
	}
	if len(raw)%2 == 0 {
		u16 := make([]uint16, len(raw)/2)
		for i := range u16 {
			u16[i] = uint16(raw[2*i])<<8 | uint16(raw[2*i+1])
		}
		return string(utf16.Decode(u16))
	}
	return string(raw)
}

func isPDFDelim(c byte) bool {
	return c == '(' || c == ')' || c == '<' || c == '>' || c == '[' || c == ']' || c == '{' || c == '}' || c == '/' || c == '%'
}

type pdfOperandKind uint8

const (
	pdfOperandOther pdfOperandKind = iota
	pdfOperandNumber
	pdfOperandString
	pdfOperandName
	pdfOperandArray
	pdfOperandDict
)

// pdfOperand 是内容流里的一个操作数。字典只保留 ActualText（放在 text 里），数组只保留字符串和数字。
type pdfOperand struct {
	kind  pdfOperandKind
	num   float64
	text  []byte
	items []pdfOperand
}

const (
	maxPDFOperands   = 64      // 单个操作符最多保留的操作数，防止只有操作数的畸形流占满内存
	maxPDFArrayItems = 1 << 16 // 单个数组最多保留的元素
)

// pdfLexer 把内容流切成「操作数 + 操作符」。
type pdfLexer struct {
	b       []byte
	pos     int
	inImage bool // 读到 BI，下一个 ID 之后是图片的二进制数据
}

// next 返回下一个操作符（op 非空）或操作数；读完时 ok 为 false。
func (lx *pdfLexer) next() (op string, arg pdfOperand, ok bool) {
	for lx.pos < len(lx.b) {
		ch := lx.b[lx.pos]
		switch {
		case ch <= ' ':
			lx.pos++
		case ch == '%':
			for lx.pos < len(lx.b) && lx.b[lx.pos] != '\n' && lx.b[lx.pos] != '\r' {
				lx.pos++
			}
		case ch == '[':
			lx.pos++
			return "", pdfOperand{kind: pdfOperandArray, items: lx.array()}, true
		case ch == '<' && lx.peek(1) == '<':
			return "", lx.dict(), true
		case ch == '(' || ch == '<' || ch == '/':
			return "", lx.scalar(), true
		case isPDFDelim(ch):
			lx.pos++
		default:
			word := lx.word()
			if n, isNum := parsePDFNumber(word); isNum {
				return "", pdfOperand{kind: pdfOperandNumber, num: n}, true
			}
			lx.skipInlineImage(word)
			return word, pdfOperand{}, true
		}
	}
	return "", pdfOperand{}, false
}

func (lx *pdfLexer) peek(offset int) byte {
	if lx.pos+offset < len(lx.b) {
		return lx.b[lx.pos+offset]
	}
	return 0
}

// word 读到下一个分隔符或空白为止。
func (lx *pdfLexer) word() string {
	start := lx.pos
	for lx.pos < len(lx.b) && !isPDFDelim(lx.b[lx.pos]) && lx.b[lx.pos] > ' ' {
		lx.pos++
	}
	return string(lx.b[start:lx.pos])
}

// scalar 读一个字符串或名字，当前字符必须是 (、< 或 /。
func (lx *pdfLexer) scalar() pdfOperand {
	var raw []byte
	switch lx.b[lx.pos] {
	case '(':
		raw, lx.pos = readPDFLiteralString(lx.b, lx.pos)
	case '<':
		raw, lx.pos = readPDFHexString(lx.b, lx.pos)
	default:
		lx.pos++
		return pdfOperand{kind: pdfOperandName, text: []byte(lx.word())}
	}
	return pdfOperand{kind: pdfOperandString, text: raw}
}

func (lx *pdfLexer) array() []pdfOperand {
	var items []pdfOperand
	for lx.pos < len(lx.b) {
		ch := lx.b[lx.pos]
		var item pdfOperand
		switch {
		case ch == ']':
			lx.pos++
			return items
		case ch == '(' || ch == '/' || (ch == '<' && lx.peek(1) != '<'):
			item = lx.scalar()
		case ch <= ' ' || isPDFDelim(ch):
			lx.pos++
			continue
		default:
			n, isNum := parsePDFNumber(lx.word())
			if !isNum {
				continue
			}
			item = pdfOperand{kind: pdfOperandNumber, num: n}
		}
		if len(items) < maxPDFArrayItems {
			items = append(items, item)
		}
	}
	return items
}

// dict 跳过整个字典，只取最外层的 ActualText（标记内容的「真实文字」）。
func (lx *pdfLexer) dict() pdfOperand {
	out := pdfOperand{kind: pdfOperandDict}
	depth, key := 0, ""
	for lx.pos < len(lx.b) {
		ch := lx.b[lx.pos]
		switch {
		case ch == '<' && lx.peek(1) == '<':
			lx.pos += 2
			depth++
		case ch == '>' && lx.peek(1) == '>':
			lx.pos += 2
			if depth--; depth <= 0 {
				return out
			}
		case ch == '(' || ch == '<' || ch == '/':
			val := lx.scalar()
			if val.kind == pdfOperandString && key == "ActualText" && depth == 1 {
				out.text = val.text
			}
			key = ""
			if val.kind == pdfOperandName {
				key = string(val.text)
			}
		default:
			lx.pos++
		}
	}
	return out
}

// skipInlineImage 跳过内嵌图片（BI … ID 数据 EI）的二进制数据，免得把像素当成文字指令。
func (lx *pdfLexer) skipInlineImage(op string) {
	if op == "BI" {
		lx.inImage = true
		return
	}
	if op != "ID" || !lx.inImage {
		return
	}
	lx.inImage = false
	for lx.pos < len(lx.b) {
		at := bytes.Index(lx.b[lx.pos:], []byte("EI"))
		if at < 0 {
			lx.pos = len(lx.b)
			return
		}
		at += lx.pos
		lx.pos = at + 2
		if lx.b[at-1] <= ' ' && (lx.pos == len(lx.b) || lx.b[lx.pos] <= ' ') {
			return
		}
	}
}

func parsePDFNumber(word string) (float64, bool) {
	if word == "" || !strings.ContainsRune("+-.0123456789", rune(word[0])) {
		return 0, false
	}
	n, err := strconv.ParseFloat(word, 64)
	if err != nil {
		return 0, true // 写坏的数字按 0 处理，不能当成操作符
	}
	return n, true
}
