// 插件端调用上下文作用域、tombstone 环形表与有界严格 FIFO 出站写队列。
package pluginsdk

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"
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
