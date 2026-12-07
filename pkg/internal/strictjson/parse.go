// parse.go 实现 RFC 8259 严格 JSON 词法与语法解析（对象、数组、UTF-16 代理对字符串与精确数值）及深度语义相等比较。
package strictjson

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var simpleEscapes = [128]byte{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

type parser struct {
	src      []byte
	pos      int
	maxDepth int
}

// Parse 严格按 RFC 8259 解析单条 UTF-8 JSON 文档。
// 拒绝无效 UTF-8、重复对象键、未配对 UTF-16 代理对、前导零或畸形数值、尾随数据及超过 maxDepth 的容器嵌套。
func Parse(raw []byte, maxDepth int) (*Node, error) {
	if maxDepth < 0 {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", maxDepth)
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("input is not valid UTF-8")
	}
	p := &parser{src: raw, maxDepth: maxDepth}
	p.skipWS()
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("empty JSON input")
	}
	node, err := p.parseValue(0)
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos != len(p.src) {
		return nil, fmt.Errorf("unexpected trailing data after JSON value")
	}
	return node, nil
}

func (p *parser) skipWS() {
	for p.pos < len(p.src) {
		if c := p.src[p.pos]; c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return
		}
		p.pos++
	}
}

func (p *parser) parseValue(depth int) (*Node, error) {
	p.skipWS()
	if p.pos >= len(p.src) {
		return nil, fmt.Errorf("unexpected end of JSON input")
	}
	switch p.src[p.pos] {
	case '{':
		return p.parseObject(depth + 1)
	case '[':
		return p.parseArray(depth + 1)
	case '"':
		start := p.pos
		s, err := p.parseString()
		if err != nil {
			return nil, err
		}
		return &Node{Kind: KindString, StrVal: s, Raw: p.src[start:p.pos], Depth: depth}, nil
	case 't':
		return p.parseLiteral("true", &Node{Kind: KindBool, BoolVal: true, Depth: depth})
	case 'f':
		return p.parseLiteral("false", &Node{Kind: KindBool, BoolVal: false, Depth: depth})
	case 'n':
		return p.parseLiteral("null", &Node{Kind: KindNull, Depth: depth})
	default:
		if p.src[p.pos] == '-' || isDigit(p.src[p.pos]) {
			return p.parseNumber(depth)
		}
		return nil, fmt.Errorf("invalid JSON token at offset %d", p.pos)
	}
}

func (p *parser) parseLiteral(lit string, node *Node) (*Node, error) {
	if p.pos+len(lit) > len(p.src) || string(p.src[p.pos:p.pos+len(lit)]) != lit {
		return nil, fmt.Errorf("invalid literal at offset %d", p.pos)
	}
	node.Raw = p.src[p.pos : p.pos+len(lit)]
	p.pos += len(lit)
	return node, nil
}

func (p *parser) parseObject(depth int) (*Node, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++ // '{'
	p.skipWS()
	node := &Node{Kind: KindObject, Depth: depth, index: make(map[string]int)}
	if p.pos < len(p.src) && p.src[p.pos] == '}' {
		p.pos++
		node.Raw = p.src[start:p.pos]
		return node, nil
	}
	for {
		p.skipWS()
		if p.pos >= len(p.src) || p.src[p.pos] != '"' {
			return nil, fmt.Errorf("expected object key string at offset %d", p.pos)
		}
		key, err := p.parseString()
		if err != nil {
			return nil, err
		}
		if _, dup := node.index[key]; dup {
			return nil, fmt.Errorf("duplicate JSON object key %q", key)
		}
		p.skipWS()
		if p.pos >= len(p.src) || p.src[p.pos] != ':' {
			return nil, fmt.Errorf("expected ':' after key at offset %d", p.pos)
		}
		p.pos++
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		node.index[key] = len(node.Fields)
		node.Fields = append(node.Fields, Field{Key: key, Value: val})
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON object")
		}
		if p.src[p.pos] == '}' {
			p.pos++
			node.Raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or '}' in object at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *parser) parseArray(depth int) (*Node, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++ // '['
	p.skipWS()
	node := &Node{Kind: KindArray, Depth: depth}
	if p.pos < len(p.src) && p.src[p.pos] == ']' {
		p.pos++
		node.Raw = p.src[start:p.pos]
		return node, nil
	}
	for {
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		node.Elems = append(node.Elems, val)
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON array")
		}
		if p.src[p.pos] == ']' {
			p.pos++
			node.Raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or ']' in array at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *parser) parseString() (string, error) {
	if p.pos >= len(p.src) || p.src[p.pos] != '"' {
		return "", fmt.Errorf("expected '\"' at offset %d", p.pos)
	}
	p.pos++
	var b strings.Builder
	segStart := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '"' {
			end := p.pos
			p.pos++
			if b.Len() == 0 {
				return string(p.src[segStart:end]), nil
			}
			b.Write(p.src[segStart:end])
			return b.String(), nil
		}
		if c < 0x20 {
			return "", fmt.Errorf("unescaped control character in JSON string at offset %d", p.pos)
		}
		if c != '\\' {
			p.pos++
			continue
		}
		b.Write(p.src[segStart:p.pos])
		p.pos++
		if p.pos >= len(p.src) {
			return "", fmt.Errorf("unterminated escape sequence in JSON string")
		}
		esc := p.src[p.pos]
		p.pos++
		if esc < 128 && simpleEscapes[esc] != 0 {
			b.WriteByte(simpleEscapes[esc])
		} else if esc == 'u' {
			r, err := p.parseUnicodeEscape()
			if err != nil {
				return "", err
			}
			b.WriteRune(r)
		} else {
			return "", fmt.Errorf("invalid escape sequence \\%c", esc)
		}
		segStart = p.pos
	}
	return "", fmt.Errorf("unterminated JSON string")
}

func (p *parser) parseUnicodeEscape() (rune, error) {
	u1, err := p.parseHex4()
	if err != nil {
		return 0, err
	}
	if !utf16.IsSurrogate(rune(u1)) {
		return rune(u1), nil
	}
	if u1 < 0xD800 || u1 > 0xDBFF {
		return 0, fmt.Errorf("unexpected lone low UTF-16 surrogate")
	}
	if p.pos+2 > len(p.src) || p.src[p.pos] != '\\' || p.src[p.pos+1] != 'u' {
		return 0, fmt.Errorf("unpaired high UTF-16 surrogate")
	}
	p.pos += 2
	u2, err := p.parseHex4()
	if err != nil {
		return 0, err
	}
	if u2 < 0xDC00 || u2 > 0xDFFF {
		return 0, fmt.Errorf("invalid low UTF-16 surrogate")
	}
	return utf16.DecodeRune(rune(u1), rune(u2)), nil
}

func (p *parser) parseHex4() (uint16, error) {
	if p.pos+4 > len(p.src) {
		return 0, fmt.Errorf("truncated \\uXXXX escape")
	}
	var val uint16
	for i := 0; i < 4; i++ {
		c := p.src[p.pos+i]
		switch {
		case c >= '0' && c <= '9':
			val = (val << 4) | uint16(c-'0')
		case c >= 'a' && c <= 'f':
			val = (val << 4) | uint16(c-'a'+10)
		case c >= 'A' && c <= 'F':
			val = (val << 4) | uint16(c-'A'+10)
		default:
			return 0, fmt.Errorf("invalid hex digit in \\uXXXX escape")
		}
	}
	p.pos += 4
	return val, nil
}

func (p *parser) scanDigits() {
	for p.pos < len(p.src) && isDigit(p.src[p.pos]) {
		p.pos++
	}
}

func (p *parser) parseNumber(depth int) (*Node, error) {
	start := p.pos
	if p.src[p.pos] == '-' {
		p.pos++
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("invalid number at offset %d", start)
		}
	}
	if p.src[p.pos] == '0' {
		p.pos++
		if p.pos < len(p.src) && isDigit(p.src[p.pos]) {
			return nil, fmt.Errorf("leading zero in JSON number at offset %d", start)
		}
	} else if p.src[p.pos] >= '1' && p.src[p.pos] <= '9' {
		p.scanDigits()
	} else {
		return nil, fmt.Errorf("invalid number at offset %d", start)
	}
	isInt := true
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		isInt = false
		p.pos++
		if p.pos >= len(p.src) || !isDigit(p.src[p.pos]) {
			return nil, fmt.Errorf("invalid fraction in JSON number at offset %d", start)
		}
		p.scanDigits()
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		isInt = false
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.src) || !isDigit(p.src[p.pos]) {
			return nil, fmt.Errorf("invalid exponent in JSON number at offset %d", start)
		}
		p.scanDigits()
	}
	raw := p.src[start:p.pos]
	return &Node{Kind: KindNumber, NumRaw: string(raw), IsInt: isInt, Raw: raw, Depth: depth}, nil
}

// Equal 按 JSON Schema 语义执行深度值相等判定（对象键序无关，数值按数学值比较）。
func Equal(a, b *Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case KindNull:
		return true
	case KindBool:
		return a.BoolVal == b.BoolVal
	case KindString:
		return a.StrVal == b.StrVal
	case KindNumber:
		if a.IsInt && b.IsInt {
			ai, aerr := strconv.ParseInt(a.NumRaw, 10, 64)
			bi, berr := strconv.ParseInt(b.NumRaw, 10, 64)
			if aerr == nil && berr == nil {
				return ai == bi
			}
			au, auerr := strconv.ParseUint(a.NumRaw, 10, 64)
			bu, buerr := strconv.ParseUint(b.NumRaw, 10, 64)
			if auerr == nil && buerr == nil {
				return au == bu
			}
		}
		af, aerr := a.AsFloat64()
		bf, berr := b.AsFloat64()
		return aerr == nil && berr == nil && af == bf
	case KindArray:
		if len(a.Elems) != len(b.Elems) {
			return false
		}
		for i := range a.Elems {
			if !Equal(a.Elems[i], b.Elems[i]) {
				return false
			}
		}
		return true
	case KindObject:
		if len(a.Fields) != len(b.Fields) {
			return false
		}
		for _, f := range a.Fields {
			other := b.Get(f.Key)
			if other == nil || !Equal(f.Value, other) {
				return false
			}
		}
		return true
	}
	return false
}
