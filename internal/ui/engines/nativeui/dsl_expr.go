// dsl_expr.go 实现白名单安全表达式求值器（零脚本执行、零任意函数调用），支持步数预算、对象/数组字面量、map/range 与减法回退。
package nativeui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxExprDepth       = 64
	maxExprStringBytes = 64 * 1024
	maxLiteralEntries  = 1000
	maxValueSizeBytes  = 256 * 1024
)

func checkValueSize(v any, budget *evalBudget) error {
	size := 0
	return measureValueSize(v, budget, &size)
}

// measureValueSize 按展开口径累计体积（不做引用去重），防止共享数组/对象 DAG 绕过步数上限炸内存。
func measureValueSize(v any, budget *evalBudget, size *int) error {
	if err := budget.tick(); err != nil {
		return err
	}
	switch x := v.(type) {
	case string:
		*size += max(1, len(x))
	case []any:
		*size += 1
		if *size > maxValueSizeBytes {
			return fmt.Errorf("expr_size_limit: value expansion exceeds %d bytes", maxValueSizeBytes)
		}
		for _, it := range x {
			if err := measureValueSize(it, budget, size); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		*size += 1
		if *size > maxValueSizeBytes {
			return fmt.Errorf("expr_size_limit: value expansion exceeds %d bytes", maxValueSizeBytes)
		}
		for k, it := range x {
			*size += max(1, len(k))
			if err := measureValueSize(it, budget, size); err != nil {
				return err
			}
		}
		return nil
	default:
		*size += 1
	}
	if *size > maxValueSizeBytes {
		return fmt.Errorf("expr_size_limit: value expansion exceeds %d bytes", maxValueSizeBytes)
	}
	return nil
}

// EvalExpr 仅支持白名单安全表达式：字面量、路径索引、算术/比较/逻辑/三元、map/range 与纯聚合/格式化函数。
func EvalExpr(expr string, scope map[string]any) (any, error) {
	return evalExprWithBudget(expr, scope, newEvalBudget(MaxEvalSteps), 0)
}

func evalExprWithBudget(expr string, scope map[string]any, budget *evalBudget, baseDepth int) (any, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", nil
	}
	p := &exprParser{src: expr, scope: scope, budget: budget, depth: baseDepth}
	val, err := p.parseTernary()
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos < len(p.src) {
		return nil, fmt.Errorf("unexpected token %q in expression", p.src[p.pos:])
	}
	return val, nil
}

type exprParser struct {
	src    string
	pos    int
	depth  int
	scope  map[string]any
	budget *evalBudget
}

func (e *exprParser) enter() error {
	if err := e.budget.tick(); err != nil {
		return err
	}
	e.depth++
	if e.depth > maxExprDepth {
		return fmt.Errorf("expr_depth: expression nesting exceeds %d", maxExprDepth)
	}
	return nil
}

func (e *exprParser) skipWS() {
	for e.pos < len(e.src) && unicode.IsSpace(rune(e.src[e.pos])) {
		e.pos++
	}
}

func (e *exprParser) match(tok string) bool {
	e.skipWS()
	if strings.HasPrefix(e.src[e.pos:], tok) {
		e.pos += len(tok)
		return true
	}
	return false
}

func (e *exprParser) parseTernary() (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	cond, err := e.parseOr()
	if err != nil || !e.match("?") {
		return cond, err
	}
	thenV, err := e.parseTernary()
	if err != nil {
		return nil, err
	}
	if !e.match(":") {
		return nil, fmt.Errorf("expected ':' in ternary expression")
	}
	elseV, err := e.parseTernary()
	if err != nil {
		return nil, err
	}
	if isTruthy(cond) {
		return thenV, nil
	}
	return elseV, nil
}

func (e *exprParser) parseOr() (any, error) {
	left, err := e.parseAnd()
	if err != nil {
		return nil, err
	}
	for e.match("||") {
		if err := e.budget.tick(); err != nil {
			return nil, err
		}
		right, err := e.parseAnd()
		if err != nil {
			return nil, err
		}
		left = isTruthy(left) || isTruthy(right)
	}
	return left, nil
}

func (e *exprParser) parseAnd() (any, error) {
	left, err := e.parseCompare()
	if err != nil {
		return nil, err
	}
	for e.match("&&") {
		if err := e.budget.tick(); err != nil {
			return nil, err
		}
		right, err := e.parseCompare()
		if err != nil {
			return nil, err
		}
		left = isTruthy(left) && isTruthy(right)
	}
	return left, nil
}

func (e *exprParser) parseCompare() (any, error) {
	left, err := e.parseAdd()
	if err != nil {
		return nil, err
	}
	for {
		op := ""
		for _, cand := range []string{"==", "!=", "<=", ">=", "<", ">"} {
			if e.match(cand) {
				op = cand
				break
			}
		}
		if op == "" {
			return left, nil
		}
		if err := e.budget.tick(); err != nil {
			return nil, err
		}
		right, err := e.parseAdd()
		if err != nil {
			return nil, err
		}
		left = compareValues(left, right, op)
	}
}

func (e *exprParser) parseAdd() (any, error) {
	left, err := e.parseMul()
	if err != nil {
		return nil, err
	}
	for {
		if e.match("+") {
			if err := e.budget.tick(); err != nil {
				return nil, err
			}
			right, err := e.parseMul()
			if err != nil {
				return nil, err
			}
			_, s1 := left.(string)
			_, s2 := right.(string)
			if s1 || s2 {
				a, b := formatAny(left), formatAny(right)
				if len(a)+len(b) > maxExprStringBytes {
					return nil, fmt.Errorf("expr_string_limit: concatenated string exceeds %d bytes", maxExprStringBytes)
				}
				left = a + b
			} else {
				left = toFloat(left) + toFloat(right)
			}
			continue
		}
		if e.match("-") {
			if err := e.budget.tick(); err != nil {
				return nil, err
			}
			right, err := e.parseMul()
			if err != nil {
				return nil, err
			}
			left = toFloat(left) - toFloat(right)
			continue
		}
		return left, nil
	}
}

func (e *exprParser) parseMul() (any, error) {
	left, err := e.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		if e.match("*") {
			if err := e.budget.tick(); err != nil {
				return nil, err
			}
			right, err := e.parseUnary()
			if err != nil {
				return nil, err
			}
			left = toFloat(left) * toFloat(right)
			continue
		}
		if e.match("/") {
			if err := e.budget.tick(); err != nil {
				return nil, err
			}
			right, err := e.parseUnary()
			if err != nil {
				return nil, err
			}
			if d := toFloat(right); d == 0 {
				left = 0.0
			} else {
				left = toFloat(left) / d
			}
			continue
		}
		if e.match("%") {
			if err := e.budget.tick(); err != nil {
				return nil, err
			}
			right, err := e.parseUnary()
			if err != nil {
				return nil, err
			}
			if d := toFloat(right); d == 0 {
				left = 0.0
			} else {
				left = math.Mod(toFloat(left), d)
			}
			continue
		}
		return left, nil
	}
}

func (e *exprParser) parseUnary() (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	if e.match("!") {
		v, err := e.parseUnary()
		return !isTruthy(v), err
	}
	if e.match("-") {
		v, err := e.parseUnary()
		return -toFloat(v), err
	}
	return e.parsePrimary()
}

func (e *exprParser) parsePrimary() (any, error) {
	if err := e.budget.tick(); err != nil {
		return nil, err
	}
	e.skipWS()
	if e.pos >= len(e.src) {
		return nil, fmt.Errorf("unexpected end of expression")
	}
	ch := e.src[e.pos]
	if ch == '(' {
		e.pos++
		v, err := e.parseTernary()
		if err != nil {
			return nil, err
		}
		if !e.match(")") {
			return nil, fmt.Errorf("unclosed '('")
		}
		return e.resolvePath(v)
	}
	if ch == '"' || ch == '\'' {
		s, next, err := scanQuoted(e.src, e.pos, ch)
		e.pos = next
		return s, err
	}
	if ch == '[' {
		v, err := e.parseArrayLiteral()
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	if ch == '{' {
		v, err := e.parseObjectLiteral()
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	if ch >= '0' && ch <= '9' {
		start := e.pos
		for e.pos < len(e.src) && ((e.src[e.pos] >= '0' && e.src[e.pos] <= '9') || e.src[e.pos] == '.') {
			e.pos++
		}
		return strconv.ParseFloat(e.src[start:e.pos], 64)
	}
	start := e.pos
	ident := e.readIdent()
	if ident == "" {
		return nil, fmt.Errorf("unexpected char %q", ch)
	}
	// 当 total-used 作为整体不在当前作用域时，回退至首个 '-' 前交由 parseAdd 处理减法。
	if dash := strings.IndexByte(ident, '-'); dash > 0 {
		if _, exists := e.scope[ident]; !exists {
			e.pos = start + dash
			ident = ident[:dash]
		}
	}
	switch ident {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null", "nil":
		return nil, nil
	}
	if e.match("(") {
		v, err := e.evalWhitelistCall(ident)
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	return e.resolvePath(e.scope[ident])
}

func (e *exprParser) parseArrayLiteral() (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	e.pos++ // skip '['
	out := make([]any, 0)
	if e.match("]") {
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
			if e.match("]") {
				break
			}
			continue
		}
		if !e.match("]") {
			return nil, fmt.Errorf("unclosed '['")
		}
		break
	}
	if err := checkValueSize(out, e.budget); err != nil {
		return nil, err
	}
	return out, nil
}

func (e *exprParser) parseObjectLiteral() (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	e.pos++ // skip '{'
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
			s, next, err := scanQuoted(e.src, e.pos, e.src[e.pos])
			if err != nil {
				return nil, err
			}
			e.pos = next
			key = s
		} else {
			key = e.readIdent()
		}
		if key == "" {
			return nil, fmt.Errorf("invalid object key at %q", e.src[e.pos:])
		}
		if !e.match(":") {
			return nil, fmt.Errorf("expected ':' after object key %q", key)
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
	if err := checkValueSize(out, e.budget); err != nil {
		return nil, err
	}
	return out, nil
}

func (e *exprParser) resolvePath(cur any) (any, error) {
	for {
		e.skipWS()
		if e.pos < len(e.src) && e.src[e.pos] == '.' {
			if err := e.budget.tick(); err != nil {
				return nil, err
			}
			e.pos++
			fieldStart := e.pos
			field := e.readIdent()
			if m, ok := cur.(map[string]any); ok {
				if dash := strings.IndexByte(field, '-'); dash > 0 {
					if _, exists := m[field]; !exists {
						e.pos = fieldStart + dash
						field = field[:dash]
					}
				}
				cur = m[field]
			} else {
				if dash := strings.IndexByte(field, '-'); dash > 0 {
					e.pos = fieldStart + dash
				}
				cur = nil
			}
			continue
		}
		if e.pos < len(e.src) && e.src[e.pos] == '[' {
			if err := e.budget.tick(); err != nil {
				return nil, err
			}
			e.pos++
			idxVal, err := e.parseTernary()
			if err != nil {
				return nil, err
			}
			if !e.match("]") {
				return nil, fmt.Errorf("unclosed '['")
			}
			if arr, ok := cur.([]any); ok {
				idx := int(toFloat(idxVal))
				if idx >= 0 && idx < len(arr) {
					cur = arr[idx]
				} else {
					cur = nil
				}
			} else if m, ok := cur.(map[string]any); ok {
				cur = m[formatAny(idxVal)]
			} else {
				cur = nil
			}
			continue
		}
		return cur, nil
	}
}

func (e *exprParser) readIdent() string {
	start := e.pos
	for e.pos < len(e.src) {
		ch := e.src[e.pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			e.pos++
			continue
		}
		break
	}
	return e.src[start:e.pos]
}

func (e *exprParser) evalWhitelistCall(fn string) (any, error) {
	if fn == "map" {
		return e.evalMapCall()
	}
	var args []any
	if !e.match(")") {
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
			break
		}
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
	bodyEnd, err := scanCallArgEnd(e.src, bodyStart)
	if err != nil {
		return nil, fmt.Errorf("unclosed call map(: %w", err)
	}
	bodyExpr := strings.TrimSpace(e.src[bodyStart:bodyEnd])
	e.pos = bodyEnd + 1
	items := toSlice(listVal)
	if len(items) > MaxRangeItems {
		return nil, fmt.Errorf("limit_range: map() input has %d items, exceeds %d", len(items), MaxRangeItems)
	}
	out := make([]any, 0, len(items))
	subScope := make(map[string]any, len(e.scope)+1)
	for k, v := range e.scope {
		subScope[k] = v
	}
	for _, it := range items {
		if err := e.budget.tick(); err != nil {
			return nil, err
		}
		subScope[varName] = it
		v, err := evalExprWithBudget(bodyExpr, subScope, e.budget, e.depth)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := checkValueSize(out, e.budget); err != nil {
		return nil, err
	}
	return out, nil
}

func (e *exprParser) readSimpleIdent() string {
	start := e.pos
	for e.pos < len(e.src) {
		ch := e.src[e.pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			if e.pos == start && ch >= '0' && ch <= '9' {
				return ""
			}
			e.pos++
			continue
		}
		break
	}
	return e.src[start:e.pos]
}
