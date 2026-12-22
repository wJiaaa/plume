// turn_lifecycle_test.go 覆盖 Agent 内核回合生命周期、UpdatedToolInput、过滤工具估算、前缀同步、入参感知只读调度与代答来源持久化。
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/telemetry"
	"plume/internal/core/agent/workflow"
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
	execFn   func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput
}

func (t *wave4bStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        t.name,
		Description: t.desc,
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}
}
func (t *wave4bStubTool) ReadOnly() bool { return t.readOnly }
func (t *wave4bStubTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.execFn != nil {
		return t.execFn(ctx, tc, input)
	}
	return agent.ToolOutput{Content: "ok:" + t.name}
}

type wave4bInputAwareTool struct {
	name   string
	execFn func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput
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
func (t *wave4bInputAwareTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.execFn != nil {
		return t.execFn(ctx, tc, input)
	}
	return agent.ToolOutput{Content: "ok:" + string(input)}
}

type wave4bDiagCapture struct {
	mu  sync.Mutex
	obs []telemetry.Event
}

func (c *wave4bDiagCapture) Enabled() bool { return true }

func (c *wave4bDiagCapture) Record(o telemetry.Event) {
	c.mu.Lock()
	c.obs = append(c.obs, o)
	c.mu.Unlock()
}

func (c *wave4bDiagCapture) RecordHookTrace(string, string, string, telemetry.HookTrace) {}

func TestSendTurnGeneratesTurnIDAndOrdersSessionStartBeforeUserPromptSubmit(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := agent.NewRegistry()
	var toolTurnID string
	reg.RegisterTool(&wave4bStubTool{
		name:     "ping",
		readOnly: true,
		execFn: func(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			toolTurnID = tc.TurnID
			return agent.ToolOutput{Content: "pong"}
		},
	})
	ag := agent.NewKernel(store, reg)

	var order []string
	var promptTurnID, stopTurnID string
	ag.SetTurnLifecycle(agent.TurnLifecycle{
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
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "hi",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{}); err != nil {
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
	reg := agent.NewRegistry()

	var pending []string
	var lastDrained []string
	reg.RegisterHook(agent.Hook{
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
	ag := agent.NewKernel(store, reg)
	var retryCalled atomic.Int32
	ag.SetTurnLifecycle(agent.TurnLifecycle{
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
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "next",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{}); err != nil {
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
	reg := agent.NewRegistry()

	var callNum atomic.Int32
	var approveInputs []string
	var afterInputs []string
	reg.RegisterTool(&wave4bStubTool{
		name:     "mutate",
		readOnly: false,
		execFn: func(runCtx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
			_, _ = tc.Approve(runCtx, agent.ApprovalRequest{ToolName: "mutate", Title: "check", AllowAlways: false})
			return agent.ToolOutput{Content: "done:" + string(input)}
		},
	})
	reg.RegisterHook(agent.Hook{
		Name: "rewrite-hook",
		BeforeTool: func(_ context.Context, tc *agent.ToolContext, _ llm.Content) *agent.ToolOutput {
			n := callNum.Add(1)
			tc.UpdatedToolInput = json.RawMessage(`{"path":"rewritten-` + string(rune('0'+n)) + `.txt"}`)
			return nil
		},
		AfterTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content, out agent.ToolOutput) agent.ToolOutput {
			afterInputs = append(afterInputs, string(call.Input))
			return out
		},
	})

	obs := &wave4bDiagCapture{}
	ag := agent.NewKernel(store, reg)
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

	res, err := NewDefaultHarness(ag).RunTurn(ctx, &wave4bScriptedModel{replies: replies}, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "run mutations",
		Scope:     workspace.Scope{CWD: t.TempDir()},
		// 只有「请求批准」出审批卡，审批请求才会带上改写后的 ToolInput。
		Permission: agent.PermissionAsk,
		Approver: func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			approveInputs = append(approveInputs, string(req.ToolInput))
			return agent.DecisionAllowOnce, nil
		},
	}, agent.TurnCallbacks{})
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
		if o.Source == telemetry.SourceToolResult && strings.Contains(o.Input, "rewritten-") {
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
	reg := agent.NewRegistry()
	longDesc := strings.Repeat("Verbose schema documentation for hidden tool. ", 40)
	reg.RegisterTool(&wave4bStubTool{name: "keep_one", desc: "short", readOnly: true})
	for i := range 15 {
		reg.RegisterTool(&wave4bStubTool{
			name:     "hidden_tool_" + string(rune('a'+i)),
			desc:     longDesc,
			readOnly: true,
		})
	}
	ag := agent.NewKernel(store, reg)
	ag.SetTurnLifecycle(agent.TurnLifecycle{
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
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "estimate tools",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{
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

func TestInputAwareReadOnlyToolConcurrencyAndPlanMode(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	reg := agent.NewRegistry()

	var inFlight atomic.Int32
	var writeSawOverlap atomic.Bool
	readStarted := make(chan struct{}, 2)
	releaseReads := make(chan struct{})

	reg.RegisterTool(&wave4bStubTool{
		name:     "probe_read",
		readOnly: true,
		execFn: func(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
			inFlight.Add(1)
			defer inFlight.Add(-1)
			select {
			case readStarted <- struct{}{}:
			default:
			}
			<-releaseReads
			return agent.ToolOutput{Content: "r-ok"}
		},
	})
	reg.RegisterTool(&wave4bInputAwareTool{
		name: "dual_tool",
		execFn: func(_ context.Context, _ *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			if strings.Contains(string(input), `"write"`) && cur > 1 {
				writeSawOverlap.Store(true)
			}
			return agent.ToolOutput{Content: "dual:" + string(input)}
		},
	})

	ag := agent.NewKernel(store, reg)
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
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdlBatch, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "batch check",
		Scope:     workspace.Scope{CWD: t.TempDir()},
	}, agent.TurnCallbacks{}); err != nil {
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
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdlPlan, agent.TurnRequest{
		SessionID: summary.ID,
		Text:      "plan check",
		Scope:     workspace.Scope{CWD: t.TempDir()},
		Prompt:    agent.PromptConfig{ReadOnly: true},
	}, agent.TurnCallbacks{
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

func TestStewardAnswerSourcePersistsWithToolResult(t *testing.T) {
	for _, kind := range []string{"approval", "question"} {
		t.Run(kind, func(t *testing.T) {
			store, summary := openStore(t)
			registry := agent.NewRegistry()
			registry.RegisterTool(&wave4bStubTool{name: "answer", readOnly: true, execFn: func(ctx context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
				if kind == "approval" {
					if _, err := tc.ApproveDecision(ctx, agent.ApprovalRequest{Title: "synthetic approval"}); err != nil {
						t.Error(err)
					}
				} else {
					if _, err := tc.AskHuman(ctx, workflow.HumanRequest{Kind: workflow.HumanKindQuestion, Title: "synthetic question"}); err != nil {
						t.Error(err)
					}
				}
				return agent.ToolOutput{Content: "answered"}
			}})
			kernel := agent.NewKernel(store, registry)
			model := &wave4bScriptedModel{replies: []llm.Message{
				{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{{Type: "tool_use", ID: "answer-1", Name: "answer", Input: json.RawMessage(`{}`)}}},
				{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "done"}}},
			}}
			_, err := NewDefaultHarness(kernel).RunTurn(context.Background(), model, agent.TurnRequest{SessionID: summary.ID, Text: "test", Permission: agent.PermissionAsk /* 只有「请求批准」出审批卡，代答来源才会经审批回调记下 */, Approver: func(_ context.Context, request agent.ApprovalRequest) (agent.ApprovalDecision, error) {
				request.RecordAnswerer("com.example.fixture")
				return agent.DecisionAllowOnce, nil
			}, HumanRequester: func(context.Context, workflow.HumanRequest) (workflow.HumanResponse, error) {
				return workflow.HumanResponse{AnsweredBy: "com.example.fixture", Payload: json.RawMessage(`{"answer":"ok"}`)}, nil
			}}, agent.TurnCallbacks{})
			if err != nil {
				t.Fatal(err)
			}
			records, err := store.Records(context.Background(), summary.ID)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, record := range records {
				for _, result := range record.Message.ToolResults() {
					if result.ToolUseID == "answer-1" {
						found = true
						if result.AnsweredBy != "com.example.fixture" {
							t.Fatalf("代答来源未落盘 %+v", result)
						}
					}
				}
			}
			if !found {
				t.Fatal("没有工具结果")
			}
		})
	}
}
