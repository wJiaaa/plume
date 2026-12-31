// catalog_lookup.go 持有当前生效的模型目录（内嵌快照或更新过的远程版本），提供按端点与型号匹配、填值与搜索。
//
// 目录只是参考：导入模型、在编辑器里选中条目时把值一次性填进模型配置，之后配置归用户，目录更新不会改动它。
// 自动匹配顺序：同一端点（Base URL）下的同名模型 → 按型号家族找厂商官方条目和 OpenRouter 的参考值。
package catalog

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"net/url"
	"plume/internal/core/llm"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed catalogdata/model-catalog.json.gz
var bundledCatalogGzip []byte

const maxBundledCatalogBytes = 16 << 20

type catalogEndpointIndex struct {
	provider CatalogProvider
	models   map[string]CatalogModel
}

type catalogIndex struct {
	doc        CatalogDocument
	byProvider map[string]map[string]CatalogModel
	byEndpoint map[string][]catalogEndpointIndex
}

var (
	catalogMu     sync.RWMutex
	activeCatalog *catalogIndex
)

func decodeBundledCatalog(gz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(io.LimitReader(zr, maxBundledCatalogBytes))
}

func init() {
	raw, err := decodeBundledCatalog(bundledCatalogGzip)
	if err != nil {
		panic("invalid bundled model catalog gzip: " + err.Error())
	}
	doc, err := ParseCatalog(raw)
	if err != nil {
		panic("invalid bundled model catalog: " + err.Error())
	}
	activeCatalog = indexCatalog(doc)
}

func indexCatalog(doc CatalogDocument) *catalogIndex {
	idx := &catalogIndex{
		doc:        doc,
		byProvider: make(map[string]map[string]CatalogModel, len(doc.Providers)),
		byEndpoint: map[string][]catalogEndpointIndex{},
	}
	for _, p := range doc.Providers {
		models := map[string]CatalogModel{}
		endpoints := map[string]map[string]CatalogModel{}
		endpointOrder := []string{}
		for _, m := range p.Models {
			id := strings.ToLower(m.ID)
			bare := lastSegment(strings.TrimPrefix(id, "~"))
			if _, ok := models[id]; !ok {
				models[id] = m
			}
			if _, ok := models[bare]; !ok {
				models[bare] = m
			}
			endpoint := normalizeCatalogEndpoint(m.BaseURL)
			if endpoint == "" {
				continue
			}
			local, ok := endpoints[endpoint]
			if !ok {
				local = map[string]CatalogModel{}
				endpoints[endpoint] = local
				endpointOrder = append(endpointOrder, endpoint)
			}
			if _, ok := local[id]; !ok {
				local[id] = m
			}
		}
		idx.byProvider[p.ID] = models
		for _, endpoint := range endpointOrder {
			idx.byEndpoint[endpoint] = append(idx.byEndpoint[endpoint], catalogEndpointIndex{provider: p, models: endpoints[endpoint]})
		}
	}
	return idx
}

func lastSegment(id string) string {
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// normalizeCatalogEndpoint 把端点规整成可比较的形式：小写主机、去掉查询和尾斜杠，再去掉末尾的 `/v1`。
// 请求地址是 baseUrl 再补 `/v1/...`，所以 `https://x/v1` 与 `https://x` 是同一个端点。
func normalizeCatalogEndpoint(baseURL string) string {
	if baseURL == "" || strings.Contains(baseURL, "{") {
		return ""
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	origin := strings.ToLower(u.Scheme + "://" + u.Host)
	path := strings.TrimRight(u.Path, "/")
	return strings.TrimSuffix(origin+path, "/v1")
}

// ActiveCatalog 返回当前生效的目录。
func ActiveCatalog() CatalogDocument {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	return activeCatalog.doc
}

// InstallCatalog 换上一份目录，只在它比当前的新时生效，返回是否真的换了。
// 按 updatedAt 比而不是无条件替换：应用升级后内嵌快照可能比本地缓存的远程版本还新。
func InstallCatalog(doc CatalogDocument) bool {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	current := activeCatalog.doc
	if doc.Source.Revision == current.Source.Revision || doc.UpdatedTime().Before(current.UpdatedTime()) {
		return false
	}
	activeCatalog = indexCatalog(doc)
	return true
}

func familyProvider(id string) string {
	switch {
	case openAIFamily.MatchString(id):
		return "openai"
	case strings.HasPrefix(id, "claude-"):
		return "anthropic"
	case strings.HasPrefix(id, "gemini-"):
		return "google"
	case strings.HasPrefix(id, "kimi-") || strings.HasPrefix(id, "moonshot-"):
		return "moonshotai"
	case strings.HasPrefix(id, "glm-"):
		return "zai"
	case strings.HasPrefix(id, "deepseek-"):
		return "deepseek"
	case strings.HasPrefix(id, "grok-"):
		return "xai"
	case strings.HasPrefix(id, "minimax-"):
		return "minimax"
	case strings.HasPrefix(id, "mimo-"):
		return "xiaomi"
	case mistralFamily.MatchString(id):
		return "mistral"
	}
	return ""
}

var (
	openAIFamily     = regexp.MustCompile(`^(gpt-|o[134](-|$))`)
	mistralFamily    = regexp.MustCompile(`^(mistral|magistral|codestral|devstral|ministral)`)
	claudeDotVersion = regexp.MustCompile(`claude-(opus|sonnet|haiku|fable)-(\d+)\.(\d+)`)
	modelIDDecor     = regexp.MustCompile(`[-_:](?:extra-low|minimal|low|medium|high|xhigh|max|ultra|thinking|reasoning|preview|latest|agent|tiered|\d{4}-\d{2}-\d{2}|\d{8}|\d{4})$`)
)

// modelCandidates 只去掉认得的修饰后缀；不认识的版本号和付费/免费变体保持不同。
func modelCandidates(modelID string) []string {
	current := claudeDotVersion.ReplaceAllString(strings.ToLower(strings.TrimSpace(modelID)), "claude-$1-$2-$3")
	candidates := []string{current}
	if bare := lastSegment(current); bare != current {
		candidates = append(candidates, bare)
		current = bare
	}
	for modelIDDecor.MatchString(current) {
		current = modelIDDecor.ReplaceAllString(current, "")
		candidates = append(candidates, current)
	}
	return candidates
}

// CatalogModelFor 按端点与模型 ID 在目录里找参考条目；找不到返回 false。发给供应商的模型 ID 从不改写。
func CatalogModelFor(baseURL, modelID string) (CatalogEntry, bool) {
	catalogMu.RLock()
	idx := activeCatalog
	catalogMu.RUnlock()

	candidates := modelCandidates(modelID)
	if endpoint := normalizeCatalogEndpoint(strings.TrimSpace(baseURL)); endpoint != "" {
		for _, candidate := range candidates {
			for _, entry := range idx.byEndpoint[endpoint] {
				if m, ok := entry.models[candidate]; ok {
					return CatalogEntry{ProviderID: entry.provider.ID, Model: m}, true
				}
			}
		}
	}
	sources := []string{"openrouter"}
	if family := familyProvider(lastSegment(strings.ToLower(strings.TrimSpace(modelID)))); family != "" {
		sources = []string{family, "openrouter"}
	}
	for _, candidate := range candidates {
		for _, source := range sources {
			if m, ok := idx.byProvider[source][candidate]; ok {
				return CatalogEntry{ProviderID: source, Model: m}, true
			}
		}
	}
	return CatalogEntry{}, false
}

// CatalogPricing 把条目价格转成模型价格；四项全为 0 的订阅制端点当作没有价格，而不是「免费」。
func CatalogPricing(m CatalogModel) *llm.ModelPricing {
	if m.InputPrice == nil || m.OutputPrice == nil {
		return nil
	}
	anyPositive := *m.InputPrice > 0 || *m.OutputPrice > 0 ||
		(m.CacheReadPrice != nil && *m.CacheReadPrice > 0) || (m.CacheWritePrice != nil && *m.CacheWritePrice > 0)
	if !anyPositive {
		return nil
	}
	return &llm.ModelPricing{
		Input: *m.InputPrice, Output: *m.OutputPrice,
		CacheRead: m.CacheReadPrice, CacheWrite: m.CacheWritePrice,
		Tiers: m.Tiers, Source: llm.PricingSourceCatalog,
	}
}

// ApplyCatalogFill 把一个目录条目的上限、能力、思考档位和价格填进模型（输出上限不超过窗口）；ID 与名称不动。
// pi 的目录只收编码代理用的对话模型，都能调工具，所以工具能力总是开。
func ApplyCatalogFill(model llm.ProviderModel, entry CatalogModel) llm.ProviderModel {
	model.ContextWindow = entry.ContextWindow
	model.MaxOutputTokens = min(entry.MaxOutputTokens, entry.ContextWindow)
	model.SupportsThinking = entry.SupportsThinking
	if entry.SupportsThinking && len(entry.ThinkingLevels) > 0 {
		levels := make([]llm.ThinkingEffort, 0, len(entry.ThinkingLevels))
		for _, level := range entry.ThinkingLevels {
			levels = append(levels, llm.ThinkingEffort(level))
		}
		model.ThinkingOptions = llm.EncodeThinkingOptions(llm.ThinkingOptionsWithLevels(nil, levels))
	} else {
		model.ThinkingOptions = nil
	}
	model.SupportsImages = entry.SupportsImages
	model.SupportsTools = true
	model.Pricing = CatalogPricing(entry)
	return model
}

// CatalogEntry 是目录里的一条模型及其所在的上游供应商。
type CatalogEntry struct {
	ProviderID string
	Model      CatalogModel
}

// catalogPrimary 是搜索结果里排在前面的：厂商自己的条目和 OpenRouter 的参考值。
var catalogPrimary = map[string]bool{
	"openai": true, "anthropic": true, "google": true, "moonshotai": true, "zai": true,
	"deepseek": true, "xai": true, "minimax": true, "xiaomi": true, "openrouter": true,
}

// SearchCatalog 按空白分词、每个词都要出现在「供应商 模型 ID 名称」里，厂商条目优先，最多 limit 条。
func SearchCatalog(query string, limit int) []CatalogEntry {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil
	}
	doc := ActiveCatalog()
	var out []CatalogEntry
	for _, p := range doc.Providers {
		for _, m := range p.Models {
			hay := strings.ToLower(p.ID + " " + m.ID + " " + m.Name)
			matched := true
			for _, w := range words {
				if !strings.Contains(hay, w) {
					matched = false
					break
				}
			}
			if matched {
				out = append(out, CatalogEntry{ProviderID: p.ID, Model: m})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return catalogPrimary[out[i].ProviderID] && !catalogPrimary[out[j].ProviderID]
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// DefaultProviderModel 生成拉取/新增模型时的初始条目：按端点与模型 ID 查模型目录一次性填值，查不到用 DefaultModelLimits。
func DefaultProviderModel(baseURL, modelID string) llm.ProviderModel {
	id := strings.TrimSpace(modelID)
	model := llm.DefaultModelLimits
	if entry, ok := CatalogModelFor(baseURL, id); ok {
		model = ApplyCatalogFill(model, entry.Model)
	}
	model.ModelID = id
	model.Name = id
	return model
}

// ResolveModelPricing 按 modelKey（支持 providerID/modelID 或裸 modelID）依次匹配自定义供应商定价与目录参考定价；
// chatgpt 订阅套餐固定返回零费用，避免退登后误回落按量目录价。
func ResolveModelPricing(modelKey string, providers []llm.ProviderConfig) *llm.ModelPricing {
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
	if entry, ok := CatalogModelFor(matchedBaseURL, modelID); ok {
		return CatalogPricing(entry.Model)
	}
	return nil
}
