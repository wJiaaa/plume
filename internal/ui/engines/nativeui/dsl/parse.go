// parse.go 实现 ```ui 严格模式 DSL 解析器（同时支持 JSX/XML 标签语法与 JSON 组件树），拒绝 HTML/脚本注入；
// 并从流式未闭合的 Chart.data/Table.rows 数组中提取已写完的元素。
package dsl

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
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
	if Executable(trimmed) {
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
	blk := &Block{Data: map[string]any{}, FromJSON: true}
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
	if err := applyJSONNodeProps(n, m); err != nil {
		return nil, err
	}
	if err := parseJSONNodeChildren(n, m["children"], depth); err != nil {
		return nil, err
	}
	return n, nil
}

func applyJSONNodeProps(n *Node, m map[string]any) error {
	if props, ok := m["props"].(map[string]any); ok {
		pKeys := sortedMapKeys(props)
		for _, k := range pKeys {
			if err := setJSONProp(n, k, props[k]); err != nil {
				return err
			}
		}
	}
	for _, k := range sortedMapKeys(m) {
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
			return err
		}
	}
	return nil
}

func parseJSONNodeChildren(n *Node, rawKids any, depth int) error {
	if rawKids == nil {
		return nil
	}
	switch kids := rawKids.(type) {
	case string:
		if n.Text == "" {
			n.Text = kids
		}
		return nil
	case []any:
		for _, item := range kids {
			if s, ok := item.(string); ok {
				n.Children = append(n.Children, &Node{Type: CompText, Props: map[string]PropValue{}, Text: s, Complete: true, OpenComplete: true})
				continue
			}
			child, err := jsonToNode(item, depth+1)
			if err != nil {
				return err
			}
			n.Children = append(n.Children, child)
		}
		return nil
	default:
		return errors.New("invalid_children: children must be array or string")
	}
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func setJSONProp(n *Node, k string, v any) error {
	// 跳过空白属性名，避免非法 JSON 键进入 Props/PropOrder 污染后续求值与标识符扫描。
	if strings.TrimSpace(k) == "" {
		return nil
	}
	if IsForbiddenPropName(k) {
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
	selfClose, err := p.parseElementAttrs(node, tag)
	if err != nil {
		return nil, err
	}
	if selfClose {
		return node, nil
	}
	if err := p.parseElementBody(node, tag, depth); err != nil {
		return nil, err
	}
	return node, nil
}

func (p *tagParser) parseElementAttrs(node *Node, tag string) (bool, error) {
	for {
		p.skipWSAndComments()
		if p.pos >= len(p.src) {
			return false, fmt.Errorf("unclosed_tag: <%s>", tag)
		}
		if strings.HasPrefix(p.src[p.pos:], "/>") {
			p.pos += 2
			node.OpenComplete = true
			node.Complete = true
			return true, nil
		}
		if p.src[p.pos] == '>' {
			p.pos++
			node.OpenComplete = true
			return false, nil
		}
		key := p.readIdentMax(maxAttrIdentBytes + 1)
		if len(key) > maxAttrIdentBytes {
			return false, fmt.Errorf("invalid_attr: attribute name exceeds %d characters in <%s>", maxAttrIdentBytes, tag)
		}
		if key == "" {
			return false, fmt.Errorf("invalid_attr: unexpected char %q in <%s>", p.src[p.pos], tag)
		}
		if IsForbiddenPropName(key) {
			return false, fmt.Errorf("unsafe_prop: attribute %q is forbidden", key)
		}
		p.skipWSAndComments()
		if p.pos < len(p.src) && p.src[p.pos] == '=' {
			p.pos++
			p.skipWSAndComments()
			pv, err := p.parsePropValue()
			if err != nil {
				return false, fmt.Errorf("invalid_attr %s on <%s>: %w", key, tag, err)
			}
			recordProp(node, key, pv)
			continue
		}
		recordProp(node, key, PropValue{Raw: true})
	}
}

func (p *tagParser) parseElementBody(node *Node, tag string, depth int) error {
	var textBuf strings.Builder
	for {
		if p.pos >= len(p.src) {
			return fmt.Errorf("unclosed_tag: missing </%s>", tag)
		}
		if strings.HasPrefix(p.src[p.pos:], "</") {
			p.pos += 2
			closeTag := p.readIdent()
			p.skipWSAndComments()
			if closeTag != tag || p.pos >= len(p.src) || p.src[p.pos] != '>' {
				return fmt.Errorf("mismatched_tag: expected </%s>, got </%s>", tag, closeTag)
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
				return err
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
	return nil
}

func (p *tagParser) readIdent() string {
	return p.readIdentMax(len(p.src) - p.pos)
}

func (p *tagParser) readIdentMax(maxBytes int) string {
	start := p.pos
	p.pos = WordEnd(p.src, start, min(len(p.src), start+maxBytes), true)
	return p.src[start:p.pos]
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
	s, next, err := ScanQuoted(p.src, p.pos, quote)
	p.pos = next
	return s, err
}

func (p *tagParser) readBalanced(openCh, closeCh byte) (string, error) {
	s, next, err := ScanBalanced(p.src, p.pos, openCh, closeCh)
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
		return pv.IsEx || len(ToSlice(pv.Raw)) > 0
	case CompTable:
		pv, ok := node.Props["rows"]
		if !ok {
			return false
		}
		return pv.IsEx || len(ToSlice(pv.Raw)) > 0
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
	budget := NewEvalBudget(MaxEvalSteps)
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
				if budget.Exhausted() {
					return out, nil
				}
				elemStart = i + 1
			}
		}
	}
	return out, nil
}

func decodeCompletedElem(seg string, budget *EvalBudget) (any, bool) {
	if budget.Exhausted() {
		return nil, false
	}
	s := strings.TrimSpace(seg)
	if s == "" {
		return nil, false
	}
	if err := budget.Spend(len(s)/8 + 1); err != nil {
		return nil, false
	}
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		return v, true
	}
	if val, err := EvalExprWithBudget(s, nil, budget, 0); err == nil {
		return val, true
	}
	return nil, false
}

func isOpenTagPrefix(rest string) bool {
	return rest == "<" || rest == "</" || rest == "<!" || rest == "<!-"
}
