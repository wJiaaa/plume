// jsonrpc.go 实现双向 JSON-RPC 2.0 协议会话：
// 支持请求/响应配对、单次请求无动静超时及进度重置超时、服务端反调请求分派与断连广播清理。
package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// RequestHandler 处理服务端主动发往客户端的 JSON-RPC 请求（如 elicitation/create）。
type RequestHandler func(ctx context.Context, params json.RawMessage) (any, error)

// NotificationHandler 处理服务端推送的 JSON-RPC 通知（如 tools/list_changed）。
type NotificationHandler func(params json.RawMessage)

// CallOptions 控制单次 JSON-RPC 调用的超时与进度通知行为。
type CallOptions struct {
	Timeout              time.Duration
	ResetTimeoutOnUpdate bool
	OnProgress           func(Progress)
}

type pendingCall struct {
	respCh    chan Message
	resetCh   chan struct{}
	onProg    func(Progress)
	progToken string
}

// Session 管理运行在 Transport 之上的双向 JSON-RPC 2.0 会话状态。
type Session struct {
	tr Transport

	nextID atomic.Int64

	mu             sync.RWMutex
	pending        map[string]*pendingCall
	progressByTok  map[string]*pendingCall
	reqHandlers    map[string]RequestHandler
	notifyHandlers map[string]NotificationHandler
	onReqArrive    func(method string, ctx context.Context) context.Context
	onClose        func(error)
	closed         bool
	closeErr       error
	doneCh         chan struct{}

	sessionCtx    context.Context
	sessionCancel context.CancelFunc
	handlerWG     sync.WaitGroup
}

// NewSession 创建绑定到指定 Transport 的 JSON-RPC 2.0 会话。
func NewSession(tr Transport) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{
		tr:             tr,
		pending:        make(map[string]*pendingCall),
		progressByTok:  make(map[string]*pendingCall),
		reqHandlers:    make(map[string]RequestHandler),
		notifyHandlers: make(map[string]NotificationHandler),
		doneCh:         make(chan struct{}),
		sessionCtx:     ctx,
		sessionCancel:  cancel,
	}
}

// OnRequest 注册服务端反调请求处理器（如 "elicitation/create"）。
func (s *Session) OnRequest(method string, h RequestHandler) {
	s.mu.Lock()
	if h == nil {
		delete(s.reqHandlers, method)
	} else {
		s.reqHandlers[method] = h
	}
	s.mu.Unlock()
}

// OnNotification 注册服务端通知处理器（如 "notifications/tools/list_changed"）。
func (s *Session) OnNotification(method string, h NotificationHandler) {
	s.mu.Lock()
	if h == nil {
		delete(s.notifyHandlers, method)
	} else {
		s.notifyHandlers[method] = h
	}
	s.mu.Unlock()
}

// OnRequestArrive 注册服务端请求到达时的同步上下文准备钩子（在流序读协程内执行，严禁阻塞）。
func (s *Session) OnRequestArrive(fn func(method string, ctx context.Context) context.Context) {
	s.mu.Lock()
	s.onReqArrive = fn
	s.mu.Unlock()
}

// OnClose 注册底层连接关闭回调。
func (s *Session) OnClose(fn func(error)) {
	s.mu.Lock()
	s.onClose = fn
	s.mu.Unlock()
}

// Start 启动底层传输并开始分派收到的 JSON-RPC 消息。
func (s *Session) Start(ctx context.Context) error {
	return s.tr.Start(ctx, s.handleIncoming, s.handleTransportClose)
}

// Notify 向服务端发送无需响应的 JSON-RPC 通知。
func (s *Session) Notify(ctx context.Context, method string, params any) error {
	rawParams, err := marshalOptionalParams(params)
	if err != nil {
		return err
	}
	return s.tr.Send(ctx, Message{JSONRPC: "2.0", Method: method, Params: rawParams})
}

// Call 向服务端发送 JSON-RPC 请求并等待响应，支持进度通知重置无动静超时与取消通知。
func (s *Session) Call(ctx context.Context, method string, params any, opts CallOptions, resultOut any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}

	idNum := s.nextID.Add(1)
	idKey := strconv.FormatInt(idNum, 10)
	idRaw := json.RawMessage(idKey)

	call := &pendingCall{
		respCh:  make(chan Message, 1),
		resetCh: make(chan struct{}, 1),
		onProg:  opts.OnProgress,
	}
	var progTok string
	if opts.OnProgress != nil || opts.ResetTimeoutOnUpdate {
		progTok = "plume-prog-" + idKey
		call.progToken = progTok
		params = injectProgressToken(params, progTok)
	}

	rawParams, err := marshalOptionalParams(params)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	s.pending[idKey] = call
	if progTok != "" {
		s.progressByTok[progTok] = call
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, idKey)
		if progTok != "" {
			delete(s.progressByTok, progTok)
		}
		s.mu.Unlock()
	}()

	reqMsg := Message{
		JSONRPC: "2.0",
		ID:      idRaw,
		Method:  method,
		Params:  rawParams,
	}

	// 派生单次调用上下文，保证 Call 超时、断连或收到响应返回时立即取消在途 Send（如挂起的 SSE POST）。
	callCtx, callCancel := context.WithCancel(ctx)
	defer callCancel()

	// Streamable HTTP 的 POST 可能会阻塞到整条 SSE 响应流结束，故异步发送并监控其错误。
	sendErrCh := make(chan error, 1)
	go func() {
		sendErrCh <- s.tr.Send(callCtx, reqMsg)
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var sendErr error

	for {
		select {
		case resp := <-call.respCh:
			if resp.Error != nil {
				return resp.Error
			}
			if resultOut != nil && len(resp.Result) > 0 {
				if err := json.Unmarshal(resp.Result, resultOut); err != nil {
					return fmt.Errorf("mcp rpc decode %s result: %w", method, err)
				}
			}
			return nil

		case <-s.doneCh:
			return s.closedErr()

		case sendErr = <-sendErrCh:
			if sendErr != nil {
				return sendErr
			}
			sendErrCh = nil

		case <-call.resetCh:
			if opts.ResetTimeoutOnUpdate {
				resetTimer(timer, timeout)
			}

		case <-timer.C:
			s.sendCancelled(idRaw, "request timed out")
			return fmt.Errorf("%w: %s after %v", ErrRequestTimeout, method, timeout)

		case <-ctx.Done():
			s.sendCancelled(idRaw, "cancelled by caller")
			return ctx.Err()
		}
	}
}

func (s *Session) closedErr() error {
	s.mu.RLock()
	cerr := s.closeErr
	s.mu.RUnlock()
	if cerr != nil {
		return fmt.Errorf("%w: %v", ErrClosed, cerr)
	}
	return ErrClosed
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

// Close 优雅关闭底层传输并唤醒全部挂起中的请求，等待反调处理协程退出。
func (s *Session) Close() error {
	s.sessionCancel()
	err := s.tr.Close()
	s.handleTransportClose(nil)
	s.handlerWG.Wait()
	return err
}

func (s *Session) handleIncoming(msg Message) {
	switch {
	case msg.IsResponse():
		idKey := canonicalIDKey(msg.ID)
		s.mu.RLock()
		call := s.pending[idKey]
		s.mu.RUnlock()
		if call != nil {
			select {
			case call.respCh <- msg:
			default:
			}
		}

	case msg.IsNotification():
		if msg.Method == "notifications/progress" {
			s.handleProgressNotification(msg.Params)
			return
		}
		s.mu.RLock()
		if s.closed {
			s.mu.RUnlock()
			return
		}
		h := s.notifyHandlers[msg.Method]
		if h != nil {
			s.handlerWG.Add(1)
		}
		s.mu.RUnlock()
		if h != nil {
			go func() {
				defer s.handlerWG.Done()
				h(msg.Params)
			}()
		}

	case msg.IsRequest():
		s.mu.RLock()
		if s.closed {
			s.mu.RUnlock()
			return
		}
		h, arrive := s.reqHandlers[msg.Method], s.onReqArrive
		s.handlerWG.Add(1)
		s.mu.RUnlock()
		reqCtx := s.sessionCtx
		if arrive != nil {
			reqCtx = arrive(msg.Method, reqCtx)
		}
		go func() {
			defer s.handlerWG.Done()
			s.dispatchServerRequest(reqCtx, msg, h)
		}()
	}
}

func (s *Session) sendRPCError(id json.RawMessage, code int, msg string) {
	_ = s.tr.Send(s.sessionCtx, Message{ // 发送协议错误回执失败时通道已断开，交由 onClose 统一收尾
		JSONRPC: "2.0",
		ID:      id,
		Error:   &RPCError{Code: code, Message: msg},
	})
}

func (s *Session) dispatchServerRequest(reqCtx context.Context, req Message, h RequestHandler) {
	if h == nil {
		s.sendRPCError(req.ID, CodeMethodNotFound, fmt.Sprintf("method not supported: %s", req.Method))
		return
	}
	res, err := h(reqCtx, req.Params)
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			s.sendRPCError(req.ID, rpcErr.Code, rpcErr.Message)
		} else {
			s.sendRPCError(req.ID, CodeInternalError, err.Error())
		}
		return
	}
	raw, merr := json.Marshal(res)
	if merr != nil {
		s.sendRPCError(req.ID, CodeInternalError, merr.Error())
		return
	}
	_ = s.tr.Send(s.sessionCtx, Message{JSONRPC: "2.0", ID: req.ID, Result: raw}) // 回执发送失败由底层断连回调接管
}

func (s *Session) handleProgressNotification(raw json.RawMessage) {
	var p Progress
	if err := json.Unmarshal(raw, &p); err != nil {
		return
	}
	tokKey := fmt.Sprint(p.Token)
	s.mu.RLock()
	call := s.progressByTok[tokKey]
	s.mu.RUnlock()
	if call == nil {
		return
	}
	select {
	case call.resetCh <- struct{}{}:
	default:
	}
	if call.onProg != nil {
		call.onProg(p)
	}
}

func (s *Session) handleTransportClose(err error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.closeErr = err
	s.pending = make(map[string]*pendingCall)
	s.progressByTok = make(map[string]*pendingCall)
	cb := s.onClose
	s.mu.Unlock()

	s.sessionCancel()
	// 仅关闭会话级单一 doneCh 唤醒全部等待方，绝不关闭单个 call.respCh 杜绝并发发送 panic。
	close(s.doneCh)
	if cb != nil {
		cb(err)
	}
}

func (s *Session) sendCancelled(idRaw json.RawMessage, reason string) {
	var idVal any
	_ = json.Unmarshal(idRaw, &idVal) // 最佳努力解码请求 ID，失败时按 nil 跳过
	cctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.Notify(cctx, "notifications/cancelled", map[string]any{"requestId": idVal, "reason": reason}) // 尽力通知服务端取消，不阻断调用方返回
}
