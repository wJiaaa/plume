// dsl_funcs.go 实现表达式步数预算、白名单纯函数（range/avg/floor/ceil/pow/num/round/min/max/sum/len/abs/upper/lower/三角与对数）、
// 千分位数字格式化与通用引号/平衡括号扫描器。
package nativeui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type evalBudget struct {
	steps   int
	limit   int
	choices map[string][]string // 单选控件名 → 选项值；比较时把字母答案还原为选项原文
	exact   bool                // 画图取样时保留除零与越界结果，使曲线在间断点断开
	missing map[string]bool     // 求值时没有找到的变量名
	tooBig  string              // 结果大到算不出来的那一步
}

func newEvalBudget(limit int) *evalBudget {
	if limit <= 0 {
		limit = MaxEvalSteps
	}
	return &evalBudget{limit: limit}
}

func (b *evalBudget) tick() error {
	if b == nil {
		return nil
	}
	b.steps++
	if b.steps > b.limit {
		return fmt.Errorf("eval_steps: expression evaluation exceeds %d steps", b.limit)
	}
	return nil
}

func (b *evalBudget) spend(n int) error {
	if b == nil || n <= 0 {
		return nil
	}
	if n > b.limit-b.steps {
		b.steps = b.limit + 1
		return fmt.Errorf("eval_steps: expression evaluation exceeds %d steps", b.limit)
	}
	b.steps += n
	return nil
}

const (
	maxDiagnostics     = 200
	maxIdentBytes      = 128
	maxAttrIdentBytes  = 64
	maxSkippedChars    = 6 // 一个标签里跳过这么多字符，说明引号没配对，内容已经丢了
	maxErrSnippetBytes = 40
)

func (b *evalBudget) exhausted() bool {
	return b != nil && b.steps > b.limit
}

func (b *evalBudget) spendBytes(n int) error {
	if n <= 0 {
		return nil
	}
	return b.spend((n + 31) / 32)
}

func truncateErrSnippet(s string) string {
	if len(s) <= maxErrSnippetBytes {
		return s
	}
	cut := maxErrSnippetBytes
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "..."
}

func (e *exprParser) readIdent() string {
	start := e.pos
	e.pos = wordEnd(e.src, start, min(len(e.src), start+maxIdentBytes), true)
	return e.src[start:e.pos]
}

func (e *exprParser) readSimpleIdent() string {
	start := e.pos
	if start < len(e.src) && e.src[start] >= '0' && e.src[start] <= '9' {
		return ""
	}
	e.pos = wordEnd(e.src, start, len(e.src), false)
	return e.src[start:e.pos]
}

func scanQuoted(src string, pos int, quote byte) (string, int, error) {
	pos++
	var b strings.Builder
	for pos < len(src) {
		ch := src[pos]
		pos++
		if ch == '\\' && pos < len(src) {
			esc := src[pos]
			pos++
			switch esc {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				// 未知字母转义保留反斜杠，使 "\\sin" 这类公式写法不丢符号。
				if isASCIIAlpha(esc) {
					b.WriteByte('\\')
				}
				b.WriteByte(esc)
			}
			continue
		}
		if ch == quote {
			return b.String(), pos, nil
		}
		b.WriteByte(ch)
	}
	return "", pos, fmt.Errorf("unclosed string literal")
}

func scanBalanced(src string, pos int, openCh, closeCh byte) (string, int, error) {
	pos++
	start, depth, inQuote := pos, 1, byte(0)
	for pos < len(src) && depth > 0 {
		ch := src[pos]
		if inQuote != 0 {
			if ch == '\\' && pos+1 < len(src) {
				pos += 2
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			pos++
			continue
		}
		switch ch {
		case '"', '\'', '`':
			inQuote = ch
		case openCh:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				return src[start:pos], pos + 1, nil
			}
		}
		pos++
	}
	return "", pos, fmt.Errorf("unclosed %c", openCh)
}

func scanCallArgEnd(src string, pos int) (int, error) {
	depthParen, depthBracket, depthBrace := 0, 0, 0
	inQuote := byte(0)
	for pos < len(src) {
		ch := src[pos]
		if inQuote != 0 {
			if ch == '\\' && pos+1 < len(src) {
				pos += 2
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			pos++
			continue
		}
		switch ch {
		case '"', '\'', '`':
			inQuote = ch
		case '(':
			depthParen++
		case ')':
			if depthParen == 0 && depthBracket == 0 && depthBrace == 0 {
				return pos, nil
			}
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '{':
			depthBrace++
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
		}
		pos++
	}
	return 0, fmt.Errorf("unclosed '('")
}

func applyWhitelistFunc(fn string, args []any, budget *evalBudget) (any, error) {
	if err := budget.tick(); err != nil {
		return nil, err
	}
	var a0 any
	if len(args) > 0 {
		a0 = args[0]
	}
	switch fn {
	case "if", "If", "IF":
		return pickByCondition(args, budget)
	case "len":
		if len(args) != 1 {
			return 0.0, nil
		}
		switch v := a0.(type) {
		case []any:
			return float64(len(v)), nil
		case string:
			if err := budget.spendBytes(len(v)); err != nil {
				return nil, err
			}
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
					if err := budget.tick(); err != nil {
						return nil, err
					}
					v, err := toFloatWithBudget(x, budget)
					if err != nil {
						return nil, err
					}
					total += v
				}
			} else {
				v, err := toFloatWithBudget(a, budget)
				if err != nil {
					return nil, err
				}
				total += v
			}
		}
		return total, nil
	case "avg":
		total, count := 0.0, 0
		for _, a := range args {
			if arr, ok := a.([]any); ok {
				for _, x := range arr {
					if err := budget.tick(); err != nil {
						return nil, err
					}
					v, err := toFloatWithBudget(x, budget)
					if err != nil {
						return nil, err
					}
					total += v
					count++
				}
			} else {
				v, err := toFloatWithBudget(a, budget)
				if err != nil {
					return nil, err
				}
				total += v
				count++
			}
		}
		if count == 0 {
			return 0.0, nil
		}
		return total / float64(count), nil
	case "min", "max":
		best, found := 0.0, false
		for _, a := range args {
			if arr, ok := a.([]any); ok {
				for _, x := range arr {
					if err := budget.tick(); err != nil {
						return nil, err
					}
					v, err := toFloatWithBudget(x, budget)
					if err != nil {
						return nil, err
					}
					if !found || (fn == "min" && v < best) || (fn == "max" && v > best) {
						best, found = v, true
					}
				}
				continue
			}
			v, err := toFloatWithBudget(a, budget)
			if err != nil {
				return nil, err
			}
			if !found || (fn == "min" && v < best) || (fn == "max" && v > best) {
				best, found = v, true
			}
		}
		if !found {
			return 0.0, nil
		}
		return best, nil
	case "range":
		return evalRangeFunc(args, budget)
	case "round":
		v, err := toFloatWithBudget(a0, budget)
		if err != nil {
			return nil, err
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0.0, nil
		}
		if len(args) < 2 {
			return math.Round(v), nil
		}
		arg1, err := toFloatWithBudget(args[1], budget)
		if err != nil {
			return nil, err
		}
		d := clampDigits(arg1)
		pow := math.Pow(10, float64(d))
		return math.Round(v*pow) / pow, nil
	case "floor":
		v, err := toFloatWithBudget(a0, budget)
		return math.Floor(v), err
	case "ceil":
		v, err := toFloatWithBudget(a0, budget)
		return math.Ceil(v), err
	case "pow":
		if len(args) < 2 {
			return 0.0, nil
		}
		x, err := toFloatWithBudget(args[0], budget)
		if err != nil {
			return nil, err
		}
		y, err := toFloatWithBudget(args[1], budget)
		if err != nil {
			return nil, err
		}
		return budget.power(x, y), nil
	case "num":
		v, err := toFloatWithBudget(a0, budget)
		if err != nil {
			return nil, err
		}
		if len(args) >= 2 {
			arg1, err := toFloatWithBudget(args[1], budget)
			if err != nil {
				return nil, err
			}
			return formatGroupedNumber(v, clampDigits(arg1), true), nil
		}
		return formatGroupedNumber(roundTo(v, 4), 0, false), nil // 写成文字后还可能接着算，多留两位
	case "abs":
		v, err := toFloatWithBudget(a0, budget)
		return math.Abs(v), err
	case "upper":
		s, err := formatAnyWithBudget(a0, budget)
		if err != nil {
			return nil, err
		}
		if err := budget.spendBytes(len(s)); err != nil {
			return nil, err
		}
		return strings.ToUpper(s), nil
	case "lower":
		s, err := formatAnyWithBudget(a0, budget)
		if err != nil {
			return nil, err
		}
		if err := budget.spendBytes(len(s)); err != nil {
			return nil, err
		}
		return strings.ToLower(s), nil
	default:
		unary, ok := mathFuncs[fn]
		if !ok {
			return nil, fmt.Errorf("forbidden_call: function %q is not allowed", fn)
		}
		v, err := toFloatWithBudget(a0, budget)
		return unary(v), err
	}
}

// pickByCondition 是表格软件式的条件：If(条件, 成立时, 不成立时)。
func pickByCondition(args []any, budget *evalBudget) (any, error) {
	args = append(args, nil, nil, nil)
	ok, err := isTruthyWithBudget(args[0], budget)
	if err != nil || ok {
		return args[1], err
	}
	return args[2], nil
}

func (b *evalBudget) power(x, y float64) float64 {
	res := math.Pow(x, y)
	if b.exact || !math.IsNaN(res) && !math.IsInf(res, 0) {
		return res
	}
	if x != 0 && math.IsInf(res, 0) {
		b.tooBig = fmt.Sprintf("pow(%.6g, %.6g)", x, y)
	}
	return 0
}

// mathFuncs 为单参数数学函数白名单，三角函数按弧度计算；定义域外返回 NaN，曲线在该处断开。
var mathFuncs = map[string]func(float64) float64{
	"sin": math.Sin, "cos": math.Cos, "tan": math.Tan,
	"asin": math.Asin, "acos": math.Acos, "atan": math.Atan,
	"sqrt": math.Sqrt, "exp": math.Exp, "ln": math.Log, "log": math.Log, "log10": math.Log10, "log2": math.Log2,
	"rad": func(v float64) float64 { return v * math.Pi / 180 },
	"deg": func(v float64) float64 { return v * 180 / math.Pi },
	"sign": func(v float64) float64 {
		switch {
		case v > 0:
			return 1
		case v < 0:
			return -1
		}
		return 0
	},
}

// mathConstants 为表达式可直接引用的数学常量，同名变量优先。
var mathConstants = map[string]float64{"pi": math.Pi, "PI": math.Pi}

func clampDigits(v float64) int {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if math.IsInf(v, 1) || v >= 12 {
		return 12
	}
	return int(math.Trunc(v))
}

func evalRangeFunc(args []any, budget *evalBudget) (any, error) {
	if len(args) < 2 {
		return []any{}, nil
	}
	r0, err := toFloatWithBudget(args[0], budget)
	if err != nil {
		return nil, err
	}
	r1, err := toFloatWithBudget(args[1], budget)
	if err != nil {
		return nil, err
	}
	af := math.Trunc(r0)
	bf := math.Trunc(r1)
	if math.IsNaN(af) || math.IsInf(af, 0) || math.IsNaN(bf) || math.IsInf(bf, 0) {
		return nil, fmt.Errorf("limit_range: range endpoints must be finite")
	}
	if math.Abs(af) > 1e15 || math.Abs(bf) > 1e15 {
		return nil, fmt.Errorf("limit_range: range endpoints out of safe bounds")
	}
	diff := math.Abs(bf - af)
	if math.IsNaN(diff) || math.IsInf(diff, 0) || diff+1 > float64(MaxRangeItems) {
		return nil, fmt.Errorf("limit_range: range(%g, %g) exceeds %d items", af, bf, MaxRangeItems)
	}
	a := int64(af)
	b := int64(bf)
	span := b - a
	step := int64(1)
	if span < 0 {
		span = -span
		step = -1
	}
	out := make([]any, 0, int(span)+1)
	for v := a; ; v += step {
		if err := budget.tick(); err != nil {
			return nil, err
		}
		out = append(out, float64(v))
		if v == b {
			break
		}
	}
	return out, nil
}

func formatGroupedNumber(v float64, digits int, hasDigits bool) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	if v == 0 {
		v = 0
	}
	var raw string
	if hasDigits {
		d := max(0, min(12, digits))
		raw = strconv.FormatFloat(v, 'f', d, 64)
	} else if math.Trunc(v) == v && math.Abs(v) < 1e15 {
		raw = strconv.FormatInt(int64(v), 10)
	} else {
		raw = plainNumber(v)
	}
	sign := ""
	if strings.HasPrefix(raw, "-") {
		sign = "-"
		raw = raw[1:]
	}
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	if len(intPart) <= 3 {
		if hasDot {
			return sign + intPart + "." + fracPart
		}
		return sign + intPart
	}
	var b strings.Builder
	b.Grow(len(sign) + len(raw) + len(intPart)/3)
	b.WriteString(sign)
	lead := len(intPart) % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(intPart[:lead])
	for i := lead; i < len(intPart); i += 3 {
		b.WriteByte(',')
		b.WriteString(intPart[i : i+3])
	}
	if hasDot {
		b.WriteByte('.')
		b.WriteString(fracPart)
	}
	return b.String()
}

func evalBinaryAdd(left, right any, budget *evalBudget) (any, error) {
	_, s1 := left.(string)
	_, s2 := right.(string)
	if s1 || s2 {
		a, err := formatAnyWithBudget(left, budget)
		if err != nil {
			return nil, err
		}
		b, err := formatAnyWithBudget(right, budget)
		if err != nil {
			return nil, err
		}
		if len(a)+len(b) > maxExprStringBytes {
			return nil, fmt.Errorf("expr_string_limit: concatenated string exceeds %d bytes", maxExprStringBytes)
		}
		return a + b, nil
	}
	a, err := toFloatWithBudget(left, budget)
	if err != nil {
		return nil, err
	}
	b, err := toFloatWithBudget(right, budget)
	if err != nil {
		return nil, err
	}
	return a + b, nil
}

func evalBinaryNum(left, right any, op byte, budget *evalBudget) (float64, error) {
	a, err := toFloatWithBudget(left, budget)
	if err != nil {
		return 0, err
	}
	b, err := toFloatWithBudget(right, budget)
	if err != nil {
		return 0, err
	}
	switch op {
	case '-':
		return a - b, nil
	case '*':
		return a * b, nil
	case '/':
		if b == 0 && budget.exact {
			return math.NaN(), nil
		}
		if b == 0 {
			return 0, nil
		}
		return a / b, nil
	case '%':
		if b == 0 {
			return 0, nil
		}
		return math.Mod(a, b), nil
	default:
		return 0, nil
	}
}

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
		if err := budget.spendBytes(len(x)); err != nil {
			return err
		}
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
			if err := budget.spendBytes(len(k)); err != nil {
				return err
			}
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
