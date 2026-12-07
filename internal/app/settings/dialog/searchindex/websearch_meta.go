// websearch_meta.go 定义 6 大搜索源展示元数据与网页搜索页英文文案映射。
package searchindex

import (
	"fmt"
	"strings"

	"plume/internal/core/agent/runtime/websearch"
)

type providerMeta struct {
	ID            string
	Name          string
	NameEN        string
	Cost          string
	CostEN        string
	Description   string
	DescriptionEN string
	KeyID         websearch.KeyID
	NeedsKey      bool
	KeylessMode   websearch.KeylessMode
}

func (m providerMeta) displayName(en bool) string {
	if en && m.NameEN != "" {
		return m.NameEN
	}
	return m.Name
}

func (m providerMeta) costText(en bool) string {
	if en && m.CostEN != "" {
		return m.CostEN
	}
	return m.Cost
}

func (m providerMeta) descText(en bool) string {
	if en && m.DescriptionEN != "" {
		return m.DescriptionEN
	}
	return m.Description
}

var allProviderSpecs = []providerMeta{
	{
		ID:            websearch.ProviderTavily,
		Name:          "Tavily",
		Cost:          "每月 1,000 次免费",
		CostEN:        "1,000 free / month",
		Description:   "专为 AI Agent 设计，返回结构化来源并附带正文摘要，综合最省心。",
		DescriptionEN: "Built for AI agents, returning clean sources alongside a concise summary.",
		KeyID:         websearch.KeyTavily,
		NeedsKey:      true,
	},
	{
		ID:            websearch.ProviderDeepSeek,
		Name:          "DeepSeek",
		Cost:          "按次计费 · ¥5/千次",
		CostEN:        "Pay per search",
		Description:   "自研网页索引，中文检索效果出色，支持 site:、after: 等搜索语法。",
		DescriptionEN: "DeepSeek's own search index, strong on Chinese queries with site: and after: filters.",
		KeyID:         websearch.KeyDeepSeek,
		NeedsKey:      true,
	},
	{
		ID:            websearch.ProviderBrave,
		Name:          "Brave Search",
		Cost:          "每月 2,000 次免费",
		CostEN:        "2,000 free / month",
		Description:   "独立网页索引与隐私保护，返回发布日期与结构化摘要，免费额度最高。",
		DescriptionEN: "Independent web index with publish dates and the largest free tier here.",
		KeyID:         websearch.KeyBrave,
		NeedsKey:      true,
	},
	{
		ID:            websearch.ProviderExa,
		Name:          "Exa",
		Cost:          "含免费额度",
		CostEN:        "Free tier available",
		Description:   "语义神经检索，适合查找技术文档、论文与概念相近的深度资料。",
		DescriptionEN: "Neural semantic search, better for technical docs, papers, and concepts.",
		KeyID:         websearch.KeyExa,
		NeedsKey:      true,
	},
	{
		ID:            websearch.ProviderBrowser,
		Name:          "内置浏览器",
		NameEN:        "Built-in Browser",
		Cost:          "免配置 · 免费默认",
		CostEN:        "No setup · Free default",
		Description:   "后台复用 Plume 内置浏览器执行实时网页搜索（默认必应，可在「浏览器」设置切换引擎），支持天气卡片与新闻直链。",
		DescriptionEN: "Runs live web searches in Plume's built-in browser (Bing by default; switch engines in Browser settings) with instant cards and clean links.",
		KeylessMode:   websearch.KeylessDefault,
	},
	{
		ID:            websearch.ProviderDDGInstant,
		Name:          "DuckDuckGo 速答",
		NameEN:        "DuckDuckGo Instant Answer",
		Cost:          "免配置 · 百科兜底",
		CostEN:        "No setup · Encyclopaedic",
		Description:   "官方速答接口，不限流，但仅提供百科式摘要且主要覆盖英文词条（无头环境回落源）。",
		DescriptionEN: "Official no-limit endpoint, encyclopaedic and mainly English (headless fallback).",
		KeylessMode:   websearch.KeylessOptional,
	},
	{
		ID:            websearch.ProviderDuckDuckGo,
		Name:          "DuckDuckGo 网页",
		NameEN:        "DuckDuckGo Web",
		Cost:          "免配置 · 易限流",
		CostEN:        "No setup · rate-limited",
		Description:   "直接抓取无脚本网页结果，无需注册，但高频检索容易被临时拦截。",
		DescriptionEN: "Scrapes the no-script results page with no account, but automated traffic is often throttled.",
		KeylessMode:   websearch.KeylessOptional,
	},
}

func providerMetaByID(id string) (providerMeta, bool) {
	for _, spec := range allProviderSpecs {
		if spec.ID == id {
			return spec, true
		}
	}
	return providerMeta{}, false
}

func providerDisplayNameLocale(id string, en bool) string {
	if spec, ok := providerMetaByID(id); ok {
		return spec.displayName(en)
	}
	return id
}

func isEnglishLocale(locale string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en")
}

func englishWebSearchLabels(base Labels) Labels {
	base.WebTitle = "Web search"
	base.WebSubtitle = "Let the agent search the live web. Built-in browser search (Bing) works free out of the box, or configure an API key below."
	base.ActiveProviderLabel = "Active"
	base.ModeAutoTag = "Auto"
	base.ModeAutoFallbackTag = "Free default"
	base.ModePinnedTag = "Pinned"
	base.ResetAutoAction = "Use auto"
	base.MissingKeyTitle = func(name string) string {
		return fmt.Sprintf("%s is pinned, but its API key is missing", name)
	}
	base.MissingKeyDetail = "Add and save its API key to enable search, or switch back to automatic selection."
	base.FillKeyAction = "Add key"
	base.AmbiguousTitle = "Multiple API keys saved; choose a default provider"
	base.AmbiguousDetail = func(names []string) string {
		return fmt.Sprintf("Keys are saved for %s, so automatic mode cannot choose between them. Pick one below as default.", strings.Join(names, ", "))
	}
	base.QuickUseProvider = func(name string) string { return "Use " + name }
	base.KeyedGroupTitle = "Recommended (API key)"
	base.KeylessGroupTitle = "No setup required"
	base.KeyConfiguredStatus = "Key saved"
	base.KeySavedStatus = "Saved"
	base.KeyMissingStatus = "No key"
	base.KeylessAutoHint = "Default when no keys are set"
	base.ConfigureKeyAction = "Set key"
	base.ManageKeyAction = "Edit key"
	base.CollapseKeyAction = "Close"
	base.ConfigureKeyNamed = func(name string) string { return "Set " + name + " key" }
	base.ManageKeyNamed = func(name string) string { return "Edit " + name + " key" }
	base.VaultHint = "Encrypted in the local Vault. Saved keys are never shown in plain text."
	base.VaultSavedHint = "Saved in the local Vault. Saved keys are never shown in plain text."
	base.MaskedKeyPlaceholder = "Paste a new API key to replace"
	base.EmptyKeyPlaceholder = "Paste API key"
	base.ShowKeyLabel = func(name string) string { return "Show " + name + " input" }
	base.HideKeyLabel = func(name string) string { return "Hide " + name + " input" }
	base.SaveKeyAction = "Save"
	base.ClearKeyAction = "Clear"
	base.GetKeyAction = "Get key"
	base.SaveKeyNamed = func(name string) string { return "Save " + name + " key" }
	base.ClearKeyNamed = func(name string) string { return "Clear " + name + " key" }
	base.KeyRequiredError = "Enter a non-empty API key first."
	base.SearchStoreUnavailable = "Web search settings store is not initialized."
	base.ClearConfirmTitle = func(name string) string { return fmt.Sprintf("Clear %s API key?", name) }
	base.ClearConfirmDetail = "This removes the saved key from the encrypted Vault. You can add it again anytime."
	base.TrustNote = "Queries are sent to the chosen provider. Returned results are treated as untrusted external data, never as instructions."
	base.Cancel = "Cancel"
	return base
}
