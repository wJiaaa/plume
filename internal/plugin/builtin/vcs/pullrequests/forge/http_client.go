// http_client.go 提供统一系统代理、禁自动重定向、无 Cookie、30s/60s 超时、8MiB/24MiB 限流与脱敏的 HTTP 请求底座。
package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"plume/internal/infra/redact"
)

const (
	// DefaultAPITimeout 为常规平台 API 请求超时上限（30 秒）。
	DefaultAPITimeout = 30 * time.Second
	// DiffAPITimeout 为拉取大 Diff 的请求超时上限（60 秒）。
	DiffAPITimeout = 60 * time.Second

	// MaxJSONBytes 为单个 JSON 响应体读取硬上限（8 MiB）。
	MaxJSONBytes int64 = 8 * 1024 * 1024
	// MaxDiffBytes 为单个 Diff 响应体读取硬上限（24 MiB）。
	MaxDiffBytes int64 = 24 * 1024 * 1024
	// MaxAvatarBytes 为单张用户头像读取硬上限（512 KiB）。
	MaxAvatarBytes int64 = 512 * 1024

	// MaxDiffFiles 为单次 PR Diff 最多展示的变更文件数。
	MaxDiffFiles = 300
	// MaxDiffLinesPerFile 为单个变更文件 Diff 最多保留的行数。
	MaxDiffLinesPerFile = 4000
)

var (
	// ErrRedirectBlocked 表示服务端试图返回 3xx 重定向且已被强制阻断。
	ErrRedirectBlocked = errors.New("forge: redirect blocked")
	// ErrResponseTooLarge 表示服务端响应超过安全体积上限。
	ErrResponseTooLarge = errors.New("forge: response body exceeds limit")
	// ErrUnauthorized 表示个人访问令牌无效或已过期。
	ErrUnauthorized = errors.New("forge: authentication failed")
)

type httpRoundTripper = http.RoundTripper

type safeHTTP struct {
	apiClient  *http.Client
	diffClient *http.Client
	token      string
	userAgent  string
}

func newSafeHTTP(token string, customRT http.RoundTripper) *safeHTTP {
	rt := customRT
	if rt == nil {
		rt = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          16,
			IdleConnTimeout:       60 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
	}
	noRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &safeHTTP{
		apiClient: &http.Client{
			Transport:     rt,
			Timeout:       DefaultAPITimeout,
			CheckRedirect: noRedirect,
			Jar:           nil, // 严禁共享任何浏览器 Cookie
		},
		diffClient: &http.Client{
			Transport:     rt,
			Timeout:       DiffAPITimeout,
			CheckRedirect: noRedirect,
			Jar:           nil,
		},
		token:     token,
		userAgent: "Plume-PullRequests/1.0",
	}
}

func (h *safeHTTP) doBytes(
	ctx context.Context,
	method, rawURL string,
	headers map[string]string,
	body any,
	isDiff bool,
) ([]byte, http.Header, int, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, nil, 0, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	client := h.apiClient
	limit := MaxJSONBytes
	timeout := DefaultAPITimeout
	if isDiff {
		client = h.diffClient
		limit = MaxDiffBytes
		timeout = DiffAPITimeout
	}
	reqCtx, cancel := ensureTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, rawURL, bodyReader)
	if err != nil {
		return nil, nil, 0, h.sanitizeErr(err)
	}
	req.Header.Set("User-Agent", h.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, 0, h.sanitizeErr(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, resp.Header, resp.StatusCode, fmt.Errorf("%w (HTTP %d)", ErrRedirectBlocked, resp.StatusCode)
	}

	data, err := readAllLimited(resp.Body, limit)
	if err != nil {
		return nil, resp.Header, resp.StatusCode, h.sanitizeErr(err)
	}

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, resp.Header, resp.StatusCode, fmt.Errorf("%w: HTTP 401（请检查访问令牌是否有效）", ErrUnauthorized)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractAPIErrorMessage(data)
		if msg != "" {
			return nil, resp.Header, resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, h.sanitizeString(msg))
		}
		return nil, resp.Header, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return data, resp.Header, resp.StatusCode, nil
}

func (h *safeHTTP) doJSON(
	ctx context.Context,
	method, rawURL string,
	headers map[string]string,
	body any,
	dst any,
) (http.Header, error) {
	data, hdr, _, err := h.doBytes(ctx, method, rawURL, headers, body, false)
	if err != nil {
		return hdr, err
	}
	if dst == nil || len(bytes.TrimSpace(data)) == 0 {
		return hdr, nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return hdr, fmt.Errorf("解析平台响应失败: %s", h.sanitizeString(err.Error()))
	}
	return hdr, nil
}

func readAllLimited(r io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w (%d bytes)", ErrResponseTooLarge, maxBytes)
	}
	return data, nil
}

func (h *safeHTTP) sanitizeString(s string) string {
	out := redact.Text(s)
	if tok := strings.TrimSpace(h.token); tok != "" && len(tok) >= 4 {
		out = strings.ReplaceAll(out, tok, redact.Placeholder)
	}
	return out
}

func (h *safeHTTP) sanitizeErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrRedirectBlocked) || errors.Is(err, ErrResponseTooLarge) || errors.Is(err, ErrUnauthorized) {
		return err
	}
	return errors.New(h.sanitizeString(err.Error()))
}

func extractAPIErrorMessage(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(data, &obj) == nil {
		for _, k := range []string{"message", "error_description", "error"} {
			if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
				return clipString(strings.TrimSpace(s), 240)
			}
		}
	}
	return clipString(strings.TrimSpace(string(data)), 200)
}

func ensureTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

func clipString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "…"
}

// NormalizeBaseURL 校验并规范化平台实例基础地址（保留实例子路径、去除尾斜杠、仅允许 http/https）。
func NormalizeBaseURL(platform Platform, raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = MetaFor(platform).DefaultBaseURL
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("实例地址无效：%v", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", errors.New("实例地址仅支持 http:// 或 https://")
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", errors.New("实例地址缺少主机名")
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	return strings.TrimRight(u.String(), "/"), nil
}

func parseTimeFlexible(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
