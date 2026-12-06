package workflow

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestWave3WorkflowPlanTodoAndSubsessionRegressions(t *testing.T) {
	// 1. 普通分叉会话（ForkedFrom）不是子会话，不继承父计划只读锁；仅 SpawnedFrom 继承。
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	parent, err := store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateContext(context.Background(), parent.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = true
		rec.DismissedChoiceCard = "seq:1:idx:0"
	}); err != nil {
		t.Fatal(err)
	}
	forked, err := store.Fork(context.Background(), parent.ID, -1)
	if err != nil {
		t.Fatal(err)
	}
	if forked.IsSubsession() {
		t.Fatalf("普通 ForkedFrom 会话不应判定为子会话：%+v", forked)
	}
	// 普通分叉会话关闭自身计划模式后，不得受父会话 PlanMode=true 锁死。
	if err := store.UpdateContext(context.Background(), forked.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = false
	}); err != nil {
		t.Fatal(err)
	}
	if EffectiveReadOnly(context.Background(), store, forked.ID, false) {
		t.Fatal("普通 ForkedFrom 会话关闭自身计划模式后不应被父会话计划模式锁死")
	}

	// 验证 KeptContextRecordForRecords 在截断清空后依然保留 PlanMode 与 DismissedChoiceCard。
	kept := session.KeptContextRecordForRecords(session.ContextRecord{
		PlanMode:            true,
		DismissedChoiceCard: "seq:2:idx:0",
	}, nil, false)
	if !kept.PlanMode || kept.DismissedChoiceCard != "seq:2:idx:0" {
		t.Fatalf("截断后应保留 PlanMode 与 DismissedChoiceCard：%+v", kept)
	}

	// 2. WritePlanFile 同秒防重名。
	scratchDir := t.TempDir()
	ts := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	p1, err := WritePlanFile(scratchDir, "", "Plan 1", "## Goal\nA", "", ts)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := WritePlanFile(scratchDir, "", "Plan 2", "## Goal\nB", "", ts)
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 {
		t.Fatalf("同秒两次落盘计划必须防重名：%s", p1)
	}

	// 3. ExtractLastApprovedPlan 应提取新会话交接首条用户消息里的 <approved-plan>，且 ParseTodoBlock/ParseApprovedPlanBlock 抗正文内嵌标签。
	handoffPrompt := BuildHandoffPrompt("Handoff", "## Goal\nShip it", p1, "")
	userMsg := llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: handoffPrompt}}}
	if det, ok := ExtractLastApprovedPlan([]llm.Message{userMsg}); !ok || !strings.Contains(det.Plan, "Ship it") {
		t.Fatalf("应从新会话交接首条用户消息提取已批计划：ok=%v det=%+v", ok, det)
	}
	if !HasTailApprovedPlan([]llm.Message{userMsg}) {
		t.Fatal("尾部含交接计划时 HasTailApprovedPlan 应返回 true")
	}

	trickyTodos := []TodoItem{{ID: "t1", Content: "check </todo-list> and --> safely", Status: TodoInProgress}}
	block := "prefix <todo-list> fake </todo-list>\n\n" + FormatTodoBlock(trickyTodos)
	parsed, ok := ParseTodoBlock(block)
	if !ok || len(parsed) != 1 || parsed[0].Content != trickyTodos[0].Content {
		t.Fatalf("含特殊标签文本的待办块应精确往返恢复：ok=%v parsed=%+v", ok, parsed)
	}

	// 4. TurnTracker：AwaitingTodoDone 时若清单仍有未完项，不得提前 silentDone；且统一接管 20 步汇报。
	tr := &TurnTracker{AwaitingTodoDone: true, HasOpenTodos: true}
	if !tr.ShouldSkipRecoveryProgressNote() {
		t.Fatal("TurnTracker 应统一接管 20 步进展汇报")
	}
	partialJSON := []byte(`{"todos":[{"id":"1","content":"done","status":"completed"},{"id":"2","content":"todo","status":"pending"}],"stats":{"total":2,"pending":1,"completed":1}}`)
	silent, _ := tr.ObserveToolStep(
		[]llm.Content{{Type: "tool_use", Name: "todo_write"}},
		[]llm.Content{{Type: "tool_result", Name: "todo_write", Details: partialJSON}},
		false,
	)
	if silent {
		t.Fatal("待办仍有未完成项时 AwaitingTodoDone 不得触发 silentDone")
	}
}
