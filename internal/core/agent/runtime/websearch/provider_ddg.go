// provider_ddg.go 实现免配置双搜索源：DuckDuckGo 速答接口（ddg-instant，默认）与无脚本网页检索（duckduckgo，可选）。
package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

const (
	ddgInstantEndpoint = "https://api.duckduckgo.com/"
	ddgHTMLEndpoint    = "https://html.duckduckgo.com/html/"
	ddgBrowserUA       = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	defaultDDGBackoff = []time.Duration{400 * time.Millisecond, 1200 * time.Millisecond}

	ddgLinkRe      = regexp.MustCompile(`(?is)<a[^>]+class="[^"]*result__a[^"]*"[^>]+href="([^"]+)"[^>]*>([\s\S]*?)</a>`)
	ddgLinkHref1Re = regexp.MustCompile(`(?is)<a[^>]+href="([^"]+)"[^>]+class="[^"]*result__a[^"]*"[^>]*>([\s\S]*?)</a>`)
	ddgSnippetRe   = regexp.MustCompile(`(?is)<a[^>]+class="[^"]*result__snippet[^"]*"[^>]*>([\s\S]*?)</a>`)
	ddgTagRe       = regexp.MustCompile(`<[^>]+>`)
	ddgSpaceRe     = regexp.MustCompile(`\s+`)
	ddgBlockedRe   = regexp.MustCompile(`(?i)anomaly|unusual traffic|blocked`)
	ddgUddgRe      = regexp.MustCompile(`[?&]uddg=([^&]+)`)
)

type instantTopic struct {
	FirstURL string         `json:"FirstURL"`
	Text     string         `json:"Text"`
	Topics   []instantTopic `json:"Topics"`
	Name     string         `json:"Name"`
}

type instantPayload struct {
	AbstractText  string         `json:"AbstractText"`
	AbstractURL   string         `json:"AbstractURL"`
	Heading       string         `json:"Heading"`
	Answer        string         `json:"Answer"`
	Definition    string         `json:"Definition"`
	DefinitionURL string         `json:"DefinitionURL"`
	RelatedTopics []instantTopic `json:"RelatedTopics"`
}

type instantAnswerProvider struct {
	client   *http.Client
	endpoint string
}

func newInstantAnswerProvider(client *http.Client, endpoint string) SearchProvider {
	if client == nil {
		client = &http.Client{}
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = ddgInstantEndpoint
	}
	return &instantAnswerProvider{client: client, endpoint: endpoint}
}

// ID 返回 DuckDuckGo 速答接口提供方的稳定标识符。
func (p *instantAnswerProvider) ID() string { return ProviderDDGInstant }

// Name 返回 DuckDuckGo 速答提供方的展示名称。
func (p *instantAnswerProvider) Name() string {
	return "DuckDuckGo 速答（免配置，只有百科式答案）"
}

// Available 始终返回 true，速答接口开箱即用。
func (p *instantAnswerProvider) Available() bool { return true }

// Keyless 返回 KeylessDefault，标识速答接口无需配置密钥。
func (p *instantAnswerProvider) Keyless() KeylessMode { return KeylessDefault }

// Search 调用 DuckDuckGo Instant Answer 接口执行免密百科检索。
func (p *instantAnswerProvider) Search(ctx context.Context, req SearchRequest) (SearchResult, error) {
	u, err := url.Parse(p.endpoint)
	if err != nil {
		return SearchResult{}, &SearchError{Code: ErrCodeProviderError, Message: "速答接口地址无效", Cause: sanitizeSecretCause(err)}
	}
	q := u.Query()
	q.Set("q", req.Query)
	q.Set("format", "json")
	q.Set("no_html", "1")
	q.Set("skip_disambig", "1")
	q.Set("t", "plume")
	u.RawQuery = q.Encode()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return SearchResult{}, &SearchError{Code: ErrCodeProviderError, Message: "速答接口请求失败", Cause: sanitizeSecretCause(err)}
	}
	httpReq.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return SearchResult{}, &SearchError{Code: ErrCodeAborted, Message: "搜索已取消", Cause: context.Canceled}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return SearchResult{}, &SearchError{Code: ErrCodeTimeout, Message: "速答接口请求超时", Cause: context.DeadlineExceeded}
		}
		return SearchResult{}, &SearchError{
			Code:    ErrCodeProviderError,
			Message: "速答接口请求失败: " + redact.Text(err.Error()),
			Cause:   sanitizeSecretCause(err),
		}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests {
		return SearchResult{}, &SearchError{Code: ErrCodeRateLimited, Message: "速答接口限流了"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SearchResult{}, &SearchError{
			Code:    ErrCodeProviderError,
			Message: fmt.Sprintf("速答接口返回 HTTP %d", resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes))
	if err != nil {
		return SearchResult{}, &SearchError{Code: ErrCodeProviderError, Message: "速答接口读取响应失败", Cause: sanitizeSecretCause(err)}
	}
	var payload instantPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return SearchResult{}, &SearchError{Code: ErrCodeProviderError, Message: "速答接口的返回读不懂", Cause: sanitizeSecretCause(err)}
	}

	return SearchResult{
		Content: instantAnswerOf(payload),
		Sources: instantSourcesOf(payload, effectiveMaxResults(req.MaxResults)),
	}, nil
}

func instantAnswerOf(p instantPayload) string {
	for _, cand := range []string{p.Answer, p.AbstractText, p.Definition} {
		if trimmed := strings.TrimSpace(cand); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func instantSourcesOf(p instantPayload, limit int) []SearchSource {
	sources := make([]SearchSource, 0, limit)
	seen := make(map[string]bool, limit)
	add := func(rawURL, text string) {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" || seen[rawURL] || len(sources) >= limit {
			return
		}
		seen[rawURL] = true
		snippet := strings.TrimSpace(text)
		src := SearchSource{URL: rawURL}
		if snippet != "" {
			head := snippet
			if idx := strings.Index(snippet, " - "); idx >= 0 {
				head = snippet[:idx]
			}
			src.Title = truncateRunes(head, 80)
			src.Snippet = snippet
		}
		sources = append(sources, src)
	}

	abstractText := strings.TrimSpace(p.AbstractText)
	if abstractText == "" {
		abstractText = p.Heading
	}
	add(p.AbstractURL, abstractText)
	add(p.DefinitionURL, p.Definition)

	var walk func(topics []instantTopic, depth int)
	walk = func(topics []instantTopic, depth int) {
		if len(topics) == 0 || depth > 3 {
			return
		}
		for _, topic := range topics {
			if len(topic.Topics) > 0 {
				walk(topic.Topics, depth+1)
			} else {
				add(topic.FirstURL, topic.Text)
			}
		}
	}
	walk(p.RelatedTopics, 0)
	return sources
}

type duckDuckGoProvider struct {
	client   *http.Client
	endpoint string
	backoff  []time.Duration
}

func newDuckDuckGoProvider(client *http.Client, endpoint string, backoff []time.Duration) SearchProvider {
	if client == nil {
		client = &http.Client{}
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = ddgHTMLEndpoint
	}
	if backoff == nil {
		backoff = defaultDDGBackoff
	}
	return &duckDuckGoProvider{
		client:   client,
		endpoint: endpoint,
		backoff:  backoff,
	}
}

// ID 返回 DuckDuckGo HTML 搜索提供方的稳定标识符。
func (p *duckDuckGoProvider) ID() string { return ProviderDuckDuckGo }

// Name 返回 DuckDuckGo HTML 搜索提供方的展示名称。
func (p *duckDuckGoProvider) Name() string { return "DuckDuckGo（免配置，质量有限）" }

// Available 始终返回 true，无需额外凭证即可调用。
func (p *duckDuckGoProvider) Available() bool { return true }

// Keyless 返回 KeylessOptional，标识其为可选免密兜底搜索源。
func (p *duckDuckGoProvider) Keyless() KeylessMode { return KeylessOptional }

// Search 带退避重试抓取并解析 DuckDuckGo HTML 搜索结果页。
func (p *duckDuckGoProvider) Search(ctx context.Context, req SearchRequest) (SearchResult, error) {
	html, err := p.fetchWithBackoff(ctx, req)
	if err != nil {
		return SearchResult{}, err
	}
	sources := ParseDDGResults(html)
	if len(sources) == 0 && ddgBlockedRe.MatchString(html) {
		return SearchResult{}, &SearchError{
			Code:    ErrCodeRateLimited,
			Message: "DuckDuckGo 暂时限流了，过一会儿再试",
		}
	}
	return SearchResult{Sources: sources}, nil
}

func classifyDDGContextError(ctx context.Context, err error) *SearchError {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return &SearchError{Code: ErrCodeAborted, Message: "搜索已取消", Cause: context.Canceled}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &SearchError{Code: ErrCodeTimeout, Message: "DuckDuckGo 请求超时", Cause: context.DeadlineExceeded}
	}
	return nil
}

func (p *duckDuckGoProvider) fetchWithBackoff(ctx context.Context, req SearchRequest) (string, error) {
	var lastErr error
	for attempt := 0; attempt <= len(p.backoff); attempt++ {
		if attempt > 0 {
			delay := p.backoff[attempt-1]
			if delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return "", classifyDDGContextError(ctx, ctx.Err())
				case <-timer.C:
				}
			} else if se := classifyDDGContextError(ctx, ctx.Err()); se != nil {
				return "", se
			}
		}

		form := url.Values{}
		form.Set("q", req.Query)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return "", &SearchError{Code: ErrCodeProviderError, Message: "DuckDuckGo 请求构造失败", Cause: sanitizeSecretCause(err)}
		}
		httpReq.Header.Set("User-Agent", ddgBrowserUA)
		httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		resp, err := p.client.Do(httpReq)
		if err != nil {
			if se := classifyDDGContextError(ctx, err); se != nil {
				return "", se
			}
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes))
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusAccepted {
			lastErr = &SearchError{Code: ErrCodeRateLimited, Message: "DuckDuckGo 限流"}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", &SearchError{
				Code:    ErrCodeProviderError,
				Message: fmt.Sprintf("DuckDuckGo 返回 HTTP %d", resp.StatusCode),
			}
		}
		if readErr != nil {
			if se := classifyDDGContextError(ctx, readErr); se != nil {
				return "", se
			}
			lastErr = readErr
			continue
		}
		return string(body), nil
	}
	var se *SearchError
	if errors.As(lastErr, &se) {
		return "", se
	}
	return "", &SearchError{
		Code:    ErrCodeProviderError,
		Message: "DuckDuckGo 请求失败",
		Cause:   sanitizeSecretCause(lastErr),
	}
}

// ParseDDGResults 从 DuckDuckGo 无脚本结果页 HTML 中提取结果列表，拆掉 /l/?uddg= 跳转壳并防止缺摘要错位。
func ParseDDGResults(html string) []SearchSource {
	type linkMatch struct {
		start int
		end   int
		href  string
		title string
	}
	collect := func(re *regexp.Regexp) []linkMatch {
		locs := re.FindAllStringSubmatchIndex(html, -1)
		out := make([]linkMatch, 0, len(locs))
		for _, idx := range locs {
			if len(idx) < 6 {
				continue
			}
			out = append(out, linkMatch{
				start: idx[0],
				end:   idx[1],
				href:  html[idx[2]:idx[3]],
				title: html[idx[4]:idx[5]],
			})
		}
		return out
	}

	matches := collect(ddgLinkRe)
	if len(matches) == 0 {
		matches = collect(ddgLinkHref1Re)
	}
	sources := make([]SearchSource, 0, len(matches))
	for i, m := range matches {
		realURL := unwrapDDGRedirect(m.href)
		if realURL == "" {
			continue
		}
		nextStart := len(html)
		if i+1 < len(matches) {
			nextStart = matches[i+1].start
		}
		between := html[m.end:nextStart]
		snippet := ""
		if sub := ddgSnippetRe.FindStringSubmatch(between); len(sub) >= 2 {
			snippet = stripInlineHTMLTags(sub[1])
		}
		sources = append(sources, SearchSource{
			URL:     realURL,
			Title:   stripInlineHTMLTags(m.title),
			Snippet: snippet,
		})
	}
	return sources
}

func unwrapDDGRedirect(href string) string {
	decoded := strings.ReplaceAll(href, "&amp;", "&")
	candidate := decoded
	if sub := ddgUddgRe.FindStringSubmatch(decoded); len(sub) >= 2 {
		unescaped, err := url.QueryUnescape(sub[1])
		if err != nil {
			return ""
		}
		candidate = unescaped
	} else if strings.HasPrefix(decoded, "//") {
		candidate = "https:" + decoded
	}
	u, err := url.Parse(strings.TrimSpace(candidate))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func stripInlineHTMLTags(s string) string {
	plain := DecodeEntities(ddgTagRe.ReplaceAllString(s, ""))
	return strings.TrimSpace(ddgSpaceRe.ReplaceAllString(plain, " "))
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}
