// sse.go 提供统一 SSE HTTP 响应校验、字节级空闲断流超时事件读取器与共享流式 HTTP 客户端配置。
package llm

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/netproxy"

	"plume/internal/infra/locales"
	"plume/internal/infra/netguard"
)

const (
	// DefaultMaxTokens 是模型请求未显式指定输出上限时的默认 max_tokens。
	DefaultMaxTokens     = 16384
	maxSSEEventBytes     = 16 << 20 // 单个 SSE 事件累计载荷上限 16 MiB
	maxWireImageBytes    = 20 << 20 // 发送给模型的本地图片单文件上限 20 MiB
	maxSSEErrorBodyBytes = 8192     // SSE 异常 HTTP 响应体诊断读取上限 8 KiB
	maxSSEBodySnippet    = 512      // 非 SSE 200 响应写入 Failure.Detail 的可读正文摘要上限
)

// DefaultStreamHTTPClient 设置连接、TLS 与首字节响应头超时（不设总 Client.Timeout，避免打断正常长流式回复），
// 通过 mygo/netproxy 对齐系统代理（回环直连 → 环境变量优先 → 系统全局代理与 PAC），
// 并默认拦截跨源重定向防止 x-api-key、Authorization 与 307/308 正文泄露至第三方源。
var DefaultStreamHTTPClient = &http.Client{
	CheckRedirect: RejectCrossOriginRedirect,
	Transport: &http.Transport{
		Proxy:                 netproxy.Proxy,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

// RejectCrossOriginRedirect 拦截跨协议、跨主机或跨端口的 HTTP 重定向，防止凭据请求头与 307/308 正文泄露至第三方源。
func RejectCrossOriginRedirect(req *http.Request, via []*http.Request) error {
	return netguard.RejectCrossOriginRedirect(req, via)
}

// WrapProviderHTTPClient 为未显式设置 CheckRedirect 的客户端挂载同源重定向守卫；
// base 为 nil 时复用共享传输配置，避免新建连接池。
func WrapProviderHTTPClient(base *http.Client, timeout time.Duration) *http.Client {
	if base == nil {
		if timeout <= 0 {
			return DefaultStreamHTTPClient
		}
		cloned := *DefaultStreamHTTPClient
		cloned.Timeout = timeout
		return &cloned
	}
	if base.CheckRedirect != nil && (timeout <= 0 || base.Timeout == timeout) {
		return base
	}
	cloned := *base
	if cloned.CheckRedirect == nil {
		cloned.CheckRedirect = RejectCrossOriginRedirect
	}
	if timeout > 0 && cloned.Timeout == 0 {
		cloned.Timeout = timeout
	}
	return &cloned
}

// errStreamIdleTimeout 为内部哨兵，用于标识底层字节流在 idleTimeout 内无任何新字节到达。
var errStreamIdleTimeout = errors.New("stream idle timeout")

// IsStreamIdleTimeout 判断 err 是否由 ReadEventsWithTimeout/ReadEventsWithIdleControl 的字节空闲看门狗触发。
func IsStreamIdleTimeout(err error) bool {
	var f Failure
	return errors.As(err, &f) && f.Kind == FailureNetwork && f.Detail == errStreamIdleTimeout.Error()
}

type idleTimeoutReader struct {
	body         io.ReadCloser
	idleTimeout  atomic.Int64 // 当前字节空闲超时上限（纳秒），允许流式回调动态收紧（如 finish_reason 后宽限期）。
	start        time.Time
	lastActivity atomic.Int64 // 相对 start 的单调时钟偏移纳秒数，免疫 NTP 墙钟跳变。
	eofReached   atomic.Bool
	timedOut     atomic.Bool
	closeOnce    sync.Once
	stopCh       chan struct{}
	wakeCh       chan struct{}
	doneCh       chan struct{}
}

func newIdleTimeoutReader(body io.ReadCloser, idleTimeout time.Duration) *idleTimeoutReader {
	r := &idleTimeoutReader{
		body:   body,
		start:  time.Now(),
		stopCh: make(chan struct{}),
		wakeCh: make(chan struct{}, 1),
		doneCh: make(chan struct{}),
	}
	r.idleTimeout.Store(int64(idleTimeout))
	go r.watch()
	return r
}

func (r *idleTimeoutReader) setIdleTimeout(d time.Duration) {
	if d <= 0 {
		return
	}
	r.lastActivity.Store(int64(time.Since(r.start)))
	r.idleTimeout.Store(int64(d))
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

func (r *idleTimeoutReader) watch() {
	defer close(r.doneCh)
	timer := time.NewTimer(time.Duration(r.idleTimeout.Load()))
	defer timer.Stop()
	checkOrReset := func(needDrain bool) bool {
		if r.eofReached.Load() {
			return false
		}
		limit := time.Duration(r.idleTimeout.Load())
		elapsed := time.Since(r.start) - time.Duration(r.lastActivity.Load())
		if elapsed >= limit {
			r.timedOut.Store(true)
			r.closeBodyOnce()
			return false
		}
		if needDrain && !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(limit - elapsed)
		return true
	}
	for {
		select {
		case <-r.stopCh:
			return
		case <-r.wakeCh:
			if !checkOrReset(true) {
				return
			}
		case <-timer.C:
			if !checkOrReset(false) {
				return
			}
		}
	}
}

// Read 实现 io.Reader，在每次读出字节时刷新最后活跃时间戳并在超时前持续透传流数据。
func (r *idleTimeoutReader) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	if n > 0 {
		r.lastActivity.Store(int64(time.Since(r.start)))
	}
	if errors.Is(err, io.EOF) {
		r.eofReached.Store(true)
	}
	return n, err
}

func (r *idleTimeoutReader) closeBodyOnce() {
	r.closeOnce.Do(func() {
		_ = r.body.Close()
	})
}

func (r *idleTimeoutReader) stop() {
	close(r.stopCh)
	<-r.doneCh
}

// ValidateSSEHTTPResponse 校验上游 SSE HTTP 响应的状态码与 Content-Type 契约。
// 非 200 响应按限长 8192 字节读取响应体并交由 ClassifyHTTPFailure 归类；
// HTTP 200 但缺失或非 text/event-stream 媒体类型时，读取限长响应体摘要并返回 FailureUpstream。
func ValidateSSEHTTPResponse(resp *http.Response) error {
	if resp.StatusCode != http.StatusOK {
		return ClassifyHTTPFailure(resp.StatusCode, resp.Status, resp.Header, readSSEErrorBody(resp.Body))
	}
	ct := strings.TrimSpace(resp.Header.Get("content-type"))
	mediaType, _, parseErr := mime.ParseMediaType(ct)
	if ct == "" || parseErr != nil || !strings.EqualFold(mediaType, "text/event-stream") {
		label := ct
		if label == "" {
			label = "<empty>"
		}
		detail := fmt.Sprintf("unexpected SSE content-type: %s", label)
		if snippet := TruncateRuneString(strings.TrimSpace(readSSEErrorBody(resp.Body)), maxSSEBodySnippet); snippet != "" {
			detail = fmt.Sprintf("%s; body: %s", detail, snippet)
		}
		return Failure{
			Kind:       FailureUpstream,
			Summary:    locales.LlmServiceError(),
			Detail:     detail,
			StatusCode: resp.StatusCode,
		}
	}
	return nil
}

func readSSEErrorBody(body io.ReadCloser) string {
	if body == nil {
		return ""
	}
	// 错误诊断正文为尽力读取，读取失败时退化为空串以免遮蔽原始 HTTP 状态码或 Content-Type 异常。
	raw, _ := io.ReadAll(io.LimitReader(body, maxSSEErrorBodyBytes))
	return string(raw)
}

// JoinURL 拼接服务端点路径并避开 `/v1/v1` 重复前缀。
func JoinURL(base, path string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1") && strings.HasPrefix(path, "/v1/") {
		return base + path[len("/v1"):]
	}
	return base + path
}

var (
	sseColonBytes = []byte{':'}
	sseSpaceBytes = []byte{' '}
	sseFieldEvent = []byte("event")
	sseFieldData  = []byte("data")
)

// ReadEventsWithTimeout 按字节级空闲超时流式读取 SSE 事件并逐条回调 handle。
func ReadEventsWithTimeout(ctx context.Context, body io.ReadCloser, idleTimeout time.Duration, handle func(event string, data []byte) error) error {
	return ReadEventsWithIdleControl(ctx, body, idleTimeout, func(event string, data []byte, _ func(time.Duration)) error {
		return handle(event, data)
	})
}

// ReadEventsWithIdleControl 按字节级空闲超时读取 SSE 事件，允许回调通过 setIdleTimeout 动态收紧剩余等待宽限期。
func ReadEventsWithIdleControl(
	ctx context.Context,
	body io.ReadCloser,
	idleTimeout time.Duration,
	handle func(event string, data []byte, setIdleTimeout func(time.Duration)) error,
) error {
	if idleTimeout <= 0 {
		idleTimeout = DefaultStreamIdleTimeout
	}
	reader := newIdleTimeoutReader(body, idleTimeout)
	defer reader.stop()

	scanner := bufio.NewScanner(reader)
	// 一个事件可能很长（一段大的工具参数），默认 64KB 的行上限不够。
	scanner.Buffer(make([]byte, 64*1024), maxSSEEventBytes)
	event := ""
	var data bytes.Buffer
	dispatch := func() error {
		defer func() {
			event = ""
			data.Reset()
		}()
		if data.Len() == 0 {
			return nil
		}
		return handle(event, data.Bytes(), reader.setIdleTimeout)
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			if err := dispatch(); err != nil {
				return err
			}
			continue
		}
		field, value, _ := bytes.Cut(line, sseColonBytes)
		value = bytes.TrimPrefix(value, sseSpaceBytes)
		switch {
		case bytes.Equal(field, sseFieldEvent):
			event = string(value)
		case bytes.Equal(field, sseFieldData):
			if data.Len()+len(value)+1 > maxSSEEventBytes {
				return Failure{
					Kind:    FailureUpstream,
					Summary: locales.LlmBadStreamEvent(event),
					Detail:  "SSE event exceeds 16 MiB limit",
				}
			}
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.Write(value)
		}
	}
	if reader.timedOut.Load() && !reader.eofReached.Load() && ctx.Err() == nil {
		return Failure{
			Kind:    FailureNetwork,
			Summary: locales.LlmConnectFailed(),
			Detail:  errStreamIdleTimeout.Error(),
		}
	}
	if err := scanner.Err(); err != nil {
		return ClassifyTransportError(locales.Wrap(locales.LlmReadStreamDisconnected(err.Error()), err))
	}
	return dispatch()
}
