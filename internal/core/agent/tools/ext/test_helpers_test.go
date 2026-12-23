package ext_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
)

// memMCPTransport 是零进程、微秒级响应的内存双向 MCP 传输夹具。
type memMCPTransport struct {
	mu        sync.Mutex
	onMessage func(mcptransport.Message)
	onClose   func(error)
	closed    bool

	tools     []mcptransport.RawTool
	resources []mcptransport.ResourceListing
	resData   map[string][]mcptransport.ResourceContent
	callFn    func(name string, args map[string]any) mcptransport.CallToolResponse
}

func (m *memMCPTransport) Start(_ context.Context, onMessage func(mcptransport.Message), onClose func(error)) error {
	m.mu.Lock()
	m.onMessage = onMessage
	m.onClose = onClose
	m.mu.Unlock()
	return nil
}

func (m *memMCPTransport) Send(_ context.Context, msg mcptransport.Message) error {
	m.mu.Lock()
	closed := m.closed
	onMsg := m.onMessage
	m.mu.Unlock()
	if closed {
		return mcptransport.ErrClosed
	}
	if !msg.IsRequest() {
		return nil
	}

	reply := func(res any) {
		raw, _ := json.Marshal(res)
		if onMsg != nil {
			onMsg(mcptransport.Message{JSONRPC: "2.0", ID: msg.ID, Result: raw})
		}
	}

	switch msg.Method {
	case "initialize":
		reply(map[string]any{
			"protocolVersion": mcptransport.ProtocolVersionLatest,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{},
			},
		})
	case "tools/list":
		reply(map[string]any{"tools": m.tools})
	case "resources/list":
		reply(map[string]any{"resources": m.resources})
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		reply(map[string]any{"contents": m.resData[p.URI]})
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		var resp mcptransport.CallToolResponse
		if m.callFn != nil {
			resp = m.callFn(p.Name, p.Arguments)
		} else {
			resp = mcptransport.CallToolResponse{
				Content: []map[string]any{{"type": "text", "text": "ok:" + p.Name}},
			}
		}
		reply(resp)
	default:
		reply(map[string]any{})
	}
	return nil
}

func (m *memMCPTransport) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	cb := m.onClose
	m.mu.Unlock()
	if cb != nil {
		cb(nil)
	}
	return nil
}

func makeMCPFactory(servers map[string]*memMCPTransport) mcp.TransportFactory {
	return func(srv mcp.ServerConfig, _ []string, _ []string, _ func(string), _ *oauth.Authorizer) (mcptransport.Transport, error) {
		tr, ok := servers[srv.ID]
		if !ok {
			return nil, fmt.Errorf("no mock transport for %s", srv.ID)
		}
		// 每次重连/复用重置 closed 标志的副本以保证并发安全。
		cp := &memMCPTransport{
			tools:     tr.tools,
			resources: tr.resources,
			resData:   tr.resData,
			callFn:    tr.callFn,
		}
		return cp, nil
	}
}

// captureObserver 收集 HookTrace 与 Event，验证遥测轨迹链路。
type captureObserver struct {
	mu     sync.Mutex
	traces []capturedTrace
}

type capturedTrace struct {
	SessionID string
	CallID    string
	RequestID string
	Trace     telemetry.HookTrace
}

func (c *captureObserver) Enabled() bool          { return true }
func (c *captureObserver) Record(telemetry.Event) {}
func (c *captureObserver) RecordHookTrace(sid, callID, reqID string, t telemetry.HookTrace) {
	c.mu.Lock()
	c.traces = append(c.traces, capturedTrace{SessionID: sid, CallID: callID, RequestID: reqID, Trace: t})
	c.mu.Unlock()
}

func (c *captureObserver) Traces() []capturedTrace {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]capturedTrace, len(c.traces))
	copy(out, c.traces)
	return out
}

// scriptedRichModel 按步骤返回预定助手回复，驱动真实 agent.SendTurn 多步工具调用闭环。
type scriptedRichModel struct {
	mu       sync.Mutex
	replies  []llm.Message
	step     int
	requests []llm.StreamOptions
	history  [][]llm.Message
}

func (m *scriptedRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *scriptedRichModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, opts)
	cp := make([]llm.Message, len(history))
	copy(cp, history)
	m.history = append(m.history, cp)
	if m.step >= len(m.replies) {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "done"}},
			StopReason: llm.StopDone,
		}, nil
	}
	rep := m.replies[m.step]
	m.step++
	return rep, nil
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatalf("timeout waiting for %s after %s", desc, timeout)
		case <-ticker.C:
			if cond() {
				return
			}
		}
	}
}

func newRealAgentWithExt(t *testing.T, bundle *ext.Bundle, reg *agent.Registry) (*agent.Kernel, *session.Store, string) {
	t.Helper()
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	a := agent.NewKernel(store, reg)
	if bundle.AlwaysAllow != nil {
		a.SetAlwaysAllowStore(bundle.AlwaysAllow)
	}
	if bundle.Scratch != nil {
		a.SetScratchManager(bundle.Scratch)
	}
	a.SetFileChangesManager(filechanges.NewManager(bundle.DataDir))
	return a, store, sum.ID
}

func writeTestSkill(t *testing.T, rootDir, name, desc, body string) string {
	t.Helper()
	dir := filepath.Join(rootDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\n%s\n", name, desc, body)
	p := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func makeToolContext(sid, cwd, dataDir string, perm agent.PermissionMode, readOnly bool) *agent.ToolContext {
	return &agent.ToolContext{
		SessionID:         sid,
		TurnID:            "turn-1",
		CallID:            "call-1",
		IsTopLevel:        true,
		Scope:             workspace.Scope{CWD: cwd, DataDir: dataDir},
		Permission:        perm,
		EffectiveReadOnly: readOnly,
	}
}

func boolPtr(v bool) *bool { return &v }
