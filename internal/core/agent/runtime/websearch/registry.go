// registry.go 实现网页搜索提供方注册表、自动选源仲裁（含多 Key 歧义明确报错）与统一条数上限截断。
package websearch

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ProviderOptions 控制默认 6 大搜索源适配器的 HTTP 客户端、端点覆盖与退避策略（便于本地 mock 单测）。
type ProviderOptions struct {
	Client            *http.Client
	EndpointOverrides map[string]string
	DDGBackoff        []time.Duration
}

// Registry 管理已注册的搜索提供方并执行确定性选源与结果条数上限约束。
type Registry struct {
	order     []string
	providers map[string]SearchProvider
}

// NewRegistry 按传入顺序构建搜索提供方注册表。
func NewRegistry(list []SearchProvider) *Registry {
	r := &Registry{
		order:     make([]string, 0, len(list)),
		providers: make(map[string]SearchProvider, len(list)),
	}
	for _, p := range list {
		if p == nil || strings.TrimSpace(p.ID()) == "" {
			continue
		}
		id := p.ID()
		if _, exists := r.providers[id]; !exists {
			r.order = append(r.order, id)
		}
		r.providers[id] = p
	}
	return r
}

// DefaultProviders 构建与 Plume 原版一致的 6 大搜索提供方列表：
// 2 家免配置（duckduckgo optional + ddg-instant default）+ 4 家需 Key（tavily / exa / brave / deepseek）。
func DefaultProviders(readKeys func() SearchKeys, opts ProviderOptions) []SearchProvider {
	if readKeys == nil {
		readKeys = func() SearchKeys { return nil }
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	endpoint := func(id, def string) string {
		if opts.EndpointOverrides != nil {
			if override := strings.TrimSpace(opts.EndpointOverrides[id]); override != "" {
				return override
			}
		}
		return def
	}
	keyFor := func(k KeyID) func() string {
		return func() string {
			keys := readKeys()
			if keys == nil {
				return ""
			}
			return keys[k]
		}
	}
	return []SearchProvider{
		newDuckDuckGoProvider(client, endpoint(ProviderDuckDuckGo, ddgHTMLEndpoint), opts.DDGBackoff),
		newInstantAnswerProvider(client, endpoint(ProviderDDGInstant, ddgInstantEndpoint)),
		newKeyedProvider(ProviderTavily, keyFor(KeyTavily), client, endpoint(ProviderTavily, keyedSpecs[ProviderTavily].endpoint)),
		newKeyedProvider(ProviderExa, keyFor(KeyExa), client, endpoint(ProviderExa, keyedSpecs[ProviderExa].endpoint)),
		newKeyedProvider(ProviderBrave, keyFor(KeyBrave), client, endpoint(ProviderBrave, keyedSpecs[ProviderBrave].endpoint)),
		newKeyedProvider(ProviderDeepSeek, keyFor(KeyDeepSeek), client, endpoint(ProviderDeepSeek, keyedSpecs[ProviderDeepSeek].endpoint)),
	}
}

// Select 按规则选择本次搜索应使用的后端，纯本地判断不联网：
//  1. 显式指定 provider（非空且非 "auto"）：未注册报 SEARCH_PROVIDER_MISSING，缺 key 报 SEARCH_PROVIDER_UNAVAILABLE；
//  2. 自动选源：无可用报 SEARCH_PROVIDER_UNAVAILABLE；仅 1 家可用直用；
//  3. 仅配 1 把有效 Key 胜过免配置默认；同时配有多把 Key 且未指定默认源时必须报 SEARCH_PROVIDER_AMBIGUOUS，绝不静默乱选；
//  4. 均未配 Key 时选用唯一免配置默认后端（ddg-instant）。
func (r *Registry) Select(configuredID string) (SearchProvider, error) {
	chosenID := strings.TrimSpace(configuredID)
	if chosenID != "" && !strings.EqualFold(chosenID, ProviderAuto) {
		p, ok := r.providers[chosenID]
		if !ok {
			return nil, &SearchError{
				Code:    ErrCodeProviderMissing,
				Message: fmt.Sprintf("没有注册过叫 %s 的搜索提供方", chosenID),
			}
		}
		if !p.Available() {
			return nil, &SearchError{
				Code:    ErrCodeProviderUnavailable,
				Message: fmt.Sprintf("搜索提供方 %s 还不能用（多半是没填 key）", chosenID),
			}
		}
		return p, nil
	}

	usable := make([]SearchProvider, 0, len(r.order))
	for _, id := range r.order {
		if p := r.providers[id]; p != nil && p.Available() {
			usable = append(usable, p)
		}
	}
	if len(usable) == 0 {
		return nil, &SearchError{
			Code:    ErrCodeProviderUnavailable,
			Message: "没有可用的搜索提供方",
		}
	}
	if len(usable) == 1 {
		return usable[0], nil
	}

	configured := make([]SearchProvider, 0, len(usable))
	for _, p := range usable {
		if p.Keyless() == KeylessNone {
			configured = append(configured, p)
		}
	}
	if len(configured) == 1 {
		return configured[0], nil
	}
	if len(configured) > 1 {
		return nil, ambiguousProviderError(configured)
	}

	defaults := make([]SearchProvider, 0, len(usable))
	for _, p := range usable {
		if p.Keyless() == KeylessDefault {
			defaults = append(defaults, p)
		}
	}
	if len(defaults) == 1 {
		return defaults[0], nil
	}
	return nil, ambiguousProviderError(usable)
}

// Search 选源后调用对应后端执行搜索，并在注册表出口强制执行 MaxResults 截断。
func (r *Registry) Search(ctx context.Context, req SearchRequest, configuredID string) (SearchResult, string, error) {
	provider, err := r.Select(configuredID)
	if err != nil {
		return SearchResult{}, "", err
	}
	res, err := provider.Search(ctx, req)
	if err != nil {
		return SearchResult{}, provider.ID(), err
	}
	if req.MaxResults > 0 && len(res.Sources) > req.MaxResults {
		res.Sources = append([]SearchSource(nil), res.Sources[:req.MaxResults]...)
		res.Truncated = true
	}
	return res, provider.ID(), nil
}

func ambiguousProviderError(candidates []SearchProvider) *SearchError {
	ids := make([]string, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.ID())
	}
	return &SearchError{
		Code:    ErrCodeProviderAmbiguous,
		Message: fmt.Sprintf("有多个可用的搜索提供方（%s），请在设置里指定用哪个", strings.Join(ids, "、")),
	}
}
