// unified_plan_test.go 覆盖统一计划模型、结构化 JSON 解码、入参校验、Diff 提示词与合并全链路单测。
package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestUnifiedPlanStructuredJSONDecodeAndInputValidation(t *testing.T) {
	// 1. 结构化 submit_plan PlanDetails 解码为 UnifiedPlan，保留 Phase/Goal/Steps/Files。
	planJSON := json.RawMessage(`{
		"planId": "plan-cache-1",
		"title": "缓存重构方案",
		"goal": "将旧内存缓存迁移到 LRU",
		"plan": "## Goal\n将旧内存缓存迁移到 LRU",
		"file": "/tmp/plans/plan-1.md",
		"status": "approved",
		"phase": "running",
		"steps": [
			{"id": "step-1", "title": "实现 LRU 核心结构", "detail_markdown": "支持并发安全读写", "files": ["internal/cache/lru.go"]},
			{"id": "step-2", "title": "补充单元测试", "files": ["internal/cache/lru_test.go"]}
		]
	}`)
	var planDet PlanDetails
	if err := json.Unmarshal(planJSON, &planDet); err != nil {
		t.Fatalf("PlanDetails 反序列化失败: %v", err)
	}
	up := PlanDetailsToUnifiedPlan(planDet, planDet.PlanID, "")
	if up.Phase != PhaseRunning || !strings.Contains(up.Goal, "LRU") {
		t.Fatalf("结构化 approved 计划转换结果异常: phase=%s goal=%q", up.Phase, up.Goal)
	}
	if len(up.Steps) != 2 || up.Steps[0].ID != "step-1" || len(up.Steps[0].Files) != 1 || up.Steps[0].Files[0] != "internal/cache/lru.go" {
		t.Fatalf("结构化步骤与文件解析异常: %+v", up.Steps)
	}
	if !strings.Contains(up.Steps[0].DetailMarkdown, "支持并发安全读写") {
		t.Fatalf("步骤 DetailMarkdown 丢失，实际=%q", up.Steps[0].DetailMarkdown)
	}

	// 未携带 phase 的旧 PlanDetails 不再猜测 Status -> Phase，默认保持 PhaseDraft 且不解析纯文本 plan。
	noPhasePlan := PlanDetailsToUnifiedPlan(PlanDetails{
		Title:  "无阶段旧载荷",
		Plan:   "## Goal\n旧正文\n1. 旧步骤",
		Status: "approved",
	}, "", "")
	if noPhasePlan.Phase != PhaseDraft || len(noPhasePlan.Steps) != 0 {
		t.Fatalf("缺省 Phase 与 Steps 时不应猜测 Phase 或从 Markdown 拆解步骤: %+v", noPhasePlan)
	}

	// NormalizePlanInput 统一要求非空 goal 与 steps。
	if _, _, err := NormalizePlanInput(PlanInput{Title: "仅标题无目标"}, "", ""); err == nil {
		t.Fatalf("缺少 goal 与 steps 时 NormalizePlanInput 应报错")
	}
	if _, _, err := NormalizePlanInput(PlanInput{Goal: "仅目标无步骤"}, "", ""); err == nil {
		t.Fatalf("缺少 steps 时 NormalizePlanInput 应报错")
	}

	// 2. 结构化 todo_write TodoDetails（未完成 -> PhaseRunning；全部完成 -> PhaseDone，并安全忽略已退役 report 字段）。
	runningTodo := json.RawMessage(`{"todos":[{"id":"1","content":"设计接口","status":"completed"},{"id":"2","content":"编写实现","status":"in_progress"}]}`)
	var runDet TodoDetails
	if err := json.Unmarshal(runningTodo, &runDet); err != nil {
		t.Fatalf("TodoDetails 反序列化失败: %v", err)
	}
	upRun := TodoDetailsToUnifiedPlan(runDet, runDet.PlanID, "")
	if upRun.Phase != PhaseRunning || len(upRun.Steps) != 2 || upRun.Steps[1].State != TodoInProgress {
		t.Fatalf("运行中 TodoDetails 转换异常: up=%+v", upRun)
	}

	doneTodo := json.RawMessage(`{"todos":[{"id":"1","content":"实现核心","status":"completed","durationSec":15},{"id":"2","content":"运行单测","status":"skipped"}],"report":{"summary":"legacy report"}}`)
	var doneDet TodoDetails
	if err := json.Unmarshal(doneTodo, &doneDet); err != nil {
		t.Fatalf("TodoDetails 反序列化失败: %v", err)
	}
	upDone := TodoDetailsToUnifiedPlan(doneDet, doneDet.PlanID, "")
	if upDone.Phase != PhaseDone || len(upDone.Steps) != 2 || upDone.Steps[0].DurationSec != 15 {
		t.Fatalf("全完成 TodoDetails 应转换为 PhaseDone: up=%+v", upDone)
	}
	if upDone.Steps[0].State != TodoCompleted || upDone.Steps[1].State != TodoSkipped {
		t.Fatalf("已完成和跳过步骤的状态应完整保留: %+v", upDone.Steps)
	}

	// 3. 蛇形/驼峰别名反序列化（模型工具入参兼容）。
	snakeStep := json.RawMessage(`{"id":"s1","content":"别名标题","status":"failed","detail_markdown":"详细设计","active_form":"正在处理","added_by_agent":true,"user_edited":true,"duration_sec":9,"files":["a.go","a.go"," "],"comments":["保持一致"]}`)
	var ps PlanStep
	if err := json.Unmarshal(snakeStep, &ps); err != nil {
		t.Fatalf("PlanStep 蛇形别名反序列化失败: %v", err)
	}
	if ps.Title != "别名标题" || ps.State != TodoFailed || ps.DetailMarkdown != "详细设计" ||
		ps.ActiveForm != "正在处理" || !ps.AddedByAgent || !ps.UserEdited || ps.DurationSec != 9 ||
		len(ps.Files) != 1 || ps.Files[0] != "a.go" || len(ps.Comments) != 1 {
		t.Fatalf("PlanStep 别名字段未完整映射: %+v", ps)
	}

}

func TestTodoFailedStatusAndPlanStepRoundTrip(t *testing.T) {
	steps := []PlanStep{
		{
			ID: "step-1", Title: "写核心逻辑", DetailMarkdown: "## 方案\n实现接口",
			Files: []string{"core.go"}, State: TodoCompleted, DurationSec: 12, UserEdited: true, Comments: []string{"注意零锁"},
		},
		{
			ID: "step-2", Title: "跑回归测试", State: TodoFailed, Error: "exit status 1",
			Suggested: true, AddedByAgent: true, Substeps: []string{"go test ./..."},
		},
	}
	todos := PlanStepsToTodos(steps)
	clean, stats, err := ValidateTodos(todos)
	if err != nil {
		t.Fatalf("ValidateTodos 应接受 failed 状态与扩展字段: %v", err)
	}
	if stats.Total != 2 || stats.Completed != 1 || stats.Failed != 1 || !HasOpenTodos(clean) || AllCompleted(clean) {
		t.Fatalf("failed 态统计或完结判定异常: stats=%+v", stats)
	}
	blk := FormatTodoBlock(clean)
	if !strings.Contains(blk, "- [!] (step-2) 跑回归测试") {
		t.Fatalf("FormatTodoBlock 应对 failed 使用 [!] 标记，实际=%q", blk)
	}
	parsed, ok := ParseTodoBlock(blk)
	if !ok || len(parsed) != 2 || parsed[0].DetailMarkdown != "## 方案\n实现接口" ||
		len(parsed[0].Files) != 1 || parsed[0].Comments[0] != "注意零锁" || parsed[1].Status != TodoFailed {
		t.Fatalf("FormatTodoBlock/ParseTodoBlock 往返丢失扩展字段: ok=%v parsed=%+v", ok, parsed)
	}
	restored := TodosToPlanSteps(parsed)
	if restored[0].Title != "写核心逻辑" || !restored[0].UserEdited || !restored[1].Suggested || !restored[1].AddedByAgent {
		t.Fatalf("PlanStep <-> TodoItem 往返失真: %+v", restored)
	}
}

func TestBuildPlanRevisionDiffAndUserRevisionPrompt(t *testing.T) {
	baseline := &UnifiedPlan{
		PlanID: "plan-1",
		Goal:   "重构计划模式底座",
		Phase:  PhaseDraft,
		Steps: []PlanStep{
			{ID: "step-1", Title: "定义核心结构", DetailMarkdown: "初版设计", Files: []string{"a.go", "b.go"}},
			{ID: "step-2", Title: "升级工具协议"},
			{ID: "step-3", Title: "删除旧文档"},
		},
	}

	// 单纯删除 step-3 不得误报为拖拽调序。
	onlyDelete := baseline.Clone()
	onlyDelete.Steps = onlyDelete.Steps[:2]
	delDiff := BuildPlanRevisionDiff(baseline, onlyDelete)
	if delDiff.Reordered || len(delDiff.RemovedSteps) != 1 || delDiff.RemovedSteps[0].ID != "step-3" {
		t.Fatalf("单纯删步不应误报 Reordered: %+v", delDiff)
	}

	// 完整组合改动：改 Goal + 拖拽重排 step-2 到 step-1 之前 + 改名 step-2 + 删 step-3 + 新增 step-4 + 右侧改详案/文件/批注。
	revised := &UnifiedPlan{
		PlanID: "plan-1",
		Goal:   "统一计划模式与 TodoList 全生命周期",
		Phase:  PhaseDraft,
		Steps: []PlanStep{
			{ID: "step-2", Title: "升级 submit_plan 与 todo_write 协议", UserEdited: true},
			{
				ID: "step-1", Title: "定义核心结构", DetailMarkdown: "补充 PlanReport 字段",
				Files: []string{"a.go", "c.go"}, Comments: []string{"必须兼容旧历史 JSON"}, UserEdited: true,
			},
			{ID: "step-4", Title: "补齐竞态单元测试", UserEdited: true},
		},
	}
	diff := BuildPlanRevisionDiff(baseline, revised)
	if !diff.HasChanges() || !diff.GoalChanged || !diff.Reordered ||
		len(diff.AddedSteps) != 1 || len(diff.RemovedSteps) != 1 ||
		len(diff.RenamedSteps) != 1 || len(diff.DetailEdits) != 1 {
		t.Fatalf("BuildPlanRevisionDiff 漏报变更: %+v", diff)
	}
	ed := diff.DetailEdits[0]
	if ed.StepID != "step-1" || !ed.DetailChanged ||
		len(ed.FilesAdded) != 1 || ed.FilesAdded[0] != "c.go" ||
		len(ed.FilesRemoved) != 1 || ed.FilesRemoved[0] != "b.go" ||
		len(ed.CommentsAdded) != 1 || ed.CommentsAdded[0] != "必须兼容旧历史 JSON" {
		t.Fatalf("StepDetailEdit 精细差异错误: %+v", ed)
	}

	keepPrompt := BuildUserRevisionPrompt(baseline, revised, PlanDecisionKeepPlanning, "帮我看看有没有漏掉回滚步骤")
	for _, want := range []string{
		"Keep planning",
		"Goal updated",
		"Added step [step-4]",
		"Removed step [step-3]",
		"Renamed step [step-2]",
		"Reordered steps",
		"Edited node [step-1]",
		"必须兼容旧历史 JSON",
		"帮我看看有没有漏掉回滚步骤",
		"suggested: true",
	} {
		if !strings.Contains(keepPrompt, want) {
			t.Fatalf("Keep planning 提示词缺少 %q:\n%s", want, keepPrompt)
		}
	}

	approvePrompt := BuildUserRevisionPrompt(baseline, revised, PlanDecisionApprove, "")
	for _, want := range []string{"approved and locked", "todo_write", "[step-2]", "[step-1]", "[step-4]"} {
		if !strings.Contains(approvePrompt, want) {
			t.Fatalf("Approve 提示词缺少 %q:\n%s", want, approvePrompt)
		}
	}
}

func TestLatestUnifiedPlanMerge(t *testing.T) {
	// 验证 LatestUnifiedPlan 融合已批准 submit_plan（含详案/批注）与后续 todo_write（含动态新增步）。
	planDet, _ := json.Marshal(PlanDetails{
		PlanID: "plan-99",
		Title:  "上线统一计划模式",
		Goal:   "上线统一计划模式",
		Plan:   "## Goal\n上线统一计划模式",
		Status: "approved",
		Phase:  PhaseRunning,
		Steps: []PlanStep{
			{ID: "step-1", Title: "落地核心模型", DetailMarkdown: "详细设计文档", Files: []string{"a.go"}, Comments: []string{"不要加锁"}, UserEdited: true},
		},
	})
	todoDet, _ := json.Marshal(TodoDetails{
		PlanID: "plan-99",
		Phase:  PhaseDone,
		Todos: []TodoItem{
			{ID: "step-1", Content: "落地核心模型", Status: TodoCompleted, DurationSec: 20},
			{ID: "step-extra", Content: "补充回归测试", Status: TodoCompleted, DurationSec: 10},
		},
	})
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "submit_plan", Details: planDet}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "todo_write", Details: todoDet}}},
	}
	merged := LatestUnifiedPlan(msgs)
	if merged == nil || merged.PlanID != "plan-99" || merged.Phase != PhaseDone || len(merged.Steps) != 2 {
		t.Fatalf("LatestUnifiedPlan 融合异常: %+v", merged)
	}
	if merged.Steps[0].DetailMarkdown != "详细设计文档" || len(merged.Steps[0].Comments) != 1 || !merged.Steps[0].UserEdited {
		t.Fatalf("融合后丢失已批准节点的详案/批注/用户编辑标记: %+v", merged.Steps[0])
	}
	if !merged.Steps[1].AddedByAgent {
		t.Fatalf("执行期动态新增步骤应自动标 AddedByAgent=true: %+v", merged.Steps[1])
	}
}

func TestLatestUnifiedPlanIgnoresOlderTodoAndHandoff(t *testing.T) {
	oldTodoDet, _ := json.Marshal(TodoDetails{
		PlanID: "plan-old",
		Phase:  PhaseDone,
		Todos:  []TodoItem{{ID: "step-1", Content: "旧任务", Status: TodoCompleted}},
	})
	newPlanDet, _ := json.Marshal(PlanDetails{
		PlanID: "plan-new",
		Title:  "新批准计划",
		Goal:   "新批准计划",
		Status: "approved",
		Phase:  PhaseRunning,
		Steps:  []PlanStep{{ID: "step-1", Title: "执行新步骤", State: TodoPending}},
	})
	handoffPlanDet, _ := json.Marshal(PlanDetails{
		PlanID:  "plan-handoff",
		Title:   "交接计划",
		Goal:    "交接计划",
		Status:  "approved",
		Handoff: true,
		Steps:   []PlanStep{{ID: "step-1", Title: "新会话执行", State: TodoPending}},
	})
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "todo_write", Details: oldTodoDet}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "submit_plan", Details: newPlanDet}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "submit_plan", Details: handoffPlanDet}}},
	}
	got := LatestUnifiedPlan(msgs)
	if got == nil || got.PlanID != "plan-new" || got.Phase != PhaseRunning {
		t.Fatalf("新批准计划不应被更早历史 todo_write 覆写或受 handoff 污染: %+v", got)
	}
}
