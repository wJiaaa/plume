// clients_terminal.go 实现插件侧通用流式原生终端能力客户端（terminal.stream）与单流异步保序事件分发。
package pluginsdk

import (
	"context"
	"encoding/base64"
	"fmt"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

const maxPendingTerminalEventsPerStream = 256

// TerminalStreamClient 封装宿主通用流式原生终端能力（terminal.stream）与保序下行事件订阅。
type TerminalStreamClient struct {
	host      *Host
	callID    string
	sessionID string
}

func (c *TerminalStreamClient) call(ctx context.Context, action string, req, dst any) error {
	if c == nil || c.host == nil {
		return pluginapi.NewError(pluginapi.CodeProcessExited, "host transport is not initialized")
	}
	return c.host.callCapabilityJSON(ctx, pluginapi.CapTerminalStream, action, c.callID, c.sessionID, req, dst)
}

// Open 在宿主侧登记并打开一条归属当前插件实例的逻辑终端流。
func (c *TerminalStreamClient) Open(ctx context.Context, req pluginapi.TerminalStreamOpenRequest) error {
	if !pluginapi.IsValidTerminalStreamID(req.StreamID) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid terminal streamId")
	}
	return c.call(ctx, "open", req, nil)
}

// WriteOutput 将原始终端输出字节块 Base64 编码后推送至宿主原生终端（单块 <= 180 KiB）。
func (c *TerminalStreamClient) WriteOutput(ctx context.Context, streamID string, data []byte) error {
	if !pluginapi.IsValidTerminalStreamID(streamID) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid terminal streamId")
	}
	if len(data) > pluginapi.MaxTerminalChunkBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("terminal.stream output chunk exceeds %d bytes", pluginapi.MaxTerminalChunkBytes))
	}
	req := pluginapi.TerminalStreamWriteRequest{
		StreamID:   streamID,
		DataBase64: base64.StdEncoding.EncodeToString(data),
	}
	return c.call(ctx, "write_output", req, nil)
}

// Close 主动结束指定逻辑终端流并向宿主上报退出码与结束原因。
func (c *TerminalStreamClient) Close(ctx context.Context, streamID string, exitCode int, reason string) error {
	if !pluginapi.IsValidTerminalStreamID(streamID) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid terminal streamId")
	}
	req := pluginapi.TerminalStreamCloseRequest{
		StreamID: streamID,
		ExitCode: exitCode,
		Reason:   reason,
	}
	return c.call(ctx, "close", req, nil)
}

// OnEvent 为指定 streamId 注册异步保序的 terminal.stream_event 监听器，返回幂等注销函数。
func (c *TerminalStreamClient) OnEvent(streamID string, fn func(pluginapi.TerminalStreamEvent)) func() {
	if c == nil || c.host == nil || c.host.peer == nil || !pluginapi.IsValidTerminalStreamID(streamID) || fn == nil {
		return func() {}
	}
	return c.host.peer.termStreams.subscribe(streamID, fn)
}

type termStreamBucket struct {
	listeners map[uint64]func(pluginapi.TerminalStreamEvent)
	pending   []pluginapi.TerminalStreamEvent
	draining  bool
}

type terminalStreamState struct {
	mu           sync.Mutex
	closed       bool
	stopCh       <-chan struct{}
	wg           *sync.WaitGroup
	nextListener uint64
	buckets      map[string]*termStreamBucket
}

func newTerminalStreamState() *terminalStreamState {
	return &terminalStreamState{
		buckets: make(map[string]*termStreamBucket),
	}
}

func (st *terminalStreamState) bindLifecycle(stopCh <-chan struct{}, wg *sync.WaitGroup) {
	st.mu.Lock()
	st.stopCh = stopCh
	st.wg = wg
	st.mu.Unlock()
}

func (st *terminalStreamState) close() {
	st.mu.Lock()
	st.closed = true
	clear(st.buckets)
	st.mu.Unlock()
}

func (st *terminalStreamState) isStopped() bool {
	if st.stopCh == nil {
		return false
	}
	select {
	case <-st.stopCh:
		return true
	default:
		return false
	}
}

func (st *terminalStreamState) subscribe(streamID string, fn func(pluginapi.TerminalStreamEvent)) func() {
	st.mu.Lock()
	if st.closed || st.isStopped() {
		st.mu.Unlock()
		return func() {}
	}
	st.nextListener++
	id := st.nextListener
	b := st.buckets[streamID]
	if b == nil {
		b = &termStreamBucket{listeners: make(map[uint64]func(pluginapi.TerminalStreamEvent))}
		st.buckets[streamID] = b
	}
	b.listeners[id] = fn
	st.startDrainLocked(streamID, b)
	st.mu.Unlock()

	return func() {
		st.mu.Lock()
		if cur := st.buckets[streamID]; cur != nil {
			delete(cur.listeners, id)
			if len(cur.listeners) == 0 && !cur.draining {
				cur.pending = nil
				delete(st.buckets, streamID)
			}
		}
		st.mu.Unlock()
	}
}

func (st *terminalStreamState) dispatch(ev pluginapi.TerminalStreamEvent) {
	st.mu.Lock()
	if st.closed || st.isStopped() {
		st.mu.Unlock()
		return
	}
	b := st.buckets[ev.StreamID]
	if b == nil {
		b = &termStreamBucket{listeners: make(map[uint64]func(pluginapi.TerminalStreamEvent))}
		st.buckets[ev.StreamID] = b
	}
	if len(b.pending) >= maxPendingTerminalEventsPerStream {
		// 仅对最旧事件做有界丢弃，优先保留最新键盘输入/窗口尺寸变更与 detach，避免阻塞读循环。
		copy(b.pending, b.pending[1:])
		b.pending[len(b.pending)-1] = ev
	} else {
		b.pending = append(b.pending, ev)
	}
	st.startDrainLocked(ev.StreamID, b)
	st.mu.Unlock()
}

func (st *terminalStreamState) startDrainLocked(streamID string, b *termStreamBucket) {
	if st.closed || st.isStopped() || b.draining || len(b.pending) == 0 || len(b.listeners) == 0 {
		return
	}
	b.draining = true
	if st.wg != nil {
		st.wg.Add(1)
	}
	go st.drainBucket(streamID, b)
}

func (st *terminalStreamState) drainBucket(streamID string, b *termStreamBucket) {
	if st.wg != nil {
		defer st.wg.Done()
	}
	for {
		st.mu.Lock()
		if st.closed || st.isStopped() || len(b.pending) == 0 || len(b.listeners) == 0 {
			b.draining = false
			if len(b.listeners) == 0 && len(b.pending) == 0 {
				if cur := st.buckets[streamID]; cur == b {
					delete(st.buckets, streamID)
				}
			}
			st.mu.Unlock()
			return
		}
		ev := b.pending[0]
		b.pending = b.pending[1:]
		cbs := make([]func(pluginapi.TerminalStreamEvent), 0, len(b.listeners))
		for _, fn := range b.listeners {
			cbs = append(cbs, fn)
		}
		st.mu.Unlock()

		for _, fn := range cbs {
			fn(ev)
		}
	}
}
