// jsonrpc.go 实现双向 JSON-RPC 2.0 协议会话：
// 支持请求/响应配对、单次请求无动静超时及进度重置超时、服务端反调请求分派与断连广播清理。
package transport

import (
	"context"
	"encoding/json"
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

// CallOptions 控制单次 JSON-RPC 调用的超时、进度通知与悬空调用追踪行为。
type CallOptions struct {
	Timeout              time.Duration
	ResetTimeoutOnUpdate bool
	OnProgress           func(Progress)
	// OnAbandoned 在调用因 ctx 取消或请求超时提前返回、且服务端尚未回送终结响应时触发；
	// 返回的清理回调（可为 nil）会在服务端迟到响应到达或底层会话关闭时至多调用一次。
	OnAbandoned func() func()
}

type pendingCall struct {
	respCh     chan Message
	resetCh    chan struct{}
	onProg     func(Progress)
	progToken  string
	responded  bool
	abandoned  bool
	onResolved func()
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
	if err := ctx.Err(); err != nil {
		return err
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

	keepPending := false
	defer func() {
		s.mu.Lock()
		if !keepPending {
			delete(s.pending, idKey)
		}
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
			keepPending = s.markCallAbandoned(call, progTok, opts.OnAbandoned)
			s.sendCancelled(idRaw, "request timed out")
			return fmt.Errorf("%w: %s after %v", ErrRequestTimeout, method, timeout)

		case <-ctx.Done():
			keepPending = s.markCallAbandoned(call, progTok, opts.OnAbandoned)
			s.sendCancelled(idRaw, "cancelled by caller")
			return ctx.Err()
		}
	}
}

func (s *Session) markCallAbandoned(call *pendingCall, progTok string, onAbandoned func() func()) bool {
	s.mu.Lock()
	if s.closed || call.responded {
		s.mu.Unlock()
		return false
	}
	call.abandoned = true
	if progTok != "" {
		delete(s.progressByTok, progTok)
	}
	s.mu.Unlock()

	if onAbandoned != nil {
		if onResolved := onAbandoned(); onResolved != nil {
			callNow := false
			s.mu.Lock()
			if s.closed || call.responded {
				callNow = true
			} else {
				call.onResolved = onResolved
			}
			s.mu.Unlock()
			if callNow {
				onResolved()
			}
		}
	}
	return true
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
		var resolvedCb func()
		var deliver *pendingCall
		s.mu.Lock()
		call := s.pending[idKey]
		if call != nil {
			call.responded = true
			if call.abandoned {
				delete(s.pending, idKey)
				if call.progToken != "" {
					delete(s.progressByTok, call.progToken)
				}
				resolvedCb = call.onResolved
				call.onResolved = nil
			} else {
				deliver = call
			}
		}
		s.mu.Unlock()
		if resolvedCb != nil {
			resolvedCb()
		}
		if deliver != nil {
			select {
			case deliver.respCh <- msg:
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

func (s *Session) handleTransportClose(err error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.closeErr = err
	var resolvedCbs []func()
	for _, call := range s.pending {
		if call.abandoned && call.onResolved != nil {
			resolvedCbs = append(resolvedCbs, call.onResolved)
			call.onResolved = nil
		}
	}
	s.pending = make(map[string]*pendingCall)
	s.progressByTok = make(map[string]*pendingCall)
	cb := s.onClose
	s.mu.Unlock()

	for _, fn := range resolvedCbs {
		fn()
	}
	s.sessionCancel()
	// 仅关闭会话级单一 doneCh 唤醒全部等待方，绝不关闭单个 call.respCh 杜绝并发发送 panic。
	close(s.doneCh)
	if cb != nil {
		cb(err)
	}
}
