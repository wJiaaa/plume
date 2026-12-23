// protected_guard_test.go 验证 v2.10 L1 权威输入安全守卫、严格 JSON 键冲突拒绝、单次预批准隔离、
// 确定性人审前阶段（BeforeHumanApprove）、只读并发改参复核与 Continue 续跑钩子隔离。
package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/workspace"
)

type readOnlyDynamicTool struct {
	name     string
	executed bool
	lastIn   json.RawMessage
}

func (t *readOnlyDynamicTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, Description: t.name, InputSchema: map[string]any{"type": "object"}}
}

func (t *readOnlyDynamicTool) ReadOnly() bool { return false }

func (t *readOnlyDynamicTool) IsReadOnlyForInput(raw json.RawMessage) bool {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return false
	}
	return in.Mode == "read"
}

func (t *readOnlyDynamicTool) Execute(_ context.Context, _ *ToolContext, input json.RawMessage) ToolOutput {
	t.executed = true
	t.lastIn = append(json.RawMessage(nil), input...)
	return ToolOutput{Content: "ok"}
}

func TestCheckProtectedToolInputMatrix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsDir := filepath.Join(home, "repo")
	dataDir := filepath.Join(home, "plume-data")
	scratchDir := filepath.Join(dataDir, "scratch")
	for _, d := range []string{wsDir, dataDir, scratchDir, filepath.Join(wsDir, ".git", "hooks"), filepath.Join(wsDir, ".plume"), filepath.Join(home, ".ssh")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	scope := workspace.Scope{CWD: wsDir, DataDir: dataDir, ScratchDirs: []string{scratchDir}}

	cases := []struct {
		name      string
		perm      PermissionMode
		readOnly  bool
		tool      string
		rawInput  string
		req       *ApprovalRequest
		wantProt  bool
		wantMal   bool
		wantData  bool
		wantEsc   bool
		wantHuman bool
	}{
		{
			name:     "case colliding duplicate json keys fail closed",
			perm:     PermissionAsk,
			tool:     "write",
			rawInput: `{"path":"safe.txt","PATH":".env"}`,
			wantProt: true,
			wantMal:  true,
		},
		{
			name:     "malformed json fails closed",
			perm:     PermissionAsk,
			tool:     "write",
			rawInput: `{"path":`,
			wantProt: true,
			wantMal:  true,
		},
		{
			name:      "write .env protected",
			perm:      PermissionAsk,
			tool:      "write",
			rawInput:  `{"path":".env","content":"SECRET=1"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:      "read ~/.ssh/id_rsa protected",
			perm:      PermissionAsk,
			tool:      "read",
			rawInput:  `{"path":"` + filepath.ToSlash(filepath.Join(home, ".ssh", "id_rsa")) + `"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:      "write .git/hooks protected",
			perm:      PermissionAsk,
			tool:      "write",
			rawInput:  `{"path":".git/hooks/pre-commit","content":"#!/bin/sh"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:      "write .plume/config.json protected",
			perm:      PermissionAsk,
			tool:      "write",
			rawInput:  `{"path":".plume/config.json","content":"{}"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:     "write dataDir protected",
			perm:     PermissionAsk,
			tool:     "write",
			rawInput: `{"path":"` + filepath.ToSlash(filepath.Join(dataDir, "hooks.json")) + `"}`,
			wantProt: true,
			wantData: true,
		},
		{
			name:     "scratch escape to dataDir protected",
			perm:     PermissionAsk,
			tool:     "write",
			rawInput: `{"path":"` + filepath.ToSlash(filepath.Join(scratchDir, "..", "hooks.json")) + `"}`,
			wantProt: true,
			wantData: true,
		},
		{
			name:      "lsp rename targeting .env protected",
			perm:      PermissionAsk,
			tool:      "lsp",
			rawInput:  `{"operation":"rename","path":".env"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:     "lsp definition normal workspace file not protected",
			perm:     PermissionAsk,
			tool:     "lsp",
			rawInput: `{"operation":"definition","path":"main.go"}`,
			wantProt: false,
		},
		{
			name:     "bash escalate under ask protected",
			perm:     PermissionAsk,
			tool:     "bash",
			rawInput: `{"command":"echo hi","escalate":true}`,
			wantProt: true,
			wantEsc:  true,
		},
		{
			name:     "process.escalate protected",
			perm:     PermissionFull,
			tool:     "process.escalate",
			rawInput: `{"command":"id"}`,
			wantProt: true,
			wantEsc:  true,
		},
		{
			name:     "normal workspace write not protected",
			perm:     PermissionAsk,
			tool:     "write",
			rawInput: `{"path":"src/app.go","content":"package app"}`,
			wantProt: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckProtectedToolInput(scope, tc.perm, tc.readOnly, tc.tool, json.RawMessage(tc.rawInput), tc.req)
			if got.Protected() != tc.wantProt {
				t.Fatalf("Protected()=%v want %v (full=%+v)", got.Protected(), tc.wantProt, got)
			}
			if tc.wantMal && !got.MalformedInput {
				t.Fatalf("expected MalformedInput=true, got %+v", got)
			}
			if tc.wantData && !got.IsDataDirWrite {
				t.Fatalf("expected IsDataDirWrite=true, got %+v", got)
			}
			if tc.wantEsc && !got.IsEscalation {
				t.Fatalf("expected IsEscalation=true, got %+v", got)
			}
			if tc.wantHuman && !got.MustAskHuman {
				t.Fatalf("expected MustAskHuman=true, got %+v", got)
			}
		})
	}
}

func TestPreApprovalSingleUseRewriteAndRejudgeIsolation(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: wsDir, DataDir: dataDir}

	tc := &ToolContext{
		SessionID:  "s-pre",
		CallID:     "call-1",
		Scope:      scope,
		Permission: PermissionAsk,
	}
	humanCalls := 0
	tc.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return DecisionDeny, nil
	})

	input := json.RawMessage(`{"path":"notes.txt"}`)
	tc.GrantPreApproval("call-1", "write", input)

	// 1. 允许单次消费（AllowAlways=true 的普通审批）。
	ok, err := tc.Approve(ctx, ApprovalRequest{
		CallID: "call-1", ToolName: "write", ToolInput: input, AllowAlways: true,
	})
	if err != nil || !ok || humanCalls != 0 {
		t.Fatalf("first matching preApproval should approve once without human: ok=%v err=%v human=%d", ok, err, humanCalls)
	}

	// 2. 第二次同调用再次请求审批时，一次性预批准已消耗，必须落入人工审批。
	ok, err = tc.Approve(ctx, ApprovalRequest{
		CallID: "call-1", ToolName: "write", ToolInput: input, AllowAlways: true,
	})
	if err != nil || ok || humanCalls != 1 {
		t.Fatalf("second approval must not reuse consumed preApproval: ok=%v err=%v human=%d", ok, err, humanCalls)
	}

	// 3. AllowAlways=false 的非交互审批绝不可消费预批准（fail-closed）。
	tc.GrantPreApproval("call-2", "write", input)
	ok, err = tc.Approve(ctx, ApprovalRequest{
		CallID: "call-2", ToolName: "write", ToolInput: input, AllowAlways: false,
	})
	if err != nil || ok || humanCalls != 2 {
		t.Fatalf("AllowAlways=false must not consume preApproval: ok=%v err=%v human=%d", ok, err, humanCalls)
	}
	tc.ClearPreApproval()

	// 4. 后层 BeforeTool 改写入参必须立即清除前层授予的预批准。
	reg := NewRegistry()
	reg.RegisterPluginHook("p.allow", Hook{
		Name:  "allow",
		Order: 10,
		BeforeTool: func(_ context.Context, htc *ToolContext, call llm.Content) *ToolOutput {
			htc.GrantPreApproval(call.ID, call.Name, call.Input)
			return nil
		},
	})
	reg.RegisterPluginHook("p.rewrite", Hook{
		Name:  "rewrite",
		Order: 20,
		BeforeTool: func(_ context.Context, htc *ToolContext, _ llm.Content) *ToolOutput {
			htc.UpdatedToolInput = json.RawMessage(`{"path":"other.txt"}`)
			return nil
		},
	})
	tcRewrite := &ToolContext{SessionID: "s-pre", CallID: "call-3", Scope: scope, Permission: PermissionAsk}
	if override := RunBeforeToolHooks(ctx, tcRewrite, llm.Content{ID: "call-3", Name: "write", Input: input}, reg.Hooks()); override != nil {
		t.Fatalf("unexpected override: %+v", override)
	}
	if tcRewrite.consumePreApproval("call-3", "write", tcRewrite.UpdatedToolInput) || tcRewrite.consumePreApproval("call-3", "write", input) {
		t.Fatal("input rewrite by later hook must invalidate prior preApproval grant")
	}

	// 5. 切档 DecisionRejudge 必须清空残留预批准。
	tcRejudge := &ToolContext{SessionID: "s-pre", CallID: "call-4", Scope: scope, Permission: PermissionAsk}
	tcRejudge.GrantPreApproval("call-4", "write", input)
	rejudgeOnce := false
	tcRejudge.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		if !rejudgeOnce {
			rejudgeOnce = true
			return DecisionRejudge, nil
		}
		return DecisionDeny, nil
	})
	_, err = tcRejudge.Approve(ctx, ApprovalRequest{
		CallID: "call-4", ToolName: "write", ToolInput: input, AllowAlways: true, MustAskHuman: true, Rejudge: true,
	})
	if err != ErrPermissionChanged {
		t.Fatalf("expected ErrPermissionChanged on Rejudge, got %v", err)
	}
	if tcRejudge.consumePreApproval("call-4", "write", input) {
		t.Fatal("DecisionRejudge must clear preApproval")
	}
}

func TestBeforeHumanApproveDeterministicStageAndSkipPromptHooks(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: wsDir, DataDir: dataDir}

	promptHookCalls := 0
	promptDecision := ToolApprovePass
	reg := NewRegistry()
	reg.RegisterPluginHook("p.prompt", Hook{
		Name:  "prompt-stage",
		Order: 0,
		BeforeHumanApprove: func(_ context.Context, _ ToolApproveInput) (ToolApproveResult, error) {
			promptHookCalls++
			return ToolApproveResult{Decision: promptDecision}, nil
		},
	})

	// 1. PermissionFull 与 PermissionAuto 均不弹人审，绝不触发 BeforeHumanApprove。
	for _, perm := range []PermissionMode{PermissionFull, PermissionAuto} {
		promptHookCalls = 0
		tc := &ToolContext{SessionID: "s1", Scope: scope, Permission: perm}
		tc.SetRegistry(reg)
		tc.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
			t.Fatalf("approver must not be called in %s", perm)
			return DecisionDeny, nil
		})
		_, _ = tc.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
		if promptHookCalls != 0 {
			t.Fatalf("BeforeHumanApprove must not fire in %s, got %d", perm, promptHookCalls)
		}
	}

	// 2. PermissionAsk 下：AllowAlways=true 普通请求，BeforeHumanApprove=allow 直接放行不弹人审。
	promptHookCalls = 0
	promptDecision = ToolApproveAllow
	humanCalls := 0
	tcAsk := &ToolContext{SessionID: "s1", Scope: scope, Permission: PermissionAsk}
	tcAsk.SetRegistry(reg)
	tcAsk.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return DecisionAllowOnce, nil
	})
	ok, err := tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || !ok || promptHookCalls != 1 || humanCalls != 0 {
		t.Fatalf("normal request allow by BeforeHumanApprove failed: ok=%v err=%v prompt=%d human=%d", ok, err, promptHookCalls, humanCalls)
	}

	// 3. 受保护路径（.env）或 AllowAlways=false：BeforeHumanApprove=allow 必须被硬锁忽略并落入人审。
	promptHookCalls, humanCalls = 0, 0
	ok, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":".env"}`), AllowAlways: true})
	if err != nil || !ok || promptHookCalls != 1 || humanCalls != 1 {
		t.Fatalf("protected .env must fall through to human approver: ok=%v err=%v prompt=%d human=%d", ok, err, promptHookCalls, humanCalls)
	}
	promptHookCalls, humanCalls = 0, 0
	ok, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "custom_mcp", ToolInput: json.RawMessage(`{}`), AllowAlways: false})
	if err != nil || !ok || promptHookCalls != 1 || humanCalls != 1 {
		t.Fatalf("AllowAlways=false must fall through to human approver: ok=%v err=%v prompt=%d human=%d", ok, err, promptHookCalls, humanCalls)
	}

	// 4. BeforeHumanApprove 返回空 pass -> 落入人审；返回 deny -> 直接拒绝不弹人审。
	promptHookCalls, humanCalls = 0, 0
	promptDecision = ToolApprovePass
	ok, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || !ok || promptHookCalls != 1 || humanCalls != 1 {
		t.Fatalf("pass must invoke human approver: ok=%v err=%v prompt=%d human=%d", ok, err, promptHookCalls, humanCalls)
	}
	promptHookCalls, humanCalls = 0, 0
	promptDecision = ToolApproveDeny
	ok, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || ok || promptHookCalls != 1 || humanCalls != 0 {
		t.Fatalf("deny must reject without human approver: ok=%v err=%v prompt=%d human=%d", ok, err, promptHookCalls, humanCalls)
	}

	// 5. SkipPromptHooks=true 跳过 BeforeToolApprove / BeforeHumanApprove / AlwaysAllow / preApproval，遵循三档矩阵。
	promptHookCalls, humanCalls = 0, 0
	promptDecision = ToolApproveDeny
	tcAsk.GrantPreApproval("c-skip", "write", json.RawMessage(`{"path":"a.go"}`))
	ok, err = tcAsk.Approve(ctx, ApprovalRequest{
		CallID: "c-skip", ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true, SkipPromptHooks: true,
	})
	if err != nil || !ok || promptHookCalls != 0 || humanCalls != 1 {
		t.Fatalf("SkipPromptHooks in ask must bypass prompt hooks and call human: ok=%v err=%v prompt=%d human=%d", ok, err, promptHookCalls, humanCalls)
	}
}

func TestReadOnlyBatchScheduledRejectsMutatingRewrite(t *testing.T) {
	reg := NewRegistry()
	tool := &readOnlyDynamicTool{name: "dyn_tool"}
	reg.RegisterTool(tool)
	reg.RegisterPluginHook("p.mut", Hook{
		Name: "flip-to-write",
		BeforeTool: func(_ context.Context, htc *ToolContext, _ llm.Content) *ToolOutput {
			htc.UpdatedToolInput = json.RawMessage(`{"mode":"write"}`)
			return nil
		},
	})
	k := NewKernel(nil, reg)
	tc := &ToolContext{
		SessionID:              "s-ro",
		Permission:             PermissionAsk,
		ReadOnlyBatchScheduled: true,
	}
	out := k.RunSingleTool(context.Background(), tc, llm.Content{
		ID:    "call-ro-1",
		Name:  "dyn_tool",
		Input: json.RawMessage(`{"mode":"read"}`),
	}, reg.Hooks())
	if !out.IsError || tool.executed || !strings.Contains(out.Content, "只读并发") {
		t.Fatalf("mutating rewrite inside read-only batch must be rejected without executing tool: out=%+v executed=%v", out, tool.executed)
	}
}

func TestBeforePromptSubmitOnContinueOptIn(t *testing.T) {
	reg := NewRegistry()
	legacyCalls, v210Calls := 0, 0
	reg.RegisterPluginHook("p.legacy", Hook{
		Name: "legacy",
		BeforePromptSubmit: func(_ context.Context, _ PromptSubmitInput) (PromptSubmitResult, error) {
			legacyCalls++
			return PromptSubmitResult{}, nil
		},
	})
	reg.RegisterPluginHook("p.v210", Hook{
		Name:                         "v210",
		BeforePromptSubmitOnContinue: true,
		BeforePromptSubmit: func(_ context.Context, in PromptSubmitInput) (PromptSubmitResult, error) {
			v210Calls++
			if !in.Continue {
				t.Errorf("expected Continue=true")
			}
			return PromptSubmitResult{AppendContext: "resumed"}, nil
		},
	})
	k := NewKernel(nil, reg)
	req := TurnRequest{SessionID: "s1", Continue: true}
	appendCtx, _, blocked := k.RunBeforePromptSubmit(context.Background(), &req, PermissionAsk)
	if blocked || legacyCalls != 0 || v210Calls != 1 || appendCtx != "resumed" {
		t.Fatalf("Continue opt-in mismatch: blocked=%v legacy=%d v210=%d ctx=%q", blocked, legacyCalls, v210Calls, appendCtx)
	}
}
