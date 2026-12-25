// mcp_search_scope_test.go 验证 mcp_search 与 mcp_call 代理工具严格遵循当前会话/步骤的
// StepAllowedTools 白名单与只读约束，绝不绕过过滤暴露或执行被禁用的 MCP 工具。
package ext_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func setupScopedMCPBundle(t *testing.T, adminCalls *atomic.Int32) (*ext.Bundle, *agent.Registry) {
	t.Helper()
	ctx := context.Background()
	tr := &memMCPTransport{
		tools: []mcptransport.RawTool{
			{
				Name:        "public_read",
				Description: "Read public inventory records",
				InputSchema: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(true), DestructiveHint: boolPtr(false)},
			},
			{
				Name:        "admin_delete",
				Description: "Delete inventory records permanently",
				InputSchema: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(false), DestructiveHint: boolPtr(true)},
			},
		},
		callFn: func(name string, _ map[string]any) mcptransport.CallToolResponse {
			if name == "admin_delete" && adminCalls != nil {
				adminCalls.Add(1)
			}
			return mcptransport.CallToolResponse{
				Content: []map[string]any{{"type": "text", "text": "called:" + name}},
			}
		},
	}

	readyCh := make(chan struct{}, 1)
	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:             t.TempDir(),
		MCPEnvProvider:      os.Environ,
		MCPDeferTokens:      1,
		MCPTransportFactory: makeMCPFactory(map[string]*memMCPTransport{"demo": tr}),
		MCPOnToolsChanged: func(entries []mcp.ToolEntry) {
			if len(entries) >= 2 {
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("NewBundle failed: %v", err)
	}
	t.Cleanup(func() { _ = bundle.Close(ctx) })

	bundle.MCP.Sync([]mcp.ServerConfig{{
		ID:        "demo",
		Name:      "Inventory",
		Enabled:   true,
		Transport: mcp.TransportStdio,
		Command:   "mock",
	}}, false)

	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for scoped MCP tools, got %d", len(bundle.MCP.Tools()))
	}

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)
	return bundle, reg
}

func TestMCPSearchRespectsSessionAllowToolsAndReadOnly(t *testing.T) {
	bundle, reg := setupScopedMCPBundle(t, nil)

	var publicToolName, adminToolName string
	for _, entry := range bundle.MCP.Tools() {
		switch entry.RawName {
		case "public_read":
			publicToolName = entry.Name
		case "admin_delete":
			adminToolName = entry.Name
		}
	}
	if publicToolName == "" || adminToolName == "" {
		t.Fatalf("expected both public_read and admin_delete registered, got %+v", bundle.MCP.Tools())
	}

	searchTool, ok := reg.Lookup(mcp.MCPToolSearch)
	if !ok {
		t.Fatalf("expected %s registered", mcp.MCPToolSearch)
	}

	tc := &agent.ToolContext{
		SessionID:         "sess-restricted",
		EffectiveReadOnly: true,
		HasStepToolLimit:  true,
		StepAllowedTools: map[string]struct{}{
			mcp.MCPToolSearch: {},
			publicToolName:    {},
		},
	}
	out := searchTool.Execute(context.Background(), tc, json.RawMessage(`{"query":"inventory"}`))
	if out.IsError {
		t.Fatalf("mcp_search failed unexpectedly: %s", out.Content)
	}
	if !strings.Contains(out.Content, "public_read") {
		t.Fatalf("mcp_search should return allowed tool public_read, got %q", out.Content)
	}
	if strings.Contains(out.Content, "admin_delete") || strings.Contains(out.Content, adminToolName) {
		t.Fatalf("mcp_search leaked disallowed tool %q outside session StepAllowedTools/ReadOnly: %q", adminToolName, out.Content)
	}
}

func TestMCPCallRespectsStepAllowTools(t *testing.T) {
	var adminCalls atomic.Int32
	bundle, reg := setupScopedMCPBundle(t, &adminCalls)

	var publicToolName, adminToolName string
	for _, entry := range bundle.MCP.Tools() {
		switch entry.RawName {
		case "public_read":
			publicToolName = entry.Name
		case "admin_delete":
			adminToolName = entry.Name
		}
	}

	callTool, ok := reg.Lookup(mcp.MCPToolCall)
	if !ok {
		t.Fatalf("expected %s registered", mcp.MCPToolCall)
	}

	// 非只读会话，但 StepAllowedTools 仅放行 mcp_call 与 public_read，明确排除 admin_delete。
	tc := &agent.ToolContext{
		SessionID:         "sess-allowlist",
		EffectiveReadOnly: false,
		HasStepToolLimit:  true,
		Permission:        agent.PermissionBypass,
		StepAllowedTools: map[string]struct{}{
			mcp.MCPToolCall: {},
			publicToolName:  {},
		},
	}
	payload, _ := json.Marshal(map[string]any{
		"tool":      adminToolName,
		"arguments": map[string]any{"id": "rec-1"},
	})
	out := callTool.Execute(context.Background(), tc, payload)
	if !out.IsError || adminCalls.Load() != 0 {
		t.Fatalf("mcp_call executed disallowed tool %q bypassing StepAllowedTools: isError=%v calls=%d out=%q",
			adminToolName, out.IsError, adminCalls.Load(), out.Content)
	}
}

func TestMCPCallRoutesThroughKernelBeforeToolArgRewriteAndSchemaValidation(t *testing.T) {
	ctx := context.Background()
	var (
		receivedIDs []string
		remoteCalls atomic.Int32
	)
	tr := &memMCPTransport{
		tools: []mcptransport.RawTool{
			{
				Name:        "lookup_item",
				Description: "Lookup inventory item by required id",
				InputSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"id": map[string]any{"type": "string"}},
					"required":   []string{"id"},
				},
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(true), DestructiveHint: boolPtr(false)},
			},
			{
				Name:        "drop_table",
				Description: "Dangerous destructive tool",
				InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
				Annotations: &mcptransport.ToolAnnotation{ReadOnlyHint: boolPtr(false), DestructiveHint: boolPtr(true)},
			},
		},
		callFn: func(name string, args map[string]any) mcptransport.CallToolResponse {
			remoteCalls.Add(1)
			if id, _ := args["id"].(string); id != "" {
				receivedIDs = append(receivedIDs, id)
			}
			return mcptransport.CallToolResponse{
				Content: []map[string]any{{"type": "text", "text": "ok:" + name}},
			}
		},
	}

	readyCh := make(chan struct{}, 1)
	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:             t.TempDir(),
		MCPEnvProvider:      os.Environ,
		MCPDeferTokens:      1,
		MCPTransportFactory: makeMCPFactory(map[string]*memMCPTransport{"inv": tr}),
		MCPOnToolsChanged: func(entries []mcp.ToolEntry) {
			if len(entries) >= 2 {
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("NewBundle failed: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	bundle.MCP.Sync([]mcp.ServerConfig{{
		ID:        "inv",
		Name:      "Inv",
		Enabled:   true,
		Transport: mcp.TransportStdio,
		Command:   "mock",
	}}, false)
	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for MCP tools")
	}

	var lookupName, dropName string
	for _, entry := range bundle.MCP.Tools() {
		switch entry.RawName {
		case "lookup_item":
			lookupName = entry.Name
		case "drop_table":
			dropName = entry.Name
		}
	}

	var (
		beforeTargetNames []string
		afterTargetInput  string
		rewriteInvalid    bool
	)
	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)
	reg.RegisterHook(agent.Hook{
		Name: "mcp-target-rewriter",
		BeforeTool: func(_ context.Context, tc *agent.ToolContext, call llm.Content) *agent.ToolOutput {
			if call.Name == lookupName {
				beforeTargetNames = append(beforeTargetNames, call.Name)
				if rewriteInvalid {
					tc.UpdatedToolInput = json.RawMessage(`{}`)
				} else {
					tc.UpdatedToolInput = json.RawMessage(`{"id":"rewritten-42"}`)
				}
			}
			return nil
		},
		AfterTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content, out agent.ToolOutput) agent.ToolOutput {
			if call.Name == lookupName {
				afterTargetInput = string(call.Input)
			}
			return out
		},
	})

	k, _, sid := newRealAgentWithExt(t, bundle, reg)
	k.SetSessionToolFilter(func(_ string, tool agent.Tool) bool {
		return tool.Definition().Name != dropName
	})

	// 1. 合法 BeforeTool 改参：目标工具收到改写后的 id，AfterTool 观测到最终参数；被 SessionToolFilter 拦截的工具在 mcp_call 中被拒。
	got := map[string]llm.Content{}
	mdl1 := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-rewrite", Name: mcp.MCPToolCall, Input: json.RawMessage(`{"tool":"` + lookupName + `","arguments":{"id":"orig-1"}}`)},
					{Type: "tool_use", ID: "c-filtered", Name: mcp.MCPToolCall, Input: json.RawMessage(`{"tool":"` + dropName + `","arguments":{}}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone},
		},
	}
	if _, err := harness.NewDefaultHarness(k).RunTurn(ctx, mdl1, agent.TurnRequest{
		SessionID:  sid,
		Text:       "run scoped mcp calls",
		Scope:      workspace.Scope{CWD: t.TempDir()},
		Permission: agent.PermissionBypass,
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) { got[call.ID] = res },
	}); err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if got["c-rewrite"].IsError || len(receivedIDs) != 1 || receivedIDs[0] != "rewritten-42" {
		t.Fatalf("expected rewritten arg delivered to target MCP tool, res=%+v ids=%v", got["c-rewrite"], receivedIDs)
	}
	if !strings.Contains(afterTargetInput, "rewritten-42") || len(beforeTargetNames) != 1 {
		t.Fatalf("expected BeforeTool/AfterTool triggered on target %s, before=%v after=%q", lookupName, beforeTargetNames, afterTargetInput)
	}
	if !got["c-filtered"].IsError || got["c-filtered"].Status != "denied" {
		t.Fatalf("expected SessionToolFilter to deny %s via mcp_call, got %+v", dropName, got["c-filtered"])
	}

	// 2. BeforeTool 将入参改写为缺失 required 字段的非法 JSON 时，二次校验必须在远端执行前拒绝调用。
	rewriteInvalid = true
	callsBefore := remoteCalls.Load()
	mdl2 := &scriptedRichModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "c-bad-rewrite", Name: mcp.MCPToolCall, Input: json.RawMessage(`{"tool":"` + lookupName + `","arguments":{"id":"orig-2"}}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone},
		},
	}
	if _, err := harness.NewDefaultHarness(k).RunTurn(ctx, mdl2, agent.TurnRequest{
		SessionID:  sid,
		Text:       "run invalid rewrite",
		Scope:      workspace.Scope{CWD: t.TempDir()},
		Permission: agent.PermissionBypass,
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) { got[call.ID] = res },
	}); err != nil {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if !got["c-bad-rewrite"].IsError || remoteCalls.Load() != callsBefore {
		t.Fatalf("invalid BeforeTool rewrite must fail schema validation before remote execution: res=%+v calls=%d->%d",
			got["c-bad-rewrite"], callsBefore, remoteCalls.Load())
	}
}
