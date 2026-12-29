// turn_stats.go 负责轮次耗时、Token 分布、缓存命中与估算费用聚合，以及回复操作栏右侧的内联元信息条渲染。
package cards

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	statetranscript "plume/internal/app/state/interaction/transcript"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const fallbackCharsPerToken = 3.5

// ComputeTurnStats 汇总一轮助手消息的耗时、请求数、Token 分布、缓存命中与按模型定价估算的费用。
// 当本轮既无有效耗时也无真实用量数据时返回 nil。
func ComputeTurnStats(turnMsgs []*statetranscript.ChatMessage, providerSets ...[]llm.ProviderConfig) *statetranscript.TurnFooterStats {
	if len(turnMsgs) == 0 {
		return nil
	}
	var firstStart, lastEnd, prevEnd time.Time
	var halted, modelSum, decodeSum time.Duration
	var inTokens, outTokens, cacheReadTokens, cacheWriteTokens, totalTokens, reqCount int
	var costUSD float64
	var hasCost bool

	for _, m := range turnMsgs {
		if m == nil {
			continue
		}
		if !m.StartedAt.IsZero() {
			if firstStart.IsZero() || m.StartedAt.Before(firstStart) {
				firstStart = m.StartedAt
			}
			// 若上一步曾暂停或失败，扣掉人回来点「继续」前的等待空窗。
			if !prevEnd.IsZero() && m.StartedAt.After(prevEnd) {
				if gap := m.StartedAt.Sub(prevEnd); gap > 30*time.Second {
					halted += gap
				}
			}
		}
		if !m.FinishedAt.IsZero() {
			if lastEnd.IsZero() || m.FinishedAt.After(lastEnd) {
				lastEnd = m.FinishedAt
			}
			if m.Stopped || m.Failed != "" {
				prevEnd = m.FinishedAt
			} else {
				prevEnd = time.Time{}
			}
		}
		if !m.StartedAt.IsZero() && !m.FinishedAt.IsZero() && m.FinishedAt.After(m.StartedAt) {
			reqCount++
			dur := m.FinishedAt.Sub(m.StartedAt)
			modelSum += dur
			if !m.FirstWordAt.IsZero() && m.FinishedAt.After(m.FirstWordAt) {
				decodeSum += m.FinishedAt.Sub(m.FirstWordAt)
			} else {
				decodeSum += dur
			}
		}
		if m.Usage != nil {
			u := *m.Usage
			stepIn := max(0, u.Input)
			stepOut := max(0, u.Output)
			stepCR := max(0, u.CacheRead)
			stepCW := max(0, u.CacheWrite)
			stepTotal := u.Total
			if stepTotal <= 0 {
				stepTotal = stepIn + stepOut + stepCR + stepCW
			}
			inTokens += stepIn
			outTokens += stepOut
			cacheReadTokens += stepCR
			cacheWriteTokens += stepCW
			totalTokens += stepTotal
			if pricing := resolveTurnModelPricing(m.ProviderID, m.ModelID, providerSets...); pricing != nil {
				if c, priced := compaction.ComputeSpendCost(u, pricing); priced && !math.IsNaN(c) && !math.IsInf(c, 0) && c >= 0 {
					costUSD += c
					hasCost = true
				}
			}
		} else if m.OutputTokens > 0 {
			outTokens += m.OutputTokens
		} else if strings.TrimSpace(m.Text) != "" {
			outTokens += estimateFallbackTokens(m.Text)
		}
	}

	var total time.Duration
	if !firstStart.IsZero() && !lastEnd.IsZero() && lastEnd.After(firstStart) {
		total = max(modelSum, lastEnd.Sub(firstStart)-halted)
	}
	if total <= 0 && totalTokens <= 0 {
		return nil
	}
	return &statetranscript.TurnFooterStats{
		TotalDuration:    total,
		ModelDuration:    modelSum,
		DecodeDuration:   decodeSum,
		InputTokens:      inTokens,
		OutputTokens:     outTokens,
		CacheReadTokens:  cacheReadTokens,
		CacheWriteTokens: cacheWriteTokens,
		TotalTokens:      totalTokens,
		RequestCount:     reqCount,
		CostUSD:          costUSD,
		HasCost:          hasCost,
	}
}

func estimateFallbackTokens(text string) int {
	return int(math.Round(float64(utf8.RuneCountInString(text)) / fallbackCharsPerToken))
}

func resolveTurnModelPricing(providerID, modelID string, providerSets ...[]llm.ProviderConfig) *llm.ModelPricing {
	pid := strings.TrimSpace(providerID)
	mid := strings.TrimSpace(modelID)
	if pid == "" && strings.Contains(mid, "/") {
		if idx := strings.Index(mid, "/"); idx >= 0 {
			pid = strings.TrimSpace(mid[:idx])
			mid = strings.TrimSpace(mid[idx+1:])
		}
	}
	if mid == "" {
		return nil
	}
	// ChatGPT 订阅套餐固定零费用计价，即使后续退出登录移除该供应商也不回落到按量目录价。
	if pid == "chatgpt" {
		return llm.ZeroPricing()
	}

	var matchedBaseURL string
	if pid != "" {
		for _, providers := range providerSets {
			for _, p := range providers {
				if p.ID != pid {
					continue
				}
				for _, m := range p.Models {
					if m.ModelID == mid {
						if m.Pricing != nil {
							return m.Pricing
						}
						if matchedBaseURL == "" {
							matchedBaseURL = p.BaseURL
						}
					}
				}
			}
		}
	}
	// 历史消息未记录 providerID 或供应商改名时，回退按裸 modelID 在已配置供应商中查找定价。
	for _, providers := range providerSets {
		for _, p := range providers {
			for _, m := range p.Models {
				if m.ModelID == mid {
					if m.Pricing != nil {
						return m.Pricing
					}
					if matchedBaseURL == "" {
						matchedBaseURL = p.BaseURL
					}
				}
			}
		}
	}
	if entry, ok := catalog.CatalogModelFor(matchedBaseURL, mid); ok {
		return catalog.CatalogPricing(entry.Model)
	}
	return nil
}

// FormatRelativeAgeFor 返回消息底栏使用的带「前 / ago」后缀的紧凑相对时间文案。
func FormatRelativeAgeFor(m locales.Messages, at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	minutes := int(math.Round(now.Sub(at).Minutes()))
	if minutes < 1 {
		return m.RelativeTimeJustNow()
	}
	if minutes < 60 {
		return m.ChatRelMinutesAgo(minutes)
	}
	hours := int(math.Round(float64(minutes) / 60.0))
	if hours < 24 {
		return m.ChatRelHoursAgo(hours)
	}
	days := int(math.Round(float64(hours) / 24.0))
	if days < 30 {
		return m.ChatRelDaysAgo(days)
	}
	months := int(math.Round(float64(days) / 30.0))
	if months < 12 {
		return m.ChatRelMonthsAgo(months)
	}
	years := int(math.Round(float64(months) / 12.0))
	return m.ChatRelYearsAgo(years)
}

// FormatCompactTokens 将 Token 数量格式化为 435.8K / 1.25M / 850 等紧凑读数。
func FormatCompactTokens(n int) string {
	if n <= 0 {
		return "0"
	}
	v := float64(n)
	switch {
	case v >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", v/1_000_000_000)
	case v >= 1_000_000:
		return fmt.Sprintf("%.2fM", v/1_000_000)
	case v >= 1_000:
		return fmt.Sprintf("%.1fK", v/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// TurnCacheHitPercent 按与用量统计一致的口径计算本轮缓存命中百分比（无缓存命中时返回 false）。
func TurnCacheHitPercent(stats *statetranscript.TurnFooterStats) (float64, bool) {
	if stats == nil || stats.CacheReadTokens <= 0 {
		return 0, false
	}
	promptTotal := stats.InputTokens + stats.CacheReadTokens + stats.CacheWriteTokens
	if promptTotal <= 0 {
		return 0, false
	}
	return float64(stats.CacheReadTokens) / float64(promptTotal) * 100.0, true
}

// TurnDecodeSpeedTPS 计算本轮纯出字吞吐速率（tok/s）；无有效出字或时长时返回 false。
func TurnDecodeSpeedTPS(stats *statetranscript.TurnFooterStats) (float64, bool) {
	if stats == nil || stats.OutputTokens <= 0 {
		return 0, false
	}
	decode := stats.DecodeDuration
	if decode <= 0 {
		decode = stats.TotalDuration
	}
	if decode <= 0 {
		return 0, false
	}
	return float64(stats.OutputTokens) / decode.Seconds(), true
}

// FormatApproxCostUSD 格式化本轮估算美元费用（如 ≈$0.22）；未定价或零费率时返回空串。
func FormatApproxCostUSD(stats *statetranscript.TurnFooterStats) string {
	if stats == nil || !stats.HasCost || math.IsNaN(stats.CostUSD) || math.IsInf(stats.CostUSD, 0) || stats.CostUSD <= 0 {
		return ""
	}
	if stats.CostUSD >= 0.01 {
		return fmt.Sprintf("≈$%.2f", stats.CostUSD)
	}
	if stats.CostUSD >= 0.001 {
		return fmt.Sprintf("≈$%.3f", stats.CostUSD)
	}
	return "≈<$0.001"
}

// HasTurnMetaSummary 判断给定统计是否包含至少一项可展示的内联指标（纯非本地化结构判断）。
func HasTurnMetaSummary(stats *statetranscript.TurnFooterStats) bool {
	if stats == nil {
		return false
	}
	if stats.TotalTokens > 0 || stats.TotalDuration > 0 {
		return true
	}
	if _, ok := TurnCacheHitPercent(stats); ok {
		return true
	}
	if _, ok := TurnDecodeSpeedTPS(stats); ok {
		return true
	}
	return FormatApproxCostUSD(stats) != ""
}

// FormatTurnMetaSummaryFor 按「总 Token · 缓存命中 · 吐字速率 · 估算费用」顺序生成回复底栏单行摘要。
func FormatTurnMetaSummaryFor(m locales.Messages, stats *statetranscript.TurnFooterStats) string {
	if stats == nil {
		return ""
	}
	var parts []string
	if stats.TotalTokens > 0 {
		parts = append(parts, FormatCompactTokens(stats.TotalTokens))
	} else if stats.TotalDuration > 0 {
		parts = append(parts, kit.FormatSpan(stats.TotalDuration))
	}
	if rate, ok := TurnCacheHitPercent(stats); ok {
		parts = append(parts, m.ChatTurnMetaCacheHit(fmt.Sprintf("%.1f%%", rate)))
	}
	if tps, ok := TurnDecodeSpeedTPS(stats); ok {
		parts = append(parts, fmt.Sprintf("%.1f tok/s", tps))
	}
	if cost := FormatApproxCostUSD(stats); cost != "" {
		parts = append(parts, cost)
	}
	return strings.Join(parts, " · ")
}

// FormatTurnMetaTooltipFor 生成悬停统计文字时展示的多行明细（墙钟/模型耗时、请求数、纯出字与 Token 拆分）。
func FormatTurnMetaTooltipFor(m locales.Messages, stats *statetranscript.TurnFooterStats) string {
	if stats == nil {
		return ""
	}
	var lines []string
	if stats.TotalDuration > 0 && stats.ModelDuration > 0 && stats.RequestCount > 0 {
		lines = append(lines, m.ChatTurnMetaSummary(kit.FormatSpan(stats.TotalDuration), kit.FormatSpan(stats.ModelDuration), stats.RequestCount))
	}
	decode := stats.DecodeDuration
	if decode <= 0 {
		decode = stats.TotalDuration
	}
	if stats.OutputTokens > 0 && decode > 0 {
		lines = append(lines, m.ChatTurnMetaDecode(stats.OutputTokens, kit.FormatSpan(decode)))
	}
	if stats.TotalTokens > 0 {
		var breakdown []string
		if stats.InputTokens > 0 {
			breakdown = append(breakdown, m.ChatTurnMetaInput(FormatCompactTokens(stats.InputTokens)))
		}
		if stats.CacheReadTokens > 0 {
			breakdown = append(breakdown, m.ChatTurnMetaCacheRead(FormatCompactTokens(stats.CacheReadTokens)))
		}
		if stats.CacheWriteTokens > 0 {
			breakdown = append(breakdown, m.ChatTurnMetaCacheWrite(FormatCompactTokens(stats.CacheWriteTokens)))
		}
		if stats.OutputTokens > 0 {
			breakdown = append(breakdown, m.ChatTurnMetaOutput(FormatCompactTokens(stats.OutputTokens)))
		}
		if len(breakdown) > 0 {
			lines = append(lines, strings.Join(breakdown, " · "))
		}
	}
	return strings.Join(lines, "\n")
}

// BuildTurnMetaInline 在回复操作按钮右侧渲染紧凑内联元信息（相对时间 | 总 Token · 缓存命中 · tok/s · 估算费用），
// 窄宽时优先省略尾部指标，精确时间与轮次拆解分别收敛在时间与指标自身的悬停提示中。
func BuildTurnMetaInline(
	key string,
	createdAt time.Time,
	stats *statetranscript.TurnFooterStats,
	readMsgs func() locales.Messages,
	pal ui.Reader[theme.Palette],
) {
	hasTime := !createdAt.IsZero()
	hasMetrics := HasTurnMetaSummary(stats)
	if !hasTime && !hasMetrics {
		return
	}
	sentNow := ui.Current().Now()
	ui.Row().Key(key).Style(
		s.Align(s.Center),
		s.Gap(theme.Space6),
		s.Margin(0, 0, 0, theme.Space6),
		s.MinWidth(0),
		s.Shrink(1),
	).Children(func() {
		if hasTime {
			ui.Text(func() string {
				return FormatRelativeAgeFor(readMsgs(), createdAt, sentNow)
			}).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(palFaint(pal)),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.NoShrink(true),
			).Unselectable().Tooltip(createdAt.Format("2006/01/02 15:04:05"))
		}
		if hasTime && hasMetrics {
			ui.Box().Style(
				s.Width(1),
				s.Height(11),
				s.NoShrink(true),
				s.Background(s.Palette.Border),
			)
		}
		if hasMetrics {
			ui.Text(func() string {
				return FormatTurnMetaSummaryFor(readMsgs(), stats)
			}).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(palFaint(pal)),
				s.FontFeatures("tnum"),
				s.SingleLine(true),
				s.Ellipsis("…"),
				s.MinWidth(0),
				s.Shrink(1),
			).Unselectable().Tooltip(func() string {
				return FormatTurnMetaTooltipFor(readMsgs(), stats)
			})
		}
	})
}
