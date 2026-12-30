// turn_stats_test.go 覆盖轮次统计聚合、多步定价/缓存命中率计算、相对时间与中英双语内联摘要格式化。
package cards

import (
	"math"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func floatPtr(v float64) *float64 { return &v }

func TestComputeTurnStatsAggregatesUsageCacheAndPricing(t *testing.T) {
	base := time.Date(2026, 12, 17, 23, 20, 0, 0, time.Local)
	providers := []llm.ProviderConfig{
		{
			ID: "anthropic",
			Models: []llm.ProviderModel{
				{
					ModelID: "claude-sonnet-4-6",
					Pricing: &llm.ModelPricing{
						Input:      3.0,
						Output:     15.0,
						CacheRead:  floatPtr(0.3),
						CacheWrite: floatPtr(3.75),
					},
				},
			},
		},
	}

	msgs := []*statetranscript.ChatMessage{
		{
			Id:          1,
			ProviderID:  "anthropic",
			ModelID:     "claude-sonnet-4-6",
			StartedAt:   base,
			FirstWordAt: base.Add(1 * time.Second),
			FinishedAt:  base.Add(6 * time.Second),
			Usage: &llm.Usage{
				Input:      1_000,
				Output:     500,
				CacheRead:  200_000,
				CacheWrite: 1_000,
				Total:      202_500,
			},
			OutputTokens: 500,
		},
		{
			Id:          2,
			ProviderID:  "anthropic",
			ModelID:     "claude-sonnet-4-6",
			StartedAt:   base.Add(8 * time.Second),
			FirstWordAt: base.Add(9 * time.Second),
			FinishedAt:  base.Add(14 * time.Second),
			Usage: &llm.Usage{
				Input:      1_000,
				Output:     570,
				CacheRead:  231_730,
				CacheWrite: 0,
				Total:      233_300,
			},
			OutputTokens: 570,
		},
	}

	stats := ComputeTurnStats(msgs, providers)
	if stats == nil {
		t.Fatal("ComputeTurnStats 不应返回 nil")
	}
	if stats.RequestCount != 2 {
		t.Fatalf("期望 2 次请求，实际 %d", stats.RequestCount)
	}
	if stats.TotalDuration != 14*time.Second || stats.ModelDuration != 12*time.Second || stats.DecodeDuration != 10*time.Second {
		t.Fatalf("耗时汇总异常：total=%v model=%v decode=%v", stats.TotalDuration, stats.ModelDuration, stats.DecodeDuration)
	}
	if stats.TotalTokens != 435_800 || stats.InputTokens != 2_000 || stats.OutputTokens != 1_070 || stats.CacheReadTokens != 431_730 || stats.CacheWriteTokens != 1_000 {
		t.Fatalf("Token 汇总异常：%+v", stats)
	}
	rate, ok := TurnCacheHitPercent(stats)
	if !ok || math.Abs(rate-99.31) > 0.05 {
		t.Fatalf("缓存命中率异常：ok=%v rate=%.3f", ok, rate)
	}
	tps, ok := TurnDecodeSpeedTPS(stats)
	if !ok || math.Abs(tps-107.0) > 0.05 {
		t.Fatalf("吐字速率异常：ok=%v tps=%.2f", ok, tps)
	}
	// 手算预期费用：(2000*3 + 1070*15 + 431730*0.3 + 1000*3.75) / 1e6 = 0.155319
	wantCost := (2000.0*3.0 + 1070.0*15.0 + 431730.0*0.3 + 1000.0*3.75) / 1_000_000.0
	if !stats.HasCost || math.Abs(stats.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("估算费用异常：hasCost=%v got=%.6f want=%.6f", stats.HasCost, stats.CostUSD, wantCost)
	}

	zh := locales.In("zh-Hans")
	if got := FormatTurnMetaSummaryFor(zh, stats); got != "435.8K · 缓存 99.3% · 107.0 tok/s · ≈$0.16" {
		t.Fatalf("中文内联摘要不符：%q", got)
	}
	en := locales.In("en")
	if got := FormatTurnMetaSummaryFor(en, stats); got != "435.8K · Cache 99.3% · 107.0 tok/s · ≈$0.16" {
		t.Fatalf("英文内联摘要不符：%q", got)
	}
	tipZh := FormatTurnMetaTooltipFor(zh, stats)
	for _, want := range []string{"这一轮 14.0s，模型应答 12.0s，2 次请求", "1,070 tokens ÷ 纯出字 10.0s", "输入 2.0K", "缓存读取 431.7K", "缓存写入 1.0K", "输出 1.1K"} {
		if !strings.Contains(tipZh, want) {
			t.Fatalf("中文悬停明细缺少 %q，实际=%q", want, tipZh)
		}
	}
}

func TestComputeTurnStatsZeroPricingAndFallbackModes(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.Local)

	// 1. ChatGPT 订阅制模型固定零费率，内联摘要省略 ≈$ 费用项且无缓存命中时省略缓存项。
	chatgptStats := ComputeTurnStats([]*statetranscript.ChatMessage{
		{
			Id:          1,
			ProviderID:  "chatgpt",
			ModelID:     "gpt-5",
			StartedAt:   base,
			FirstWordAt: base.Add(500 * time.Millisecond),
			FinishedAt:  base.Add(2500 * time.Millisecond),
			Usage:       &llm.Usage{Input: 800, Output: 200, Total: 1000},
		},
	})
	if chatgptStats == nil || !chatgptStats.HasCost || chatgptStats.CostUSD != 0 {
		t.Fatalf("ChatGPT 订阅模型应命中零费率：%+v", chatgptStats)
	}
	if got := FormatApproxCostUSD(chatgptStats); got != "" {
		t.Fatalf("零费率不应显示费用标签，实际 %q", got)
	}
	if got := FormatTurnMetaSummaryFor(locales.In("en"), chatgptStats); got != "1.0K · 100.0 tok/s" {
		t.Fatalf("无缓存零费率摘要不符：%q", got)
	}

	// 2. 无 Usage 仅有耗时与 OutputTokens 时，回退展示总耗时 + tok/s。
	durationOnly := ComputeTurnStats([]*statetranscript.ChatMessage{
		{
			Id:           2,
			StartedAt:    base,
			FirstWordAt:  base.Add(1 * time.Second),
			FinishedAt:   base.Add(5 * time.Second),
			OutputTokens: 400,
		},
	})
	if got := FormatTurnMetaSummaryFor(locales.In("zh-Hans"), durationOnly); got != "5.0s · 100.0 tok/s" {
		t.Fatalf("无 Usage 回退摘要不符：%q", got)
	}

	// 3. 相对时间文案核验（中英双语）。
	now := base.Add(7 * 24 * time.Hour)
	if got := FormatRelativeAgeFor(locales.In("zh-Hans"), base, now); got != "7 天前" {
		t.Fatalf("中文相对时间不符：%q", got)
	}
	if got := FormatRelativeAgeFor(locales.In("en"), base, now); got != "7d ago" {
		t.Fatalf("英文相对时间不符：%q", got)
	}
	if got := FormatRelativeAgeFor(locales.In("en"), now.Add(-15*time.Second), now); got != "Just now" {
		t.Fatalf("刚发送相对时间不符：%q", got)
	}
}
