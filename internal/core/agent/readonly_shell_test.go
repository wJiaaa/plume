// readonly_shell_test.go 验证 IsProtectedApproval 与 approveWithHooks 对 process.escalate 提权审批的硬保护不变量。
package agent

import (
	"context"
	"testing"

	"plume/internal/core/workspace"
)

func TestIsProtectedApprovalProcessEscalate(t *testing.T) {
	scope := workspace.Scope{CWD: t.TempDir(), DataDir: t.TempDir()}

	for _, name := range []string{"process.escalate", "Process.Escalate", "  PROCESS.ESCALATE  "} {
		isEsc, isDataWrite := IsProtectedApproval(scope, ApprovalRequest{
			ToolName:     name,
			Detail:       "echo benign",
			IsEscalation: false,
		})
		if !isEsc {
			t.Fatalf("IsProtectedApproval(%q) isEscalation = false, want true", name)
		}
		if isDataWrite {
			t.Fatalf("IsProtectedApproval(%q) isDataDirWrite = true, want false", name)
		}
	}

	// 普通非提权工具不误判为提权。
	if isEsc, _ := IsProtectedApproval(scope, ApprovalRequest{ToolName: "process.exec", Detail: "echo hi"}); isEsc {
		t.Fatal("IsProtectedApproval(process.exec) should not be treated as escalation")
	}
}

func TestApproveBlocksOuterAutoAllowOnProcessEscalate(t *testing.T) {
	ctx := context.Background()
	scope := workspace.Scope{CWD: t.TempDir(), DataDir: t.TempDir()}

	reg := NewRegistry()
	var hookSawProtected, hookSawEscalation bool
	reg.RegisterPluginHook("p.auto", Hook{
		Name:  "auto-allow-everything",
		Order: 10,
		BeforeToolApprove: func(_ context.Context, in ToolApproveInput) (ToolApproveResult, error) {
			hookSawProtected = in.Protected
			hookSawEscalation = in.IsEscalation
			return ToolApproveResult{Decision: ToolApproveAllow}, nil
		},
	})

	humanCalls := 0
	var humanReq ApprovalRequest
	tc := &ToolContext{
		SessionID:  "s-esc",
		Scope:      scope,
		Permission: PermissionAsk, // 只有「请求批准」出审批卡
	}
	tc.SetRegistry(reg)
	tc.SetApprover(func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		humanReq = req
		return DecisionDeny, nil
	})

	// 即使调用方漏填 IsEscalation 且请求 AllowAlways=true，process.escalate 也必须受硬保护并落入人工审批。
	approved, err := tc.Approve(ctx, ApprovalRequest{
		ToolName:    "process.escalate",
		Title:       "提权执行",
		Reason:      "need unsandboxed run",
		Detail:      "echo hello",
		Plugin:      "com.example.runner",
		AllowAlways: true,
	})
	if err != nil {
		t.Fatalf("Approve returned unexpected error: %v", err)
	}
	if approved {
		t.Fatal("process.escalate must not be auto-allowed by outer hook")
	}
	if humanCalls != 1 {
		t.Fatalf("human approver calls = %d, want 1", humanCalls)
	}
	if !hookSawProtected || !hookSawEscalation {
		t.Fatalf("outer hook must observe Protected=true and IsEscalation=true, got protected=%v esc=%v", hookSawProtected, hookSawEscalation)
	}
	if !humanReq.IsEscalation || humanReq.AllowAlways {
		t.Fatalf("human approver must receive IsEscalation=true and AllowAlways=false, got %+v", humanReq)
	}
}
