package mcp_test

import (
	"context"
	"encoding/json"
	"fmt"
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

// fakeTimer / fakeClock 实现完全确定性的假时钟，驱动重连退避、30s 清零与 15s 保留工具清单零 sleep 测试。
type fakeTimer struct {
	clk     *fakeClock
	fireAt  time.Time
	fn      func()
	stopped bool
	fired   bool
}

func (ft *fakeTimer) Stop() bool {
	ft.clk.mu.Lock()
	defer ft.clk.mu.Unlock()
	if ft.stopped || ft.fired {
		return false
	}
	ft.stopped = true
	return true
}

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	delays  []time.Duration
	timerCh chan time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{
		now:     time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
		timerCh: make(chan time.Duration, 64),
	}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) mcp.Timer {
	c.mu.Lock()
	ft := &fakeTimer{clk: c, fireAt: c.now.Add(d), fn: f}
	c.timers = append(c.timers, ft)
	c.delays = append(c.delays, d)
	c.mu.Unlock()
	select {
	case c.timerCh <- d:
	default:
	}
	return ft
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*fakeTimer
	for _, ft := range c.timers {
		if !ft.stopped && !ft.fired && !ft.fireAt.After(c.now) {
			ft.fired = true
			due = append(due, ft)
		}
	}
	c.mu.Unlock()
	for _, ft := range due {
		ft.fn()
	}
}

// memTransport 是内存可控双向模拟传输，用于确定性测试断线重连、懒加载与 Elicitation 并发竞态。
type memTransport struct {
	mu        sync.Mutex
	onMsg     func(transport.Message)
	onClose   func(error)
	closed    bool
	onSend    func(*memTransport, transport.Message) error
	failStart error
}

func (mt *memTransport) Start(_ context.Context, onMsg func(transport.Message), onClose func(error)) error {
	if mt.failStart != nil {
		return mt.failStart
	}
	mt.mu.Lock()
	mt.onMsg = onMsg
	mt.onClose = onClose
	mt.mu.Unlock()
	return nil
}

func (mt *memTransport) Send(_ context.Context, msg transport.Message) error {
	mt.mu.Lock()
	if mt.closed {
		mt.mu.Unlock()
		return transport.ErrClosed
	}
	fn := mt.onSend
	mt.mu.Unlock()
	if fn != nil {
		return fn(mt, msg)
	}
	return nil
}

func (mt *memTransport) Emit(msg transport.Message) {
	mt.mu.Lock()
	cb := mt.onMsg
	closed := mt.closed
	mt.mu.Unlock()
	if !closed && cb != nil {
		cb(msg)
	}
}

func (mt *memTransport) Drop(err error) {
	mt.mu.Lock()
	if mt.closed {
		mt.mu.Unlock()
		return
	}
	mt.closed = true
	cb := mt.onClose
	mt.mu.Unlock()
	if cb != nil {
		cb(err)
	}
}

func (mt *memTransport) Close() error {
	mt.mu.Lock()
	mt.closed = true
	mt.mu.Unlock()
	return nil
}

func standardMemResponder(tools []map[string]any, onToolCall func(*memTransport, json.RawMessage, string, map[string]any)) func(*memTransport, transport.Message) error {
	return func(mt *memTransport, msg transport.Message) error {
		switch msg.Method {
		case "initialize":
			res, _ := json.Marshal(map[string]any{
				"protocolVersion": transport.ProtocolVersionLatest,
				"capabilities":    map[string]any{"tools": map[string]any{}},
			})
			mt.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
		case "tools/list":
			res, _ := json.Marshal(map[string]any{"tools": tools})
			mt.Emit(transport.Message{JSONRPC: "2.0", ID: msg.ID, Result: res})
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if onToolCall != nil {
				onToolCall(mt, msg.ID, p.Name, p.Arguments)
			}
		}
		return nil
	}
}

func TestReconnectExponentialBackoff30sResetAnd15sToolGrace(t *testing.T) {
	clk := newFakeClock()
	var (
		mu         sync.Mutex
		connectIdx int
		failMode   bool
		currentTr  *memTransport
	)

	tools := []map[string]any{{"name": "ping", "description": "ping tool"}}
	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:     t.TempDir(),
		Clock:       clk,
		EnvProvider: func() []string { return nil },
		TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
			mu.Lock()
			connectIdx++
			shouldFail := failMode
			mu.Unlock()
			if shouldFail {
				return &memTransport{failStart: fmt.Errorf("connect boom")}, nil
			}
			mt := &memTransport{onSend: standardMemResponder(tools, nil)}
			mu.Lock()
			currentTr = mt
			mu.Unlock()
			return mt, nil
		},
	})
	defer func() { _ = mgr.CloseAll(context.Background()) }()

	srv := mcp.ServerConfig{ID: "r1", Name: "flaky", Transport: mcp.TransportStdio, Command: "mock", Enabled: true}
	mgr.Sync([]mcp.ServerConfig{srv}, false)
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected }, "initial connect")

	// 1. 断线后设为持续失败，验证：
	//    - 重连开始 0..14s 内工具清单继续保留；
	//    - 15s 宽限期满后工具清单自动撤下；
	//    - 退避序列严格按 0.5s, 1s, 2s, 4s, 8s, 16s, 30s, 30s 最多 8 次，随后转为 StateFailed。
	mu.Lock()
	failMode = true
	tr1 := currentTr
	mu.Unlock()

	tr1.Drop(fmt.Errorf("eof"))
	waitUntil(t, 3*time.Second, func() bool {
		st := mgr.Status(srv)
		return st.State == mcp.StateReconnecting && st.Attempt != nil && st.Attempt.At == 1 && st.Attempt.Of == 8
	}, "reconnecting attempt 1")

	if len(mgr.Tools()) != 1 {
		t.Fatalf("expected tools preserved within 15s reconnect grace, got %d", len(mgr.Tools()))
	}

	// 逐步推进至前 5 次重试（累计 0.5 + 1 + 2 + 4 + 8 = 15.5s > 15s 宽限期）。
	expectedDelays := []time.Duration{
		500 * time.Millisecond,
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}
	for i, d := range expectedDelays {
		wantAt := i + 1
		waitUntil(t, 3*time.Second, func() bool {
			st := mgr.Status(srv)
			return st.State == mcp.StateReconnecting && st.Attempt != nil && st.Attempt.At == wantAt
		}, fmt.Sprintf("attempt %d scheduled", wantAt))
		if i < 4 && len(mgr.Tools()) != 1 {
			t.Fatalf("attempt %d (<15s elapsed) should still keep tools, got %d", wantAt, len(mgr.Tools()))
		}
		clk.Advance(d)
		if i == 4 {
			// 累计已过 15.5s，15s 工具保留宽限期已到，工具清单应被撤下！
			waitUntil(t, 3*time.Second, func() bool { return len(mgr.Tools()) == 0 }, "tools dropped after 15s grace")
		}
	}

	// 第 8 次失败后再推进不会无限重连，应转入 StateFailed。
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateFailed }, "failed after 8 attempts")

	// 2. 恢复服务并手动重连成功，验证稳定满 30s 后再次断线重试计数清零为 Attempt 1/8。
	mu.Lock()
	failMode = false
	mu.Unlock()
	if err := mgr.Reconnect(context.Background(), srv.ID); err != nil {
		t.Fatalf("manual reconnect failed: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected && len(mgr.Tools()) == 1 }, "reconnected and tools restored")

	// 第一次断线（未满 30s，尝试 1 次后恢复，此时 attempt=1）。
	mu.Lock()
	tr2 := currentTr
	mu.Unlock()
	tr2.Drop(fmt.Errorf("blip"))
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateReconnecting }, "reconnecting blip")
	clk.Advance(500 * time.Millisecond)
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected }, "recovered from blip")

	// 稳定运行 10s（<30s）后断线：attempt 应累计到 2！
	clk.Advance(10 * time.Second)
	mu.Lock()
	tr3 := currentTr
	mu.Unlock()
	tr3.Drop(fmt.Errorf("early drop"))
	waitUntil(t, 3*time.Second, func() bool {
		st := mgr.Status(srv)
		return st.State == mcp.StateReconnecting && st.Attempt != nil && st.Attempt.At == 2
	}, "attempt incremented to 2 before 30s stable window")

	clk.Advance(1 * time.Second)
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected }, "recovered again")

	// 稳定运行 31s（>=30s）后断线：attempt 必须清零，重新从 1/8 起步！
	clk.Advance(31 * time.Second)
	mu.Lock()
	tr4 := currentTr
	mu.Unlock()
	tr4.Drop(fmt.Errorf("late drop"))
	waitUntil(t, 3*time.Second, func() bool {
		st := mgr.Status(srv)
		return st.State == mcp.StateReconnecting && st.Attempt != nil && st.Attempt.At == 1
	}, "attempt reset to 1 after 30s stable window")
}

func TestLazySearchThresholdAndPinnedTools(t *testing.T) {
	// 构造 1 台常驻服务（2 个工具）与 1 台非常驻大型服务（25 个长描述工具，总定义 > 3000 token）。
	bigTools := make([]map[string]any, 0, 25)
	for i := 0; i < 25; i++ {
		bigTools = append(bigTools, map[string]any{
			"name":        fmt.Sprintf("create_issue_%02d", i),
			"description": fmt.Sprintf("Create or update project issue #%02d with detailed metadata %s", i, strings.Repeat("description ", 35)),
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"title"},
				"properties": map[string]any{
					"title": map[string]any{"type": "string", "description": "Issue title"},
				},
			},
		})
	}
	pinnedTools := []map[string]any{{"name": "health_check", "description": "Always visible pinned health tool"}}

	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:     t.TempDir(),
		EnvProvider: func() []string { return nil },
		TransportFactory: func(s store.ServerConfig, _ []string, _ []string, _ func(string), _ *oauth.Authorizer) (transport.Transport, error) {
			list := bigTools
			if s.ID == "srv-pinned" {
				list = pinnedTools
			}
			return &memTransport{
				onSend: standardMemResponder(list, func(mt *memTransport, id json.RawMessage, name string, args map[string]any) {
					res, _ := json.Marshal(map[string]any{
						"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("ran:%s:%v", name, args["title"])}},
					})
					mt.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
				}),
			}, nil
		},
	})
	defer func() { _ = mgr.CloseAll(context.Background()) }()

	srvPinned := mcp.ServerConfig{ID: "srv-pinned", Name: "core", Transport: mcp.TransportStdio, Command: "m", Enabled: true, Pinned: true}
	srvBig := mcp.ServerConfig{ID: "srv-big", Name: "linear", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
	mgr.Sync([]mcp.ServerConfig{srvPinned, srvBig}, false)
	waitUntil(t, 3*time.Second, func() bool { return len(mgr.Tools()) == 26 }, "all 26 tools registered")

	exposed := mgr.ResolveExposedTools("sess-lazy")
	if !exposed.Deferred {
		t.Fatalf("expected deferred mode when movable tools > 3000 tokens (est=%d)", exposed.EstimatedTokens)
	}
	if len(exposed.DirectTools) != 1 || exposed.DirectTools[0].Name != "mcp__core__health_check" {
		t.Fatalf("expected only pinned tool directly exposed, got %+v", exposed.DirectTools)
	}
	if len(exposed.ProxyDefinitions) != 2 || exposed.ProxyDefinitions[0].Name != mcp.MCPToolSearch || exposed.ProxyDefinitions[1].Name != mcp.MCPToolCall {
		t.Fatalf("expected mcp_search + mcp_call proxy defs, got %+v", exposed.ProxyDefinitions)
	}
	if !strings.Contains(exposed.SystemSection, "MCP server linear (25 tools)") {
		t.Fatalf("unexpected deferred system section:\n%s", exposed.SystemSection)
	}

	// 验证 mcp_search 检索 + mcp_call 转发执行及缺必填参数报错。
	searchRes := mgr.ExecuteSearchTool(map[string]any{"query": "linear create_issue_07", "limit": 3})
	if searchRes.IsError || !strings.Contains(searchRes.Output, "mcp__linear__create_issue_07") {
		t.Fatalf("mcp_search failed: %+v", searchRes)
	}
	missingRes := mgr.ExecuteCallTool(context.Background(), map[string]any{
		"tool":      "mcp__linear__create_issue_07",
		"arguments": map[string]any{},
	}, mcp.ToolRunContext{SessionID: "sess-lazy"})
	if !missingRes.IsError || !strings.Contains(missingRes.Output, "required arguments are missing") {
		t.Fatalf("expected missing required arg error, got %+v", missingRes)
	}
	okRes := mgr.ExecuteCallTool(context.Background(), map[string]any{
		"tool":      "mcp__linear__create_issue_07",
		"arguments": map[string]any{"title": "fix bug"},
	}, mcp.ToolRunContext{SessionID: "sess-lazy"})
	if okRes.IsError || okRes.Output != "ran:create_issue_07:fix bug" {
		t.Fatalf("mcp_call failed: %+v", okRes)
	}
}

func TestElicitationThreeExitsAndAmbiguousMultiSessionAutoDecline(t *testing.T) {
	var (
		mu          sync.Mutex
		elicitResp  chan transport.Message
		elicitCount atomic.Int32
		nextAction  mcp.ElicitAnswer
	)
	elicitResp = make(chan transport.Message, 8)
	callStarted := make(chan string, 4)
	releaseCalls := make(chan struct{})

	var activeTr *memTransport
	tools := []map[string]any{{"name": "elicit_tool", "description": "asks user form"}}

	mgr := mcp.NewManager(mcp.ManagerOptions{
		DataDir:     t.TempDir(),
		EnvProvider: func() []string { return nil },
		TransportFactory: func(store.ServerConfig, []string, []string, func(string), *oauth.Authorizer) (transport.Transport, error) {
			mt := &memTransport{}
			mt.onSend = func(m *memTransport, msg transport.Message) error {
				if msg.IsResponse() {
					elicitResp <- msg
					return nil
				}
				if msg.Method == "tools/call" {
					var p struct {
						Arguments map[string]any `json:"arguments"`
					}
					_ = json.Unmarshal(msg.Params, &p)
					mode, _ := p.Arguments["mode"].(string)
					id := msg.ID
					go func() {
						if mode == "hold" {
							callStarted <- fmt.Sprint(p.Arguments["tag"])
							<-releaseCalls
							res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": "held-done"}}})
							m.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
							return
						}
						ep, _ := json.Marshal(map[string]any{
							"message": "Enter env name",
							"requestedSchema": map[string]any{
								"type":     "object",
								"required": []string{"env"},
								"properties": map[string]any{
									"env": map[string]any{"type": "string", "enum": []string{"dev", "prod"}},
								},
							},
						})
						m.Emit(transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`"el-1"`), Method: "elicitation/create", Params: ep})
						reply := <-elicitResp
						res, _ := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": string(reply.Result)}}})
						m.Emit(transport.Message{JSONRPC: "2.0", ID: id, Result: res})
					}()
					return nil
				}
				return standardMemResponder(tools, nil)(m, msg)
			}
			activeTr = mt
			return mt, nil
		},
		ElicitHandler: func(_ context.Context, _ mcp.ElicitContext) (mcp.ElicitAnswer, error) {
			elicitCount.Add(1)
			mu.Lock()
			ans := nextAction
			mu.Unlock()
			return ans, nil
		},
	})
	defer func() { _ = mgr.CloseAll(context.Background()) }()

	srv := mcp.ServerConfig{ID: "el-srv", Name: "elicit", Transport: mcp.TransportStdio, Command: "m", Enabled: true}
	mgr.Sync([]mcp.ServerConfig{srv}, false)
	waitUntil(t, 3*time.Second, func() bool { return mgr.Status(srv).State == mcp.StateConnected }, "elicit server connected")

	// 1. 测试三出口：accept（有效数据）、decline、cancel。
	for _, tc := range []struct {
		name string
		ans  mcp.ElicitAnswer
		want string
	}{
		{"accept", mcp.ElicitAnswer{Action: mcp.ElicitAccept, Content: map[string]any{"env": "prod"}}, `"action":"accept"`},
		{"decline", mcp.ElicitAnswer{Action: mcp.ElicitDecline}, `"action":"decline"`},
		{"cancel", mcp.ElicitAnswer{Action: mcp.ElicitCancel}, `"action":"cancel"`},
		{"invalid_accept_downgrades_cancel", mcp.ElicitAnswer{Action: mcp.ElicitAccept, Content: map[string]any{"env": "invalid"}}, `"action":"cancel"`},
	} {
		mu.Lock()
		nextAction = tc.ans
		mu.Unlock()
		res := mgr.CallTool(context.Background(), "mcp__elicit__elicit_tool", nil, mcp.ToolRunContext{SessionID: "sess-1", CallID: "c1"})
		if res.IsError || !strings.Contains(res.Output, tc.want) {
			t.Fatalf("case %s: want %s in %q (err=%v)", tc.name, tc.want, res.Output, res.IsError)
		}
	}

	// 2. 多会话共享同一连接并发执行时，服务端发起 elicitation/create 必须自动回复 decline，且 ElicitHandler 绝不被调用！
	beforeCount := elicitCount.Load()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = mgr.CallTool(context.Background(), "mcp__elicit__elicit_tool", map[string]any{"mode": "hold", "tag": "A"}, mcp.ToolRunContext{SessionID: "sess-A", CallID: "cA"})
	}()
	go func() {
		defer wg.Done()
		_ = mgr.CallTool(context.Background(), "mcp__elicit__elicit_tool", map[string]any{"mode": "hold", "tag": "B"}, mcp.ToolRunContext{SessionID: "sess-B", CallID: "cB"})
	}()
	<-callStarted
	<-callStarted

	ep, _ := json.Marshal(map[string]any{
		"message":         "Ambiguous prompt",
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string"}}},
	})
	activeTr.Emit(transport.Message{JSONRPC: "2.0", ID: json.RawMessage(`"el-ambig"`), Method: "elicitation/create", Params: ep})
	reply := <-elicitResp
	if !strings.Contains(string(reply.Result), `"action":"decline"`) {
		t.Fatalf("ambiguous multi-session elicitation must auto-decline, got %s", string(reply.Result))
	}
	if elicitCount.Load() != beforeCount {
		t.Fatalf("ElicitHandler must NOT be invoked when session ownership is ambiguous")
	}

	close(releaseCalls)
	wg.Wait()
}
