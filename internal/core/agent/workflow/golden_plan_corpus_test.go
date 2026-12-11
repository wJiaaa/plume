// golden_plan_corpus_test.go 覆盖 D10 历史会话黄金语料回归：验证旧版 submit_plan 与 todo_write 工具结果记录
// （含纯 Markdown PlanDetails、三态 TodoDetails、已退役 report 字段与蛇形别名）无损解码为唯一 UnifiedPlan。
package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestGoldenHistoricalSessionPlanToolResultsDecodeToUnifiedPlan(t *testing.T) {
	// 模拟老用户历史会话记录：先有旧版 submit_plan（含纯 Markdown 计划与已审批状态），
	// 后经多轮旧版 todo_write 推进（含已废弃的 report 字段与蛇形字段）。
	legacySubmitResult := `{
		"title": "旧版数据层重构计划",
		"plan": "## Goal\n完成 SQLite 与 JSON 持久化统一收口\n\n## Approach\n1. 新建 ` + "`internal/infra/storage/sqlitedb/engine.go`" + `\n2. 迁移 ` + "`internal/core/session/store.go`" + `\n3. 补充回归测试",
		"file": "/tmp/plans/legacy-016.md",
		"status": "approved"
	}`
	legacyTodoMid := `{
		"todos": [
			{"id": "step-1", "content": "新建 sqlitedb 引擎", "status": "completed", "duration_sec": 18},
			{"id": "step-2", "content": "迁移 session store", "status": "in_progress", "active_form": "正在迁移 session store"},
			{"id": "step-3", "content": "补充回归测试", "status": "pending"}
		],
		"report": {"summary": "legacy-mid-report-must-be-ignored"}
	}`
	legacyTodoDone := `{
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
				{Type: "tool_result", ID: "call-1", Name: "submit_plan", Details: json.RawMessage(legacySubmitResult)},
			},
		},
	}
	planFromSubmit := LatestUnifiedPlan(msgsSubmitOnly)
	if planFromSubmit == nil {
		t.Fatal("历史 submit_plan 工具结果应无损解码为 UnifiedPlan")
	}
	if planFromSubmit.Phase != PhaseRunning || !strings.Contains(planFromSubmit.Goal, "SQLite") || len(planFromSubmit.Steps) != 3 {
		t.Fatalf("历史 submit_plan 解码结果异常：%+v", planFromSubmit)
	}
	if planFromSubmit.PlanFile != "/tmp/plans/legacy-016.md" {
		t.Fatalf("历史 submit_plan 应保留原 PlanFile，got=%q", planFromSubmit.PlanFile)
	}

	// 追加运行中 todo_write 后，LatestUnifiedPlan 自动以唯一 UnifiedPlan 汇聚进度。
	msgsMid := append(msgsSubmitOnly, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_result", ID: "call-2", Name: "todo_write", Details: json.RawMessage(legacyTodoMid)},
		},
	})
	planMid := LatestUnifiedPlan(msgsMid)
	if planMid == nil || planMid.Phase != PhaseRunning || len(planMid.Steps) != 3 {
		t.Fatalf("历史运行中 todo_write 解码异常：%+v", planMid)
	}
	if planMid.Steps[0].State != TodoCompleted || planMid.Steps[1].State != TodoInProgress || planMid.Steps[2].State != TodoPending {
		t.Fatalf("历史 todo_write 三态映射异常：%+v", planMid.Steps)
	}

	// 追加全完成 todo_write（带已退役 report 字段），确认解码升级为 PhaseDone 且序列化零残留 report 字段。
	msgsDone := append(msgsMid, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_result", ID: "call-3", Name: "todo_write", Details: json.RawMessage(legacyTodoDone)},
		},
	})
	planDone := LatestUnifiedPlan(msgsDone)
	if planDone == nil || planDone.Phase != PhaseDone || len(planDone.Steps) != 3 {
		t.Fatalf("历史完结 todo_write 解码异常：%+v", planDone)
	}
	if planDone.Steps[0].DurationSec != 18 || planDone.Steps[1].DurationSec != 24 || planDone.Steps[2].DurationSec != 11 {
		t.Fatalf("历史 todo_write 耗时字段丢失：%+v", planDone.Steps)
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
