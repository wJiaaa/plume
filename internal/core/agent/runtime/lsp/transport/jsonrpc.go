// Package transport 实现 LSP JSON-RPC 2.0 Content-Length 帧传输层与跨平台进程组隔离强杀（纯 Go 零 cgo）。
//
// jsonrpc.go 提供支持任意分包/粘包与超大帧防护的 Content-Length 编解码及并发安全双向会话连接。
package transport

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	maxRPCMessageBytes = 32 * 1024 * 1024
	maxRPCHeaderLines  = 64
)

// ErrClosed 表示 JSON-RPC 写端已经关闭。
var ErrClosed = errors.New("lsp transport closed")

// RPCError 表示语言服务器返回的 JSON-RPC 2.0 标准错误对象。
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("lsp rpc error (%d): %s", e.Code, e.Message)
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type rpcResponse struct {
	result json.RawMessage
	err    error
}

// ReadMessage 从缓冲流中读取一条完整的 LSP Content-Length 帧载荷（完整兼容分包、粘包与超大帧防护）。
func ReadMessage(r *bufio.Reader) ([]byte, error) {
	contentLength := -1
	sawHeader := false
	for i := 0; i < maxRPCHeaderLines; i++ {
		line, err := r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && !sawHeader && len(line) == 0 {
				return nil, io.EOF
			}
			if errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, fmt.Errorf("read lsp header: %w", err)
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			if !sawHeader {
				continue
			}
			break
		}
		sawHeader = true
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			return nil, fmt.Errorf("malformed lsp header line %q", trimmed)
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		val := strings.TrimSpace(trimmed[colon+1:])
		if key == "content-length" {
			n, convErr := strconv.Atoi(val)
			if convErr != nil || n < 0 {
				return nil, fmt.Errorf("invalid Content-Length %q", val)
			}
			contentLength = n
		}
	}
	if !sawHeader {
		return nil, io.EOF
	}
	if contentLength < 0 {
		return nil, errors.New("missing Content-Length header")
	}
	if contentLength > maxRPCMessageBytes {
		return nil, fmt.Errorf("lsp frame size %d exceeds max %d", contentLength, maxRPCMessageBytes)
	}
	payload := make([]byte, contentLength)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, fmt.Errorf("read lsp body (%d bytes): %w", contentLength, err)
	}
	return payload, nil
}

// WriteMessage 将单个 JSON 载荷封装为标准 Content-Length 帧写入目标输出流。
func WriteMessage(w io.Writer, payload []byte) error {
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))
	if _, err := io.WriteString(w, header); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

// NotifyHandler 处理语言服务器推送的单向通知。
type NotifyHandler func(method string, params json.RawMessage)

// RequestHandler 处理语言服务器发起的双向请求并返回响应或错误。
type RequestHandler func(method string, params json.RawMessage) (any, *RPCError)

// Conn 维护单条双向 JSON-RPC 2.0 管道会话，线程安全。
type Conn struct {
	reader *bufio.Reader
	writer io.Writer
	closer io.Closer

	onNotify  NotifyHandler
	onRequest RequestHandler

	nextID atomic.Int64

	writeMu sync.Mutex
	closed  bool

	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	readErr   error

	reqWG  sync.WaitGroup
	doneCh chan struct{}
}

// NewConn 启动独立读循环并返回一个双向 JSON-RPC 2.0 连接。
func NewConn(r io.Reader, w io.WriteCloser, onNotify NotifyHandler, onRequest RequestHandler) *Conn {
	c := &Conn{
		reader:    bufio.NewReaderSize(r, 64*1024),
		writer:    w,
		closer:    w,
		onNotify:  onNotify,
		onRequest: onRequest,
		pending:   make(map[int64]chan rpcResponse),
		doneCh:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Call 发送 JSON-RPC 2.0 请求并等待响应或 ctx 取消（取消时尽力发送 $/cancelRequest）。
func (c *Conn) Call(ctx context.Context, method string, params any, out any) error {
	id := c.nextID.Add(1)
	rawParams, err := marshalOptional(params)
	if err != nil {
		return fmt.Errorf("marshal params for %s: %w", method, err)
	}
	msg := rpcEnvelope{
		JSONRPC: "2.0",
		ID:      json.RawMessage(strconv.FormatInt(id, 10)),
		Method:  method,
		Params:  rawParams,
	}
	ch := make(chan rpcResponse, 1)
	c.pendingMu.Lock()
	if c.readErr != nil {
		rerr := c.readErr
		c.pendingMu.Unlock()
		return rerr
	}
	c.pending[id] = ch
	c.pendingMu.Unlock()

	if err := c.send(msg); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return fmt.Errorf("send %s: %w", method, err)
	}

	select {
	case resp := <-ch:
		if resp.err != nil {
			return resp.err
		}
		if out != nil && len(resp.result) > 0 && string(resp.result) != "null" {
			if err := json.Unmarshal(resp.result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		// 尽力通知对端取消在途请求；管道若已关闭无需覆写 ctx.Err()。
		_ = c.Notify("$/cancelRequest", map[string]any{"id": id})
		return ctx.Err()
	}
}

// Notify 发送不期待响应的 JSON-RPC 2.0 单向通知。
func (c *Conn) Notify(method string, params any) error {
	rawParams, err := marshalOptional(params)
	if err != nil {
		return fmt.Errorf("marshal notify %s: %w", method, err)
	}
	return c.send(rpcEnvelope{JSONRPC: "2.0", Method: method, Params: rawParams})
}

func (c *Conn) send(env rpcEnvelope) error {
	payload, err := json.Marshal(env)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed {
		return ErrClosed
	}
	return WriteMessage(c.writer, payload)
}

// CloseWriter 标记写端已关闭并关闭底层输出管道。
func (c *Conn) CloseWriter() error {
	c.writeMu.Lock()
	if c.closed {
		c.writeMu.Unlock()
		return nil
	}
	c.closed = true
	closer := c.closer
	c.writeMu.Unlock()
	if closer != nil {
		return closer.Close()
	}
	return nil
}

// Done 在读循环彻底退出后关闭。
func (c *Conn) Done() <-chan struct{} { return c.doneCh }

func (c *Conn) readLoop() {
	defer func() {
		c.reqWG.Wait()
		close(c.doneCh)
	}()
	var finalErr error
	for {
		payload, err := ReadMessage(c.reader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				finalErr = io.EOF
			} else {
				finalErr = err
			}
			break
		}
		var env rpcEnvelope
		if json.Unmarshal(payload, &env) != nil {
			continue
		}
		hasID := len(env.ID) > 0 && string(env.ID) != "null"
		switch {
		case env.Method != "" && hasID:
			// 在受控子协程回复服务端反向请求，彻底避免读写双管道同步反压死锁。
			c.reqWG.Add(1)
			go func(e rpcEnvelope) {
				defer c.reqWG.Done()
				c.handleServerRequest(e)
			}(env)
		case env.Method != "":
			if c.onNotify != nil {
				c.onNotify(env.Method, env.Params)
			}
		case hasID:
			c.deliverResponse(env)
		}
	}
	if finalErr == nil {
		finalErr = io.EOF
	}
	c.failAllPending(finalErr)
}

func (c *Conn) handleServerRequest(env rpcEnvelope) {
	var res any
	var rpcErr *RPCError
	if c.onRequest != nil {
		res, rpcErr = c.onRequest(env.Method, env.Params)
	}
	reply := rpcEnvelope{JSONRPC: "2.0", ID: env.ID, Error: rpcErr}
	if rpcErr == nil {
		if res == nil {
			reply.Result = json.RawMessage("null")
		} else if raw, err := json.Marshal(res); err == nil {
			reply.Result = raw
		} else {
			reply.Error = &RPCError{Code: -32603, Message: err.Error()}
		}
	}
	// 回复服务端反向请求若写管道已关闭属于停机竞态，忽略写错避免阻塞读循环收敛。
	_ = c.send(reply)
}

func (c *Conn) deliverResponse(env rpcEnvelope) {
	id, ok := parseIntID(env.ID)
	if !ok {
		return
	}
	c.pendingMu.Lock()
	ch, exists := c.pending[id]
	if exists {
		delete(c.pending, id)
	}
	c.pendingMu.Unlock()
	if !exists {
		return
	}
	var resp rpcResponse
	if env.Error != nil {
		resp.err = env.Error
	} else {
		resp.result = env.Result
	}
	ch <- resp
}

func (c *Conn) failAllPending(err error) {
	c.pendingMu.Lock()
	c.readErr = err
	pending := c.pending
	c.pending = make(map[int64]chan rpcResponse)
	c.pendingMu.Unlock()
	for _, ch := range pending {
		ch <- rpcResponse{err: err}
	}
}

func parseIntID(raw json.RawMessage) (int64, bool) {
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if parsed, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return parsed, true
		}
	}
	return 0, false
}

func marshalOptional(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}
