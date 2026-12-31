// http_streamable.go 实现兼容 MCP 2025-03-26 / 2025-06-18 规范的 Streamable HTTP 传输层：
// 支持 Mcp-Session-Id 协商、POST JSON/SSE 往返、独立 GET SSE 断流退避续连（流内私有 Last-Event-ID）、404 会话过期自动重建与优雅会话终止。
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/redact"
)

const (
	// HeaderSessionID 为 MCP Streamable HTTP / 扩展 SSE 会话标识请求与响应头。
	HeaderSessionID = "Mcp-Session-Id"
	// HeaderProtocolVersion 为 MCP Streamable HTTP 协议版本头。
	HeaderProtocolVersion = "MCP-Protocol-Version"
	// HeaderLastEventID 为独立 GET SSE 断流续传请求头（按规范仅用于 GET，绝不用于 POST）。
	HeaderLastEventID = "Last-Event-ID"

	eventStreamMinBackoff = 500 * time.Millisecond
	eventStreamMaxBackoff = 30 * time.Second
)

// HTTPStatusError 携带远程 MCP HTTP 服务返回的非 2xx 状态码与 WWW-Authenticate 头。
type HTTPStatusError struct {
	StatusCode      int
	Body            string
	WWWAuthenticate string
}

// Error 返回可读且已脱敏的 HTTP 错误消息。
func (e *HTTPStatusError) Error() string {
	if e == nil {
		return ""
	}
	if body := strings.TrimSpace(redact.Text(e.Body)); body != "" {
		return fmt.Sprintf("mcp http status %d: %s", e.StatusCode, body)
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

type authRequiredError interface {
	IsAuthRequired() bool
}

func isAuthTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrUnauthorized) {
		return true
	}
	var authErr authRequiredError
	return errors.As(err, &authErr) && authErr.IsAuthRequired()
}

// StreamableHTTPTransport 实现 MCP Streamable HTTP 传输协议：
// 除 POST JSON/SSE 往返外，支持独立 GET SSE 监听与流内私有 Last-Event-ID 断流续连，以及 404 会话过期触发 onClose 交由上层重建。
type StreamableHTTPTransport struct {
	endpoint    string
	headers     map[string]string
	client      *http.Client
	eventClient *http.Client

	mu              sync.RWMutex
	sessionID       string
	protocolVersion string
	lastEventID     string
	onMessage       func(Message)
	onClose         func(error)
	started         bool
	eventStreamOn   bool
	closed          bool
	closeNotified   bool
	closeDone       chan struct{}
	streamCtx       context.Context
	cancelCtx       context.CancelFunc
	wg              sync.WaitGroup
}

// NewStreamableHTTPTransport 创建一条 Streamable HTTP 传输实例（自动拦截跨站重定向）。
func NewStreamableHTTPTransport(opts StreamableHTTPOptions) *StreamableHTTPTransport {
	client := wrapSameOriginClient(opts.HTTPClient)
	// GET SSE 长连接使用无整体 Timeout 的克隆客户端，避免短请求超时周期性杀掉健康推送流。
	eventClient := *client
	eventClient.Timeout = 0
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
		eventClient:     &eventClient,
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
	streamCtx, cancel := context.WithCancel(context.Background())
	t.streamCtx = streamCtx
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

// StartEventStream 在握手完成后按 MCP Streamable HTTP 规范尝试建立独立 GET SSE 监听流以接收服务端主动推送。
// 若服务端不支持 GET SSE（返回非 200 或非 text/event-stream），安静退出而不中断已有 POST 会话。
func (t *StreamableHTTPTransport) StartEventStream() {
	t.mu.Lock()
	if t.closed || !t.started || t.eventStreamOn || t.streamCtx == nil {
		t.mu.Unlock()
		return
	}
	t.eventStreamOn = true
	t.wg.Add(1)
	streamCtx := t.streamCtx
	onMessage := t.onMessage
	t.mu.Unlock()

	go t.runEventStreamLoop(streamCtx, onMessage)
}

func (t *StreamableHTTPTransport) runEventStreamLoop(streamCtx context.Context, onMessage func(Message)) {
	defer t.wg.Done()
	established := false
	backoff := eventStreamMinBackoff

	for streamCtx.Err() == nil {
		connected, retryAfter, stop := t.runEventStreamOnce(streamCtx, onMessage, established)
		if stop || streamCtx.Err() != nil {
			return
		}
		if connected {
			established = true
			backoff = eventStreamMinBackoff
		}
		if !established {
			return
		}
		wait := backoff
		if retryAfter > 0 {
			// 钳制服务端 retry: 下限与上限，防止 retry: 1 等极小值引发高频重连风暴。
			wait = max(eventStreamMinBackoff, min(retryAfter, eventStreamMaxBackoff))
		} else {
			backoff = min(backoff*2, eventStreamMaxBackoff)
		}
		timer := time.NewTimer(wait)
		select {
		case <-streamCtx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (t *StreamableHTTPTransport) runEventStreamOnce(
	streamCtx context.Context, onMessage func(Message), established bool,
) (connected bool, retryAfter time.Duration, stop bool) {
	req, sessionID, err := t.buildEventStreamRequest(streamCtx)
	if err != nil {
		return false, 0, true
	}
	resp, err := t.eventClient.Do(req)
	if err != nil {
		if !established || isAuthTransportError(err) {
			return false, 0, true
		}
		return false, 0, false
	}
	defer func() { _ = resp.Body.Close() }() // 直接关闭 GET SSE 响应体，避免对非 SSE 长流排空阻塞

	if resp.StatusCode == http.StatusNotFound && sessionID != "" {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		statusErr := &HTTPStatusError{
			StatusCode:      resp.StatusCode,
			Body:            string(rawErr),
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
		}
		t.failTransport(statusErr, true)
		return false, 0, true
	}
	if established && isRetryableEventStreamStatus(resp.StatusCode) {
		return false, 0, false
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || !strings.Contains(ct, "text/event-stream") {
		return false, 0, true
	}

	var serverRetry time.Duration
	_ = ParseSSEStream(resp.Body, func(ev SSEEvent) error {
		t.recordEventID(ev.ID)
		if d := parseSSERetryDuration(ev.Retry); d > 0 {
			serverRetry = d
		}
		if strings.TrimSpace(ev.Data) == "" {
			return nil
		}
		// 与旧 SSE 通道一致，忽略服务端发送的非 JSON-RPC 保活/注释载荷，不因保活帧杀掉健康会话。
		_ = dispatchJSONRPCBytes([]byte(ev.Data), onMessage)
		return nil
	})
	// 独立 GET SSE 正常 EOF 或代理空闲断流时不触发 failTransport，由外层循环退避续连并继续复用健康 POST 会话。
	return true, serverRetry, false
}

func isRetryableEventStreamStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func parseSSERetryDuration(raw string) time.Duration {
	ms, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

func (t *StreamableHTTPTransport) buildEventStreamRequest(ctx context.Context) (*http.Request, string, error) {
	t.mu.RLock()
	sessionID := t.sessionID
	protoVer := t.protocolVersion
	lastID := t.lastEventID
	t.mu.RUnlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "text/event-stream")
	if sessionID != "" {
		req.Header.Set(HeaderSessionID, sessionID)
	}
	if protoVer != "" {
		req.Header.Set(HeaderProtocolVersion, protoVer)
	}
	if lastID != "" {
		req.Header.Set(HeaderLastEventID, lastID)
	}
	return req, sessionID, nil
}

func (t *StreamableHTTPTransport) recordEventID(id string) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return
	}
	t.mu.Lock()
	t.lastEventID = trimmed
	t.mu.Unlock()
}

// failTransport 将异常失效（404 会话过期或不可恢复 POST 断连）单次收敛为传输关闭并异步回调 onClose 触发上层重连。
// 通过 closeDone 通道供 Close() 等待回调完成，既避免与 t.wg.Wait 死锁又杜绝 Close 返回后残余回调竞态。
func (t *StreamableHTTPTransport) failTransport(cause error, clearSession bool) {
	t.mu.Lock()
	if clearSession {
		t.sessionID = ""
	}
	if t.closed || t.closeNotified {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.closeNotified = true
	cancel := t.cancelCtx
	onClose := t.onClose
	var done chan struct{}
	if onClose != nil {
		done = make(chan struct{})
		t.closeDone = done
	}
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if onClose != nil {
		go func() {
			defer close(done)
			onClose(cause)
		}()
	}
}

// Send 通过 HTTP POST 发送 JSON-RPC 消息，并同步解析 JSON 响应或 SSE 事件流回调 onMessage。
func (t *StreamableHTTPTransport) Send(ctx context.Context, msg Message) error {
	t.mu.RLock()
	if t.closed {
		t.mu.RUnlock()
		return ErrClosed
	}
	t.wg.Add(1)
	sessionID := t.sessionID
	protoVer := t.protocolVersion
	onMessage := t.onMessage
	streamCtx := t.streamCtx
	t.mu.RUnlock()
	defer t.wg.Done()

	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()
	if streamCtx != nil {
		stop := context.AfterFunc(streamCtx, reqCancel)
		defer stop()
	}

	req, err := t.buildPostRequest(reqCtx, msg, sessionID, protoVer)
	if err != nil {
		return err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		if t.shouldReportTransportErr(ctx, streamCtx) && !isAuthTransportError(err) {
			t.failTransport(err, false)
		}
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // 排空响应尾部以便复用底层连接
		_ = resp.Body.Close()                                       // 释放 HTTP 响应体
	}()

	if sid := strings.TrimSpace(resp.Header.Get(HeaderSessionID)); sid != "" {
		t.mu.Lock()
		t.sessionID = sid
		t.mu.Unlock()
	}
	return t.handleSendResponse(ctx, streamCtx, resp, sessionID, onMessage)
}

func (t *StreamableHTTPTransport) shouldReportTransportErr(ctx, streamCtx context.Context) bool {
	return ctx.Err() == nil && (streamCtx == nil || streamCtx.Err() == nil)
}

func (t *StreamableHTTPTransport) handleSendResponse(
	ctx, streamCtx context.Context,
	resp *http.Response,
	sessionID string,
	onMessage func(Message),
) error {
	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		statusErr := &HTTPStatusError{
			StatusCode:      resp.StatusCode,
			Body:            string(rawErr),
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
		}
		// 按 MCP Streamable HTTP 规范，带既有 Mcp-Session-Id 收到 404 表示服务端已淘汰该会话，立即触发重建。
		if resp.StatusCode == http.StatusNotFound && sessionID != "" {
			t.failTransport(statusErr, true)
		}
		return statusErr
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		delivered := false
		wrapped := func(m Message) {
			delivered = true
			if onMessage != nil {
				onMessage(m)
			}
		}
		err := ParseSSEStream(resp.Body, func(ev SSEEvent) error {
			if strings.TrimSpace(ev.Data) == "" {
				return nil
			}
			return dispatchJSONRPCBytes([]byte(ev.Data), wrapped)
		})
		// 已成功送达响应消息后的尾包 RST/断流不连坐销毁整条健康会话。
		if err != nil && !delivered && t.shouldReportTransportErr(ctx, streamCtx) {
			t.failTransport(err, false)
		}
		return err
	}

	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, MaxRPCFrameBytes))
	if err != nil {
		if t.shouldReportTransportErr(ctx, streamCtx) {
			t.failTransport(err, false)
		}
		return fmt.Errorf("mcp streamable http: read body: %w", err)
	}
	if len(bytes.TrimSpace(rawBody)) == 0 {
		return nil
	}
	return dispatchJSONRPCBytes(rawBody, onMessage)
}

func (t *StreamableHTTPTransport) buildPostRequest(ctx context.Context, msg Message, sessionID, protoVer string) (*http.Request, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("mcp streamable http: marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("mcp streamable http: build request: %w", err)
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
	return req, nil
}

// Close 标记关闭、取消并等待全部在途 SSE/HTTP 请求及异步 onClose 回调退出，再尽力发送 HTTP DELETE 结束会话。
func (t *StreamableHTTPTransport) Close() error {
	t.mu.Lock()
	alreadyClosed := t.closed
	shouldNotify := !t.closeNotified
	t.closed = true
	t.closeNotified = true
	cancel := t.cancelCtx
	sessionID := t.sessionID
	onClose := t.onClose
	closeDone := t.closeDone
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	t.wg.Wait()
	if closeDone != nil {
		<-closeDone
	}
	if alreadyClosed {
		return nil
	}

	if sessionID != "" && t.endpoint != "" {
		delCtx, delCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer delCancel()
		if req, err := http.NewRequestWithContext(delCtx, http.MethodDelete, t.endpoint, nil); err == nil {
			for k, v := range t.headers {
				req.Header.Set(k, v)
			}
			req.Header.Set(HeaderSessionID, sessionID)
			if resp, derr := t.client.Do(req); derr == nil {
				_ = resp.Body.Close() // 关闭 DELETE 会话终止响应体
			}
		}
	}
	if shouldNotify && onClose != nil {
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
			return fmt.Errorf("mcp streamable http: invalid json-rpc batch: %w", err)
		}
		for _, m := range batch {
			onMessage(m)
		}
		return nil
	}
	var msg Message
	if err := json.Unmarshal(trimmed, &msg); err != nil {
		return fmt.Errorf("mcp streamable http: invalid json-rpc message: %w", err)
	}
	onMessage(msg)
	return nil
}
