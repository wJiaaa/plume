// 严格 JSON 词法与语法解析实现（对象、数组、UTF-16 代理对字符串与精确数值）。
package pluginapi

import (
	"fmt"
	"strings"
	"unicode/utf16"
)

func (p *strictJSONParser) parseObject(depth int) (*jsonNode, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++ // '{'
	p.skipWS()
	node := &jsonNode{
		kind:  jObject,
		index: make(map[string]int),
	}
	if p.pos < len(p.src) && p.src[p.pos] == '}' {
		p.pos++
		node.raw = p.src[start:p.pos]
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
		node.index[key] = len(node.fields)
		node.fields = append(node.fields, jsonField{key: key, val: val})
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON object")
		}
		if p.src[p.pos] == '}' {
			p.pos++
			node.raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or '}' in object at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *strictJSONParser) parseArray(depth int) (*jsonNode, error) {
	if depth > p.maxDepth {
		return nil, fmt.Errorf("JSON nesting depth exceeds %d", p.maxDepth)
	}
	start := p.pos
	p.pos++ // '['
	p.skipWS()
	node := &jsonNode{kind: jArray}
	if p.pos < len(p.src) && p.src[p.pos] == ']' {
		p.pos++
		node.raw = p.src[start:p.pos]
		return node, nil
	}
	for {
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		node.elems = append(node.elems, val)
		p.skipWS()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unterminated JSON array")
		}
		if p.src[p.pos] == ']' {
			p.pos++
			node.raw = p.src[start:p.pos]
			return node, nil
		}
		if p.src[p.pos] != ',' {
			return nil, fmt.Errorf("expected ',' or ']' in array at offset %d", p.pos)
		}
		p.pos++
	}
}

func (p *strictJSONParser) parseStringNode() (*jsonNode, error) {
	start := p.pos
	s, err := p.parseString()
	if err != nil {
		return nil, err
	}
	return &jsonNode{kind: jString, strV: s, raw: p.src[start:p.pos]}, nil
}

func (p *strictJSONParser) parseString() (string, error) {
	if p.pos >= len(p.src) || p.src[p.pos] != '"' {
		return "", fmt.Errorf("expected '\"' at offset %d", p.pos)
	}
	p.pos++
	var b strings.Builder
	segStart := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '"' {
			if b.Len() == 0 {
				s := string(p.src[segStart:p.pos])
				p.pos++
				return s, nil
			}
			b.Write(p.src[segStart:p.pos])
			p.pos++
			return b.String(), nil
		}
		if c < 0x20 {
			return "", fmt.Errorf("unescaped control character in JSON string at offset %d", p.pos)
		}
		if c == '\\' {
			b.Write(p.src[segStart:p.pos])
			p.pos++
			if p.pos >= len(p.src) {
				return "", fmt.Errorf("unterminated escape sequence in JSON string")
			}
			esc := p.src[p.pos]
			p.pos++
			switch esc {
			case '"', '\\', '/':
				b.WriteByte(esc)
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				u1, err := p.parseHex4()
				if err != nil {
					return "", err
				}
				if utf16.IsSurrogate(rune(u1)) {
					if u1 < 0xD800 || u1 > 0xDBFF {
						return "", fmt.Errorf("unexpected lone low UTF-16 surrogate")
					}
					if p.pos+2 > len(p.src) || p.src[p.pos] != '\\' || p.src[p.pos+1] != 'u' {
						return "", fmt.Errorf("unpaired high UTF-16 surrogate")
					}
					p.pos += 2
					u2, err := p.parseHex4()
					if err != nil {
						return "", err
					}
					if u2 < 0xDC00 || u2 > 0xDFFF {
						return "", fmt.Errorf("invalid low UTF-16 surrogate")
					}
					b.WriteRune(utf16.DecodeRune(rune(u1), rune(u2)))
				} else {
					b.WriteRune(rune(u1))
				}
			default:
				return "", fmt.Errorf("invalid escape sequence \\%c", esc)
			}
			segStart = p.pos
			continue
		}
		p.pos++
	}
	return "", fmt.Errorf("unterminated JSON string")
}

func (p *strictJSONParser) parseHex4() (uint16, error) {
	if p.pos+4 > len(p.src) {
		return 0, fmt.Errorf("truncated \\uXXXX escape")
	}
	var val uint16
	for i := 0; i < 4; i++ {
		c := p.src[p.pos+i]
		var d uint16
		switch {
		case c >= '0' && c <= '9':
			d = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint16(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			d = uint16(c - 'A' + 10)
		default:
			return 0, fmt.Errorf("invalid hex digit in \\uXXXX escape")
		}
		val = (val << 4) | d
	}
	p.pos += 4
	return val, nil
}

func (p *strictJSONParser) parseNumber() (*jsonNode, error) {
	start := p.pos
	if p.src[p.pos] == '-' {
		p.pos++
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("invalid number at offset %d", start)
		}
	}
	if p.src[p.pos] == '0' {
		p.pos++
		if p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			return nil, fmt.Errorf("leading zero in JSON number at offset %d", start)
		}
	} else if p.src[p.pos] >= '1' && p.src[p.pos] <= '9' {
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	} else {
		return nil, fmt.Errorf("invalid number at offset %d", start)
	}
	isInt := true
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		isInt = false
		p.pos++
		if p.pos >= len(p.src) || p.src[p.pos] < '0' || p.src[p.pos] > '9' {
			return nil, fmt.Errorf("invalid fraction in JSON number at offset %d", start)
		}
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	}
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		isInt = false
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		if p.pos >= len(p.src) || p.src[p.pos] < '0' || p.src[p.pos] > '9' {
			return nil, fmt.Errorf("invalid exponent in JSON number at offset %d", start)
		}
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
	}
	raw := p.src[start:p.pos]
	return &jsonNode{
		kind:   jNumber,
		numRaw: string(raw),
		isInt:  isInt,
		raw:    raw,
	}, nil
}
