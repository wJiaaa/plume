// provider_keyed.go 实现需要 API Key 的四大搜索源（Tavily / DeepSeek / Brave Search / Exa）HTTP 适配器。
package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"plume/internal/infra/redact"
)

const maxSearchResponseBytes = 4 * 1024 * 1024

var braveHighlightRe = regexp.MustCompile(`(?i)</?(?:strong|b|em)>`)

type keyedSpec struct {
	id              string
	name            string
	endpoint        string
	method          string
	resolveEndpoint func(base string, req SearchRequest) string
	auth            func(key string) map[string]string
	buildGET        func(req SearchRequest) url.Values
	buildPOST       func(req SearchRequest) any
	parse           func(body []byte) (SearchResult, error)
}

var keyedSpecs = map[string]keyedSpec{
	ProviderTavily: {
		id:       ProviderTavily,
		name:     "Tavily",
		endpoint: "https://api.tavily.com/search",
		method:   http.MethodPost,
		auth: func(key string) map[string]string {
			return map[string]string{"Authorization": "Bearer " + key}
		},
		buildPOST: func(req SearchRequest) any {
			body := map[string]any{
				"query":          req.Query,
				"max_results":    effectiveMaxResults(req.MaxResults),
				"include_answer": true,
			}
			if NormalizeSearchTopic(req.Topic) == TopicNews {
				body["topic"] = TopicNews
			}
			return body
		},
		parse: parseTavilyResponse,
	},
	ProviderExa: {
		id:       ProviderExa,
		name:     "Exa",
		endpoint: "https://api.exa.ai/search",
		method:   http.MethodPost,
		auth: func(key string) map[string]string {
			return map[string]string{"x-api-key": key}
		},
		buildPOST: func(req SearchRequest) any {
			body := map[string]any{
				"query":      req.Query,
				"numResults": effectiveMaxResults(req.MaxResults),
				"type":       "auto",
				"contents": map[string]any{
					"highlights": map[string]any{"numSentences": 1},
				},
			}
			if NormalizeSearchTopic(req.Topic) == TopicNews {
				body["category"] = TopicNews
			}
			return body
		},
		parse: parseExaResponse,
	},
	ProviderBrave: {
		id:       ProviderBrave,
		name:     "Brave Search",
		endpoint: "https://api.search.brave.com/res/v1/web/search",
		method:   http.MethodGet,
		resolveEndpoint: func(base string, req SearchRequest) string {
			if NormalizeSearchTopic(req.Topic) == TopicNews && strings.HasSuffix(base, "/res/v1/web/search") {
				return strings.TrimSuffix(base, "/res/v1/web/search") + "/res/v1/news/search"
			}
			return base
		},
		auth: func(key string) map[string]string {
			return map[string]string{
				"X-Subscription-Token": key,
				"Accept":               "application/json",
			}
		},
		buildGET: func(req SearchRequest) url.Values {
			v := url.Values{}
			v.Set("q", req.Query)
			v.Set("count", strconv.Itoa(effectiveMaxResults(req.MaxResults)))
			return v
		},
		parse: parseBraveResponse,
	},
	ProviderDeepSeek: {
		id:       ProviderDeepSeek,
		name:     "DeepSeek",
		endpoint: "https://api.deepseek.com/v1/tools/search",
		method:   http.MethodPost,
		auth: func(key string) map[string]string {
			return map[string]string{"Authorization": "Bearer " + key}
		},
		// DeepSeek /v1/tools/search 暂无独立 news topic 字段，按通用查询直发避免上游 400 拒收。
		buildPOST: func(req SearchRequest) any {
			return map[string]any{
				"query": req.Query,
				"count": effectiveMaxResults(req.MaxResults),
			}
		},
		parse: parseDeepSeekResponse,
	},
}

type keyedProvider struct {
	spec     keyedSpec
	endpoint string
	readKey  func() string
	client   *http.Client
}

func newKeyedProvider(id string, readKey func() string, client *http.Client, endpoint string) SearchProvider {
	spec, ok := keyedSpecs[id]
	if !ok {
		return nil
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = spec.endpoint
	}
	var clientCopy http.Client
	if client != nil {
		clientCopy = *client
	}
	origCheckRedirect := clientCopy.CheckRedirect
	// 禁用跨站与降级重定向，防止自定义鉴权头（x-api-key / X-Subscription-Token）泄漏给第三方站点。
	clientCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= MaxRedirects {
			return fmt.Errorf("stopped after %d redirects", MaxRedirects)
		}
		if len(via) > 0 {
			start := via[0].URL
			prev := via[len(via)-1].URL
			if !SameSite(start, req.URL) || !SameSite(prev, req.URL) {
				return fmt.Errorf("refused cross-site redirect (%s -> %s)", redact.Text(originOf(prev)), redact.Text(originOf(req.URL)))
			}
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		return nil
	}
	return &keyedProvider{
		spec:     spec,
		endpoint: endpoint,
		readKey:  readKey,
		client:   &clientCopy,
	}
}

// ID 返回该密钥型搜索提供方的稳定标识符。
func (p *keyedProvider) ID() string { return p.spec.id }

// Name 返回该密钥型搜索提供方的展示名称。
func (p *keyedProvider) Name() string { return p.spec.name }

// Keyless 返回 KeylessNone，标识必须配置有效 API Key 才可启用。
func (p *keyedProvider) Keyless() KeylessMode { return KeylessNone }

// Available 实时读取密钥回调并报告当前是否已配置非空 API Key。
func (p *keyedProvider) Available() bool {
	if p.readKey == nil {
		return false
	}
	return strings.TrimSpace(p.readKey()) != ""
}

// Search 携带已配置的 API Key 调用对应商业搜索接口并解析结构化结果。
func (p *keyedProvider) Search(ctx context.Context, req SearchRequest) (SearchResult, error) {
	key := ""
	if p.readKey != nil {
		key = strings.TrimSpace(p.readKey())
	}
	if key == "" {
		return SearchResult{}, &SearchError{
			Code:    ErrCodeProviderUnavailable,
			Message: fmt.Sprintf("%s 没有配置 API key", p.spec.name),
		}
	}

	httpReq, err := p.buildRequest(ctx, req, key)
	if err != nil {
		return SearchResult{}, &SearchError{
			Code:    ErrCodeProviderError,
			Message: fmt.Sprintf("%s 请求构造失败: %s", p.spec.name, sanitizeSecretError(err, key)),
			Cause:   sanitizeSecretCause(err, key),
		}
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return SearchResult{}, classifySearchDoError(p.spec.name, key, err)
	}
	defer func() { _ = resp.Body.Close() }() // 释放搜索 HTTP 响应体

	if err := classifySearchHTTPStatus(p.spec.name, resp.StatusCode); err != nil {
		return SearchResult{}, err
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes))
	if err != nil {
		return SearchResult{}, &SearchError{
			Code:    ErrCodeProviderError,
			Message: fmt.Sprintf("%s 读取响应失败: %s", p.spec.name, sanitizeSecretError(err, key)),
			Cause:   sanitizeSecretCause(err, key),
		}
	}
	res, err := p.spec.parse(body)
	if err != nil {
		return SearchResult{}, &SearchError{Code: ErrCodeProviderError, Message: fmt.Sprintf("%s 的返回读不懂", p.spec.name), Cause: sanitizeSecretCause(err, key)}
	}
	return res, nil
}

func classifySearchDoError(name, key string, err error) error {
	if errors.Is(err, context.Canceled) {
		return &SearchError{Code: ErrCodeAborted, Message: "搜索已取消", Cause: context.Canceled}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &SearchError{Code: ErrCodeTimeout, Message: fmt.Sprintf("%s 请求超时", name), Cause: context.DeadlineExceeded}
	}
	return &SearchError{
		Code:    ErrCodeProviderError,
		Message: fmt.Sprintf("%s 请求失败: %s", name, sanitizeSecretError(err, key)),
		Cause:   sanitizeSecretCause(err, key),
	}
}

func classifySearchHTTPStatus(name string, status int) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &SearchError{Code: ErrCodeProviderUnauthorized, Message: fmt.Sprintf("%s 拒绝了这个 API key", name)}
	case status == http.StatusTooManyRequests:
		return &SearchError{Code: ErrCodeRateLimited, Message: fmt.Sprintf("%s 限流了", name)}
	case status < 200 || status >= 300:
		return &SearchError{Code: ErrCodeProviderError, Message: fmt.Sprintf("%s 返回 HTTP %d", name, status)}
	default:
		return nil
	}
}

func (p *keyedProvider) buildRequest(ctx context.Context, req SearchRequest, key string) (*http.Request, error) {
	endpoint := p.endpoint
	if p.spec.resolveEndpoint != nil {
		endpoint = p.spec.resolveEndpoint(endpoint, req)
	}
	if p.spec.method == http.MethodGet {
		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		for k, vals := range p.spec.buildGET(req) {
			for _, v := range vals {
				q.Set(k, v)
			}
		}
		u.RawQuery = q.Encode()
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		for hk, hv := range p.spec.auth(key) {
			httpReq.Header.Set(hk, hv)
		}
		return httpReq, nil
	}

	raw, err := json.Marshal(p.spec.buildPOST(req))
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for hk, hv := range p.spec.auth(key) {
		httpReq.Header.Set(hk, hv)
	}
	return httpReq, nil
}

func effectiveMaxResults(n int) int {
	if n <= 0 {
		return DefaultMaxResults
	}
	return n
}

func sanitizeSecretError(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, redact.Placeholder)
	}
	return redact.Text(msg)
}

func parseTavilyResponse(body []byte) (SearchResult, error) {
	var data struct {
		Answer  string `json:"answer"`
		Results []struct {
			URL, Title, Content string
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return SearchResult{}, err
	}
	sources := make([]SearchSource, 0, len(data.Results))
	for _, item := range data.Results {
		if strings.TrimSpace(item.URL) != "" {
			sources = append(sources, SearchSource{URL: item.URL, Title: item.Title, Snippet: item.Content})
		}
	}
	return SearchResult{Content: data.Answer, Sources: sources}, nil
}

func parseExaResponse(body []byte) (SearchResult, error) {
	var data struct {
		Results []struct {
			URL           string   `json:"url"`
			Title         string   `json:"title"`
			Highlights    []string `json:"highlights"`
			Summary       string   `json:"summary"`
			Text          string   `json:"text"`
			PublishedDate string   `json:"publishedDate"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return SearchResult{}, err
	}
	sources := make([]SearchSource, 0, len(data.Results))
	for _, item := range data.Results {
		if strings.TrimSpace(item.URL) == "" {
			continue
		}
		snippet := ""
		for _, h := range item.Highlights {
			if trimmed := strings.TrimSpace(h); trimmed != "" {
				snippet = trimmed
				break
			}
		}
		if snippet == "" {
			snippet = strings.TrimSpace(item.Summary)
		}
		if snippet == "" {
			snippet = clipExaSnippet(item.Text, 600)
		}
		sources = append(sources, SearchSource{URL: item.URL, Title: item.Title, Snippet: snippet, PublishedAt: item.PublishedDate})
	}
	return SearchResult{Sources: sources}, nil
}

func clipExaSnippet(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	if maxRunes <= 0 || len(trimmed) <= maxRunes {
		return trimmed
	}
	r := []rune(trimmed)
	if len(r) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}

func parseBraveResponse(body []byte) (SearchResult, error) {
	type braveItem struct {
		URL, Title, Description, Age string
	}
	var data struct {
		Web struct {
			Results []braveItem `json:"results"`
		} `json:"web"`
		Results []braveItem `json:"results"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return SearchResult{}, err
	}
	items := data.Web.Results
	if len(items) == 0 {
		items = data.Results
	}
	sources := make([]SearchSource, 0, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.URL) != "" {
			sources = append(sources, SearchSource{
				URL:         item.URL,
				Title:       braveHighlightRe.ReplaceAllString(item.Title, ""),
				Snippet:     braveHighlightRe.ReplaceAllString(item.Description, ""),
				PublishedAt: item.Age,
			})
		}
	}
	return SearchResult{Sources: sources}, nil
}

func parseDeepSeekResponse(body []byte) (SearchResult, error) {
	var data struct {
		Results []struct {
			URL, Title, Snippet, Summary, Date string
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return SearchResult{}, err
	}
	sources := make([]SearchSource, 0, len(data.Results))
	for _, item := range data.Results {
		if strings.TrimSpace(item.URL) == "" {
			continue
		}
		snippet := strings.TrimSpace(item.Summary)
		if snippet == "" {
			snippet = strings.TrimSpace(item.Snippet)
		}
		sources = append(sources, SearchSource{URL: item.URL, Title: item.Title, Snippet: snippet, PublishedAt: item.Date})
	}
	return SearchResult{Sources: sources}, nil
}
