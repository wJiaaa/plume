// pdf_stream.go 实现 PDF ToUnicode CMap 映射表解析与内容流文本操作符（BT/ET/Tf/Tj/TJ/Td/T*）抽取。
package doctext

import (
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

type pdfCMap struct {
	single map[string]string
	ranges []pdfCMapRange
}

type pdfCMapRange struct {
	start uint32
	end   uint32
	width int
	dest  []uint16
}

var (
	pdfBFCharRe  = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	pdfBFRangeRe = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
)

func parsePDFCMap(src string) *pdfCMap {
	cm := &pdfCMap{single: map[string]string{}}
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
			b.WriteByte(raw[i])
			i++
		}
	}
	return b.String()
}

func extractTextFromContentStream(stream []byte, cmaps map[string]*pdfCMap) string {
	var out strings.Builder
	var curFont *pdfCMap
	var lastName string
	var strBuf [][]byte
	inText := false

	flushLineBreak := func() {
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
			out.WriteByte('\n')
		}
	}

	i, n := 0, len(stream)
	for i < n {
		ch := stream[i]
		if ch == '%' {
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
			continue
		}
		if ch <= ' ' {
			i++
			continue
		}
		if ch == '(' {
			lit, next := readPDFLiteralString(stream, i)
			strBuf = append(strBuf, lit)
			i = next
			continue
		}
		if ch == '<' && i+1 < n && stream[i+1] != '<' {
			hb, next := readPDFHexString(stream, i)
			strBuf = append(strBuf, hb)
			i = next
			continue
		}
		if ch == '[' {
			arr, next := readPDFTextArray(stream, i, curFont)
			if inText && arr != "" {
				out.WriteString(arr)
			}
			strBuf = nil
			i = next
			continue
		}
		if ch == '/' {
			start := i + 1
			i++
			for i < n && !isPDFDelim(stream[i]) && stream[i] > ' ' {
				i++
			}
			lastName = string(stream[start:i])
			continue
		}
		start := i
		for i < n && !isPDFDelim(stream[i]) && stream[i] > ' ' {
			i++
		}
		if i == start {
			i++
			continue
		}
		tok := string(stream[start:i])
		switch tok {
		case "BT":
			inText = true
			strBuf = nil
		case "ET":
			inText = false
			strBuf = nil
			flushLineBreak()
		case "Tf":
			curFont = cmaps[lastName]
		case "Tj", "'", "\"":
			if inText {
				if tok == "'" || tok == "\"" {
					flushLineBreak()
				}
				for _, s := range strBuf {
					out.WriteString(curFont.decodeBytes(s))
				}
			}
			strBuf = nil
		case "T*", "Td", "TD":
			if inText {
				flushLineBreak()
			}
			strBuf = nil
		case "TJ":
			strBuf = nil
		}
	}
	return out.String()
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

func readPDFTextArray(b []byte, start int, cmap *pdfCMap) (string, int) {
	var out strings.Builder
	i := start + 1
	for i < len(b) && b[i] != ']' {
		ch := b[i]
		if ch <= ' ' {
			i++
			continue
		}
		if ch == '(' {
			lit, next := readPDFLiteralString(b, i)
			out.WriteString(cmap.decodeBytes(lit))
			i = next
			continue
		}
		if ch == '<' && i+1 < len(b) && b[i+1] != '<' {
			hb, next := readPDFHexString(b, i)
			out.WriteString(cmap.decodeBytes(hb))
			i = next
			continue
		}
		numStart := i
		for i < len(b) && ((b[i] >= '0' && b[i] <= '9') || b[i] == '-' || b[i] == '+' || b[i] == '.') {
			i++
		}
		if i > numStart {
			if v, err := strconv.ParseFloat(string(b[numStart:i]), 64); err == nil && v <= -180 {
				out.WriteByte(' ')
			}
			continue
		}
		i++
	}
	if i < len(b) && b[i] == ']' {
		i++
	}
	return out.String(), i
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
