// session_cost.go 提供会话悬停卡的按模型费用估算（含长上下文分档）与数字/时间格式化辅助函数。
package main

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
)

type selectedPricingRates struct {
	input      float64
	output     float64
	cacheRead  float64
	cacheWrite float64
}

func selectPricingRates(usage session.Usage, pricing *llm.ModelPricing) selectedPricingRates {
	contextTokens := float64(usage.Input + usage.CacheRead + usage.CacheWrite)
	var chosen *llm.PricingTier
	for i := range pricing.Tiers {
		t := &pricing.Tiers[i]
		if contextTokens > t.AboveTokens {
			if chosen == nil || t.AboveTokens > chosen.AboveTokens {
				chosen = t
			}
		}
	}
	input := pricing.Input
	output := pricing.Output
	cacheReadPtr := pricing.CacheRead
	cacheWritePtr := pricing.CacheWrite
	if chosen != nil {
		input = chosen.Input
		output = chosen.Output
		if chosen.CacheRead != nil {
			cacheReadPtr = chosen.CacheRead
		}
		if chosen.CacheWrite != nil {
			cacheWritePtr = chosen.CacheWrite
		}
	}
	cacheRead := input
	if cacheReadPtr != nil {
		cacheRead = *cacheReadPtr
	}
	cacheWrite := input
	if cacheWritePtr != nil {
		cacheWrite = *cacheWritePtr
	}
	return selectedPricingRates{
		input:      input,
		output:     output,
		cacheRead:  cacheRead,
		cacheWrite: cacheWrite,
	}
}

func computeUsageCost(usage session.Usage, pricing *llm.ModelPricing) float64 {
	if pricing == nil {
		return 0
	}
	rates := selectPricingRates(usage, pricing)
	perMillion := func(tokens int, rate float64) float64 {
		return (float64(tokens) * rate) / 1_000_000.0
	}
	return perMillion(usage.Input, rates.input) +
		perMillion(usage.Output, rates.output) +
		perMillion(usage.CacheRead, rates.cacheRead) +
		perMillion(usage.CacheWrite, rates.cacheWrite)
}

func (a *app) resolveComposerModelPricing(model composerModel) *llm.ModelPricing {
	return resolveModelPricing(model.id, a.allDisplayProviders())
}

func resolveModelPricing(modelKey string, providers []llm.ProviderConfig) *llm.ModelPricing {
	key := strings.TrimSpace(modelKey)
	if key == "" {
		return nil
	}
	var providerID, modelID string
	if idx := strings.Index(key, "/"); idx >= 0 {
		providerID = key[:idx]
		modelID = key[idx+1:]
	} else {
		modelID = key
	}
	// ChatGPT 订阅套餐固定零费用计价，即使后续退出登录移除该供应商也不回落到按量目录价。
	if providerID == "chatgpt" {
		return llm.ZeroPricing()
	}

	var matchedBaseURL string
	for _, p := range providers {
		if providerID != "" && p.ID != providerID {
			continue
		}
		for _, m := range p.Models {
			if m.ModelID == modelID || p.ID+"/"+m.ModelID == key {
				if m.Pricing != nil {
					return m.Pricing
				}
				if matchedBaseURL == "" {
					matchedBaseURL = p.BaseURL
				}
			}
		}
	}
	// 第二轮不限 providerID，兼容历史消息只写了裸 modelID 或更换了 providerID 的场景。
	for _, p := range providers {
		for _, m := range p.Models {
			if m.ModelID == modelID || m.ModelID == key {
				if m.Pricing != nil {
					return m.Pricing
				}
				if matchedBaseURL == "" {
					matchedBaseURL = p.BaseURL
				}
			}
		}
	}
	if entry, ok := llm.CatalogModelFor(matchedBaseURL, modelID); ok {
		return llm.CatalogPricing(entry.Model)
	}
	return nil
}

func sessionFreshTokens(stats session.Stats) int {
	return stats.Input + stats.Output + stats.CacheWrite
}

func estimateSessionCost(stats session.Stats, providers []llm.ProviderConfig) (cost float64, priced bool) {
	for modelKey, usage := range stats.ByModel {
		if usage.Input+usage.Output+usage.CacheRead+usage.CacheWrite == 0 {
			continue
		}
		pricing := resolveModelPricing(modelKey, providers)
		if pricing == nil {
			continue
		}
		cost += computeUsageCost(usage, pricing)
		priced = true
	}
	return cost, priced
}

func formatSessionCost(stats session.Stats, providers []llm.ProviderConfig, m locales.Messages) (text string, priced bool) {
	cost, hasPrice := estimateSessionCost(stats, providers)
	if hasPrice {
		return formatPricedCost(cost), true
	}
	if sessionFreshTokens(stats) > 0 {
		return m.SessionCardUnpriced(), false
	}
	return "–", false
}

func formatPricedCost(cost float64) string {
	if cost <= 0 {
		return "$0.00"
	}
	if cost < 0.005 {
		return "<$0.01"
	}
	return formatUSD(cost)
}

// formatSessionSpendOrEstimate 优先使用逐请求落盘的 spend 账本真实累计费用（避免多轮聚合误触单次长上下文阶梯价），
// 当会话尚无已计价账本记录时回落到按消息用量估算。
func formatSessionSpendOrEstimate(
	stats session.Stats,
	spend session.SpendSummary,
	hasSpend bool,
	providers []llm.ProviderConfig,
	m locales.Messages,
) (text string, priced bool) {
	if hasSpend && spend.Entries > 0 && spend.UnpricedCount < spend.Entries {
		return formatPricedCost(spend.TotalCost), true
	}
	return formatSessionCost(stats, providers, m)
}

func (a *app) ensureSessionCardStats(summary session.Summary) (session.Stats, session.SpendSummary, bool, bool) {
	hc := &a.sessionList.hoverCard
	if hc.statsCache == nil {
		hc.statsCache = map[string]cachedSessionStats{}
	}
	if cached, ok := hc.statsCache[summary.ID]; ok && cached.loaded && cached.updatedAt == summary.UpdatedAt {
		return cached.stats, cached.spend, cached.hasSpend, true
	}
	if a.store == nil {
		if v := a.views[summary.ID]; v != nil {
			var st session.Stats
			for _, msg := range v.messages {
				st.MessageCount++
				if msg.mine {
					st.Turns++
				} else {
					st.Steps++
				}
			}
			hc.statsCache[summary.ID] = cachedSessionStats{updatedAt: summary.UpdatedAt, stats: st, loaded: true}
			return st, session.SpendSummary{}, false, true
		}
		return session.Stats{}, session.SpendSummary{}, false, false
	}
	if hc.statsLoading == nil {
		hc.statsLoading = map[string]int64{}
	}
	if loadingAt, busy := hc.statsLoading[summary.ID]; busy && loadingAt == summary.UpdatedAt {
		if cached, ok := hc.statsCache[summary.ID]; ok && cached.loaded {
			return cached.stats, cached.spend, cached.hasSpend, true
		}
		return session.Stats{}, session.SpendSummary{}, false, false
	}
	hc.cancelLoad()
	ctx, cancel := context.WithCancel(context.Background())
	hc.loadCancel = cancel
	hc.statsLoading[summary.ID] = summary.UpdatedAt

	sid := summary.ID
	updatedAt := summary.UpdatedAt
	store, update := a.store, a.update
	go func() {
		st, err := store.Stats(ctx, sid)
		var spend session.SpendSummary
		hasSpend := false
		if err == nil && ctx.Err() == nil {
			if sp, spErr := store.SessionSpend(ctx, sid); spErr == nil && sp.Entries > 0 {
				spend = sp
				hasSpend = true
			}
		}
		canceled := ctx.Err() != nil
		update(func() {
			if a.sessionList.hoverCard.statsLoading[sid] == updatedAt {
				delete(a.sessionList.hoverCard.statsLoading, sid)
			}
			if canceled || err != nil {
				return
			}
			if a.sessionList.hoverCard.statsCache == nil {
				a.sessionList.hoverCard.statsCache = map[string]cachedSessionStats{}
			}
			a.sessionList.hoverCard.statsCache[sid] = cachedSessionStats{
				updatedAt: updatedAt,
				stats:     st,
				spend:     spend,
				hasSpend:  hasSpend,
				loaded:    true,
			}
		})
	}()
	if cached, ok := hc.statsCache[summary.ID]; ok && cached.loaded {
		return cached.stats, cached.spend, cached.hasSpend, true
	}
	return session.Stats{}, session.SpendSummary{}, false, false
}

func formatUSD(amount float64) string {
	rounded := math.Round(amount*100) / 100
	whole := int(rounded)
	cents := int(math.Round((rounded - float64(whole)) * 100))
	if cents >= 100 {
		whole++
		cents -= 100
	}
	return fmt.Sprintf("$%s.%02d", formatGroupedInt(whole), cents)
}

func formatCardTokens(count int) string {
	switch {
	case count >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(count)/1e9)
	case count >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(count)/1e6)
	case count >= 1_000:
		return fmt.Sprintf("%.1fk", float64(count)/1e3)
	default:
		return fmt.Sprintf("%d", count)
	}
}

func formatCardTokensOrDash(count int) string {
	if count <= 0 {
		return "–"
	}
	return formatCardTokens(count)
}

func formatCardCacheRate(reply session.Usage) string {
	sent := reply.Input + reply.CacheRead + reply.CacheWrite
	if sent <= 0 {
		return "–"
	}
	rate := float64(reply.CacheRead) / float64(sent)
	whole := int(math.Round(rate * 100))
	if whole == 100 && rate < 1 {
		return fmt.Sprintf("%.1f%%", math.Floor(rate*1000)/10)
	}
	return fmt.Sprintf("%d%%", whole)
}

func formatCardWhen(at, now time.Time, m locales.Messages) string {
	localAt := at.Local()
	localNow := now.Local()
	days := int(localNow.Sub(localAt).Hours() / 24)
	if days <= 0 && localNow.YearDay() == localAt.YearDay() && localNow.Year() == localAt.Year() {
		return localAt.Format("15:04")
	}
	if days <= 1 && localNow.Sub(localAt) < 48*time.Hour && localNow.AddDate(0, 0, -1).YearDay() == localAt.YearDay() {
		return m.SessionCardYesterday()
	}
	if days < 1 {
		days = 1
	}
	if days < 30 {
		return m.SessionCardDaysAgo(days)
	}
	return fmt.Sprintf("%d/%d", int(localAt.Month()), localAt.Day())
}

func formatCardStarted(at, now time.Time) string {
	localAt := at.Local()
	localNow := now.Local()
	tStr := localAt.Format("15:04")
	if localAt.Year() == localNow.Year() && localAt.YearDay() == localNow.YearDay() {
		return tStr
	}
	return fmt.Sprintf("%d/%d %s", int(localAt.Month()), localAt.Day(), tStr)
}

func cardFolderName(path string) string {
	clean := strings.TrimRight(strings.TrimSpace(path), `/\`)
	if clean == "" {
		return ""
	}
	base := filepath.Base(clean)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return clean
	}
	return base
}
