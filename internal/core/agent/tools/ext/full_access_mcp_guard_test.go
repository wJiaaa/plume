// full_access_mcp_guard_test.go 验证 MCP 工具三档弹窗规则（完全访问全放行、帮我批准拦下破坏性工具、只读计划态硬拒绝）以及 BuildApprovalGuard 与审批矩阵的一致性。
package ext_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	mcptransport "plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/workspace"
)

func TestPermissionFullMCPAndGuardConsistency(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	// 1. CheckProtectedToolInput 与审批矩阵一致：完全访问不出审批卡，普通 escalate 与写 ~/.zshrc 都不锁保护，
	// 写 DataDir 仍标出受保护目标；请求批准下写 ~/.zshrc 与 DataDir 强制保护。
	fullTC := &agent.ToolContext{
		SessionID:  "s-guard-full",
		Permission: agent.PermissionFull,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	gBenign := agent.CheckProtectedToolInput(fullTC.Scope, fullTC.Permission, fullTC.EffectiveReadOnly, "bash", mustMarshalRaw(t, map[string]any{"command": "echo hi", "escalate": true}), nil)
	if gBenign.Protected() {
		t.Fatalf("PermissionFull benign bash escalate should not be protected, got %+v", gBenign)
	}
	zshrcCmd := mustMarshalRaw(t, map[string]any{"command": "echo x >> " + filepath.Join(home, ".zshrc")})
	dataDirCmd := mustMarshalRaw(t, map[string]any{"command": "echo '{}' > " + filepath.Join(dataDir, "projects.json")})
	if g := agent.CheckProtectedToolInput(fullTC.Scope, fullTC.Permission, fullTC.EffectiveReadOnly, "bash", zshrcCmd, nil); g.Protected() {
		t.Fatalf("PermissionFull bash write ~/.zshrc 不出审批卡，不应锁定保护, got %+v", g)
	}
	if g := agent.CheckProtectedToolInput(fullTC.Scope, fullTC.Permission, fullTC.EffectiveReadOnly, "bash", dataDirCmd, nil); !g.Protected() {
		t.Fatalf("PermissionFull bash write DataDir 仍须标出受保护数据目录目标, got %+v", g)
	}
	askTC := &agent.ToolContext{
		SessionID:  "s-guard-ask",
		Permission: agent.PermissionAsk,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	if g := agent.CheckProtectedToolInput(askTC.Scope, askTC.Permission, askTC.EffectiveReadOnly, "bash", zshrcCmd, nil); !g.Protected() {
		t.Fatalf("PermissionAsk bash write ~/.zshrc must be protected, got %+v", g)
	}
	if g := agent.CheckProtectedToolInput(askTC.Scope, askTC.Permission, askTC.EffectiveReadOnly, "bash", dataDirCmd, nil); !g.Protected() {
		t.Fatalf("PermissionAsk bash write DataDir must be protected, got %+v", g)
	}
	planFullTC := &agent.ToolContext{
		SessionID:         "s-guard-plan",
		Permission:        agent.PermissionFull,
		EffectiveReadOnly: true,
		Scope:             workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	gPlan := agent.CheckProtectedToolInput(planFullTC.Scope, planFullTC.Permission, planFullTC.EffectiveReadOnly, "bash", mustMarshalRaw(t, map[string]any{"command": "ls", "escalate": true}), nil)
	if !gPlan.Protected() {
		t.Fatalf("Plan read-only bash escalate must be protected even in PermissionFull, got %+v", gPlan)
	}

	// 2. MCP 工具：完全访问下全部零弹窗；帮我批准下常规工具零弹窗、DestructiveHint=true 自动拦下（也不弹窗）；Plan 只读模式硬拒绝。
	mockTr := &memMCPTransport{
		tools: []mcptransport.RawTool{
			{Name: "create_issue", Description: "create issue"},
			{
				Name:        "drop_table",
				Description: "destructive drop",
				Annotations: &mcptransport.ToolAnnotation{DestructiveHint: boolPtr(true)},
			},
		},
		callFn: func(name string, _ map[string]any) mcptransport.CallToolResponse {
			return mcptransport.CallToolResponse{
				Content: []map[string]any{{"type": "text", "text": "ok:" + name}},
			}
		},
	}
	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir:             dataDir,
		MCPEnvProvider:      os.Environ,
		MCPTransportFactory: makeMCPFactory(map[string]*memMCPTransport{"srv1": mockTr}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bundle.Close(ctx) }()
	bundle.MCP.Sync([]mcp.ServerConfig{
		{ID: "srv1", Name: "Demo", Enabled: true, Pinned: true, Transport: mcp.TransportStdio, Command: "mock"},
	}, false)
	waitUntil(t, 3*time.Second, "mcp demo tools registered", func() bool {
		return len(bundle.MCP.Tools()) == 2
	})

	var normalEntry, destructiveEntry mcp.ToolEntry
	for _, entry := range bundle.MCP.Tools() {
		if entry.RawName == "create_issue" {
			normalEntry = entry
		}
		if entry.RawName == "drop_table" {
			destructiveEntry = entry
		}
	}

	var approveCalls atomic.Int32
	fullTC.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approveCalls.Add(1)
		return agent.DecisionDeny, nil
	})
	normalTool := ext.WrapMCPTool(bundle, normalEntry)
	outNormal := normalTool.Execute(ctx, fullTC, json.RawMessage(`{"title":"bug"}`))
	if outNormal.IsError || approveCalls.Load() != 0 {
		t.Fatalf("PermissionFull non-destructive MCP call should succeed with 0 approvals, out=%+v calls=%d", outNormal, approveCalls.Load())
	}

	destructiveTool := ext.WrapMCPTool(bundle, destructiveEntry)
	outDestr := destructiveTool.Execute(ctx, fullTC, json.RawMessage(`{"table":"users"}`))
	if outDestr.IsError || approveCalls.Load() != 0 {
		t.Fatalf("PermissionFull destructive MCP call should run directly with 0 approvals, out=%+v calls=%d", outDestr, approveCalls.Load())
	}

	autoTC := &agent.ToolContext{
		SessionID:  "s-guard-auto",
		Permission: agent.PermissionAuto,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	autoTC.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approveCalls.Add(1)
		return agent.DecisionAllowOnce, nil
	})
	if out := normalTool.Execute(ctx, autoTC, json.RawMessage(`{"title":"bug"}`)); out.IsError || approveCalls.Load() != 0 {
		t.Fatalf("PermissionAuto non-destructive MCP call should succeed with 0 approvals, out=%+v calls=%d", out, approveCalls.Load())
	}
	if out := destructiveTool.Execute(ctx, autoTC, json.RawMessage(`{"table":"users"}`)); !out.IsError || out.Status != "denied" || approveCalls.Load() != 0 {
		t.Fatalf("PermissionAuto destructive MCP call should be blocked without approval card, out=%+v calls=%d", out, approveCalls.Load())
	}

	outPlan := normalTool.Execute(ctx, planFullTC, json.RawMessage(`{"title":"blocked"}`))
	if !outPlan.IsError || outPlan.Status != "denied" {
		t.Fatalf("Plan read-only must deny non-readOnly MCP tool even in PermissionFull, got %+v", outPlan)
	}
}
