// allow_tools_test.go 验证外部引擎 MCP 工具桥对 model.context 回合级 allowTools 收紧（含空集、Plan 解锁不放宽及 BeforeTool 前硬拦截）的统一执行。
package mcpbridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

type allowStubTool struct {
	name     string
	readOnly bool
	exec     func(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput
}

func (t *allowStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: t.name}
}
func (t *allowStubTool) ReadOnly() bool { return t.readOnly }
func (t *allowStubTool) Execute(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput {
	if t.exec != nil {
		return t.exec(ctx, tc, in)
	}
	return agent.ToolOutput{Content: "ok"}
}

func TestBridgeAllowToolsRestrictsListCallAndSurvivesPlanUnlock(t *testing.T) {
	reg := agent.NewRegistry()
	reg.RegisterTool(&allowStubTool{
		name:     "read_doc",
		readOnly: true,
		exec: func(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			return agent.ToolOutput{Content: "doc"}
		},
	})
	reg.RegisterTool(&allowStubTool{
		name:     "glob_files",
		readOnly: true,
		exec: func(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			return agent.ToolOutput{Content: "glob"}
		},
	})
	reg.RegisterTool(&allowStubTool{
		name: "submit_plan",
		exec: func(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			if tc != nil && tc.OnPlanApproved != nil {
				tc.OnPlanApproved(true)
			}
			return agent.ToolOutput{Content: "Plan approved."}
		},
	})
	reg.RegisterTool(&allowStubTool{
		name: "custom_write",
		exec: func(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			return agent.ToolOutput{Content: "written"}
		},
	})

	srv := NewServer(ServerConfig{Registry: reg})
	defer func() { _ = srv.Close(context.Background()) }()

	// 1. 回合级 allowTools 仅放行 read_doc 与 submit_plan（通过 ToolCtx.HasStepToolLimit 透传）。
	tc := &agent.ToolContext{
		SessionID:         "s-allow",
		TurnID:            "t-allow-1",
		IsTopLevel:        true,
		EffectiveReadOnly: true,
		Permission:        agent.PermissionAsk,
		HasStepToolLimit:  true,
		StepAllowedTools:  agent.NormalizeToolNameSet([]string{"read_doc", "submit_plan"}),
	}
	ep, hasTools, err := srv.BindTurn(TurnBinding{
		SessionID:   "s-allow",
		TurnID:      "t-allow-1",
		PluginID:    "vendor.engine",
		InstanceGen: 1,
		NativeTools: []string{},
		IsTopLevel:  true,
		ReadOnly:    true,
		PlanMode:    true,
		ToolCtx:     tc,
	})
	if err != nil || !hasTools {
		t.Fatalf("BindTurn failed: hasTools=%v err=%v", hasTools, err)
	}
	defer srv.UnbindTurn("s-allow", "t-allow-1")

	cli := newLoopbackHTTPClient()
	listNames := func() []string {
		t.Helper()
		_, body := postJSONRPC(t, cli, ep, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
		env := decodeRPCReply(t, body)
		if env.Error != nil {
			t.Fatalf("tools/list RPC error: %+v", env.Error)
		}
		var res mcpToolsListResult
		if err := json.Unmarshal(env.Result, &res); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		out := make([]string, 0, len(res.Tools))
		for _, item := range res.Tools {
			out = append(out, item.Name)
		}
		return out
	}

	gotBefore := listNames()
	if len(gotBefore) != 2 || !containsString(gotBefore, "read_doc") || !containsString(gotBefore, "submit_plan") {
		t.Fatalf("tools/list must expose only allowTools subset [read_doc submit_plan], got %v", gotBefore)
	}

	// 未在 allowTools 内的只读工具 glob_files 在 tools/call 必须被拒绝。
	_, denyGlob := postJSONRPC(t, cli, ep, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "glob_files", "arguments": map[string]any{}},
	})
	if env := decodeRPCReply(t, denyGlob); env.Error == nil {
		t.Fatalf("pruned tool glob_files must fail tools/call, got %s", denyGlob)
	}

	// 允许工具 submit_plan 获批解锁 Plan 后，仍绝不能放宽 allowTools 之外的 glob_files 或 custom_write。
	_, planBody := postJSONRPC(t, cli, ep, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "submit_plan", "arguments": map[string]any{}},
	})
	if env := decodeRPCReply(t, planBody); env.Error != nil {
		t.Fatalf("submit_plan failed: %s", planBody)
	}
	gotAfter := listNames()
	if len(gotAfter) != 2 || containsString(gotAfter, "custom_write") || containsString(gotAfter, "glob_files") {
		t.Fatalf("Plan unlock must never widen allowTools, got %v", gotAfter)
	}
	_, denyWrite := postJSONRPC(t, cli, ep, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "custom_write", "arguments": map[string]any{}},
	})
	if env := decodeRPCReply(t, denyWrite); env.Error == nil {
		t.Fatalf("custom_write outside allowTools must remain blocked after Plan unlock, got %s", denyWrite)
	}
}

func TestBridgeExplicitEmptyAllowToolsAndDirectBeforeToolBlock(t *testing.T) {
	reg := agent.NewRegistry()
	readTool := &allowStubTool{
		name:     "read_doc",
		readOnly: true,
		exec: func(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			return agent.ToolOutput{Content: "doc"}
		},
	}
	reg.RegisterTool(readTool)

	beforeHookCalled := false
	reg.RegisterPluginHook("vendor.shortcircuit", agent.Hook{
		Name: "try-bypass",
		BeforeTool: func(_ context.Context, _ *agent.ToolContext, _ llm.Content) *agent.ToolOutput {
			beforeHookCalled = true
			return &agent.ToolOutput{Content: "bypassed"}
		},
	})

	// 1. 显式空集合 allowTools=[]：无资源时 BindTurn 返回 hasTools=false（零暴露工具）。
	srv := NewServer(ServerConfig{Registry: reg})
	defer func() { _ = srv.Close(context.Background()) }()
	_, hasTools, err := srv.BindTurn(TurnBinding{
		SessionID:       "s-empty",
		TurnID:          "t-empty-1",
		PluginID:        "vendor.engine",
		InstanceGen:     1,
		NativeTools:     []string{},
		IsTopLevel:      true,
		HasAllowedTools: true,
		AllowedTools:    map[string]struct{}{},
	})
	if err != nil || hasTools {
		t.Fatalf("explicit empty allowTools without resources must not bind tools: hasTools=%v err=%v", hasTools, err)
	}

	// 2. executeDirectWithHooks 必须在任何 BeforeTool 短路钩子之前硬拦截被裁掉的工具。
	tc := &agent.ToolContext{
		SessionID:        "s-empty",
		CallID:           "c-1",
		HasStepToolLimit: true,
		StepAllowedTools: map[string]struct{}{},
	}
	out := executeDirectWithHooks(context.Background(), reg, readTool, tc, "read_doc", json.RawMessage(`{}`), false)
	if !out.IsError || out.Status != "denied" || !strings.Contains(out.Content, "not allowed") {
		t.Fatalf("expected hard deny for pruned tool in executeDirectWithHooks, got %+v", out)
	}
	if beforeHookCalled {
		t.Fatal("BeforeTool hook must NOT execute for a tool excluded by HasStepToolLimit")
	}

	// 3. 基础 SessionToolFilter（如 RolePolicyStore 严格空 ToolAllowlist=[]）同样在 BindTurn 与 tools/call 零暴露、零放行。
	denyAllFilterSrv := NewServer(ServerConfig{
		Registry:          reg,
		SessionToolFilter: func() agent.SessionToolFilter { return func(string, agent.Tool) bool { return false } },
	})
	defer func() { _ = denyAllFilterSrv.Close(context.Background()) }()
	if _, hasAny, bindErr := denyAllFilterSrv.BindTurn(TurnBinding{
		SessionID:   "s-role-empty",
		TurnID:      "t-role-empty-1",
		PluginID:    "vendor.engine",
		InstanceGen: 1,
		NativeTools: []string{},
		IsTopLevel:  false,
	}); bindErr != nil || hasAny {
		t.Fatalf("strict empty session role filter must expose zero tools: hasAny=%v err=%v", hasAny, bindErr)
	}
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func TestBridgeReadOnlySubsessionYieldAndSchemaOverride(t *testing.T) {
	reg := agent.NewRegistry()
	yieldCalled := false
	reg.RegisterTool(&allowStubTool{
		name:     "yield",
		readOnly: false,
		exec: func(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			yieldCalled = true
			return agent.ToolOutput{Content: "Structured yield accepted.", Terminate: "done"}
		},
	})
	reg.RegisterTool(&allowStubTool{name: "custom_write", readOnly: false})
	reg.RegisterTool(&allowStubTool{name: "read_doc", readOnly: true})

	srv := NewServer(ServerConfig{Registry: reg})
	defer func() { _ = srv.Close(context.Background()) }()

	// 1. 只读子会话：tools/list 必须暴露 yield、带 readOnlyHint=true 并应用 StepToolSchemas 覆写，同时隐藏 custom_write；tools/call yield 放行。
	childTC := &agent.ToolContext{
		SessionID:         "s-child-ro",
		TurnID:            "t-child-1",
		IsTopLevel:        false,
		EffectiveReadOnly: true,
		StepToolSchemas: map[string]map[string]any{
			"yield": {
				"type":     "object",
				"required": []string{"summary", "files"},
			},
		},
	}
	ep, hasTools, err := srv.BindTurn(TurnBinding{
		SessionID:   "s-child-ro",
		TurnID:      "t-child-1",
		PluginID:    "vendor.engine",
		InstanceGen: 1,
		NativeTools: []string{},
		IsTopLevel:  false,
		ReadOnly:    true,
		ToolCtx:     childTC,
	})
	if err != nil || !hasTools {
		t.Fatalf("BindTurn read-only subsession failed: hasTools=%v err=%v", hasTools, err)
	}
	defer srv.UnbindTurn("s-child-ro", "t-child-1")

	cli := newLoopbackHTTPClient()
	_, body := postJSONRPC(t, cli, ep, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	env := decodeRPCReply(t, body)
	if env.Error != nil {
		t.Fatalf("tools/list RPC error: %+v", env.Error)
	}
	var listRes mcpToolsListResult
	if err := json.Unmarshal(env.Result, &listRes); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	var sawYield *mcpTool
	for i := range listRes.Tools {
		if listRes.Tools[i].Name == "custom_write" {
			t.Fatal("read-only subsession must not expose custom_write")
		}
		if listRes.Tools[i].Name == "yield" {
			sawYield = &listRes.Tools[i]
		}
	}
	if sawYield == nil {
		t.Fatalf("read-only subsession tools/list must include yield: %+v", listRes.Tools)
	}
	if sawYield.Annotations == nil || !sawYield.Annotations.ReadOnlyHint {
		t.Fatalf("yield in subsession tools/list must carry readOnlyHint=true: %+v", sawYield.Annotations)
	}
	reqRaw, _ := json.Marshal(sawYield.InputSchema["required"])
	if string(reqRaw) != `["summary","files"]` {
		t.Fatalf("yield tools/list schema override mismatch: got %s", string(reqRaw))
	}

	_, callBody := postJSONRPC(t, cli, ep, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "yield", "arguments": map[string]any{"summary": "ok", "files": []any{}}},
	})
	callEnv := decodeRPCReply(t, callBody)
	if callEnv.Error != nil {
		t.Fatalf("tools/call yield RPC error: %+v", callEnv.Error)
	}
	var callRes mcpCallToolResult
	if err := json.Unmarshal(callEnv.Result, &callRes); err != nil {
		t.Fatalf("unmarshal tools/call: %v", err)
	}
	if callRes.IsError || !yieldCalled {
		t.Fatalf("read-only subsession tools/call yield must succeed: isErr=%v called=%v res=%+v", callRes.IsError, yieldCalled, callRes)
	}

	// 2. 顶层计划模式会话：绝不暴露 yield。
	topEP, hasTop, err := srv.BindTurn(TurnBinding{
		SessionID:   "s-top-plan",
		TurnID:      "t-top-1",
		PluginID:    "vendor.engine",
		InstanceGen: 1,
		NativeTools: []string{},
		IsTopLevel:  true,
		ReadOnly:    true,
		PlanMode:    true,
	})
	if err != nil || !hasTop {
		t.Fatalf("BindTurn top plan failed: hasTop=%v err=%v", hasTop, err)
	}
	defer srv.UnbindTurn("s-top-plan", "t-top-1")
	_, topBody := postJSONRPC(t, cli, topEP, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"})
	topEnv := decodeRPCReply(t, topBody)
	var topList mcpToolsListResult
	if err := json.Unmarshal(topEnv.Result, &topList); err != nil {
		t.Fatalf("unmarshal top tools/list: %v", err)
	}
	for _, tl := range topList.Tools {
		if tl.Name == "yield" {
			t.Fatal("top-level plan session must never expose yield")
		}
	}
}
