// terminal_stream.go 实现通用流式原生终端能力网关（terminal.stream）：
// 维护 (pluginID, instanceGen, streamID) 隔离配额、单流 256 KiB 有界流控窗口与双向输入/resize/detach 转发。
package capext

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

// TerminalStreamConfig 配置通用流式终端网关的下行事件发射与流关闭回调。
type TerminalStreamConfig struct {
	OnInstanceEvent func(pluginID string, instanceGen uint64, ev pluginapi.TerminalStreamEvent)
	OnStreamClosed  func(pluginID, streamID string)
}

// TerminalStreamKey 唯一标识一条归属某插件逻辑终端流的索引键。
type TerminalStreamKey struct {
	PluginID string
	StreamID string
}

// TerminalStreamConn 抽象面向宿主原生终端控件（pluginui.TerminalConn）的单条双向流句柄。
type TerminalStreamConn interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

// TerminalStreamManager 管理全部活跃插件逻辑终端流（配额：单插件 16 / 全宿主 32，单流输出缓冲上限 256 KiB）。
type TerminalStreamManager struct {
	onEvent  func(pluginID string, instanceGen uint64, ev pluginapi.TerminalStreamEvent)
	onClosed func(pluginID, streamID string)

	mu            sync.RWMutex
	closed        bool
	streams       map[TerminalStreamKey]*terminalStream
	countByPlugin map[string]int
}

// NewTerminalStreamManager 构造通用流式终端网关管理器。
func NewTerminalStreamManager(cfg TerminalStreamConfig) *TerminalStreamManager {
	return &TerminalStreamManager{
		onEvent:       cfg.OnInstanceEvent,
		onClosed:      cfg.OnStreamClosed,
		streams:       make(map[TerminalStreamKey]*terminalStream),
		countByPlugin: make(map[string]int),
	}
}

type terminalStream struct {
	mgr         *TerminalStreamManager
	key         TerminalStreamKey
	instanceGen uint64
	title       string
	cols        int
	rows        int

	mu          sync.Mutex
	cond        *sync.Cond
	buf         bytes.Buffer
	queuedBytes int
	closed      bool
	exitCode    int
	reason      string
	closeOnce   sync.Once
	overflowed  atomic.Bool
}

// HandleCapability 实现 capgate.Handler，按 (pluginID, instanceGen) 分发 terminal.stream 的 open/write_output/close。
func (m *TerminalStreamManager) HandleCapability(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if m == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "terminal.stream manager unavailable")
	}
	pid := strings.TrimSpace(req.Caller.PluginID)
	if pid == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "missing caller pluginId")
	}
	switch strings.TrimSpace(req.Action) {
	case "open":
		return m.handleOpen(pid, req.Caller.InstanceGen, req.Payload)
	case "write_output":
		return m.handleWriteOutput(ctx, pid, req.Caller.InstanceGen, req.Payload)
	case "close":
		return m.handleClose(pid, req.Caller.InstanceGen, req.Payload)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unknown terminal.stream action")
	}
}

func (m *TerminalStreamManager) handleOpen(pluginID string, instanceGen uint64, raw json.RawMessage) (json.RawMessage, error) {
	var in pluginapi.TerminalStreamOpenRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid terminal.stream open payload")
	}
	sid := strings.TrimSpace(in.StreamID)
	if !pluginapi.IsValidTerminalStreamID(sid) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid streamId")
	}
	cols, rows := in.Cols, in.Rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	key := TerminalStreamKey{PluginID: pluginID, StreamID: sid}

	var replaced *terminalStream
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeProcessExited, "terminal.stream manager closed")
	}
	if existing, ok := m.streams[key]; ok {
		if existing.instanceGen != instanceGen {
			m.mu.Unlock()
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "streamId owned by another instance generation")
		}
		replaced = existing
		delete(m.streams, key)
		m.decPluginCountLocked(pluginID)
	}
	if len(m.streams) >= pluginapi.MaxTerminalsGlobal {
		m.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeBusy, "global terminal stream quota exceeded")
	}
	if m.countByPlugin[pluginID] >= pluginapi.MaxTerminalsPerPlugin {
		m.mu.Unlock()
		return nil, pluginapi.NewError(pluginapi.CodeBusy, "per-plugin terminal stream quota exceeded")
	}
	st := &terminalStream{
		mgr:         m,
		key:         key,
		instanceGen: instanceGen,
		title:       strings.TrimSpace(in.Title),
		cols:        cols,
		rows:        rows,
	}
	st.cond = sync.NewCond(&st.mu)
	m.streams[key] = st
	m.countByPlugin[pluginID]++
	m.mu.Unlock()

	if replaced != nil {
		replaced.closeInternal(0, "replaced", false)
	}
	return json.Marshal(map[string]any{"streamId": sid, "cols": cols, "rows": rows})
}

func (m *TerminalStreamManager) handleWriteOutput(ctx context.Context, pluginID string, instanceGen uint64, raw json.RawMessage) (json.RawMessage, error) {
	var in pluginapi.TerminalStreamWriteRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid terminal.stream write_output payload")
	}
	sid := strings.TrimSpace(in.StreamID)
	if !pluginapi.IsValidTerminalStreamID(sid) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid streamId")
	}
	data, err := base64.StdEncoding.DecodeString(in.DataBase64)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid base64 data for terminal.stream write_output")
	}
	if len(data) > pluginapi.MaxTerminalChunkBytes {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "terminal.stream output chunk exceeds 180 KiB limit")
	}
	st, err := m.lookupOwned(pluginID, instanceGen, sid)
	if err != nil {
		return nil, err
	}
	if len(data) > 0 {
		if err := st.enqueueOutput(ctx, data); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{"written": len(data), "overflowed": st.overflowed.Load()})
}

func (m *TerminalStreamManager) handleClose(pluginID string, instanceGen uint64, raw json.RawMessage) (json.RawMessage, error) {
	var in pluginapi.TerminalStreamCloseRequest
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid terminal.stream close payload")
	}
	sid := strings.TrimSpace(in.StreamID)
	if !pluginapi.IsValidTerminalStreamID(sid) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid streamId")
	}
	st, err := m.lookupOwned(pluginID, instanceGen, sid)
	if err != nil {
		return nil, err
	}
	st.closeInternal(in.ExitCode, strings.TrimSpace(in.Reason), true)
	return json.Marshal(map[string]any{"closed": true})
}

func (m *TerminalStreamManager) lookupOwned(pluginID string, instanceGen uint64, streamID string) (*terminalStream, error) {
	key := TerminalStreamKey{PluginID: pluginID, StreamID: streamID}
	m.mu.RLock()
	st, ok := m.streams[key]
	m.mu.RUnlock()
	if !ok || st == nil {
		return nil, pluginapi.NewError(pluginapi.CodeNotFound, "terminal stream not found")
	}
	if instanceGen > 0 && st.instanceGen > 0 && st.instanceGen != instanceGen {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "streamId belongs to another instance generation")
	}
	return st, nil
}

// LookupStream 按 pluginID 与 streamID 查询归属当前插件的活跃终端流连接；跨插件查询一律返回 false。
func (m *TerminalStreamManager) LookupStream(pluginID, streamID string) (TerminalStreamConn, bool) {
	if m == nil {
		return nil, false
	}
	pid := strings.TrimSpace(pluginID)
	sid := strings.TrimSpace(streamID)
	if pid == "" || sid == "" {
		return nil, false
	}
	m.mu.RLock()
	st, ok := m.streams[TerminalStreamKey{PluginID: pid, StreamID: sid}]
	m.mu.RUnlock()
	if !ok || st == nil {
		return nil, false
	}
	st.mu.Lock()
	closed := st.closed
	st.mu.Unlock()
	if closed {
		return nil, false
	}
	return st, true
}

// CloseInstance 在插件指定实例代际停止时原子关闭该代际名下全部终端流。
func (m *TerminalStreamManager) CloseInstance(pluginID string, instanceGen uint64) {
	if m == nil || instanceGen == 0 {
		return
	}
	pid := strings.TrimSpace(pluginID)
	var victims []*terminalStream
	m.mu.Lock()
	for k, st := range m.streams {
		if k.PluginID == pid && st.instanceGen == instanceGen {
			victims = append(victims, st)
			delete(m.streams, k)
			m.decPluginCountLocked(k.PluginID)
		}
	}
	m.mu.Unlock()
	for _, st := range victims {
		st.closeInternal(0, "instance_stopped", false)
	}
}

// ClosePlugin 在插件停用或卸载时原子关闭该插件名下全部终端流。
func (m *TerminalStreamManager) ClosePlugin(pluginID string) {
	if m == nil {
		return
	}
	pid := strings.TrimSpace(pluginID)
	var victims []*terminalStream
	m.mu.Lock()
	for k, st := range m.streams {
		if k.PluginID == pid {
			victims = append(victims, st)
			delete(m.streams, k)
			m.decPluginCountLocked(k.PluginID)
		}
	}
	m.mu.Unlock()
	for _, st := range victims {
		st.closeInternal(0, "plugin_stopped", false)
	}
}

// CloseAll 关闭全部活跃终端流并阻止后续新流开启。
func (m *TerminalStreamManager) CloseAll() {
	if m == nil {
		return
	}
	var victims []*terminalStream
	m.mu.Lock()
	m.closed = true
	for k, st := range m.streams {
		victims = append(victims, st)
		delete(m.streams, k)
	}
	clear(m.countByPlugin)
	m.mu.Unlock()
	for _, st := range victims {
		st.closeInternal(0, "host_closed", false)
	}
}

func (m *TerminalStreamManager) decPluginCountLocked(pluginID string) {
	if n := m.countByPlugin[pluginID]; n <= 1 {
		delete(m.countByPlugin, pluginID)
	} else {
		m.countByPlugin[pluginID] = n - 1
	}
}

func (m *TerminalStreamManager) removeStream(key TerminalStreamKey, target *terminalStream) {
	m.mu.Lock()
	if cur, ok := m.streams[key]; ok && cur == target {
		delete(m.streams, key)
		m.decPluginCountLocked(key.PluginID)
	}
	m.mu.Unlock()
}

// enqueueOutput 将插件输出写入单流 256 KiB 有界缓冲区；超出高水位时仅阻塞本流并响应 ctx 取消，绝不阻塞主控 JSON-RPC 通道。
func (st *terminalStream) enqueueOutput(ctx context.Context, data []byte) error {
	var stopCancel func() bool
	if ctx != nil && ctx.Done() != nil {
		stopCancel = context.AfterFunc(ctx, func() {
			st.mu.Lock()
			st.cond.Broadcast()
			st.mu.Unlock()
		})
		defer stopCancel()
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	for offset := 0; offset < len(data); {
		if st.closed {
			return pluginapi.NewError(pluginapi.CodeProcessExited, "terminal stream closed")
		}
		if ctx != nil && ctx.Err() != nil {
			st.overflowed.Store(true)
			return capgate.ContextError(ctx)
		}
		avail := pluginapi.MaxTerminalWindowBytes - st.queuedBytes
		if avail <= 0 {
			st.cond.Wait()
			continue
		}
		chunk := data[offset:]
		if len(chunk) > avail {
			chunk = chunk[:avail]
		}
		st.buf.Write(chunk)
		st.queuedBytes += len(chunk)
		offset += len(chunk)
		st.cond.Broadcast()
	}
	return nil
}

// Read 从单流缓冲区读取终端输出供宿主 *terminal.Terminal 消费，并在释放窗口空间后立即唤醒等待中的写入协程。
func (st *terminalStream) Read(p []byte) (int, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for st.queuedBytes == 0 && !st.closed {
		st.cond.Wait()
	}
	if st.queuedBytes == 0 {
		return 0, io.EOF
	}
	n, err := st.buf.Read(p)
	st.queuedBytes -= n
	if st.queuedBytes == 0 {
		// 及时复位缓冲底层容量，避免单次大突发后长期驻留多余内存。
		st.buf.Reset()
	}
	st.cond.Broadcast()
	return n, err
}

// Write 将宿主终端控件的键盘输入经 terminal.stream_event("input") 异步推送给插件后端。
func (st *terminalStream) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	st.mu.Lock()
	closed := st.closed
	st.mu.Unlock()
	if closed {
		return 0, io.ErrClosedPipe
	}
	if st.mgr.onEvent != nil {
		for off := 0; off < len(p); off += pluginapi.MaxTerminalChunkBytes {
			end := min(off+pluginapi.MaxTerminalChunkBytes, len(p))
			st.mgr.onEvent(st.key.PluginID, st.instanceGen, pluginapi.TerminalStreamEvent{
				StreamID:   st.key.StreamID,
				Kind:       "input",
				DataBase64: base64.StdEncoding.EncodeToString(p[off:end]),
			})
		}
	}
	return len(p), nil
}

// Resize 将宿主终端窗口尺寸变更经 terminal.stream_event("resize") 推送给插件后端。
func (st *terminalStream) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return errors.New("invalid terminal size")
	}
	st.mu.Lock()
	closed := st.closed
	if !closed {
		st.cols = cols
		st.rows = rows
	}
	st.mu.Unlock()
	if closed {
		return io.ErrClosedPipe
	}
	if st.mgr.onEvent != nil {
		st.mgr.onEvent(st.key.PluginID, st.instanceGen, pluginapi.TerminalStreamEvent{
			StreamID: st.key.StreamID,
			Kind:     "resize",
			Cols:     cols,
			Rows:     rows,
		})
	}
	return nil
}

// Close 关闭宿主终端视图连接并通知插件 detach（注意：不关闭后台未显式结束的远端流？
// 切标签保活由 pluginui.Manager 常驻 *terminal.Terminal 负责，真正调到 Close 意味着终端被释放）。
func (st *terminalStream) Close() error {
	st.closeInternal(0, "detached", true)
	return nil
}

func (st *terminalStream) closeInternal(exitCode int, reason string, notifyDetach bool) {
	st.closeOnce.Do(func() {
		st.mu.Lock()
		st.closed = true
		st.exitCode = exitCode
		st.reason = reason
		st.cond.Broadcast()
		st.mu.Unlock()

		st.mgr.removeStream(st.key, st)
		if notifyDetach && st.mgr.onEvent != nil {
			st.mgr.onEvent(st.key.PluginID, st.instanceGen, pluginapi.TerminalStreamEvent{
				StreamID: st.key.StreamID,
				Kind:     "detach",
			})
		}
		if st.mgr.onClosed != nil {
			st.mgr.onClosed(st.key.PluginID, st.key.StreamID)
		}
	})
}
