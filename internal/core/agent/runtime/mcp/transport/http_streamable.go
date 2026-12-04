// http_streamable.go 实现兼容 MCP 2025-03-26 / 2025-06-18 规范的 Streamable HTTP 传输层：
// 支持 Mcp-Session-Id 会话头协商、application/json 与 text/event-stream 双模式响应以及优雅会话终止。
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// HeaderSessionID 为 MCP Streamable HTTP / 扩展 SSE 会话标识请求与响应头。
	HeaderSessionID = "Mcp-Session-Id"
	// HeaderProtocolVersion 为 MCP Streamable HTTP 协议版本头。
	HeaderProtocolVersion = "MCP-Protocol-Version"
)

// HTTPStatusError 携带远程 MCP HTTP 服务返回的非 2xx 状态码与 WWW-Authenticate 头。
type HTTPStatusError struct {
	StatusCode      int
	Body            string
	WWWAuthenticate string
}

// Error 返回可读 HTTP 错误消息。
func (e *HTTPStatusError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.Body) != "" {
		return fmt.Sprintf("mcp http status %d: %s", e.StatusCode, strings.TrimSpace(e.Body))
	}
	return fmt.Sprintf("mcp http status %d", e.StatusCode)
}

// Unwrap 使 401/403 状态码自动匹配 ErrUnauthorized 哨兵错误。
func (e *HTTPStatusError) Unwrap() error {
	if e != nil && (e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden) {
		return ErrUnauthorized
	}
	return nil
}

// StreamableHTTPOptions 配置 Streamable HTTP 传输参数。
type StreamableHTTPOptions struct {
	URL             string
	Headers         map[string]string
	HTTPClient      *http.Client
	ProtocolVersion string
}

// StreamableHTTPTransport 实现 MCP Streamable HTTP 传输协议。
type StreamableHTTPTransport struct {
	endpoint string
	headers  map[string]string
	client   *http.Client

	mu              sync.RWMutex
	sessionID       string
	protocolVersion string
	onMessage       func(Message)
	onClose         func(error)
	started         bool
	closed          bool
	cancelCtx       context.CancelFunc
	wg              sync.WaitGroup
}

// NewStreamableHTTPTransport 创建一条 Streamable HTTP 传输实例。
func NewStreamableHTTPTransport(opts StreamableHTTPOptions) *StreamableHTTPTransport {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	hdrs := make(map[string]string, len(opts.Headers))
	for k, v := range opts.Headers {
		hdrs[k] = v
	}
	proto := strings.TrimSpace(opts.ProtocolVersion)
	if proto == "" {
		proto = ProtocolVersionLatest
	}
	return &StreamableHTTPTransport{
		endpoint:        strings.TrimSpace(opts.URL),
		headers:         hdrs,
		client:          client,
		protocolVersion: proto,
	}
}

// Start 激活传输上下文并绑定消息/关闭回调。
func (t *StreamableHTTPTransport) Start(ctx context.Context, onMessage func(Message), onClose func(error)) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return ErrClosed
	}
	if t.endpoint == "" {
		return errors.New("mcp streamable http: empty endpoint url")
	}
	_, cancel := context.WithCancel(context.Background())
	t.cancelCtx = cancel
	t.onMessage = onMessage
	t.onClose = onClose
	t.started = true
	return nil
}

// SessionID 返回服务端当前协商的 Mcp-Session-Id。
func (t *StreamableHTTPTransport) SessionID() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.sessionID
}

// SetProtocolVersion 在 initialize 协商后更新请求携带的 MCP-Protocol-Version 头。
func (t *StreamableHTTPTransport) SetProtocolVersion(ver string) {
	if strings.TrimSpace(ver) == "" {
		return
	}
	t.mu.Lock()
	t.protocolVersion = strings.TrimSpace(ver)
	t.mu.Unlock()
}

// Send 通过 HTTP POST 发送 JSON-RPC 消息，并同步解析 JSON 响应或 SSE 事件流回调 onMessage。
func (t *StreamableHTTPTransport) Send(ctx context.Context, msg Message) error {
	t.mu.RLock()
	if t.closed {
		t.mu.RUnlock()
		return ErrClosed
	}
	sessionID := t.sessionID
	protoVer := t.protocolVersion
	onMessage := t.onMessage
	t.mu.RUnlock()

	if ctx == nil {
		ctx = context.Background()
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("mcp streamable http: marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("mcp streamable http: build request: %w", err)
	}
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		req.Header.Set(HeaderSessionID, sessionID)
	}
	if protoVer != "" {
		req.Header.Set(HeaderProtocolVersion, protoVer)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if sid := strings.TrimSpace(resp.Header.Get(HeaderSessionID)); sid != "" {
		t.mu.Lock()
		t.sessionID = sid
		t.mu.Unlock()
	}

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return &HTTPStatusError{
			StatusCode:      resp.StatusCode,
			Body:            string(rawErr),
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
		}
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		return ParseSSEStream(resp.Body, func(ev SSEEvent) error {
			if strings.TrimSpace(ev.Data) == "" {
				return nil
			}
			return dispatchJSONRPCBytes([]byte(ev.Data), onMessage)
		})
	}

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, MaxRPCFrameBytes))
	if err != nil {
		return fmt.Errorf("mcp streamable http: read body: %w", err)
	}
	if len(bytes.TrimSpace(rawBody)) == 0 {
		return nil
	}
	return dispatchJSONRPCBytes(rawBody, onMessage)
}

// Close 标记关闭并尽力向服务端发送 HTTP DELETE 结束当前 Mcp-Session-Id 会话。
func (t *StreamableHTTPTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	cancel := t.cancelCtx
	sessionID := t.sessionID
	onClose := t.onClose
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	t.wg.Wait()

	if sessionID != "" && t.endpoint != "" {
		delCtx, delCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer delCancel()
		if req, err := http.NewRequestWithContext(delCtx, http.MethodDelete, t.endpoint, nil); err == nil {
			for k, v := range t.headers {
				req.Header.Set(k, v)
			}
			req.Header.Set(HeaderSessionID, sessionID)
			if resp, derr := t.client.Do(req); derr == nil {
				_ = resp.Body.Close()
			}
		}
	}
	if onClose != nil {
		onClose(nil)
	}
	return nil
}

func dispatchJSONRPCBytes(raw []byte, onMessage func(Message)) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || onMessage == nil {
		return nil
	}
	if trimmed[0] == '[' {
		var batch []Message
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return fmt.Errorf("mcp json-rpc batch decode: %w", err)
		}
		for _, m := range batch {
			onMessage(m)
		}
		return nil
	}
	var single Message
	if err := json.Unmarshal(trimmed, &single); err != nil {
		return fmt.Errorf("mcp json-rpc decode: %w", err)
	}
	onMessage(single)
	return nil
}
