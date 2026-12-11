// websearch_meta.go 定义 6 大搜索源展示元数据与基于 internal/infra/locales 的双语解析辅助。
package searchindex

import (
	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/infra/locales"
)

type providerMeta struct {
	ID          string
	Name        func() string
	CostFn      func() string
	DescFn      func() string
	KeyID       websearch.KeyID
	NeedsKey    bool
	KeylessMode websearch.KeylessMode
}

func fixedText(v string) func() string { return func() string { return v } }

func (m providerMeta) displayName() string {
	if m.Name != nil {
		return m.Name()
	}
	return ""
}

func (m providerMeta) costText() string {
	if m.CostFn != nil {
		return m.CostFn()
	}
	return ""
}

func (m providerMeta) descText() string {
	if m.DescFn != nil {
		return m.DescFn()
	}
	return ""
}

var allProviderSpecs = []providerMeta{
	{
		ID:       websearch.ProviderTavily,
		Name:     fixedText("Tavily"),
		CostFn:   locales.SidxProvTavilyCost,
		DescFn:   locales.SidxProvTavilyDesc,
		KeyID:    websearch.KeyTavily,
		NeedsKey: true,
	},
	{
		ID:       websearch.ProviderDeepSeek,
		Name:     fixedText("DeepSeek"),
		CostFn:   locales.SidxProvDeepSeekCost,
		DescFn:   locales.SidxProvDeepSeekDesc,
		KeyID:    websearch.KeyDeepSeek,
		NeedsKey: true,
	},
	{
		ID:       websearch.ProviderBrave,
		Name:     fixedText("Brave Search"),
		CostFn:   locales.SidxProvBraveCost,
		DescFn:   locales.SidxProvBraveDesc,
		KeyID:    websearch.KeyBrave,
		NeedsKey: true,
	},
	{
		ID:       websearch.ProviderExa,
		Name:     fixedText("Exa"),
		CostFn:   locales.SidxProvExaCost,
		DescFn:   locales.SidxProvExaDesc,
		KeyID:    websearch.KeyExa,
		NeedsKey: true,
	},
	{
		ID:          websearch.ProviderBrowser,
		Name:        locales.SidxProvBrowserName,
		CostFn:      locales.SidxProvBrowserCost,
		DescFn:      locales.SidxProvBrowserDesc,
		KeylessMode: websearch.KeylessDefault,
	},
	{
		ID:          websearch.ProviderDDGInstant,
		Name:        locales.SidxProvDDGInstantName,
		CostFn:      locales.SidxProvDDGInstantCost,
		DescFn:      locales.SidxProvDDGInstantDesc,
		KeylessMode: websearch.KeylessOptional,
	},
	{
		ID:          websearch.ProviderDuckDuckGo,
		Name:        locales.SidxProvDDGWebName,
		CostFn:      locales.SidxProvDDGWebCost,
		DescFn:      locales.SidxProvDDGWebDesc,
		KeylessMode: websearch.KeylessOptional,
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

func providerDisplayName(id string) string {
	if spec, ok := providerMetaByID(id); ok {
		return spec.displayName()
	}
	return id
}
