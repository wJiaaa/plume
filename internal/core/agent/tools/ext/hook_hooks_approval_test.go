package ext_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func TestPreToolUse_AllowAndAskApprovalIntegration(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	wsDir := t.TempDir()

	var preDecision atomic.Value
	preDecision.Store("allow")

	exec := &fakeHookExecutor{
		handler: func(_ context.Context, req hooks.ExecRequest) hooks.ExecResult {
			if req.Event == hooks.EventPreToolUse {
				dec := preDecision.Load().(string)
				body, _ := json.Marshal(map[string]any{
					"hookSpecificOutput": map[string]any{
						"hookEventName":            "PreToolUse",
						"permissionDecision":       dec,
						"permissionDecisionReason": "policy:" + dec,
					},
				})
				return hooks.ExecResult{Stdout: body}
			}
			return hooks.ExecResult{ExitCode: 0}
		},
	}

	bundle, err := ext.NewBundle(ext.BundleConfig{DataDir: dataDir, HooksExecutor: exec})
	if err != nil {
		t.Fatalf("NewBundle: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	if err := bundle.HooksStore.SaveUserHooks(hooks.HookSet{
		Events: map[hooks.Event][]hooks.MatcherGroup{
			hooks.EventPreToolUse: {{Hooks: []hooks.HookDefinition{{Name: "pre-gate", Command: "mock-pre"}}}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	hb := bundle.HooksBridge()
	ah := hb.AgentHook()

	// 1. PreToolUse 返回 allow 时：普通工具调用经 WrapApprover 直接放行，不弹人工审批。
	var humanCalls atomic.Int32
	baseApprover := func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		humanCalls.Add(1)
		return agent.DecisionDeny, nil
	}
	tc := &agent.ToolContext{
		SessionID:  "s-pre",
		CallID:     "call-normal",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAsk,
	}
	normalInput := json.RawMessage(`{"path":"notes.txt"}`)
	if override := ah.BeforeTool(ctx, tc, llm.Content{ID: "call-normal", Name: "write", Input: normalInput}); override != nil {
		t.Fatalf("unexpected override on allow: %+v", override)
	}
	wrapped := hb.WrapApprover(tc, map[string]any{"path": "notes.txt"}, baseApprover)
	dec, err := wrapped(ctx, agent.ApprovalRequest{
		SessionID: "s-pre", CallID: "call-normal", ToolName: "write", ToolInput: normalInput, AllowAlways: true,
	})
	if err != nil || dec != agent.DecisionAllowOnce {
		t.Fatalf("expected PreToolUse allow to skip human prompt, got dec=%q err=%v", dec, err)
	}
	if humanCalls.Load() != 0 {
		t.Fatalf("human approver should not be called on unlocked allow, got %d", humanCalls.Load())
	}

	// 2. PreToolUse 返回 allow，但目标为密钥文件 .env：安全护栏必须仍强落人工审批。
	tcSecret := &agent.ToolContext{
		SessionID:  "s-pre",
		CallID:     "call-secret",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAsk,
	}
	secretInput := json.RawMessage(`{"path":".env"}`)
	if override := ah.BeforeTool(ctx, tcSecret, llm.Content{ID: "call-secret", Name: "write", Input: secretInput}); override != nil {
		t.Fatalf("unexpected override on secret allow pre-step: %+v", override)
	}
	wrappedSecret := hb.WrapApprover(tcSecret, map[string]any{"path": ".env"}, baseApprover)
	dec, _ = wrappedSecret(ctx, agent.ApprovalRequest{
		SessionID: "s-pre", CallID: "call-secret", ToolName: "write", ToolInput: secretInput,
	})
	if dec != agent.DecisionDeny || humanCalls.Load() != 1 {
		t.Fatalf("expected locked secret guard to force human approval, dec=%q calls=%d", dec, humanCalls.Load())
	}

	// 3. PreToolUse 返回 ask：即使在 PermissionFull 下也通过 SendTurn 立即触发人工审批；拒绝时拦截执行且工具不被调用。
	preDecision.Store("ask")
	var askHits atomic.Int32
	var toolExecuted atomic.Int32
	sessStore, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	defer func() { _ = sessStore.Close() }()
	sum, err := sessStore.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	reg := agent.NewRegistry()
	reg.RegisterHook(ah)
	reg.RegisterTool(dummyEchoTool{onRun: func() { toolExecuted.Add(1) }})
	ag := agent.NewKernel(sessStore, reg)
	step := 0
	mdl := fakeTurnModel(func(_ context.Context, _ []llm.Message) llm.Message {
		step++
		if step == 1 {
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content:    []llm.Content{{Type: "tool_use", ID: "call-ask", Name: "dummy_echo", Input: json.RawMessage(`{}`)}},
			}
		}
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "done"}}}
	})
	approver := hb.WrapApprover(&agent.ToolContext{SessionID: sum.ID, Scope: workspace.Scope{CWD: wsDir, DataDir: dataDir}, Permission: agent.PermissionFull}, nil, func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		askHits.Add(1)
		if req.AllowAlways {
			t.Errorf("PreToolUse ask must disable AllowAlways")
		}
		return agent.DecisionDeny, nil
	})
	if _, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "run tool",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionFull,
		Approver:   approver,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn error: %v", err)
	}
	if askHits.Load() != 1 {
		t.Fatalf("expected PreToolUse ask to invoke human approver once, got %d", askHits.Load())
	}
	if toolExecuted.Load() != 0 {
		t.Fatalf("denied PreToolUse ask must block tool execution, got %d runs", toolExecuted.Load())
	}

	// 4. PreToolUse ask 在 PermissionAsk 下经真实 SendTurn 同意后：首张卡带 Detail，且工具内部再次调 tc.Approve 不得二次弹窗。
	var approvedCalls atomic.Int32
	var seenDetail string
	var approveToolRuns atomic.Int32
	reg2 := agent.NewRegistry()
	reg2.RegisterHook(ah)
	reg2.RegisterTool(dummyApprovalTool{onRun: func(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
		ok, aerr := tc.Approve(ctx, agent.ApprovalRequest{
			CallID:      tc.CallID,
			SessionID:   tc.SessionID,
			ToolName:    "write",
			Title:       "write",
			Detail:      "draft.md",
			ToolInput:   raw,
			AllowAlways: true,
		})
		if aerr != nil || !ok {
			return agent.ToolOutput{Content: "denied by tool", IsError: true}
		}
		approveToolRuns.Add(1)
		return agent.ToolOutput{Content: "written"}
	}})
	ag2 := agent.NewKernel(sessStore, reg2)
	sum2, err := sessStore.Create(ctx)
	if err != nil {
		t.Fatalf("create session 2: %v", err)
	}
	step2 := 0
	mdl2 := fakeTurnModel(func(_ context.Context, _ []llm.Message) llm.Message {
		step2++
		if step2 == 1 {
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content:    []llm.Content{{Type: "tool_use", ID: "call-ask-ok", Name: "write", Input: json.RawMessage(`{"path":"draft.md"}`)}},
			}
		}
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "done"}}}
	})
	approver2 := hb.WrapApprover(&agent.ToolContext{SessionID: sum2.ID, Scope: workspace.Scope{CWD: wsDir, DataDir: dataDir}, Permission: agent.PermissionAsk}, nil, func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approvedCalls.Add(1)
		seenDetail = req.Detail
		return agent.DecisionAllowOnce, nil
	})
	if _, err := harness.NewDefaultHarness(ag2).RunTurn(ctx, mdl2, agent.TurnRequest{
		SessionID:  sum2.ID,
		Text:       "write draft",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
		Permission: agent.PermissionAsk,
		Approver:   approver2,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn 2 error: %v", err)
	}
	if seenDetail != "draft.md" {
		t.Fatalf("expected PreToolUse ask card Detail to show target path, got %q", seenDetail)
	}
	if approvedCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 human approval prompt (no double prompt), got %d", approvedCalls.Load())
	}
	if approveToolRuns.Load() != 1 {
		t.Fatalf("expected tool to run once after approval, got %d", approveToolRuns.Load())
	}
}

type dummyApprovalTool struct {
	onRun func(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput
}

func (d dummyApprovalTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: "write", InputSchema: map[string]any{"type": "object"}}
}
func (d dummyApprovalTool) ReadOnly() bool { return false }
func (d dummyApprovalTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	return d.onRun(ctx, tc, raw)
}

type dummyEchoTool struct{ onRun func() }

func (d dummyEchoTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: "dummy_echo", InputSchema: map[string]any{"type": "object"}}
}
func (d dummyEchoTool) ReadOnly() bool { return true }
func (d dummyEchoTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	if d.onRun != nil {
		d.onRun()
	}
	return agent.ToolOutput{Content: "ran"}
}

type fakeTurnModel func(ctx context.Context, history []llm.Message) llm.Message

func (f fakeTurnModel) Stream(ctx context.Context, history []llm.Message, _ func(string)) (llm.Message, error) {
	return f(ctx, history), nil
}
