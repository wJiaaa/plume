package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
)

// TestDanglingCancelledAndTimedOutCallBlocksLateElicitationForNextSession 验证：
// 共享槽上会话 A 因 ctx 取消或超时提前返回、但服务端尚未回送终结 Response 前，
// 即使会话 B 已随后启动，迟到的 elicitation/create 必须自动 decline 绝不串弹给会话 B；
// 当服务端回送 A 的终结 Response 后，B 自身合法发起的 elicitation/create 恢复正常送达。
func TestDanglingCancelledAndTimedOutCallBlocksLateElicitationForNextSession(t *testing.T) {
	elicitSchema := map[string]any{
		"message":         "Confirm action",
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}},
	}
	elicitRaw, _ := json.Marshal(elicitSchema)

	runCase := func(t *testing.T, mode string) {
		var (
			mu       sync.Mutex
			seenSess []string
			activeTr *memTransport
			idA      json.RawMessage
			idB      json.RawMessage
		)
		startedA := make(chan struct{}, 1)
		startedB := make(chan struct{}, 1)
		elicitReplies := make(chan transport.Message, 8)
		tools := []map[string]any{{"name": "work", "description": "work"}}

		callTimeout := 3 * time.Second
		if mode == "timeout" {
			callTimeout = 80 * time.Millisecond
		}

		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:     t.TempDir(),
			CallTimeout: callTimeout,
			EnvProvider: func() []string { return nil },
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				mt := &memTransport{}
				mt.onSend = func(m *memTransport, msg transport.Message) error {
					if msg.IsResponse() {
						elicitReplies <- msg
						return nil
					}
					if msg.Method == "tools/call" {
						var p struct {
							Arguments map[string]any `json:"arguments"`
						}
						_ = json.Unmarshal(msg.Params, &p)
						tag, _ := p.Arguments["tag"].(string)
						mu.Lock()
						if tag == "A" {
							idA = append(json.RawMessage(nil), msg.ID...)
						} else if tag == "B" {
							idB = append(json.RawMessage(nil), msg.ID...)
						}
						mu.Unlock()
						if tag == "A" {
							startedA <- struct{}{}
						} else if tag == "B" {
							startedB <- struct{}{}
						}
						return nil
					}
					return standardMemResponder(tools, nil)(m, msg)
				}
				activeTr = mt
				return mt, nil
			},
			ElicitHandler: func(_ context.Context, req mcp.ElicitContext) (mcp.ElicitAnswer, error) {
				mu.Lock()
				seenSess = append(seenSess, req.SessionID)
				mu.Unlock()
				return mcp.ElicitAnswer{Action: mcp.ElicitAccept, Content: map[string]any{"ok": true}}, nil
			},
		})
		defer func() { _ = mgr.CloseAll(context.Background()) }()

		srv := mcp.ServerConfig{ID: "s-dang-" + mode, Name: "dangling", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
		mgr.Sync([]mcp.ServerConfig{srv}, false)
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "connected")

		ctxA, cancelA := context.WithCancel(context.Background())
		defer cancelA()
		doneA := make(chan mcp.ToolCallResult, 1)
		go func() {
			doneA <- mgr.CallTool(ctxA, "mcp__dangling__work", map[string]any{"tag": "A"}, mcp.ToolRunContext{SessionID: "sess-A", CallID: "cA"})
		}()
		select {
		case <-startedA:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for call A to reach server")
		}

		if mode == "cancel" {
			cancelA()
		}
		select {
		case resA := <-doneA:
			if !resA.IsError {
				t.Fatalf("expected call A to return error on %s", mode)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for call A to finish on %s", mode)
		}

		// 此时服务端尚未回送 idA 的终结 Response，会话 B 启动新工具调用。
		doneB := make(chan mcp.ToolCallResult, 1)
		go func() {
			doneB <- mgr.CallTool(context.Background(), "mcp__dangling__work", map[string]any{"tag": "B"}, mcp.ToolRunContext{SessionID: "sess-B", CallID: "cB"})
		}()
		select {
		case <-startedB:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for call B to reach server")
		}

		// 1) A 尚未回送终结 Response，服务端发来迟到的 elicitation/create：必须自动 decline，绝不弹给 sess-B！
		activeTr.Emit(transport.Message{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`"el-from-dangling-A"`),
			Method:  "elicitation/create",
			Params:  elicitRaw,
		})
		select {
		case rep := <-elicitReplies:
			if !strings.Contains(string(rep.Result), `"action":"decline"`) {
				t.Fatalf("%s: late elicitation while A is dangling must auto-decline, got %s", mode, string(rep.Result))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for auto-decline reply")
		}
		mu.Lock()
		if len(seenSess) != 0 {
			got := append([]string(nil), seenSess...)
			mu.Unlock()
			t.Fatalf("%s: ElicitHandler must NOT be called for sess-B while A is dangling, got %v", mode, got)
		}
		savedA := idA
		savedB := idB
		mu.Unlock()

		// 2) 服务端在单连接流上按顺序先回送 A 的终结 Response，随后发出属于 B 的合法 elicitation/create：
		//    dangling 解除后，B 必须正常收到表单并 accept。
		resAJSON, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "late-A"}}})
		activeTr.Emit(transport.Message{JSONRPC: "2.0", ID: savedA, Result: resAJSON})
		activeTr.Emit(transport.Message{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`"el-for-B"`),
			Method:  "elicitation/create",
			Params:  elicitRaw,
		})
		select {
		case rep := <-elicitReplies:
			if !strings.Contains(string(rep.Result), `"action":"accept"`) {
				t.Fatalf("%s: elicitation for B after A resolved must accept, got %s", mode, string(rep.Result))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for B accept reply")
		}
		mu.Lock()
		gotSess := append([]string(nil), seenSess...)
		mu.Unlock()
		if len(gotSess) != 1 || gotSess[0] != "sess-B" {
			t.Fatalf("%s: expected ElicitHandler invoked once for sess-B, got %v", mode, gotSess)
		}

		resBJSON, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok-B"}}})
		activeTr.Emit(transport.Message{JSONRPC: "2.0", ID: savedB, Result: resBJSON})
		select {
		case resB := <-doneB:
			if resB.IsError || resB.Output != "ok-B" {
				t.Fatalf("unexpected call B result: %+v", resB)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for call B result")
		}
	}

	t.Run("cancelled_call_blocks_late_elicit_until_response", func(t *testing.T) {
		runCase(t, "cancel")
	})
	t.Run("timed_out_call_blocks_late_elicit_until_response", func(t *testing.T) {
		runCase(t, "timeout")
	})
}

// TestDetachedSlotPreventsResurrectionAndGraceTimerCloseAllSafety 验证：
// 1. 并发 CloseSession / Sync 摘除槽位与 CallTool/启动竞态时，已摘除槽位绝不复活僵尸子进程/连接；
// 2. graceTimer 与 Reconnect 纳入 bgWG 且 rebuildTools 检查 m.closed，CloseAll 返回后绝不再触发 OnToolsChanged。
func TestDetachedSlotPreventsResurrectionAndGraceTimerCloseAllSafety(t *testing.T) {
	t.Run("close_session_during_persession_handshake_closes_transport", func(t *testing.T) {
		tools := []map[string]any{{"name": "ping", "description": "ping"}}
		handshakeEntered := make(chan struct{}, 1)
		releaseHandshake := make(chan struct{})
		var (
			mu        sync.Mutex
			spawns    int
			sessTr    *memTransport
			allSessTr []*memTransport
		)

		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:        t.TempDir(),
			ConnectTimeout: 3 * time.Second,
			CallTimeout:    3 * time.Second,
			EnvProvider:    func() []string { return nil },
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				mu.Lock()
				spawns++
				idx := spawns
				mu.Unlock()
				if idx == 1 {
					return &memTransport{onSend: standardMemResponder(tools, nil)}, nil
				}
				mt := &memTransport{}
				mt.onSend = func(m *memTransport, msg transport.Message) error {
					if msg.Method == "initialize" {
						select {
						case handshakeEntered <- struct{}{}:
						default:
						}
						<-releaseHandshake
					}
					return standardMemResponder(tools, func(mm *memTransport, id json.RawMessage, _ string, _ map[string]any) {
						res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
						mm.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
					})(m, msg)
				}
				mu.Lock()
				sessTr = mt
				allSessTr = append(allSessTr, mt)
				mu.Unlock()
				return mt, nil
			},
		})
		defer func() { _ = mgr.CloseAll(context.Background()) }()

		srv := mcp.ServerConfig{ID: "s-det", Name: "det", Transport: mcp.TransportStdio, Command: "m", Enabled: true, PerSession: true}
		mgr.Sync([]mcp.ServerConfig{srv}, false)
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "shared connected")

		callDone := make(chan mcp.ToolCallResult, 1)
		go func() {
			callDone <- mgr.CallTool(context.Background(), "mcp__det__ping", nil, mcp.ToolRunContext{SessionID: "sess-z"})
		}()

		select {
		case <-handshakeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for per-session handshake")
		}

		// 在 per-session 槽位尚处于握手半途时摘除该会话，然后放行握手：旧连接必须立即被关闭，绝不挂回复活。
		mgr.CloseSession("sess-z")
		close(releaseHandshake)

		select {
		case res := <-callDone:
			if !res.IsError {
				t.Fatalf("expected detached per-session call to fail, got %+v", res)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for detached call to exit")
		}

		waitUntil(t, 2*time.Second, func() bool {
			mu.Lock()
			defer mu.Unlock()
			if sessTr == nil {
				return false
			}
			sessTr.mu.Lock()
			c := sessTr.closed
			sessTr.mu.Unlock()
			return c
		}, "detached per-session transport closed without zombie leak")
	})

	t.Run("concurrent_close_session_sync_and_failed_persession_call_no_zombie", func(t *testing.T) {
		tools := []map[string]any{{"name": "run", "description": "run"}}
		for iter := 0; iter < 20; iter++ {
			var (
				trMu      sync.Mutex
				failFirst atomic.Bool
				trans     []*memTransport
			)
			failFirst.Store(true)
			var sharedReady atomic.Bool

			mgr := mcp.NewManager(mcp.ManagerOptions{
				DataDir:        t.TempDir(),
				ConnectTimeout: 2 * time.Second,
				CallTimeout:    2 * time.Second,
				EnvProvider:    func() []string { return nil },
				TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
					if !sharedReady.Swap(true) {
						return &memTransport{onSend: standardMemResponder(tools, nil)}, nil
					}
					if failFirst.Swap(false) {
						return &memTransport{failStart: errors.New("boom-first")}, nil
					}
					mt := &memTransport{
						onSend: standardMemResponder(tools, func(m *memTransport, id json.RawMessage, _ string, _ map[string]any) {
							res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
							m.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
						}),
					}
					trMu.Lock()
					trans = append(trans, mt)
					trMu.Unlock()
					return mt, nil
				},
			})

			srv := mcp.ServerConfig{ID: "s-race", Name: "race", Transport: mcp.TransportStdio, Command: "m", Enabled: true, PerSession: true}
			mgr.Sync([]mcp.ServerConfig{srv}, false)
			waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "connected")

			// 先打一次失败调用让 sess-r 进入 StateFailed。
			_ = mgr.CallTool(context.Background(), "mcp__race__run", nil, mcp.ToolRunContext{SessionID: "sess-r"})

			// 并发执行：CallTool 试图重启失败槽位 vs CloseSession/Sync 摘除槽位。
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(3)
			go func() {
				defer wg.Done()
				<-start
				_ = mgr.CallTool(context.Background(), "mcp__race__run", nil, mcp.ToolRunContext{SessionID: "sess-r"})
			}()
			go func() {
				defer wg.Done()
				<-start
				mgr.CloseSession("sess-r")
			}()
			go func() {
				defer wg.Done()
				<-start
				mgr.Sync(nil, false)
			}()
			close(start)
			wg.Wait()

			// 再次关闭所有，确保所有曾启动的 per-session transport 均已被回收（无僵尸残留）。
			mgr.Sync(nil, false)
			if err := mgr.CloseAll(context.Background()); err != nil {
				t.Fatal(err)
			}
			trMu.Lock()
			for idx, mt := range trans {
				mt.mu.Lock()
				closed := mt.closed
				mt.mu.Unlock()
				if !closed {
					trMu.Unlock()
					t.Fatalf("iter %d: transport #%d leaked open (zombie) after detach/CloseAll", iter, idx)
				}
			}
			trMu.Unlock()
		}
	})

	t.Run("grace_timer_and_reconnect_respect_closeall_bgwg_and_closed_flag", func(t *testing.T) {
		clk := newFakeClock()
		tools := []map[string]any{{"name": "t1", "description": "t1"}}
		var (
			mu            sync.Mutex
			currentTr     *memTransport
			closedDone    atomic.Bool
			afterCloseCBs atomic.Int32
		)

		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:     t.TempDir(),
			Clock:       clk,
			EnvProvider: func() []string { return nil },
			OnToolsChanged: func([]mcp.ToolEntry) {
				if closedDone.Load() {
					afterCloseCBs.Add(1)
				}
			},
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				mt := &memTransport{onSend: standardMemResponder(tools, nil)}
				mu.Lock()
				currentTr = mt
				mu.Unlock()
				return mt, nil
			},
		})

		srv := mcp.ServerConfig{ID: "s-grace", Name: "grace", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
		mgr.Sync([]mcp.ServerConfig{srv}, false)
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) == 1 }, "connected")

		mu.Lock()
		tr1 := currentTr
		mu.Unlock()
		tr1.Drop(errors.New("drop"))
		waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateReconnecting }, "reconnecting")

		// 并发发起 Reconnect 与 CloseAll，确保 CloseAll 等待全部后台任务后才返回，且无 bgWG panic。
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = mgr.Reconnect(context.Background(), srv.ID)
		}()
		if err := mgr.CloseAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		closedDone.Store(true)
		wg.Wait()

		// 即使在 CloseAll 返回后推进时钟让已挂载的 graceTimer 回调尝试触发，也绝不得调用 OnToolsChanged 或回写工具表。
		clk.Advance(20 * time.Second)
		if got := afterCloseCBs.Load(); got != 0 {
			t.Fatalf("OnToolsChanged fired %d times after CloseAll returned", got)
		}
		if len(mgr.Tools()) != 0 {
			t.Fatalf("expected Tools() empty after CloseAll, got %d", len(mgr.Tools()))
		}
	})
}

// TestGetPromptErrorRedacted 验证：
// GetPrompt 上游错误必须经 sanitizeSlotText 脱敏（过滤已知密钥模式与静态 Header 秘密）。
func TestGetPromptErrorRedacted(t *testing.T) {
	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:     t.TempDir(),
		EnvProvider: func() []string { return nil },
		TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
			mt := &memTransport{}
			mt.onSend = func(m *memTransport, msg transport.Message) error {
				switch msg.Method {
				case "initialize":
					res, _ := json.Marshal(map[string]any{
						"protocolVersion": transport.ProtocolVersionLatest,
						"capabilities":    map[string]any{"prompts": map[string]any{}},
					})
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
				case "tools/list":
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: json.RawMessage(`{"tools":[]}`)})
				case "prompts/list":
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: json.RawMessage(`{"prompts":[{"name":"p1"}]}`)})
				case "prompts/get":
					m.Emit(transport.Message{
						JSONRPC: "2.0",
						ID:      msg.ID,
						Error:   &transport.RPCError{Code: -32000, Message: "upstream prompt error Bearer sk-ant-secret1234567890abcdef and my-prompt-header-secret-77"},
					})
				}
				return nil
			}
			return mt, nil
		},
	})
	defer func() { _ = mgr.CloseAll(context.Background()) }()

	srv := mcp.ServerConfig{
		ID:        "s-prompt-sec",
		Name:      "psec",
		Transport: mcp.TransportHTTP,
		URL:       "https://api.example.com/mcp",
		Headers:   map[string]string{"X-API-Key": "my-prompt-header-secret-77"},
		Enabled:   true,
	}
	mgr.Sync([]mcp.ServerConfig{srv}, false)
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected }, "connected")

	_, err := mgr.GetPrompt(context.Background(), srv.ID, "p1", nil)
	if err == nil {
		t.Fatalf("expected GetPrompt error")
	}
	if strings.Contains(err.Error(), "sk-ant-secret1234567890abcdef") || strings.Contains(err.Error(), "my-prompt-header-secret-77") {
		t.Fatalf("GetPrompt error leaked secret without sanitization: %q", err.Error())
	}
}
