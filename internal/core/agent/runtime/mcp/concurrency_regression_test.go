package mcp_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/workspace/resources"
)

// TestManagerSyncStartSlotNoABBADeadlock 回归测试 P0 #6：
// 高频并发 Sync / Status / startSlot 严守 m.mu -> sl.mu 单向锁序，绝不发生 AB-BA 死锁。
func TestManagerSyncStartSlotNoABBADeadlock(t *testing.T) {
	tools := []map[string]any{{"name": "noop", "description": "noop"}}
	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:        t.TempDir(),
		ConnectTimeout: 2 * time.Second,
		CallTimeout:    2 * time.Second,
		EnvProvider:    func() []string { return nil },
		TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
			return &memTransport{
				onSend: standardMemResponder(tools, func(mt *memTransport, id json.RawMessage, _ string, _ map[string]any) {
					res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
					mt.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
				}),
			}, nil
		},
	})
	defer func() { _ = mgr.CloseAll() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for i := 0; i < 40; i++ {
					srv := mcp.ServerConfig{
						ID:        "srv-lock",
						Name:      fmt.Sprintf("srv-%d-%d", worker, i%2),
						Transport: mcp.TransportStdio,
						Command:   fmt.Sprintf("cmd-%d", i%3),
						Enabled:   true,
					}
					mgr.Sync([]mcp.ServerConfig{srv}, true)
					_ = mgr.Status(srv)
				}
			}(g)
		}
		wg.Wait()
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock detected during concurrent Sync and startSlot")
	}
}

// TestManagerCloseAllConcurrentGoBackgroundNoPanicOrLeak 回归测试 P0 #7：
// CloseAll 与 Sync / slotForCall / list_changed 并发执行绝不触发 bgWG.Add/Wait panic，
// 且 CloseAll 返回后不再有新的 Transport 被启动。
func TestManagerCloseAllConcurrentGoBackgroundNoPanicOrLeak(t *testing.T) {
	tools := []map[string]any{{"name": "ping", "description": "ping"}}
	for iter := 0; iter < 25; iter++ {
		var closedFlag atomic.Bool
		var spawnedAfterClose atomic.Int32
		var trMu sync.Mutex
		var transports []*memTransport

		mgr := mcp.NewManager(mcp.ManagerOptions{
			DataDir:        t.TempDir(),
			ConnectTimeout: 2 * time.Second,
			CallTimeout:    2 * time.Second,
			EnvProvider:    func() []string { return nil },
			TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
				if closedFlag.Load() {
					spawnedAfterClose.Add(1)
				}
				mt := &memTransport{}
				mt.onSend = func(m *memTransport, msg transport.Message) error {
					switch msg.Method {
					case "initialize":
						res, _ := json.Marshal(map[string]any{
							"protocolVersion": transport.ProtocolVersionLatest,
							"capabilities":    map[string]any{"tools": map[string]any{"listChanged": true}},
						})
						m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
					case "tools/list":
						res, _ := json.Marshal(map[string]any{"tools": tools})
						m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
					case "tools/call":
						res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}})
						m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
					}
					return nil
				}
				trMu.Lock()
				transports = append(transports, mt)
				trMu.Unlock()
				return mt, nil
			},
		})

		srv := mcp.ServerConfig{
			ID:         "srv-close",
			Name:       "closeme",
			Transport:  mcp.TransportStdio,
			Command:    "mock",
			Enabled:    true,
			PerSession: true,
		}
		mgr.Sync([]mcp.ServerConfig{srv}, false)

		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_ = mgr.CallTool(context.Background(), "mcp__closeme__ping", nil, mcp.ToolRunContext{
					SessionID: fmt.Sprintf("sess-%d", j),
				})
			}
		}()
		go func() {
			defer wg.Done()
			trMu.Lock()
			list := append([]*memTransport(nil), transports...)
			trMu.Unlock()
			for _, mt := range list {
				mt.Emit(transport.Message{JSONRPC: "2.0", Method: "notifications/tools/list_changed"})
			}
		}()
		go func() {
			defer wg.Done()
			_ = mgr.CloseAll()
			closedFlag.Store(true)
		}()
		wg.Wait()
		_ = mgr.CloseAll()
		closedFlag.Store(true)

		_ = mgr.CallTool(context.Background(), "mcp__closeme__ping", nil, mcp.ToolRunContext{SessionID: "sess-after"})
		if got := spawnedAfterClose.Load(); got != 0 {
			t.Fatalf("iter %d: spawned %d transports after CloseAll returned", iter, got)
		}
	}
}

// TestSlotDisconnectDuringLateStartupNotStuckConnected 回归测试 P1 #12a：
// 若底层连接在 ListTools 完成后、startSlot 写入 StateConnected 之前的极短窗口期断开，
// 槽位绝不能丢失断连事件而永久卡死在 StateConnected。
func TestSlotDisconnectDuringLateStartupNotStuckConnected(t *testing.T) {
	tools := []map[string]any{{"name": "t1", "description": "t1"}}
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
						"capabilities":    map[string]any{"tools": map[string]any{}},
					})
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
				case "tools/list":
					res, _ := json.Marshal(map[string]any{"tools": tools})
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
					m.Drop(io.EOF)
				}
				return nil
			}
			return mt, nil
		},
	})
	defer func() { _ = mgr.CloseAll() }()

	srv := mcp.ServerConfig{ID: "s-late-drop", Name: "latedrop", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
	mgr.Sync([]mcp.ServerConfig{srv}, false)
	waitUntil(t, 3*time.Second, func() bool {
		st := mgr.Status(srv).State
		return st == mcp.StateFailed || st == mcp.StateReconnecting
	}, "slot leaves connecting/connected after late startup drop")

	if got := mgr.Status(srv).State; got == mcp.StateConnected {
		t.Fatalf("slot must NOT get stuck in StateConnected after disconnect during startup")
	}
}

// TestPerSessionFailedSlotConcurrentRestartNoBypass 回归测试 P1 #12b：
// per-session 槽位进入 StateFailed 后，并发发起多个同会话 CallTool 必须仅重启 1 次，
// 且所有调用经 waitSlotReady 等待恢复并成功，绝不穿透报错 "is not connected"。
func TestPerSessionFailedSlotConcurrentRestartNoBypass(t *testing.T) {
	var (
		mu             sync.Mutex
		failPerSession = true
		perSessSpawns  atomic.Int32
		totalSpawns    atomic.Int32
	)
	tools := []map[string]any{{"name": "work", "description": "work"}}

	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:        t.TempDir(),
		ConnectTimeout: 3 * time.Second,
		CallTimeout:    3 * time.Second,
		EnvProvider:    func() []string { return nil },
		TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
			n := totalSpawns.Add(1)
			if n == 1 {
				return &memTransport{onSend: standardMemResponder(tools, nil)}, nil
			}
			perSessSpawns.Add(1)
			mu.Lock()
			shouldFail := failPerSession
			mu.Unlock()
			if shouldFail {
				return &memTransport{failStart: errors.New("per-session initial boom")}, nil
			}
			return &memTransport{
				onSend: standardMemResponder(tools, func(mt *memTransport, id json.RawMessage, _ string, _ map[string]any) {
					res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "restarted-ok"}}})
					mt.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
				}),
			}, nil
		},
	})
	defer func() { _ = mgr.CloseAll() }()

	srv := mcp.ServerConfig{ID: "s-ps-fail", Name: "psfail", Transport: mcp.TransportStdio, Command: "m", Enabled: true, PerSession: true}
	mgr.Sync([]mcp.ServerConfig{srv}, false)
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) > 0 }, "shared slot connected")

	first := mgr.CallTool(context.Background(), "mcp__psfail__work", nil, mcp.ToolRunContext{SessionID: "sess-x"})
	if !first.IsError {
		t.Fatalf("expected initial per-session call to fail")
	}

	mu.Lock()
	failPerSession = false
	mu.Unlock()

	const callers = 4
	results := make([]mcp.ToolCallResult, callers)
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			results[idx] = mgr.CallTool(context.Background(), "mcp__psfail__work", nil, mcp.ToolRunContext{SessionID: "sess-x"})
		}(i)
	}
	close(startCh)
	wg.Wait()

	for i, r := range results {
		if r.IsError || r.Output != "restarted-ok" {
			t.Fatalf("caller %d bypassed waitSlotReady or failed: %+v", i, r)
		}
	}
	if got := perSessSpawns.Load(); got != 2 {
		t.Fatalf("expected exactly 1 restart spawn (total per-session spawns=2), got %d", got)
	}
}

// TestManagerErrorRedactionWarnUTF8AndBinaryResourceLimits 回归测试 P1 #13 与 #14：
// 1. 状态错误与工具调用错误必须经 redact.Text 与静态 Header 秘密脱敏；
// 2. 审批参数超 2000 字节按 UTF-8 安全截断不破坏中文字符；
// 3. GrantAlways 失败经 Warn 回调告警；
// 4. 二进制文档资源通过 SaveBytes 落盘预览，超 64MiB Blob 在解码前即拦截。
func TestManagerErrorRedactionWarnUTF8AndBinaryResourceLimits(t *testing.T) {
	var warnsMu sync.Mutex
	var warns []string
	tools := []map[string]any{{"name": "boom", "description": "returns secret error"}}

	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:     t.TempDir(),
		EnvProvider: func() []string { return nil },
		Warn: func(msg string) {
			warnsMu.Lock()
			warns = append(warns, msg)
			warnsMu.Unlock()
		},
		TransportFactory: func(srv store.ServerConfig, _ []string, _ []string, _ func(string), _ *oauth.Authorizer) (transport.Transport, error) {
			if srv.ID == "srv-fail-secret" {
				return &memTransport{failStart: errors.New("dial failed with Bearer sk-ant-secret1234567890abcdef and my-custom-header-secret-99")}, nil
			}
			mt := &memTransport{}
			mt.onSend = func(m *memTransport, msg transport.Message) error {
				switch msg.Method {
				case "initialize":
					res, _ := json.Marshal(map[string]any{
						"protocolVersion": transport.ProtocolVersionLatest,
						"capabilities":    map[string]any{"tools": map[string]any{}, "resources": map[string]any{}},
					})
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
				case "tools/list":
					res, _ := json.Marshal(map[string]any{"tools": tools})
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
				case "tools/call":
					m.Emit(transport.Message{
						JSONRPC: "2.0",
						ID:      msg.ID,
						Error:   &transport.RPCError{Code: -32000, Message: "upstream failed api_key=sk-ant-abcdef12345678901234 and my-custom-header-secret-99"},
					})
				case "resources/read":
					var p struct {
						URI string `json:"uri"`
					}
					_ = json.Unmarshal(msg.Params, &p)
					if p.URI == "mem://huge.bin" {
						// 直接拼装原始 JSON，避免在 -race 下对 89MB 字符串做冗余 map 反射编码。
						huge := strings.Repeat("A", ((content.MaxDocumentBytes+4)/3)*4+8)
						var b strings.Builder
						b.Grow(len(huge) + 128)
						b.WriteString(`{"contents":[{"uri":"mem://huge.bin","mimeType":"application/octet-stream","blob":"`)
						b.WriteString(huge)
						b.WriteString(`"}]}`)
						m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: json.RawMessage(b.String())})
						return nil
					}
					blob := base64.StdEncoding.EncodeToString([]byte("DOCX-CONTENT-OK"))
					res, _ := json.Marshal(map[string]any{
						"contents": []map[string]any{
							{"uri": p.URI, "mimeType": "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "blob": blob},
						},
					})
					m.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
				}
				return nil
			}
			return mt, nil
		},
	})
	defer func() { _ = mgr.CloseAll() }()

	failSrv := mcp.ServerConfig{
		ID:        "srv-fail-secret",
		Name:      "failsec",
		Transport: mcp.TransportHTTP,
		URL:       "https://api.example.com/mcp",
		Headers:   map[string]string{"X-API-Key": "my-custom-header-secret-99"},
		Enabled:   true,
	}
	okSrv := mcp.ServerConfig{
		ID:        "srv-ok-secret",
		Name:      "oksec",
		Transport: mcp.TransportHTTP,
		URL:       "https://api.example.com/ok",
		Headers:   map[string]string{"X-API-Key": "my-custom-header-secret-99"},
		Enabled:   true,
	}
	mgr.Sync([]mcp.ServerConfig{failSrv, okSrv}, false)
	waitUntil(t, 3*time.Second, func() bool {
		return mgr.Status(failSrv).State == mcp.StateFailed && mgr.Status(okSrv).State == mcp.StateConnected && len(mgr.Tools()) > 0
	}, "servers settled")

	st := mgr.Status(failSrv)
	if strings.Contains(st.Error, "sk-ant-secret1234567890abcdef") || strings.Contains(st.Error, "my-custom-header-secret-99") {
		t.Fatalf("Status().Error leaked secret: %q", st.Error)
	}

	var gotDetail string
	res := mgr.CallTool(context.Background(), "mcp__oksec__boom", map[string]any{
		"text": strings.Repeat("中文参数", 600),
	}, mcp.ToolRunContext{
		SessionID:      "sess-red",
		PermissionMode: "ask",
		Approve: func(_ context.Context, req mcp.ApprovalPrompt) (mcp.ApprovalDecision, error) {
			gotDetail = req.DetailJSON
			return mcp.ApprovalAllowedAlways, nil
		},
		GrantAlways: func(string) error {
			return errors.New("disk full")
		},
	})
	if !res.IsError {
		t.Fatalf("expected boom tool error")
	}
	if strings.Contains(res.Output, "sk-ant-abcdef12345678901234") || strings.Contains(res.Output, "my-custom-header-secret-99") {
		t.Fatalf("tool error output leaked secret: %q", res.Output)
	}
	if !utf8.ValidString(gotDetail) || len(gotDetail) > 2000 {
		t.Fatalf("approval DetailJSON broke UTF-8 or exceeded 2000 bytes: valid=%v len=%d", utf8.ValidString(gotDetail), len(gotDetail))
	}
	warnsMu.Lock()
	warnJoined := strings.Join(warns, "\n")
	warnsMu.Unlock()
	if !strings.Contains(warnJoined, "disk full") {
		t.Fatalf("expected GrantAlways failure to report warning, got %q", warnJoined)
	}

	// 验证二进制文档资源通过 SaveBytes 落盘预览，且超 64MiB Blob 在解码前即被拒绝。
	router := resources.NewRouter()
	if err := router.Register(mgr.ResourceHandler()); err != nil {
		t.Fatal(err)
	}
	docRes, err := router.Resolve(context.Background(), "mcp://oksec/mem://report.docx", resources.Scope{SessionID: "sess-doc"})
	if err != nil || !strings.Contains(docRes.Content, "saved for preview as") {
		t.Fatalf("expected binary docx saved via SaveBytes, err=%v res=%+v", err, docRes)
	}
	if _, err := mgr.ReadResourceRaw(context.Background(), "oksec", "mem://huge.bin", "sess-doc"); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected oversized binary resource rejected before base64 decode, got %v", err)
	}
}
