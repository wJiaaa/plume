// persist.go 封装流式草稿快照拼装、空回复判定以及单步与标题生成的 spend 费用账本写入。
package agent

import (
	"context"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/session"
)

func draftContentSnapshot(thinking, text string) []llm.Content {
	var blocks []llm.Content
	if thinking != "" {
		blocks = append(blocks, llm.Content{Type: "thinking", Thinking: thinking})
	}
	if text != "" {
		blocks = append(blocks, llm.Content{Type: "text", Text: text})
	}
	return blocks
}

func hasReplyContent(m llm.Message) bool {
	if strings.TrimSpace(m.ErrorMessage) != "" {
		return true
	}
	for _, b := range m.Content {
		switch b.Type {
		case "text":
			if b.Text != "" {
				return true
			}
		case "thinking":
			if b.Thinking != "" {
				return true
			}
		case "tool_use":
			return true
		case "image":
			if b.Data != "" || b.Path != "" {
				return true
			}
		}
	}
	return false
}

func computeSpendCost(u llm.Usage, pricing *llm.ModelPricing) (float64, bool) {
	if pricing == nil {
		return 0, false
	}
	inRate := pricing.Input
	outRate := pricing.Output
	cacheRead := pricing.Input
	if pricing.CacheRead != nil {
		cacheRead = *pricing.CacheRead
	}
	cacheWrite := pricing.Input
	if pricing.CacheWrite != nil {
		cacheWrite = *pricing.CacheWrite
	}
	inTokens := max(0, u.Input)
	outTokens := max(0, u.Output)
	crTokens := max(0, u.CacheRead)
	cwTokens := max(0, u.CacheWrite)
	ctxTokens := float64(inTokens + crTokens + cwTokens)
	if len(pricing.Tiers) > 0 && ctxTokens > 0 {
		bestAbove := -1.0
		for _, tier := range pricing.Tiers {
			if ctxTokens > tier.AboveTokens && tier.AboveTokens > bestAbove {
				bestAbove = tier.AboveTokens
				inRate = tier.Input
				outRate = tier.Output
				if tier.CacheRead != nil {
					cacheRead = *tier.CacheRead
				} else if pricing.CacheRead != nil {
					cacheRead = *pricing.CacheRead
				} else {
					cacheRead = tier.Input
				}
				if tier.CacheWrite != nil {
					cacheWrite = *tier.CacheWrite
				} else if pricing.CacheWrite != nil {
					cacheWrite = *pricing.CacheWrite
				} else {
					cacheWrite = tier.Input
				}
			}
		}
	}
	perMillion := func(tokens int, rate float64) float64 {
		return (float64(tokens) * rate) / 1_000_000.0
	}
	cost := perMillion(inTokens, inRate) +
		perMillion(outTokens, outRate) +
		perMillion(crTokens, cacheRead) +
		perMillion(cwTokens, cacheWrite)
	return cost, true
}

func (a *Agent) recordStepSpend(
	ctx context.Context,
	sessionID string,
	fallbackProvider string,
	fallbackModel string,
	pricing *llm.ModelPricing,
	reply llm.Message,
	thinkingMS int64,
	toolsCount int,
	toolErrors int,
	toolMS int64,
) {
	if a.store == nil || reply.Usage == nil {
		return
	}
	u := *reply.Usage
	u.Input = max(0, u.Input)
	u.Output = max(0, u.Output)
	u.CacheRead = max(0, u.CacheRead)
	u.CacheWrite = max(0, u.CacheWrite)
	if u.Input+u.Output+u.CacheRead+u.CacheWrite == 0 {
		return
	}
	provider := strings.TrimSpace(reply.Provider)
	if provider == "" {
		provider = strings.TrimSpace(fallbackProvider)
	}
	modelID := strings.TrimSpace(reply.Model)
	if modelID == "" {
		modelID = strings.TrimSpace(fallbackModel)
	}
	effPricing := pricing
	if effPricing == nil {
		if provider == "chatgpt" {
			effPricing = llm.ZeroPricing()
		} else if entry, ok := catalog.CatalogModelFor("", modelID); ok {
			effPricing = catalog.CatalogPricing(entry.Model)
		}
	}
	cost, priced := computeSpendCost(u, effPricing)
	ts := reply.FinishedAt
	if ts == 0 {
		ts = reply.Timestamp
	}
	if ts == 0 {
		ts = time.Now().UnixMilli()
	}
	rec := session.SpendRecord{
		SessionID:  sessionID,
		Timestamp:  ts,
		Provider:   provider,
		Model:      modelID,
		Input:      u.Input,
		Output:     u.Output,
		CacheRead:  u.CacheRead,
		CacheWrite: u.CacheWrite,
		Cost:       cost,
		Priced:     priced,
	}
	if reply.StartedAt > 0 && reply.FinishedAt >= reply.StartedAt {
		dur := reply.FinishedAt - reply.StartedAt
		rec.DurationMS = &dur
	}
	if reply.StartedAt > 0 && reply.FirstWordAt >= reply.StartedAt {
		ttft := reply.FirstWordAt - reply.StartedAt
		rec.FirstTokenMS = &ttft
		if reply.FinishedAt >= reply.FirstWordAt {
			streamMS := reply.FinishedAt - reply.FirstWordAt
			if streamMS >= session.MinStreamMS {
				rec.StreamMS = &streamMS
			}
		}
	}
	if thinkingMS > 0 {
		tms := thinkingMS
		rec.ThinkingMS = &tms
	}
	if toolsCount > 0 {
		tc, te, tm := toolsCount, toolErrors, toolMS
		rec.Tools = &tc
		rec.ToolErrors = &te
		rec.ToolMS = &tm
	}
	// 账本落盘为辅助计量，不覆盖主对话返回错误。
	_, _ = a.store.RecordSpend(context.WithoutCancel(ctx), rec)
}
