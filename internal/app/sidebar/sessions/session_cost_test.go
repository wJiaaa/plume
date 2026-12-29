// session_cost_test.go 覆盖按模型计价（常规价格、无价格、低金额、长上下文分档）与悬停卡格式化逻辑。
package sessions_test

import (
	"fmt"
	"testing"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func floatPtr(v float64) *float64 { return &v }

func TestSessionCostPricingAndTiers(t *testing.T) {
	m := locales.In("zh-Hans")
	providers := []llm.ProviderConfig{
		{
			ID:      "custom",
			Name:    "Custom",
			Enabled: true,
			Models: []llm.ProviderModel{
				{
					ModelID: "tier-model",
					Pricing: &llm.ModelPricing{
						Input:      3.0,
						Output:     15.0,
						CacheRead:  floatPtr(0.3),
						CacheWrite: floatPtr(3.75),
						Tiers: []llm.PricingTier{
							{
								AboveTokens: 200_000,
								Input:       6.0,
								Output:      22.5,
								CacheRead:   floatPtr(0.6),
								CacheWrite:  floatPtr(7.5),
							},
						},
					},
				},
				{
					ModelID: "cheap-model",
					Pricing: &llm.ModelPricing{
						Input:  0.1,
						Output: 0.2,
					},
				},
			},
		},
	}

	// 1. 常规价格（未超分档阈值）。
	statsNormal := session.Stats{
		Input:      100_000,
		Output:     50_000,
		CacheRead:  100_000,
		CacheWrite: 0,
		ByModel: map[string]session.Usage{
			"custom/tier-model": {Input: 100_000, Output: 50_000, CacheRead: 100_000},
		},
	}
	// contextTokens = 200,000（未超过 > 200,000），按基础价：0.3 + 0.75 + 0.03 = 1.08
	txt, priced := sidebarsess.FormatSessionCost(statsNormal, providers, m)
	if !priced || txt != "$1.08" {
		t.Fatalf("基础档计价错误：got=(%q, %v) want=(\"$1.08\", true)", txt, priced)
	}

	// 2. 超过 200,000 上下文阈值触发长上下文分档。
	statsTier := session.Stats{
		Input:     150_000,
		Output:    20_000,
		CacheRead: 100_000,
		ByModel: map[string]session.Usage{
			"custom/tier-model": {Input: 150_000, Output: 20_000, CacheRead: 100_000},
		},
	}
	// contextTokens = 250,000 > 200,000，按高档价：0.9 + 0.45 + 0.06 = 1.41
	txt, priced = sidebarsess.FormatSessionCost(statsTier, providers, m)
	if !priced || txt != "$1.41" {
		t.Fatalf("分档计价错误：got=(%q, %v) want=(\"$1.41\", true)", txt, priced)
	}

	// 3. 金额大于 $0.0001 但小于 $0.005 显示 "<$0.01"。
	statsTiny := session.Stats{
		Input:  5_000,
		Output: 5_000,
		ByModel: map[string]session.Usage{
			"custom/cheap-model": {Input: 5_000, Output: 5_000},
		},
	}
	txt, priced = sidebarsess.FormatSessionCost(statsTiny, providers, m)
	if !priced || txt != "<$0.01" {
		t.Fatalf("微额计价错误：got=(%q, %v) want=(\"<$0.01\", true)", txt, priced)
	}

	// 4. 查不到价格但有 token 用量显示「未定价」。
	statsUnpriced := session.Stats{
		Input: 1200,
		ByModel: map[string]session.Usage{
			"unknown/no-such-model-xyz": {Input: 1200},
		},
	}
	txt, priced = sidebarsess.FormatSessionCost(statsUnpriced, providers, m)
	if priced || txt != m.SessionCardUnpriced() {
		t.Fatalf("未计价模型显示错误：got=(%q, %v) want=(%q, false)", txt, priced, m.SessionCardUnpriced())
	}

	// 5. 零用量显示 "–"。
	txt, priced = sidebarsess.FormatSessionCost(session.Stats{}, providers, m)
	if priced || txt != "–" {
		t.Fatalf("无用量显示错误：got=(%q, %v) want=(\"–\", false)", txt, priced)
	}

	// 6. ZeroPricing 订阅模型记为 "$0.00" 且 priced=true，不跌落为未定价；即使退出登录移除了 chatgpt 也不回落到付费目录价。
	statsChatGPT := session.Stats{
		Input:  50_000,
		Output: 10_000,
		ByModel: map[string]session.Usage{
			"chatgpt/gpt-5.4": {Input: 50_000, Output: 10_000},
		},
	}
	providersWithoutChatGPT := append([]llm.ProviderConfig{
		{
			ID:      "openai",
			Name:    "OpenAI",
			BaseURL: "https://api.openai.com",
			Enabled: true,
			Models: []llm.ProviderModel{
				{ModelID: "gpt-5.4", Pricing: &llm.ModelPricing{Input: 2.5, Output: 15.0}},
			},
		},
	}, providers...)
	txt, priced = sidebarsess.FormatSessionCost(statsChatGPT, providersWithoutChatGPT, m)
	if !priced || txt != "$0.00" {
		t.Fatalf("ChatGPT 订阅模型登出后仍应记 $0.00 且已定价：got=(%q, %v)", txt, priced)
	}
}

func TestFormatCardCacheRateAndTokens(t *testing.T) {
	if got := sidebarsess.FormatCardCacheRate(session.Usage{}); got != "–" {
		t.Fatalf("零用量缓存命中率应为 –，实际 %q", got)
	}
	if got := sidebarsess.FormatCardCacheRate(session.Usage{Input: 200, CacheRead: 800}); got != "80%" {
		t.Fatalf("80%% 命中率计算错误，实际 %q", got)
	}
	if got := sidebarsess.FormatCardCacheRate(session.Usage{Input: 1, CacheRead: 999}); got != "99.9%" {
		t.Fatalf("接近 100%% 命中率应保留 1 位小数防四舍五入成 100%%，实际 %q", got)
	}
	if got := sidebarsess.FormatCardTokens(1500); got != "1.5k" {
		t.Fatalf("1500 tokens 应为 1.5k，实际 %q", got)
	}
	if got := sidebarsess.FormatCardTokens(2_500_000); got != "2.5M" {
		t.Fatalf("2.5M tokens 应为 2.5M，实际 %q", got)
	}
}

func TestHoverCardStatsCacheCapacityLimit(t *testing.T) {
	a := &state.App{
		Views:       map[string]*state.SessionView{},
		SessionList: sidebarsess.NewSessionListState(),
	}
	sessions := make([]session.Summary, 0, 300)
	for i := range 300 {
		id := fmt.Sprintf("sess-%03d", i)
		sessions = append(sessions, session.Summary{ID: id, UpdatedAt: int64(1000 + i)})
		a.Views[id] = &state.SessionView{Id: id, Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "hi"}}}
	}
	a.ReplaceSessionList(sessions)
	a.SessionList.HoverCard.ShownID = "sess-000"

	for _, sum := range sessions {
		if _, _, _, ok := sidebarsess.EnsureSessionCardStats(a, sum); !ok {
			t.Fatalf("EnsureSessionCardStats(%s) 应加载成功", sum.ID)
		}
	}
	if got := len(a.SessionList.HoverCard.StatsCache); got > 256 {
		t.Fatalf("悬停卡统计缓存不得超过 256 上限，got=%d", got)
	}
	if _, keepShown := a.SessionList.HoverCard.StatsCache["sess-000"]; !keepShown {
		t.Fatal("淘汰旧缓存时应保留当前正在展示的 ShownID")
	}
}
