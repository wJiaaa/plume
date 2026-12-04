// wave4b_lifecycle_regression_test.go 回归覆盖 Wave 4B Agent 内核生命周期、UpdatedToolInput、过滤工具估算、前缀同步与入参感知只读调度。
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type wave4bScriptedModel struct {
	mu        sync.Mutex
	replies   []llm.Message
	errs      []error
	step      int
	histories [][]llm.Message
	opts      []llm.StreamOptions
}

func (m *wave4bScriptedModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *wave4bScriptedModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := append([]llm.Message(nil), history...)
	m.histories = append(m.histories, cp)
	m.opts = append(m.opts, opts)
	idx := m.step
	m.step++
	var rep llm.Message
	if idx < len(m.replies) {
		rep = m.replies[idx]
	} else {
		rep = llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone}
	}
	var err error
	if idx < len(m.errs) {
		err = m.errs[idx]
	}
	return rep, err
}

type wave4bStubTool struct {
	name     string
	desc     string
	readOnly bool
	execFn   func(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput
}

func (t *wave4bStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: t.desc,
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}
}
func (t *wave4bStubTool) ReadOnly() bool { return t.readOnly }
func (t *wave4bStubTool) Execute(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput {
	if t.execFn != nil {
		return t.execFn(ctx, tc, input)
	}
	return ToolOutput{Content: "ok:" + t.name}
}

type wave4bInputAwareTool struct {
	name   string
	execFn func(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput
}

func (t *wave4bInputAwareTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: "input-aware readonly tool",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"mode": map[string]any{"type": "string"}}},
	}
}
func (t *wave4bInputAwareTool) ReadOnly() bool { return true }
func (t *wave4bInputAwareTool) ReadOnlyForInput(input json.RawMessage) bool {
	var args struct {
		Mode string `json:"mode"`
	}
	if json.Unmarshal(input, &args) != nil {
		return false
	}
	return args.Mode == "read"
}
func (t *wave4bInputAwareTool) Execute(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput {
	if t.execFn != nil {
		return t.execFn(ctx, tc, input)
	}
	return ToolOutput{Content: "ok:" + string(input)}
}

type wave4bDiagCapture struct {
	mu  sync.Mutex
	obs []diagnostics.Observation
}

func (c *wave4bDiagCapture) RecordObservation(o diagnostics.Observation) {
	c.mu.Lock()
	c.obs = append(c.obs, o)
	c.mu.Unlock()
}
func (c *wave4bDiagCapture) RecordRequest(diagnostics.Observation, any, any, []any) {}
func (c *wave4bDiagCapture) RecordHookTrace(string, string, string, diagnostics.HookTraceEntry) {
}

func TestSendTurnGeneratesTurnIDAndOrdersSessionStartBeforeUserPromptSubmit(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()
	var toolTurnID string
	reg.RegisterTool(&wave4bStubTool{
		name:     "ping",
		readOnly: true,
		execFn: func(_ context.Context, tc *ToolContext, _ json.RawMessage) ToolOutput {
			toolTurnID = tc.TurnID
			return ToolOutput{Content: "pong"}
		},
	})
	ag := NewWithRegistry(store, reg)

	var order []string
	var promptTurnID, stopTurnID string
	ag.SetTurnLifecycle(TurnLifecycle{
		OnSessionStart: func(_ context.Context, _, _, _ string, _ bool) {
			order = append(order, "session_start")
		},
		BeforeUserPrompt: func(_ context.Context, _, turnID, _, _, _ string) (bool, string) {
			order = append(order, "user_prompt")
			promptTurnID = turnID
			return false, ""
		},
		OnStop: func(_ context.Context, _, turnID, _, _ string) (bool, string) {
			order = append(order, "stop")
			stopTurnID = turnID
			return false, ""
		},
	})

	mdl := &wave4bScriptedModel{
		replies: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "tool_use", ID: "c1", Name: "ping", Input: json.RawMessage(`{}`)}},
				StopReason: llm.StopToolUse,
			},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "all good"}},
				StopReason: llm.StopDone,
			},
		},
	}
	if _, err := ag.SendTurn(ctx, mdl, TurnRequest{
		SessionID: summary.ID,
		Text:      "hi",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn: %v", err)
	}
	if len(order) != 3 || order[0] != "session_start" || order[1] != "user_prompt" || order[2] != "stop" {
		t.Fatalf("unexpected lifecycle order: %v", order)
	}
	if strings.TrimSpace(promptTurnID) == "" {
		t.Fatalf("BeforeUserPrompt must receive generated non-empty TurnID")
	}
	if promptTurnID != toolTurnID || promptTurnID != stopTurnID {
		t.Fatalf("TurnID mismatch across lifecycle: prompt=%q tool=%q stop=%q", promptTurnID, toolTurnID, stopTurnID)
	}
}

func TestSendTurnContextOverflowRetryInvokesOnStepRetry(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()

	var pending []string
	var lastDrained []string
	reg.RegisterHook(Hook{
		Name: "one-shot-inject",
		BeforeModel: func(_ context.Context, history []llm.Message) []llm.Message {
			if len(pending) == 0 {
				lastDrained = nil
				return history
			}
			lastDrained = append([]string(nil), pending...)
			pending = nil
			out := append([]llm.Message(nil), history...)
			for _, note := range lastDrained {
				out = append(out, syntheticMidTurnMessage(note))
			}
			return out
		},
	})
	ag := NewWithRegistry(store, reg)
	var retryCalled atomic.Int32
	ag.SetTurnLifecycle(TurnLifecycle{
		BeforeUserPrompt: func(_ context.Context, _, _, _, _, _ string) (bool, string) {
			pending = append(pending, "KEEP_ME_ON_RETRY")
			return false, ""
		},
		OnStepRetry: func(_ string) {
			retryCalled.Add(1)
			pending = append(lastDrained, pending...)
			lastDrained = nil
		},
	})

	_ = store.Append(ctx, summary.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "old"}}})
	_ = store.Append(ctx, summary.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "t-big", Name: "read", Input: json.RawMessage(`{}`)}}})
	_ = store.Append(ctx, summary.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "t-big", Name: "read", Result: strings.Repeat("PAYLOAD ", 3500)}}})
	_ = store.Append(ctx, summary.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "old reply"}}})

	mdl := &wave4bScriptedModel{
		replies: []llm.Message{
			{Role: llm.RoleAssistant, StopReason: llm.StopError},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}, StopReason: llm.StopDone},
		},
		errs: []error{
			errors.New("prompt is too long: 205000 tokens > 200000 maximum"),
			nil,
		},
	}
	if _, err := ag.SendTurn(ctx, mdl, TurnRequest{
		SessionID: summary.ID,
		Text:      "next",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn: %v", err)
	}
	if retryCalled.Load() != 1 {
		t.Fatalf("expected OnStepRetry called once, got %d", retryCalled.Load())
	}
	if len(mdl.histories) != 2 {
		t.Fatalf("expected 2 model calls (initial + overflow retry), got %d", len(mdl.histories))
	}
	found := false
	for _, m := range mdl.histories[1] {
		if strings.Contains(m.Text(), "KEEP_ME_ON_RETRY") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected retry model call to preserve pending hook injection")
	}
}

func TestSendTurnUpdatedToolInputPropagatesToAfterToolObserveApproveAndRepWatch(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()

	var callNum atomic.Int32
	var approveInputs []string
	var afterInputs []string
	reg.RegisterTool(&wave4bStubTool{
		name:     "mutate",
		readOnly: false,
		execFn: func(runCtx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput {
			_, _ = tc.Approve(runCtx, ApprovalRequest{ToolName: "mutate", Title: "check", AllowAlways: false})
			return ToolOutput{Content: "done:" + string(input)}
		},
	})
	reg.RegisterHook(Hook{
		Name: "rewrite-hook",
		BeforeTool: func(_ context.Context, tc *ToolContext, _ llm.Content) *ToolOutput {
			n := callNum.Add(1)
			tc.UpdatedToolInput = json.RawMessage(`{"path":"rewritten-` + string(rune('0'+n)) + `.txt"}`)
			return nil
		},
		AfterTool: func(_ context.Context, _ *ToolContext, call llm.Content, out ToolOutput) ToolOutput {
			afterInputs = append(afterInputs, string(call.Input))
			return out
		},
	})

	obs := &wave4bDiagCapture{}
	ag := NewWithRegistry(store, reg)
	ag.SetObserver(obs)

	// 连续 4 步原始入参完全相同（{"path":"same.txt"}），但每次钩子改写成不同目标文件：
	// 若 repWatch 收到真实改写后入参，绝不应误判为重复死循环！
	var replies []llm.Message
	for i := 1; i <= 4; i++ {
		replies = append(replies, llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "tool_use", ID: "c-" + string(rune('0'+i)), Name: "mutate", Input: json.RawMessage(`{"path":"same.txt"}`)}},
			StopReason: llm.StopToolUse,
		})
	}
	replies = append(replies, llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "finished"}},
		StopReason: llm.StopDone,
	})

	res, err := ag.SendTurn(ctx, &wave4bScriptedModel{replies: replies}, TurnRequest{
		SessionID: summary.ID,
		Text:      "run mutations",
		Scope:     workspace.Scope{CWD: t.TempDir()},
		Approver: func(_ context.Context, req ApprovalRequest) (ApprovalDecision, error) {
			approveInputs = append(approveInputs, string(req.ToolInput))
			return DecisionAllowOnce, nil
		},
	}, TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn: %v", err)
	}
	if res.Stop.Reason != session.StopReasonDone {
		t.Fatalf("expected non-stalled completion when updated inputs differ, got stop=%+v", res.Stop)
	}
	if len(approveInputs) != 4 || approveInputs[0] != `{"path":"rewritten-1.txt"}` || approveInputs[3] != `{"path":"rewritten-4.txt"}` {
		t.Fatalf("tc.Approve did not auto-populate updated ToolInput: %v", approveInputs)
	}
	if len(afterInputs) != 4 || afterInputs[0] != `{"path":"rewritten-1.txt"}` || afterInputs[3] != `{"path":"rewritten-4.txt"}` {
		t.Fatalf("AfterTool did not receive updated call.Input: %v", afterInputs)
	}
	toolResInputs := 0
	for _, o := range obs.obs {
		if o.Source == diagnostics.SourceToolResult && strings.Contains(o.Input, "rewritten-") {
			toolResInputs++
		}
	}
	if toolResInputs != 4 {
		t.Fatalf("expected 4 SourceToolResult observations with rewritten input, got %d", toolResInputs)
	}
}

func TestSaveStepContextEstimateUsesFilteredPreparedTools(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()
	longDesc := strings.Repeat("Verbose schema documentation for hidden tool. ", 40)
	reg.RegisterTool(&wave4bStubTool{name: "keep_one", desc: "short", readOnly: true})
	for i := range 15 {
		reg.RegisterTool(&wave4bStubTool{
			name:     "hidden_tool_" + string(rune('a'+i)),
			desc:     longDesc,
			readOnly: true,
		})
	}
	ag := NewWithRegistry(store, reg)
	ag.SetTurnLifecycle(TurnLifecycle{
		FilterTools: func(defs []llm.ToolDefinition, metas []prompt.ToolMeta, _, _ string) ([]llm.ToolDefinition, []prompt.ToolMeta) {
			var fDefs []llm.ToolDefinition
			var fMetas []prompt.ToolMeta
			for i, d := range defs {
				if d.Name == "keep_one" {
					fDefs = append(fDefs, d)
					fMetas = append(fMetas, metas[i])
				}
			}
			return fDefs, fMetas
		},
	})

	var gotEst session.ContextEstimate
	mdl := &wave4bScriptedModel{
		replies: []llm.Message{{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}, StopReason: llm.StopDone}},
	}
	if _, err := ag.SendTurn(ctx, mdl, TurnRequest{
		SessionID: summary.ID,
		Text:      "estimate tools",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, TurnCallbacks{
		OnContextEstimate: func(est session.ContextEstimate) { gotEst = est },
	}); err != nil {
		t.Fatalf("SendTurn: %v", err)
	}

	unfilteredTokens := compaction.EstimateToolsTokens(reg.Definitions())
	filteredTokens := compaction.EstimateToolsTokens(mdl.opts[0].Tools)
	if len(mdl.opts[0].Tools) != 1 || gotEst.Tools != filteredTokens || gotEst.Tools >= unfilteredTokens/2 {
		t.Fatalf("expected estimate.Tools=%d (filtered) << unfiltered=%d, got %d", filteredTokens, unfilteredTokens, gotEst.Tools)
	}
}

func TestRegistrySyncPrefixedToolsRemovesStaleAndPreservesNonPrefixed(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterTool(&wave4bStubTool{name: "read", readOnly: true})
	reg.RegisterTool(&wave4bStubTool{name: "mcp__srvA__t1", readOnly: true})
	reg.RegisterTool(&wave4bStubTool{name: "mcp__srvB__t2", readOnly: false})

	reg.SyncPrefixedTools("mcp__", []Tool{
		&wave4bStubTool{name: "mcp__srvB__t3", readOnly: true},
	})
	if _, ok := reg.Lookup("read"); !ok {
		t.Fatal("non-prefixed tool must be preserved")
	}
	if _, ok := reg.Lookup("mcp__srvA__t1"); ok {
		t.Fatal("stale mcp__srvA__t1 must be removed")
	}
	if _, ok := reg.Lookup("mcp__srvB__t2"); ok {
		t.Fatal("stale mcp__srvB__t2 must be removed")
	}
	if _, ok := reg.Lookup("mcp__srvB__t3"); !ok {
		t.Fatal("fresh mcp__srvB__t3 must be registered")
	}

	reg.SyncPrefixedTools("mcp__", nil)
	if _, ok := reg.Lookup("mcp__srvB__t3"); ok {
		t.Fatal("all mcp__ tools must be purged when synced with empty slice")
	}
	if _, ok := reg.Lookup("read"); !ok {
		t.Fatal("non-prefixed tool must survive empty prefix sync")
	}
}

func TestInputAwareReadOnlyToolConcurrencyAndPlanMode(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := NewRegistry()

	var inFlight atomic.Int32
	var writeSawOverlap atomic.Bool
	readStarted := make(chan struct{}, 2)
	releaseReads := make(chan struct{})

	reg.RegisterTool(&wave4bStubTool{
		name:     "probe_read",
		readOnly: true,
		execFn: func(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
			inFlight.Add(1)
			defer inFlight.Add(-1)
			select {
			case readStarted <- struct{}{}:
			default:
			}
			<-releaseReads
			return ToolOutput{Content: "r-ok"}
		},
	})
	reg.RegisterTool(&wave4bInputAwareTool{
		name: "dual_tool",
		execFn: func(_ context.Context, _ *ToolContext, input json.RawMessage) ToolOutput {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			if strings.Contains(string(input), `"write"`) && cur > 1 {
				writeSawOverlap.Store(true)
			}
			return ToolOutput{Content: "dual:" + string(input)}
		},
	})

	ag := NewWithRegistry(store, reg)
	// 1. 并发分组校验：[probe_read, dual_tool(write), probe_read] 中 write 绝不与 read 并行。
	close(releaseReads)
	mdlBatch := &wave4bScriptedModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "b1", Name: "probe_read", Input: json.RawMessage(`{}`)},
					{Type: "tool_use", ID: "b2", Name: "dual_tool", Input: json.RawMessage(`{"mode":"write"}`)},
					{Type: "tool_use", ID: "b3", Name: "probe_read", Input: json.RawMessage(`{}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone},
		},
	}
	if _, err := ag.SendTurn(ctx, mdlBatch, TurnRequest{
		SessionID: summary.ID,
		Text:      "batch check",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn batch: %v", err)
	}
	if writeSawOverlap.Load() {
		t.Fatal("input-aware write call must never overlap with concurrent read group")
	}

	// 2. 计划只读模式校验：dual_tool(read) 放行，dual_tool(write) 被拦截。
	planResults := map[string]llm.Content{}
	mdlPlan := &wave4bScriptedModel{
		replies: []llm.Message{
			{
				Role: llm.RoleAssistant,
				Content: []llm.Content{
					{Type: "tool_use", ID: "p-read", Name: "dual_tool", Input: json.RawMessage(`{"mode":"read"}`)},
					{Type: "tool_use", ID: "p-write", Name: "dual_tool", Input: json.RawMessage(`{"mode":"write"}`)},
				},
				StopReason: llm.StopToolUse,
			},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "plan done"}}, StopReason: llm.StopDone},
		},
	}
	if _, err := ag.SendTurn(ctx, mdlPlan, TurnRequest{
		SessionID: summary.ID,
		Text:      "plan check",
		Scope:     workspace.Scope{CWD: t.TempDir()},
		Prompt:    PromptConfig{ReadOnly: true},
	}, TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) {
			planResults[call.ID] = res
		},
	}); err != nil {
		t.Fatalf("SendTurn plan: %v", err)
	}
	if planResults["p-read"].IsError || !strings.Contains(planResults["p-read"].Result, `"read"`) {
		t.Fatalf("expected input-aware readonly call allowed in plan mode, got: %+v", planResults["p-read"])
	}
	if !planResults["p-write"].IsError || planResults["p-write"].Status != "denied" {
		t.Fatalf("expected input-aware write call denied in plan mode, got: %+v", planResults["p-write"])
	}
}
