// client.go 实现生图双协议调度、OpenRouter 优先 chat 路由、404/405 自动回退与 baseUrl+modelId 路由记忆缓存。
package images

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/netguard"
)

// Client 封装多协议 AI 生图客户端，支持并发安全路由记忆与 5 分钟超时保护。
type Client struct {
	httpClient           *http.Client
	timeout              time.Duration
	allowPrivateDownload bool

	mu     sync.RWMutex
	routes map[string]Protocol
}

// SetAllowPrivateDownloadForTest 仅用于本地 httptest 单测放行回环地址图片下载；生产默认严格禁止私网/回环 SSRF。
func (c *Client) SetAllowPrivateDownloadForTest(allow bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.allowPrivateDownload = allow
	c.mu.Unlock()
}

func (c *Client) privateDownloadAllowed() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.allowPrivateDownload
}

// NewClient 构造双协议生图客户端（httpClient 为 nil 时使用默认超时 5 分钟的客户端）。
func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:       DefaultTimeout,
			CheckRedirect: netguard.RejectCrossOriginRedirect,
		}
	} else if httpClient.CheckRedirect == nil {
		cloned := *httpClient
		cloned.CheckRedirect = netguard.RejectCrossOriginRedirect
		httpClient = &cloned
	}
	return &Client{
		httpClient: httpClient,
		timeout:    DefaultTimeout,
		routes:     map[string]Protocol{},
	}
}

// RouteKey 按规范化后的 baseUrl + modelId 生成稳定的协议路由记忆键。
func RouteKey(baseURL, modelID string) string {
	base := strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	model := strings.ToLower(strings.TrimSpace(modelID))
	return base + "\x00" + model
}

// IsOpenRouterBaseURL 判断上游地址是否为 OpenRouter（需优先走 /v1/chat/completions）。
func IsOpenRouterBaseURL(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return strings.Contains(strings.ToLower(baseURL), "openrouter.ai")
	}
	host := strings.ToLower(u.Hostname())
	return host == "openrouter.ai" || strings.HasSuffix(host, ".openrouter.ai")
}

// PreferredProtocol 结合记忆缓存与供应商特性返回首选生图协议。
func (c *Client) PreferredProtocol(baseURL, modelID string) Protocol {
	if c != nil {
		key := RouteKey(baseURL, modelID)
		c.mu.RLock()
		cached, ok := c.routes[key]
		c.mu.RUnlock()
		if ok {
			return cached
		}
	}
	if IsOpenRouterBaseURL(baseURL) {
		return ProtocolChat
	}
	return ProtocolImages
}

func (c *Client) remember(baseURL, modelID string, proto Protocol) {
	if c == nil || proto == "" {
		return
	}
	c.mu.Lock()
	if c.routes == nil {
		c.routes = map[string]Protocol{}
	}
	c.routes[RouteKey(baseURL, modelID)] = proto
	c.mu.Unlock()
}

func alternateProtocol(p Protocol) Protocol {
	if p == ProtocolChat {
		return ProtocolImages
	}
	return ProtocolChat
}

// Generate 执行生图或改图请求：
// 首选协议命中 404/405 时自动回退另一协议并按 baseUrl+modelId 记忆可用路线；
// 鉴权/配额/拒审错误立即返回，绝不回退或重试。
func (c *Client) Generate(ctx context.Context, req Request) (Result, error) {
	if c == nil {
		c = NewClient(nil)
	}
	req.BaseURL = strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	req.ModelID = strings.TrimSpace(req.ModelID)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Count = NormalizeCount(req.Count)
	req.Quality = NormalizeQuality(req.Quality)
	req.Background = NormalizeBackground(req.Background)

	if req.BaseURL == "" || req.ModelID == "" || req.Prompt == "" {
		return Result{}, &APIError{Kind: ErrInvalid, Message: "baseUrl, modelId and prompt are required"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := c.timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > timeout {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	first := c.PreferredProtocol(req.BaseURL, req.ModelID)
	res, err := c.callProtocolWithRetry(ctx, first, req)
	if err == nil {
		c.remember(req.BaseURL, req.ModelID, first)
		return res, nil
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.CanFallback() {
		return Result{}, err
	}

	second := alternateProtocol(first)
	res2, err2 := c.callProtocolWithRetry(ctx, second, req)
	if err2 == nil {
		c.remember(req.BaseURL, req.ModelID, second)
		return res2, nil
	}
	return Result{}, err2
}

type tokenHTTPStatusCoder interface {
	HTTPStatusCode() int
}

// resolveTokenForAttempt 在每次重试轮次内动态解析 TokenSource，避免跨退避窗口复用过期令牌；
// 网络错误、DeadlineExceeded 与 429/5xx 归类为可重试 ErrUpstream，其余凭据故障立返 ErrAuth。
func resolveTokenForAttempt(ctx context.Context, req Request) (Request, error) {
	if req.TokenSource == nil {
		return req, nil
	}
	tok, err := req.TokenSource(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return req, ctx.Err()
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) || errors.Is(err, context.DeadlineExceeded) {
			return req, &APIError{Kind: ErrUpstream, Message: strings.TrimSpace(err.Error())}
		}
		var statusErr tokenHTTPStatusCoder
		if errors.As(err, &statusErr) {
			code := statusErr.HTTPStatusCode()
			if code == http.StatusTooManyRequests || code >= 500 {
				return req, &APIError{StatusCode: code, Kind: ErrUpstream, Message: strings.TrimSpace(err.Error())}
			}
		}
		return req, &APIError{StatusCode: http.StatusUnauthorized, Kind: ErrAuth, Message: strings.TrimSpace(err.Error())}
	}
	if trimmed := strings.TrimSpace(tok); trimmed != "" {
		req.APIKey = trimmed
	}
	return req, nil
}

func (c *Client) callProtocolWithRetry(ctx context.Context, proto Protocol, req Request) (Result, error) {
	const maxTransientRetries = 2
	for attempt := 0; ; attempt++ {
		attemptReq, err := resolveTokenForAttempt(ctx, req)
		var res Result
		if err == nil {
			res, err = c.callProtocol(ctx, proto, attemptReq)
		}
		if err == nil || attempt >= maxTransientRetries || !isTransientImageError(ctx, err) {
			return res, err
		}
		delay := time.Duration(1200*(attempt+1)) * time.Millisecond
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.RetryAfterMs > 0 && apiErr.RetryAfterMs <= 15_000 {
			delay = time.Duration(apiErr.RetryAfterMs) * time.Millisecond
		}
		if req.OnRetry != nil {
			req.OnRetry(attempt+1, delay.Milliseconds(), err.Error())
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Result{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func isTransientImageError(ctx context.Context, err error) bool {
	if err == nil || (ctx != nil && ctx.Err() != nil) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Kind == ErrUpstream &&
			(apiErr.StatusCode == 0 || apiErr.StatusCode >= 500 || apiErr.StatusCode == 408 || apiErr.StatusCode == http.StatusTooManyRequests)
	}
	return true
}

func (c *Client) callProtocol(ctx context.Context, proto Protocol, req Request) (Result, error) {
	switch proto {
	case ProtocolChat:
		return c.generateViaChat(ctx, req)
	default:
		return c.generateViaImages(ctx, req)
	}
}

// buildEndpoint 兼容用户填写已含 /v1 或不含 /v1 的 BaseURL，生成标准 OpenAI 路径。
func buildEndpoint(baseURL, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(base), "/v1") || strings.Contains(strings.ToLower(base), "/api/v1") {
		return base + suffix
	}
	return base + "/v1" + suffix
}

func applyAuthHeaders(h http.Header, apiKey string, extra map[string]string) {
	if key := strings.TrimSpace(apiKey); key != "" {
		h.Set("Authorization", "Bearer "+key)
	}
	for k, v := range extra {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			h.Set(k, v)
		}
	}
}
