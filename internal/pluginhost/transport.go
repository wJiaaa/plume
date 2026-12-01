package pluginhost

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	hostWriterMaxFrames       = 64
	hostWriterMaxBytes        = 1024 * 1024 // 1 MiB
	hostWriterReservedFrames  = 16
	hostWriterReservedBytes   = 256 * 1024 // 256 KiB
	hostWriterNormalMaxFrames = hostWriterMaxFrames - hostWriterReservedFrames
	hostWriterNormalMaxBytes  = hostWriterMaxBytes - hostWriterReservedBytes
	hostMaxInboundInflight    = 16
	hostTombstoneCapacity     = 128
	handshakeBudgetMs         = 3000
)

type hostTombstones struct {
	order [hostTombstoneCapacity]string
	set   map[string]struct{}
	next  int
}

func newHostTombstones() *hostTombstones {
	return &hostTombstones{set: make(map[string]struct{}, hostTombstoneCapacity)}
}

func (r *hostTombstones) add(id string) {
	if _, ok := r.set[id]; ok {
		return
	}
	if old := r.order[r.next]; old != "" {
		delete(r.set, old)
	}
	r.order[r.next] = id
	r.set[id] = struct{}{}
	r.next = (r.next + 1) % hostTombstoneCapacity
}

func (r *hostTombstones) has(id string) bool {
	_, ok := r.set[id]
	return ok
}

type hostQueuedFrame struct {
	data    []byte
	control bool
}

// hostBoundedWriter 维护唯一严格 FIFO 写队列（<=64 帧且 <=1 MiB）。
// 控制帧独享 16 帧 / 256 KiB 预留准入容量，但绝不重排已入队帧的落线发送顺序。
type hostBoundedWriter struct {
	out          io.WriteCloser
	mu           sync.Mutex
	cond         *sync.Cond
	queue        []hostQueuedFrame
	totalBytes   int
	normalFrames int
	normalBytes  int
	closed       bool
	writeErr     error
	done         chan struct{}
	onWriteErr   func(error)
}

func newHostBoundedWriter(out io.WriteCloser, onWriteErr func(error)) *hostBoundedWriter {
	w := &hostBoundedWriter{
		out:        out,
		done:       make(chan struct{}),
		onWriteErr: onWriteErr,
	}
	w.cond = sync.NewCond(&w.mu)
	go w.loop()
	return w
}

func (w *hostBoundedWriter) enqueue(env pluginapi.Envelope, control bool) error {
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
		return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin stdin closed")
	}
	if len(w.queue)+1 > hostWriterMaxFrames || w.totalBytes+len(frame) > hostWriterMaxBytes {
		return pluginapi.NewError(pluginapi.CodeBusy, "host outbound queue full")
	}
	if !control {
		if w.normalFrames+1 > hostWriterNormalMaxFrames || w.normalBytes+len(frame) > hostWriterNormalMaxBytes {
			return pluginapi.NewError(pluginapi.CodeBusy, "host outbound business queue full")
		}
		w.normalFrames++
		w.normalBytes += len(frame)
	}
	w.queue = append(w.queue, hostQueuedFrame{data: frame, control: control})
	w.totalBytes += len(frame)
	w.cond.Signal()
	return nil
}

func (w *hostBoundedWriter) close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		w.queue = nil
		w.totalBytes = 0
		w.normalFrames = 0
		w.normalBytes = 0
		w.cond.Broadcast()
	}
	w.mu.Unlock()
	if w.out != nil {
		_ = w.out.Close()
	}
}

func (w *hostBoundedWriter) loop() {
	defer close(w.done)
	for {
		w.mu.Lock()
		for len(w.queue) == 0 && !w.closed {
			w.cond.Wait()
		}
		if w.closed {
			w.mu.Unlock()
			return
		}
		item := w.queue[0]
		w.queue[0] = hostQueuedFrame{}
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
		if err != nil {
			w.mu.Lock()
			w.writeErr = err
			w.closed = true
			w.queue = nil
			w.totalBytes = 0
			w.normalFrames = 0
			w.normalBytes = 0
			w.cond.Broadcast()
			w.mu.Unlock()
			if w.onWriteErr != nil {
				w.onWriteErr(err)
			}
			return
		}
	}
}

type hostCallResult struct {
	body json.RawMessage
	err  *pluginapi.Error
}

type cancelGraceEntry struct {
	timer     Stoppable
	onAck     func()
	onTimeout func()
}

type transportCallbacks struct {
	pluginID         string
	displayName      string
	generation       string
	allowUIPublish   bool
	uiBatch          *UIBatch
	clock            Clock
	cancelGrace      time.Duration
	onFatal          func(err error, protocolFault bool)
	onCapabilityDeny func()
	onUIDrop         func()
}

// hostTransport 实现宿主侧 stdio 线协议的并发读写、帧校验、tombstone 与反向请求拦截。
type hostTransport struct {
	cb     transportCallbacks
	writer *hostBoundedWriter
	stdout io.ReadCloser
	stderr io.ReadCloser

	// sendReqMu 串行化请求 ID 分配、pending 登记与单 FIFO 入队，确保线上 h:<seq> 严格单调递增。
	sendReqMu sync.Mutex

	mu               sync.Mutex
	closed           bool
	closedCh         chan struct{}
	closeErr         error
	nextHostSeq      uint64
	lastPluginSeq    uint64
	activeToolCallID string
	activeUIActionID string
	pending          map[string]chan hostCallResult
	tombstones       *hostTombstones
	cancelGraces     map[string]*cancelGraceEntry
	inboundCaps      map[string]context.CancelFunc

	stderrBytes atomic.Int64
	readDone    chan struct{}
	stderrDone  chan struct{}
}

func newHostTransport(child Child, cb transportCallbacks) *hostTransport {
	if cb.clock == nil {
		cb.clock = realClock{}
	}
	if cb.cancelGrace <= 0 {
		cb.cancelGrace = 250 * time.Millisecond
	}
	t := &hostTransport{
		cb:           cb,
		stdout:       child.Stdout(),
		stderr:       child.Stderr(),
		closedCh:     make(chan struct{}),
		pending:      make(map[string]chan hostCallResult),
		tombstones:   newHostTombstones(),
		cancelGraces: make(map[string]*cancelGraceEntry),
		inboundCaps:  make(map[string]context.CancelFunc),
		readDone:     make(chan struct{}),
		stderrDone:   make(chan struct{}),
	}
	t.writer = newHostBoundedWriter(child.Stdin(), func(err error) {
		t.fail(err, false)
	})
	go t.readStdoutLoop()
	go t.drainStderrLoop()
	return t
}

func (t *hostTransport) drainStderrLoop() {
	defer close(t.stderrDone)
	if t.stderr == nil {
		return
	}
	// 持续排空 stderr，防止子进程写满 OS 管道阻塞主协议，绝不将原始 stderr 泄漏到业务结果或公共日志。
	buf := make([]byte, 4096)
	for {
		n, err := t.stderr.Read(buf)
		if n > 0 {
			t.stderrBytes.Add(int64(n))
		}
		if err != nil {
			return
		}
	}
}

func (t *hostTransport) readStdoutLoop() {
	defer close(t.readDone)
	if t.stdout == nil {
		t.fail(io.EOF, false)
		return
	}
	br := bufio.NewReaderSize(t.stdout, 64*1024)
	for {
		env, err := pluginapi.ReadFrame(br)
		if err != nil {
			if errors.Is(err, io.EOF) {
				t.fail(io.EOF, false)
				return
			}
			var perr *pluginapi.Error
			isProto := errors.As(err, &perr) && perr.Code == pluginapi.CodeProtocolError
			t.fail(err, isProto)
			return
		}
		if err := t.handleFrame(env); err != nil {
			t.fail(err, true)
			return
		}
	}
}

func (t *hostTransport) fail(err error, protocolFault bool) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.closeErr = err
	close(t.closedCh)

	exitErr := pluginapi.NewError(pluginapi.CodeProcessExited, "plugin process exited")
	if protocolFault {
		exitErr = pluginapi.NewError(pluginapi.CodeProtocolError, "plugin protocol violation")
	}
	for id, ch := range t.pending {
		delete(t.pending, id)
		t.tombstones.add(id)
		ch <- hostCallResult{err: exitErr}
	}
	for id, entry := range t.cancelGraces {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(t.cancelGraces, id)
		if entry.onAck != nil {
			entry.onAck()
		}
	}
	for id, cancel := range t.inboundCaps {
		delete(t.inboundCaps, id)
		cancel()
	}
	t.activeToolCallID = ""
	t.activeUIActionID = ""
	t.mu.Unlock()

	t.writer.close()
	if t.stdout != nil {
		_ = t.stdout.Close()
	}
	if t.stderr != nil {
		_ = t.stderr.Close()
	}
	if t.cb.onFatal != nil {
		t.cb.onFatal(err, protocolFault)
	}
}

func (t *hostTransport) closeClean() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.closeErr = io.EOF
	close(t.closedCh)
	for id, ch := range t.pending {
		delete(t.pending, id)
		t.tombstones.add(id)
		ch <- hostCallResult{err: pluginapi.NewError(pluginapi.CodeProcessExited, "plugin transport closed")}
	}
	for id, entry := range t.cancelGraces {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(t.cancelGraces, id)
		if entry.onAck != nil {
			entry.onAck()
		}
	}
	for id, cancel := range t.inboundCaps {
		delete(t.inboundCaps, id)
		cancel()
	}
	t.activeToolCallID = ""
	t.activeUIActionID = ""
	t.mu.Unlock()

	t.writer.close()
	if t.stdout != nil {
		_ = t.stdout.Close()
	}
	if t.stderr != nil {
		_ = t.stderr.Close()
	}
}

func (t *hostTransport) handleFrame(env pluginapi.Envelope) error {
	switch env.Kind {
	case pluginapi.KindResponse:
		return t.handleResponse(env)
	case pluginapi.KindRequest:
		return t.handlePluginRequest(env)
	case pluginapi.KindNotify:
		return t.handlePluginNotify(env)
	default:
		return pluginapi.NewError(pluginapi.CodeProtocolError, "unexpected frame kind")
	}
}

func (t *hostTransport) handleResponse(env pluginapi.Envelope) error {
	prefix, _, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'h' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin response must reference h: request id")
	}
	t.mu.Lock()
	ch, active := t.pending[env.ID]
	if active {
		delete(t.pending, env.ID)
		t.tombstones.add(env.ID)
		if t.activeToolCallID == env.ID {
			t.activeToolCallID = ""
		}
		if t.activeUIActionID == env.ID {
			t.activeUIActionID = ""
		}
		t.mu.Unlock()
		if env.OK != nil && *env.OK {
			ch <- hostCallResult{body: env.Body}
		} else {
			ch <- hostCallResult{err: env.Error}
		}
		return nil
	}
	if t.tombstones.has(env.ID) {
		var ackFn func()
		if entry, waiting := t.cancelGraces[env.ID]; waiting {
			if entry.timer != nil {
				entry.timer.Stop()
			}
			ackFn = entry.onAck
			delete(t.cancelGraces, env.ID)
		}
		t.mu.Unlock()
		if ackFn != nil {
			ackFn()
		}
		return nil
	}
	t.mu.Unlock()
	return pluginapi.NewError(pluginapi.CodeProtocolError, "response for unknown host request id")
}

func (t *hostTransport) handlePluginRequest(env pluginapi.Envelope) error {
	prefix, seq, ok := pluginapi.ParseRequestID(env.ID)
	if !ok || prefix != 'p' {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin request must use p: prefix")
	}
	t.mu.Lock()
	if seq <= t.lastPluginSeq {
		t.mu.Unlock()
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin request id must strictly increase")
	}
	t.lastPluginSeq = seq
	if len(t.inboundCaps) >= hostMaxInboundInflight {
		t.mu.Unlock()
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodeBusy, "too many in-flight plugin requests"))
		return nil
	}
	activeToolID := t.activeToolCallID
	t.mu.Unlock()

	if env.Op != pluginapi.OpCapabilityRequest {
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodeUnsupported, "unsupported plugin-to-host operation"))
		return nil
	}

	req, err := pluginapi.DecodeCapabilityRequest(env.Body)
	if err != nil {
		_ = t.sendPluginError(env.ID, toHostPluginErr(err, pluginapi.CodeInvalidArgument))
		return nil
	}
	if activeToolID == "" || req.ParentID != activeToolID {
		if t.cb.onCapabilityDeny != nil {
			t.cb.onCapabilityDeny()
		}
		_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodePermissionDenied, "capability parentId is not an active tool.call"))
		return nil
	}

	// Wave 1 冻结策略：宿主始终拒绝所有特权能力请求，无论清单是否声明，零文件/命令/审批副作用。
	if t.cb.onCapabilityDeny != nil {
		t.cb.onCapabilityDeny()
	}
	_ = t.sendPluginError(env.ID, pluginapi.NewError(pluginapi.CodePermissionDenied, "capability denied by host policy"))
	return nil
}

func (t *hostTransport) handlePluginNotify(env pluginapi.Envelope) error {
	switch env.Op {
	case pluginapi.OpCancel:
		body, err := pluginapi.DecodeCancelBody(env.Body)
		if err != nil {
			return err
		}
		prefix, _, ok := pluginapi.ParseRequestID(body.RequestID)
		if !ok || prefix != 'p' {
			return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin cancel notify may only cancel p: requests")
		}
		t.mu.Lock()
		cancel := t.inboundCaps[body.RequestID]
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil

	case pluginapi.OpUIPublish:
		pub, err := pluginapi.DecodeUIPublishBody(env.Body)
		if err != nil {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
			return nil
		}
		t.mu.Lock()
		validParent := (t.activeToolCallID != "" && pub.ParentID == t.activeToolCallID) ||
			(t.activeUIActionID != "" && pub.ParentID == t.activeUIActionID)
		t.mu.Unlock()

		if !validParent || !t.cb.allowUIPublish || t.cb.uiBatch == nil {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
			return nil
		}
		doc, err := uischema.Decode(pub.Document)
		if err != nil {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
			return nil
		}
		if !t.cb.uiBatch.Publish(t.cb.pluginID, t.cb.displayName, t.cb.generation, pub.Revision, doc, len(pub.Document)) {
			if t.cb.onUIDrop != nil {
				t.cb.onUIDrop()
			}
		}
		return nil

	default:
		return pluginapi.NewError(pluginapi.CodeProtocolError, "unexpected notify op from plugin")
	}
}

func (t *hostTransport) sendPluginError(id string, perr *pluginapi.Error) error {
	return t.writer.enqueue(pluginapi.Envelope{
		V:     pluginapi.ProtocolVersion,
		Kind:  pluginapi.KindResponse,
		ID:    id,
		OK:    pluginapi.BoolPtr(false),
		Error: perr,
	}, true)
}

func (t *hostTransport) handshake(ctx context.Context, manifest pluginapi.Manifest, manifestSHA256 string, hostAPI pluginapi.VersionRange) (pluginapi.Version, error) {
	wantVersion, err := pluginapi.Negotiate(hostAPI, manifest.API)
	if err != nil {
		return pluginapi.Version{}, err
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return pluginapi.Version{}, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to generate handshake nonce")
	}
	nonce := hex.EncodeToString(nonceBytes)

	body, err := json.Marshal(pluginapi.HelloRequest{
		PluginID:       manifest.ID,
		PluginVersion:  manifest.Version,
		ManifestSHA256: manifestSHA256,
		API:            hostAPI,
		Nonce:          nonce,
	})
	if err != nil {
		return pluginapi.Version{}, err
	}

	budget := effectiveBudgetMs(ctx, handshakeBudgetMs)
	if budget <= 0 {
		return pluginapi.Version{}, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "handshake budget exceeded")
	}
	respBody, _, err := t.request(ctx, pluginapi.OpHello, body, budget, true, nil, nil)
	if err != nil {
		return pluginapi.Version{}, err
	}
	hr, err := pluginapi.DecodeHelloResponse(respBody)
	if err != nil {
		return pluginapi.Version{}, err
	}
	if hr.PluginID != manifest.ID ||
		hr.PluginVersion != manifest.Version ||
		hr.ManifestSHA256 != manifestSHA256 ||
		hr.Nonce != nonce ||
		hr.Selected != wantVersion {
		return pluginapi.Version{}, pluginapi.NewError(pluginapi.CodeProtocolError, "handshake response mismatch")
	}
	return hr.Selected, nil
}

// request 发起宿主到插件的单次请求；当 ctx 取消或超时时立即完成本地返回、非阻塞发 cancel，并设置 250ms 回执宽限。
// 返回值 localAborted 为 true 仅当本次调用确由宿主本地取消/超时且已登记 cancel 宽限；
// 若对端在截止前直接返回了终态响应（包括对端返回的 deadline_exceeded/cancelled 错误），localAborted 恒为 false。
func (t *hostTransport) request(
	ctx context.Context,
	op pluginapi.Op,
	body json.RawMessage,
	timeoutMs int,
	control bool,
	onCancelAck func(),
	onCancelTimeout func(),
) (json.RawMessage, bool, error) {
	if timeoutMs < pluginapi.MinTimeoutMs {
		timeoutMs = pluginapi.MinTimeoutMs
	}
	if timeoutMs > pluginapi.MaxTimeoutMs {
		timeoutMs = pluginapi.MaxTimeoutMs
	}

	// 原子串行化：分配 h:<seq>、登记 pending 与写入单 FIFO 队列，保证同连接落线请求序号严格递增。
	t.sendReqMu.Lock()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		return nil, false, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin process is not running")
	}
	t.nextHostSeq++
	reqID := pluginapi.FormatRequestID('h', t.nextHostSeq)
	respCh := make(chan hostCallResult, 1)
	t.pending[reqID] = respCh

	if op == pluginapi.OpToolCall {
		t.activeToolCallID = reqID
	} else if op == pluginapi.OpUIAction {
		t.activeUIActionID = reqID
	}
	t.mu.Unlock()

	if op == pluginapi.OpToolCall {
		var tc pluginapi.ToolCall
		if err := json.Unmarshal(body, &tc); err == nil {
			tc.CallID = reqID
			if reencoded, merr := json.Marshal(tc); merr == nil {
				body = reencoded
			}
		}
	}

	env := pluginapi.Envelope{
		V:         pluginapi.ProtocolVersion,
		Kind:      pluginapi.KindRequest,
		ID:        reqID,
		Op:        op,
		TimeoutMs: timeoutMs,
		Body:      body,
	}
	enqErr := t.writer.enqueue(env, control)
	if enqErr != nil {
		t.mu.Lock()
		delete(t.pending, reqID)
		t.tombstones.add(reqID)
		if t.activeToolCallID == reqID {
			t.activeToolCallID = ""
		}
		if t.activeUIActionID == reqID {
			t.activeUIActionID = ""
		}
		t.mu.Unlock()
		t.sendReqMu.Unlock()
		return nil, false, toHostPluginErr(enqErr, pluginapi.CodeBusy)
	}
	t.sendReqMu.Unlock()

	timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
	defer timer.Stop()

	select {
	case resp := <-respCh:
		if resp.err != nil {
			return nil, false, resp.err
		}
		return resp.body, false, nil
	case <-t.closedCh:
		select {
		case resp := <-respCh:
			if resp.err != nil {
				return nil, false, resp.err
			}
			return resp.body, false, nil
		default:
			return nil, false, pluginapi.NewError(pluginapi.CodeProcessExited, "plugin process exited")
		}
	case <-ctx.Done():
		registered := t.handleLocalAbort(reqID, onCancelAck, onCancelTimeout)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, registered, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "plugin request deadline exceeded")
		}
		return nil, registered, pluginapi.NewError(pluginapi.CodeCancelled, "plugin request cancelled")
	case <-timer.C:
		registered := t.handleLocalAbort(reqID, onCancelAck, onCancelTimeout)
		return nil, registered, pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "plugin request timed out")
	}
}

// handleLocalAbort 将尚未终结的请求移入 tombstone 并登记 250ms 取消宽限。
// 仅当确实登记了 cancelGrace 回调时返回 true。
func (t *hostTransport) handleLocalAbort(reqID string, onCancelAck func(), onCancelTimeout func()) bool {
	registeredGrace := false
	t.mu.Lock()
	_, stillPending := t.pending[reqID]
	if stillPending {
		delete(t.pending, reqID)
		t.tombstones.add(reqID)
		if t.activeToolCallID == reqID {
			t.activeToolCallID = ""
		}
		if t.activeUIActionID == reqID {
			t.activeUIActionID = ""
		}
		if !t.closed && (onCancelAck != nil || onCancelTimeout != nil) {
			entry := &cancelGraceEntry{
				onAck:     onCancelAck,
				onTimeout: onCancelTimeout,
			}
			entry.timer = time.AfterFunc(t.cb.cancelGrace, func() {
				t.mu.Lock()
				cur, exists := t.cancelGraces[reqID]
				if exists && cur == entry {
					delete(t.cancelGraces, reqID)
				} else {
					exists = false
				}
				t.mu.Unlock()
				if exists && entry.onTimeout != nil {
					entry.onTimeout()
				}
			})
			t.cancelGraces[reqID] = entry
			registeredGrace = true
		}
	}
	t.mu.Unlock()

	if !stillPending {
		return false
	}
	// 非阻塞发送 cancel 通知，不因对端未读 stdin 卡住调用方。
	cancelBody, err := json.Marshal(pluginapi.CancelBody{RequestID: reqID})
	if err == nil {
		_ = t.writer.enqueue(pluginapi.Envelope{
			V:    pluginapi.ProtocolVersion,
			Kind: pluginapi.KindNotify,
			Op:   pluginapi.OpCancel,
			Body: cancelBody,
		}, true)
	}
	return registeredGrace
}

func toHostPluginErr(err error, fallback pluginapi.Code) *pluginapi.Error {
	if err == nil {
		return nil
	}
	var perr *pluginapi.Error
	if errors.As(err, &perr) {
		return perr
	}
	return pluginapi.NewError(fallback, fmt.Sprintf("%v", err))
}

func effectiveBudgetMs(ctx context.Context, capMs int) int {
	if capMs <= 0 || capMs > pluginapi.MaxTimeoutMs {
		capMs = pluginapi.MaxTimeoutMs
	}
	if ctx == nil {
		return capMs
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return capMs
	}
	rem := time.Until(dl)
	if rem <= 0 {
		return 0
	}
	remMs := int(rem / time.Millisecond)
	if remMs < pluginapi.MinTimeoutMs {
		remMs = pluginapi.MinTimeoutMs
	}
	if remMs < capMs {
		return remMs
	}
	return capMs
}
