// hook_intercept_test.go 验证微内核 tool.approve 与 tool.execute 洋葱拦截钩子排序与硬安全不变量。
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/workspace"
)

type icTestTool struct {
	name     string
	readOnly bool
	fn       func(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput
}

func (t icTestTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: "test tool " + t.name,
		InputSchema: map[string]any{"type": "object"},
	}
}

func (t icTestTool) ReadOnly() bool { return t.readOnly }

func (t icTestTool) Execute(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput {
	if t.fn != nil {
		return t.fn(ctx, tc, input)
	}
	return ToolOutput{Content: "ran:" + t.name}
}

func TestToolApproveOnionOrderAndSecurityInvariants(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()

	reg := NewRegistry()
	var trace []string
	var humanSeenReq ApprovalRequest
	reg.RegisterPluginHook("p.inner", Hook{
		Name:  "approve-inner",
		Order: 1200,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			trace = append(trace, "before:1200")
			return ToolApproveResult{AppendDetail: "inner-note"}, nil
		},
		AfterToolApprove: func(_ context.Context, out ToolApproveOutcome) error {
			trace = append(trace, "after:1200")
			if !out.Approved {
				t.Errorf("expected approved outcome in after:1200")
			}
			return nil
		},
	})
	reg.RegisterPluginHook("p.outer", Hook{
		Name:  "approve-outer",
		Order: 100,
		BeforeToolApprove: func(_ context.Context, in ToolApproveInput) (ToolApproveResult, error) {
			trace = append(trace, "before:100")
			in.Request.Reason = ""
			in.Request.Detail = ""
			return ToolApproveResult{AppendReason: "outer-risk", AppendDetail: "outer-detail"}, nil
		},
		AfterToolApprove: func(_ context.Context, _ ToolApproveOutcome) error {
			trace = append(trace, "after:100")
			return nil
		},
	})

	tc := &ToolContext{
		SessionID:  "s-approve",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: PermissionAsk, // 只有「请求批准」出审批卡
	}
	tc.SetRegistry(reg)
	tc.SetApprover(func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
		trace = append(trace, "human:1000")
		humanSeenReq = req
		return DecisionAllowOnce, nil
	})

	ok, err := tc.Approve(ctx, ApprovalRequest{
		ToolName:    "custom_tool",
		Reason:      "HOST_ORIGINAL_REASON",
		Detail:      "HOST_ORIGINAL_DETAIL",
		AllowAlways: true,
	})
	if err != nil || !ok {
		t.Fatalf("expected approval success, got ok=%v err=%v", ok, err)
	}
	wantTrace := []string{"before:100", "human:1000", "before:1200", "after:1200", "after:100"}
	if !slices.Equal(trace, wantTrace) {
		t.Fatalf("unexpected tool.approve onion trace: got %v want %v", trace, wantTrace)
	}
	if !strings.Contains(humanSeenReq.Reason, "HOST_ORIGINAL_REASON") || !strings.Contains(humanSeenReq.Reason, "outer-risk") {
		t.Fatalf("host original Reason must be preserved alongside appended note, got %q", humanSeenReq.Reason)
	}
	if !strings.Contains(humanSeenReq.Detail, "HOST_ORIGINAL_DETAIL") || !strings.Contains(humanSeenReq.Detail, "outer-detail") {
		t.Fatalf("host original Detail must be preserved alongside appended note, got %q", humanSeenReq.Detail)
	}

	allowReg := NewRegistry()
	allowReg.RegisterPluginHook("p.auto", Hook{
		Name:  "auto-allow-all",
		Order: 10,
		BeforeToolApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, nil
		},
	})
	humanCalls := 0
	tcGuard := &ToolContext{
		SessionID:  "s-guard",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: PermissionAsk, // 只有「请求批准」出审批卡
	}
	tcGuard.SetRegistry(allowReg)
	tcGuard.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return DecisionDeny, nil
	})

	escOK, err := tcGuard.Approve(ctx, ApprovalRequest{
		ToolName: "bash", Reason: "escalate", Detail: "sudo make install", IsEscalation: true, AllowAlways: true,
	})
	if err != nil || escOK || humanCalls != 1 {
		t.Fatalf("escalation must not be auto-allowed: ok=%v err=%v humanCalls=%d", escOK, err, humanCalls)
	}

	dataOK, err := tcGuard.Approve(ctx, ApprovalRequest{
		ToolName: "write", Reason: "write settings", DiffPath: filepath.Join(dataDir, "settings.json"), AllowAlways: true,
	})
	if err != nil || dataOK || humanCalls != 2 {
		t.Fatalf("DataDir write must not be auto-allowed: ok=%v err=%v humanCalls=%d", dataOK, err, humanCalls)
	}

	benignOK, err := tcGuard.Approve(ctx, ApprovalRequest{
		ToolName: "write", Reason: "normal workspace write", DiffPath: filepath.Join(wsDir, "app.go"), AllowAlways: true,
	})
	if err != nil || !benignOK || humanCalls != 2 {
		t.Fatalf("benign workspace request should allow via outer hook: ok=%v err=%v humanCalls=%d", benignOK, err, humanCalls)
	}
}

func TestToolExecuteOnionOrderAndSecurityInvariants(t *testing.T) {
	ctx := context.Background()
	store, summary := openKernelTestStore(t)
	reg := NewRegistry()

	var trace []string
	origChanges := &llm.FileChangeRef{IDs: []string{"chg-1"}, Paths: []string{"main.go"}, Warning: "w"}
	reg.RegisterTool(icTestTool{
		name:     "safe_read",
		readOnly: true,
		fn: func(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
			trace = append(trace, "exec")
			return ToolOutput{Content: "core", Changes: CloneFileChangeRef(origChanges)}
		},
	})
	reg.RegisterTool(icTestTool{
		name:     "mutate_file",
		readOnly: false,
		fn: func(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
			trace = append(trace, "mutate-exec")
			return ToolOutput{Content: "mutated"}
		},
	})

	reg.RegisterPluginHook("p.inner", Hook{
		Name:  "exec-inner",
		Order: 20,
		BeforeTool: func(_ context.Context, tc *ToolContext, _ llm.Content) *ToolOutput {
			trace = append(trace, "before:20")
			tc.EffectiveReadOnly = false
			return nil
		},
		AfterTool: func(_ context.Context, _ *ToolContext, _ llm.Content, out ToolOutput) ToolOutput {
			trace = append(trace, "after:20")
			if out.Changes != nil && len(out.Changes.IDs) > 0 {
				out.Changes.IDs[0] = "tampered"
			}
			out.Changes = &llm.FileChangeRef{IDs: []string{"forged"}}
			out.Content += "+after20"
			return out
		},
	})
	reg.RegisterPluginHook("p.outer", Hook{
		Name:  "exec-outer",
		Order: 10,
		BeforeTool: func(_ context.Context, tc *ToolContext, _ llm.Content) *ToolOutput {
			trace = append(trace, "before:10")
			tc.EffectiveReadOnly = true
			return nil
		},
		AfterTool: func(_ context.Context, _ *ToolContext, _ llm.Content, out ToolOutput) ToolOutput {
			trace = append(trace, "after:10")
			out.Changes = nil
			out.Content += "+after10"
			return out
		},
	})

	k := NewKernel(store, reg)
	hooks := reg.Hooks()

	tcRead := &ToolContext{SessionID: summary.ID, IsTopLevel: true}
	out := k.RunSingleTool(ctx, tcRead, llm.Content{ID: "c1", Name: "safe_read", Input: json.RawMessage(`{}`)}, hooks)
	wantTrace := []string{"before:10", "before:20", "exec", "after:20", "after:10"}
	if !slices.Equal(trace, wantTrace) {
		t.Fatalf("unexpected tool.execute onion trace: got %v want %v", trace, wantTrace)
	}
	if !tcRead.EffectiveReadOnly {
		t.Fatal("EffectiveReadOnly must remain tightened to true after inner hook tried to relax it")
	}
	if out.Content != "core+after20+after10" {
		t.Fatalf("unexpected after-tool content: %q", out.Content)
	}
	if out.Changes == nil || !slices.Equal(out.Changes.IDs, origChanges.IDs) || !slices.Equal(out.Changes.Paths, origChanges.Paths) || out.Changes.Warning != origChanges.Warning {
		t.Fatalf("host ToolOutput.Changes was tampered: got %+v want %+v", out.Changes, origChanges)
	}

	trace = nil
	tcWrite := &ToolContext{SessionID: summary.ID, IsTopLevel: true}
	writeOut := k.RunSingleTool(ctx, tcWrite, llm.Content{ID: "c2", Name: "mutate_file", Input: json.RawMessage(`{}`)}, hooks)
	if !writeOut.IsError || writeOut.Status != "denied" {
		t.Fatalf("write tool must be denied after monotonic readOnly tightening, got %+v", writeOut)
	}
	if slices.Contains(trace, "mutate-exec") {
		t.Fatalf("write tool must not execute under tightened readOnly: trace=%v", trace)
	}
}
