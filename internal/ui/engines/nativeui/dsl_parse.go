// dsl_parse.go 实现 ```ui 声明式 DSL 解析器（同时支持 JSX/XML 标签语法与 JSON 组件树），拒绝 HTML/脚本注入；
// 并从流式未闭合的 Chart.data/Table.rows 数组中提取已写完的元素。
package nativeui

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Parse 解析 ```ui 源码为 AST（尚未展开 Each 与校验动态门限），遇未知组件/脚本属性/语法破损立即返回错误。
func Parse(src string) (*Block, error) {
	if len(src) > MaxSourceBytes {
		return nil, fmt.Errorf("source_too_large: ui block exceeds %d bytes", MaxSourceBytes)
	}
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return nil, errors.New("empty_block: empty ui block")
	}
	if executable(trimmed) {
		return nil, errors.New("unsafe_payload: script or executable scheme is forbidden")
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return parseJSONBlock(trimmed)
	}
	return parseTagBlock(trimmed)
}

func parseJSONBlock(trimmed string) (*Block, error) {
	var raw any
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return nil, fmt.Errorf("invalid_json: %w", err)
	}
	blk := &Block{Data: map[string]any{}}
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			n, err := jsonToNode(item, 0)
			if err != nil {
				return nil, err
			}
			blk.Roots = append(blk.Roots, n)
		}
	case map[string]any:
		if data, ok := v["data"].(map[string]any); ok {
			blk.Data = data
		}
		if children, ok := v["children"].([]any); ok && v["type"] == nil && v["component"] == nil {
			for _, item := range children {
				n, err := jsonToNode(item, 0)
				if err != nil {
					return nil, err
				}
				blk.Roots = append(blk.Roots, n)
			}
		} else {
			n, err := jsonToNode(v, 0)
			if err != nil {
				return nil, err
			}
			blk.Roots = []*Node{n}
		}
	default:
		return nil, errors.New("invalid_json: root must be object or array")
	}
	if len(blk.Roots) == 0 {
		return nil, errors.New("empty_block: no root components")
	}
	return blk, nil
}

func jsonToNode(raw any, depth int) (*Node, error) {
	if depth > MaxNestDepth {
		return nil, fmt.Errorf("max_depth: nesting exceeds %d", MaxNestDepth)
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("invalid_node: component must be an object")
	}
	typ, _ := m["type"].(string)
	if typ == "" {
		typ, _ = m["component"].(string)
	}
	if !AllowedComponents[typ] {
		return nil, fmt.Errorf("unknown_component: %q is not an allowed component", typ)
	}
	n := &Node{Type: typ, Props: map[string]PropValue{}, Complete: true, OpenComplete: true}
	if txt, ok := m["text"].(string); ok {
		n.Text = txt
	}
	if props, ok := m["props"].(map[string]any); ok {
		pKeys := make([]string, 0, len(props))
		for k := range props {
			pKeys = append(pKeys, k)
		}
		sort.Strings(pKeys)
		for _, k := range pKeys {
			if err := setJSONProp(n, k, props[k]); err != nil {
				return nil, err
			}
		}
	}
	topKeys := make([]string, 0, len(m))
	for k := range m {
		topKeys = append(topKeys, k)
	}
	sort.Strings(topKeys)
	for _, k := range topKeys {
		v := m[k]
		if k == "type" || k == "component" || k == "props" || k == "children" || k == "data" {
			continue
		}
		if k == "text" {
			if s, ok := v.(string); ok {
				n.Text = s
			}
			continue
		}
		if err := setJSONProp(n, k, v); err != nil {
			return nil, err
		}
	}
	if rawKids, ok := m["children"]; ok && rawKids != nil {
		switch kids := rawKids.(type) {
		case string:
			if n.Text == "" {
				n.Text = kids
			}
		case []any:
			for _, item := range kids {
				if s, ok := item.(string); ok {
					n.Children = append(n.Children, &Node{Type: CompText, Props: map[string]PropValue{}, Text: s, Complete: true, OpenComplete: true})
					continue
				}
				child, err := jsonToNode(item, depth+1)
				if err != nil {
					return nil, err
				}
				n.Children = append(n.Children, child)
			}
		default:
			return nil, errors.New("invalid_children: children must be array or string")
		}
	}
	return n, nil
}

func setJSONProp(n *Node, k string, v any) error {
	if isForbiddenPropName(k) {
		return fmt.Errorf("unsafe_prop: attribute %q is forbidden", k)
	}
	if s, ok := v.(string); ok && len(s) >= 2 && s[0] == '{' && s[len(s)-1] == '}' && !strings.Contains(s[1:len(s)-1], ":") {
		if expr := strings.TrimSpace(s[1 : len(s)-1]); expr != "" && !strings.ContainsAny(expr, "\n\r") {
			recordProp(n, k, PropValue{Expr: expr, IsEx: true})
			return nil
		}
	}
	recordProp(n, k, PropValue{Raw: v})
	return nil
}

func recordProp(n *Node, k string, pv PropValue) {
	if _, exists := n.Props[k]; !exists {
		n.PropOrder = append(n.PropOrder, k)
	}
	n.Props[k] = pv
}

func isForbiddenPropName(k string) bool {
	if forbiddenProps[k] {
		return true
	}
	low := strings.ToLower(k)
	return strings.HasPrefix(low, "on") && len(low) > 2
}

type tagParser struct {
	src string
	pos int
}

func parseTagBlock(src string) (*Block, error) {
	p := &tagParser{src: src}
	blk := &Block{Data: map[string]any{}}
	for {
		p.skipWSAndComments()
		if p.pos >= len(p.src) {
			break
		}
		if p.src[p.pos] != '<' {
			return nil, fmt.Errorf("syntax_error: expected '<' at offset %d", p.pos)
		}
		n, err := p.parseElement(0)
		if err != nil {
			return nil, err
		}
		blk.Roots = append(blk.Roots, n)
	}
	if len(blk.Roots) == 0 {
		return nil, errors.New("empty_block: no root components")
	}
	return blk, nil
}

func (p *tagParser) skipWSAndComments() {
	for p.pos < len(p.src) {
		for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
			p.pos++
		}
		if strings.HasPrefix(p.src[p.pos:], "<!--") {
			end := strings.Index(p.src[p.pos+4:], "-->")
			if end < 0 {
				p.pos = len(p.src)
				return
			}
			p.pos += 4 + end + 3
			continue
		}
		if strings.HasPrefix(p.src[p.pos:], "//") {
			nl := strings.IndexByte(p.src[p.pos:], '\n')
			if nl < 0 {
				p.pos = len(p.src)
				return
			}
			p.pos += nl + 1
			continue
		}
		break
	}
}

func (p *tagParser) parseElement(depth int) (*Node, error) {
	if depth > MaxNestDepth {
		return nil, fmt.Errorf("max_depth: nesting exceeds %d", MaxNestDepth)
	}
	p.pos++ // skip '<'
	tag := p.readIdent()
	if !AllowedComponents[tag] {
		return nil, fmt.Errorf("unknown_component: <%s> is not an allowed component", tag)
	}
	node := &Node{Type: tag, Props: map[string]PropValue{}}
	for {
		p.skipWSAndComments()
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unclosed_tag: <%s>", tag)
		}
		if strings.HasPrefix(p.src[p.pos:], "/>") {
			p.pos += 2
			node.OpenComplete = true
			node.Complete = true
			return node, nil
		}
		if p.src[p.pos] == '>' {
			p.pos++
			node.OpenComplete = true
			break
		}
		key := p.readIdentMax(maxAttrIdentBytes + 1)
		if len(key) > maxAttrIdentBytes {
			return nil, fmt.Errorf("invalid_attr: attribute name exceeds %d characters in <%s>", maxAttrIdentBytes, tag)
		}
		if key == "" {
			return nil, fmt.Errorf("invalid_attr: unexpected char %q in <%s>", p.src[p.pos], tag)
		}
		if isForbiddenPropName(key) {
			return nil, fmt.Errorf("unsafe_prop: attribute %q is forbidden", key)
		}
		p.skipWSAndComments()
		if p.pos < len(p.src) && p.src[p.pos] == '=' {
			p.pos++
			p.skipWSAndComments()
			pv, err := p.parsePropValue()
			if err != nil {
				return nil, fmt.Errorf("invalid_attr %s on <%s>: %w", key, tag, err)
			}
			recordProp(node, key, pv)
		} else {
			recordProp(node, key, PropValue{Raw: true})
		}
	}

	var textBuf strings.Builder
	for {
		if p.pos >= len(p.src) {
			return nil, fmt.Errorf("unclosed_tag: missing </%s>", tag)
		}
		if strings.HasPrefix(p.src[p.pos:], "</") {
			p.pos += 2
			closeTag := p.readIdent()
			p.skipWSAndComments()
			if closeTag != tag || p.pos >= len(p.src) || p.src[p.pos] != '>' {
				return nil, fmt.Errorf("mismatched_tag: expected </%s>, got </%s>", tag, closeTag)
			}
			p.pos++
			node.Complete = true
			break
		}
		if strings.HasPrefix(p.src[p.pos:], "<!--") {
			p.skipWSAndComments()
			continue
		}
		if p.src[p.pos] == '<' {
			child, err := p.parseElement(depth + 1)
			if err != nil {
				return nil, err
			}
			node.Children = append(node.Children, child)
			continue
		}
		start := p.pos
		for p.pos < len(p.src) && p.src[p.pos] != '<' {
			p.pos++
		}
		seg := strings.TrimSpace(p.src[start:p.pos])
		if seg != "" {
			if textBuf.Len() > 0 {
				textBuf.WriteByte(' ')
			}
			textBuf.WriteString(seg)
		}
	}
	node.Text = textBuf.String()
	return node, nil
}

func (p *tagParser) readIdent() string {
	return p.readIdentMax(len(p.src) - p.pos)
}

func (p *tagParser) readIdentMax(maxBytes int) string {
	start := p.pos
	p.pos = wordEnd(p.src, start, min(len(p.src), start+maxBytes), true)
	return p.src[start:p.pos]
}

// wordEnd 返回从 pos 起的名称在何处结束，不越过 limit；各种语言的字母与数字都算，中文列名和变量名不必加引号。
func wordEnd(src string, pos, limit int, dash bool) int {
	for pos < limit {
		ch := src[pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || (dash && ch == '-') {
			pos++
			continue
		}
		if ch < utf8.RuneSelf {
			break
		}
		r, size := utf8.DecodeRuneInString(src[pos:limit])
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			break
		}
		pos += size
	}
	return pos
}

func (p *tagParser) parsePropValue() (PropValue, error) {
	if p.pos >= len(p.src) {
		return PropValue{}, errors.New("unexpected end of attribute")
	}
	ch := p.src[p.pos]
	if ch == '"' || ch == '\'' {
		s, err := p.readQuoted(ch)
		return PropValue{Raw: s}, err
	}
	if ch == '{' {
		expr, err := p.readBalanced('{', '}')
		if err != nil {
			return PropValue{}, err
		}
		expr = strings.TrimSpace(expr)
		// 优先尝试作为 JSON 字面量（数组/对象/数字/布尔）解析，否则作为安全表达式保留。
		if strings.HasPrefix(expr, "[") || strings.HasPrefix(expr, "{") {
			var decoded any
			if err := json.Unmarshal([]byte(expr), &decoded); err == nil {
				return PropValue{Raw: decoded}, nil
			}
		}
		return PropValue{Expr: expr, IsEx: true}, nil
	}
	start := p.pos
	for p.pos < len(p.src) && !unicode.IsSpace(rune(p.src[p.pos])) && p.src[p.pos] != '>' && p.src[p.pos] != '/' {
		p.pos++
	}
	tok := p.src[start:p.pos]
	if tok == "true" || tok == "false" {
		return PropValue{Raw: tok == "true"}, nil
	}
	if f, err := strconv.ParseFloat(tok, 64); err == nil {
		return PropValue{Raw: f}, nil
	}
	return PropValue{Raw: tok}, nil
}

func (p *tagParser) readQuoted(quote byte) (string, error) {
	s, next, err := scanQuoted(p.src, p.pos, quote)
	p.pos = next
	return s, err
}

func (p *tagParser) readBalanced(openCh, closeCh byte) (string, error) {
	s, next, err := scanBalanced(p.src, p.pos, openCh, closeCh)
	p.pos = next
	return s, err
}

func tryPartialArray(slice string, allowPartial bool, maxElems int, limitCode string) (PropValue, bool, error) {
	if !allowPartial || !strings.HasPrefix(strings.TrimSpace(slice), "[") {
		return PropValue{}, false, nil
	}
	arrStart := strings.IndexByte(slice, '[')
	elems, err := extractCompletedArrayElements(slice[arrStart:], maxElems, limitCode)
	if err != nil || len(elems) == 0 {
		return PropValue{}, false, err
	}
	return PropValue{Raw: elems}, true, nil
}

func hasPartialStreamData(node *Node) bool {
	if node == nil {
		return false
	}
	switch node.Type {
	case CompChart:
		pv, ok := node.Props["data"]
		if !ok {
			return false
		}
		return pv.IsEx || len(toSlice(pv.Raw)) > 0
	case CompTable:
		pv, ok := node.Props["rows"]
		if !ok {
			return false
		}
		return pv.IsEx || len(toSlice(pv.Raw)) > 0
	default:
		return false
	}
}

// extractCompletedArrayElements 从未闭合的 JSON/字面量数组前缀中提取已写完的顶级元素；
// 全部元素共享同一份 MaxEvalSteps 预算，步数耗尽后立即停止并返回已提取前缀。
func extractCompletedArrayElements(raw string, maxElems int, limitCode string) ([]any, error) {
	if len(raw) == 0 || raw[0] != '[' {
		return nil, nil
	}
	var out []any
	budget := newEvalBudget(MaxEvalSteps)
	depth := 0
	inQuote := byte(0)
	elemStart := 1
	for i := 1; i < len(raw); i++ {
		ch := raw[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(raw) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case '{', '[', '(':
			depth++
		case '}', ')', ']':
			if ch == ']' && depth == 0 {
				if v, ok := decodeCompletedElem(raw[elemStart:i], budget); ok {
					out = append(out, v)
					if len(out) > maxElems {
						return nil, fmt.Errorf("%s: exceeds %d elements", limitCode, maxElems)
					}
				}
				return out, nil
			}
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				if v, ok := decodeCompletedElem(raw[elemStart:i], budget); ok {
					out = append(out, v)
					if len(out) > maxElems {
						return nil, fmt.Errorf("%s: exceeds %d elements", limitCode, maxElems)
					}
				}
				if budget.exhausted() {
					return out, nil
				}
				elemStart = i + 1
			}
		}
	}
	return out, nil
}

func decodeCompletedElem(seg string, budget *evalBudget) (any, bool) {
	if budget.exhausted() {
		return nil, false
	}
	s := strings.TrimSpace(seg)
	if s == "" {
		return nil, false
	}
	if err := budget.spend(len(s)/8 + 1); err != nil {
		return nil, false
	}
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		return v, true
	}
	if val, err := evalExprWithBudget(s, nil, budget, 0); err == nil {
		return val, true
	}
	return nil, false
}

// parseItems 读取以逗号分隔的各项，直到 end。
func (e *exprParser) parseItems(end string) (any, error) {
	out := make([]any, 0)
	if e.match(end) {
		return out, nil
	}
	for {
		if len(out) >= maxLiteralEntries {
			return nil, fmt.Errorf("expr_literal_limit: array exceeds %d items", maxLiteralEntries)
		}
		v, err := e.parseTernary()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		if e.match(",") {
			if e.match(end) {
				break
			}
			continue
		}
		// 两个对象或两组坐标之间漏写逗号很常见，照样往下读。
		if e.skipWS(); e.pos < len(e.src) && (e.src[e.pos] == '{' || e.src[e.pos] == '[') {
			continue
		}
		if !e.match(end) {
			return nil, fmt.Errorf("expected ',' or %q in list", end)
		}
		break
	}
	return out, nil
}

// parseBraced 读取不是对象的花括号：{0, 5} 是坐标，按数组读；算式外多套的一层 {a*2} 取里面的值。
func (e *exprParser) parseBraced() (any, error) {
	v, err := e.parseItems("}")
	if list, ok := v.([]any); ok && err == nil && len(list) == 1 {
		return list[0], nil
	}
	return v, err
}

func (e *exprParser) peekColon() bool {
	e.skipWS()
	return e.pos < len(e.src) && e.src[e.pos] == ':'
}

// keepName 记住 name 当前的取值，返回的函数把它恢复原样。
func keepName(scope map[string]any, name string) func() {
	prev, had := scope[name]
	return func() {
		if had {
			scope[name] = prev
		} else {
			delete(scope, name)
		}
	}
}

// matchWord 匹配写成单词的运算符，如 not、and、or；后面还连着字母时不算。
func (e *exprParser) matchWord(word string) bool {
	e.skipWS()
	if wordEnd(e.src, e.pos, len(e.src), false) != e.pos+len(word) || !strings.HasPrefix(e.src[e.pos:], word) {
		return false
	}
	e.pos += len(word)
	return true
}

// parseArgs 读取函数的参数，直到右括号。
func (e *exprParser) parseArgs(fn string) ([]any, error) {
	var args []any
	if e.match(")") {
		return nil, nil
	}
	for {
		arg, err := e.parseTernary()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if e.match(",") {
			continue
		}
		if !e.match(")") {
			return nil, fmt.Errorf("unclosed call %s(", fn)
		}
		return args, nil
	}
}

// scriptMembers 是模型常按脚本语言写的成员，对应到等价的内置函数；空串表示原样返回。
var scriptMembers = map[string]string{
	"toFixed": "round", "toUpperCase": "upper", "toLowerCase": "lower", "toString": "", "toLocaleString": "",
}

// scriptMember 处理 x.toFixed(2)、list.length 这类写法；不属于这类时 ok 为 false。
func (e *exprParser) scriptMember(cur any, field string) (v any, ok bool, err error) {
	if _, isMap := cur.(map[string]any); field == "length" && !isMap {
		v, err = applyWhitelistFunc("len", []any{cur}, e.budget)
		return v, true, err
	}
	fn, known := scriptMembers[field]
	if !known || !e.match("(") {
		return nil, false, nil
	}
	args, err := e.parseArgs(field)
	if err != nil || fn == "" {
		return cur, true, err
	}
	v, err = applyWhitelistFunc(fn, append([]any{cur}, args...), e.budget)
	return v, true, err
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isOpenTagPrefix(rest string) bool {
	return rest == "<" || rest == "</" || rest == "<!" || rest == "<!-"
}
