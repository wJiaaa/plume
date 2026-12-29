// stdio_send_test.go 覆盖 StdioTransport.Send 在写管道阻塞时的 ctx 超时取消、关闭唤醒与进程退出边界。
package transport

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"
)

type blockingPipeWriter struct {
	pw          *io.PipeWriter
	enteredOnce sync.Once
	entered     chan struct{}
}

func (b *blockingPipeWriter) Write(p []byte) (int, error) {
	b.enteredOnce.Do(func() { close(b.entered) })
	return b.pw.Write(p)
}

func (b *blockingPipeWriter) Close() error {
	return b.pw.Close()
}

func TestStdioTransportSendRespectsContextTimeoutAndCloseWhileWriteBlocked(t *testing.T) {
	pr, pw := io.Pipe()
	bw := &blockingPipeWriter{
		pw:      pw,
		entered: make(chan struct{}),
	}
	t.Cleanup(func() {
		_ = pr.Close()
		_ = pw.Close()
	})

	tr := NewStdioTransport(StdioOptions{})
	tr.mu.Lock()
	tr.stdin = bw
	tr.mu.Unlock()

	// 1. 首个发送占用 writeSem 并阻塞在无读端消费的管道写操作上。
	firstErrCh := make(chan error, 1)
	go func() {
		firstErrCh <- tr.Send(context.Background(), Message{JSONRPC: "2.0", Method: "first"})
	}()

	select {
	case <-bw.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first Send to hold writeSem and block on pipe")
	}

	// 2. 第二个带短超时的 Send 必须在超时到达时立即返回 context.DeadlineExceeded，不死等写锁。
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer shortCancel()
	start := time.Now()
	err := tr.Send(shortCtx, Message{JSONRPC: "2.0", Method: "second"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while write blocked, got %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("second Send blocked past timeout budget: %v", elapsed)
	}

	// 3. 第三个等待写令牌的 Send 在 Close() 时必须立即收到 ErrClosed，无需等待首个阻塞写解除。
	thirdErrCh := make(chan error, 1)
	go func() {
		thirdErrCh <- tr.Send(context.Background(), Message{JSONRPC: "2.0", Method: "third"})
	}()
	parkTimer := time.NewTimer(25 * time.Millisecond)
	<-parkTimer.C

	if err := tr.Close(); err != nil {
		t.Fatalf("StdioTransport.Close failed: %v", err)
	}
	select {
	case thirdErr := <-thirdErrCh:
		if !errors.Is(thirdErr, ErrClosed) {
			t.Fatalf("expected ErrClosed for Send waiting on Close, got %v", thirdErr)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Send waiting for writeSem hung after Close()")
	}

	// 4. 释放底层阻塞管道，确认首个阻塞 Send 干净退出无协程泄漏。
	_ = pr.Close()
	select {
	case firstErr := <-firstErrCh:
		if firstErr == nil {
			t.Fatal("expected blocked first Send to fail after pipe closed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first blocked Send did not unwind after pipe closed")
	}
}

func TestStdioTransportProcessExitClosesClosedChAndUnblocksSend(t *testing.T) {
	tr := NewStdioTransport(StdioOptions{
		Command: os.Args[0],
		Args:    []string{"-test.run=^$"},
		BaseEnv: os.Environ(),
	})
	if err := tr.Start(context.Background(), nil, nil); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	select {
	case <-tr.closedCh:
	case <-time.After(5 * time.Second):
		_ = tr.Close()
		t.Fatal("timed out waiting for process exit to close closedCh")
	}

	if err := tr.Send(nil, Message{JSONRPC: "2.0", Method: "after-exit"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed on Send(nil, ...) after process exit, got %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("Close after process exit failed: %v", err)
	}
}
