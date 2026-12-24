// dsl_funcs.go 实现表达式步数预算、白名单纯函数（range/avg/floor/ceil/pow/num/round/min/max/sum/len/abs/upper/lower）、
// 千分位数字格式化与通用引号/平衡括号扫描器。
package nativeui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type evalBudget struct {
	steps int
	limit int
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
		case '"', '\'':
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
		case '"', '\'':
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
	case "len":
		if len(args) != 1 {
			return 0.0, nil
		}
		switch v := a0.(type) {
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
					if err := budget.tick(); err != nil {
						return nil, err
					}
					total += toFloat(x)
				}
			} else {
				total += toFloat(a)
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
					total += toFloat(x)
					count++
				}
			} else {
				total += toFloat(a)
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
					v := toFloat(x)
					if !found || (fn == "min" && v < best) || (fn == "max" && v > best) {
						best, found = v, true
					}
				}
				continue
			}
			v := toFloat(a)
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
		v := toFloat(a0)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0.0, nil
		}
		if len(args) < 2 {
			return math.Round(v), nil
		}
		d := clampDigits(toFloat(args[1]))
		pow := math.Pow(10, float64(d))
		return math.Round(v*pow) / pow, nil
	case "floor":
		return math.Floor(toFloat(a0)), nil
	case "ceil":
		return math.Ceil(toFloat(a0)), nil
	case "pow":
		if len(args) < 2 {
			return 0.0, nil
		}
		res := math.Pow(toFloat(args[0]), toFloat(args[1]))
		if math.IsNaN(res) || math.IsInf(res, 0) {
			return 0.0, nil
		}
		return res, nil
	case "num":
		if len(args) >= 2 {
			return formatGroupedNumber(toFloat(a0), clampDigits(toFloat(args[1])), true), nil
		}
		return formatGroupedNumber(toFloat(a0), 0, false), nil
	case "abs":
		return math.Abs(toFloat(a0)), nil
	case "upper":
		return strings.ToUpper(formatAny(a0)), nil
	case "lower":
		return strings.ToLower(formatAny(a0)), nil
	default:
		return nil, fmt.Errorf("forbidden_call: function %q is not allowed", fn)
	}
}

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
	af := math.Trunc(toFloat(args[0]))
	bf := math.Trunc(toFloat(args[1]))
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
		raw = strconv.FormatFloat(v, 'f', -1, 64)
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
