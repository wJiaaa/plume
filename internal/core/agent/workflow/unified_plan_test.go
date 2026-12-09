// unified_plan_test.go 覆盖统一计划模型、历史 JSON 兼容升级、Diff 提示词与完成报告汇聚全链路单测。
package workflow

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
)

func TestUnifiedPlanLegacyJSONCompatibility(t *testing.T) {
	// 1. 旧版 submit_plan 纯 Markdown PlanDetails 零崩溃解码并自动提取 Goal/Steps/Files。
	legacyPlanJSON := json.RawMessage(`{
		"title": "缓存重构方案",
		"plan": "## Goal\n将旧内存缓存迁移到 LRU\n\n## Approach\n1. 实现 ` + "`internal/cache/lru.go`" + ` 核心结构\n   支持并发安全读写\n2. 补充 ` + "`internal/cache/lru_test.go`" + ` 单元测试\n\n## Files\n- ` + "`internal/cache/lru.go`" + `",
		"file": "/tmp/plans/plan-1.md",
		"status": "approved"
	}`)
	up, ok := DecodeUnifiedPlanJSON(legacyPlanJSON)
	if !ok || up == nil {
		t.Fatalf("旧版 PlanDetails 应兼容解码成功")
	}
	if up.Phase != PhaseRunning || !strings.Contains(up.Goal, "LRU") {
		t.Fatalf("旧版 approved 计划升级结果异常: phase=%s goal=%q", up.Phase, up.Goal)
	}
	if len(up.Steps) != 2 || up.Steps[0].ID != "step-1" || len(up.Steps[0].Files) != 1 || up.Steps[0].Files[0] != "internal/cache/lru.go" {
		t.Fatalf("旧版 Markdown 步骤与文件解析异常: %+v", up.Steps)
	}
	if !strings.Contains(up.Steps[0].DetailMarkdown, "支持并发安全读写") {
		t.Fatalf("旧版步骤子段落应归入 DetailMarkdown，实际=%q", up.Steps[0].DetailMarkdown)
	}

	// 2. 旧版三态 todo_write TodoDetails（未完成 -> PhaseRunning；全部完成 -> PhaseDone + 自动汇聚报告）。
	legacyRunningTodo := json.RawMessage(`{"todos":[{"id":"1","content":"设计接口","status":"completed"},{"id":"2","content":"编写实现","status":"in_progress"}]}`)
	upRun, ok := DecodeUnifiedPlanJSON(legacyRunningTodo)
	if !ok || upRun.Phase != PhaseRunning || len(upRun.Steps) != 2 || upRun.Steps[1].State != TodoInProgress {
		t.Fatalf("旧版运行中 TodoDetails 升级异常: ok=%v up=%+v", ok, upRun)
	}

	legacyDoneTodo := json.RawMessage(`{"todos":[{"id":"1","content":"实现核心","status":"completed","durationSec":15},{"id":"2","content":"运行单测","status":"skipped"}]}`)
	upDone, ok := DecodeUnifiedPlanJSON(legacyDoneTodo)
	if !ok || upDone.Phase != PhaseDone || upDone.Report == nil {
		t.Fatalf("旧版全完成 TodoDetails 应升级为 PhaseDone 并自动汇聚报告: ok=%v up=%+v", ok, upDone)
	}
	if upDone.Report.CompletedCount != 1 || upDone.Report.SkippedCount != 1 || upDone.Report.TotalDurationSec != 15 {
		t.Fatalf("自动汇聚报告统计异常: %+v", upDone.Report)
	}

	// 3. 蛇形/驼峰别名反序列化（模型工具入参兼容）。
	snakeStep := json.RawMessage(`{"id":"s1","content":"旧别名标题","status":"failed","detail_markdown":"详细设计","active_form":"正在处理","added_by_agent":true,"user_edited":true,"duration_sec":9,"files":["a.go","a.go"," "],"comments":["保持兼容"]}`)
	var ps PlanStep
	if err := json.Unmarshal(snakeStep, &ps); err != nil {
		t.Fatalf("PlanStep 蛇形别名反序列化失败: %v", err)
	}
	if ps.Title != "旧别名标题" || ps.State != TodoFailed || ps.DetailMarkdown != "详细设计" ||
		ps.ActiveForm != "正在处理" || !ps.AddedByAgent || !ps.UserEdited || ps.DurationSec != 9 ||
		len(ps.Files) != 1 || ps.Files[0] != "a.go" || len(ps.Comments) != 1 {
		t.Fatalf("PlanStep 别名字段未完整映射: %+v", ps)
	}

	// 4. 空或畸形 JSON 安全返回 false 绝不崩溃。
	if got, ok := DecodeUnifiedPlanJSON(json.RawMessage(`{bad`)); ok || got != nil {
		t.Fatalf("畸形 JSON 应安全返回 false: ok=%v got=%+v", ok, got)
	}
	if got, ok := DecodeUnifiedPlanJSON(json.RawMessage(`{}`)); ok || got != nil {
		t.Fatalf("空对象 JSON 应安全返回 false: ok=%v got=%+v", ok, got)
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

func TestSynthesizePlanReportAndLatestUnifiedPlanMerge(t *testing.T) {
	now := time.Date(2026, 12, 9, 18, 0, 0, 0, time.UTC)
	plan := &UnifiedPlan{
		PlanID: "plan-99",
		Goal:   "上线统一计划模式",
		Phase:  PhaseDone,
		Steps: []PlanStep{
			{
				ID: "step-1", Title: "落地核心模型", State: TodoCompleted, DurationSec: 25,
				Files: []string{"internal/core/agent/workflow/unified_plan.go"}, Note: "100% 兼容旧 JSON",
			},
			{
				ID: "step-2", Title: "可选清理任务", State: TodoSkipped,
			},
			{
				ID: "step-3", Title: "运行全量单元测试", State: TodoCompleted, DurationSec: 18,
				Substeps: []string{"Edited `internal/core/agent/tools/tool_workflow.go`", "Ran go test -race: all passed"},
			},
		},
	}
	rep := SynthesizePlanReport(plan, "", now)
	if rep.CompletedCount != 2 || rep.SkippedCount != 1 || rep.FailedCount != 0 || rep.TotalDurationSec != 43 {
		t.Fatalf("报告统计异常: %+v", rep)
	}
	if rep.GeneratedAt != now.UnixMilli() || !strings.Contains(rep.Summary, "上线统一计划模式") {
		t.Fatalf("报告时间或默认总评异常: %+v", rep)
	}
	if len(rep.FilesChanged) != 2 || rep.FilesChanged[1] != "internal/core/agent/tools/tool_workflow.go" {
		t.Fatalf("报告应合并步骤文件与 substeps 反引号文件: %+v", rep.FilesChanged)
	}
	if !strings.Contains(rep.Verification, "go test -race") {
		t.Fatalf("报告应抽取验证结论: %+v", rep)
	}

	// 验证 LatestUnifiedPlan 融合已批准 submit_plan（含详案/批注）与后续 todo_write（含动态新增步与完成报告）。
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
		Report: &rep,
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
	if merged.Report == nil || merged.Report.CompletedCount != 2 {
		t.Fatalf("融合后应保留结构化完成报告: %+v", merged.Report)
	}
}

func TestLatestUnifiedPlanIgnoresOlderTodoAndHandoff(t *testing.T) {
	oldTodoDet, _ := json.Marshal(TodoDetails{
		PlanID: "plan-old",
		Phase:  PhaseDone,
		Todos:  []TodoItem{{ID: "step-1", Content: "旧任务", Status: TodoCompleted}},
		Report: &PlanReport{Summary: "旧任务完成报告", CompletedCount: 1},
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
	if got == nil || got.PlanID != "plan-new" || got.Phase != PhaseRunning || got.Report != nil {
		t.Fatalf("新批准计划不应被更早历史 todo_write 覆写或受 handoff 污染: %+v", got)
	}
}

func TestParseMarkdownPlanStepsCodeFenceAndSymbolFilter(t *testing.T) {
	md := "## Goal\n测试代码围栏与符号过滤\n\n## Steps\n\n### 1. 实现核心 (`custom-id-1`)\n调用 `ui.NewMemo` 与 `plan.Steps` 读取 `internal/app/view.go` 及 `config.json`（版本 `v1.0`）。\n```go\n## 围栏内假标题\n1. 围栏内假步骤\n```\n"
	goal, steps := ParseMarkdownPlanSteps(md)
	if goal != "测试代码围栏与符号过滤" {
		t.Fatalf("goal=%q", goal)
	}
	if len(steps) != 1 || steps[0].ID != "custom-id-1" {
		t.Fatalf("代码围栏内标题/列表不应拆成假步骤且应保留自定义 step ID: %+v", steps)
	}
	if len(steps[0].Files) != 2 || steps[0].Files[0] != "internal/app/view.go" || steps[0].Files[1] != "config.json" {
		t.Fatalf("应过滤 ui.NewMemo/plan.Steps/v1.0 等非文件代码符号，实际 files=%v", steps[0].Files)
	}
}
