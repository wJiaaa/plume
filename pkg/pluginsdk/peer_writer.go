// peer_writer.go 实现四通道归类、调用上下文作用域、tombstone 环形表与有界严格 FIFO 出站写队列。
package pluginsdk

import (
	"context"
	"encoding/json"
	"io"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const (
	maxWriterFrames           = 128
	maxWriterBytes            = 4 * 1024 * 1024 // 4 MiB
	reservedControlFrames     = 32
	reservedControlBytes      = 1024 * 1024 // 1 MiB
	maxNormalWriterFrames     = maxWriterFrames - reservedControlFrames
	maxNormalWriterBytes      = maxWriterBytes - reservedControlBytes
	maxOutboundInflight       = 64
	tombstoneCapacity         = 128
	defaultCapabilityBudget   = 10000
	defaultHumanRequestBudget = pluginapi.MaxTimeoutMs

	defaultSyncHookConcurrency = 4
	defaultUIEventConcurrency  = 8
	maxControlHandlers         = 32
)

type channelKind int

const (
	channelControl channelKind = iota
	channelTool
	channelSyncHook
	channelUIEvent
)

func (c channelKind) busyMessage() string {
	switch c {
	case channelTool:
		return "tool channel concurrency limit reached"
	case channelSyncHook:
		return "sync hook channel concurrency limit reached"
	case channelUIEvent:
		return "ui/event channel concurrency limit reached"
	default:
		return "control channel is busy"
	}
}

func requestChannel(op pluginapi.Op) (channelKind, bool) {
	switch op {
	case pluginapi.OpToolCall, pluginapi.OpCommandExec, pluginapi.OpEngineTurnStart:
		return channelTool, true
	case pluginapi.OpHookIntercept, pluginapi.OpMentionQuery, pluginapi.OpCommandList,
		pluginapi.OpProviderList, pluginapi.OpProviderSave, pluginapi.OpProviderRemove, pluginapi.OpProviderFailed,
		pluginapi.OpEngineModels, pluginapi.OpEngineTurnSteer:
		return channelSyncHook, true
	case pluginapi.OpUIMount, pluginapi.OpUIUnmount, pluginapi.OpUIRPC, pluginapi.OpUIAction,
		pluginapi.OpServiceCall, pluginapi.OpResourceList, pluginapi.OpResourceRead, pluginapi.OpHookEvent:
		return channelUIEvent, true
	default:
		return 0, false
	}
}

func inboundNotifyChannel(op pluginapi.Op) (channelKind, bool) {
	switch op {
	case pluginapi.OpStateSync:
		return channelControl, true
	case pluginapi.OpHookEvent, pluginapi.OpSessionEvent, pluginapi.OpUIMount, pluginapi.OpUIUnmount:
		return channelUIEvent, true
	default:
		return 0, false
	}
}

type callScopeKey struct{}

type callScope struct {
	requestID string
	callID    string
	sessionID string
	surfaceID string
	slotID    string
	active    atomic.Bool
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

// boundedWriter 是唯一串行写协程，维护严格单一 FIFO（<=128 帧且 <=4 MiB）。
// 控制帧享有独立的预留容量预算（32 帧 / 1 MiB），绝不重排已入队帧的落线顺序。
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

type activeTurnEntry struct {
	engineID string
	cancel   context.CancelFunc
}

type engineProcState struct {
	mu            sync.Mutex
	activeTurns   map[string]activeTurnEntry
	nextListener  uint64
	procListeners map[string]map[uint64]func(pluginapi.ProcessStdioEvent)
}

func newEngineProcState() *engineProcState {
	return &engineProcState{
		activeTurns:   make(map[string]activeTurnEntry),
		procListeners: make(map[string]map[uint64]func(pluginapi.ProcessStdioEvent)),
	}
}

func (st *engineProcState) registerTurn(turnID, engineID string, cancel context.CancelFunc) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, exists := st.activeTurns[turnID]; exists {
		return false
	}
	st.activeTurns[turnID] = activeTurnEntry{engineID: engineID, cancel: cancel}
	return true
}

func (st *engineProcState) unregisterTurn(turnID string) {
	st.mu.Lock()
	delete(st.activeTurns, turnID)
	st.mu.Unlock()
}

func (st *engineProcState) cancelTurn(turnID string) (string, bool) {
	st.mu.Lock()
	entry, ok := st.activeTurns[turnID]
	st.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
	}
	return entry.engineID, ok
}

func (st *engineProcState) subscribeProc(procID string, fn func(pluginapi.ProcessStdioEvent)) func() {
	st.mu.Lock()
	st.nextListener++
	id := st.nextListener
	bucket := st.procListeners[procID]
	if bucket == nil {
		bucket = make(map[uint64]func(pluginapi.ProcessStdioEvent))
		st.procListeners[procID] = bucket
	}
	bucket[id] = fn
	st.mu.Unlock()

	return func() {
		st.mu.Lock()
		if cur := st.procListeners[procID]; cur != nil {
			delete(cur, id)
			if len(cur) == 0 {
				delete(st.procListeners, procID)
			}
		}
		st.mu.Unlock()
	}
}

func (st *engineProcState) dispatchProcEvent(ev pluginapi.ProcessStdioEvent) {
	st.mu.Lock()
	bucket := st.procListeners[ev.ProcID]
	if len(bucket) == 0 {
		st.mu.Unlock()
		return
	}
	ids := make([]uint64, 0, len(bucket))
	for id := range bucket {
		ids = append(ids, id)
	}
	if len(ids) > 1 {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	}
	fns := make([]func(pluginapi.ProcessStdioEvent), len(ids))
	for i, id := range ids {
		fns[i] = bucket[id]
	}
	st.mu.Unlock()

	for _, fn := range fns {
		func() {
			defer func() { _ = recover() }()
			fn(ev)
		}()
	}
}

func (p *peer) handleProcessStdioEvent(env pluginapi.Envelope, draining bool) error {
	ev, err := pluginapi.DecodeProcessStdioEvent(env.Body)
	if err != nil {
		return err
	}
	if !draining {
		p.v21.dispatchProcEvent(ev)
	}
	return nil
}
