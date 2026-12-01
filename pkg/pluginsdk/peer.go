package pluginsdk

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	maxWriterFrames         = 64
	maxWriterBytes          = 1024 * 1024 // 1 MiB
	reservedControlFrames   = 16
	reservedControlBytes    = 256 * 1024 // 256 KiB
	maxNormalWriterFrames   = maxWriterFrames - reservedControlFrames
	maxNormalWriterBytes    = maxWriterBytes - reservedControlBytes
	maxOutboundInflight     = 16
	tombstoneCapacity       = 128
	defaultCapabilityBudget = 5000
)

type callScopeKey struct{}

type callScope struct {
	parentID        string
	allowCapability bool
	allowPublish    bool
	active          atomic.Bool
}

func withCallScope(ctx context.Context, scope *callScope) context.Context {
	return context.WithValue(ctx, callScopeKey{}, scope)
}

func scopeFromContext(ctx context.Context) *callScope {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(callScopeKey{}).(*callScope)
	return s
}

type tombstoneRing struct {
	order [tombstoneCapacity]string
	set   map[string]struct{}
	next  int
}

func newTombstoneRing() *tombstoneRing {
	return &tombstoneRing{set: make(map[string]struct{}, tombstoneCapacity)}
}

func (r *tombstoneRing) add(id string) {
	if _, exists := r.set[id]; exists {
		return
	}
	if old := r.order[r.next]; old != "" {
		delete(r.set, old)
	}
	r.order[r.next] = id
	r.set[id] = struct{}{}
	r.next = (r.next + 1) % tombstoneCapacity
}

func (r *tombstoneRing) has(id string) bool {
	_, ok := r.set[id]
	return ok
}

type queuedFrame struct {
	data    []byte // 已编码的完整单行 JSON + LF
	control bool
	flushed chan struct{}
}

// boundedWriter 是唯一串行写协程，维护严格单一 FIFO（<=64 帧且 <=1 MiB）。
// 控制帧享有独立的预留容量预算（16 帧 / 256 KiB），但绝不重排已入队帧的落线顺序。
type boundedWriter struct {
	out io.Writer

	mu           sync.Mutex
	cond         *sync.Cond
	queue        []queuedFrame
	totalBytes   int
	normalFrames int
	normalBytes  int
	closed       bool
	writeErr     error
	done         chan struct{}
	onWriteError func(error)
}

func newBoundedWriter(out io.Writer, onWriteError func(error)) *boundedWriter {
	w := &boundedWriter{
		out:          out,
		done:         make(chan struct{}),
		onWriteError: onWriteError,
	}
	w.cond = sync.NewCond(&w.mu)
	go w.loop()
	return w
}

func (w *boundedWriter) enqueue(env pluginapi.Envelope, control bool, flushCh chan struct{}) error {
	raw, err := pluginapi.EncodeFrame(env)
	if err != nil {
		return err
	}
	frame := make([]byte, len(raw)+1)
	copy(frame, raw)
	frame[len(raw)] = '\n'

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		if w.writeErr != nil {
			return w.writeErr
		}
		return pluginapi.NewError(pluginapi.CodeProcessExited, "transport closed")
	}

	if len(w.queue)+1 > maxWriterFrames || w.totalBytes+len(frame) > maxWriterBytes {
		return pluginapi.NewError(pluginapi.CodeBusy, "outbound frame queue is full")
	}
	if !control {
		if w.normalFrames+1 > maxNormalWriterFrames || w.normalBytes+len(frame) > maxNormalWriterBytes {
			return pluginapi.NewError(pluginapi.CodeBusy, "outbound business frame queue is full")
		}
		w.normalFrames++
		w.normalBytes += len(frame)
	}
	w.queue = append(w.queue, queuedFrame{data: frame, control: control, flushed: flushCh})
	w.totalBytes += len(frame)
	w.cond.Signal()
	return nil
}

func (w *boundedWriter) close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		w.cond.Broadcast()
	}
	w.mu.Unlock()
}

func (w *boundedWriter) loop() {
	defer close(w.done)
	for {
		w.mu.Lock()
		for len(w.queue) == 0 && !w.closed {
			w.cond.Wait()
		}
		if len(w.queue) == 0 && w.closed {
			w.mu.Unlock()
			return
		}
		item := w.queue[0]
		w.queue[0] = queuedFrame{}
		w.queue = w.queue[1:]
		w.totalBytes -= len(item.data)
		if !item.control {
			w.normalFrames--
			w.normalBytes -= len(item.data)
		}
		w.mu.Unlock()

		n, err := w.out.Write(item.data)
		if err == nil && n != len(item.data) {
			err = io.ErrShortWrite
		}
		if item.flushed != nil {
			close(item.flushed)
		}
		if err != nil {
			w.mu.Lock()
			w.writeErr = err
			w.closed = true
			// 唤醒可能在等 flush 的调用方。
			for _, q := range w.queue {
				if q.flushed != nil {
					close(q.flushed)
				}
			}
			w.queue = nil
			w.totalBytes = 0
			w.normalFrames = 0
			w.normalBytes = 0
			w.cond.Broadcast()
			w.mu.Unlock()
			if w.onWriteError != nil {
				w.onWriteError(err)
			}
			return
		}
	}
}

type outboundResponse struct {
	body json.RawMessage
	err  *pluginapi.Error
}

// peer 表示一次 Serve 会话的协议传输、握手状态、请求关联和并发控制。
type peer struct {
	server *Server
	writer *boundedWriter

	sessionCtx    context.Context
	cancelSession context.CancelFunc

	// sendReqMu 串行化插件侧出站请求 ID 分配与单 FIFO 入队，确保线上 p:<seq> 严格递增不逆序。
	sendReqMu sync.Mutex

	mu              sync.Mutex
	handshaked      bool
	draining        bool
	busy            bool
	lastHostSeq     uint64
	nextPluginSeq   uint64
	activeInbound   map[string]context.CancelFunc
	pendingOutbound map[string]chan outboundResponse
	tombstones      *tombstoneRing
	termErr         error
	shutdownDone    chan struct{}
	shutdownOnce    sync.Once
}

func newPeer(parent context.Context, server *Server, out io.Writer) *peer {
	sctx, cancel := context.WithCancel(parent)
	p := &peer{
		server:          server,
		sessionCtx:      sctx,
		cancelSession:   cancel,
		activeInbound:   make(map[string]context.CancelFunc),
		pendingOutbound: make(map[string]chan outboundResponse),
		tombstones:      newTombstoneRing(),
		shutdownDone:    make(chan struct{}),
	}
	p.writer = newBoundedWriter(out, func(err error) {
		p.failSession(err)
	})
	return p
}

func (p *peer) failSession(err error) {
	p.mu.Lock()
	if p.termErr == nil {
		p.termErr = err
	}
	for id, ch := range p.pendingOutbound {
		delete(p.pendingOutbound, id)
		p.tombstones.add(id)
		ch <- outboundResponse{err: pluginapi.NewError(pluginapi.CodeProcessExited, "connection closed")}
	}
	for id, cancel := range p.activeInbound {
		delete(p.activeInbound, id)
		cancel()
	}
	p.mu.Unlock()
	p.cancelSession()
}

func (p *peer) finishGracefully() {
	p.mu.Lock()
	p.draining = true
	for id, cancel := range p.activeInbound {
		delete(p.activeInbound, id)
		cancel()
	}
	for id, ch := range p.pendingOutbound {
		delete(p.pendingOutbound, id)
		p.tombstones.add(id)
		ch <- outboundResponse{err: pluginapi.NewError(pluginapi.CodeCancelled, "plugin shutting down")}
	}
	p.mu.Unlock()
	p.shutdownOnce.Do(func() { close(p.shutdownDone) })
	p.cancelSession()
}

func (p *peer) runReadLoop(in io.Reader) {
	br := bufio.NewReaderSize(in, 64*1024)
	for {
		env, err := pluginapi.ReadFrame(br)
		if err != nil {
			if errors.Is(err, io.EOF) {
				p.finishGracefully()
				return
			}
			p.failSession(err)
			return
		}
		if err := p.handleFrame(env); err != nil {
			p.failSession(err)
			return
		}
		select {
		case <-p.sessionCtx.Done():
			return
		default:
		}
	}
}

func (p *peer) handleFrame(env pluginapi.Envelope) error {
	switch env.Kind {
	case pluginapi.KindRequest:
		return p.handleInboundRequest(env)
	case pluginapi.KindResponse:
		return p.handleInboundResponse(env)
	case pluginapi.KindNotify:
		return p.handleInboundNotify(env)
	default:
		return pluginapi.NewError(pluginapi.CodeProtocolError, "unexpected frame kind")
	}
}

func (p *peer) handleInboundRequest(env pluginapi.Envelope) error {
	prefix, seq, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'h' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "host request id must have h: prefix")
	}

	p.mu.Lock()
	if seq <= p.lastHostSeq {
		p.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeProtocolError, "host request id must strictly increase")
	}
	p.lastHostSeq = seq
	handshaked := p.handshaked
	draining := p.draining
	p.mu.Unlock()

	if !handshaked {
		if env.Op != pluginapi.OpHello {
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "hello must be the first request"), true)
			return pluginapi.NewError(pluginapi.CodeProtocolError, "received non-hello request before handshake")
		}
		return p.handleHello(env)
	}

	if env.Op == pluginapi.OpHello {
		_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "duplicate hello request"), true)
		return pluginapi.NewError(pluginapi.CodeProtocolError, "duplicate hello request")
	}

	if env.Op == pluginapi.OpPing {
		if err := pluginapi.DecodeEmptyObject(env.Body); err != nil {
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "ping body must be {}"), true)
			return pluginapi.NewError(pluginapi.CodeProtocolError, "invalid ping body")
		}
		_ = p.sendOK(env.ID, json.RawMessage(`{}`), true, nil)
		return nil
	}

	if env.Op == pluginapi.OpShutdown {
		if err := pluginapi.DecodeEmptyObject(env.Body); err != nil {
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProtocolError, "shutdown body must be {}"), true)
			return pluginapi.NewError(pluginapi.CodeProtocolError, "invalid shutdown body")
		}
		p.mu.Lock()
		p.draining = true
		p.mu.Unlock()
		flushed := make(chan struct{})
		if err := p.sendOK(env.ID, json.RawMessage(`{}`), true, flushed); err == nil {
			select {
			case <-flushed:
			case <-time.After(250 * time.Millisecond):
			}
		}
		p.finishGracefully()
		return nil
	}

	if draining {
		_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin is shutting down"), true)
		return nil
	}

	switch env.Op {
	case pluginapi.OpToolCall, pluginapi.OpHookEvent, pluginapi.OpUIAction:
		p.mu.Lock()
		if p.busy {
			p.mu.Unlock()
			_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeBusy, "plugin is busy with an active request"), true)
			return nil
		}
		p.busy = true
		reqCtx, reqCancel := context.WithTimeout(p.sessionCtx, time.Duration(env.TimeoutMs)*time.Millisecond)
		p.activeInbound[env.ID] = reqCancel
		p.mu.Unlock()

		go p.dispatchBusiness(env, reqCtx, reqCancel)
		return nil
	default:
		_ = p.sendError(env.ID, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported operation"), true)
		return nil
	}
}

func (p *peer) handleHello(env pluginapi.Envelope) error {
	req, err := pluginapi.DecodeHelloRequest(env.Body)
	if err != nil {
		_ = p.sendError(env.ID, toPluginError(err, pluginapi.CodeProtocolError), true)
		return err
	}
	id := p.server.identity
	if req.PluginID != id.ID || req.PluginVersion != id.Version {
		perr := pluginapi.NewError(pluginapi.CodeIncompatible, "plugin identity mismatch")
		flushed := make(chan struct{})
		_ = p.sendErrorWithFlush(env.ID, perr, true, flushed)
		select {
		case <-flushed:
		case <-time.After(100 * time.Millisecond):
		}
		return perr
	}
	selected, err := pluginapi.Negotiate(req.API, id.API)
	if err != nil {
		perr := toPluginError(err, pluginapi.CodeIncompatible)
		flushed := make(chan struct{})
		_ = p.sendErrorWithFlush(env.ID, perr, true, flushed)
		select {
		case <-flushed:
		case <-time.After(100 * time.Millisecond):
		}
		return perr
	}
	respBody, err := json.Marshal(pluginapi.HelloResponse{
		PluginID:       id.ID,
		PluginVersion:  id.Version,
		ManifestSHA256: req.ManifestSHA256,
		Selected:       selected,
		Nonce:          req.Nonce,
	})
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.handshaked = true
	p.mu.Unlock()
	return p.sendOK(env.ID, respBody, true, nil)
}

func (p *peer) dispatchBusiness(env pluginapi.Envelope, reqCtx context.Context, reqCancel context.CancelFunc) {
	defer func() {
		reqCancel()
		p.mu.Lock()
		delete(p.activeInbound, env.ID)
		p.busy = false
		p.mu.Unlock()
	}()

	var (
		respBody json.RawMessage
		callErr  *pluginapi.Error
	)

	func() {
		defer func() {
			if r := recover(); r != nil {
				callErr = pluginapi.NewError(pluginapi.CodeHandlerError, "handler panicked")
			}
		}()

		switch env.Op {
		case pluginapi.OpToolCall:
			call, err := pluginapi.DecodeToolCall(env.Body)
			if err != nil {
				callErr = toPluginError(err, pluginapi.CodeInvalidArgument)
				return
			}
			if call.CallID != env.ID {
				callErr = pluginapi.NewError(pluginapi.CodeProtocolError, "tool.call callId must match envelope id")
				return
			}
			fn := p.server.getTool(call.Tool)
			if fn == nil {
				callErr = pluginapi.NewError(pluginapi.CodeNotFound, "tool not registered")
				return
			}
			spec, hasSpec := p.server.getToolSpec(call.Tool)
			if !hasSpec || spec.Validate() != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidManifest, "tool input schema is not bound")
				return
			}
			if err := spec.ValidateValue(call.Input); err != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidArgument, "tool input failed schema validation")
				return
			}
			scope := &callScope{parentID: env.ID, allowCapability: true, allowPublish: true}
			scope.active.Store(true)
			defer scope.active.Store(false)

			res, err := fn(withCallScope(reqCtx, scope), call, p)
			if err != nil {
				callErr = mapHandlerError(reqCtx, err)
				return
			}
			out := res.Output
			if len(out) == 0 {
				out = json.RawMessage(`{}`)
			}
			if len(out) > pluginapi.MaxToolPayloadBytes {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidResult, "tool output exceeds 64 KiB limit")
				return
			}
			encoded, err := json.Marshal(pluginapi.ToolResult{Output: out})
			if err != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidResult, "failed to encode tool result")
				return
			}
			respBody = encoded

		case pluginapi.OpHookEvent:
			ev, err := pluginapi.DecodeHookEvent(env.Body)
			if err != nil {
				callErr = toPluginError(err, pluginapi.CodeInvalidArgument)
				return
			}
			fn := p.server.getHook(ev.Name)
			if fn == nil {
				callErr = pluginapi.NewError(pluginapi.CodeNotFound, "hook handler not registered")
				return
			}
			if err := fn(reqCtx, ev); err != nil {
				callErr = mapHandlerError(reqCtx, err)
				return
			}
			respBody = json.RawMessage(`{}`)

		case pluginapi.OpUIAction:
			ev, err := uischema.DecodeActionEvent(env.Body)
			if err != nil {
				callErr = pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid ui action event")
				return
			}
			fn := p.server.getAction()
			if fn == nil {
				callErr = pluginapi.NewError(pluginapi.CodeUnsupported, "action handler not registered")
				return
			}
			scope := &callScope{parentID: env.ID, allowCapability: false, allowPublish: true}
			scope.active.Store(true)
			defer scope.active.Store(false)

			if err := fn(withCallScope(reqCtx, scope), ev, p); err != nil {
				callErr = mapHandlerError(reqCtx, err)
				return
			}
			respBody = json.RawMessage(`{}`)
		}
	}()

	if callErr != nil {
		if err := p.sendError(env.ID, callErr, false); err != nil {
			_ = p.sendError(env.ID, callErr, true)
		}
		return
	}
	if err := p.sendOK(env.ID, respBody, false, nil); err != nil {
		_ = p.sendError(env.ID, toPluginError(err, pluginapi.CodeBusy), true)
	}
}

func (p *peer) handleInboundResponse(env pluginapi.Envelope) error {
	prefix, _, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'p' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "response id must match plugin-initiated p: request")
	}
	p.mu.Lock()
	ch, active := p.pendingOutbound[env.ID]
	if active {
		delete(p.pendingOutbound, env.ID)
		p.tombstones.add(env.ID)
		p.mu.Unlock()
		if env.OK != nil && *env.OK {
			ch <- outboundResponse{body: env.Body}
		} else {
			ch <- outboundResponse{err: env.Error}
		}
		return nil
	}
	if p.tombstones.has(env.ID) {
		p.mu.Unlock()
		// 已终结请求的晚回包静默丢弃。
		return nil
	}
	p.mu.Unlock()
	return pluginapi.NewError(pluginapi.CodeProtocolError, "response for unknown request id")
}

func (p *peer) handleInboundNotify(env pluginapi.Envelope) error {
	p.mu.Lock()
	handshaked := p.handshaked
	p.mu.Unlock()
	if !handshaked {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "received notify before handshake")
	}
	if env.Op != pluginapi.OpCancel {
		// 宿主到插件只允许 cancel 通知；ui.publish 是 P->H 方向，方向错误即协议错。
		return pluginapi.NewError(pluginapi.CodeProtocolError, "invalid host-to-plugin notify op")
	}
	body, err := pluginapi.DecodeCancelBody(env.Body)
	if err != nil {
		return err
	}
	prefix, _, ok := pluginapi.ParseRequestID(body.RequestID)
	if !ok || prefix != 'h' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "host cancel notify may only cancel h: requests")
	}
	p.mu.Lock()
	cancel := p.activeInbound[body.RequestID]
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// Request 实现 Host.Request：从 handler context 自动绑定 parentId 向宿主发起受控能力请求。
func (p *peer) Request(ctx context.Context, capability pluginapi.Capability, args json.RawMessage) (pluginapi.CapabilityResult, error) {
	if ctx == nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "nil context")
	}
	scope := scopeFromContext(ctx)
	if scope == nil || !scope.active.Load() || !scope.allowCapability {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodePermissionDenied, "capability request requires active tool.call context")
	}
	if !pluginapi.ValidCapability(capability) {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unknown capability")
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if len(args) > pluginapi.MaxToolPayloadBytes {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability arguments exceed 64 KiB limit")
	}

	timeoutMs := remainingBudgetMs(ctx, defaultCapabilityBudget)
	if timeoutMs <= 0 {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "context deadline already exceeded")
	}

	reqBody, err := json.Marshal(pluginapi.CapabilityRequest{
		ParentID:   scope.parentID,
		Capability: capability,
		Arguments:  args,
	})
	if err != nil {
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid capability arguments")
	}

	// 串行化分配 p:<seq>、登记 pendingOutbound 与入单 FIFO 写队列，确保并发反向请求线上序号严格递增。
	p.sendReqMu.Lock()
	p.mu.Lock()
	if !p.handshaked || p.draining {
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session is not ready")
	}
	if len(p.pendingOutbound) >= maxOutboundInflight {
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeBusy, "too many in-flight capability requests")
	}
	p.nextPluginSeq++
	reqID := pluginapi.FormatRequestID('p', p.nextPluginSeq)
	respCh := make(chan outboundResponse, 1)
	p.pendingOutbound[reqID] = respCh
	p.mu.Unlock()

	env := pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        pluginapi.OpCapabilityRequest,
		TimeoutMs: timeoutMs,
		Body:      reqBody,
	}
	enqErr := p.writer.enqueue(env, false, nil)
	if enqErr != nil {
		p.mu.Lock()
		delete(p.pendingOutbound, reqID)
		p.tombstones.add(reqID)
		p.mu.Unlock()
		p.sendReqMu.Unlock()
		return pluginapi.CapabilityResult{}, toPluginError(enqErr, pluginapi.CodeBusy)
	}
	p.sendReqMu.Unlock()

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return pluginapi.CapabilityResult{}, resp.err
		}
		res, err := pluginapi.DecodeCapabilityResult(resp.body)
		if err != nil {
			return pluginapi.CapabilityResult{}, err
		}
		return res, nil
	case <-ctx.Done():
		p.cancelOutbound(reqID)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability request deadline exceeded")
		}
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeCancelled, "capability request cancelled")
	case <-timer.C:
		p.cancelOutbound(reqID)
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability request timed out")
	case <-p.sessionCtx.Done():
		p.cancelOutbound(reqID)
		return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin session closed")
	}
}

func (p *peer) cancelOutbound(reqID string) {
	p.mu.Lock()
	_, active := p.pendingOutbound[reqID]
	if active {
		delete(p.pendingOutbound, reqID)
		p.tombstones.add(reqID)
	}
	p.mu.Unlock()
	if !active {
		return
	}
	body, err := json.Marshal(pluginapi.CancelBody{RequestID: reqID})
	if err != nil {
		return
	}
	_ = p.writer.enqueue(pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindNotify,
		Op:   pluginapi.OpCancel,
		Body: body,
	}, true, nil)
}

// Publish 实现 Host.Publish：校验文档并向宿主发送 ui.publish 通知，parentId 自动取自当前 handler context。
func (p *peer) Publish(ctx context.Context, revision uint64, doc uischema.Document) error {
	if ctx == nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "nil context")
	}
	scope := scopeFromContext(ctx)
	if scope == nil || !scope.active.Load() || !scope.allowPublish {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "ui.publish requires active tool.call or ui.action context")
	}
	if revision < 1 || revision > uischema.MaxRevision {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "revision must be in 1..2^53-1")
	}
	if err := doc.Validate(); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to marshal ui document")
	}
	if len(rawDoc) > uischema.MaxDocumentBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "ui document exceeds 64 KiB limit")
	}
	body, err := json.Marshal(pluginapi.UIPublishBody{
		ParentID: scope.parentID,
		Revision: revision,
		Document: rawDoc,
	})
	if err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "failed to encode ui.publish body")
	}
	return p.writer.enqueue(pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindNotify,
		Op:   pluginapi.OpUIPublish,
		Body: body,
	}, false, nil)
}

func (p *peer) sendOK(id string, body json.RawMessage, control bool, flushCh chan struct{}) error {
	return p.writer.enqueue(pluginapi.Envelope{
		V:    pluginapi.ProtocolVersion,
		Kind: pluginapi.KindResponse,
		ID:   id,
		OK:   pluginapi.BoolPtr(true),
		Body: body,
	}, control, flushCh)
}

func (p *peer) sendError(id string, perr *pluginapi.Error, control bool) error {
	return p.sendErrorWithFlush(id, perr, control, nil)
}

func (p *peer) sendErrorWithFlush(id string, perr *pluginapi.Error, control bool, flushCh chan struct{}) error {
	norm := normalizeError(perr)
	return p.writer.enqueue(pluginapi.Envelope{
		V:     pluginapi.ProtocolVersion,
		Kind:  pluginapi.KindResponse,
		ID:    id,
		OK:    pluginapi.BoolPtr(false),
		Error: norm,
	}, control, flushCh)
}

func normalizeError(perr *pluginapi.Error) *pluginapi.Error {
	if perr == nil {
		return pluginapi.NewError(pluginapi.CodeHandlerError, "unknown error")
	}
	code := perr.Code
	if !pluginapi.ValidCode(code) {
		code = pluginapi.CodeHandlerError
	}
	if pluginapi.IsRetryableCode(code) {
		retryAfter := perr.RetryAfterMs
		if retryAfter < 0 {
			retryAfter = 0
		}
		if code == pluginapi.CodeBusy && retryAfter == 0 {
			retryAfter = pluginapi.DefaultBusyRetryAfterMs
		}
		return pluginapi.NewRetryableError(code, perr.Message, retryAfter)
	}
	return pluginapi.NewError(code, perr.Message)
}

func toPluginError(err error, fallback pluginapi.Code) *pluginapi.Error {
	if err == nil {
		return nil
	}
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return normalizeError(perr)
	}
	return pluginapi.NewError(fallback, "protocol operation failed")
}

func mapHandlerError(ctx context.Context, err error) *pluginapi.Error {
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return normalizeError(perr)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "request deadline exceeded")
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "request cancelled")
	}
	// 严禁将未分类普通 Go error 的 .Error() 原文发上 wire，防止泄漏用户输入、路径或内部细节。
	return pluginapi.NewError(pluginapi.CodeHandlerError, "plugin handler failed")
}

func remainingBudgetMs(ctx context.Context, defaultMs int) int {
	dl, ok := ctx.Deadline()
	if !ok {
		return defaultMs
	}
	rem := time.Until(dl)
	if rem <= 0 {
		return 0
	}
	ms := int(rem / time.Millisecond)
	if ms < pluginapi.MinTimeoutMs {
		ms = pluginapi.MinTimeoutMs
	}
	if ms > pluginapi.MaxTimeoutMs {
		ms = pluginapi.MaxTimeoutMs
	}
	return ms
}
