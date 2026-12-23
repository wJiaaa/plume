// golden_plan_corpus_test.go 覆盖结构化 submit_plan 与 todo_write 工具结果黄金语料回归，
// 验证含蛇形别名及已退役 report 字段的记录无损解码为唯一 UnifiedPlan。
package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestGoldenStructuredPlanToolResultsDecodeToUnifiedPlan(t *testing.T) {
	// 模拟结构化 submit_plan 工具结果后接多轮 todo_write 推进（含蛇形别名与已退役 report 字段）。
	submitResult := `{
		"planId": "plan-storage-1",
		"title": "数据层重构计划",
		"goal": "完成 SQLite 与 JSON 持久化统一收口",
		"plan": "## Goal\n完成 SQLite 与 JSON 持久化统一收口",
		"file": "/tmp/plans/storage-016.md",
		"status": "approved",
		"phase": "running",
		"steps": [
			{"id": "step-1", "title": "新建 sqlitedb 引擎", "files": ["internal/infra/storage/sqlitedb/engine.go"]},
			{"id": "step-2", "title": "迁移 session store", "files": ["internal/core/session/store.go"]},
			{"id": "step-3", "title": "补充回归测试"}
		]
	}`
	todoMid := `{
		"planId": "plan-storage-1",
		"todos": [
			{"id": "step-1", "content": "新建 sqlitedb 引擎", "status": "completed", "duration_sec": 18},
			{"id": "step-2", "content": "迁移 session store", "status": "in_progress", "active_form": "正在迁移 session store"},
			{"id": "step-3", "content": "补充回归测试", "status": "pending"}
		],
		"report": {"summary": "legacy-mid-report-must-be-ignored"}
	}`
	todoDone := `{
		"planId": "plan-storage-1",
		"todos": [
			{"id": "step-1", "content": "新建 sqlitedb 引擎", "status": "completed", "durationSec": 18},
			{"id": "step-2", "content": "迁移 session store", "status": "completed", "durationSec": 24},
			{"id": "step-3", "content": "补充回归测试", "status": "completed", "durationSec": 11}
		],
		"report": {"summary": "legacy-final-report-must-be-ignored", "completedCount": 3}
	}`

	msgsSubmitOnly := []llm.Message{
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_result", ID: "call-1", Name: "submit_plan", Details: json.RawMessage(submitResult)},
			},
		},
	}
	planFromSubmit := LatestUnifiedPlan(msgsSubmitOnly)
	if planFromSubmit == nil {
		t.Fatal("submit_plan 工具结果应无损解码为 UnifiedPlan")
	}
	if planFromSubmit.Phase != PhaseRunning || !strings.Contains(planFromSubmit.Goal, "SQLite") || len(planFromSubmit.Steps) != 3 {
		t.Fatalf("submit_plan 解码结果异常：%+v", planFromSubmit)
	}
	if planFromSubmit.PlanFile != "/tmp/plans/storage-016.md" {
		t.Fatalf("submit_plan 应保留原 PlanFile，got=%q", planFromSubmit.PlanFile)
	}

	// 追加运行中 todo_write 后，LatestUnifiedPlan 自动以唯一 UnifiedPlan 汇聚进度。
	msgsMid := append(msgsSubmitOnly, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_result", ID: "call-2", Name: "todo_write", Details: json.RawMessage(todoMid)},
		},
	})
	planMid := LatestUnifiedPlan(msgsMid)
	if planMid == nil || planMid.Phase != PhaseRunning || len(planMid.Steps) != 3 {
		t.Fatalf("运行中 todo_write 解码异常：%+v", planMid)
	}
	if planMid.Steps[0].State != TodoCompleted || planMid.Steps[1].State != TodoInProgress || planMid.Steps[2].State != TodoPending {
		t.Fatalf("todo_write 状态映射异常：%+v", planMid.Steps)
	}

	// 追加全完成 todo_write（带已退役 report 字段），确认解码为 PhaseDone 且序列化零残留 report 字段。
	msgsDone := append(msgsMid, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_result", ID: "call-3", Name: "todo_write", Details: json.RawMessage(todoDone)},
		},
	})
	planDone := LatestUnifiedPlan(msgsDone)
	if planDone == nil || planDone.Phase != PhaseDone || len(planDone.Steps) != 3 {
		t.Fatalf("完结 todo_write 解码异常：%+v", planDone)
	}
	if planDone.Steps[0].DurationSec != 18 || planDone.Steps[1].DurationSec != 24 || planDone.Steps[2].DurationSec != 11 {
		t.Fatalf("todo_write 耗时字段丢失：%+v", planDone.Steps)
	}
	encoded, err := json.Marshal(planDone)
	if err != nil {
		t.Fatalf("重新编码 UnifiedPlan 失败：%v", err)
	}
	var rawMap map[string]any
	if err := json.Unmarshal(encoded, &rawMap); err != nil {
		t.Fatalf("UnifiedPlan JSON 无效：%v", err)
	}
	if _, hasReport := rawMap["report"]; hasReport {
		t.Fatalf("UnifiedPlan 序列化后不应残留已退役的 report 字段：%s", string(encoded))
	}
}
