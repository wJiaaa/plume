// protected_guard_test.go 验证 v2.10 L1 权威输入安全守卫、严格 JSON 键冲突拒绝、单次预批准隔离、
// 确定性人审前阶段（BeforeHumanApprove）、只读并发改参复核与 Continue 续跑钩子隔离。
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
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
	for _, d := range []string{wsDir, dataDir, scratchDir, filepath.Join(wsDir, ".git", "hooks"), filepath.Join(wsDir, ".plume", "hooks"), filepath.Join(wsDir, ".claude", "hooks"), filepath.Join(home, ".ssh")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	claudeSettings := filepath.Join(wsDir, ".claude", "settings.json")
	if err := os.WriteFile(claudeSettings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkToClaude := filepath.Join(wsDir, "claude-link.json")
	if err := os.Symlink(claudeSettings, symlinkToClaude); err != nil {
		t.Fatal(err)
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
			name:     "bash escalate under ask protected",
			perm:     PermissionAsk,
			tool:     "bash",
			rawInput: `{"command":"echo hi","escalate":true}`,
			wantProt: true,
			wantEsc:  true,
		},
		{
			name:      "write .plume/hooks/pre.sh protected in auto",
			perm:      PermissionAuto,
			tool:      "write",
			rawInput:  `{"path":".plume/hooks/pre.sh","content":"#!/bin/sh"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:      "edit .claude/settings.json protected in auto",
			perm:      PermissionAuto,
			tool:      "edit",
			rawInput:  `{"path":".claude/settings.json"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:      "write symlink to .claude/settings.json protected in auto",
			perm:      PermissionAuto,
			tool:      "write",
			rawInput:  `{"path":"claude-link.json","content":"{}"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:      "write .mcp.json protected in auto",
			perm:      PermissionAuto,
			tool:      "write",
			rawInput:  `{"path":".mcp.json","content":"{}"}`,
			wantProt:  true,
			wantHuman: true,
		},
		{
			name:     "process.escalate protected in ask",
			perm:     PermissionAsk,
			tool:     "process.escalate",
			rawInput: `{"command":"id"}`,
			wantProt: true,
			wantEsc:  true,
		},
		{
			name:     "process.escalate exempt in bypass",
			perm:     PermissionBypass,
			tool:     "process.escalate",
			rawInput: `{"command":"id"}`,
			wantProt: false,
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
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})

	input := json.RawMessage(`{"path":"notes.txt"}`)
	tc.GrantPreApproval("call-1", "write", input)

	// 1. 允许单次消费（AllowAlways=true 的普通审批）。
	dec, err := tc.Approve(ctx, ApprovalRequest{
		CallID: "call-1", ToolName: "write", ToolInput: input, AllowAlways: true,
	})
	if err != nil || !dec.Approved() || humanCalls != 0 {
		t.Fatalf("first matching preApproval should approve once without human: dec=%+v err=%v human=%d", dec, err, humanCalls)
	}

	// 2. 第二次同调用再次请求审批时，一次性预批准已消耗，必须落入人工审批。
	dec, err = tc.Approve(ctx, ApprovalRequest{
		CallID: "call-1", ToolName: "write", ToolInput: input, AllowAlways: true,
	})
	if err != nil || dec.Approved() || humanCalls != 1 {
		t.Fatalf("second approval must not reuse consumed preApproval: dec=%+v err=%v human=%d", dec, err, humanCalls)
	}

	// 3. AllowAlways=false 的非交互审批绝不可消费预批准（fail-closed）。
	tc.GrantPreApproval("call-2", "write", input)
	dec, err = tc.Approve(ctx, ApprovalRequest{
		CallID: "call-2", ToolName: "write", ToolInput: input, AllowAlways: false,
	})
	if err != nil || dec.Approved() || humanCalls != 2 {
		t.Fatalf("AllowAlways=false must not consume preApproval: dec=%+v err=%v human=%d", dec, err, humanCalls)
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

	// 5. 切档 VerdictRejudge 必须清空残留预批准。
	tcRejudge := &ToolContext{SessionID: "s-pre", CallID: "call-4", Scope: scope, Permission: PermissionAsk}
	tcRejudge.GrantPreApproval("call-4", "write", input)
	rejudgeOnce := false
	tcRejudge.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
		if !rejudgeOnce {
			rejudgeOnce = true
			return ApprovalDecision{Verdict: VerdictRejudge}, nil
		}
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})
	_, err = tcRejudge.Approve(ctx, ApprovalRequest{
		CallID: "call-4", ToolName: "write", ToolInput: input, AllowAlways: true, MustAskHuman: true, Rejudge: true,
	})
	if err != ErrPermissionChanged {
		t.Fatalf("expected ErrPermissionChanged on Rejudge, got %v", err)
	}
	if tcRejudge.consumePreApproval("call-4", "write", input) {
		t.Fatal("VerdictRejudge must clear preApproval")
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

	// 1. PermissionBypass 非自保护请求与无人值守 PermissionAuto 均不弹人审，绝不触发 BeforeHumanApprove。
	for _, cfg := range []struct {
		perm PermissionMode
		att  Attendance
	}{
		{perm: PermissionBypass, att: approval.AttendanceInteractive},
		{perm: PermissionAuto, att: approval.AttendanceUnattended},
	} {
		promptHookCalls = 0
		tc := &ToolContext{SessionID: "s1", Scope: scope, Permission: cfg.perm, Attendance: cfg.att}
		tc.SetRegistry(reg)
		tc.SetApprover(func(_ context.Context, _ ApprovalRequest) (ApprovalDecision, error) {
			t.Fatalf("approver must not be called in %s/%v", cfg.perm, cfg.att)
			return ApprovalDecision{Verdict: VerdictDeny}, nil
		})
		_, _ = tc.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
		if promptHookCalls != 0 {
			t.Fatalf("BeforeHumanApprove must not fire in %s/%v, got %d", cfg.perm, cfg.att, promptHookCalls)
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
		return ApprovalDecision{Verdict: VerdictAllowOnce}, nil
	})
	dec, err := tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || !dec.Approved() || promptHookCalls != 1 || humanCalls != 0 {
		t.Fatalf("normal request allow by BeforeHumanApprove failed: dec=%+v err=%v prompt=%d human=%d", dec, err, promptHookCalls, humanCalls)
	}

	// 3. 受保护路径（.env）或 AllowAlways=false：BeforeHumanApprove=allow 必须被硬锁忽略并落入人审。
	promptHookCalls, humanCalls = 0, 0
	dec, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":".env"}`), AllowAlways: true})
	if err != nil || !dec.Approved() || promptHookCalls != 1 || humanCalls != 1 {
		t.Fatalf("protected .env must fall through to human approver: dec=%+v err=%v prompt=%d human=%d", dec, err, promptHookCalls, humanCalls)
	}
	promptHookCalls, humanCalls = 0, 0
	dec, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "custom_mcp", ToolInput: json.RawMessage(`{}`), AllowAlways: false})
	if err != nil || !dec.Approved() || promptHookCalls != 1 || humanCalls != 1 {
		t.Fatalf("AllowAlways=false must fall through to human approver: dec=%+v err=%v prompt=%d human=%d", dec, err, promptHookCalls, humanCalls)
	}

	// 4. BeforeHumanApprove 返回空 pass -> 落入人审；返回 deny -> 直接拒绝不弹人审。
	promptHookCalls, humanCalls = 0, 0
	promptDecision = ToolApprovePass
	dec, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || !dec.Approved() || promptHookCalls != 1 || humanCalls != 1 {
		t.Fatalf("pass must invoke human approver: dec=%+v err=%v prompt=%d human=%d", dec, err, promptHookCalls, humanCalls)
	}
	promptHookCalls, humanCalls = 0, 0
	promptDecision = ToolApproveDeny
	dec, err = tcAsk.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || dec.Approved() || promptHookCalls != 1 || humanCalls != 0 {
		t.Fatalf("deny must reject without human approver: dec=%+v err=%v prompt=%d human=%d", dec, err, promptHookCalls, humanCalls)
	}

	// 4. SkipPromptHooks=true 跳过 BeforeToolApprove / BeforeHumanApprove / AlwaysAllow / preApproval，遵循三档矩阵。
	promptHookCalls, humanCalls = 0, 0
	promptDecision = ToolApproveDeny
	tcAsk.GrantPreApproval("c-skip", "write", json.RawMessage(`{"path":"a.go"}`))
	dec, err = tcAsk.Approve(ctx, ApprovalRequest{
		CallID: "c-skip", ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true, SkipPromptHooks: true,
	})
	if err != nil || !dec.Approved() || promptHookCalls != 0 || humanCalls != 1 {
		t.Fatalf("SkipPromptHooks in ask must bypass prompt hooks and call human: dec=%+v err=%v prompt=%d human=%d", dec, err, promptHookCalls, humanCalls)
	}
}

func TestApprovalHookErrorDegradesToAskOrFailsClosed(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: wsDir, DataDir: dataDir}
	hookErr := errors.New("hook boom")

	// 1. 前置 BeforeToolApprove 报错：即使已有 AlwaysAllowGrant 或处于 PermissionBypass，也必须降级人审且拒绝放行时不得放行。
	store := NewAlwaysAllowStore(dataDir)
	if err := store.Grant(AlwaysAllowGrant{Subject: "cmd:ok", Plugin: "p"}); err != nil {
		t.Fatal(err)
	}
	preErrReg := NewRegistry()
	preErrReg.RegisterPluginHook("p.err", Hook{
		Name:  "pre-err",
		Order: 10,
		BeforeToolApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, hookErr
		},
	})
	for _, perm := range []PermissionMode{PermissionAsk, PermissionAuto, PermissionBypass} {
		humanCalls := 0
		tc := &ToolContext{SessionID: "s-pre-err", Scope: scope, Permission: perm, alwaysStore: store}
		tc.SetRegistry(preErrReg)
		tc.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			humanCalls++
			return ApprovalDecision{Verdict: VerdictDeny}, nil
		})
		dec, err := tc.Approve(ctx, ApprovalRequest{ToolName: "bash", Subject: "cmd:ok", Plugin: "p", AllowAlways: true})
		if err != nil || dec.Approved() || humanCalls != 1 {
			t.Fatalf("perm=%s pre-hook error must degrade to human ask and deny: dec=%+v err=%v humanCalls=%d", perm, dec, err, humanCalls)
		}
	}

	// 1b. 前置 BeforeToolApprove 报错时，即使 BeforeHumanApprove 返回 Allow 也绝不可绕过人审静默放行。
	preErrPromptAllowReg := NewRegistry()
	preErrPromptAllowReg.RegisterPluginHook("p.pre.err", Hook{
		Name:  "pre-err",
		Order: 10,
		BeforeToolApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, hookErr
		},
	})
	preErrPromptAllowReg.RegisterPluginHook("p.prompt.allow", Hook{
		Name:  "prompt-allow",
		Order: 20,
		BeforeHumanApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, nil
		},
	})
	humanCalls := 0
	tcPreErrPromptAllow := &ToolContext{SessionID: "s-pre-err-prompt-allow", Scope: scope, Permission: PermissionAsk}
	tcPreErrPromptAllow.SetRegistry(preErrPromptAllowReg)
	tcPreErrPromptAllow.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})
	dec, err := tcPreErrPromptAllow.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || dec.Approved() || humanCalls != 1 {
		t.Fatalf("pre-hook error must block BeforeHumanApprove auto-allow and ask human: dec=%+v err=%v humanCalls=%d", dec, err, humanCalls)
	}

	// 2. BeforeHumanApprove 报错：不得跳过人审（后续 allow 钩子也不可覆盖）。
	promptErrReg := NewRegistry()
	promptErrReg.RegisterPluginHook("p.prompt.err", Hook{
		Name:  "prompt-err",
		Order: 10,
		BeforeHumanApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, hookErr
		},
	})
	promptErrReg.RegisterPluginHook("p.prompt.allow", Hook{
		Name:  "prompt-allow",
		Order: 20,
		BeforeHumanApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{Decision: ToolApproveAllow}, nil
		},
	})
	humanCalls = 0
	tcPrompt := &ToolContext{SessionID: "s-prompt-err", Scope: scope, Permission: PermissionAsk}
	tcPrompt.SetRegistry(promptErrReg)
	tcPrompt.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return ApprovalDecision{Verdict: VerdictDeny}, nil
	})
	dec, err = tcPrompt.Approve(ctx, ApprovalRequest{ToolName: "write", ToolInput: json.RawMessage(`{"path":"a.go"}`), AllowAlways: true})
	if err != nil || dec.Approved() || humanCalls != 1 {
		t.Fatalf("prompt-hook error must fall through to human ask: dec=%+v err=%v humanCalls=%d", dec, err, humanCalls)
	}

	// 3. 后置 BeforeToolApprove 报错：自动放行（AlwaysAllow）降级人审（批准仅单次）；人工已放行则 fail-closed 拒绝。
	postErrReg := NewRegistry()
	postErrReg.RegisterPluginHook("p.post.err", Hook{
		Name:  "post-err",
		Order: DefaultApprovalHookOrder + 10,
		BeforeToolApprove: func(context.Context, ToolApproveInput) (ToolApproveResult, error) {
			return ToolApproveResult{}, hookErr
		},
	})
	humanCalls = 0
	tcPostAuto := &ToolContext{SessionID: "s-post-auto", Scope: scope, Permission: PermissionAsk, alwaysStore: store}
	tcPostAuto.SetRegistry(postErrReg)
	tcPostAuto.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return ApprovalDecision{Verdict: VerdictAllowAlways}, nil
	})
	dec, err = tcPostAuto.Approve(ctx, ApprovalRequest{ToolName: "bash", Subject: "cmd:ok", Plugin: "p", AllowAlways: true})
	if err != nil || dec.Verdict != VerdictAllowOnce || dec.Source != SourceHuman || humanCalls != 1 {
		t.Fatalf("post-hook error on auto-allow must ask human once: dec=%+v err=%v humanCalls=%d", dec, err, humanCalls)
	}

	humanCalls = 0
	tcPostHuman := &ToolContext{SessionID: "s-post-human", Scope: scope, Permission: PermissionAsk}
	tcPostHuman.SetRegistry(postErrReg)
	tcPostHuman.SetApprover(func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		humanCalls++
		return ApprovalDecision{Verdict: VerdictAllowOnce}, nil
	})
	dec, err = tcPostHuman.Approve(ctx, ApprovalRequest{ToolName: "bash", Subject: "cmd:new", Plugin: "p", AllowAlways: true})
	if err != nil || dec.Approved() || dec.Source != SourceHook || humanCalls != 1 {
		t.Fatalf("post-hook error after human allow must fail closed without reprompt: dec=%+v err=%v humanCalls=%d", dec, err, humanCalls)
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

func TestBeforePromptSubmitContinueUnifiedV212(t *testing.T) {
	reg := NewRegistry()
	callsA, callsB := 0, 0
	reg.RegisterPluginHook("p.alpha", Hook{
		Name:  "alpha",
		Order: 10,
		BeforePromptSubmit: func(_ context.Context, in PromptSubmitInput) (PromptSubmitResult, error) {
			callsA++
			if !in.Continue {
				t.Errorf("expected Continue=true in alpha")
			}
			// 续跑时尝试改写 CWD 与阻断，宿主必须硬禁止这两项操作而保留 AppendContext。
			return PromptSubmitResult{
				AppendContext: "resumed-alpha",
				OverrideCWD:   "/tmp/forbidden-continue-cwd",
				Block:         true,
				Reason:        "must-not-block-continue",
			}, nil
		},
	})
	reg.RegisterPluginHook("p.beta", Hook{
		Name:  "beta",
		Order: 20,
		BeforePromptSubmit: func(_ context.Context, in PromptSubmitInput) (PromptSubmitResult, error) {
			callsB++
			if !in.Continue {
				t.Errorf("expected Continue=true in beta")
			}
			return PromptSubmitResult{AppendContext: "resumed-beta"}, nil
		},
	})
	k := NewKernel(nil, reg)
	origCWD := t.TempDir()
	req := TurnRequest{
		SessionID: "s1",
		Continue:  true,
		Scope:     workspace.Scope{CWD: origCWD},
	}
	appendCtx, blockReason, blocked := k.RunBeforePromptSubmit(context.Background(), &req, PermissionAsk)
	if blocked || blockReason != "" {
		t.Fatalf("continue turn must never be blocked: blocked=%v reason=%q", blocked, blockReason)
	}
	if req.Scope.CWD != origCWD {
		t.Fatalf("continue turn must never override CWD: got=%q want=%q", req.Scope.CWD, origCWD)
	}
	if callsA != 1 || callsB != 1 || appendCtx != "resumed-alpha\n\nresumed-beta" {
		t.Fatalf("unified continue BeforePromptSubmit mismatch: calls=(%d,%d) ctx=%q", callsA, callsB, appendCtx)
	}
}
