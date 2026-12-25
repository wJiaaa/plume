// full_access_mcp_guard_test.go 验证 MCP 工具三档审批规则（完全访问直通、交互/无人值守帮我批准对破坏性工具分流、只读计划态硬拒绝）以及 CheckProtectedToolInput 一致性。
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
	"plume/internal/core/workspace/approval"
)

func TestBypassModeMCPAndGuardConsistency(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	// 1. CheckProtectedToolInput 与审批矩阵一致：完全访问按方案 B 仅保护写 DataDir / .plume/config.json；
	// ask 档下写 ~/.zshrc 与 DataDir 均受保护；Plan 只读下即使完全访问也保护 escalate。
	bypassTC := &agent.ToolContext{
		SessionID:  "s-guard-bypass",
		Permission: agent.PermissionBypass,
		Attendance: approval.AttendanceInteractive,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	gBenign := agent.CheckProtectedToolInput(bypassTC.Scope, bypassTC.Permission, bypassTC.EffectiveReadOnly, "bash", mustMarshalRaw(t, map[string]any{"command": "echo hi", "escalate": true}), nil)
	if gBenign.Protected() {
		t.Fatalf("PermissionBypass benign bash escalate should not be protected, got %+v", gBenign)
	}
	zshrcCmd := mustMarshalRaw(t, map[string]any{"command": "echo x >> " + filepath.Join(home, ".zshrc")})
	dataDirCmd := mustMarshalRaw(t, map[string]any{"command": "echo '{}' > " + filepath.Join(dataDir, "projects.json")})
	if g := agent.CheckProtectedToolInput(bypassTC.Scope, bypassTC.Permission, bypassTC.EffectiveReadOnly, "bash", zshrcCmd, nil); g.Protected() {
		t.Fatalf("PermissionBypass bash write ~/.zshrc 按方案 B 直通不应锁定保护, got %+v", g)
	}
	if g := agent.CheckProtectedToolInput(bypassTC.Scope, bypassTC.Permission, bypassTC.EffectiveReadOnly, "bash", dataDirCmd, nil); !g.Protected() || !g.BypassNonExempt {
		t.Fatalf("PermissionBypass bash write DataDir 仍须标出 BypassNonExempt, got %+v", g)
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
	planBypassTC := &agent.ToolContext{
		SessionID:         "s-guard-plan",
		Permission:        agent.PermissionBypass,
		EffectiveReadOnly: true,
		Scope:             workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	gPlan := agent.CheckProtectedToolInput(planBypassTC.Scope, planBypassTC.Permission, planBypassTC.EffectiveReadOnly, "bash", mustMarshalRaw(t, map[string]any{"command": "ls", "escalate": true}), nil)
	if !gPlan.Protected() {
		t.Fatalf("Plan read-only bash escalate must be protected even in PermissionBypass, got %+v", gPlan)
	}

	// 2. MCP 工具：完全访问下全部零弹窗；帮我批准下常规工具零弹窗、DestructiveHint=true 在交互态弹卡问人而在无人值守态自动拦下；Plan 只读硬拒绝。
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
	bypassTC.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approveCalls.Add(1)
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
	})
	normalTool := ext.WrapMCPTool(bundle, normalEntry)
	outNormal := normalTool.Execute(ctx, bypassTC, json.RawMessage(`{"title":"bug"}`))
	if outNormal.IsError || approveCalls.Load() != 0 {
		t.Fatalf("PermissionBypass non-destructive MCP call should succeed with 0 approvals, out=%+v calls=%d", outNormal, approveCalls.Load())
	}

	destructiveTool := ext.WrapMCPTool(bundle, destructiveEntry)
	outDestr := destructiveTool.Execute(ctx, bypassTC, json.RawMessage(`{"table":"users"}`))
	if outDestr.IsError || approveCalls.Load() != 0 {
		t.Fatalf("PermissionBypass destructive MCP call should run directly with 0 approvals, out=%+v calls=%d", outDestr, approveCalls.Load())
	}

	autoInterTC := &agent.ToolContext{
		SessionID:  "s-guard-auto-inter",
		Permission: agent.PermissionAuto,
		Attendance: approval.AttendanceInteractive,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	autoInterTC.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approveCalls.Add(1)
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
	})
	if out := normalTool.Execute(ctx, autoInterTC, json.RawMessage(`{"title":"bug"}`)); out.IsError || approveCalls.Load() != 0 {
		t.Fatalf("PermissionAuto non-destructive MCP call should succeed with 0 approvals, out=%+v calls=%d", out, approveCalls.Load())
	}
	// 非破坏性 MCP 工具若传入受保护目标（DataDir / .plume/config.json）或重复键畸形 JSON，auto 下同样必须进入 tc.Approve，绝不弱于 bypass。
	for _, protectedArgs := range []json.RawMessage{
		mustMarshalRaw(t, map[string]any{"path": filepath.Join(dataDir, "preferences.json")}),
		mustMarshalRaw(t, map[string]any{"path": filepath.Join(wsDir, ".plume", "config.json")}),
		json.RawMessage(`{"path":"safe.txt","PATH":".env"}`),
	} {
		before := approveCalls.Load()
		if out := normalTool.Execute(ctx, autoInterTC, protectedArgs); out.IsError || approveCalls.Load() != before+1 {
			t.Fatalf("PermissionAuto non-destructive MCP call with protected args %s must invoke approver: out=%+v calls=%d->%d",
				string(protectedArgs), out, before, approveCalls.Load())
		}
	}
	beforeDestr := approveCalls.Load()
	if out := destructiveTool.Execute(ctx, autoInterTC, json.RawMessage(`{"table":"users"}`)); out.IsError || approveCalls.Load() != beforeDestr+1 {
		t.Fatalf("PermissionAuto interactive destructive MCP call should prompt human once, out=%+v calls=%d->%d", out, beforeDestr, approveCalls.Load())
	}

	autoUnattTC := &agent.ToolContext{
		SessionID:  "s-guard-auto-unatt",
		Permission: agent.PermissionAuto,
		Attendance: approval.AttendanceUnattended,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	autoUnattTC.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approveCalls.Add(1)
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
	})
	beforeUnatt := approveCalls.Load()
	if out := destructiveTool.Execute(ctx, autoUnattTC, json.RawMessage(`{"table":"users"}`)); !out.IsError || out.Status != "denied" || approveCalls.Load() != beforeUnatt {
		t.Fatalf("PermissionAuto unattended destructive MCP call should auto-block without prompt, out=%+v calls=%d", out, approveCalls.Load())
	}
	if out := normalTool.Execute(ctx, autoUnattTC, mustMarshalRaw(t, map[string]any{"path": filepath.Join(dataDir, "preferences.json")})); !out.IsError || out.Status != "denied" || approveCalls.Load() != beforeUnatt {
		t.Fatalf("PermissionAuto unattended non-destructive MCP call touching DataDir must auto-block without prompt, out=%+v calls=%d", out, approveCalls.Load())
	}

	outPlan := normalTool.Execute(ctx, planBypassTC, json.RawMessage(`{"title":"blocked"}`))
	if !outPlan.IsError || outPlan.Status != "denied" {
		t.Fatalf("Plan read-only must deny non-readOnly MCP tool even in PermissionBypass, got %+v", outPlan)
	}
}
