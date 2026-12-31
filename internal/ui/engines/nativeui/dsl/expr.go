// expr.go 实现白名单安全表达式求值器、属性求值与模板 {expr} 平衡插值（零脚本执行、零任意函数调用）。
package dsl

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// EvalExpr 仅支持白名单安全表达式：字面量、路径索引、算术/比较/逻辑/三元、map/range 与纯聚合/格式化函数。
func EvalExpr(expr string, scope map[string]any) (any, error) {
	return EvalExprWithBudget(expr, scope, NewEvalBudget(MaxEvalSteps), 0)
}

// EvalExprWithBudget 在指定步数预算与递归深度下求值单个白名单安全表达式。
func EvalExprWithBudget(expr string, scope map[string]any, budget *EvalBudget, baseDepth int) (any, error) {
	if err := budget.SpendBytes(len(expr)); err != nil {
		return nil, err
	}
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
		return nil, fmt.Errorf("unexpected token %q in expression", TruncateErrSnippet(p.src[p.pos:]))
	}
	return val, nil
}

// EvalPropValueWithBudget 求值单个声明式属性（字面量 JSON、模板插值或安全表达式）。
func EvalPropValueWithBudget(pv PropValue, scope map[string]any, budget *EvalBudget, truncOpen bool) (any, error) {
	if !pv.IsEx {
		if s, ok := pv.Raw.(string); ok {
			t := strings.TrimSpace(s)
			if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
				if err := budget.Spend(len(t)/8 + 1); err != nil {
					return nil, err
				}
				var decoded any
				if json.Unmarshal([]byte(t), &decoded) == nil {
					return decoded, nil
				}
			}
			return InterpolateWithBudget(s, scope, budget, truncOpen)
		}
		return pv.Raw, nil
	}
	return EvalExprWithBudget(pv.Expr, scope, budget, 0)
}

// Interpolate 将字符串中的 {expr} 占位符替换为白名单安全求值结果。
func Interpolate(tpl string, scope map[string]any) string {
	res, err := InterpolateWithBudget(tpl, scope, NewEvalBudget(MaxEvalSteps), false)
	if err != nil {
		return tpl
	}
	return res
}

// InterpolateWithBudget 在步数预算内执行 {expr} 平衡插值；truncOpen 为 true 时截断流式未闭合尾串。
func InterpolateWithBudget(tpl string, scope map[string]any, budget *EvalBudget, truncOpen bool) (string, error) {
	err := budget.SpendBytes(len(tpl))
	if !strings.Contains(tpl, "{") {
		return tpl, nil
	}
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(len(tpl))
	for i := 0; i < len(tpl); {
		if tpl[i] != '{' {
			out.WriteByte(tpl[i])
			i++
			continue
		}
		// 使用 ScanBalanced 跳过字符串内引号及嵌套花括号；流式未闭合时截断余串避免露出半截公式。
		inner, next, err := ScanBalanced(tpl, i, '{', '}')
		if err != nil {
			if !truncOpen {
				out.WriteString(tpl[i:])
			}
			break
		}
		expr := strings.TrimSpace(inner)
		if expr == "" {
			out.WriteString("{}")
			i = next
			continue
		}
		val, err := EvalExprWithBudget(expr, scope, budget, 0)
		if err != nil {
			return "", err
		}
		if val != nil {
			s, err := FormatAnyWithBudget(TidyNumber(val), budget)
			if err != nil {
				return "", err
			}
			if out.Len()+len(s) > MaxExprStringBytes {
				return "", fmt.Errorf("expr_string_limit: interpolated text exceeds %d bytes", MaxExprStringBytes)
			}
			out.WriteString(s)
		}
		i = next
	}
	return out.String(), nil
}

type exprParser struct {
	src    string
	pos    int
	depth  int
	scope  map[string]any
	budget *EvalBudget
}

func (e *exprParser) enter() error {
	if err := e.budget.Tick(); err != nil {
		return err
	}
	e.depth++
	if e.depth > MaxExprDepth {
		return fmt.Errorf("expr_depth: expression nesting exceeds %d", MaxExprDepth)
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
	ok, err := IsTruthyWithBudget(cond, e.budget)
	if err != nil {
		return nil, err
	}
	if ok {
		return thenV, nil
	}
	return elseV, nil
}

func (e *exprParser) parseOr() (any, error) {
	left, err := e.parseAnd()
	if err != nil {
		return nil, err
	}
	for e.match("||") || e.matchWord("or") {
		if err := e.budget.Tick(); err != nil {
			return nil, err
		}
		right, err := e.parseAnd()
		if err != nil {
			return nil, err
		}
		l, err := IsTruthyWithBudget(left, e.budget)
		if err != nil {
			return nil, err
		}
		r, err := IsTruthyWithBudget(right, e.budget)
		if err != nil {
			return nil, err
		}
		left = l || r
	}
	return left, nil
}

func (e *exprParser) parseAnd() (any, error) {
	left, err := e.parseCompare()
	if err != nil {
		return nil, err
	}
	for e.match("&&") || e.matchWord("and") {
		if err := e.budget.Tick(); err != nil {
			return nil, err
		}
		right, err := e.parseCompare()
		if err != nil {
			return nil, err
		}
		l, err := IsTruthyWithBudget(left, e.budget)
		if err != nil {
			return nil, err
		}
		r, err := IsTruthyWithBudget(right, e.budget)
		if err != nil {
			return nil, err
		}
		left = l && r
	}
	return left, nil
}

func (e *exprParser) parseCompare() (any, error) {
	leftStart := e.pos
	left, err := e.parseAdd()
	if err != nil {
		return nil, err
	}
	for {
		leftSrc := e.src[leftStart:e.pos]
		op := ""
		for _, cand := range []string{"===", "!==", "==", "!=", "<=", ">=", "<", ">"} {
			if e.match(cand) {
				op = cand
				break
			}
		}
		if op == "" {
			return left, nil
		}
		if len(op) == 3 {
			op = op[:2]
		}
		if err := e.budget.Tick(); err != nil {
			return nil, err
		}
		rightStart := e.pos
		right, err := e.parseAdd()
		if err != nil {
			return nil, err
		}
		if op == "==" || op == "!=" {
			right = e.budget.choiceAnswer(leftSrc, right)
			left = e.budget.choiceAnswer(e.src[rightStart:e.pos], left)
		}
		cmp, err := CompareValuesWithBudget(left, right, op, e.budget)
		if err != nil {
			return nil, err
		}
		left = cmp
	}
}

func (e *exprParser) parseAdd() (any, error) {
	left, err := e.parseMul()
	if err != nil {
		return nil, err
	}
	for {
		if e.match("+") {
			if err := e.budget.Tick(); err != nil {
				return nil, err
			}
			right, err := e.parseMul()
			if err != nil {
				return nil, err
			}
			if left, err = evalBinaryAdd(left, right, e.budget); err != nil {
				return nil, err
			}
			continue
		}
		if e.match("-") {
			if err := e.budget.Tick(); err != nil {
				return nil, err
			}
			right, err := e.parseMul()
			if err != nil {
				return nil, err
			}
			if left, err = evalBinaryNum(left, right, '-', e.budget); err != nil {
				return nil, err
			}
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
		var op byte
		switch {
		case e.match("*"):
			op = '*'
		case e.match("/"):
			op = '/'
		case e.match("%"):
			op = '%'
		default:
			return left, nil
		}
		if err := e.budget.Tick(); err != nil {
			return nil, err
		}
		right, err := e.parseUnary()
		if err != nil {
			return nil, err
		}
		if left, err = evalBinaryNum(left, right, op, e.budget); err != nil {
			return nil, err
		}
	}
}

func (e *exprParser) parseUnary() (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	if e.match("!") || e.matchWord("not") {
		v, err := e.parseUnary()
		if err != nil {
			return nil, err
		}
		ok, err := IsTruthyWithBudget(v, e.budget)
		return !ok, err
	}
	if e.match("-") {
		v, err := e.parseUnary()
		if err != nil {
			return nil, err
		}
		n, err := ToFloatWithBudget(v, e.budget)
		return -n, err
	}
	return e.parsePower()
}

// parsePower 支持数学写法 x^2 与 x**2，右结合且优先于负号与乘除。
func (e *exprParser) parsePower() (any, error) {
	base, err := e.parsePrimary()
	if err != nil || (!e.match("^") && !e.match("**")) {
		return base, err
	}
	exp, err := e.parseUnary()
	if err != nil {
		return nil, err
	}
	b, err := ToFloatWithBudget(base, e.budget)
	if err != nil {
		return nil, err
	}
	n, err := ToFloatWithBudget(exp, e.budget)
	if err != nil {
		return nil, err
	}
	return e.budget.power(b, n), nil
}

func (e *exprParser) parsePrimary() (any, error) {
	if err := e.budget.Tick(); err != nil {
		return nil, err
	}
	e.skipWS()
	if e.pos >= len(e.src) {
		return nil, fmt.Errorf("unexpected end of expression")
	}
	ch := e.src[e.pos]
	if ch == '(' || ch == '[' || ch == '{' {
		v, err := e.parseBracketed(ch)
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	if ch == '"' || ch == '\'' {
		s, next, err := ScanQuoted(e.src, e.pos, ch)
		e.pos = next
		if err != nil {
			return nil, err
		}
		return e.resolvePath(s)
	}
	if ch == '`' {
		v, err := e.parseTemplate(false)
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	if ch >= '0' && ch <= '9' {
		start := e.pos
		for e.pos < len(e.src) {
			c := e.src[e.pos]
			if c >= '0' && c <= '9' {
				e.pos++
				continue
			}
			// 仅在小数点后紧跟 ASCII 数字时吞入，避免拦截 10.toFixed(2) 等成员访问。
			if c == '.' && e.pos+1 < len(e.src) && e.src[e.pos+1] >= '0' && e.src[e.pos+1] <= '9' {
				e.pos++
				continue
			}
			break
		}
		v, err := strconv.ParseFloat(e.src[start:e.pos], 64)
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	return e.parseName()
}

// parseName 读取以名称开头的一项：变量、函数调用、常量或模板字符串。
func (e *exprParser) parseName() (any, error) {
	start := e.pos
	ident := e.readIdent()
	if ident == "" {
		bad, _ := utf8.DecodeRuneInString(e.src[start:])
		return nil, fmt.Errorf("unexpected char %q", bad)
	}
	// 当 total-used 作为整体不在当前作用域时，回退至首个 '-' 前交由 parseAdd 处理减法。
	if dash := strings.IndexByte(ident, '-'); dash > 0 {
		if _, exists := e.scope[ident]; !exists {
			e.pos = start + dash
			ident = ident[:dash]
		}
	}
	if ident == "String" && strings.HasPrefix(e.src[e.pos:], ".raw`") {
		e.pos += len(".raw")
		v, err := e.parseTemplate(true)
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	// 兼容 Math.sin(x) 写法：Math 不是变量时跳过前缀直接读取函数名。
	if ident == "Math" && e.scope[ident] == nil && e.match(".") {
		ident = e.readIdent()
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
	if v, ok := e.scope[ident]; ok {
		return e.resolvePath(v)
	}
	if v, ok := mathConstants[ident]; ok {
		return e.resolvePath(v)
	}
	e.budget.NoteMissing(ident)
	return e.resolvePath(nil)
}

func (e *exprParser) parseBracketed(open byte) (any, error) {
	switch open {
	case '[':
		return e.parseArrayLiteral()
	case '{':
		return e.parseObjectLiteral()
	}
	e.pos++ // skip '('
	v, err := e.parseTernary()
	if err != nil {
		return nil, err
	}
	if !e.match(")") {
		return nil, fmt.Errorf("unclosed '('")
	}
	return v, nil
}

func (e *exprParser) resolvePath(cur any) (any, error) {
	for {
		e.skipWS()
		if e.pos < len(e.src) && e.src[e.pos] == '.' {
			if err := e.budget.Tick(); err != nil {
				return nil, err
			}
			e.pos++
			fieldStart := e.pos
			field := e.readIdent()
			if v, ok, err := e.scriptMember(cur, field); ok || err != nil {
				if err != nil {
					return nil, err
				}
				cur = v
				continue
			}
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
			if err := e.budget.Tick(); err != nil {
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
				idxF, err := ToFloatWithBudget(idxVal, e.budget)
				if err != nil {
					return nil, err
				}
				idx := int(idxF)
				if idx >= 0 && idx < len(arr) {
					cur = arr[idx]
				} else {
					cur = nil
				}
			} else if m, ok := cur.(map[string]any); ok {
				mk, err := FormatAnyWithBudget(idxVal, e.budget)
				if err != nil {
					return nil, err
				}
				cur = m[mk]
			} else {
				cur = nil
			}
			continue
		}
		return cur, nil
	}
}
