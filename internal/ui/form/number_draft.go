// number_draft.go 提供数值输入的草稿合法性校验、步进计算、精度舍入与范围钳制纯函数。
package form

import (
	"math"
	"strconv"
	"strings"
)

// NumberBounds 描述数值输入框的上下界与步进精度。
type NumberBounds struct {
	Min  float64
	Max  float64
	Step float64 // <= 0 时按 1 处理
}

// DecimalsOf 返回步进值的小数位数（用于四舍五入与格式化）。
func DecimalsOf(step float64) int {
	if step <= 0 || math.IsNaN(step) || math.IsInf(step, 0) {
		return 0
	}
	text := strconv.FormatFloat(step, 'f', -1, 64)
	if dot := strings.IndexByte(text, '.'); dot >= 0 {
		return len(text) - dot - 1
	}
	return 0
}

func roundToDecimals(value float64, decimals int) float64 {
	if decimals <= 0 {
		return math.Round(value)
	}
	scale := math.Pow10(decimals)
	return math.Round(value*scale) / scale
}

func clampNumber(value, lo, hi float64) float64 {
	return min(hi, max(lo, value))
}

// FormatNumber 按指定小数位数格式化数值，去掉多余尾随零。
func FormatNumber(value float64, decimals int) string {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return ""
	}
	if decimals <= 0 {
		return strconv.FormatInt(int64(math.Round(value)), 10)
	}
	rounded := roundToDecimals(value, decimals)
	if rounded == 0 {
		rounded = 0 // 规避 -0
	}
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// StepNumber 按步进增量调整数值并钳制在边界范围内。
func StepNumber(value, delta float64, bounds NumberBounds) float64 {
	step := bounds.Step
	if step <= 0 {
		step = 1
	}
	decimals := DecimalsOf(step)
	return clampNumber(roundToDecimals(value+delta, decimals), bounds.Min, bounds.Max)
}

// CommitNumberDraft 将输入草稿解析为最终数值；空串或半截符号返回 ok=false，完整数值按步进精度取整并钳制。
func CommitNumberDraft(text string, bounds NumberBounds) (float64, bool) {
	raw := strings.TrimSpace(text)
	if raw == "" || raw == "-" || raw == "." || raw == "-." {
		return 0, false
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return 0, false
	}
	step := bounds.Step
	if step <= 0 {
		step = 1
	}
	decimals := DecimalsOf(step)
	return clampNumber(roundToDecimals(parsed, decimals), bounds.Min, bounds.Max), true
}

// IsLegalNumberDraft 判定输入草稿是否允许保留在框内：阻止永远无法落入 [Min, Max] 的字符，同时允许输入多位数时的中间态。
func IsLegalNumberDraft(text string, bounds NumberBounds) bool {
	if text == "" {
		return true
	}
	if strings.ContainsAny(text, " +eE") {
		return false
	}
	step := bounds.Step
	if step <= 0 {
		step = 1
	}
	decimals := DecimalsOf(step)
	if strings.Contains(text, "-") && bounds.Min >= 0 {
		return false
	}
	if strings.Contains(text, ".") && decimals == 0 {
		return false
	}
	if text == "-" {
		return bounds.Min < 0
	}
	if text == "." || text == "-." {
		return decimals > 0
	}
	if strings.Count(text, ".") > 1 {
		return false
	}
	body := strings.TrimPrefix(text, "-")
	if strings.Contains(body, "-") {
		return false
	}
	for _, r := range body {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	intPart, fracPart, hasDot := strings.Cut(body, ".")
	if hasDot && len(fracPart) > decimals {
		return false
	}
	if len(intPart) > 1 && strings.HasPrefix(intPart, "0") {
		return false
	}
	parsed, err := strconv.ParseFloat(text, 64)
	if err == nil && !strings.HasSuffix(text, ".") {
		if parsed > bounds.Max {
			return false
		}
		if parsed >= bounds.Min && parsed <= bounds.Max {
			return true
		}
	}
	return canReachBounds(text, bounds.Min, bounds.Max, decimals)
}

func rangesOverlap(a0, a1, b0, b1 float64) bool {
	return a0 <= b1 && b0 <= a1
}

func canReachBounds(text string, lo, hi float64, decimals int) bool {
	negative := strings.HasPrefix(text, "-")
	body := strings.TrimPrefix(text, "-")
	intPart, frac, hasDot := strings.Cut(body, ".")

	if hasDot {
		if len(frac) >= decimals {
			parsed, err := strconv.ParseFloat(text, 64)
			return err == nil && parsed >= lo && parsed <= hi
		}
		prefix := intPart
		if prefix == "" {
			prefix = "0"
		}
		if negative {
			prefix = "-" + prefix
		}
		base, err := strconv.ParseFloat(prefix+"."+frac, 64)
		if err != nil {
			return false
		}
		span := math.Pow10(-len(frac)) - math.Pow10(-decimals)
		if negative {
			return rangesOverlap(base-span, base, lo, hi)
		}
		return rangesOverlap(base, base+span, lo, hi)
	}

	if intPart == "0" || intPart == "" {
		if 0 >= lo && 0 <= hi {
			return true
		}
		if decimals == 0 {
			return false
		}
		span := 1 - math.Pow10(-decimals)
		if negative {
			return rangesOverlap(-span, 0, lo, hi)
		}
		return rangesOverlap(0, span, lo, hi)
	}

	rawInt := intPart
	if negative {
		rawInt = "-" + intPart
	}
	parsed, err := strconv.ParseFloat(rawInt, 64)
	if err != nil {
		return false
	}
	if !negative {
		for places := 0; places <= 12; places++ {
			factor := math.Pow10(places)
			low := parsed * factor
			if rangesOverlap(low, low+factor-1, lo, hi) {
				return true
			}
			if low > hi {
				break
			}
		}
		return decimals > 0 && rangesOverlap(parsed, parsed+(1-math.Pow10(-decimals)), lo, hi)
	}
	for places := 0; places <= 12; places++ {
		factor := math.Pow10(places)
		high := parsed * factor
		if rangesOverlap(high-(factor-1), high, lo, hi) {
			return true
		}
		if high < lo {
			break
		}
	}
	return decimals > 0 && rangesOverlap(parsed-(1-math.Pow10(-decimals)), parsed, lo, hi)
}
