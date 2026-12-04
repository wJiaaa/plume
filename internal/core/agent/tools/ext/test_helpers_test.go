package ext_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/lsp"
	lsptransport "plume/internal/core/agent/runtime/lsp/transport"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
)

// TestHelperExtMockLSP 作为纯 Go JSON-RPC 2.0 假 LSP 子进程运行（仅在 GO_WANT_EXT_MOCK_LSP=1 时激活）。
func TestHelperExtMockLSP(t *testing.T) {
	if os.Getenv("GO_WANT_EXT_MOCK_LSP") != "1" {
		return
	}
	runExtMockLSPProcess()
	os.Exit(0)
}

func runExtMockLSPProcess() {
	br := bufio.NewReader(os.Stdin)
	var wmu sync.Mutex
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		wmu.Lock()
		_ = lsptransport.WriteMessage(os.Stdout, b)
		wmu.Unlock()
	}
	sendResult := func(id json.RawMessage, res any) {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": res})
	}
	sendNotify := func(method string, params any) {
		send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	}

	initGateAddr := os.Getenv("EXT_MOCK_LSP_INIT_GATE")

	type rpcMsg struct {
		ID     json.RawMessage `json:"id,omitempty"`
		Method string          `json:"method,omitempty"`
		Params json.RawMessage `json:"params,omitempty"`
	}

	publishDiags := func(uri, text string) {
		var diags []lsp.Diagnostic
		if strings.Contains(text, "BROKEN_MANY") {
			// 发送 12 条 Error + 2 条 Warning，验证写后诊断钩子严格过滤仅 Error 且上限 10 条。
			for i := range 12 {
				diags = append(diags, lsp.Diagnostic{
					Range:    lsp.Range{Start: lsp.Position{Line: i, Character: 0}, End: lsp.Position{Line: i, Character: 5}},
					Severity: lsp.SeverityError,
					Source:   "mockgo",
					Code:     fmt.Sprintf("E%02d", i+1),
					Message:  fmt.Sprintf("mock compile error #%d", i+1),
				})
			}
			for i := range 2 {
				diags = append(diags, lsp.Diagnostic{
					Range:    lsp.Range{Start: lsp.Position{Line: i, Character: 0}, End: lsp.Position{Line: i, Character: 3}},
					Severity: lsp.SeverityWarning,
					Source:   "mockgo",
					Code:     fmt.Sprintf("W%02d", i+1),
					Message:  fmt.Sprintf("mock warning #%d", i+1),
				})
			}
		} else if strings.Contains(text, "BROKEN") {
			diags = append(diags, lsp.Diagnostic{
				Range:    lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 0, Character: 6}},
				Severity: lsp.SeverityError,
				Source:   "mockgo",
				Code:     "E100",
				Message:  "undefined identifier BROKEN",
			})
		}
		sendNotify("textDocument/publishDiagnostics", map[string]any{
			"uri":         uri,
			"diagnostics": diags,
		})
	}

	docs := map[string]string{}
	for {
		payload, err := lsptransport.ReadMessage(br)
		if err != nil {
			return
		}
		var msg rpcMsg
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			if initGateAddr != "" {
				if conn, derr := net.Dial("tcp", initGateAddr); derr == nil {
					_, _ = conn.Write([]byte("waiting\n"))
					buf := make([]byte, 16)
					_, _ = conn.Read(buf)
					_ = conn.Close()
				}
			}
			sendResult(msg.ID, map[string]any{
				"capabilities": map[string]any{
					"textDocumentSync":   1,
					"definitionProvider": true,
					"hoverProvider":      true,
					"renameProvider":     true,
				},
			})
		case "textDocument/didOpen":
			var p struct {
				TextDocument struct {
					URI  string `json:"uri"`
					Text string `json:"text"`
				} `json:"textDocument"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				docs[p.TextDocument.URI] = p.TextDocument.Text
				publishDiags(p.TextDocument.URI, p.TextDocument.Text)
			}
		case "textDocument/didChange":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				ContentChanges []struct {
					Text string `json:"text"`
				} `json:"contentChanges"`
			}
			if json.Unmarshal(msg.Params, &p) == nil && len(p.ContentChanges) > 0 {
				txt := p.ContentChanges[len(p.ContentChanges)-1].Text
				docs[p.TextDocument.URI] = txt
				publishDiags(p.TextDocument.URI, txt)
			}
		case "textDocument/didSave":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				Text string `json:"text"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				txt := p.Text
				if txt == "" {
					txt = docs[p.TextDocument.URI]
				}
				publishDiags(p.TextDocument.URI, txt)
			}
		case "textDocument/definition":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			sendResult(msg.ID, []lsp.Location{{
				URI:   p.TextDocument.URI,
				Range: lsp.Range{Start: lsp.Position{Line: 0, Character: 5}, End: lsp.Position{Line: 0, Character: 12}},
			}})
		case "textDocument/rename":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				Position lsp.Position `json:"position"`
				NewName  string       `json:"newName"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			text := docs[p.TextDocument.URI]
			lineText := ""
			lines := strings.Split(text, "\n")
			if p.Position.Line >= 0 && p.Position.Line < len(lines) {
				lineText = lines[p.Position.Line]
			}
			endChar := p.Position.Character + 3
			if idx := strings.Index(lineText, "oldName"); idx >= 0 {
				p.Position.Character = idx
				endChar = idx + len("oldName")
			}
			sendResult(msg.ID, map[string]any{
				"changes": map[string][]lsp.TextEdit{
					p.TextDocument.URI: {{
						Range: lsp.Range{
							Start: lsp.Position{Line: p.Position.Line, Character: p.Position.Character},
							End:   lsp.Position{Line: p.Position.Line, Character: endChar},
						},
						NewText: p.NewName,
					}},
				},
			})
		case "shutdown":
			sendResult(msg.ID, nil)
		case "exit":
			return
		default:
			if len(msg.ID) > 0 && string(msg.ID) != "null" {
				sendResult(msg.ID, nil)
			}
		}
	}
}

func mockGoLSPOverride(extraEnv ...string) map[lsp.Language]lsp.ServerSpec {
	env := append([]string{"GO_WANT_EXT_MOCK_LSP=1"}, extraEnv...)
	return map[lsp.Language]lsp.ServerSpec{
		lsp.LangGo: {
			Language: lsp.LangGo,
			Name:     "mock-gopls",
			Command:  os.Args[0],
			Args:     []string{"-test.run=TestHelperExtMockLSP"},
			Env:      env,
		},
	}
}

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

// fakeHookExecutor 是零外部 shell 依赖、支持并发断言的内存 hooks.CommandExecutor。
type fakeHookExecutor struct {
	mu      sync.Mutex
	calls   []hooks.ExecRequest
	handler func(ctx context.Context, req hooks.ExecRequest) hooks.ExecResult
}

func (f *fakeHookExecutor) Execute(ctx context.Context, req hooks.ExecRequest) hooks.ExecResult {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	h := f.handler
	f.mu.Unlock()
	if h != nil {
		return h(ctx, req)
	}
	return hooks.ExecResult{ExitCode: 0}
}

func (f *fakeHookExecutor) Calls() []hooks.ExecRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]hooks.ExecRequest, len(f.calls))
	copy(out, f.calls)
	return out
}

// captureObserver 收集 HookTraceEntry 与 Observation，验证诊断轨迹链路。
type captureObserver struct {
	mu     sync.Mutex
	traces []capturedTrace
}

type capturedTrace struct {
	SessionID string
	CallID    string
	RequestID string
	Trace     diagnostics.HookTraceEntry
}

func (c *captureObserver) RecordObservation(diagnostics.Observation)              {}
func (c *captureObserver) RecordRequest(diagnostics.Observation, any, any, []any) {}
func (c *captureObserver) RecordHookTrace(sid, callID, reqID string, t diagnostics.HookTraceEntry) {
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

func newRealAgentWithExt(t *testing.T, bundle *ext.Bundle, reg *agent.Registry) (*agent.Agent, *session.Store, string) {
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
	a := agent.NewWithRegistry(store, reg)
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
