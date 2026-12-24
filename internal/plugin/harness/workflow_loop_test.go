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
			raw, _ := json.Marshal(workflow.PlanReply{Accept: true, Note: "保持简洁"})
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
			raw, _ := json.Marshal(workflow.PlanReply{Accept: true, Handoff: true})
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
