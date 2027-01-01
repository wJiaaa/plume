// workflow_loop_test.go 端到端验证 Agent 循环中的 P4-06/P4-07 规则：只读计划模式拒写、待办追问与静默收尾、ask_user 未答态、submit_plan 落盘/解锁/交接失败终结及压缩保留。
package harness_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/tools"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

type scriptedRichModel struct {
	mu      sync.Mutex
	steps   []llm.Message
	idx     int
	seenSys []string
	seenReq [][]llm.Message
}

func (m *scriptedRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *scriptedRichModel) StreamWithOptions(_ context.Context, history []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seenSys = append(m.seenSys, llm.JoinSystemSegments(opts.System))
	cp := append([]llm.Message(nil), history...)
	m.seenReq = append(m.seenReq, cp)
	if m.idx >= len(m.steps) {
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}, StopReason: llm.StopDone}, nil
	}
	out := m.steps[m.idx]
	m.idx++
	return out, nil
}

func newWorkflowTestAgent(t *testing.T) (*agent.Kernel, *session.Store, string, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	cwd := filepath.Join(dir, "repo")
	scratchDir := filepath.Join(dir, "scratch")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		t.Fatalf("mkdir scratch: %v", err)
	}
	store, err := session.Open(ctx, filepath.Join(dir, "s.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	return agent.NewKernel(store, reg), store, cwd, scratchDir
}

func TestWorkflowPlanModeBlocksWriteAndUnlocksAfterApproval(t *testing.T) {
	ctx := context.Background()
	ag, store, cwd, scratchDir := newWorkflowTestAgent(t)
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	target := filepath.Join(cwd, "out.txt")
	var planFileSaved string
	approvedCalled := false

	mdl := &scriptedRichModel{
		steps: []llm.Message{
			// 第 1 步：计划模式下尝试直接写文件 -> 必须被本体硬拒。
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "c1",
					Name:  "write",
					Input: json.RawMessage(`{"path":"out.txt","content":"should fail"}`),
				}},
			},
			// 第 2 步：提交结构化计划 -> 用户带 notes 批准并关闭计划模式。
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "c2",
					Name:  "submit_plan",
					Input: json.RawMessage(`{"title":"写入计划","goal":"创建 out.txt","steps":[{"id":"step-1","title":"创建 out.txt"}]}`),
				}},
			},
			// 第 3 步：计划模式关闭后重试写文件 -> 应该成功落盘！
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "c3",
					Name:  "write",
					Input: json.RawMessage(`{"path":"out.txt","content":"ok after approval"}`),
				}},
			},
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "已完成写入。"}},
			},
		},
	}

	res, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "请规划并写入 out.txt",
		Scope:      workspace.Scope{CWD: cwd, ScratchDirs: []string{scratchDir}},
		Permission: agent.PermissionAuto,
		Prompt:     agent.PromptConfig{ReadOnly: true, ScratchDir: scratchDir},
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			if req.Kind != workflow.HumanKindPlan {
				t.Fatalf("unexpected kind: %s", req.Kind)
			}
			var pl map[string]string
			_ = json.Unmarshal(req.Payload, &pl)
			planFileSaved = pl["file"]
			raw, _ := json.Marshal(workflow.PlanReply{Action: workflow.PlanDecisionApprove, Note: "保持简洁"})
			return workflow.HumanResponse{Payload: raw}, nil
		},
		OnPlanApproved: func(_ bool) { approvedCalled = true },
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn err: %v", err)
	}
	if res.Stop.Reason != session.StopReasonDone {
		t.Fatalf("expected StopReasonDone, got %+v", res.Stop)
	}
	if !approvedCalled {
		t.Fatalf("expected OnPlanApproved callback to fire")
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "ok after approval" {
		t.Fatalf("expected file written after approval, got=%q err=%v", string(got), err)
	}
	if planFileSaved == "" {
		t.Fatalf("expected saved plan file path")
	}
	planRaw, err := os.ReadFile(planFileSaved)
	if err != nil || !strings.Contains(string(planRaw), "保持简洁") {
		t.Fatalf("expected rewritten plan file with approval notes, got=%q err=%v", string(planRaw), err)
	}
}

func TestWorkflowPlanHandoffFailureTerminatesWithoutContinuing(t *testing.T) {
	ctx := context.Background()
	ag, store, cwd, scratchDir := newWorkflowTestAgent(t)
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	mdl := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "c1",
					Name:  "submit_plan",
					Input: json.RawMessage(`{"title":"交接计划","goal":"在新会话执行","steps":[{"id":"step-1","title":"在新会话执行"}]}`),
				}},
			},
			// 若错误地在原会话续跑就会执行到这一步并落盘，必须绝对不能触发！
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "SHOULD_NOT_CONTINUE"}},
			},
		},
	}

	res, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "规划并转交新会话",
		Scope:      workspace.Scope{CWD: cwd, ScratchDirs: []string{scratchDir}},
		Permission: agent.PermissionAuto,
		Prompt:     agent.PromptConfig{ReadOnly: true, ScratchDir: scratchDir},
		HumanRequester: func(_ context.Context, _ workflow.HumanRequest) (workflow.HumanResponse, error) {
			raw, _ := json.Marshal(workflow.PlanReply{Action: workflow.PlanDecisionApprove, Handoff: true})
			return workflow.HumanResponse{Payload: raw}, nil
		},
		LaunchPlanSession: func(_ context.Context, _ workflow.PlanHandoffRequest) (string, error) {
			return "", errors.New("boom handoff failed")
		},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn err: %v", err)
	}
	if res.Steps != 1 {
		t.Fatalf("新会话启动失败必须立即静默终止，绝不能在原会话续跑，steps=%d", res.Steps)
	}
}

func TestWorkflowTodoIncompleteFollowUpAndSilentTerminate(t *testing.T) {
	ctx := context.Background()
	ag, store, cwd, scratchDir := newWorkflowTestAgent(t)
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	mdl := &scriptedRichModel{
		steps: []llm.Message{
			// 第 1 步：写入未完待办（含 in_progress）
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "t1",
					Name:  "todo_write",
					Input: json.RawMessage(`{"todos":[{"id":"1","content":"写代码","status":"in_progress"}]}`),
				}},
			},
			// 第 2 步：模型忘记勾完成直接自然收尾 -> 循环应追问一次
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "代码写完啦。"}},
			},
			// 第 3 步：模型收到追问后仅调用 todo_write 勾完 -> 应立即静默结束，不再走第 4 步
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "t2",
					Name:  "todo_write",
					Input: json.RawMessage(`{"todos":[{"id":"1","content":"写代码","status":"completed"}]}`),
				}},
			},
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "UNEXPECTED_EXTRA_REPLY"}},
			},
		},
	}

	res, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "请帮我完成任务",
		Scope:      workspace.Scope{CWD: cwd, ScratchDirs: []string{scratchDir}},
		Permission: agent.PermissionAuto,
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn err: %v", err)
	}
	if res.Steps != 3 {
		t.Fatalf("追问后仅调用 todo_write 勾选完成应静默终止于第 3 步，实际 steps=%d", res.Steps)
	}
}

func TestCompactionPreservesTodoAndApprovedPlanAndStripsStaleTodo(t *testing.T) {
	now := time.Now()
	todoDet, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{{ID: "1", Content: "保留任务", Status: workflow.TodoInProgress}},
	})
	planDet, _ := json.Marshal(workflow.PlanDetails{
		Title:  "保留计划",
		Plan:   "## Goal\n压缩后仍在",
		File:   "/tmp/plan.md",
		Status: "approved",
	})
	longPad := strings.Repeat("填充上下文内容以触发真实切分边界和压缩摘要生成。", 900)
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "目标：" + longPad}}, Timestamp: now.UnixMilli()},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "p1", Name: "submit_plan", Input: json.RawMessage(`{}`)}}, Timestamp: now.UnixMilli() + 1},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "p1", Name: "submit_plan", Result: "ok", Details: planDet}}, Timestamp: now.UnixMilli() + 2},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "t1", Name: "todo_write", Input: json.RawMessage(`{}`)}}, Timestamp: now.UnixMilli() + 3},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "t1", Name: "todo_write", Result: "ok", Details: todoDet}}, Timestamp: now.UnixMilli() + 4},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: longPad}}, Timestamp: now.UnixMilli() + 5},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "中段讨论：" + longPad}}, Timestamp: now.UnixMilli() + 6},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "中段回复：" + longPad}}, Timestamp: now.UnixMilli() + 7},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "最近一条指令：" + longPad}}, Timestamp: now.UnixMilli() + 8},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "收到最近指令：" + longPad}}, Timestamp: now.UnixMilli() + 9},
	}

	cRes, err := compaction.Compact(context.Background(), compaction.CompactRequest{
		SessionID:    "s1",
		Manual:       true,
		WindowTokens: 8000,
		Messages:     msgs,
		Now:          now,
	})
	if err != nil || !cRes.Compacted {
		t.Fatalf("Compact failed: compacted=%v err=%v", cRes.Compacted, err)
	}
	headText := cRes.Entry.Head[0].Text()
	if !strings.Contains(headText, "<todo-list>") || !strings.Contains(headText, "保留任务") {
		t.Fatalf("压缩头应保留未完待办 <todo-list>，实际=%q", headText)
	}
	if !strings.Contains(headText, "<approved-plan>") || !strings.Contains(headText, "压缩后仍在") {
		t.Fatalf("压缩头应保留最后一份已批计划 <approved-plan>，实际=%q", headText)
	}

	// 当尾部追加了新的 todo_write 更新后，EffectiveMessages 必须剥离压缩头中过期的旧 <todo-list>。
	newDet, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{{ID: "1", Content: "保留任务", Status: workflow.TodoCompleted}},
	})
	msgsWithTailTodo := append(append([]llm.Message(nil), msgs...),
		llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "t2", Name: "todo_write", Result: "ok", Details: newDet}}, Timestamp: now.UnixMilli() + 8},
	)
	eff := compaction.EffectiveMessages(msgsWithTailTodo, cRes.Record)
	if strings.Contains(eff[0].Text(), "<todo-list>") {
		t.Fatalf("尾部产生新 todo_write 后应剥离压缩头中过期的 <todo-list>，实际=%q", eff[0].Text())
	}
}

type fakeMutatorTool struct {
	name   string
	called bool
}

func (f *fakeMutatorTool) ReadOnly() bool { return false }
func (f *fakeMutatorTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: f.name, InputSchema: map[string]any{"type": "object"}}
}
func (f *fakeMutatorTool) Execute(context.Context, *agent.ToolContext, json.RawMessage) agent.ToolOutput {
	f.called = true
	return agent.ToolOutput{Content: "mutated"}
}

func TestPlanModeReadOnlyStrictWhitelistBlocksUnkindedMutator(t *testing.T) {
	ag, store, _, _ := newWorkflowTestAgent(t)
	mut := &fakeMutatorTool{name: "skin_studio_theme"}
	ag.Registry().RegisterTool(mut)
	sess, err := store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	model := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "c1",
					Name:  "skin_studio_theme",
					Input: json.RawMessage(`{}`),
				}},
			},
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "understood"}},
			},
		},
	}
	var gotStatus string
	var gotErr bool
	_, err = harness.NewDefaultHarness(ag).RunTurn(context.Background(), model, agent.TurnRequest{
		SessionID: sess.ID,
		Text:      "try mutate theme",
		Prompt:    agent.PromptConfig{ReadOnly: true},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, res llm.Content) {
			gotStatus = res.Status
			gotErr = res.IsError
		},
	})
	if err != nil {
		t.Fatalf("SendTurn 失败：%v", err)
	}
	if mut.called || !gotErr || gotStatus != "denied" {
		t.Fatalf("计划只读模式必须严格白名单拦截未声明 Kind 的非只读工具：called=%v isErr=%v status=%q", mut.called, gotErr, gotStatus)
	}
}

func TestHarnessConsumesPendingPlanHandoffDeliveryMetadata(t *testing.T) {
	ctx := context.Background()
	ag, store, cwd, _ := newWorkflowTestAgent(t)
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sid := sess.ID

	meta := workflow.NewPlanHandoffDeliveryMeta(workflow.PlanDetails{
		Title:   "Refactor Compiler",
		Plan:    "1. Build compiler\n2. Cut over harness",
		File:    "/tmp/plans/compiler.md",
		Notes:   "Keep zero compat shells",
		Handoff: true,
	})
	if err := store.UpdateContext(ctx, sid, func(cur *session.ContextRecord) {
		cur.PendingPlanHandoff = meta
	}); err != nil {
		t.Fatal(err)
	}

	model := &scriptedRichModel{}
	if _, err := harness.NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sid,
		Text:      "Execute the approved plan",
		Scope:     workspace.Scope{CWD: cwd},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	ctxAfter, err := store.Context(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if ctxAfter.PendingPlanHandoff != nil {
		t.Fatalf("PendingPlanHandoff should be consumed and cleared on first turn, got=%+v", ctxAfter.PendingPlanHandoff)
	}
	recs, err := store.Records(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	gotPlan, ok := workflow.ExtractLastApprovedPlanFromRecords(recs)
	if !ok || gotPlan.Title != "Refactor Compiler" || !strings.Contains(gotPlan.Plan, "Build compiler") {
		t.Fatalf("expected structured PlanHandoffDeliveryMeta stamped onto user record and extracted cleanly, ok=%v got=%+v recs=%+v", ok, gotPlan, recs)
	}
}

func TestAskUserSameTurnCallsCoalesceIntoSingleWizardAndFanOut(t *testing.T) {
	ctx := context.Background()
	ag, store, cwd, scratchDir := newWorkflowTestAgent(t)
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	var hookOrder []string
	ag.Registry().RegisterHook(agent.Hook{
		Name: "ask-order-probe",
		BeforeTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content) *agent.ToolOutput {
			hookOrder = append(hookOrder, "before:"+call.ID)
			return nil
		},
		AfterTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content, out agent.ToolOutput) agent.ToolOutput {
			hookOrder = append(hookOrder, "after:"+call.ID)
			return out
		},
	})

	mdl := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{
					{
						Type:  "tool_use",
						ID:    "ask-1",
						Name:  "ask_user",
						Input: json.RawMessage(`{"questions":[{"question":"选择上限 A/B?","options":[{"label":"64 KiB"},{"label":"512 KiB"}]}]}`),
					},
					{
						Type:  "tool_use",
						ID:    "ask-2",
						Name:  "ask_user",
						Input: json.RawMessage(`{"questions":[{"question":"选择目标端?","options":[{"label":"macOS"},{"label":"Linux"}],"selectionMode":"multi"}]}`),
					},
					{
						Type:  "tool_use",
						ID:    "ask-3",
						Name:  "ask_user",
						Input: json.RawMessage(`{"questions":[{"question":"补充说明?","options":[{"label":"需要"},{"label":"不需要"}],"allowSkip":true}]}`),
					},
				},
			},
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "已收到全部 3 个答案。"}},
			},
		},
	}

	humanCalls := 0
	var gotPayload workflow.AskUserInput
	doneResults := map[string]llm.Content{}

	res, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "请确认三项配置",
		Scope:      workspace.Scope{CWD: cwd, ScratchDirs: []string{scratchDir}},
		Permission: agent.PermissionAuto,
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			humanCalls++
			if req.Kind != workflow.HumanKindQuestion {
				t.Fatalf("unexpected kind: %s", req.Kind)
			}
			if err := json.Unmarshal(req.Payload, &gotPayload); err != nil {
				t.Fatalf("unmarshal coalesced ask_user payload: %v", err)
			}
			rawReply, _ := json.Marshal(workflow.AskUserReply{
				Outcome: workflow.AskOutcomeAnswered,
				Answers: []workflow.AskAnswer{
					{QuestionID: gotPayload.Questions[0].ID, Selected: []int{1}},
					{QuestionID: gotPayload.Questions[1].ID, Selected: []int{0, 1}},
					{QuestionID: gotPayload.Questions[2].ID, Skipped: true},
				},
			})
			return workflow.HumanResponse{Payload: rawReply}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) {
			doneResults[call.ID] = res
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Stop.Reason != session.StopReasonDone {
		t.Fatalf("unexpected stop reason: %+v", res.Stop)
	}
	if humanCalls != 1 {
		t.Fatalf("同轮连续 3 次 ask_user 应合并为 1 次多题 HumanRequest，实际调用次数=%d", humanCalls)
	}
	if len(gotPayload.Questions) != 3 ||
		gotPayload.Questions[0].Question != "选择上限 A/B?" ||
		gotPayload.Questions[1].Question != "选择目标端?" ||
		gotPayload.Questions[2].Question != "补充说明?" {
		t.Fatalf("合并后的题目顺序或内容异常: %+v", gotPayload.Questions)
	}
	if !strings.Contains(doneResults["ask-1"].Result, "512 KiB") ||
		!strings.Contains(doneResults["ask-2"].Result, "macOS, Linux") ||
		!strings.Contains(doneResults["ask-3"].Result, "User skipped") {
		t.Fatalf("各调用未收到对应的逐题答复: %+v", doneResults)
	}
	wantOrder := []string{"before:ask-1", "before:ask-2", "before:ask-3", "after:ask-1", "after:ask-2", "after:ask-3"}
	if strings.Join(hookOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("前置/后置钩子顺序必须严格确定性，got=%v want=%v", hookOrder, wantOrder)
	}
}

func TestCoalescedAskUserChunksStrictlyInOrderDisambiguatesIDsAndPropagatesOutcomes(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cwd := t.TempDir()
	scratchDir := filepath.Join(dataDir, "scratch")
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	sess, err := store.CreateInProject(ctx, "p-chunk", cwd)
	if err != nil {
		t.Fatal(err)
	}
	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	ag := agent.NewKernel(store, reg)

	// 1. Call 1 (3 Qs, ID=q1..q3 + Action) + Call 2 (2 Qs, ID=q1..q2) = 5 > MaxAskUserQuestions(4)：
	//    必须严格先弹出并结算 Call 1（第 1 块），再弹出并结算 Call 2（第 2 块），绝不允许 Call 2 抢先弹卡！
	mdlChunk := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{
					{
						Type: "tool_use", ID: "ask-a", Name: "ask_user",
						Input: json.RawMessage(`{
							"questions":[
								{"id":"q1","question":"A1?","options":[{"label":"a1-0"},{"label":"a1-1"}]},
								{"id":"q2","question":"A2?","options":[{"label":"a2-0"},{"label":"a2-1"}]},
								{"id":"q3","question":"A3?","options":[{"label":"a3-0"},{"label":"a3-1"}]}
							],
							"action":{"url":"https://example.com/a","label":"查看 A"}
						}`),
					},
					{
						Type: "tool_use", ID: "ask-b", Name: "ask_user",
						Input: json.RawMessage(`{
							"questions":[
								{"id":"q1","question":"B1?","options":[{"label":"b1-0"},{"label":"b1-1"}]},
								{"id":"q2","question":"B2?","options":[{"label":"b2-0"},{"label":"b2-1"}]}
							]
						}`),
					},
				},
			},
			{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "ok"}}},
		},
	}
	var seenBatches []workflow.AskUserInput
	doneOrder := []string{}
	doneMap := map[string]llm.Content{}
	if _, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdlChunk, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "chunk test",
		Scope:      workspace.Scope{CWD: cwd, ScratchDirs: []string{scratchDir}},
		Permission: agent.PermissionAuto,
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			var in workflow.AskUserInput
			if err := json.Unmarshal(req.Payload, &in); err != nil {
				t.Fatalf("unmarshal chunk payload: %v", err)
			}
			seenBatches = append(seenBatches, in)
			answers := make([]workflow.AskAnswer, len(in.Questions))
			for idx, q := range in.Questions {
				answers[idx] = workflow.AskAnswer{QuestionID: q.ID, Selected: []int{1}}
			}
			raw, _ := json.Marshal(workflow.AskUserReply{Outcome: workflow.AskOutcomeAnswered, Answers: answers})
			return workflow.HumanResponse{Payload: raw}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) {
			doneOrder = append(doneOrder, call.ID)
			doneMap[call.ID] = res
		},
	}); err != nil {
		t.Fatalf("chunk RunTurn failed: %v", err)
	}
	if len(seenBatches) != 2 || len(seenBatches[0].Questions) != 3 || len(seenBatches[1].Questions) != 2 {
		t.Fatalf("expected 2 ordered chunks (3 then 2), got %+v", seenBatches)
	}
	if seenBatches[0].Questions[0].Question != "A1?" || seenBatches[1].Questions[0].Question != "B1?" {
		t.Fatalf("chunk order inverted: %+v", seenBatches)
	}
	if seenBatches[0].Action == nil || seenBatches[0].Action.URL != "https://example.com/a" {
		t.Fatalf("chunk 1 Action must be preserved: %+v", seenBatches[0].Action)
	}
	if strings.Join(doneOrder, ",") != "ask-a,ask-b" || !strings.Contains(doneMap["ask-a"].Result, "a1-1") || !strings.Contains(doneMap["ask-b"].Result, "b1-1") {
		t.Fatalf("unexpected chunk completion order or answers: order=%v map=%+v", doneOrder, doneMap)
	}

	// 2. 两通同 ID (q1) 的 ask_user 合批，保留 Action + ChildTitle，并验证 Answer 消歧与 RepliedInChat 传播。
	sess2, err := store.CreateInProject(ctx, "p-disambig", cwd)
	if err != nil {
		t.Fatal(err)
	}
	mdlSameID := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{
					{
						Type: "tool_use", ID: "dup-1", Name: "ask_user",
						Input: json.RawMessage(`{"questions":[{"id":"q1","question":"选方案一?","options":[{"label":"X1"},{"label":"Y1"}]}],"action":{"url":"https://example.com/doc","label":"文档"},"childTitle":"子任务 A"}`),
					},
					{
						Type: "tool_use", ID: "dup-2", Name: "ask_user",
						Input: json.RawMessage(`{"questions":[{"id":"q1","question":"选方案二?","options":[{"label":"X2"},{"label":"Y2"}]}]}`),
					},
				},
			},
			{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "ok"}}},
		},
	}
	var mergedIn workflow.AskUserInput
	dupRes := map[string]llm.Content{}
	if _, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdlSameID, agent.TurnRequest{
		SessionID:  sess2.ID,
		Text:       "same id merge",
		Scope:      workspace.Scope{CWD: cwd, ScratchDirs: []string{scratchDir}},
		Permission: agent.PermissionAuto,
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			if err := json.Unmarshal(req.Payload, &mergedIn); err != nil {
				t.Fatal(err)
			}
			// 刻意乱序回传答案，验证按消歧后 mergedID 精确回填各自 origID=q1。
			raw, _ := json.Marshal(workflow.AskUserReply{
				Outcome: workflow.AskOutcomeAnswered,
				Answers: []workflow.AskAnswer{
					{QuestionID: mergedIn.Questions[1].ID, Selected: []int{1}},
					{QuestionID: mergedIn.Questions[0].ID, Selected: []int{0}},
				},
			})
			return workflow.HumanResponse{Payload: raw}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) { dupRes[call.ID] = res },
	}); err != nil {
		t.Fatalf("same-id RunTurn failed: %v", err)
	}
	if len(mergedIn.Questions) != 2 || mergedIn.Questions[0].ID == mergedIn.Questions[1].ID {
		t.Fatalf("merged QuestionIDs must be disambiguated: %+v", mergedIn.Questions)
	}
	if mergedIn.Action == nil || mergedIn.Action.URL != "https://example.com/doc" || mergedIn.ChildTitle != "子任务 A" {
		t.Fatalf("merged Action/ChildTitle must be preserved: %+v", mergedIn)
	}
	if !strings.Contains(dupRes["dup-1"].Result, "X1") || !strings.Contains(dupRes["dup-2"].Result, "Y2") {
		t.Fatalf("disambiguated answers sliced incorrectly: %+v", dupRes)
	}

	// 3. AskOutcomeRepliedInChat 必须将 ChatMessage 完整传播到所有合批槽位。
	sess3, err := store.CreateInProject(ctx, "p-chat-reply", cwd)
	if err != nil {
		t.Fatal(err)
	}
	mdlChat := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{
					{
						Type: "tool_use", ID: "dup-1", Name: "ask_user",
						Input: json.RawMessage(`{"questions":[{"id":"q1","question":"选方案一?","options":[{"label":"X1"},{"label":"Y1"}]}]}`),
					},
					{
						Type: "tool_use", ID: "dup-2", Name: "ask_user",
						Input: json.RawMessage(`{"questions":[{"id":"q1","question":"选方案二?","options":[{"label":"X2"},{"label":"Y2"}]}]}`),
					},
				},
			},
			{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "ok"}}},
		},
	}
	chatRes := map[string]llm.Content{}
	if _, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdlChat, agent.TurnRequest{
		SessionID:  sess3.ID,
		Text:       "replied in chat",
		Scope:      workspace.Scope{CWD: cwd, ScratchDirs: []string{scratchDir}},
		Permission: agent.PermissionAuto,
		HumanRequester: func(_ context.Context, _ workflow.HumanRequest) (workflow.HumanResponse, error) {
			raw, _ := json.Marshal(workflow.AskUserReply{
				Outcome:     workflow.AskOutcomeRepliedInChat,
				ChatMessage: "全部改用 SQLite WAL 方案",
			})
			return workflow.HumanResponse{Payload: raw}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, res llm.Content) { chatRes[call.ID] = res },
	}); err != nil {
		t.Fatalf("replied_in_chat RunTurn failed: %v", err)
	}
	for _, id := range []string{"dup-1", "dup-2"} {
		if chatRes[id].Status != "" || chatRes[id].Summary != "已在对话中回复" || !strings.Contains(chatRes[id].Result, "全部改用 SQLite WAL 方案") {
			t.Fatalf("slot %s did not receive AskOutcomeRepliedInChat: %+v", id, chatRes[id])
		}
	}
}

func TestPureDenySkipsRemainingBatchWithPairedResults(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cwd := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	sess, err := store.CreateInProject(ctx, "p-deny-batch", cwd)
	if err != nil {
		t.Fatal(err)
	}

	reg := agent.NewRegistry()
	tools.RegisterBuiltins(reg)
	var beforeToolIDs, afterToolIDs []string
	reg.RegisterHook(agent.Hook{
		Name: "track-deny-skip",
		BeforeTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content) *agent.ToolOutput {
			beforeToolIDs = append(beforeToolIDs, call.ID)
			return nil
		},
		AfterTool: func(_ context.Context, _ *agent.ToolContext, call llm.Content, out agent.ToolOutput) agent.ToolOutput {
			afterToolIDs = append(afterToolIDs, call.ID)
			return out
		},
	})
	ag := agent.NewKernel(store, reg)

	// 模型一次发出 3 个串行 write 工具调用；第 1 个纯拒绝，第 2、3 个必须立即跳过并合成 1:1 配对 skipped tool_result，
	// 均不触发 BeforeTool/Execute/AfterTool，且本轮不再发第 2 步模型请求直接干净结束。
	mdl := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{
					{Type: "tool_use", ID: "w-1", Name: "write", Input: json.RawMessage(`{"path":"one.txt","content":"1"}`)},
					{Type: "tool_use", ID: "w-2", Name: "write", Input: json.RawMessage(`{"path":"two.txt","content":"2"}`)},
					{Type: "tool_use", ID: "w-3", Name: "write", Input: json.RawMessage(`{"path":"three.txt","content":"3"}`)},
				},
			},
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "MUST_NOT_RUN_STEP_2"}},
			},
		},
	}

	approverCalls := 0
	doneMap := map[string]llm.Content{}
	res, err := harness.NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "write three files",
		Scope:      workspace.Scope{CWD: cwd, DataDir: dataDir},
		Permission: agent.PermissionAsk,
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			approverCalls++
			return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, tr llm.Content) { doneMap[call.ID] = tr },
	})
	if err != nil {
		t.Fatalf("RunTurn pure deny failed: %v", err)
	}
	if res.Steps != 1 || res.Stop.Reason != session.StopReasonDone || approverCalls != 1 {
		t.Fatalf("pure deny must stop cleanly after step 1 with 1 prompt: steps=%d stop=%+v prompts=%d", res.Steps, res.Stop, approverCalls)
	}
	if strings.Join(beforeToolIDs, ",") != "w-1" || len(afterToolIDs) != 0 {
		t.Fatalf("pure deny must not trigger AfterTool and skipped w-2/w-3 must not trigger BeforeTool/AfterTool: before=%v after=%v", beforeToolIDs, afterToolIDs)
	}
	if doneMap["w-1"].Status != "denied" || !doneMap["w-1"].IsError {
		t.Fatalf("w-1 should be denied: %+v", doneMap["w-1"])
	}
	for _, skippedID := range []string{"w-2", "w-3"} {
		tr := doneMap[skippedID]
		if !tr.IsError || tr.Status != "skipped" || tr.Result != "Skipped because a prior tool call was denied." {
			t.Fatalf("%s must receive paired skipped tool_result: %+v", skippedID, tr)
		}
	}
	// 核实持久化到 SQLite 的 tool_result 与 3 个 tool_use 严格 1:1 配对。
	recs, err := store.Records(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	lastToolResults := recs[len(recs)-1].Message.ToolResults()
	if len(lastToolResults) != 3 || lastToolResults[0].ToolUseID != "w-1" || lastToolResults[1].ToolUseID != "w-2" || lastToolResults[2].ToolUseID != "w-3" {
		t.Fatalf("persisted tool_results must pair 1:1 with all 3 tool_uses: %+v", lastToolResults)
	}

	// 验证带反馈拒绝（DenyWithFeedback）继续同轮推进到第 2 步，不触发整轮提前终止。
	fbSess, err := store.CreateInProject(ctx, "p-deny-feedback", cwd)
	if err != nil {
		t.Fatal(err)
	}
	fbMdl := &scriptedRichModel{
		steps: []llm.Message{
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{
					{Type: "tool_use", ID: "fb-1", Name: "write", Input: json.RawMessage(`{"path":"fb.txt","content":"v1"}`)},
				},
			},
			{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "RESUMED_WITH_FEEDBACK"}},
			},
		},
	}
	fbDone := map[string]llm.Content{}
	fbRes, err := harness.NewDefaultHarness(ag).RunTurn(ctx, fbMdl, agent.TurnRequest{
		SessionID:  fbSess.ID,
		Text:       "write with feedback",
		Scope:      workspace.Scope{CWD: cwd, DataDir: dataDir},
		Permission: agent.PermissionAsk,
		Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.ApprovalDecision{
				Verdict:  agent.VerdictDeny,
				Feedback: "改写到 tmp.txt 并加上注释",
			}, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(call llm.Content, tr llm.Content) { fbDone[call.ID] = tr },
	})
	if err != nil {
		t.Fatalf("RunTurn deny with feedback failed: %v", err)
	}
	if fbRes.Steps != 2 || fbRes.Stop.Reason != session.StopReasonDone || fbRes.Reply.Text() != "RESUMED_WITH_FEEDBACK" {
		t.Fatalf("deny with feedback must continue into step 2: steps=%d stop=%+v reply=%q", fbRes.Steps, fbRes.Stop, fbRes.Reply.Text())
	}
	if fbDone["fb-1"].Status != "denied" || !fbDone["fb-1"].IsError || !strings.Contains(fbDone["fb-1"].Result, "改写到 tmp.txt 并加上注释") {
		t.Fatalf("fb-1 should carry feedback text in denied tool_result: %+v", fbDone["fb-1"])
	}
}
