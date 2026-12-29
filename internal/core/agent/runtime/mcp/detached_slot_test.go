package mcp

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
)

type stubDetachedTransport struct {
	closed atomic.Bool
}

func (s *stubDetachedTransport) Start(context.Context, func(transport.Message), func(error)) error {
	return nil
}

func (s *stubDetachedTransport) Send(_ context.Context, _ transport.Message) error { return nil }

func (s *stubDetachedTransport) Close() error {
	s.closed.Store(true)
	return nil
}

// TestDetachedSlotBlocksLateStartAndRestartAndClosedSkipsRebuild 验证：
//  1. 槽位经 CloseSession / Sync / CloseAll 摘除后进入不可逆 detached 终态，
//     即使之前已排队的 startSlot / restartSlot 在摘除后才被调度，也绝不启动新 Transport 复活僵尸子进程；
//  2. Manager 关闭后调用 rebuildTools 绝不回写 registered 或触发 OnToolsChanged。
func TestDetachedSlotBlocksLateStartAndRestartAndClosedSkipsRebuild(t *testing.T) {
	var spawns atomic.Int32
	var toolsChangedAfterClose atomic.Int32
	var closedFlag atomic.Bool

	mgr := NewManager(ManagerOptions{
		DataDir:        t.TempDir(),
		ConnectTimeout: time.Second,
		EnvProvider:    func() []string { return nil },
		OnToolsChanged: func([]ToolEntry) {
			if closedFlag.Load() {
				toolsChangedAfterClose.Add(1)
			}
		},
		TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
			spawns.Add(1)
			return &stubDetachedTransport{}, nil
		},
	})

	// 1) 模拟已挂载的 per-session 槽被 CloseSession 摘除后，迟到的 startSlot / restartSlot 尝试复活。
	srv := ServerConfig{ID: "srv-zombie", Name: "zombie", Transport: TransportStdio, Command: "m", Enabled: true, PerSession: true}
	shared := newSlot(srv, store.LaunchKey(srv), true)
	perSess := newSlot(srv, store.LaunchKey(srv), false)
	perSess.state = StateFailed

	mgr.mu.Lock()
	mgr.order = []string{srv.ID}
	mgr.slots[srv.ID] = shared
	mgr.perSession[srv.ID] = map[string]*slot{"sess-1": perSess}
	mgr.mu.Unlock()

	mgr.CloseSession("sess-1")

	before := spawns.Load()
	mgr.startSlot(perSess)
	mgr.restartSlot(perSess)
	if got := spawns.Load(); got != before {
		t.Fatalf("detached per-session slot resurrected zombie transport (%d spawns)", got-before)
	}

	// 2) 模拟共享槽经 Sync 摘除后，迟到的 startSlot / restartSlot 尝试复活。
	mgr.Sync(nil, false)
	before = spawns.Load()
	mgr.startSlot(shared)
	mgr.restartSlot(shared)
	if got := spawns.Load(); got != before {
		t.Fatalf("detached shared slot resurrected zombie transport (%d spawns)", got-before)
	}

	// 3) Manager 关闭后，迟到的 rebuildTools 不得写回工具或触发 OnToolsChanged。
	shared.mu.Lock()
	shared.state = StateConnected
	shared.tools = []transport.RawTool{{Name: "ghost", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	shared.mu.Unlock()

	if err := mgr.CloseAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	closedFlag.Store(true)
	mgr.rebuildTools()

	if got := toolsChangedAfterClose.Load(); got != 0 {
		t.Fatalf("rebuildTools invoked OnToolsChanged %d times after CloseAll", got)
	}
	if len(mgr.Tools()) != 0 {
		t.Fatalf("expected Tools() empty after CloseAll, got %d", len(mgr.Tools()))
	}
}
