// permission_funnel_test.go 覆盖审批漏斗的三档兜底：只有「请求批准」出审批卡；
// 完全访问直接放行，帮我批准自动拦下并把原因回给模型，被拦的那张工具卡统一显示「已拦下：原因」。
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

// funnelFixture 搭一个带审批遥测探针与计数审批器的 ToolContext，审批器一旦被调用就代表弹出了审批卡。
func funnelFixture(t *testing.T, perm PermissionMode) (*ToolContext, *int, *approvalTelemetryProbe) {
	t.Helper()
	reg := NewRegistry()
	telProbe := &approvalTelemetryProbe{}
	cards := new(int)
	tc := &ToolContext{
		SessionID:  "s-" + string(perm),
		Scope:      workspace.Scope{CWD: t.TempDir(), DataDir: t.TempDir()},
		Permission: perm,
		Telemetry:  telProbe,
	}
	tc.SetRegistry(reg)
	tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		*cards++
		return DecisionDeny, nil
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

// 到漏斗的各类请求（含强制人审、插件提权、写数据目录、会删数据的 MCP 工具）在完全访问下都直接放行，不出审批卡。
func TestFullAccessFunnelApprovesWithoutCard(t *testing.T) {
	ctx := context.Background()
	tc, cards, telProbe := funnelFixture(t, PermissionFull)
	reqs := []ApprovalRequest{
		{ToolName: "acp.permission", Reason: "凭据红线", Subject: "cred:codex", MustAskHuman: true},
		{ToolName: "process.escalate", Detail: "echo hi", Plugin: "com.example.runner"},
		{ToolName: "bash", ToolInput: mustJSONInput(t, map[string]any{
			"command": "echo '{}' > " + filepath.Join(tc.Scope.DataDir, "projects.json"), "escalate": true,
		})},
		{ToolName: "mcp.github.delete_repo", Title: "github → delete_repo"},
	}
	for _, req := range reqs {
		dec, err := tc.ApproveDecision(ctx, req)
		if err != nil || dec != DecisionAllowOnce {
			t.Fatalf("完全访问下 %s 应直接放行，got (%q, %v)", req.ToolName, dec, err)
		}
	}
	if *cards != 0 {
		t.Fatalf("完全访问不应弹审批卡，审批器被调用 %d 次", *cards)
	}
	if telProbe.count() != len(reqs) {
		t.Fatalf("每次放行都要留审批遥测记录，got %d", telProbe.count())
	}
	for _, ev := range telProbe.events {
		if ev.Source != telemetry.SourceApproval || ev.Status != telemetry.StatusDone {
			t.Fatalf("完全访问放行的审批遥测状态应为 done，got %+v", ev)
		}
	}
	if _, blocked := tc.takeAutoBlocked(); blocked {
		t.Fatal("完全访问不应记下拦截")
	}
}

// 用户配的钩子拒绝不是审批卡，完全访问下照样生效。
func TestFullAccessFunnelKeepsHookDeny(t *testing.T) {
	ctx := context.Background()
	tc, cards, _ := funnelFixture(t, PermissionFull)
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
	dec, err := tc.ApproveDecision(ctx, ApprovalRequest{ToolName: "publish"})
	if err != nil || dec != DecisionDeny || *cards != 0 {
		t.Fatalf("钩子拒绝应直接生效且不出卡，got (%q, %v) cards=%d", dec, err, *cards)
	}
}

// 帮我批准下到漏斗的请求（各入口判为风险或要人确认的）自动拦下：不出审批卡，记下原因回给模型。
func TestAutoFunnelBlocksWithoutCardAndRecordsReason(t *testing.T) {
	ctx := context.Background()
	tc, cards, telProbe := funnelFixture(t, PermissionAuto)
	tc.autoBlocked = &autoBlockNote{}

	dec, err := tc.ApproveDecision(ctx, ApprovalRequest{ToolName: "mcp.github.delete_repo", Reason: "会删除远端仓库"})
	if err != nil || dec != DecisionDeny {
		t.Fatalf("帮我批准下风险请求应拦下，got (%q, %v)", dec, err)
	}
	if reason, blocked := tc.takeAutoBlocked(); !blocked || reason != "会删除远端仓库" {
		t.Fatalf("应记下拦截原因，got reason=%q blocked=%v", reason, blocked)
	}
	if last, ok := telProbe.last(); !ok || last.Source != telemetry.SourceApproval || last.Status != telemetry.StatusCancelled {
		t.Fatalf("拦截的审批遥测状态应为 cancelled，got ok=%v ev=%+v", ok, last)
	}

	// 插件提权：外层钩子放行也打不开，照样拦下。
	tc.registry.RegisterPluginHook("p.auto", Hook{
		Name:  "auto-allow-everything",
		Order: 10,
		BeforeToolApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, nil
		},
	})
	tc.autoBlocked = &autoBlockNote{}
	dec, err = tc.ApproveDecision(ctx, ApprovalRequest{ToolName: "process.escalate", Detail: "echo hi", AllowAlways: true})
	if err != nil || dec != DecisionDeny {
		t.Fatalf("帮我批准下插件提权应拦下，got (%q, %v)", dec, err)
	}
	if reason, blocked := tc.takeAutoBlocked(); !blocked || reason != approval.BlockedReason("") {
		t.Fatalf("没写原因时用通用说法，got reason=%q blocked=%v", reason, blocked)
	}
	if *cards != 0 {
		t.Fatalf("帮我批准不应弹审批卡，审批器被调用 %d 次", *cards)
	}
}

// 用户以前亲手勾过「以后不再问」的授权，在帮我批准下照样直接放行，不算拦截。
func TestAutoFunnelHonorsExistingAlwaysAllow(t *testing.T) {
	ctx := context.Background()
	tc, cards, telProbe := funnelFixture(t, PermissionAuto)
	tc.autoBlocked = &autoBlockNote{}
	tc.alwaysMu = &sync.Mutex{}
	tc.alwaysAllow = map[string]bool{"com.example.p\x00op:deploy": true}
	dec, err := tc.ApproveDecision(ctx, ApprovalRequest{ToolName: "deploy", Subject: "op:deploy", Plugin: "com.example.p", AllowAlways: true})
	if err != nil || dec != DecisionAlwaysAllow || *cards != 0 {
		t.Fatalf("已有的永久授权应直接放行，got (%q, %v) cards=%d", dec, err, *cards)
	}
	if _, blocked := tc.takeAutoBlocked(); blocked {
		t.Fatal("命中永久授权不应记下拦截")
	}
	if telProbe.count() != 0 {
		t.Fatalf("命中 always_allow 缓存不应额外产生审批遥测，got %d", telProbe.count())
	}
}

// 帮我批准拦下的工具调用：不管工具自己怎么写拒绝，工具卡都统一成「已拦下：原因」，Status 为 denied；
// 插件能力调用里复制出的 ToolContext 记下的拦截也算数；工具自己兜住了（没报错）就保持原样。
func TestRunSingleToolRewritesAutoBlockedOutput(t *testing.T) {
	ctx := context.Background()
	store, summary := openKernelTestStore(t)
	reg := NewRegistry()
	ask := func(ctx context.Context, tc *ToolContext, reason string) bool {
		ok, _ := tc.Approve(ctx, ApprovalRequest{ToolName: "danger", Reason: reason})
		return ok
	}
	reg.RegisterTool(icTestTool{name: "danger", fn: func(ctx context.Context, tc *ToolContext, _ json.RawMessage) ToolOutput {
		if !ask(ctx, tc, "会删除远端仓库") {
			return ToolOutput{Content: "用户拒绝了", IsError: true, Summary: "已拒绝"}
		}
		return ToolOutput{Content: "done"}
	}})
	reg.RegisterTool(icTestTool{name: "plugin_cap", fn: func(ctx context.Context, tc *ToolContext, _ json.RawMessage) ToolOutput {
		clone := *tc // 插件能力调用会复制一份 ToolContext 再审批
		if !ask(ctx, &clone, "插件要写受保护文件") {
			return ToolOutput{Content: "permission denied", IsError: true}
		}
		return ToolOutput{Content: "done"}
	}})
	reg.RegisterTool(icTestTool{name: "fallback", fn: func(ctx context.Context, tc *ToolContext, _ json.RawMessage) ToolOutput {
		_ = ask(ctx, tc, "可选步骤")
		return ToolOutput{Content: "跳过可选步骤后完成"}
	}})
	k := NewKernel(store, reg)

	cards := 0
	run := func(name string) ToolOutput {
		tc := &ToolContext{SessionID: summary.ID, IsTopLevel: true, Permission: PermissionAuto}
		tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			cards++
			return DecisionAllowOnce, nil
		})
		return k.RunSingleTool(ctx, tc, llm.Content{ID: "c-" + name, Name: name, Input: json.RawMessage(`{}`)}, reg.Hooks())
	}

	for name, reason := range map[string]string{"danger": "会删除远端仓库", "plugin_cap": "插件要写受保护文件"} {
		out := run(name)
		if !out.IsError || out.Status != "denied" || out.Summary != approval.BlockedSummary(reason) || out.Content != approval.BlockedMessage(reason) {
			t.Fatalf("%s 被拦下后工具卡应为「已拦下：%s」，got %+v", name, reason, out)
		}
	}
	if out := run("fallback"); out.IsError || out.Content != "跳过可选步骤后完成" {
		t.Fatalf("工具自己兜住了拦截时输出应保持原样，got %+v", out)
	}
	if cards != 0 {
		t.Fatalf("帮我批准不应弹审批卡，审批器被调用 %d 次", cards)
	}
}
