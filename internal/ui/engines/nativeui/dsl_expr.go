// dsl_expr.go 实现白名单安全表达式求值器（零脚本执行、零任意函数调用）。
package nativeui

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// EvalExpr 仅支持白名单安全表达式：字面量、路径索引、算术/比较/逻辑/三元、以及 8 个纯聚合函数。
func EvalExpr(expr string, scope map[string]any) (any, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", nil
	}
	p := &exprParser{src: expr, scope: scope}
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
	src   string
	pos   int
	scope map[string]any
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
			right, err := e.parseMul()
			if err != nil {
				return nil, err
			}
			_, s1 := left.(string)
			_, s2 := right.(string)
			if s1 || s2 {
				left = formatAny(left) + formatAny(right)
			} else {
				left = toFloat(left) + toFloat(right)
			}
			continue
		}
		if e.match("-") {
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
			right, err := e.parseUnary()
			if err != nil {
				return nil, err
			}
			left = toFloat(left) * toFloat(right)
			continue
		}
		if e.match("/") {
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
		return left, nil
	}
}

func (e *exprParser) parseUnary() (any, error) {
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
		return v, nil
	}
	if ch == '"' || ch == '\'' {
		s, next, err := scanQuoted(e.src, e.pos, ch)
		e.pos = next
		return s, err
	}
	if ch == '[' || ch == '{' {
		closeCh := byte(']')
		if ch == '{' {
			closeCh = '}'
		}
		inner, next, err := scanBalanced(e.src, e.pos, ch, closeCh)
		if err != nil {
			return nil, err
		}
		e.pos = next
		var decoded any
		if err := json.Unmarshal([]byte(string(ch)+inner+string(closeCh)), &decoded); err != nil {
			return nil, fmt.Errorf("invalid literal: %w", err)
		}
		return decoded, nil
	}
	if ch >= '0' && ch <= '9' {
		start := e.pos
		for e.pos < len(e.src) && ((e.src[e.pos] >= '0' && e.src[e.pos] <= '9') || e.src[e.pos] == '.') {
			e.pos++
		}
		return strconv.ParseFloat(e.src[start:e.pos], 64)
	}
	ident := e.readIdent()
	if ident == "" {
		return nil, fmt.Errorf("unexpected char %q", ch)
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
		return e.evalWhitelistCall(ident)
	}
	return e.resolvePath(e.scope[ident])
}

func (e *exprParser) resolvePath(cur any) (any, error) {
	for {
		e.skipWS()
		if e.pos < len(e.src) && e.src[e.pos] == '.' {
			e.pos++
			field := e.readIdent()
			if m, ok := cur.(map[string]any); ok {
				cur = m[field]
			} else {
				cur = nil
			}
			continue
		}
		if e.pos < len(e.src) && e.src[e.pos] == '[' {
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
	switch fn {
	case "len":
		if len(args) != 1 {
			return 0.0, nil
		}
		switch v := args[0].(type) {
		case []any:
			return float64(len(v)), nil
		case string:
			return float64(len([]rune(v))), nil
		case map[string]any:
			return float64(len(v)), nil
		default:
			return 0.0, nil
		}
	case "sum":
		total := 0.0
		for _, a := range args {
			if arr, ok := a.([]any); ok {
				for _, x := range arr {
					total += toFloat(x)
				}
			} else {
				total += toFloat(a)
			}
		}
		return total, nil
	case "min", "max":
		if len(args) == 0 {
			return 0.0, nil
		}
		best := toFloat(args[0])
		for _, a := range args[1:] {
			v := toFloat(a)
			if (fn == "min" && v < best) || (fn == "max" && v > best) {
				best = v
			}
		}
		return best, nil
	case "round":
		if len(args) == 0 {
			return 0.0, nil
		}
		return math.Round(toFloat(args[0])), nil
	case "abs":
		if len(args) == 0 {
			return 0.0, nil
		}
		return math.Abs(toFloat(args[0])), nil
	case "upper":
		if len(args) == 0 {
			return "", nil
		}
		return strings.ToUpper(formatAny(args[0])), nil
	case "lower":
		if len(args) == 0 {
			return "", nil
		}
		return strings.ToLower(formatAny(args[0])), nil
	default:
		return nil, fmt.Errorf("forbidden_call: function %q is not allowed", fn)
	}
}
