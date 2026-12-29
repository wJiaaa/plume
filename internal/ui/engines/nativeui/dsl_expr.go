// dsl_expr.go 实现白名单安全表达式求值器（零脚本执行、零任意函数调用），支持步数预算、对象/数组字面量、map/range 与减法回退。
package nativeui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxExprDepth       = 64
	maxExprStringBytes = 64 * 1024
	maxLiteralEntries  = 1000
	maxValueSizeBytes  = 256 * 1024
)

// EvalExpr 仅支持白名单安全表达式：字面量、路径索引、算术/比较/逻辑/三元、map/range 与纯聚合/格式化函数。
func EvalExpr(expr string, scope map[string]any) (any, error) {
	return evalExprWithBudget(expr, scope, newEvalBudget(MaxEvalSteps), 0)
}

func evalExprWithBudget(expr string, scope map[string]any, budget *evalBudget, baseDepth int) (any, error) {
	if err := budget.spendBytes(len(expr)); err != nil {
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
		return nil, fmt.Errorf("unexpected token %q in expression", truncateErrSnippet(p.src[p.pos:]))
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
	ok, err := isTruthyWithBudget(cond, e.budget)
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
		if err := e.budget.tick(); err != nil {
			return nil, err
		}
		right, err := e.parseAnd()
		if err != nil {
			return nil, err
		}
		l, err := isTruthyWithBudget(left, e.budget)
		if err != nil {
			return nil, err
		}
		r, err := isTruthyWithBudget(right, e.budget)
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
		if err := e.budget.tick(); err != nil {
			return nil, err
		}
		right, err := e.parseCompare()
		if err != nil {
			return nil, err
		}
		l, err := isTruthyWithBudget(left, e.budget)
		if err != nil {
			return nil, err
		}
		r, err := isTruthyWithBudget(right, e.budget)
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
		if err := e.budget.tick(); err != nil {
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
		cmp, err := compareValuesWithBudget(left, right, op, e.budget)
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
			if err := e.budget.tick(); err != nil {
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
			if err := e.budget.tick(); err != nil {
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
		if err := e.budget.tick(); err != nil {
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
		ok, err := isTruthyWithBudget(v, e.budget)
		return !ok, err
	}
	if e.match("-") {
		v, err := e.parseUnary()
		if err != nil {
			return nil, err
		}
		n, err := toFloatWithBudget(v, e.budget)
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
	b, err := toFloatWithBudget(base, e.budget)
	if err != nil {
		return nil, err
	}
	n, err := toFloatWithBudget(exp, e.budget)
	return math.Pow(b, n), err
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
	if ch == '(' || ch == '[' || ch == '{' {
		v, err := e.parseBracketed(ch)
		if err != nil {
			return nil, err
		}
		return e.resolvePath(v)
	}
	if ch == '"' || ch == '\'' {
		s, next, err := scanQuoted(e.src, e.pos, ch)
		e.pos = next
		return s, err
	}
	if ch == '`' {
		return e.parseTemplate(false)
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
		return e.parseTemplate(true)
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
		return v, nil
	}
	e.budget.noteMissing(ident)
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
			s, next, err := scanQuoted(e.src, e.pos, e.src[e.pos])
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
			return nil, fmt.Errorf("invalid object key at %q", truncateErrSnippet(e.src[e.pos:]))
		}
		if !e.match(":") {
			return nil, fmt.Errorf("expected ':' after object key %q", truncateErrSnippet(key))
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
				idxF, err := toFloatWithBudget(idxVal, e.budget)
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
				mk, err := formatAnyWithBudget(idxVal, e.budget)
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
	bodyEnd, err := scanCallArgEnd(e.src, bodyStart)
	if err != nil {
		return nil, fmt.Errorf("unclosed call map(: %w", err)
	}
	bodyExpr := strings.TrimSpace(e.src[bodyStart:bodyEnd])
	e.pos = bodyEnd + 1
	items, err := itemsOf(listVal, e.budget)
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
		if err := e.budget.tick(); err != nil {
			return nil, err
		}
		scope["index"] = float64(i)
		scope[varName] = it
		v, err := evalExprWithBudget(bodyExpr, scope, e.budget, e.depth)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// bracketState 报告算式里有没有不在括号和引号内的逗号，以及列表末尾漏写的方括号（points={[[0,0],[1,2]}）。
func bracketState(expr string) (comma bool, missing string) {
	var stack []byte
	quote := byte(0)
	for i := range len(expr) {
		switch c := expr[i]; {
		case quote != 0:
			if c == quote && expr[i-1] != '\\' {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case strings.IndexByte("([{", c) >= 0:
			stack = append(stack, c)
		case strings.IndexByte(")]}", c) >= 0:
			stack = stack[:max(0, len(stack)-1)]
		case c == ',' && len(stack) == 0:
			return true, ""
		}
	}
	if quote != 0 || strings.Trim(string(stack), "[") != "" {
		return false, ""
	}
	return false, strings.Repeat("]", len(stack))
}

// innerQuotes 接着读引号里又用了同种引号的文字，如 label="把旋转"摊平"：高度"；s 与 next 是读到第一个闭引号时的内容和位置。
func innerQuotes(src, s string, next int, quote byte) (string, int) {
	mark := string(quote)
	for next < len(src) && src[next] >= utf8.RuneSelf {
		more, end, err := scanQuoted(src, next-1, quote)
		if err != nil || strings.ContainsAny(more, "<>\n") {
			break
		}
		s, next = s+mark+more, end
	}
	if next < len(src) && src[next] == quote && strings.Count(s, mark)%2 == 1 {
		return s + mark, next + 1
	}
	return s, next
}
