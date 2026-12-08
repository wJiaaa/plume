// ext_lifecycle_regression_test.go 回归覆盖 Wave 4B P1 生命周期顺序/TurnID/溢出重试/UpdatedInput写后LSP诊断、MCP幽灵工具清理、计划模式 mcp_call/lsp 与 OnSessionDeleted IdleSummarizer 清理。
package ext_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/lsp"
	"plume/internal/core/agent/runtime/mcp"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/tools"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func TestHooksLifecycleEndToEndTurnIDOrderOverflowRetryAndLSPPostWriteUpdatedInput(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	var mu sync.Mutex
	var events []hooks.Event
	var promptTurnID, postToolPath string
	var stopCount int

	hookExec := &fakeHookExecutor{
		handler: func(_ context.Context, req hooks.ExecRequest) hooks.ExecResult {
			mu.Lock()
			events = append(events, req.Event)
			mu.Unlock()
			var p map[string]any
			_ = json.Unmarshal(req.Stdin, &p)
			switch req.Event {
			case hooks.EventSessionStart:
				return hooks.ExecResult{Stdout: []byte(`{"additionalContext":"BOOT_INJ_SURVIVE"}`)}
			case hooks.EventUserPromptSubmit:
				mu.Lock()
				promptTurnID, _ = p["turn_id"].(string)
				mu.Unlock()
				if txt, _ := p["prompt"].(string); strings.Contains(txt, "BLOCK_ME") {
					return hooks.ExecResult{Stdout: []byte(`{"decision":"block","reason":"blocked by policy"}`)}
				}
				return hooks.ExecResult{Stdout: []byte(`{"additionalContext":"PROMPT_INJ_SURVIVE"}`)}
			case hooks.EventPreToolUse:
				// 将 write 的目标文件合法改写为工作区内的 broken_rewritten.go。
				if name, _ := p["tool_name"].(string); name == "write" {
					return hooks.ExecResult{Stdout: []byte(`{"updatedInput":{"path":"broken_rewritten.go","content":"package sample\nvar _ = BROKEN\n"}}`)}
				}
			case hooks.EventPostToolUse:
				if ti, ok := p["tool_input"].(map[string]any); ok {
					mu.Lock()
					postToolPath, _ = ti["path"].(string)
					mu.Unlock()
				}
			case hooks.EventStop:
				mu.Lock()
				stopCount++
				cur := stopCount
				mu.Unlock()
				if cur == 1 {
					return hooks.ExecResult{Stdout: []byte(`{"decision":"block","reason":"verify again","additionalContext":"CONT_INJ_SURVIVE"}`)}
				}
			}
			return hooks.ExecResult{ExitCode: 0}
		},
	}

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:       dataDir,
		HooksExecutor: hookExec,
		LSPOptions: lsp.Options{
			ServerOverrides:  mockGoLSPOverride(),
			PostWriteTimeout: 2 * time.Second,
			StartupTimeout:   5 * time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	if err := bundle.HooksStore.SaveUserHooks(hooks.HookSet{
		Events: map[hooks.Event][]hooks.MatcherGroup{
			hooks.EventSessionStart:     {{Hooks: []hooks.HookDefinition{{Name: "h-start", Command: "start"}}}},
			hooks.EventUserPromptSubmit: {{Hooks: []hooks.HookDefinition{{Name: "h-prompt", Command: "prompt"}}}},
			hooks.EventPreToolUse:       {{Hooks: []hooks.HookDefinition{{Name: "h-pre", Command: "pre"}}}},
			hooks.EventPostToolUse:      {{Hooks: []hooks.HookDefinition{{Name: "h-post", Command: "post"}}}},
			hooks.EventStop:             {{Hooks: []hooks.HookDefinition{{Name: "h-stop", Command: "stop"}}}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	ext.RegisterTools(reg, bundle)
	ext.RegisterHooks(reg, bundle)
	a, store, sid := newRealAgentWithExt(t, bundle, reg)
	ext.BindAgentLifecycle(a, bundle)
	bundle.OnSessionWorkspaceChanged(sid, wsDir)

	// 预热工作区 mock Go LSP 客户端，使后续 write 写后诊断钩子能实时收集诊断。
	if err := os.WriteFile(filepath.Join(wsDir, "seed.go"), []byte("package sample\nfunc seed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if lspT, ok := reg.Lookup("lsp"); ok {
		warm := lspT.Execute(ctx, makeToolContext(sid, wsDir, dataDir, agent.PermissionAuto, false), json.RawMessage(`{"operation":"definition","path":"seed.go","symbol":"seed"}`))
		if warm.IsError {
			t.Fatalf("warmup lsp failed: %+v", warm)
		}
	}

	// 1. 先测 UserPromptSubmit 阻断时：TurnID 非空且 HasIssuesInTurn(sid, turnID) 精确命中！
	if _, err := harness.NewDefaultHarness(a).RunTurn(ctx, &scriptedRichModel{}, agent.TurnRequest{
		SessionID:  sid,
		Text:       "BLOCK_ME now",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("blocked SendTurn: %v", err)
	}
	mu.Lock()
	blockedTurnID := promptTurnID
	firstTwo := append([]hooks.Event(nil), events...)
	mu.Unlock()
	if len(firstTwo) < 2 || firstTwo[0] != hooks.EventSessionStart || firstTwo[1] != hooks.EventUserPromptSubmit {
		t.Fatalf("expected SessionStart before UserPromptSubmit, got: %v", firstTwo)
	}
	if strings.TrimSpace(blockedTurnID) == "" {
		t.Fatalf("UserPromptSubmit must receive non-empty TurnID")
	}
	if !bundle.Hooks.Records().HasIssuesInTurn(sid, blockedTurnID) {
		t.Fatalf("HasIssuesInTurn(%q, %q) must be true after UserPromptSubmit block", sid, blockedTurnID)
	}

	// 2. 构造历史大 tool_result 以触发 L1 收起原位重试：验证：
	//    - Step 1 溢出重试保留 BOOT_INJ_SURVIVE + PROMPT_INJ_SURVIVE；
	//    - write 经 PreToolUse UpdatedInput 改写到 broken_rewritten.go 后，PostToolUse 与 plume.lsp 检查新路径并附加错误诊断；
	//    - Stop 钩子触发续跑后，续跑步再次触发上下文溢出重试时依然保留 CONT_INJ_SURVIVE！
	_ = store.Append(ctx, sid, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "seed"}}})
	_ = store.Append(ctx, sid, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "seed-1", Name: "read", Input: json.RawMessage(`{}`)}}})
	_ = store.Append(ctx, sid, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "seed-1", Name: "read", Result: strings.Repeat("SEED_A ", 4000)}}})
	_ = store.Append(ctx, sid, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "seed-2", Name: "read", Input: json.RawMessage(`{}`)}}})
	_ = store.Append(ctx, sid, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "seed-2", Name: "read", Result: strings.Repeat("SEED_B ", 4000)}}})
	_ = store.Append(ctx, sid, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "seeded"}}})

	mdl := &scriptedOverflowModel{
		steps: []overflowStep{
			{err: errors.New("prompt is too long: 210000 tokens > 200000 maximum")},
			{reply: llm.Message{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "w-upd",
					Name:  "write",
					Input: json.RawMessage(`{"path":"orig_clean.go","content":"package sample\n"}`),
				}},
				StopReason: llm.StopToolUse,
			}},
			{reply: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "first finish"}}, StopReason: llm.StopDone}},
			// Stop 续跑步：再次触发溢出重试，验证 SlotContinuation 挂起注入保留！
			{err: errors.New("prompt is too long: 210000 tokens > 200000 maximum")},
			{reply: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "final finish"}}, StopReason: llm.StopDone}},
		},
	}

	var writeRes llm.Content
	if _, err := harness.NewDefaultHarness(a).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:    sid,
		Text:         "write and verify",
		WindowTokens: 32000,
		Scope:        workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission:   agent.PermissionAuto,
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) {
			if call.ID == "w-upd" {
				writeRes = res
			}
		},
	}); err != nil {
		t.Fatalf("SendTurn overflow+updatedInput: %v", err)
	}

	if len(mdl.histories) < 5 {
		t.Fatalf("expected 5 model invocations (2 overflows + 3 normal), got %d", len(mdl.histories))
	}
	if !messagesContain(mdl.histories[1], "BOOT_INJ_SURVIVE") || !messagesContain(mdl.histories[1], "PROMPT_INJ_SURVIVE") {
		t.Fatalf("step 1 overflow retry lost SessionStart/UserPromptSubmit hook injections")
	}
	if !messagesContain(mdl.histories[4], "CONT_INJ_SURVIVE") {
		t.Fatalf("continuation step overflow retry lost SlotContinuation hook injection")
	}
	mu.Lock()
	gotPostPath := postToolPath
	mu.Unlock()
	if gotPostPath != "broken_rewritten.go" {
		t.Fatalf("PostToolUse must receive updated path broken_rewritten.go, got %q", gotPostPath)
	}
	if writeRes.IsError || !strings.Contains(writeRes.Result, "undefined identifier BROKEN") {
		t.Fatalf("plume.lsp AfterTool must diagnose updated target broken_rewritten.go, got: %+v", writeRes)
	}
}

func TestMCPDownServerToolsPurgedFromRegistryAndFilterTurnTools(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	trA := &memMCPTransport{tools: []mcptransport.RawTool{{Name: "tool_a", Description: "A"}}}
	trB := &memMCPTransport{tools: []mcptransport.RawTool{{Name: "tool_b", Description: "B"}}}

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:             dataDir,
		MCPEnvProvider:      os.Environ,
		MCPTransportFactory: makeMCPFactory(map[string]*memMCPTransport{"a": trA, "b": trB}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	bundle.MCP.Sync([]mcp.ServerConfig{
		{ID: "a", Name: "SrvA", Enabled: true, Transport: mcp.TransportStdio, Command: "mock"},
		{ID: "b", Name: "SrvB", Enabled: true, Transport: mcp.TransportStdio, Command: "mock"},
	}, false)
	waitUntil(t, 3*time.Second, "both mcp connected", func() bool { return len(bundle.MCP.Tools()) == 2 })

	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	ext.RegisterTools(reg, bundle)

	if _, ok := reg.Lookup("mcp__SrvA__tool_a"); !ok {
		t.Fatal("expected mcp__SrvA__tool_a registered")
	}

	// 禁用/下线 SrvA。
	bundle.MCP.Sync([]mcp.ServerConfig{
		{ID: "b", Name: "SrvB", Enabled: true, Transport: mcp.TransportStdio, Command: "mock"},
	}, false)
	waitUntil(t, 3*time.Second, "SrvA disconnected", func() bool { return len(bundle.MCP.Tools()) == 1 })

	// 1. 即使在 SyncMCPToolsToRegistry 之前，FilterTurnTools 仅白名单放行活跃 DirectTools，立即阻断幽灵工具。
	defs, _, _ := ext.FilterTurnTools(reg.Definitions(), reg.ToolMetas(), bundle, "s-ghost", wsDir)
	for _, d := range defs {
		if d.Name == "mcp__SrvA__tool_a" {
			t.Fatalf("FilterTurnTools must block stale MCP tool %s", d.Name)
		}
	}

	// 2. SyncMCPToolsToRegistry 彻底从 Registry 清除幽灵工具，同时保留活跃工具与核心工具。
	if n := ext.SyncMCPToolsToRegistry(reg, bundle); n != 1 {
		t.Fatalf("expected 1 active MCP tool synced, got %d", n)
	}
	if _, ok := reg.Lookup("mcp__SrvA__tool_a"); ok {
		t.Fatal("stale mcp__SrvA__tool_a remained in Registry")
	}
	if _, ok := reg.Lookup("mcp__SrvB__tool_b"); !ok {
		t.Fatal("active mcp__SrvB__tool_b must remain in Registry")
	}
	if _, ok := reg.Lookup("read"); !ok {
		t.Fatal("builtin read tool must remain in Registry")
	}
}

func TestPlanModeMCPCallReadOnlyAllowedAndLSPRenameNotBatchedConcurrently(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	goFile := filepath.Join(wsDir, "sample.go")
	if err := os.WriteFile(goFile, []byte("package sample\nfunc oldName() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tr := &memMCPTransport{
		tools: []mcptransport.RawTool{
			{
				Name:        "safe_query",
				Description: "readonly query",
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(true), DestructiveHint: boolPtr(false)},
			},
			{
				Name:        "tricky_destructive",
				Description: "destructive",
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(true), DestructiveHint: boolPtr(true)},
			},
			{
				Name:        "mutate_state",
				Description: "write tool",
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(false)},
			},
		},
	}

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:             dataDir,
		MCPEnvProvider:      os.Environ,
		MCPTransportFactory: makeMCPFactory(map[string]*memMCPTransport{"srv": tr}),
		LSPOptions: lsp.Options{
			ServerOverrides: mockGoLSPOverride(),
			StartupTimeout:  5 * time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bundle.Close(ctx) }()
	bundle.MCP.Sync([]mcp.ServerConfig{
		{ID: "srv", Name: "Srv", Enabled: true, TrustReadOnly: true, Transport: mcp.TransportStdio, Command: "mock"},
	}, false)
	waitUntil(t, 3*time.Second, "srv tools ready", func() bool { return len(bundle.MCP.Tools()) == 3 })

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)

	// 1. 直接验证 InputAwareReadOnlyTool 契约：lsp(rename)=false, lsp(definition)=true；mcp_call 按目标只读性判定。
	lspRaw, ok := reg.Lookup("lsp")
	if !ok {
		t.Fatal("lsp tool missing")
	}
	lspAware, ok := lspRaw.(agent.InputAwareReadOnlyTool)
	if !ok {
		t.Fatal("lspTool must implement agent.InputAwareReadOnlyTool")
	}
	if lspAware.ReadOnlyForInput(json.RawMessage(`{"operation":"rename","path":"sample.go","new_name":"x"}`)) {
		t.Fatal("lsp(rename) must NOT be read-only")
	}
	if !lspAware.ReadOnlyForInput(json.RawMessage(`{"operation":"definition","path":"sample.go","symbol":"oldName"}`)) {
		t.Fatal("lsp(definition) must be read-only")
	}

	mcpCallRaw, ok := reg.Lookup("mcp_call")
	if !ok {
		t.Fatal("mcp_call tool missing")
	}
	mcpCallAware, ok := mcpCallRaw.(agent.InputAwareReadOnlyTool)
	if !ok {
		t.Fatal("mcpCallTool must implement agent.InputAwareReadOnlyTool")
	}
	if !mcpCallAware.ReadOnlyForInput(json.RawMessage(`{"tool":"mcp__Srv__safe_query"}`)) {
		t.Fatal("mcp_call for readOnly&&!destructive tool must be read-only")
	}
	if mcpCallAware.ReadOnlyForInput(json.RawMessage(`{"tool":"mcp__Srv__tricky_destructive"}`)) {
		t.Fatal("mcp_call for destructive tool must NOT be read-only")
	}
	if mcpCallAware.ReadOnlyForInput(json.RawMessage(`{"tool":"mcp__Srv__mutate_state"}`)) {
		t.Fatal("mcp_call for write tool must NOT be read-only")
	}

	// 2. 计划只读模式端到端 SendTurn：只读 mcp_call 与 lsp(definition) 放行；破坏/写 mcp_call 与 lsp(rename) 拦截。
	a, _, sid := newRealAgentWithExt(t, bundle, reg)
	got := map[string]llm.Content{}
	mdl := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "m-ro", Name: "mcp_call", Input: json.RawMessage(`{"tool":"mcp__Srv__safe_query","arguments":{}}`)},
					{Type: "tool_use", ID: "m-dest", Name: "mcp_call", Input: json.RawMessage(`{"tool":"mcp__Srv__tricky_destructive","arguments":{}}`)},
					{Type: "tool_use", ID: "m-wr", Name: "mcp_call", Input: json.RawMessage(`{"tool":"mcp__Srv__mutate_state","arguments":{}}`)},
					{Type: "tool_use", ID: "l-def", Name: "lsp", Input: json.RawMessage(`{"operation":"definition","path":"sample.go","symbol":"oldName"}`)},
					{Type: "tool_use", ID: "l-ren", Name: "lsp", Input: json.RawMessage(`{"operation":"rename","path":"sample.go","symbol":"oldName","new_name":"newName"}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone},
		},
	}
	if _, err := harness.NewDefaultHarness(a).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sid,
		Text:       "plan check",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAuto,
		Prompt:     agent.PromptConfig{ReadOnly: true},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) { got[call.ID] = res },
	}); err != nil {
		t.Fatalf("SendTurn plan: %v", err)
	}
	if got["m-ro"].IsError || !strings.Contains(got["m-ro"].Result, "ok:safe_query") {
		t.Fatalf("expected readonly mcp_call allowed in plan mode, got: %+v", got["m-ro"])
	}
	if !got["m-dest"].IsError || got["m-dest"].Status != "denied" {
		t.Fatalf("expected destructive mcp_call denied in plan mode, got: %+v", got["m-dest"])
	}
	if !got["m-wr"].IsError || got["m-wr"].Status != "denied" {
		t.Fatalf("expected write mcp_call denied in plan mode, got: %+v", got["m-wr"])
	}
	if got["l-def"].IsError || !strings.Contains(got["l-def"].Result, "sample.go") {
		t.Fatalf("expected lsp(definition) allowed in plan mode, got: %+v", got["l-def"])
	}
	if !got["l-ren"].IsError || got["l-ren"].Status != "denied" {
		t.Fatalf("expected lsp(rename) denied in plan mode, got: %+v", got["l-ren"])
	}

	// 3. 正常模式下批处理 [lsp(definition), lsp(rename), lsp(definition)]：
	//    验证 lsp(rename) 绝不与前后只读查询混入并发组（rename 开始时前一个已完成，后一个尚未开始）。
	var seqMu sync.Mutex
	var timeline []string
	mdlOrder := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "def-1", Name: "lsp", Input: json.RawMessage(`{"operation":"definition","path":"sample.go","symbol":"oldName"}`)},
					{Type: "tool_use", ID: "ren-2", Name: "lsp", Input: json.RawMessage(`{"operation":"rename","path":"sample.go","symbol":"oldName","new_name":"renamedSym"}`)},
					{Type: "tool_use", ID: "def-3", Name: "lsp", Input: json.RawMessage(`{"operation":"definition","path":"sample.go","symbol":"oldName"}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone},
		},
	}
	if _, err := harness.NewDefaultHarness(a).RunTurn(ctx, mdlOrder, agent.TurnRequest{
		SessionID:  sid,
		Text:       "serial rename check",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}, agent.TurnCallbacks{
		OnToolStart: func(call llm.Content) {
			seqMu.Lock()
			timeline = append(timeline, "start:"+call.ID)
			seqMu.Unlock()
		},
		OnToolDone: func(call llm.Content, _ llm.Content) {
			seqMu.Lock()
			timeline = append(timeline, "done:"+call.ID)
			seqMu.Unlock()
		},
	}); err != nil {
		t.Fatalf("SendTurn serial rename: %v", err)
	}
	wantTimeline := []string{"start:def-1", "done:def-1", "start:ren-2", "done:ren-2", "start:def-3", "done:def-3"}
	if strings.Join(timeline, ",") != strings.Join(wantTimeline, ",") {
		t.Fatalf("lsp(rename) must be isolated from read-only concurrent batches!\nwant: %v\ngot:  %v", wantTimeline, timeline)
	}
}

func TestOnSessionDeletedCleansIdleSummarizer(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	var sumCalls atomic.Int32

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:     dataDir,
		MemoryClock: func() time.Time { return now },
		SessionSource: staticEndedSource{sessions: []memory.EndedSession{{
			ID:      "s-del-idle",
			CWD:     wsDir,
			EndedAt: now,
			Messages: []memory.TranscriptMessage{{
				Role:   "user",
				Blocks: []memory.TranscriptBlock{{Type: "text", Text: "remember this"}},
			}},
		}}},
		Summarizer:                countingSummarizer{calls: &sumCalls},
		DisableIdleSummarizerLoop: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	cfg := memory.DefaultSettings()
	cfg.ProjectEnabled = true
	cfg.AutoSummarizeEnabled = true
	if err := bundle.Memory.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}

	bundle.OnSessionWorkspaceChanged("s-del-idle", wsDir)
	bundle.IdleSummarizer.MarkSessionActive("s-del-idle", wsDir)
	bundle.OnSessionDeleted("s-del-idle")

	now = now.Add(10 * time.Minute)
	out, err := bundle.IdleSummarizer.TickOnce(ctx)
	if err != nil {
		t.Fatalf("TickOnce: %v", err)
	}
	if out.SkippedReason != "no_recent_project" || sumCalls.Load() != 0 {
		t.Fatalf("expected deleted session purged from IdleSummarizer (SkippedReason=no_recent_project, calls=0), got out=%+v calls=%d", out, sumCalls.Load())
	}
}

type overflowStep struct {
	reply llm.Message
	err   error
}

type scriptedOverflowModel struct {
	mu        sync.Mutex
	steps     []overflowStep
	idx       int
	histories [][]llm.Message
}

func (m *scriptedOverflowModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *scriptedOverflowModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	if opts.System == compaction.SummaryPromptSystem || strings.Contains(opts.System, "summarizing") {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "## Goal\nContinue session.\n## Constraints\nPreserve hooks.\n## Progress\nSeeded.\n## Decisions\nNone.\n## Next Steps\nWrite and verify.\n## Important Context\nNone."}},
			StopReason: llm.StopDone,
		}, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.histories = append(m.histories, append([]llm.Message(nil), history...))
	if m.idx >= len(m.steps) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone}, nil
	}
	st := m.steps[m.idx]
	m.idx++
	if st.err != nil {
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopError}, st.err
	}
	return st.reply, nil
}

func messagesContain(msgs []llm.Message, needle string) bool {
	for _, m := range msgs {
		if strings.Contains(m.Text(), needle) {
			return true
		}
	}
	return false
}

type staticEndedSource struct {
	sessions []memory.EndedSession
}

func (s staticEndedSource) ListEndedSessions(context.Context) ([]memory.EndedSession, error) {
	return s.sessions, nil
}

type countingSummarizer struct {
	calls *atomic.Int32
}

func (c countingSummarizer) Summarize(context.Context, memory.SummarizeRequest) (memory.SummarizeResult, error) {
	c.calls.Add(1)
	return memory.SummarizeResult{Content: "## Summary\nshould not run"}, nil
}
