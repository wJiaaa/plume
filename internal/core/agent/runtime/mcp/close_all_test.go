// close_all_test.go 覆盖 Manager.CloseAll 的并发槽位关闭、错误汇总、后台协程超时兜底与重复进入预算边界。
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
)

type slowCloseTransport struct {
	mu           sync.Mutex
	onMsg        func(transport.Message)
	onClose      func(error)
	closeDelay   time.Duration
	releaseClose <-chan struct{}
	closeEntered chan struct{}
	closeExited  chan struct{}
	closeErr     error
	closedCount  *atomic.Int32
	closeOnce    sync.Once
}

func (s *slowCloseTransport) Start(_ context.Context, onMsg func(transport.Message), onClose func(error)) error {
	s.mu.Lock()
	s.onMsg = onMsg
	s.onClose = onClose
	s.mu.Unlock()
	return nil
}

func (s *slowCloseTransport) Send(_ context.Context, msg transport.Message) error {
	s.mu.Lock()
	onMsg := s.onMsg
	s.mu.Unlock()
	if onMsg == nil {
		return nil
	}
	switch msg.Method {
	case "initialize":
		res, _ := json.Marshal(map[string]any{
			"protocolVersion": transport.ProtocolVersionLatest,
			"capabilities":    map[string]any{"tools": map[string]any{}},
		})
		onMsg(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
	case "tools/list":
		res, _ := json.Marshal(map[string]any{
			"tools": []map[string]any{{"name": "ping", "description": "ping"}},
		})
		onMsg(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
	}
	return nil
}

func (s *slowCloseTransport) Close() error {
	var err error
	s.closeOnce.Do(func() {
		if s.closeEntered != nil {
			close(s.closeEntered)
		}
		if s.closeExited != nil {
			defer close(s.closeExited)
		}
		if s.releaseClose != nil {
			<-s.releaseClose
		} else if s.closeDelay > 0 {
			timer := time.NewTimer(s.closeDelay)
			<-timer.C
		}
		if s.closedCount != nil {
			s.closedCount.Add(1)
		}
		err = s.closeErr
	})
	return err
}

func waitManagerCond(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		<-ticker.C
	}
}

func TestManagerCloseAllClosesSlotsConcurrentlyAndJoinsErrors(t *testing.T) {
	const slotDelay = 200 * time.Millisecond
	errSlowA := errors.New("close slow-a failed")
	errSlowB := errors.New("close slow-b failed")

	var closedCount atomic.Int32
	mgr := NewManager(ManagerOptions{
		DataDir:        t.TempDir(),
		ConnectTimeout: 3 * time.Second,
		EnvProvider:    func() []string { return nil },
		TransportFactory: func(srv store.ServerConfig, _ []string, _ []string, _ func(string), _ *oauth.Authorizer) (transport.Transport, error) {
			var cerr error
			switch srv.ID {
			case "slow-a":
				cerr = errSlowA
			case "slow-b":
				cerr = errSlowB
			}
			return &slowCloseTransport{
				closeDelay:  slotDelay,
				closeErr:    cerr,
				closedCount: &closedCount,
			}, nil
		},
	})

	servers := []ServerConfig{
		{ID: "slow-a", Name: "slow-a", Transport: TransportStdio, Command: "mock", Enabled: true},
		{ID: "slow-b", Name: "slow-b", Transport: TransportStdio, Command: "mock", Enabled: true},
		{ID: "slow-c", Name: "slow-c", Transport: TransportStdio, Command: "mock", Enabled: true},
	}
	mgr.Sync(servers, false)
	waitManagerCond(t, 3*time.Second, func() bool {
		for _, srv := range servers {
			if mgr.Status(srv).State != StateConnected {
				return false
			}
		}
		return true
	}, "all three slow servers connected")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	start := time.Now()
	err := mgr.CloseAll(ctx)
	elapsed := time.Since(start)

	if closedCount.Load() != 3 {
		t.Fatalf("expected all 3 slots closed, got %d", closedCount.Load())
	}
	if elapsed >= 450*time.Millisecond {
		t.Fatalf("expected concurrent slot close (~%v, << 3x serial), took %v", slotDelay, elapsed)
	}
	if !errors.Is(err, errSlowA) || !errors.Is(err, errSlowB) {
		t.Fatalf("expected joined close errors (%v and %v), got %v", errSlowA, errSlowB, err)
	}
}

func TestManagerCloseAllReturnsDeadlineWhenBackgroundStuck(t *testing.T) {
	mgr := NewManager(ManagerOptions{
		DataDir:     t.TempDir(),
		EnvProvider: func() []string { return nil },
	})

	bgStarted := make(chan struct{})
	releaseBG := make(chan struct{})
	bgExited := make(chan struct{})
	var releaseOnce sync.Once
	unlockBG := func() {
		releaseOnce.Do(func() { close(releaseBG) })
	}
	t.Cleanup(func() {
		unlockBG()
		<-bgExited
	})

	if !mgr.goBackground(func() {
		close(bgStarted)
		<-releaseBG
		close(bgExited)
	}) {
		t.Fatal("expected goBackground to accept task before CloseAll")
	}
	<-bgStarted

	// 首次 CloseAll 在后台协程卡住时必须按 ctx 超时及时返回，绝不死等。
	ctx1, cancel1 := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel1()
	start1 := time.Now()
	err1 := mgr.CloseAll(ctx1)
	if !errors.Is(err1, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on first CloseAll, got %v", err1)
	}
	if elapsed := time.Since(start1); elapsed >= 500*time.Millisecond {
		t.Fatalf("first CloseAll exceeded deadline budget: %v", elapsed)
	}

	// 已 m.closed 重复进入路径同样受 ctx 预算约束。
	ctx2, cancel2 := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel2()
	start2 := time.Now()
	err2 := mgr.CloseAll(ctx2)
	if !errors.Is(err2, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on duplicate CloseAll, got %v", err2)
	}
	if elapsed := time.Since(start2); elapsed >= 500*time.Millisecond {
		t.Fatalf("duplicate CloseAll exceeded deadline budget: %v", elapsed)
	}

	// 释放后台协程后，传入 nil ctx 走 6s 兜底路径应正常归零返回 nil。
	unlockBG()
	<-bgExited
	if err := mgr.CloseAll(nil); err != nil {
		t.Fatalf("expected nil after background goroutine exited, got %v", err)
	}
}

func TestManagerCloseAllReturnsDeadlineAndPartialErrorsWhenSlotHangs(t *testing.T) {
	errFast := errors.New("fast slot close error")
	releaseHung := make(chan struct{})
	hungEntered := make(chan struct{})
	hungExited := make(chan struct{})
	var releaseOnce sync.Once
	unlockHung := func() {
		releaseOnce.Do(func() { close(releaseHung) })
	}
	t.Cleanup(func() {
		unlockHung()
		select {
		case <-hungExited:
		case <-time.After(2 * time.Second):
		}
	})

	mgr := NewManager(ManagerOptions{
		DataDir:        t.TempDir(),
		ConnectTimeout: 3 * time.Second,
		EnvProvider:    func() []string { return nil },
		TransportFactory: func(srv store.ServerConfig, _ []string, _ []string, _ func(string), _ *oauth.Authorizer) (transport.Transport, error) {
			if srv.ID == "hung" {
				return &slowCloseTransport{
					releaseClose: releaseHung,
					closeEntered: hungEntered,
					closeExited:  hungExited,
				}, nil
			}
			return &slowCloseTransport{closeErr: errFast}, nil
		},
	})

	servers := []ServerConfig{
		{ID: "hung", Name: "hung", Transport: TransportStdio, Command: "mock", Enabled: true},
		{ID: "fast", Name: "fast", Transport: TransportStdio, Command: "mock", Enabled: true},
	}
	mgr.Sync(servers, false)
	waitManagerCond(t, 3*time.Second, func() bool {
		return mgr.Status(servers[0]).State == StateConnected && mgr.Status(servers[1]).State == StateConnected
	}, "hung and fast servers connected")

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := mgr.CloseAll(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded when slot close hangs, got %v", err)
	}
	if !errors.Is(err, errFast) {
		t.Fatalf("expected fast slot close error preserved alongside deadline, got %v", err)
	}
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Fatalf("CloseAll blocked past deadline budget: %v", elapsed)
	}
	<-hungEntered
}
