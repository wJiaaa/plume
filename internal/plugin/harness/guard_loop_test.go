package harness

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func openGuardTestStore(t *testing.T) *session.Store {
	t.Helper()
	st, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

type scriptedRichModel struct {
	steps     []llm.Message
	seenHist  [][]llm.Message
	callIndex int
}

func (m *scriptedRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *scriptedRichModel) StreamWithOptions(_ context.Context, history []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	cp := append([]llm.Message(nil), history...)
	m.seenHist = append(m.seenHist, cp)
	if m.callIndex >= len(m.steps) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone}, nil
	}
	out := m.steps[m.callIndex]
	m.callIndex++
	if cb.OnText != nil && out.Text() != "" {
		cb.OnText(out.Text())
	}
	return out, nil
}

type strictEchoTool struct {
	called   int
	approved int
}

func (t *strictEchoTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "strict_echo",
		Description: "echo",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"path", "count"},
			"properties": map[string]any{
				"path":  map[string]any{"type": "string"},
				"count": map[string]any{"type": "integer"},
			},
		},
	}
}
func (t *strictEchoTool) ReadOnly() bool { return false }
func (t *strictEchoTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	t.called++
	if _, err := tc.Approve(ctx, agent.ApprovalRequest{ToolName: "strict_echo", Title: "echo"}); err == nil {
		t.approved++
	}
	return agent.ToolOutput{Content: "echo:" + string(input)}
}

func TestSendTurnGuardSelfHealingAndValidation(t *testing.T) {
	store := openGuardTestStore(t)
	reg := agent.NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := agent.NewKernel(store, reg)
	ctx := context.Background()
	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. max_tokens 续写 -> 成功完成；字符串化整数参数自动强转。
	model := &scriptedRichModel{steps: []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "part1"}}, StopReason: llm.StopLength},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "c1", Name: "strict_echo", Input: json.RawMessage(`{"path":"a.go","count":"7"}`)}}, StopReason: llm.StopToolUse},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "all done"}}, StopReason: llm.StopDone},
	}}
	approvals := 0
	res, err := NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: s.ID,
		Text:      "test self heal",
		// 只有「请求批准」出审批卡，这里要数到那一次审批。
		Permission: agent.PermissionAsk,
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			approvals++
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}
	if res.Stop.Reason != session.StopReasonDone || tool.called != 1 || approvals != 1 {
		t.Fatalf("期望续写并强转参数执行成功，got stop=%+v called=%d approvals=%d", res.Stop, tool.called, approvals)
	}

	// 2. 参数类型/必填校验失败时不弹审批、不执行工具。
	s2, _ := store.Create(ctx)
	tool2 := &strictEchoTool{}
	reg2 := agent.NewRegistry()
	reg2.RegisterTool(tool2)
	ag2 := agent.NewKernel(store, reg2)
	m2 := &scriptedRichModel{steps: []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "b1", Name: "strict_echo", Input: json.RawMessage(`{"path":"a.go"}`)}}, StopReason: llm.StopToolUse},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "fixed"}}, StopReason: llm.StopDone},
	}}
	badApprovals := 0
	_, err = NewDefaultHarness(ag2).RunTurn(ctx, m2, agent.TurnRequest{
		SessionID: s2.ID,
		Text:      "missing arg",
		// 在会出审批卡的「请求批准」档下确认：参数校验失败时既不执行也不弹卡。
		Permission: agent.PermissionAsk,
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			badApprovals++
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if tool2.called != 0 || badApprovals != 0 {
		t.Fatalf("参数校验失败不得执行或弹审批：called=%d approvals=%d", tool2.called, badApprovals)
	}

	// 3. 批量丢参整批拦回并在第 3 步停轮持久化 TurnStop。
	s3, _ := store.Create(ctx)
	lostStep := llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_use", ID: "x1", Name: "strict_echo", Input: json.RawMessage(`{}`)},
			{Type: "tool_use", ID: "x2", Name: "strict_echo", Input: json.RawMessage(`{}`)},
		},
		StopReason: llm.StopToolUse,
	}
	m3 := &scriptedRichModel{steps: []llm.Message{lostStep, lostStep, lostStep}}
	res3, err := NewDefaultHarness(ag2).RunTurn(ctx, m3, agent.TurnRequest{SessionID: s3.ID, Text: "batch lost"}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if res3.Stop.Reason != session.StopReasonError || res3.Stop.Error == "" {
		t.Fatalf("连续 3 步批量丢参应停轮落盘 StopReasonError，got=%+v", res3.Stop)
	}
	persisted, err := store.TurnStop(ctx, s3.ID)
	if err != nil || persisted == nil || persisted.Reason != session.StopReasonError {
		t.Fatalf("TurnStop 未持久化到 sessions.context：got=%+v err=%v", persisted, err)
	}
}

func TestContinuePreservesRepetitionCountAndTriggersStalled(t *testing.T) {
	store := openGuardTestStore(t)
	reg := agent.NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := agent.NewKernel(store, reg)
	ctx := context.Background()
	s, _ := store.Create(ctx)

	sameCall := func(id string) llm.Message {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "tool_use", ID: id, Name: "strict_echo", Input: json.RawMessage(`{"path":"same.go","count":1}`)}},
			StopReason: llm.StopToolUse,
		}
	}
	var firstHalf []llm.Message
	for i := 0; i < 6; i++ {
		firstHalf = append(firstHalf, sameCall("a"))
	}
	firstHalf = append(firstHalf, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "paused"}}, StopReason: llm.StopDone})
	res1, err := NewDefaultHarness(ag).RunTurn(ctx, &scriptedRichModel{steps: firstHalf}, agent.TurnRequest{
		SessionID: s.ID,
		Text:      "loop",
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil || res1.Stop.Reason != session.StopReasonDone {
		t.Fatalf("前半段应正常结束，got=%+v err=%v", res1.Stop, err)
	}

	// Continue: true 续跑 4 次（累计 10 次）应触发 stalled！
	var secondHalf []llm.Message
	for i := 0; i < 4; i++ {
		secondHalf = append(secondHalf, sameCall("b"))
	}
	res2, err := NewDefaultHarness(ag).RunTurn(ctx, &scriptedRichModel{steps: secondHalf}, agent.TurnRequest{
		SessionID: s.ID,
		Continue:  true,
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Stop.Reason != session.StopReasonStalled {
		t.Fatalf("Continue 续跑不应清零重复计数，累计 10 次应触发 stalled，got=%+v", res2.Stop)
	}
}

type overflowThenReplyModel struct {
	calls    int
	seenHist [][]llm.Message
}

func (m *overflowThenReplyModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *overflowThenReplyModel) StreamWithOptions(_ context.Context, history []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.calls++
	cp := append([]llm.Message(nil), history...)
	m.seenHist = append(m.seenHist, cp)
	if m.calls == 1 {
		if cb.OnText != nil {
			cb.OnText("partial before overflow")
		}
		return llm.Message{}, errors.New("prompt is too long: maximum context length exceeded")
	}
	if cb.OnText != nil {
		cb.OnText("recovered answer")
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "recovered answer"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestStopLengthToolUseRejectCallbacksAndOverflowInPlaceRetry(t *testing.T) {
	store := openGuardTestStore(t)
	reg := agent.NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := agent.NewKernel(store, reg)
	ctx := context.Background()

	// 1. StopLength 同时带合法 tool_use + IsArgumentsLost 批量缺参：均不得执行工具、只记账一次、必须逐条回调 OnToolDone。
	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	model := &scriptedRichModel{steps: []llm.Message{
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "len-1", Name: "strict_echo", Input: json.RawMessage(`{"path":"a.go","count":1}`)},
			},
			StopReason: llm.StopLength,
			Usage:      &llm.Usage{Input: 100, Output: 20, Total: 120},
		},
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "lost-1", Name: "strict_echo", Input: json.RawMessage(`{}`)},
				{Type: "tool_use", ID: "lost-2", Name: "strict_echo", Input: json.RawMessage(`{}`)},
			},
			StopReason: llm.StopToolUse,
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "recovered cleanly"}},
			StopReason: llm.StopDone,
		},
	}}
	var doneIDs []string
	res, err := NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: s1.ID,
		Text:      "verify rejected batches",
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, tr llm.Content) {
			if tr.IsError {
				doneIDs = append(doneIDs, call.ID)
			}
		},
	})
	if err != nil || res.Stop.Reason != session.StopReasonDone {
		t.Fatalf("应拒批后自愈成功，got stop=%+v err=%v", res.Stop, err)
	}
	if tool.called != 0 {
		t.Fatalf("截断与缺参批次均绝不能真正执行工具，called=%d", tool.called)
	}
	if len(doneIDs) != 3 || doneIDs[0] != "len-1" || doneIDs[1] != "lost-1" || doneIDs[2] != "lost-2" {
		t.Fatalf("被拦截的 3 个 tool_use 必须全部回调 OnToolDone(IsError)，got=%v", doneIDs)
	}

	// 2. 首步上下文超长 L1 收起老工具输出后原位重试：保留 Continue 提示、回调 OnReset、不发多余 OnStepStart。
	s2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Append(ctx, s2.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "start"}}})
	_ = store.Append(ctx, s2.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "big-tu", Name: "strict_echo", Input: json.RawMessage(`{"path":"x","count":1}`)}}})
	_ = store.Append(ctx, s2.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "big-tu", Name: "strict_echo", Result: strings.Repeat("HUGE_OUTPUT_", 500)}}})
	_ = store.Append(ctx, s2.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "paused mid-way"}}, StopReason: llm.StopAborted})

	ovModel := &overflowThenReplyModel{}
	stepStarts, resets := 0, 0
	res2, err := NewDefaultHarness(ag).RunTurn(ctx, ovModel, agent.TurnRequest{
		SessionID:    s2.ID,
		Continue:     true,
		WindowTokens: 32_000,
	}, agent.TurnCallbacks{
		OnStepStart: func(int, int) { stepStarts++ },
		OnReset:     func() { resets++ },
	})
	if err != nil || res2.Stop.Reason != session.StopReasonDone {
		t.Fatalf("超长 L1 原位重试应成功，got stop=%+v err=%v", res2.Stop, err)
	}
	if resets != 1 || stepStarts != 0 || res2.Steps != 1 {
		t.Fatalf("首步原位重试应触发 1 次 OnReset、0 次 OnStepStart 且 Steps==1：resets=%d stepStarts=%d steps=%d", resets, stepStarts, res2.Steps)
	}
	if len(ovModel.seenHist) < 2 {
		t.Fatalf("应发起 2 次模型请求，got=%d", len(ovModel.seenHist))
	}
	// 第二次原位重试必须仍保留 Continue 的合成续写提示。
	lastRetryMsg := ovModel.seenHist[1][len(ovModel.seenHist[1])-1]
	if !lastRetryMsg.Synthetic || !strings.Contains(lastRetryMsg.Text(), "继续回答") {
		t.Fatalf("原位重试不得丢失 Continue 合成提示，got=%+v", lastRetryMsg)
	}
}

// overflowStageModel 按脚本在指定调用下标返回上下文超长错误，其余返回正常回复或工具调用。
type overflowStageModel struct {
	callIdx   int
	failCalls map[int]bool
	steps     []llm.Message
	stepIdx   int
}

func (m *overflowStageModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *overflowStageModel) StreamWithOptions(_ context.Context, _ []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	idx := m.callIdx
	m.callIdx++
	if m.failCalls[idx] {
		return llm.Message{}, errors.New("prompt is too long: maximum context length exceeded")
	}
	if m.stepIdx >= len(m.steps) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "compacted summary"}}, StopReason: llm.StopDone}, nil
	}
	out := m.steps[m.stepIdx]
	m.stepIdx++
	if cb.OnText != nil && out.Text() != "" {
		cb.OnText(out.Text())
	}
	return out, nil
}

func TestContextOverflowL2DirectRecoveryAndStageReset(t *testing.T) {
	store := openGuardTestStore(t)
	reg := agent.NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := agent.NewKernel(store, reg)
	ctx := context.Background()

	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 写入多轮纯文本历史（总估算 ~12k tokens，远低于 WindowTokens=200_000 的 90% 阈值，确保绝不抢先触发自动压缩，
	// 而是由主请求遇超长错误真正命中 tryRecoverContextOverflow L2 应急压缩，且两次压缩均推进！）
	for i := 0; i < 10; i++ {
		_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史用户背景 ", 260)}}})
		_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史助手答复 ", 260)}}})
	}

	// 严格按序验证 6 次模型调用：
	// 0: Step 0 主请求遇超长 -> 1: L2 紧急压缩摘要 1 -> 2: Step 0 原位重试返回 tool_use（成功后 overflowStage 归零）
	// -> 3: Step 1 主请求再遇超长 -> 4: L2 紧急压缩摘要 2 -> 5: Step 1 原位重试返回完成文本。
	model := &overflowStageModel{
		failCalls: map[int]bool{0: true, 3: true},
		steps: []llm.Message{
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "L2 摘要 1"}}, StopReason: llm.StopDone},
			{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "tool_use", ID: "ov-tu-1", Name: "strict_echo", Input: json.RawMessage(`{"path":"a.go","count":1}`)}},
				StopReason: llm.StopToolUse,
			},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "L2 摘要 2"}}, StopReason: llm.StopDone},
			{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "二次超长后恢复完成"}}, StopReason: llm.StopDone},
		},
	}
	var compEvents []session.CompactionRun
	var estCount int
	res, err := NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID:    s.ID,
		Text:         strings.Repeat("新一轮超长上下文请求 ", 220),
		WindowTokens: 200_000,
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{
		OnCompaction:      func(r session.CompactionRun) { compEvents = append(compEvents, r) },
		OnContextEstimate: func(session.ContextEstimate) { estCount++ },
	})
	if err != nil || res.Stop.Reason != session.StopReasonDone || res.Reply.Text() != "二次超长后恢复完成" {
		t.Fatalf("无 L1 候选直接走 L2 且步成功后 stage 归零应真正走到最终回复，got stop=%+v reply=%q err=%v", res.Stop, res.Reply.Text(), err)
	}
	if tool.called != 1 || model.callIdx != 6 || len(compEvents) != 2 || estCount < 2 {
		t.Fatalf("必须真正命中两次 L2 应急恢复与一次工具执行：tool.called=%d calls=%d compEvents=%d estCount=%d", tool.called, model.callIdx, len(compEvents), estCount)
	}
}

func TestThinkingOnlyEmptyReplyAndMalformedRepeatGuard(t *testing.T) {
	store := openGuardTestStore(t)
	reg := agent.NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := agent.NewKernel(store, reg)
	ctx := context.Background()

	// 1. 纯 thinking 块（无正文且无工具调用）必须被 hasDeliverableContent 判空并触发空回复自愈。
	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	thinkModel := &scriptedRichModel{steps: []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "thinking", Thinking: "仅内部思考未输出任何正文"}}, StopReason: llm.StopDone},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "自愈后的正式回答"}}, StopReason: llm.StopDone},
	}}
	res1, err := NewDefaultHarness(ag).RunTurn(ctx, thinkModel, agent.TurnRequest{SessionID: s1.ID, Text: "请回答"}, agent.TurnCallbacks{})
	if err != nil || res1.Stop.Reason != session.StopReasonDone || res1.Reply.Text() != "自愈后的正式回答" {
		t.Fatalf("纯 thinking 空回复应自愈，got stop=%+v reply=%q err=%v", res1.Stop, res1.Reply.Text(), err)
	}
	if thinkModel.callIndex != 2 {
		t.Fatalf("纯 thinking 应触发一次自愈重试（共 2 次模型调用），got=%d", thinkModel.callIndex)
	}

	// 2. 单次缺参工具调用（SkipRepetition=true）不计入重复检测；而合法重复调用达到第 3 次（RepeatNudgeAt）被替换时输出含 (attempt #3)。
	s2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	repModel := &scriptedRichModel{steps: []llm.Message{
		// 缺 count 必填参数两次，均跳过执行且不计入重复死循环。
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "bad-1", Name: "strict_echo", Input: json.RawMessage(`{"path":"a.go"}`)}}, StopReason: llm.StopToolUse},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "bad-2", Name: "strict_echo", Input: json.RawMessage(`{"path":"a.go"}`)}}, StopReason: llm.StopToolUse},
		// 紧接着三次合法相同调用：第 3 次结果应触发重复提醒并在下步历史中被替换为含 "(attempt #3)" 的提示。
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "ok-1", Name: "strict_echo", Input: json.RawMessage(`{"path":"b.go","count":3}`)}}, StopReason: llm.StopToolUse},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "ok-2", Name: "strict_echo", Input: json.RawMessage(`{"path":"b.go","count":3}`)}}, StopReason: llm.StopToolUse},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "ok-3", Name: "strict_echo", Input: json.RawMessage(`{"path":"b.go","count":3}`)}}, StopReason: llm.StopToolUse},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已停止重复"}}, StopReason: llm.StopDone},
	}}
	res2, err := NewDefaultHarness(ag).RunTurn(ctx, repModel, agent.TurnRequest{
		SessionID: s2.ID,
		Text:      "测试重复检测",
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{})
	if err != nil || res2.Stop.Reason != session.StopReasonDone {
		t.Fatalf("缺参跳过与重复替换场景应顺利完成，got stop=%+v err=%v", res2.Stop, err)
	}
	// 检查发往第 6 步模型的历史里，第 3 次合法调用的 tool_result 已被替换为包含 attempt #3。
	lastHist := repModel.seenHist[len(repModel.seenHist)-1]
	foundAttempt := false
	for _, msg := range lastHist {
		for _, c := range msg.Content {
			if c.Type == "tool_result" && c.ToolUseID == "ok-3" && strings.Contains(c.Result, "attempt #3") {
				foundAttempt = true
			}
		}
	}
	if !foundAttempt {
		t.Fatalf("第 3 次重复工具结果应包含 (attempt #3) 替换提示，hist=%+v", lastHist)
	}
}

func TestAutoCompactionDoesNotDoubleTriggerOnNextStep(t *testing.T) {
	store := openGuardTestStore(t)
	reg := agent.NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := agent.NewKernel(store, reg)
	ctx := context.Background()

	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 写入高实测 Usage（29_000 / 32_000 > 90%）+ 多轮文本，触发第 0 步自动压缩；
	// 压缩后紧接工具循环第 1 步，绝不能被旧实测 Usage 再次误触发二次自动压缩。
	for i := 0; i < 4; i++ {
		_ = store.Append(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("长背景 ", 260)}}})
		_ = store.Append(ctx, s.ID, llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: strings.Repeat("长答复 ", 260)}},
			Usage:      &llm.Usage{Input: 29_500, Output: 500, Total: 30_000},
			StopReason: llm.StopDone,
		})
	}
	model := &scriptedRichModel{steps: []llm.Message{
		// 第 1 次被 CompactSession 调用于生成摘要
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "自动压缩摘要"}}, StopReason: llm.StopDone},
		// 第 2 次主步故意不返回 Usage（nil），确保保留尾部里的旧 30_000 实测 Usage 由 ComputeContextUsageAfter 屏蔽而非被新低额 Usage 掩盖！
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "tool_use", ID: "ac-1", Name: "strict_echo", Input: json.RawMessage(`{"path":"x.go","count":1}`)}},
			Usage:      nil,
			StopReason: llm.StopToolUse,
		},
		// 第 3 次主步直接结束
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "完成"}}, StopReason: llm.StopDone},
	}}
	doneCompacts := 0
	res, err := NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID:    s.ID,
		Text:         "继续执行",
		WindowTokens: 32_000,
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
		},
	}, agent.TurnCallbacks{
		OnCompaction: func(r session.CompactionRun) {
			if r.Status == "done" {
				doneCompacts++
			}
		},
	})
	if err != nil || res.Stop.Reason != session.StopReasonDone {
		t.Fatalf("自动压缩后继续工具循环应成功，got stop=%+v err=%v", res.Stop, err)
	}
	if doneCompacts != 1 {
		t.Fatalf("压缩后紧接下一步不得误触发二次自动压缩，期望 doneCompacts=1 got=%d", doneCompacts)
	}
}
