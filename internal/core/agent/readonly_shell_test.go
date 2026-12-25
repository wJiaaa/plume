// readonly_shell_test.go 验证 CheckProtectedToolInput 与 Approve 对 process.escalate 提权审批在不同权限档下的保护不变量。
package agent

import (
	"context"
	"testing"

	"plume/internal/core/workspace"
)

func TestCheckProtectedToolInputProcessEscalate(t *testing.T) {
	scope := workspace.Scope{CWD: t.TempDir(), DataDir: t.TempDir()}

	for _, name := range []string{"process.escalate", "Process.Escalate", "  PROCESS.ESCALATE  "} {
		check := CheckProtectedToolInput(scope, PermissionAsk, false, name, nil, &ApprovalRequest{
			ToolName:     name,
			Detail:       "echo benign",
			IsEscalation: false,
		})
		if !check.IsEscalation {
			t.Fatalf("CheckProtectedToolInput(%q) ask IsEscalation = false, want true", name)
		}
		if check.IsDataDirWrite || check.BypassNonExempt {
			t.Fatalf("CheckProtectedToolInput(%q) unexpected flags: %+v", name, check)
		}

		// 方案 B：完全访问（非只读）下 process.escalate 直通免审，不标提权或自保护。
		bypassCheck := CheckProtectedToolInput(scope, PermissionBypass, false, name, nil, &ApprovalRequest{
			ToolName: name,
			Detail:   "echo benign",
		})
		if bypassCheck.Protected() {
			t.Fatalf("CheckProtectedToolInput(%q) bypass should not be protected, got %+v", name, bypassCheck)
		}
	}

	// 普通非提权工具不误判为提权。
	if check := CheckProtectedToolInput(scope, PermissionAsk, false, "process.exec", nil, &ApprovalRequest{ToolName: "process.exec", Detail: "echo hi"}); check.IsEscalation {
		t.Fatal("CheckProtectedToolInput(process.exec) should not be treated as escalation")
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
		Permission: PermissionAsk,
	}
	tc.SetRegistry(reg)
	tc.SetApprover(func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		humanReq = req
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})

	// 即使调用方漏填 IsEscalation 且请求 AllowAlways=true，ask/auto 下 process.escalate 也必须受硬保护并落入人工审批。
	dec, err := tc.Approve(ctx, ApprovalRequest{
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
	if dec.Approved() {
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
