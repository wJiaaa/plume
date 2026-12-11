// full_access_mcp_guard_test.go 验证 PermissionFull 下非破坏性 MCP 工具免弹窗、破坏性/只读计划态仍拦以及 BuildApprovalGuard 对 escalate 的一致性。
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

	// 1. BuildApprovalGuard 在 PermissionFull 下对普通 bash(escalate=true) 不误锁，对写 ~/.zshrc 与 DataDir 仍强制锁定。
	fullTC := &agent.ToolContext{
		SessionID:  "s-guard-full",
		Permission: agent.PermissionFull,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	gBenign := ext.BuildApprovalGuard(fullTC, "bash", map[string]any{"command": "echo hi", "escalate": true}, nil, false)
	if gBenign.ElevationRequired || gBenign.ProtectedDataDirWrite {
		t.Fatalf("PermissionFull benign bash escalate should not lock ElevationRequired, got %+v", gBenign)
	}
	gZshrc := ext.BuildApprovalGuard(fullTC, "bash", map[string]any{"command": "echo x >> " + filepath.Join(home, ".zshrc"), "escalate": true}, nil, false)
	if !gZshrc.ElevationRequired {
		t.Fatalf("PermissionFull bash write ~/.zshrc must lock ElevationRequired, got %+v", gZshrc)
	}
	gDataDir := ext.BuildApprovalGuard(fullTC, "bash", map[string]any{"command": "echo '{}' > " + filepath.Join(dataDir, "projects.json"), "escalate": true}, nil, false)
	if !gDataDir.ElevationRequired || !gDataDir.ProtectedDataDirWrite {
		t.Fatalf("PermissionFull bash write DataDir must lock guard, got %+v", gDataDir)
	}
	planFullTC := &agent.ToolContext{
		SessionID:         "s-guard-plan",
		Permission:        agent.PermissionFull,
		EffectiveReadOnly: true,
		Scope:             workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	gPlan := ext.BuildApprovalGuard(planFullTC, "bash", map[string]any{"command": "ls", "escalate": true}, nil, false)
	if !gPlan.ElevationRequired {
		t.Fatalf("Plan read-only bash escalate must lock ElevationRequired even in PermissionFull, got %+v", gPlan)
	}

	// 2. MCP 工具在 PermissionFull 下：常规非破坏性工具零弹窗，DestructiveHint=true 保留确认，Plan 只读模式硬拒绝。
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
	if !outDestr.IsError || outDestr.Status != "denied" || approveCalls.Load() != 1 {
		t.Fatalf("PermissionFull destructive MCP call must still prompt approver, out=%+v calls=%d", outDestr, approveCalls.Load())
	}

	outPlan := normalTool.Execute(ctx, planFullTC, json.RawMessage(`{"title":"blocked"}`))
	if !outPlan.IsError || outPlan.Status != "denied" {
		t.Fatalf("Plan read-only must deny non-readOnly MCP tool even in PermissionFull, got %+v", outPlan)
	}
}
