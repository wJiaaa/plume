// format.go 定义使用统计筛选顺序常量、坐标轴刻度规整（niceMax）与数值/文案格式化辅助函数。
package usage

import (
	"fmt"
	"math"
	"strings"
	"time"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

const (
	searchDebounceDelay      = 180 * time.Millisecond
	refreshSlowSkeletonDelay = 600 * time.Millisecond
	exportSuccessBannerTTL   = 6 * time.Second

	rangeIdxToday  = 0
	rangeIdx7D     = 1
	rangeIdx30D    = 2
	rangeIdxAll    = 3
	rangeIdxCustom = 4
)

var (
	rangeOrder   = []RangePreset{RangeToday, Range7D, Range30D, RangeAll, RangeCustom}
	metricOrder  = []ChartMetric{MetricTokens, MetricCost, MetricRequests, MetricSpeed}
	groupOrder   = []GroupBy{GroupModel, GroupModelProvider, GroupProvider}
	refreshSteps = []int{0, 5, 30, 60}
	niceSteps    = []float64{1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10}
)

func trimTrailingZeros(str string) string {
	if !strings.Contains(str, ".") {
		return str
	}
	out := strings.TrimRight(str, "0")
	return strings.TrimRight(out, ".")
}

// niceMax 将坐标轴上限规整为干净整数刻度（如 12M / 9M / 6M / 3M / 0），避免 10.91M / 8.18M 怪小数。
func niceMax(rawMax float64, tickCount int) float64 {
	count := max(1, tickCount)
	if math.IsNaN(rawMax) || math.IsInf(rawMax, 0) || rawMax <= 0 {
		return float64(count)
	}
	rawStep := rawMax / float64(count)
	mag := math.Pow(10, math.Floor(math.Log10(rawStep)))
	norm := rawStep / mag
	niceNorm := niceSteps[len(niceSteps)-1]
	for _, step := range niceSteps {
		if norm <= step+1e-9 {
			niceNorm = step
			break
		}
	}
	return niceNorm * mag * float64(count)
}

func formatCompactInt(n int64) string {
	return formatCompactFloat(float64(n))
}

func formatCompactFloat(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	av := math.Abs(v)
	switch {
	case av >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", v/1_000_000_000)
	case av >= 1_000_000:
		return fmt.Sprintf("%.2fM", v/1_000_000)
	case av >= 1_000:
		return fmt.Sprintf("%.1fK", v/1_000)
	default:
		return fmt.Sprintf("%.0f", math.Round(v))
	}
}

func formatAxisCompact(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || v == 0 {
		return "0"
	}
	av := math.Abs(v)
	switch {
	case av >= 1_000_000_000:
		return trimTrailingZeros(fmt.Sprintf("%.2f", v/1_000_000_000)) + "B"
	case av >= 1_000_000:
		return trimTrailingZeros(fmt.Sprintf("%.2f", v/1_000_000)) + "M"
	case av >= 1_000:
		return trimTrailingZeros(fmt.Sprintf("%.1f", v/1_000)) + "K"
	default:
		return trimTrailingZeros(fmt.Sprintf("%.1f", v))
	}
}

func formatCost(v float64, unpriced bool) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		v = 0
	}
	prefix := "$"
	if unpriced {
		prefix = "≥ $"
	}
	if v > 0 && v < 0.01 {
		return fmt.Sprintf("%s%.4f", prefix, v)
	}
	return fmt.Sprintf("%s%.2f", prefix, v)
}

func formatAxisCost(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return "$0"
	}
	if v < 0.01 {
		return "$" + trimTrailingZeros(fmt.Sprintf("%.4f", v))
	}
	if v >= 10 {
		return "$" + trimTrailingZeros(fmt.Sprintf("%.1f", v))
	}
	return "$" + trimTrailingZeros(fmt.Sprintf("%.2f", v))
}

func formatDurationMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
	}
	return fmt.Sprintf("%.1fm", float64(ms)/60_000.0)
}

func formatMetricValue(metric ChartMetric, v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	switch metric {
	case MetricCost:
		return formatCost(v, false)
	case MetricRequests:
		return fmt.Sprintf("%.0f", math.Round(v))
	case MetricSpeed:
		return fmt.Sprintf("%.0f t/s", math.Round(v))
	default:
		return formatCompactFloat(v)
	}
}

func formatAxisMetricValue(metric ChartMetric, v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	switch metric {
	case MetricCost:
		return formatAxisCost(v)
	case MetricRequests:
		return formatAxisCompact(math.Round(v))
	case MetricSpeed:
		return fmt.Sprintf("%.0f t/s", math.Round(v))
	default:
		return formatAxisCompact(v)
	}
}

func formatMonthLabel(m locales.Messages, month int) string {
	idx := max(1, min(12, month)) - 1
	parts := strings.Split(m.UsageMonthsShort(), ",")
	if idx >= 0 && idx < len(parts) {
		if label := strings.TrimSpace(parts[idx]); label != "" {
			return label
		}
	}
	return fmt.Sprintf("%d", idx+1)
}

func truncateLabel(text string, maxRunes int) string {
	rs := []rune(text)
	if len(rs) <= maxRunes || maxRunes <= 0 {
		return text
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(rs[:maxRunes-1]) + "…"
}

func tokenPartLabel(m locales.Messages, key string) string {
	switch key {
	case "system":
		return m.UsagePartSystem()
	case "instructions":
		return m.UsagePartInstructions()
	case "skills":
		return m.UsagePartSkills()
	case "tool_defs":
		return m.UsagePartToolDefs()
	case "user":
		return m.UsagePartUser()
	case "injected":
		return m.UsagePartInjected()
	case "assistant":
		return m.UsagePartAssistant()
	case "tool_results":
		return m.UsagePartToolResults()
	case "output_thinking":
		return m.UsagePartOutputThinking()
	default:
		return m.UsagePartOutputReply()
	}
}

func timingStageLabel(m locales.Messages, key string) string {
	switch key {
	case "wait_first":
		return m.UsageTimingWaitFirst()
	case "thinking":
		return m.UsageTimingThinking()
	case "reply":
		return m.UsageTimingReply()
	default:
		return m.UsageTimingTools()
	}
}

func missCauseLabel(m locales.Messages, cause session.CacheMissCause) string {
	switch cause {
	case session.MissCauseTools:
		return m.UsageMissCauseTools()
	case session.MissCausePrompt:
		return m.UsageMissCausePrompt()
	case session.MissCauseRewrite:
		return m.UsageMissCauseRewrite()
	case session.MissCauseProvider:
		return m.UsageMissCauseProvider()
	case session.MissCauseCompaction:
		return m.UsageMissCauseCompaction()
	case session.MissCauseRewind:
		return m.UsageMissCauseRewind()
	case session.MissCauseModel:
		return m.UsageMissCauseModel()
	default:
		return m.UsageMissCauseUnknown()
	}
}
