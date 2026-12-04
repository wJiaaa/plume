// http_sse.go 实现兼容 MCP 2024-11-05 规范的 Legacy SSE 传输层：
// 通过 GET 建立长连接事件流接收 endpoint 与 message 事件，经 POST 发送 JSON-RPC 消息并兼容 Mcp-Session-Id。
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// SSEOptions 配置 Legacy SSE 传输参数。
type SSEOptions struct {
	URL        string
	Headers    map[string]string
	HTTPClient *http.Client
}

// SSETransport 实现 MCP Legacy HTTP+SSE 传输。
type SSETransport struct {
	sseURL  string
	headers map[string]string
	client  *http.Client

	mu            sync.RWMutex
	postEndpoint  string
	sessionID     string
	closed        bool
	starting      bool
	readerStarted bool
	cancel        context.CancelFunc
	doneCh        chan struct{}
}

// NewSSETransport 创建一条未启动的 SSE 传输实例（自动拦截跨站重定向）。
func NewSSETransport(opts SSEOptions) *SSETransport {
	client := wrapSameOriginClient(opts.HTTPClient)
	hdrs := make(map[string]string, len(opts.Headers))
	for k, v := range opts.Headers {
		hdrs[k] = v
	}
	return &SSETransport{
		sseURL:  strings.TrimSpace(opts.URL),
		headers: hdrs,
		client:  client,
		doneCh:  make(chan struct{}),
	}
}

// Start 建立 GET text/event-stream 连接并等待服务端发送首个 endpoint 事件地址。
func (t *SSETransport) Start(ctx context.Context, onMessage func(Message), onClose func(error)) error {
	t.mu.Lock()
	if t.starting || t.readerStarted {
		t.mu.Unlock()
		return errors.New("mcp sse: already started")
	}
	if t.closed {
		t.mu.Unlock()
		return ErrClosed
	}
	if t.sseURL == "" {
		t.mu.Unlock()
		return errors.New("mcp sse: empty url")
	}
	baseParsed, err := url.Parse(t.sseURL)
	if err != nil {
		t.mu.Unlock()
		return fmt.Errorf("mcp sse: invalid url: %w", err)
	}
	streamCtx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	t.starting = true
	t.mu.Unlock()

	failBeforeReader := func() {
		cancel()
		t.mu.Lock()
		t.starting = false
		t.closed = true
		t.mu.Unlock()
	}

	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, t.sseURL, nil)
	if err != nil {
		failBeforeReader()
		return fmt.Errorf("mcp sse: build request: %w", err)
	}
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Accept", "text/event-stream")

	// 若调用方传入的 ctx 在建立连接阶段取消，则同步中止本次握手。
	stopHandshake := make(chan struct{})
	var stopOnce sync.Once
	closeStop := func() { stopOnce.Do(func() { close(stopHandshake) }) }
	defer closeStop()
	go func() {
		select {
		case <-ctx.Done():
			cancel()
		case <-stopHandshake:
		}
	}()

	resp, err := t.client.Do(req)
	if err != nil {
		closeStop()
		failBeforeReader()
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		_ = resp.Body.Close() // 握手返回非 2xx，关闭响应体释放连接
		closeStop()
		failBeforeReader()
		return &HTTPStatusError{
			StatusCode:      resp.StatusCode,
			Body:            string(rawErr),
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
		}
	}

	// 仅在确认尚未被并发关闭且真正即将拉起读协程时，才置 readerStarted=true，确保 Close 永不死锁。
	t.mu.Lock()
	if t.closed {
		t.starting = false
		t.mu.Unlock()
		_ = resp.Body.Close() // 握手期间已被并发关闭，释放响应体
		closeStop()
		cancel()
		return ErrClosed
	}
	if sid := strings.TrimSpace(resp.Header.Get(HeaderSessionID)); sid != "" {
		t.sessionID = sid
	}
	t.readerStarted = true
	t.starting = false
	t.mu.Unlock()

	endpointReady := make(chan error, 1)
	var readyOnce sync.Once
	signalReady := func(rerr error) {
		readyOnce.Do(func() {
			endpointReady <- rerr
		})
	}

	go func() {
		defer func() {
			_ = resp.Body.Close() // SSE 读循环退出时关闭流释放连接
			t.mu.Lock()
			wasClosed := t.closed
			t.closed = true
			t.mu.Unlock()
			close(t.doneCh)
			if onClose != nil {
				if wasClosed {
					onClose(nil)
				} else {
					onClose(io.EOF)
				}
			}
		}()

		perr := ParseSSEStream(resp.Body, func(ev SSEEvent) error {
			switch ev.Event {
			case "endpoint":
				resolved, rerr := resolveEndpointURL(baseParsed, strings.TrimSpace(ev.Data))
				if rerr != nil {
					signalReady(rerr)
					return rerr
				}
				t.mu.Lock()
				t.postEndpoint = resolved
				t.mu.Unlock()
				signalReady(nil)
			case "", "message":
				if strings.TrimSpace(ev.Data) != "" {
					_ = dispatchJSONRPCBytes([]byte(ev.Data), onMessage) // 忽略非合法 JSON-RPC 的保活/噪声事件帧
				}
			}
			return nil
		})
		if perr != nil {
			signalReady(perr)
		} else {
			signalReady(errors.New("mcp sse: stream ended before endpoint event"))
		}
	}()

	select {
	case rerr := <-endpointReady:
		closeStop()
		if rerr != nil {
			_ = t.Close() // 握手阶段失败，关闭已启动的 SSE 读协程
			return rerr
		}
		return nil
	case <-ctx.Done():
		closeStop()
		_ = t.Close() // 调用方取消握手，中止 SSE 读协程
		return ctx.Err()
	}
}

// Send 向服务端通过 endpoint 事件下发的 POST 地址发送 JSON-RPC 消息。
func (t *SSETransport) Send(ctx context.Context, msg Message) error {
	t.mu.RLock()
	if t.closed {
		t.mu.RUnlock()
		return ErrClosed
	}
	endpoint := t.postEndpoint
	sessionID := t.sessionID
	t.mu.RUnlock()

	if endpoint == "" {
		return errors.New("mcp sse: post endpoint not ready")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("mcp sse: marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("mcp sse: build post: %w", err)
	}
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	if sessionID != "" {
		req.Header.Set(HeaderSessionID, sessionID)
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // 排空 POST 响应以复用底层 HTTP 连接
		_ = resp.Body.Close()                                       // 释放 POST 响应体
	}()
	if sid := strings.TrimSpace(resp.Header.Get(HeaderSessionID)); sid != "" {
		t.mu.Lock()
		t.sessionID = sid
		t.mu.Unlock()
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return &HTTPStatusError{
			StatusCode:      resp.StatusCode,
			Body:            string(rawErr),
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
		}
	}
	return nil
}

// Close 中止 SSE 事件流并等待已启动的读取协程退出；若握手提前失败未启动读协程则立即返回。
func (t *SSETransport) Close() error {
	t.mu.Lock()
	if t.closed {
		readerStarted := t.readerStarted
		doneCh := t.doneCh
		t.mu.Unlock()
		if readerStarted {
			<-doneCh
		}
		return nil
	}
	t.closed = true
	readerStarted := t.readerStarted
	cancel := t.cancel
	doneCh := t.doneCh
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if readerStarted {
		<-doneCh
	}
	return nil
}

// SessionID 返回当前 SSE 传输协商的 Mcp-Session-Id。
func (t *SSETransport) SessionID() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.sessionID
}

func resolveEndpointURL(base *url.URL, rawEndpoint string) (string, error) {
	if rawEndpoint == "" {
		return "", errors.New("mcp sse: empty endpoint")
	}
	ref, err := url.Parse(rawEndpoint)
	if err != nil {
		return "", fmt.Errorf("mcp sse: invalid endpoint %q: %w", rawEndpoint, err)
	}
	resolved := base.ResolveReference(ref)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return "", fmt.Errorf("mcp sse: unsupported endpoint scheme %q", resolved.Scheme)
	}
	if !sameOrigin(resolved, base) {
		return "", fmt.Errorf("mcp sse: endpoint origin mismatch %q", resolved.String())
	}
	return resolved.String(), nil
}
