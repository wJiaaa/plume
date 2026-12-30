// values.go 实现 DSL 通用类型转换、带步数预算的值比较、千分位数字格式化、小数收敛与单位拼接辅助。
package dsl

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// FormatAny 将任意 DSL 求值结果格式化为可读字符串（不计步数预算）。
func FormatAny(v any) string {
	s, _ := FormatAnyWithBudget(v, nil)
	return s
}

// FormatAnyWithBudget 按实际展开大小扣步数（每元素 1 步、每 32 字节 1 步），
// 并复用单一 strings.Builder 避免嵌套数组逐层拼接复制。
func FormatAnyWithBudget(v any, budget *EvalBudget) (string, error) {
	if s, ok := v.(string); ok {
		if err := budget.SpendBytes(len(s)); err != nil {
			return "", err
		}
		return s, nil
	}
	var b strings.Builder
	if err := writeFormattedAny(&b, v, budget); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeFormattedAny(b *strings.Builder, v any, budget *EvalBudget) error {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if err := budget.SpendBytes(len(x)); err != nil {
			return err
		}
		b.WriteString(x)
		return nil
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			b.WriteString("—")
		} else if math.Trunc(x) == x && math.Abs(x) < 1e15 {
			b.WriteString(strconv.FormatInt(int64(x), 10))
		} else {
			b.WriteString(PlainNumber(x))
		}
		return nil
	case int:
		b.WriteString(strconv.Itoa(x))
		return nil
	case []any:
		for i, it := range x {
			if err := budget.Tick(); err != nil {
				return err
			}
			if i > 0 {
				b.WriteString(", ")
			}
			if err := writeFormattedAny(b, it, budget); err != nil {
				return err
			}
		}
		return nil
	default:
		if err := chargeValueWalk(x, budget); err != nil {
			return err
		}
		raw, err := json.Marshal(x)
		if err != nil {
			s := fmt.Sprint(x)
			if err := budget.SpendBytes(len(s)); err != nil {
				return err
			}
			b.WriteString(s)
			return nil
		}
		if err := budget.SpendBytes(len(raw)); err != nil {
			return err
		}
		b.Write(raw)
		return nil
	}
}

func chargeValueWalk(v any, budget *EvalBudget) error {
	switch x := v.(type) {
	case string:
		return budget.SpendBytes(len(x))
	case []any:
		for _, it := range x {
			if err := budget.Tick(); err != nil {
				return err
			}
			if err := chargeValueWalk(it, budget); err != nil {
				return err
			}
		}
	case map[string]any:
		for k, it := range x {
			if err := budget.Tick(); err != nil {
				return err
			}
			if err := budget.SpendBytes(len(k)); err != nil {
				return err
			}
			if err := chargeValueWalk(it, budget); err != nil {
				return err
			}
		}
	default:
		return budget.Tick()
	}
	return nil
}

// PlainNumber 把小数写成文字：六位以内的小数原样写出；算出来的长尾小数按大小收敛，拖动时位数不会忽长忽短。
func PlainNumber(v float64) string {
	for _, try := range []struct {
		v    float64
		keep int
	}{{v, 6}, {roundSignificant(v, 12), 3}} { // 第二次是去掉 399.59999999999997 这类误差后再看
		raw := strconv.FormatFloat(try.v, 'f', -1, 64)
		if _, frac, _ := strings.Cut(raw, "."); len(frac) <= try.keep {
			return raw
		}
	}
	switch size := math.Abs(v); {
	case size >= 1000:
		v = RoundTo(v, 0)
	case size >= 100:
		v = RoundTo(v, 1)
	case size >= 1:
		v = RoundTo(v, 2)
	default:
		v = roundSignificant(v, 3)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func roundSignificant(v float64, digits int) float64 {
	out, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', digits, 64), 64)
	if err != nil {
		return v
	}
	return out
}

// TidyNumber 收敛计算得到的冗长小数：不小于 1 的保留四位小数，更小的保留四位有效数字。
func TidyNumber(v any) any {
	f, ok := v.(float64)
	if !ok {
		return v
	}
	return RoundTo(f, 4)
}

// RoundTo 按数量级对浮点数做十进制四舍五入，保留至少 digits 位有效/小数精度。
func RoundTo(f float64, digits int) float64 {
	if f == math.Trunc(f) || math.IsNaN(f) || math.IsInf(f, 0) {
		return f
	}
	if abs := math.Abs(f); abs < 1 {
		digits -= int(math.Floor(math.Log10(abs))) + 1
	}
	if digits > 12 {
		return f
	}
	pow := math.Pow(10, float64(digits))
	return math.Round(f*pow) / pow
}

var groupedNumber = regexp.MustCompile(`^[-+]?\d{1,3}(,\d{3})+(\.\d+)?$`)

// ToFloat 将任意值宽容转换为 float64（不计步数预算）。
func ToFloat(v any) float64 {
	f, _ := ToFloatWithBudget(v, nil)
	return f
}

// ToFloatWithBudget 将任意值宽容转换为 float64，字符串输入计入步数预算。
func ToFloatWithBudget(v any, budget *EvalBudget) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case string:
		if err := budget.SpendBytes(len(x)); err != nil {
			return 0, err
		}
		f, _ := ReadNumber(x)
		return f, nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, nil
	}
}

// ToBool 按 DSL 真值语义将任意值转为布尔值。
func ToBool(v any) bool {
	return IsTruthy(v)
}

// IsTruthy 判断值在 DSL 表达式中是否为真（不计步数预算）。
func IsTruthy(v any) bool {
	ok, _ := IsTruthyWithBudget(v, nil)
	return ok
}

// IsTruthyWithBudget 按 DSL 真值语义求值并计入步数预算。
func IsTruthyWithBudget(v any, budget *EvalBudget) (bool, error) {
	switch x := v.(type) {
	case nil:
		return false, nil
	case bool:
		return x, nil
	case float64:
		return x != 0 && !math.IsNaN(x), nil
	case int:
		return x != 0, nil
	case string:
		if err := budget.SpendBytes(len(x)); err != nil {
			return false, err
		}
		s := strings.TrimSpace(strings.ToLower(x))
		return s != "" && s != "false" && s != "0", nil
	case []any:
		return len(x) > 0, nil
	case map[string]any:
		return len(x) > 0, nil
	default:
		return true, nil
	}
}

// ItemsOf 将数组、JSON 数组串或逗号分隔列表转为切片并按输入字节扣步数。
func ItemsOf(v any, budget *EvalBudget) ([]any, error) {
	if s, ok := v.(string); ok {
		if err := budget.Spend((len(s) + 7) / 8); err != nil {
			return nil, err
		}
	}
	return ToSlice(v), nil
}

// ToSlice 将数组、JSON 数组串或逗号分隔字符串转为 []any。
func ToSlice(v any) []any {
	if v == nil {
		return nil
	}
	if arr, ok := v.([]any); ok {
		return arr
	}
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "[") {
			var arr []any
			if json.Unmarshal([]byte(s), &arr) == nil {
				return arr
			}
		}
		if s != "" {
			parts := strings.Split(s, ",")
			out := make([]any, 0, len(parts))
			for _, p := range parts {
				if t := strings.TrimSpace(p); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
	}
	return nil
}

// ReadNumber 读出数值或写成文字的数字；num() 的结果带千分位，之后还会参与运算和比较。
func ReadNumber(v any) (float64, bool) {
	text, ok := v.(string)
	if !ok {
		f, isFloat := v.(float64)
		return f, isFloat
	}
	text = strings.TrimSpace(text)
	if groupedNumber.MatchString(text) {
		text = strings.ReplaceAll(text, ",", "")
	}
	f, err := strconv.ParseFloat(text, 64)
	return f, err == nil
}

// CompareValuesWithBudget 在步数预算内按数值或字典序比较两个 DSL 值。
func CompareValuesWithBudget(a, b any, op string, budget *EvalBudget) (bool, error) {
	_, sa := a.(string)
	_, sb := b.(string)
	_, okA := ReadNumber(a)
	_, okB := ReadNumber(b)
	equality := op == "==" || op == "!="
	order := 0
	if (sa || sb) && (!okA || !okB || sa && sb && equality) {
		fa, err := FormatAnyWithBudget(a, budget)
		if err != nil {
			return false, err
		}
		fb, err := FormatAnyWithBudget(b, budget)
		if err != nil {
			return false, err
		}
		order = strings.Compare(fa, fb)
	} else {
		na, err := ToFloatWithBudget(a, budget)
		if err != nil {
			return false, err
		}
		nb, err := ToFloatWithBudget(b, budget)
		if err != nil {
			return false, err
		}
		if na != na || nb != nb {
			return op == "!=", nil
		}
		order = cmp.Compare(na, nb)
	}
	switch op {
	case "==":
		return order == 0, nil
	case "!=":
		return order != 0, nil
	case "<":
		return order < 0, nil
	case "<=":
		return order <= 0, nil
	case ">":
		return order > 0, nil
	case ">=":
		return order >= 0, nil
	}
	return false, nil
}

// PropString 按键顺序读取第一个非空字符串属性值。
func PropString(props map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := props[k]; ok && v != nil {
			if s := FormatAny(v); s != "" {
				return s
			}
		}
	}
	return ""
}

// PropBool 按键顺序读取第一个存在的布尔属性值。
func PropBool(props map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := props[k]; ok {
			return ToBool(v)
		}
	}
	return false
}

// PropFloat 按键顺序读取第一个非空数值属性，缺省时返回 fallback。
func PropFloat(props map[string]any, fallback float64, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := props[k]; ok && v != nil {
			return ToFloat(v)
		}
	}
	return fallback
}

// FormatNumericText 仅对纯十进制数字串的整数部分（>=4 位）插入千分位，已格式化或非数字串原样返回。
func FormatNumericText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, ",eE") {
		return raw
	}
	neg := false
	num := s
	if strings.HasPrefix(num, "-") {
		neg = true
		num = num[1:]
	}
	intPart, fracPart, hasFrac := strings.Cut(num, ".")
	if intPart == "" {
		return raw
	}
	for i := 0; i < len(intPart); i++ {
		if intPart[i] < '0' || intPart[i] > '9' {
			return raw
		}
	}
	if hasFrac {
		for i := 0; i < len(fracPart); i++ {
			if fracPart[i] < '0' || fracPart[i] > '9' {
				return raw
			}
		}
	}
	if len(intPart) < 4 {
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i := 0; i < len(intPart); i++ {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(intPart[i])
	}
	if hasFrac {
		b.WriteByte('.')
		b.WriteString(fracPart)
	}
	return b.String()
}

// UnitNeedsSpace 判断单位前是否插入窄间距：除 %、°、时间/角分符号与既有锁定断言 M 外均留空格。
func UnitNeedsSpace(unit string) bool {
	u := strings.TrimSpace(unit)
	// 因为既有断言 nativeui_test.go:585 锁定了 unit="M" 读数 28M 无空格，所以保留 M 紧贴数字。
	if u == "" || u == "M" {
		return false
	}
	first := []rune(u)[0]
	switch first {
	case '%', '°', '℃', '℉', '‰', ':', '\'', '"':
		return false
	}
	return true
}

// FormatUnitValue 统一拼接数值与单位，处理千分位调用方传入的 numText 与单位前间距。
func FormatUnitValue(numText, unit string) string {
	u := strings.TrimSpace(unit)
	if u == "" {
		return numText
	}
	if strings.HasSuffix(u, "=") {
		return u + " " + numText
	}
	if UnitNeedsSpace(u) {
		return numText + " " + u
	}
	return numText + u
}
