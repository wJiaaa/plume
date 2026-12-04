package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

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
func (t *strictEchoTool) Execute(ctx context.Context, tc *ToolContext, input json.RawMessage) ToolOutput {
	t.called++
	if _, err := tc.Approve(ctx, ApprovalRequest{ToolName: "strict_echo", Title: "echo"}); err == nil {
		t.approved++
	}
	return ToolOutput{Content: "echo:" + string(input)}
}

func TestSendTurnGuardSelfHealingAndValidation(t *testing.T) {
	store := openGuardTestStore(t)
	reg := NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := NewWithRegistry(store, reg)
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
	res, err := ag.SendTurn(ctx, model, TurnRequest{
		SessionID: s.ID,
		Text:      "test self heal",
		Approver: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			approvals++
			return DecisionAllowOnce, nil
		},
	}, TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}
	if res.Stop.Reason != session.StopReasonDone || tool.called != 1 || approvals != 1 {
		t.Fatalf("期望续写并强转参数执行成功，got stop=%+v called=%d approvals=%d", res.Stop, tool.called, approvals)
	}

	// 2. 参数类型/必填校验失败时不弹审批、不执行工具。
	s2, _ := store.Create(ctx)
	tool2 := &strictEchoTool{}
	reg2 := NewRegistry()
	reg2.RegisterTool(tool2)
	ag2 := NewWithRegistry(store, reg2)
	m2 := &scriptedRichModel{steps: []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "b1", Name: "strict_echo", Input: json.RawMessage(`{"path":"a.go"}`)}}, StopReason: llm.StopToolUse},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "fixed"}}, StopReason: llm.StopDone},
	}}
	badApprovals := 0
	_, err = ag2.SendTurn(ctx, m2, TurnRequest{
		SessionID: s2.ID,
		Text:      "missing arg",
		Approver: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
			badApprovals++
			return DecisionAllowOnce, nil
		},
	}, TurnCallbacks{})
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
	res3, err := ag2.SendTurn(ctx, m3, TurnRequest{SessionID: s3.ID, Text: "batch lost"}, TurnCallbacks{})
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

func TestCleanGeneratedTitleAndThreshold(t *testing.T) {
	if ShouldGenerateTitle("   hello    world   ") {
		t.Fatal("压缩空白后 <=12 字符不应触发自动起标题")
	}
	if !ShouldGenerateTitle("请帮我重构整个认证和会话持久化模块") {
		t.Fatal("超过 12 字符应触发自动起标题")
	}
	got := cleanGeneratedTitle("<think>内部思考</think>\n```\n标题：「重构登录模块与会话存储架构方案设计分析总结报告」\n```")
	if strings.Contains(got, "think") || strings.Contains(got, "标题") || strings.Contains(got, "```") {
		t.Fatalf("未清洗干净：<think>/围栏/前缀残留：%q", got)
	}
	if len([]rune(got)) > 30 || len([]rune(got)) < 2 {
		t.Fatalf("标题长度应在 2..30 rune 之间，got=%q (%d)", got, len([]rune(got)))
	}
}

func TestContinuePreservesRepetitionCountAndTriggersStalled(t *testing.T) {
	store := openGuardTestStore(t)
	reg := NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := NewWithRegistry(store, reg)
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
	res1, err := ag.SendTurn(ctx, &scriptedRichModel{steps: firstHalf}, TurnRequest{
		SessionID: s.ID,
		Text:      "loop",
		Approver:  func(context.Context, ApprovalRequest) (ApprovalDecision, error) { return DecisionAllowOnce, nil },
	}, TurnCallbacks{})
	if err != nil || res1.Stop.Reason != session.StopReasonDone {
		t.Fatalf("前半段应正常结束，got=%+v err=%v", res1.Stop, err)
	}

	// Continue: true 续跑 4 次（累计 10 次）应触发 stalled！
	var secondHalf []llm.Message
	for i := 0; i < 4; i++ {
		secondHalf = append(secondHalf, sameCall("b"))
	}
	res2, err := ag.SendTurn(ctx, &scriptedRichModel{steps: secondHalf}, TurnRequest{
		SessionID: s.ID,
		Continue:  true,
		Approver:  func(context.Context, ApprovalRequest) (ApprovalDecision, error) { return DecisionAllowOnce, nil },
	}, TurnCallbacks{})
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
	reg := NewRegistry()
	tool := &strictEchoTool{}
	reg.RegisterTool(tool)
	ag := NewWithRegistry(store, reg)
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
	res, err := ag.SendTurn(ctx, model, TurnRequest{
		SessionID: s1.ID,
		Text:      "verify rejected batches",
	}, TurnCallbacks{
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
	res2, err := ag.SendTurn(ctx, ovModel, TurnRequest{
		SessionID:    s2.ID,
		Continue:     true,
		WindowTokens: 32_000,
	}, TurnCallbacks{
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
