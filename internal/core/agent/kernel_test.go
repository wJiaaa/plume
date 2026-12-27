// kernel_test.go 验证微内核 NewKernel、纯数值 RecordSpend、RunBeforePromptSubmit、NewExternalToolContext 与 ExecuteExternalTool 契约。
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

func openKernelTestStore(t *testing.T) (*session.Store, session.Summary) {
	t.Helper()
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	summary, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return store, summary
}

func TestKernelRecordSpendPureNumericAndPricingTiers(t *testing.T) {
	ctx := context.Background()
	store, sum := openKernelTestStore(t)
	k := NewKernel(store, nil)

	// 1. 零用量请求必须静默跳过，不污染账本。
	if err := k.RecordSpend(ctx, TurnSpendInput{
		Record: session.SpendRecord{SessionID: sum.ID, Provider: "anthropic", Model: "claude-sonnet"},
	}); err != nil {
		t.Fatalf("zero-usage RecordSpend err=%v", err)
	}
	if recs, _ := store.ListSpend(ctx, sum.ID); len(recs) != 0 {
		t.Fatalf("zero-usage must not record spend, got %d", len(recs))
	}

	// 2. 纯数值入参 + 长上下文阶梯定价 + 耗时与工具指标完整落盘。
	baseCR := 0.3
	baseCW := 3.75
	pricing := &llm.ModelPricing{
		Input:      3.0,
		Output:     15.0,
		CacheRead:  &baseCR,
		CacheWrite: &baseCW,
		Tiers: []llm.PricingTier{{
			AboveTokens: 200_000,
			Input:       6.0,
			Output:      22.5,
		}},
	}
	thinkingMS := int64(80)
	toolsCount, toolErrors, toolMS := 2, 1, int64(120)
	err := k.RecordSpend(ctx, TurnSpendInput{
		Record: session.SpendRecord{
			SessionID:  sum.ID,
			Provider:   "anthropic",
			Model:      "claude-sonnet-4",
			Input:      150_000,
			CacheRead:  100_000,
			Output:     20_000,
			ThinkingMS: &thinkingMS,
			Tools:      &toolsCount,
			ToolErrors: &toolErrors,
			ToolMS:     &toolMS,
		},
		StartedAt:   1000,
		FirstWordAt: 1200,
		FinishedAt:  1600,
		Pricing:     pricing,
	})
	if err != nil {
		t.Fatalf("RecordSpend failed: %v", err)
	}

	// 3. chatgpt 未传定价自动走 ZeroPricing；SpendRecordFromReply 正确提取回复元数据。
	reply := llm.Message{
		Role:     llm.RoleAssistant,
		Provider: "chatgpt",
		Model:    "gpt-5.4",
		Usage:    &llm.Usage{Input: 400, Output: 50},
	}
	if err := k.RecordSpend(ctx, SpendRecordFromReply(sum.ID, "", "", nil, reply)); err != nil {
		t.Fatalf("RecordSpend from reply failed: %v", err)
	}

	recs, err := store.ListSpend(ctx, sum.ID)
	if err != nil || len(recs) != 2 {
		t.Fatalf("expected 2 spend records, got len=%d err=%v", len(recs), err)
	}
	r0 := recs[0]
	// 150k*6/1e6 + 100k*0.3/1e6 + 20k*22.5/1e6 = 0.9 + 0.03 + 0.45 = 1.38
	if !r0.Priced || r0.Cost < 1.379 || r0.Cost > 1.381 {
		t.Fatalf("tiered cost mismatch: priced=%v cost=%.4f", r0.Priced, r0.Cost)
	}
	if r0.DurationMS == nil || *r0.DurationMS != 600 || r0.FirstTokenMS == nil || *r0.FirstTokenMS != 200 || r0.StreamMS == nil || *r0.StreamMS != 400 {
		t.Fatalf("timing columns mismatch: %+v", r0)
	}
	if r0.Tools == nil || *r0.Tools != 2 || r0.ToolErrors == nil || *r0.ToolErrors != 1 || r0.ToolMS == nil || *r0.ToolMS != 120 {
		t.Fatalf("tool columns mismatch: %+v", r0)
	}
	if r0.Parts.User == nil || *r0.Parts.User != 250_000 || r0.Parts.OutputReply == nil || *r0.Parts.OutputReply != 20_000 {
		t.Fatalf("default aux parts mismatch: %+v", r0.Parts)
	}
	r1 := recs[1]
	if r1.Provider != "chatgpt" || !r1.Priced || r1.Cost != 0 {
		t.Fatalf("chatgpt zero pricing mismatch: %+v", r1)
	}
}

func TestKernelRunBeforePromptSubmitAndExecuteExternalTool(t *testing.T) {
	ctx := context.Background()
	store, sum := openKernelTestStore(t)
	reg := NewRegistry()

	var executedInput string
	reg.RegisterTool(icTestTool{
		name:     "ext_write",
		readOnly: false,
		fn: func(_ context.Context, _ *ToolContext, input json.RawMessage) ToolOutput {
			executedInput = string(input)
			return ToolOutput{Content: "written"}
		},
	})
	reg.RegisterPluginHook("p.submit", Hook{
		Name:  "submit-outer",
		Order: 10,
		BeforePromptSubmit: func(_ context.Context, _ PromptSubmitInput) (PromptSubmitResult, error) {
			return PromptSubmitResult{AppendContext: "outer-note", OverrideCWD: "/tmp/override"}, nil
		},
	})
	reg.RegisterPluginHook("p.submit2", Hook{
		Name:  "submit-inner",
		Order: 20,
		BeforePromptSubmit: func(_ context.Context, in PromptSubmitInput) (PromptSubmitResult, error) {
			if !in.Continue && in.CWD != "/tmp/override" {
				t.Errorf("inner hook should observe overridden CWD, got %q", in.CWD)
			}
			if in.Continue && in.CWD != "/tmp/orig-cont" {
				t.Errorf("continue inner hook must keep original CWD, got %q", in.CWD)
			}
			return PromptSubmitResult{AppendContext: "inner-note"}, nil
		},
	})

	k := NewKernel(store, reg)
	req := TurnRequest{
		SessionID: sum.ID,
		Text:      "hello",
		Scope:     workspace.Scope{CWD: "/tmp/orig"},
	}
	appendCtx, blockReason, blocked := k.RunBeforePromptSubmit(ctx, &req, PermissionAuto)
	if blocked || blockReason != "" || req.Scope.CWD != "/tmp/override" || appendCtx != "outer-note\n\ninner-note" {
		t.Fatalf("unexpected RunBeforePromptSubmit result: append=%q reason=%q blocked=%v cwd=%q", appendCtx, blockReason, blocked, req.Scope.CWD)
	}

	// v2.12 统一续跑语义：Continue 仍回调 BeforePromptSubmit 允许追加上下文，但硬禁止改写 CWD 或阻断。
	contReq := TurnRequest{SessionID: sum.ID, Continue: true, Text: "cont", Scope: workspace.Scope{CWD: "/tmp/orig-cont"}}
	if a, _, b := k.RunBeforePromptSubmit(ctx, &contReq, PermissionAuto); b || a != "outer-note\n\ninner-note" || contReq.Scope.CWD != "/tmp/orig-cont" {
		t.Fatalf("Continue turn must append context without overriding CWD or blocking, got append=%q blocked=%v cwd=%q", a, b, contReq.Scope.CWD)
	}

	// ExecuteExternalTool 在只读上下文下必须拦截写工具，在读写上下文下放行执行。
	roTC := k.NewExternalToolContext(ctx, req, true, true)
	roOut := k.ExecuteExternalTool(ctx, roTC, "ext_write", json.RawMessage(`{"k":"v"}`))
	if !roOut.IsError || roOut.Status != "denied" || executedInput != "" {
		t.Fatalf("read-only external tool context must deny mutating tool: out=%+v exec=%q", roOut, executedInput)
	}

	rwTC := k.NewExternalToolContext(ctx, req, false, true)
	rwOut := k.ExecuteExternalTool(ctx, rwTC, "ext_write", json.RawMessage(`{"k":"v"}`))
	if rwOut.IsError || rwOut.Content != "written" || !strings.Contains(executedInput, `"v"`) {
		t.Fatalf("writable external tool context should execute tool: out=%+v exec=%q", rwOut, executedInput)
	}

	// 阻断钩子优先阻断。
	reg.RegisterPluginHook("p.block", Hook{
		Name:  "block",
		Order: 5,
		BeforePromptSubmit: func(_ context.Context, _ PromptSubmitInput) (PromptSubmitResult, error) {
			return PromptSubmitResult{Block: true, Reason: "policy-deny"}, nil
		},
	})
	_, reason, isBlocked := k.RunBeforePromptSubmit(ctx, &req, PermissionAuto)
	if !isBlocked || reason != "policy-deny" {
		t.Fatalf("expected policy-deny block, got blocked=%v reason=%q", isBlocked, reason)
	}

	// ForgetSession 与 ResetRepetitionWatch 在空与非空会话下均并发安全无 panic。
	_ = k.SessionRepetitionWatch(sum.ID, false)
	k.ResetRepetitionWatch(sum.ID)
	k.ForgetSession(sum.ID)
	var nilK *Kernel
	nilK.ResetRepetitionWatch(sum.ID)
	nilK.ForgetSession(sum.ID)
}

type spyTelemetryObserver struct {
	events []telemetry.Event
}

func (s *spyTelemetryObserver) Enabled() bool                                         { return true }
func (s *spyTelemetryObserver) Record(ev telemetry.Event)                             { s.events = append(s.events, ev) }
func (s *spyTelemetryObserver) RecordHookTrace(_, _, _ string, _ telemetry.HookTrace) {}

func TestObserveToolDoneForwardsRedactedDetails(t *testing.T) {
	store, sum := openKernelTestStore(t)
	k := NewKernel(store, NewRegistry())
	obs := &spyTelemetryObserver{}
	k.SetObserver(obs)

	tc := &ToolContext{EngineID: "plume.default-harness", SessionID: sum.ID, TurnNo: 1}
	call := llm.Content{ID: "tu-1", Name: "edit", Input: json.RawMessage(`{"path":"a.go"}`)}
	res := llm.Content{
		ToolUseID:  "tu-1",
		Name:       "edit",
		Summary:    "已编辑 a.go",
		Result:     "ok",
		Details:    json.RawMessage(`{"kind":"edit","matchStrategy":"block_anchor","token":"Bearer secret_edit_detail_987654"}`),
		DurationMs: 12,
	}
	k.ObserveToolDone(tc, call, res, time.Now().Add(-12*time.Millisecond))
	if len(obs.events) != 1 {
		t.Fatalf("expected 1 telemetry event, got %d", len(obs.events))
	}
	got := obs.events[0].Detail
	if !strings.Contains(got, `"matchStrategy":"block_anchor"`) || strings.Contains(got, "secret_edit_detail_987654") {
		t.Fatalf("ObserveToolDone 应透传并脱敏 Details，got=%q", got)
	}
}
