// 宿主侧 stdio 线协议连接状态、stdout/stderr 读循环与终态故障结算。
package pluginhost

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
)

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
	closeProtoFault  bool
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
		// 子进程写完坏帧后立刻退出时 stdin 写端可能先遇到 EPIPE；
		// 先有界等待 readStdoutLoop 排空 stdout 并结算精确协议错，避免提前覆盖为 process_exited。
		go func() {
			drainTimer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-t.readDone:
			case <-t.closedCh:
			case <-drainTimer.C:
			}
			drainTimer.Stop()
			t.fail(err, false)
		}()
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

func (t *hostTransport) terminalErrLocked() *pluginapi.Error {
	if t.closeProtoFault {
		return pluginapi.NewError(pluginapi.CodeProtocolError, "plugin protocol violation")
	}
	return pluginapi.NewError(pluginapi.CodeProcessExited, "plugin process exited")
}

func (t *hostTransport) terminalErr() *pluginapi.Error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.terminalErrLocked()
}

func (t *hostTransport) fail(err error, protocolFault bool) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.closeErr = err
	t.closeProtoFault = protocolFault
	close(t.closedCh)

	exitErr := t.terminalErrLocked()
	for id, ch := range t.pending {
		delete(t.pending, id)
		t.tombstones.add(id)
		ch <- hostCallResult{err: exitErr}
	}
	var acks []func()
	for id, entry := range t.cancelGraces {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(t.cancelGraces, id)
		if entry.onAck != nil {
			acks = append(acks, entry.onAck)
		}
	}
	for id, cancel := range t.inboundCaps {
		delete(t.inboundCaps, id)
		cancel()
	}
	t.activeToolCallID = ""
	t.activeUIActionID = ""
	t.mu.Unlock()

	// 在释放 transport.mu (L4) 后再触发取消确认回调，严格遵守 L1->L2->L3->L4 锁序防 ABBA 死锁。
	for _, ack := range acks {
		ack()
	}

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
	var acks []func()
	for id, entry := range t.cancelGraces {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(t.cancelGraces, id)
		if entry.onAck != nil {
			acks = append(acks, entry.onAck)
		}
	}
	for id, cancel := range t.inboundCaps {
		delete(t.inboundCaps, id)
		cancel()
	}
	t.activeToolCallID = ""
	t.activeUIActionID = ""
	t.mu.Unlock()

	// 在释放 transport.mu (L4) 后再触发取消确认回调，严格遵守 L1->L2->L3->L4 锁序防 ABBA 死锁。
	for _, ack := range acks {
		ack()
	}

	t.writer.close()
	if t.stdout != nil {
		_ = t.stdout.Close()
	}
	if t.stderr != nil {
		_ = t.stderr.Close()
	}
}
