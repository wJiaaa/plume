// task_sink_meta_test.go 验证外部执行引擎 TaskEventSink 直写宿主 TaskLedger、回合收敛、
// MCP 工具名归一化、动态路由提示词以及基于 AgentRegistry 的 EngineDisplayMeta 查询。
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/plugin/runtime/mcpbridge"
)

func TestTurnAccDirectWriteTaskSinkAndLegacyCompat(t *testing.T) {
	ledger := delivery.NewTaskLedger()
	now := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC)
	ledger.SetClock(func() time.Time { return now })

	var legacyEvents []SubagentEvent
	var finishCalls []string

	acc := NewTurnAcc(TurnAccConfig{
		Deps: Deps{
			TaskSink: ledger,
			OnSubagentEvent: func(ev SubagentEvent) {
				legacyEvents = append(legacyEvents, ev)
			},
			OnFinishSubagents: func(sessionID, turnID string, aborted bool) {
				finishCalls = append(finishCalls, sessionID+":"+turnID+":"+boolStr(aborted))
			},
		},
		TurnID:       "turn-eng-1",
		SessionID:    "sess-main-1",
		AgentID:      "eng-vendor-codex",
		HasMCPBridge: true,
		ToolSession: mcpbridge.NewToolSession("plume", []llm.ToolDefinition{
			{Name: "plume.subagents/task"},
		}),
		Model: ModelSpec{ProviderID: "codex", ModelID: "gpt-5.4"},
	})

	// 1. 普通工具与 MCP 归一化工具不应误写入原生子任务账本。
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_start",
		ToolCallID: "call-mcp-1",
		MCPServer:  "plume",
		ToolName:   llm.NewToolNameCodecFromNames([]string{"plume.subagents/task"}).Encode("plume.subagents/task"),
		ToolInput:  json.RawMessage(`{"agent":"explore","prompt":"hello"}`),
	})
	if len(ledger.ListForParent("sess-main-1")) != 0 {
		t.Fatal("non-subagent MCP tool must not be projected into native task ledger")
	}

	// 2. 外部引擎无 ChildSessionID 原生 subagent 流式事件直写 TaskLedger。
	subInput1 := json.RawMessage(`{"provider":"codex","childThreadId":"thr-1","agent":"explorer","description":"Check API","status":"running"}`)
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_use_start",
		ToolCallID: "sub-call-1",
		ToolName:   "subagent",
		ToolInput:  subInput1,
	})
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_output_delta",
		ToolCallID: "sub-call-1",
		ToolName:   "subagent",
		ToolOutput: "→ read deps.go\n→ check turn_acc.go\n",
	})
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_done",
		ToolCallID: "sub-call-1",
		ToolName:   "subagent",
		ToolInput:  json.RawMessage(`{"provider":"codex","toolCalls":4,"status":"completed"}`),
		ToolOutput: "Verified TurnAcc.",
	})

	// 3. 另一条原生子任务保持 running 直到回合结束，测试 Finalize 自动收敛。
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_start",
		ToolCallID: "sub-call-2",
		ToolName:   "subagent",
		ToolInput:  json.RawMessage(`{"label":"Background Checker","prompt":"Audit tests"}`),
	})

	tasks := ledger.ListForParent("sess-main-1")
	if len(tasks) != 2 {
		t.Fatalf("expected 2 native tasks before finalize, got %d", len(tasks))
	}
	if tasks[0].State != delivery.TaskDone || tasks[0].ChildSessionID != "" ||
		tasks[0].Origin != delivery.TaskOriginProviderNative || tasks[0].ResultText != "Verified TurnAcc." ||
		len(tasks[0].ActivityLog) != 2 || tasks[0].ToolCallCount != 4 {
		t.Fatalf("unexpected first native task: %+v", tasks[0])
	}
	if tasks[1].State != delivery.TaskRunning || tasks[1].Provider != "eng-vendor-codex" || tasks[1].ChildSessionID != "" {
		t.Fatalf("unexpected second native task before finalize: %+v", tasks[1])
	}
	if len(legacyEvents) != 4 {
		t.Fatalf("expected legacy OnSubagentEvent called 4 times, got %d", len(legacyEvents))
	}

	// 4. 正常结束回合应通过 TaskSink.FinishEngineTurn 将残留活跃子任务收敛为 done。
	_, err := acc.Finalize(context.Background(), agent.TurnResult{}, pluginapi.EngineTurnResult{StopReason: "done"}, nil)
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	got2, ok := ledger.Get(tasks[1].ID)
	if !ok || got2.State != delivery.TaskDone || !got2.IsReported() {
		t.Fatalf("expected active native task converged to done on normal finalize, got=%+v ok=%v", got2, ok)
	}
	if len(finishCalls) != 1 || finishCalls[0] != "sess-main-1:turn-eng-1:false" {
		t.Fatalf("unexpected legacy OnFinishSubagents calls: %v", finishCalls)
	}
}

func TestTurnAccTaskSinkOnlyAbortedTurnConvergence(t *testing.T) {
	ledger := delivery.NewTaskLedger()
	acc := NewTurnAcc(TurnAccConfig{
		Deps:      Deps{TaskSink: ledger},
		TurnID:    "turn-abort-1",
		SessionID: "sess-abort",
		AgentID:   "eng-acp",
	})

	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_start",
		ToolCallID: "sub-abort-1",
		ToolName:   "subagent",
		ToolInput:  json.RawMessage(`{"provider":"acp","agent":"verifier"}`),
	})

	_, _ = acc.Finalize(context.Background(), agent.TurnResult{}, pluginapi.EngineTurnResult{StopReason: "cancelled"}, errors.New("cancelled"))
	tasks := ledger.ListForParent("sess-abort")
	if len(tasks) != 1 || tasks[0].State != delivery.TaskStopped ||
		tasks[0].StopReason != delivery.TaskStopAborted || tasks[0].IsReported() {
		t.Fatalf("expected aborted turn to stop active native task, got=%+v", tasks)
	}
}

func TestTurnAccNativeSubagentMergesToolUseDeltaInput(t *testing.T) {
	ledger := delivery.NewTaskLedger()
	acc := NewTurnAcc(TurnAccConfig{
		Deps:      Deps{TaskSink: ledger},
		TurnID:    "turn-delta-1",
		SessionID: "sess-delta",
		AgentID:   "eng-claude",
	})
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_use_start",
		ToolCallID: "sub-delta-1",
		ToolName:   "subagent",
	})
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_use_delta",
		ToolCallID: "sub-delta-1",
		ToolName:   "subagent",
		Text:       `{"description":"Audit Auth","prompt":"Check OAuth",`,
	})
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_use_delta",
		ToolCallID: "sub-delta-1",
		ToolName:   "subagent",
		Text:       `"model":"claude-sonnet-4","agent":"reviewer"}`,
	})
	acc.HandleEvent(context.Background(), pluginapi.EngineTurnEvent{
		Kind:       "tool_start",
		ToolCallID: "sub-delta-1",
		ToolName:   "subagent",
	})

	tasks := ledger.ListForParent("sess-delta")
	if len(tasks) != 1 {
		t.Fatalf("expected 1 native task, got %d", len(tasks))
	}
	got := tasks[0]
	if got.Description != "Audit Auth" || got.Prompt != "Check OAuth" || got.Model != "claude-sonnet-4" || got.Agent != "reviewer" {
		t.Fatalf("tool_use_delta partial input must be merged into TaskLedger, got=%+v", got)
	}
}

func TestToolSessionNameResolutionAndExternalEngineToolsPrompt(t *testing.T) {
	defs := []llm.ToolDefinition{
		{Name: "plume.subagents/task"},
		{Name: "plume.side-chat/dispatch_task"},
		{Name: "submit_plan"},
	}
	codec := llm.NewToolNameCodec(defs, nil)
	taskWire := codec.Encode("plume.subagents/task")
	dispatchWire := codec.Encode("plume.side-chat/dispatch_task")
	ts := mcpbridge.NewToolSession("plume", defs)

	cases := []struct {
		server string
		in     string
		want   string
		plume  bool
	}{
		{"plume", dispatchWire, "plume.side-chat/dispatch_task", true},
		{"", "mcp__plume__" + taskWire, "plume.subagents/task", true},
		{"", "mcp_plume_" + dispatchWire, "plume.side-chat/dispatch_task", true},
		{"", "plume:" + dispatchWire, "plume.side-chat/dispatch_task", true},
		{"", "mcp__plume__submit_plan", "submit_plan", true},
		{"github", dispatchWire, dispatchWire, false},
		{"", "mcp__github__submit_plan", "mcp__github__submit_plan", false},
		{"", "read", "read", false},
	}
	for _, tc := range cases {
		got, ok := ts.ResolveExternalToolName(tc.server, tc.in)
		if got != tc.want || ok != tc.plume {
			t.Fatalf("ResolveExternalToolName(%q, %q) = (%q, %v), want (%q, %v)", tc.server, tc.in, got, ok, tc.want, tc.plume)
		}
	}

	if got := ExternalEngineToolsPrompt(nil); got != "" {
		t.Fatalf("expected empty prompt for nil tools, got %q", got)
	}
	if got := ExternalEngineToolsPrompt([]string{"  ", ""}); got != "" {
		t.Fatalf("expected empty prompt for blank tools, got %q", got)
	}

	full := ExternalEngineToolsPrompt([]string{"spawn_session", "task", "stop_subagent", "submit_plan", "plume.side-chat/dispatch_task"})
	for _, want := range []string{
		"<plume_orchestration_routing>",
		"`task`",
		"`stop_subagent`",
		"`spawn_session`",
		"`submit_plan`",
		"`dispatch_task` -> `" + dispatchWire + "`",
		"</plume_orchestration_routing>",
	} {
		if !strings.Contains(full, want) {
			t.Fatalf("prompt missing %q: %s", want, full)
		}
	}
	if strings.Contains(full, "built-in sub-agent") || strings.Contains(full, "plume_direct") {
		t.Fatalf("prompt contains stale hardcoded assumptions: %s", full)
	}

	stopOnly := ExternalEngineToolsPrompt([]string{"stop_subagent"})
	if !strings.Contains(stopOnly, "`stop_subagent`") || strings.Contains(stopOnly, "`task`") {
		t.Fatalf("stop_subagent-only prompt mismatch: %s", stopOnly)
	}

	childPrompt := ExternalEngineToolsPrompt([]string{"yield", "z_custom", "a_custom"})
	if strings.Contains(childPrompt, "`task`") || strings.Contains(childPrompt, "stop_subagent") {
		t.Fatalf("child prompt leaked top-level tools: %s", childPrompt)
	}
	if !strings.Contains(childPrompt, "`yield`") || !strings.Contains(childPrompt, "a_custom, z_custom") {
		t.Fatalf("child prompt missing sorted extra tools: %s", childPrompt)
	}
}

func TestLookupAndListEngineDisplayMeta(t *testing.T) {
	if _, ok := LookupEngineDisplayMeta(nil, "any"); ok {
		t.Fatal("nil AgentRegistry must return false")
	}
	if got := ListEngineDisplayMetas(nil); got != nil {
		t.Fatalf("nil AgentRegistry ListEngineDisplayMetas must return nil, got %+v", got)
	}

	reg := extproviders.NewAgentRegistry(extproviders.AgentRegistryConfig{})
	if _, err := reg.SyncPlugin("vendor.alpha", extproviders.EnginePluginMeta{}, []pluginapi.EngineDecl{
		{
			ID:          "alpha-cli",
			DisplayName: "Alpha Agent CLI",
			Icon:        "terminal",
		},
		{
			ID:   "beta-cli",
			Icon: "cpu",
		},
	}); err != nil {
		t.Fatalf("SyncPlugin failed: %v", err)
	}

	alphaID := extproviders.AgentID("vendor.alpha", "alpha-cli")
	for _, q := range []string{alphaID, strings.ToUpper(alphaID), "alpha-cli", "ALPHA-CLI", "vendor.alpha"} {
		meta, ok := LookupEngineDisplayMeta(reg, q)
		if !ok || meta.DisplayName != "Alpha Agent CLI" || meta.Icon != "terminal" || meta.AgentID != alphaID {
			t.Fatalf("LookupEngineDisplayMeta(%q) mismatch: ok=%v meta=%+v", q, ok, meta)
		}
	}

	// DisplayName 缺省时回退 EngineID。
	betaMeta, ok := LookupEngineDisplayMeta(reg, "beta-cli")
	if !ok || betaMeta.DisplayName != "beta-cli" || betaMeta.Icon != "cpu" {
		t.Fatalf("beta-cli fallback metadata mismatch: ok=%v meta=%+v", ok, betaMeta)
	}

	// 内置默认代理应可查出且排在列表首位。
	defMeta, ok := LookupEngineDisplayMeta(reg, extproviders.DefaultHarnessID)
	if !ok || defMeta.AgentID != extproviders.DefaultHarnessID || defMeta.DisplayName == "" {
		t.Fatalf("default harness metadata mismatch: ok=%v meta=%+v", ok, defMeta)
	}
	if _, ok := LookupEngineDisplayMeta(reg, "unknown-engine"); ok {
		t.Fatal("unknown provider should not match")
	}

	all := ListEngineDisplayMetas(reg)
	if len(all) != 3 || all[0].AgentID != extproviders.DefaultHarnessID || all[1].AgentID != alphaID {
		t.Fatalf("unexpected ListEngineDisplayMetas: %+v", all)
	}
}

func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
