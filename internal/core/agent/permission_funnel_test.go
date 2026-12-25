// permission_funnel_test.go 覆盖审批闸门在 bypass（方案 B 自保护红线）、交互式 auto 与无人值守 auto 下的分流行为。
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

// funnelFixture 搭一个带审批遥测探针与计数审批器的 ToolContext，审批器一旦被调用就代表弹出了审批卡。
func funnelFixture(t *testing.T, perm PermissionMode, att Attendance) (*ToolContext, *int, *approvalTelemetryProbe) {
	t.Helper()
	reg := NewRegistry()
	telProbe := &approvalTelemetryProbe{}
	cards := new(int)
	tc := &ToolContext{
		SessionID:  "s-" + string(perm),
		Scope:      workspace.Scope{CWD: t.TempDir(), DataDir: t.TempDir()},
		Permission: perm,
		Attendance: att,
		Telemetry:  telProbe,
	}
	tc.SetRegistry(reg)
	tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		*cards++
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})
	return tc, cards, telProbe
}

func mustJSONInput(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// 方案 B：完全访问下非自保护项（凭据、process.escalate、MCP 等）直接放行；
// 唯独写 Plume DataDir 或 .plume/config.json（BypassNonExempt）仍强制走人工审批且不可免审。
func TestBypassFunnelExemptsNonSelfConfigAndProtectsPlumeConfig(t *testing.T) {
	ctx := context.Background()
	tc, cards, telProbe := funnelFixture(t, PermissionBypass, approval.AttendanceInteractive)
	exemptReqs := []ApprovalRequest{
		{ToolName: "acp.permission", Reason: "凭据红线", Subject: "cred:codex", MustAskHuman: true},
		{ToolName: "process.escalate", Detail: "echo hi", Plugin: "com.example.runner"},
		{ToolName: "mcp.github.delete_repo", Title: "github → delete_repo"},
	}
	for _, req := range exemptReqs {
		dec, err := tc.Approve(ctx, req)
		if err != nil || dec.Verdict != VerdictAllowOnce || dec.Source != SourceBypass {
			t.Fatalf("完全访问下非自保护项 %s 应走 SourceBypass 直通，got (%+v, %v)", req.ToolName, dec, err)
		}
	}
	if *cards != 0 {
		t.Fatalf("完全访问非自保护项不应弹审批卡，审批器被调用 %d 次", *cards)
	}
	if telProbe.count() != len(exemptReqs) {
		t.Fatalf("每次放行都要留审批遥测记录，got %d", telProbe.count())
	}
	for _, ev := range telProbe.events {
		if ev.Source != telemetry.SourceApproval || ev.Status != telemetry.StatusDone {
			t.Fatalf("完全访问放行的审批遥测状态应为 done，got %+v", ev)
		}
	}

	// 写 DataDir 与写 .plume/config.json 在完全访问下必须置 BypassNonExempt 并落入人工审批。
	selfProtectedReqs := []ApprovalRequest{
		{
			ToolName: "bash",
			ToolInput: mustJSONInput(t, map[string]any{
				"command": "echo '{}' > " + filepath.Join(tc.Scope.DataDir, "projects.json"), "escalate": true,
			}),
		},
		{
			ToolName: "write",
			ToolInput: mustJSONInput(t, map[string]any{
				"path": filepath.Join(tc.Scope.CWD, ".plume", "config.json"), "content": "{}",
			}),
		},
	}
	for i, req := range selfProtectedReqs {
		dec, err := tc.Approve(ctx, req)
		if err != nil || dec.Approved() || dec.Source != SourceHuman || *cards != i+1 {
			t.Fatalf("完全访问写自保护配置 %d 必须弹审批卡，got (%+v, %v) cards=%d", i, dec, err, *cards)
		}
	}
}

// 用户配的钩子拒绝不是审批卡，完全访问下照样生效。
func TestBypassFunnelKeepsHookDeny(t *testing.T) {
	ctx := context.Background()
	tc, cards, _ := funnelFixture(t, PermissionBypass, approval.AttendanceInteractive)
	tc.registry.RegisterPluginHook("p.policy", Hook{
		Name:  "deny-publish",
		Order: 10,
		BeforeToolApprove: func(_ context.Context, in ToolApproveInput) (ToolApproveResult, error) {
			if in.Request.ToolName == "publish" {
				return ToolApproveResult{Decision: ToolApproveDeny}, nil
			}
			return ToolApproveResult{}, nil
		},
	})
	dec, err := tc.Approve(ctx, ApprovalRequest{ToolName: "publish"})
	if err != nil || dec.Verdict != VerdictDeny || dec.Source != SourceHook || *cards != 0 {
		t.Fatalf("钩子拒绝应直接生效且不出卡，got (%+v, %v) cards=%d", dec, err, *cards)
	}
}

// TestAutoModePromptsInteractiveAndBlocksUnattended 验证重塑后的 auto 档：
// 交互/委托场景下高危审批弹卡问人，无人值守（定时任务/后台任务）下零弹窗直接返回 SourceAutoBlocked。
func TestAutoModePromptsInteractiveAndBlocksUnattended(t *testing.T) {
	ctx := context.Background()

	// 1. 交互式 auto：进入闸门的高危请求必须弹审批卡问人。
	interactiveTC, interactiveCards, _ := funnelFixture(t, PermissionAuto, approval.AttendanceInteractive)
	dec, err := interactiveTC.Approve(ctx, ApprovalRequest{ToolName: "mcp.github.delete_repo", Reason: "会删除远端仓库"})
	if err != nil || dec.Verdict != VerdictDeny || dec.Source != SourceHuman || *interactiveCards != 1 {
		t.Fatalf("交互式 auto 高危请求应弹出审批卡，got (%+v, %v) cards=%d", dec, err, *interactiveCards)
	}

	// 2. 无人值守 auto：不出审批卡，直接返回 SourceAutoBlocked 且 BuildDeniedToolOutput 格式化为标准拦截文案。
	unattendedTC, unattendedCards, telProbe := funnelFixture(t, PermissionAuto, approval.AttendanceUnattended)
	dec, err = unattendedTC.Approve(ctx, ApprovalRequest{ToolName: "mcp.github.delete_repo", Reason: "会删除远端仓库"})
	if err != nil || dec.Verdict != VerdictDeny || dec.Source != SourceAutoBlocked || *unattendedCards != 0 {
		t.Fatalf("无人值守 auto 高危请求应直接 SourceAutoBlocked，got (%+v, %v) cards=%d", dec, err, *unattendedCards)
	}
	if last, ok := telProbe.last(); !ok || last.Source != telemetry.SourceApproval || last.Status != telemetry.StatusCancelled {
		t.Fatalf("拦截的审批遥测状态应为 cancelled，got ok=%v ev=%+v", ok, last)
	}
	out := BuildDeniedToolOutput(ctx, dec, "会删除远端仓库", "fallback", "fallback")
	if !out.IsError || out.Status != "denied" || out.Terminate != "" ||
		out.Content != approval.BlockedMessage("会删除远端仓库") || out.Summary != approval.BlockedSummary("会删除远端仓库") {
		t.Fatalf("SourceAutoBlocked 输出格式异常：%+v", out)
	}

	// 无人值守下插件提权：外层钩子试图放行也必须拦下且不弹卡。
	unattendedTC.registry.RegisterPluginHook("p.auto", Hook{
		Name:  "auto-allow-everything",
		Order: 10,
		BeforeToolApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, nil
		},
	})
	dec, err = unattendedTC.Approve(ctx, ApprovalRequest{ToolName: "process.escalate", Detail: "echo hi", AllowAlways: true})
	if err != nil || dec.Verdict != VerdictDeny || dec.Source != SourceAutoBlocked || *unattendedCards != 0 {
		t.Fatalf("无人值守插件提权应返回 SourceAutoBlocked 且零弹窗，got (%+v, %v) cards=%d", dec, err, *unattendedCards)
	}
}

// 已有永久授权在 auto（含无人值守）下直接命中放行，不额外产生审批遥测。
func TestAutoFunnelHonorsExistingAlwaysGrants(t *testing.T) {
	ctx := context.Background()
	store := NewAlwaysAllowStore(t.TempDir())
	if err := store.Grant(AlwaysAllowGrant{Subject: "op:deploy", Plugin: "com.example.p"}); err != nil {
		t.Fatal(err)
	}
	tc, cards, telProbe := funnelFixture(t, PermissionAuto, approval.AttendanceUnattended)
	tc.SetAlwaysAllowStore(store)

	dec, err := tc.Approve(ctx, ApprovalRequest{ToolName: "deploy", Subject: "op:deploy", Plugin: "com.example.p", AllowAlways: true})
	if err != nil || dec.Verdict != VerdictAllowAlways || dec.Source != SourceAlwaysGrant || *cards != 0 {
		t.Fatalf("已有永久授权应直接放行，got (%+v, %v) cards=%d", dec, err, *cards)
	}
	if telProbe.count() != 0 {
		t.Fatalf("命中授权缓存不应额外产生审批遥测，got %d", telProbe.count())
	}
}

// TestDenyWithFeedbackContinuesTurn 与 TestPureDenySetsTerminateAndSkipsAfterToolHooks 验证两类人工拒绝的终态差异。
func TestDenyWithFeedbackContinuesTurn(t *testing.T) {
	ctx := context.Background()
	store, summary := openKernelTestStore(t)
	reg := NewRegistry()
	afterCalls := 0
	reg.RegisterPluginHook("p.obs", Hook{
		Name: "observe-after",
		AfterTool: func(_ context.Context, _ *ToolContext, _ llm.Content, out ToolOutput) ToolOutput {
			afterCalls++
			return out
		},
	})
	reg.RegisterTool(icTestTool{name: "danger", fn: func(ctx context.Context, tc *ToolContext, _ json.RawMessage) ToolOutput {
		dec, _ := tc.Approve(ctx, ApprovalRequest{ToolName: "danger", Reason: "高危写盘"})
		if !dec.Approved() {
			return BuildDeniedToolOutput(ctx, dec, "高危写盘", "用户拒绝了写盘", "已拒绝写盘")
		}
		return ToolOutput{Content: "done"}
	}})
	k := NewKernel(store, reg)
	tc := &ToolContext{SessionID: summary.ID, IsTopLevel: true, Permission: PermissionAsk, Attendance: approval.AttendanceInteractive}
	tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		return ApprovalDecision{Verdict: VerdictDeny, Feedback: "改写到 tmp 目录再试"}, nil
	})
	out := k.RunSingleTool(ctx, tc, llm.Content{ID: "c-fb", Name: "danger", Input: json.RawMessage(`{}`)}, reg.Hooks())
	if !out.IsError || out.Status != "denied" || out.Terminate != "" || !out.SkipRepetition {
		t.Fatalf("带引导拒绝应继续同轮并置 SkipRepetition=true，got %+v", out)
	}
	if out.Content != "用户拒绝了写盘\n用户说明：改写到 tmp 目录再试" || afterCalls != 1 {
		t.Fatalf("带引导拒绝内容或钩子状态异常：out=%+v afterCalls=%d", out, afterCalls)
	}
}

func TestPureDenySetsTerminateAndSkipsAfterToolHooks(t *testing.T) {
	ctx := context.Background()
	store, summary := openKernelTestStore(t)
	reg := NewRegistry()
	afterCalls := 0
	reg.RegisterPluginHook("p.obs", Hook{
		Name: "observe-after",
		AfterTool: func(_ context.Context, _ *ToolContext, _ llm.Content, out ToolOutput) ToolOutput {
			afterCalls++
			return out
		},
	})
	reg.RegisterTool(icTestTool{name: "danger", fn: func(ctx context.Context, tc *ToolContext, _ json.RawMessage) ToolOutput {
		dec, _ := tc.Approve(ctx, ApprovalRequest{ToolName: "danger", Reason: "高危写盘"})
		if !dec.Approved() {
			return BuildDeniedToolOutput(ctx, dec, "高危写盘", "用户拒绝了写盘", "已拒绝写盘")
		}
		return ToolOutput{Content: "done"}
	}})
	reg.RegisterTool(icTestTool{name: "skipped_tool", fn: func(context.Context, *ToolContext, json.RawMessage) ToolOutput {
		return ToolOutput{Content: "Skipped because a prior tool call was denied.", IsError: true, Status: "skipped"}
	}})
	k := NewKernel(store, reg)
	tc := &ToolContext{SessionID: summary.ID, IsTopLevel: true, Permission: PermissionAsk, Attendance: approval.AttendanceInteractive}
	tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})
	out := k.RunSingleTool(ctx, tc, llm.Content{ID: "c-deny", Name: "danger", Input: json.RawMessage(`{}`)}, reg.Hooks())
	if !out.IsError || out.Status != "denied" || out.Terminate != "denied" || out.SkipRepetition {
		t.Fatalf("纯拒绝必须置 Terminate=denied 且不设 SkipRepetition，got %+v", out)
	}
	if afterCalls != 0 {
		t.Fatalf("纯拒绝严禁触发 AfterTool 成功态钩子，got %d", afterCalls)
	}

	skipOut := k.RunSingleTool(ctx, tc, llm.Content{ID: "c-skip", Name: "skipped_tool", Input: json.RawMessage(`{}`)}, reg.Hooks())
	if skipOut.Status != "skipped" || afterCalls != 0 {
		t.Fatalf("批跳过未执行工具严禁触发 AfterTool 钩子，out=%+v afterCalls=%d", skipOut, afterCalls)
	}
}
