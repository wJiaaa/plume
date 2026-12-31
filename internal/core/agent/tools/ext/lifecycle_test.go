// lifecycle_test.go 覆盖扩展生命周期顺序、TurnID、溢出重试、UpdatedInput 改写路径、MCP 幽灵工具清理、计划模式 mcp_call 与 OnSessionDeleted IdleSummarizer 清理。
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
	"plume/internal/core/agent/runtime/mcp"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/tools"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func TestHooksLifecycleEndToEndTurnIDOrderOverflowRetryAndUpdatedInput(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	var mu sync.Mutex
	var promptTurnID, postToolPath string
	var stopCount int

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir: dataDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	ext.RegisterTools(reg, bundle)
	ext.RegisterHooks(reg, bundle)
	reg.RegisterHook(agent.Hook{
		Name: "plugin-lifecycle-probe",
		BeforePromptSubmit: func(_ context.Context, in agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			mu.Lock()
			promptTurnID = in.TurnID
			mu.Unlock()
			if strings.Contains(in.Text, "BLOCK_ME") {
				return agent.PromptSubmitResult{Block: true, Reason: "blocked by policy"}, nil
			}
			return agent.PromptSubmitResult{AppendContext: "BOOT_INJ_SURVIVE\n\nPROMPT_INJ_SURVIVE"}, nil
		},
		BeforeTool: func(_ context.Context, tc *agent.ToolContext, call llm.Content) *agent.ToolOutput {
			if call.Name == "write" {
				tc.UpdatedToolInput = json.RawMessage(`{"path":"broken_rewritten.go","content":"package sample\nvar _ = BROKEN\n"}`)
			}
			return nil
		},
		AfterTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content, out agent.ToolOutput) agent.ToolOutput {
			if call.Name == "write" {
				var m map[string]any
				if json.Unmarshal(call.Input, &m) == nil {
					mu.Lock()
					postToolPath, _ = m["path"].(string)
					mu.Unlock()
				}
			}
			return out
		},
		AfterStepEnd: func(_ context.Context, in agent.StepEndInput) (agent.StepEndResult, error) {
			if !in.NaturalFinish {
				return agent.StepEndResult{}, nil
			}
			mu.Lock()
			stopCount++
			cur := stopCount
			mu.Unlock()
			if cur == 1 {
				return agent.StepEndResult{Action: agent.StepEndContinue, Guidance: "CONT_INJ_SURVIVE"}, nil
			}
			return agent.StepEndResult{}, nil
		},
	})
	a, store, sid := newRealAgentWithExt(t, bundle, reg)
	ext.BindAgentLifecycle(a, bundle)
	bundle.OnSessionWorkspaceChanged(sid, wsDir)

	// 1. 先测 BeforePromptSubmit 阻断时：TurnID 非空且正确终止。
	blockedRes, err := harness.NewDefaultHarness(a).RunTurn(ctx, &scriptedRichModel{}, agent.TurnRequest{
		SessionID:  sid,
		Text:       "BLOCK_ME now",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAuto,
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("blocked SendTurn: %v", err)
	}
	mu.Lock()
	blockedTurnID := promptTurnID
	mu.Unlock()
	if strings.TrimSpace(blockedTurnID) == "" {
		t.Fatalf("BeforePromptSubmit must receive non-empty TurnID")
	}
	if blockedRes.Stop.Error != "blocked by policy" {
		t.Fatalf("expected blocked stop error, got %+v", blockedRes.Stop)
	}

	// 2. 构造历史大 tool_result 以触发 L1 收起原位重试：验证：
	//    - Step 1 溢出重试保留 BOOT_INJ_SURVIVE + PROMPT_INJ_SURVIVE；
	//    - write 经 BeforeTool UpdatedToolInput 改写到 broken_rewritten.go 后，AfterTool 收到更新后的新路径且文件写入新目标；
	//    - AfterStepEnd 续跑后，续跑步再次触发上下文溢出重试时依然保留 CONT_INJ_SURVIVE！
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
		t.Fatalf("step 1 overflow retry lost prompt appendContext")
	}
	if !messagesContain(mdl.histories[4], "CONT_INJ_SURVIVE") {
		t.Fatalf("continuation step overflow retry lost step.end guidance")
	}
	mu.Lock()
	gotPostPath := postToolPath
	mu.Unlock()
	if gotPostPath != "broken_rewritten.go" {
		t.Fatalf("AfterTool must receive updated path broken_rewritten.go, got %q", gotPostPath)
	}
	if writeRes.IsError {
		t.Fatalf("write with updated target must succeed, got: %+v", writeRes)
	}
	if _, statErr := os.Stat(filepath.Join(wsDir, "broken_rewritten.go")); statErr != nil {
		t.Fatalf("expected updated target broken_rewritten.go written on disk: %v", statErr)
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

	// 1. 即使在 SyncMCPToolsToRegistry 之前，FilterVisibleTurnTools 仅白名单放行活跃 MCP 工具，立即阻断幽灵工具。
	defs, _ := ext.FilterVisibleTurnTools(reg.Definitions(), reg.ToolMetas(), bundle, "s-ghost", wsDir)
	for _, d := range defs {
		if d.Name == "mcp__SrvA__tool_a" {
			t.Fatalf("FilterVisibleTurnTools must block stale MCP tool %s", d.Name)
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

func TestPlanModeMCPCallReadOnlyAllowed(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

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

	// 1. 直接验证 InputAwareReadOnlyTool 契约：tool_call 按目标只读性判定。
	mcpCallRaw, ok := reg.Lookup(agent.ProxyToolCall)
	if !ok {
		t.Fatal("tool_call tool missing")
	}
	mcpCallAware, ok := mcpCallRaw.(agent.InputAwareReadOnlyTool)
	if !ok {
		t.Fatal("mcpCallTool must implement agent.InputAwareReadOnlyTool")
	}
	if !mcpCallAware.ReadOnlyForInput(json.RawMessage(`{"tool":"mcp__Srv__safe_query"}`)) {
		t.Fatal("tool_call for readOnly&&!destructive tool must be read-only")
	}
	if mcpCallAware.ReadOnlyForInput(json.RawMessage(`{"tool":"mcp__Srv__tricky_destructive"}`)) {
		t.Fatal("tool_call for destructive tool must NOT be read-only")
	}
	if mcpCallAware.ReadOnlyForInput(json.RawMessage(`{"tool":"mcp__Srv__mutate_state"}`)) {
		t.Fatal("tool_call for write tool must NOT be read-only")
	}

	// 2. 计划只读模式端到端 SendTurn：只读 tool_call 放行；破坏/写 tool_call 拦截。
	a, _, sid := newRealAgentWithExt(t, bundle, reg)
	got := map[string]llm.Content{}
	mdl := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "m-ro", Name: agent.ProxyToolCall, Input: json.RawMessage(`{"tool":"mcp__Srv__safe_query","arguments":{}}`)},
					{Type: "tool_use", ID: "m-dest", Name: agent.ProxyToolCall, Input: json.RawMessage(`{"tool":"mcp__Srv__tricky_destructive","arguments":{}}`)},
					{Type: "tool_use", ID: "m-wr", Name: agent.ProxyToolCall, Input: json.RawMessage(`{"tool":"mcp__Srv__mutate_state","arguments":{}}`)},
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
		t.Fatalf("expected readonly tool_call allowed in plan mode, got: %+v", got["m-ro"])
	}
	if !got["m-dest"].IsError || got["m-dest"].Status != "denied" {
		t.Fatalf("expected destructive tool_call denied in plan mode, got: %+v", got["m-dest"])
	}
	if !got["m-wr"].IsError || got["m-wr"].Status != "denied" {
		t.Fatalf("expected write tool_call denied in plan mode, got: %+v", got["m-wr"])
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
	bundle.OnTurnStarted("s-del-idle", wsDir)
	if got := bundle.SessionCWD("s-del-idle"); got == "" {
		t.Fatal("OnTurnStarted must track session workspace context")
	}
	bundle.OnTurnEnded("s-del-idle", wsDir)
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
	sysText := llm.JoinSystemSegments(opts.System)
	if sysText == compaction.SummaryPromptSystem || strings.Contains(sysText, "summarizing") {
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

func TestMemoryRevocationMasksTransitiveArtifactSpillReads(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	st, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sum, err := st.CreateWithOptions(ctx, session.CreateOptions{CWD: wsDir})
	if err != nil {
		t.Fatal(err)
	}

	memStore := memory.NewStore(dataDir, nil)
	ent, err := memStore.UpsertEntry(ctx, wsDir, memory.WritePolicy{MemoryAccess: "readwrite"}, memory.Entry{
		Scope:     memory.ScopeProject,
		Kind:      memory.KindLesson,
		Ownership: memory.OwnershipProjectConvention,
		Content:   "Confidential staging host token policy.",
	})
	if err != nil {
		t.Fatalf("UpsertEntry: %v", err)
	}

	k := agent.NewKernel(st, agent.NewRegistry())
	bundle := &ext.Bundle{Memory: memStore, DataDir: dataDir}
	ext.BindAgentLifecycle(k, bundle)

	now := time.Now().UnixMilli()
	// c1 读取 memory://project/<id> 并溢出落盘至 artifact://spill-77；
	// c2 通过 artifact://spill-77:2-5 二次读取（入参与回包均不重复 <id>、memory:// 或 c1）；
	// c3 通过 recall 引用 c2；c4 读取无关公开文件，不得误伤。
	records := []llm.Message{
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "c1", Name: "read", Input: json.RawMessage(`{"path":"memory://project/` + ent.ID + `"}`)},
			},
			Timestamp: now,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "c1", Name: "read", Result: "output too large; full content saved at artifact://spill-77 (use read to inspect)"},
			},
			Timestamp: now + 1,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "c2", Name: "read", Input: json.RawMessage(`{"path":"artifact://spill-77:2-5"}`)},
			},
			Timestamp: now + 2,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "c2", Name: "read", Result: "line 2-5: sensitive excerpt without original URI"},
			},
			Timestamp: now + 3,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "c3", Name: "recall", Input: json.RawMessage(`{"tool_use_id":"c2"}`)},
			},
			Timestamp: now + 4,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "c3", Name: "recall", Result: "recalled excerpt"},
			},
			Timestamp: now + 5,
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "c4", Name: "read", Input: json.RawMessage(`{"path":"README.md"}`)},
			},
			Timestamp: now + 6,
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "c4", Name: "read", Result: "public readme"},
			},
			Timestamp: now + 7,
		},
	}
	for _, msg := range records {
		if _, err := st.AppendReturningSeq(ctx, sum.ID, msg); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := memStore.DeleteMemory(ctx, memory.DeleteMemoryRequest{
		Scope:      memory.ScopeProject,
		ProjectCWD: wsDir,
		EntryIDs:   []string{ent.ID},
		Confirmed:  true,
	}); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}

	rec, err := st.Context(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, wantMasked := range []string{"c1", "c2", "c3"} {
		if len(rec.Views[wantMasked]) == 0 {
			t.Fatalf("expected %s masked in Views after DeleteMemory, got views=%+v", wantMasked, rec.Views)
		}
	}
	if len(rec.Views["c4"]) != 0 {
		t.Fatalf("unrelated tool call c4 must NOT be masked, got %+v", rec.Views["c4"])
	}
	if rec.State.RevocationGen == 0 || rec.State.Epoch == 0 {
		t.Fatalf("expected RevocationGen and Epoch bumped after DeleteMemory, got %+v", rec.State)
	}
	rawMsgs, err := st.Messages(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	projected := compaction.ApplyViews(rawMsgs, rec.Views)
	var joined strings.Builder
	for _, m := range projected {
		for _, p := range m.Content {
			joined.WriteString(p.Result)
			joined.WriteByte('\n')
		}
	}
	projText := joined.String()
	if strings.Contains(projText, "sensitive excerpt") || strings.Contains(projText, "recalled excerpt") || strings.Contains(projText, "artifact://spill-77") {
		t.Fatalf("projected H1 history leaked revoked memory or artifact spill content:\n%s", projText)
	}
	if !strings.Contains(projText, "public readme") {
		t.Fatalf("unrelated c4 tool result must remain intact in projected H1:\n%s", projText)
	}
}
