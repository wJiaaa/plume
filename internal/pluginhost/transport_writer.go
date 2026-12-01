// 宿主侧有界 FIFO 帧写出队列与请求 ID tombstone 环形表。
package pluginhost

import (
	"io"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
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
