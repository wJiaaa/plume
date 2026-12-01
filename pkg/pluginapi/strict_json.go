// 拒绝重复键、尾随垃圾与精度截断的严格 JSON AST 节点模型与解析入口。
package pluginapi

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// --- 严格 RFC 8259 JSON 解析器（拒绝无效 UTF-8、重复键、尾随值、孤立代理、深度 > maxDepth、非精确整数） ---

type jKind uint8

const (
	jNull jKind = iota
	jBool
	jNumber
	jString
	jArray
	jObject
)

type jsonField struct {
	key string
	val *jsonNode
}

type jsonNode struct {
	kind   jKind
	boolV  bool
	strV   string
	numRaw string
	isInt  bool
	elems  []*jsonNode
	fields []jsonField
	index  map[string]int
	raw    []byte
}

func (n *jsonNode) get(key string) *jsonNode {
	if n == nil || n.kind != jObject {
		return nil
	}
	i, ok := n.index[key]
	if !ok {
		return nil
	}
	return n.fields[i].val
}

func (n *jsonNode) asString() (string, error) {
	if n == nil || n.kind != jString {
		return "", fmt.Errorf("expected string")
	}
	return n.strV, nil
}

func (n *jsonNode) asBool() (bool, error) {
	if n == nil || n.kind != jBool {
		return false, fmt.Errorf("expected boolean")
	}
	return n.boolV, nil
}

func (n *jsonNode) asExactInt64() (int64, error) {
	if n == nil || n.kind != jNumber || !n.isInt {
		return 0, fmt.Errorf("expected exact decimal integer")
	}
	v, err := strconv.ParseInt(n.numRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("integer out of range")
	}
	return v, nil
}

func (n *jsonNode) asExactUint16() (uint16, error) {
	v, err := n.asExactInt64()
	if err != nil || v < 0 || v > math.MaxUint16 {
		return 0, fmt.Errorf("expected uint16 integer")
	}
	return uint16(v), nil
}

func (n *jsonNode) asExactUint64() (uint64, error) {
	if n == nil || n.kind != jNumber || !n.isInt || strings.HasPrefix(n.numRaw, "-") {
		return 0, fmt.Errorf("expected non-negative exact integer")
	}
	v, err := strconv.ParseUint(n.numRaw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("uint64 out of range")
	}
	return v, nil
}

type strictJSONParser struct {
	src      []byte
	pos      int
	maxDepth int
}

func parseStrictJSON(src []byte, maxDepth int) (*jsonNode, error) {
	if !utf8.Valid(src) {
		return nil, fmt.Errorf("input is not valid UTF-8")
	}
	p := &strictJSONParser{src: src, maxDepth: maxDepth}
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

func (p *strictJSONParser) skipWS() {
	for p.pos < len(p.src) {
		switch p.src[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *strictJSONParser) parseValue(depth int) (*jsonNode, error) {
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
		return p.parseStringNode()
	case 't':
		return p.parseLiteral("true", &jsonNode{kind: jBool, boolV: true})
	case 'f':
		return p.parseLiteral("false", &jsonNode{kind: jBool, boolV: false})
	case 'n':
		return p.parseLiteral("null", &jsonNode{kind: jNull})
	default:
		if p.src[p.pos] == '-' || (p.src[p.pos] >= '0' && p.src[p.pos] <= '9') {
			return p.parseNumber()
		}
		return nil, fmt.Errorf("invalid JSON token at offset %d", p.pos)
	}
}

func (p *strictJSONParser) parseLiteral(lit string, node *jsonNode) (*jsonNode, error) {
	start := p.pos
	if p.pos+len(lit) > len(p.src) || string(p.src[p.pos:p.pos+len(lit)]) != lit {
		return nil, fmt.Errorf("invalid literal at offset %d", p.pos)
	}
	p.pos += len(lit)
	node.raw = p.src[start:p.pos]
	return node, nil
}
