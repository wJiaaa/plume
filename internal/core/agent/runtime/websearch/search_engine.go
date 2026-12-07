// search_engine.go 提供面向 Agent 工具层的 web_search 执行引擎：现读加密设置、30s 超时、8 条上限、不可信标注与脱敏错误。
package websearch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/redact"
)

// SearchEngineConfig 配置 web_search 引擎实例。
type SearchEngineConfig struct {
	// Store 持久化搜索源选择与加密 API Key（每次搜索现读，修改立即生效）。
	Store *SettingsStore
	// StaticSettings 可选的纯内存静态设置回调（当未提供 Store 时使用，便于单测）。
	ReadSettings func() (SearchSettings, error)
	// Client 可注入自定义 HTTP 客户端，便于本地 mock 测试。
	Client *http.Client
	// EndpointOverrides 可选覆盖各搜索源请求地址（便于 httptest.NewServer 联调）。
	EndpointOverrides map[string]string
	// DDGBackoff 可选自定义 DuckDuckGo 限流退避序列。
	DDGBackoff []time.Duration
	// MaxResults 单次最大结果条数，<=0 时采用 DefaultMaxResults(8)。
	MaxResults int
	// Timeout 单次搜索超时上限，<=0 时采用 DefaultSearchTimeout(30s)。
	Timeout time.Duration
	// CustomProviders 可选覆盖默认搜索源列表。
	CustomProviders []SearchProvider
	// BrowserBackend 可选注入 L3 内置浏览器搜索后端（开启后成为默认零配置主力）。
	BrowserBackend BrowserSearchBackend
}

// SearchOutput 封装一次 web_search 的结构化结果与带安全标注的模型可读文本。
type SearchOutput struct {
	ProviderID string       `json:"providerId"`
	Query      string       `json:"query"`
	Count      int          `json:"count"`
	Result     SearchResult `json:"result"`
	Formatted  string       `json:"formatted"`
}

// SearchEngine 协调配置读取、搜索源仲裁、超时控制与结果格式化。
type SearchEngine struct {
	readSettings   func() (SearchSettings, error)
	maxResults     int
	timeout        time.Duration
	providerOpts   ProviderOptions
	customRegistry *Registry

	mu             sync.RWMutex
	browserBackend BrowserSearchBackend
}

// NewSearchEngine 构造网页搜索执行引擎。
func NewSearchEngine(cfg SearchEngineConfig) *SearchEngine {
	maxRes := cfg.MaxResults
	if maxRes <= 0 {
		maxRes = DefaultMaxResults
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultSearchTimeout
	}

	e := &SearchEngine{
		maxResults:     maxRes,
		timeout:        timeout,
		browserBackend: cfg.BrowserBackend,
		providerOpts: ProviderOptions{
			Client:            cfg.Client,
			EndpointOverrides: cfg.EndpointOverrides,
			DDGBackoff:        cfg.DDGBackoff,
		},
	}
	switch {
	case cfg.ReadSettings != nil:
		e.readSettings = cfg.ReadSettings
	case cfg.Store != nil:
		e.readSettings = cfg.Store.Read
	default:
		e.readSettings = func() (SearchSettings, error) {
			return SearchSettings{Keys: SearchKeys{}}, nil
		}
	}

	if len(cfg.CustomProviders) > 0 {
		e.customRegistry = NewRegistry(cfg.CustomProviders)
	}
	return e
}

// SetBrowserBackend 线程安全地注入或卸载 L3 内置浏览器搜索后端。
func (e *SearchEngine) SetBrowserBackend(b BrowserSearchBackend) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.browserBackend = b
	e.mu.Unlock()
}

// HasBrowserBackend 报告当前是否已绑定可用的内置浏览器搜索后端。
func (e *SearchEngine) HasBrowserBackend() bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	b := e.browserBackend
	e.mu.RUnlock()
	return b != nil && b.Available()
}

// Search 执行一次常规网页搜索，返回最多 MaxResults（默认 8）条结果并包裹不可信外部网页内容标注。
// 任何错误文本在返回前均经 redact.Text 脱敏，绝不泄漏 API Key。
func (e *SearchEngine) Search(ctx context.Context, rawQuery string) (SearchOutput, error) {
	return e.SearchWithRequest(ctx, SearchRequest{Query: rawQuery})
}

// SearchWithRequest 支持指定 topic（general / news）等高级参数执行网页搜索。
func (e *SearchEngine) SearchWithRequest(ctx context.Context, req SearchRequest) (SearchOutput, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" {
		return SearchOutput{}, &SearchError{Code: ErrCodeProviderError, Message: "`query` is required."}
	}

	settings, err := e.readSettings()
	if err != nil {
		return SearchOutput{}, &SearchError{
			Code:    ErrCodeProviderError,
			Message: "读取搜索设置失败: " + redact.Text(err.Error()),
			Cause:   sanitizeSecretCause(err),
		}
	}

	secrets := collectSecrets(settings.Keys)
	reg := e.customRegistry
	if reg == nil {
		// 每次搜索使用本次读取的独立密钥快照构建轻量注册表，避免并发请求互相污染密钥状态。
		keysSnapshot := settings.Keys
		e.mu.RLock()
		opts := e.providerOpts
		opts.BrowserBackend = e.browserBackend
		e.mu.RUnlock()
		reg = NewRegistry(DefaultProviders(func() SearchKeys { return keysSnapshot }, opts))
	}

	callCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	maxRes := e.maxResults
	if req.MaxResults > 0 && req.MaxResults < maxRes {
		maxRes = req.MaxResults
	}
	res, providerID, err := reg.Search(callCtx, SearchRequest{
		Query:      query,
		MaxResults: maxRes,
		Topic:      NormalizeSearchTopic(req.Topic),
	}, settings.Provider)
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			secs := int(e.timeout / time.Second)
			if secs <= 0 {
				secs = 1
			}
			return SearchOutput{}, &SearchError{
				Code:    ErrCodeTimeout,
				Message: fmt.Sprintf("搜索超时（%d 秒没有响应）", secs),
				Cause:   context.DeadlineExceeded,
			}
		}
		var se *SearchError
		if errors.As(err, &se) {
			return SearchOutput{}, &SearchError{
				Code:    se.Code,
				Message: redactWithSecrets(se.Message, secrets...),
				Cause:   sanitizeSecretCause(se.Cause, secrets...),
			}
		}
		return SearchOutput{}, &SearchError{
			Code:    ErrCodeProviderError,
			Message: redactWithSecrets(err.Error(), secrets...),
			Cause:   sanitizeSecretCause(err, secrets...),
		}
	}

	return SearchOutput{
		ProviderID: providerID,
		Query:      query,
		Count:      len(res.Sources),
		Result:     res,
		Formatted:  FormatSearchOutput(query, res, e.maxResults),
	}, nil
}

// FormatSearchOutput 将搜索结果格式化为带不可信外部内容安全标注的 <search> 块。
func FormatSearchOutput(query string, res SearchResult, maxResults int) string {
	if maxResults <= 0 {
		maxResults = DefaultMaxResults
	}
	safeQuery := strings.ReplaceAll(query, `"`, `'`)
	if len(res.Sources) == 0 && strings.TrimSpace(res.Content) == "" {
		return fmt.Sprintf("%s\n<search query=%q untrusted=\"true\">没有找到结果。</search>", UntrustedContentNotice, safeQuery)
	}

	var b strings.Builder
	b.WriteString(UntrustedContentNotice)
	b.WriteString("\n")
	fmt.Fprintf(&b, "<search query=%q untrusted=\"true\">\n", safeQuery)
	if strings.TrimSpace(res.Content) != "" {
		b.WriteString(strings.TrimSpace(res.Content))
		if len(res.Sources) > 0 {
			b.WriteString("\n\n")
		}
	}
	for i, src := range res.Sources {
		title := strings.TrimSpace(src.Title)
		if title == "" {
			title = hostOfURL(src.URL)
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		when := ""
		if strings.TrimSpace(src.PublishedAt) != "" {
			when = " (" + strings.TrimSpace(src.PublishedAt) + ")"
		}
		fmt.Fprintf(&b, "%d. %s%s\n   %s", i+1, title, when, src.URL)
		if strings.TrimSpace(src.Snippet) != "" {
			b.WriteString("\n   ")
			b.WriteString(strings.TrimSpace(src.Snippet))
		}
	}
	if res.Truncated {
		fmt.Fprintf(&b, "\n\n[只显示前 %d 条]", maxResults)
	}
	b.WriteString("\n</search>")
	return b.String()
}

// DescribeSearch 生成会话导出与转录展示使用的简洁英文描述（对齐原版 describe）。
func DescribeSearch(query string) string {
	q := strings.TrimSpace(query)
	if q == "" {
		return "Search the web"
	}
	return "Search " + q
}

func hostOfURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return raw
	}
	return u.Hostname()
}

func collectSecrets(keys SearchKeys) []string {
	if len(keys) == 0 {
		return nil
	}
	out := make([]string, 0, len(keys))
	for _, v := range keys {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func redactWithSecrets(msg string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, redact.Placeholder)
		}
	}
	return redact.Text(msg)
}

// sanitizeSecretCause 净化底层 Cause 错误并保留 context 哨兵，防止 errors.Unwrap 泄露 API Key 或 URL 令牌。
func sanitizeSecretCause(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errors.New(redactWithSecrets(err.Error(), secrets...))
}
