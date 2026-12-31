// expr_literals.go 实现表达式数组/对象字面量、模板字符串、map() 迭代与脚本风格成员调用。
package dsl

import (
	"errors"
	"fmt"
	"strings"
)

func (e *exprParser) parseArrayLiteral() (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	e.pos++ // skip '['
	return e.parseItems("]")
}

func (e *exprParser) parseObjectLiteral() (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	e.pos++ // skip '{'
	first := e.pos
	out := make(map[string]any)
	if e.match("}") {
		return out, nil
	}
	for {
		if len(out) >= maxLiteralEntries {
			return nil, fmt.Errorf("expr_literal_limit: object exceeds %d entries", maxLiteralEntries)
		}
		e.skipWS()
		if e.pos >= len(e.src) {
			return nil, fmt.Errorf("unclosed '{'")
		}
		var key string
		if e.src[e.pos] == '"' || e.src[e.pos] == '\'' {
			s, next, err := ScanQuoted(e.src, e.pos, e.src[e.pos])
			if err != nil {
				return nil, err
			}
			e.pos = next
			key = s
		} else {
			key = e.readIdent()
		}
		if len(out) == 0 && !e.peekColon() {
			e.pos = first
			return e.parseBraced()
		}
		if key == "" {
			return nil, fmt.Errorf("invalid object key at %q", TruncateErrSnippet(e.src[e.pos:]))
		}
		if !e.match(":") {
			return nil, fmt.Errorf("expected ':' after object key %q", TruncateErrSnippet(key))
		}
		val, err := e.parseTernary()
		if err != nil {
			return nil, err
		}
		out[key] = val
		if e.match(",") {
			if e.match("}") {
				break
			}
			continue
		}
		if !e.match("}") {
			return nil, fmt.Errorf("unclosed '{'")
		}
		break
	}
	return out, nil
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
		e.skipWS()
		if e.pos < len(e.src) && (e.src[e.pos] == '{' || e.src[e.pos] == '[') {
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

// parseTemplate 求值反引号文字：${算式} 换成算出来的数，其余反斜杠保留，\frac 这类公式命令不会丢；raw 为 String.raw 写法。
func (e *exprParser) parseTemplate(raw bool) (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	var out strings.Builder
	for e.pos++; e.pos < len(e.src); e.pos++ {
		ch := e.src[e.pos]
		hasNext := e.pos+1 < len(e.src)
		var next byte
		if hasNext {
			next = e.src[e.pos+1]
		}
		switch {
		case ch == '`':
			e.pos++
			return out.String(), e.budget.SpendBytes(out.Len())
		case ch == '\\' && hasNext && strings.IndexByte("`$\\", next) >= 0:
			if raw {
				out.WriteByte(ch)
			}
			out.WriteByte(next)
			e.pos++
		case ch == '$' && hasNext && next == '{':
			inner, end, err := ScanBalanced(e.src, e.pos+1, '{', '}')
			if err != nil {
				return nil, err
			}
			val, err := EvalExprWithBudget(strings.TrimSpace(inner), e.scope, e.budget, e.depth)
			if err != nil {
				return nil, err
			}
			text, err := FormatAnyWithBudget(TidyNumber(val), e.budget)
			if err != nil {
				return nil, err
			}
			if out.Len()+len(text) > MaxExprStringBytes {
				return nil, fmt.Errorf("expr_string_limit: template text exceeds %d bytes", MaxExprStringBytes)
			}
			out.WriteString(text)
			e.pos = end - 1
		default:
			out.WriteByte(ch)
		}
		if out.Len() > MaxExprStringBytes {
			return nil, fmt.Errorf("expr_string_limit: template text exceeds %d bytes", MaxExprStringBytes)
		}
	}
	return nil, errors.New("unclosed string literal")
}

func (e *exprParser) evalWhitelistCall(fn string) (any, error) {
	if fn == "map" {
		return e.evalMapCall()
	}
	args, err := e.parseArgs(fn)
	if err != nil {
		return nil, err
	}
	return applyWhitelistFunc(fn, args, e.budget)
}

func (e *exprParser) evalMapCall() (any, error) {
	listVal, err := e.parseTernary()
	if err != nil {
		return nil, err
	}
	if !e.match(",") {
		return nil, fmt.Errorf("map() requires 3 arguments: map(list, item, expr)")
	}
	e.skipWS()
	varName := e.readSimpleIdent()
	if varName == "" {
		return nil, fmt.Errorf("map() second argument must be an identifier")
	}
	if !e.match(",") {
		return nil, fmt.Errorf("map() requires 3 arguments: map(list, item, expr)")
	}
	bodyStart := e.pos
	bodyEnd, err := ScanCallArgEnd(e.src, bodyStart)
	if err != nil {
		return nil, fmt.Errorf("unclosed call map(: %w", err)
	}
	bodyExpr := strings.TrimSpace(e.src[bodyStart:bodyEnd])
	e.pos = bodyEnd + 1
	items, err := ItemsOf(listVal, e.budget)
	if err != nil {
		return nil, err
	}
	if len(items) > MaxRangeItems {
		return nil, fmt.Errorf("limit_range: map() input has %d items, exceeds %d", len(items), MaxRangeItems)
	}
	// 原地借用作用域写入循环变量并在返回时恢复，避免宽 data 作用域下每轮 map 全量复制。
	scope := e.scope
	if scope == nil {
		scope = make(map[string]any, 1)
	}
	defer keepName(scope, varName)()
	defer keepName(scope, "index")()
	out := make([]any, 0, len(items))
	for i, it := range items {
		if err := e.budget.Tick(); err != nil {
			return nil, err
		}
		scope["index"] = float64(i)
		scope[varName] = it
		v, err := EvalExprWithBudget(bodyExpr, scope, e.budget, e.depth)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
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
	if WordEnd(e.src, e.pos, len(e.src), false) != e.pos+len(word) || !strings.HasPrefix(e.src[e.pos:], word) {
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
	"toFixed":        "round",
	"toUpperCase":    "upper",
	"toLowerCase":    "lower",
	"toString":       "",
	"toLocaleString": "",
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

func (e *exprParser) readIdent() string {
	start := e.pos
	e.pos = WordEnd(e.src, start, min(len(e.src), start+maxIdentBytes), true)
	return e.src[start:e.pos]
}

func (e *exprParser) readSimpleIdent() string {
	start := e.pos
	if start < len(e.src) && e.src[start] >= '0' && e.src[start] <= '9' {
		return ""
	}
	e.pos = WordEnd(e.src, start, len(e.src), false)
	return e.src[start:e.pos]
}
