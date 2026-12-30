// funcs.go 实现白名单内置纯函数（range/avg/sum/min/max/num/round/三角/对数等）与二元算术运算。
package dsl

import (
	"fmt"
	"math"
	"strings"
)

func applyWhitelistFunc(fn string, args []any, budget *EvalBudget) (any, error) {
	if err := budget.Tick(); err != nil {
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
		return evalLenFunc(args, a0, budget)
	case "sum":
		total, _, err := evalSumAvgFunc(args, budget)
		return total, err
	case "avg":
		total, count, err := evalSumAvgFunc(args, budget)
		if err != nil || count == 0 {
			return 0.0, err
		}
		return total / float64(count), nil
	case "min", "max":
		return evalMinMaxFunc(fn == "max", args, budget)
	case "range":
		return evalRangeFunc(args, budget)
	case "round":
		return evalRoundFunc(args, a0, budget)
	case "floor":
		v, err := ToFloatWithBudget(a0, budget)
		return math.Floor(v), err
	case "ceil":
		v, err := ToFloatWithBudget(a0, budget)
		return math.Ceil(v), err
	case "pow":
		return evalPowFunc(args, budget)
	case "num":
		return evalNumFunc(args, a0, budget)
	case "abs":
		v, err := ToFloatWithBudget(a0, budget)
		return math.Abs(v), err
	case "upper", "lower":
		return evalCaseFunc(fn == "upper", a0, budget)
	default:
		unary, ok := mathFuncs[fn]
		if !ok {
			return nil, fmt.Errorf("forbidden_call: function %q is not allowed", fn)
		}
		v, err := ToFloatWithBudget(a0, budget)
		return unary(v), err
	}
}

func evalLenFunc(args []any, a0 any, budget *EvalBudget) (any, error) {
	if len(args) != 1 {
		return 0.0, nil
	}
	switch v := a0.(type) {
	case []any:
		return float64(len(v)), nil
	case string:
		if err := budget.SpendBytes(len(v)); err != nil {
			return nil, err
		}
		return float64(len([]rune(v))), nil
	case map[string]any:
		return float64(len(v)), nil
	default:
		return 0.0, nil
	}
}

func evalSumAvgFunc(args []any, budget *EvalBudget) (float64, int, error) {
	total, count := 0.0, 0
	for _, a := range args {
		if arr, ok := a.([]any); ok {
			for _, x := range arr {
				if err := budget.Tick(); err != nil {
					return 0, 0, err
				}
				v, err := ToFloatWithBudget(x, budget)
				if err != nil {
					return 0, 0, err
				}
				total += v
				count++
			}
			continue
		}
		v, err := ToFloatWithBudget(a, budget)
		if err != nil {
			return 0, 0, err
		}
		total += v
		count++
	}
	return total, count, nil
}

func evalMinMaxFunc(wantMax bool, args []any, budget *EvalBudget) (any, error) {
	best, found := 0.0, false
	update := func(v float64) {
		if !found || (!wantMax && v < best) || (wantMax && v > best) {
			best = v
			found = true
		}
	}
	for _, a := range args {
		if arr, ok := a.([]any); ok {
			for _, x := range arr {
				if err := budget.Tick(); err != nil {
					return nil, err
				}
				v, err := ToFloatWithBudget(x, budget)
				if err != nil {
					return nil, err
				}
				update(v)
			}
			continue
		}
		v, err := ToFloatWithBudget(a, budget)
		if err != nil {
			return nil, err
		}
		update(v)
	}
	if !found {
		return 0.0, nil
	}
	return best, nil
}

func evalRoundFunc(args []any, a0 any, budget *EvalBudget) (any, error) {
	v, err := ToFloatWithBudget(a0, budget)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0.0, nil
	}
	if len(args) < 2 {
		return math.Round(v), nil
	}
	arg1, err := ToFloatWithBudget(args[1], budget)
	if err != nil {
		return nil, err
	}
	d := clampDigits(arg1)
	pow := math.Pow(10, float64(d))
	return math.Round(v*pow) / pow, nil
}

func evalPowFunc(args []any, budget *EvalBudget) (any, error) {
	if len(args) < 2 {
		return 0.0, nil
	}
	x, err := ToFloatWithBudget(args[0], budget)
	if err != nil {
		return nil, err
	}
	y, err := ToFloatWithBudget(args[1], budget)
	if err != nil {
		return nil, err
	}
	return budget.power(x, y), nil
}

func evalNumFunc(args []any, a0 any, budget *EvalBudget) (any, error) {
	v, err := ToFloatWithBudget(a0, budget)
	if err != nil {
		return nil, err
	}
	if len(args) >= 2 {
		arg1, err := ToFloatWithBudget(args[1], budget)
		if err != nil {
			return nil, err
		}
		return FormatGroupedNumber(v, clampDigits(arg1), true), nil
	}
	return FormatGroupedNumber(RoundTo(v, 4), 0, false), nil // 写成文字后还可能接着算，多留两位
}

func evalCaseFunc(upper bool, a0 any, budget *EvalBudget) (any, error) {
	s, err := FormatAnyWithBudget(a0, budget)
	if err != nil {
		return nil, err
	}
	if err := budget.SpendBytes(len(s)); err != nil {
		return nil, err
	}
	if upper {
		return strings.ToUpper(s), nil
	}
	return strings.ToLower(s), nil
}

// pickByCondition 是表格软件式的条件：If(条件, 成立时, 不成立时)。
func pickByCondition(args []any, budget *EvalBudget) (any, error) {
	args = append(args, nil, nil, nil)
	ok, err := IsTruthyWithBudget(args[0], budget)
	if err != nil || ok {
		return args[1], err
	}
	return args[2], nil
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

func evalRangeFunc(args []any, budget *EvalBudget) (any, error) {
	if len(args) < 2 {
		return []any{}, nil
	}
	r0, err := ToFloatWithBudget(args[0], budget)
	if err != nil {
		return nil, err
	}
	r1, err := ToFloatWithBudget(args[1], budget)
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
		if err := budget.Tick(); err != nil {
			return nil, err
		}
		out = append(out, float64(v))
		if v == b {
			break
		}
	}
	return out, nil
}

func evalBinaryAdd(left, right any, budget *EvalBudget) (any, error) {
	_, s1 := left.(string)
	_, s2 := right.(string)
	if s1 || s2 {
		a, err := FormatAnyWithBudget(left, budget)
		if err != nil {
			return nil, err
		}
		b, err := FormatAnyWithBudget(right, budget)
		if err != nil {
			return nil, err
		}
		if len(a)+len(b) > MaxExprStringBytes {
			return nil, fmt.Errorf("expr_string_limit: concatenated string exceeds %d bytes", MaxExprStringBytes)
		}
		return a + b, nil
	}
	a, err := ToFloatWithBudget(left, budget)
	if err != nil {
		return nil, err
	}
	b, err := ToFloatWithBudget(right, budget)
	if err != nil {
		return nil, err
	}
	return a + b, nil
}

func evalBinaryNum(left, right any, op byte, budget *EvalBudget) (float64, error) {
	a, err := ToFloatWithBudget(left, budget)
	if err != nil {
		return 0, err
	}
	b, err := ToFloatWithBudget(right, budget)
	if err != nil {
		return 0, err
	}
	switch op {
	case '-':
		return a - b, nil
	case '*':
		return a * b, nil
	case '/':
		if b == 0 && budget != nil && budget.Exact {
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
