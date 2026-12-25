// tool_workflow_test.go 验证 todo_write 与 submit_plan 统一结构化协议、Keep planning 复核、Approve 锁定与向后兼容。
package tools

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace"
)

func TestTodoWriteToolSkippedAndMetadataCompat(t *testing.T) {
	tool := todoWriteTool{}
	def := tool.Definition()
	topProps := def.InputSchema["properties"].(map[string]any)
	for _, topKey := range []string{"planId", "goal", "phase", "todos"} {
		if _, ok := topProps[topKey]; !ok {
			t.Fatalf("todo_write 顶层 Schema 应声明 %q", topKey)
		}
	}
	props := topProps["todos"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	statusEnum := props["status"].(map[string]any)["enum"].([]string)
	hasSkipped, hasFailed := false, false
	for _, s := range statusEnum {
		if s == "skipped" {
			hasSkipped = true
		}
		if s == "failed" {
			hasFailed = true
		}
	}
	if !hasSkipped || !hasFailed {
		t.Fatalf("todo_write JSON Schema status enum 应包含 skipped 与 failed，实际=%v", statusEnum)
	}
	for _, optKey := range []string{"note", "error", "durationSec", "substeps", "detailMarkdown", "detail_markdown", "files", "suggested", "comments"} {
		if _, ok := props[optKey]; !ok {
			t.Fatalf("todo_write Schema 应声明可选字段 %q", optKey)
		}
	}

	// 1. 仅传旧必填三字段正常工作且输出保持旧文案格式，同时普通模式直接切入 PhaseRunning。
	legacyOut := tool.Execute(context.Background(), nil, json.RawMessage(`{"todos":[{"id":"1","content":"旧步骤","status":"completed"},{"id":"2","content":"进行中","status":"in_progress"}]}`))
	if legacyOut.IsError {
		t.Fatalf("旧格式调用不应报错: %+v", legacyOut)
	}
	if !strings.Contains(legacyOut.Content, "2 total: 1 completed, 1 in_progress, 0 pending") {
		t.Fatalf("无 skipped 时输出应兼容旧格式: %q", legacyOut.Content)
	}
	var legDet workflow.TodoDetails
	if err := json.Unmarshal(legacyOut.Details, &legDet); err != nil || legDet.Phase != workflow.PhaseRunning {
		t.Fatalf("普通模式未完结 todo_write 应直进 PhaseRunning: err=%v det=%+v", err, legDet)
	}

	// 2. 携带 skipped 与扩展元数据字段正常校验并落盘至 Details。
	extOut := tool.Execute(context.Background(), nil, json.RawMessage(`{"goal":"实现限流器","todos":[
		{"id":"1","content":"步骤一","status":"completed","durationSec":21,"note":"Added by agent","detail_markdown":"## 限流算法","files":["rate.go"]},
		{"id":"2","content":"步骤二","status":"skipped"},
		{"id":"3","content":"步骤三","status":"in_progress","error":"test failed","substeps":["Created rate-limit.test.ts","Ran 12 tests"]}
	]}`))
	if extOut.IsError {
		t.Fatalf("扩展格式调用不应报错: %+v", extOut)
	}
	if !strings.Contains(extOut.Content, "1 skipped") {
		t.Fatalf("存在 skipped 时输出应体现 skipped 计数: %q", extOut.Content)
	}
	var det workflow.TodoDetails
	if err := json.Unmarshal(extOut.Details, &det); err != nil {
		t.Fatalf("Details 解析失败: %v", err)
	}
	if det.Goal != "实现限流器" || det.Stats.Skipped != 1 || det.Todos[1].Status != workflow.TodoSkipped ||
		det.Todos[0].DurationSec != 21 || det.Todos[0].Note != "Added by agent" ||
		det.Todos[0].DetailMarkdown != "## 限流算法" || len(det.Todos[0].Files) != 1 ||
		det.Todos[2].Error != "test failed" || len(det.Todos[2].Substeps) != 2 {
		t.Fatalf("Details 未完整落盘扩展字段: %+v", det)
	}

	// 3. 全部收口自动切入 PhaseDone（历史模型若传 report 字段亦安全忽略无报错）。
	doneOut := tool.Execute(context.Background(), nil, json.RawMessage(`{
		"planId": "plan-auto-1",
		"goal": "实现限流器",
		"todos": [
			{"id":"1","content":"实现核心","status":"completed","durationSec":14,"files":["rate.go"]},
			{"id":"2","content":"运行测试","status":"completed","durationSec":6,"substeps":["go test ./... passed"]}
		],
		"report": {"summary": "限流器实现并全部验证通过", "verification": "go test -race 全绿"}
	}`))
	if doneOut.IsError {
		t.Fatalf("完成态 todo_write 不应报错: %+v", doneOut)
	}
	var doneDet workflow.TodoDetails
	if err := json.Unmarshal(doneOut.Details, &doneDet); err != nil {
		t.Fatalf("解析完成态 Details 失败: %v", err)
	}
	if doneDet.Phase != workflow.PhaseDone || doneDet.Stats.Completed != 2 || len(doneDet.Todos) != 2 || doneDet.Todos[0].DurationSec != 14 {
		t.Fatalf("完成态 Details 异常: %+v", doneDet)
	}
}

func TestSubmitPlanStructuredKeepPlanningAndApproveLock(t *testing.T) {
	tool := submitPlanTool{}
	def := tool.Definition()
	props := def.InputSchema["properties"].(map[string]any)
	for _, k := range []string{"planId", "title", "goal", "steps"} {
		if _, ok := props[k]; !ok {
			t.Fatalf("submit_plan Schema 缺少字段 %q", k)
		}
	}
	if _, hasLegacyPlan := props["plan"]; hasLegacyPlan {
		t.Fatalf("submit_plan Schema 不应再包含旧版纯文本 plan 字段")
	}
	reqFields, _ := def.InputSchema["required"].([]string)
	if len(reqFields) != 2 || reqFields[0] != "goal" || reqFields[1] != "steps" {
		t.Fatalf("submit_plan Schema 必须要求 goal 与 steps，实际=%v", reqFields)
	}
	// 旧版纯文本 title+plan 入参必须被拒绝。
	legacyOut := tool.Execute(context.Background(), nil, json.RawMessage(`{"title":"旧方案","plan":"## Goal\n纯文本计划"}`))
	if !legacyOut.IsError {
		t.Fatalf("旧版纯文本 title+plan 入参应被拒绝: %+v", legacyOut)
	}

	scratch := t.TempDir()
	rawInput := json.RawMessage(`{
		"planId": "plan-unified-1",
		"goal": "重写计划模式数据底座",
		"steps": [
			{"id":"step-1","title":"统一数据模型","detail_markdown":"定义 UnifiedPlan","files":["unified_plan.go"]},
			{"id":"step-2","title":"更新工具协议","detail_markdown":"扩展 submit_plan"}
		]
	}`)

	// 1. Keep planning 决策：携带用户修订（改名 + 增步 + 节点批注）返回结构化 diff 并保持未批准。
	approvedCalled := false
	tcKeep := &agent.ToolContext{
		SessionID: "sess-1",
		CallID:    "call-1",
		Scope:     workspace.Scope{ScratchDirs: []string{scratch}},
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			var pl workflow.PlanRequestPayload
			if err := json.Unmarshal(req.Payload, &pl); err != nil {
				t.Fatalf("PlanRequestPayload 解码失败: %v", err)
			}
			if pl.PlanID != "plan-unified-1" || pl.Goal != "重写计划模式数据底座" || len(pl.Steps) != 2 || pl.File == "" {
				t.Fatalf("PlanRequestPayload 内容异常: %+v", pl)
			}
			// 兼容旧版 map[string]string 取 file 字段（即使存在复合字段仍能读出顶层字符串）。
			var legacyMap map[string]string
			_ = json.Unmarshal(req.Payload, &legacyMap)
			if legacyMap["file"] == "" || legacyMap["title"] == "" {
				t.Fatalf("PlanRequestPayload 应保持顶层 title/file 字符串兼容: %+v", legacyMap)
			}

			revised := pl.Draft.Clone()
			revised.Steps[0].Title = "统一数据模型与历史兼容"
			revised.Steps[0].Comments = []string{"旧历史会话不能崩"}
			revised.Steps[0].UserEdited = true
			revised.Steps = append(revised.Steps, workflow.PlanStep{ID: "step-3", Title: "补充竞态测试", UserEdited: true})

			rawReply, _ := json.Marshal(workflow.PlanReply{
				Action:      workflow.PlanDecisionKeepPlanning,
				Feedback:    "请再评估并发安全",
				RevisedPlan: revised,
			})
			return workflow.HumanResponse{Payload: rawReply}, nil
		},
		OnPlanApproved: func(_ bool) { approvedCalled = true },
	}
	keepOut := tool.Execute(context.Background(), tcKeep, rawInput)
	if keepOut.IsError || approvedCalled {
		t.Fatalf("Keep planning 不应报错或触发批准回调: out=%+v approved=%v", keepOut, approvedCalled)
	}
	if !strings.Contains(keepOut.Content, "Keep planning") || !strings.Contains(keepOut.Content, "suggested: true") ||
		!strings.Contains(keepOut.Content, "旧历史会话不能崩") || !strings.Contains(keepOut.Content, "请再评估并发安全") {
		t.Fatalf("Keep planning 回复内容未包含结构化修订与引导: %q", keepOut.Content)
	}
	var keepDet workflow.PlanDetails
	if err := json.Unmarshal(keepOut.Details, &keepDet); err != nil {
		t.Fatalf("Keep planning Details 解析失败: %v", err)
	}
	if keepDet.Status != "keep_planning" || keepDet.Phase != workflow.PhaseReviewing || keepDet.RevisionDiff == nil || !keepDet.RevisionDiff.HasChanges() {
		t.Fatalf("Keep planning Details 状态异常: %+v", keepDet)
	}

	// 2. Approve plan 决策：清理空标题行、原地切 PhaseRunning 保留同一 PlanID、更新落盘文件并触发 OnPlanApproved。
	var enabledAuto bool
	tcApprove := &agent.ToolContext{
		SessionID: "sess-1",
		CallID:    "call-2",
		Scope:     workspace.Scope{ScratchDirs: []string{scratch}},
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			var pl workflow.PlanRequestPayload
			_ = json.Unmarshal(req.Payload, &pl)
			revised := pl.Draft.Clone()
			revised.Steps = []workflow.PlanStep{
				revised.Steps[1],
				{ID: "step-empty", Title: "   "}, // 批准时必须自动清理空标题行
				revised.Steps[0],
			}
			rawReply, _ := json.Marshal(workflow.PlanReply{
				Accept:      true,
				Action:      workflow.PlanDecisionApprove,
				EnableAuto:  true,
				Note:        "按新顺序执行",
				RevisedPlan: revised,
			})
			return workflow.HumanResponse{Payload: rawReply}, nil
		},
		OnPlanApproved: func(auto bool) {
			approvedCalled = true
			enabledAuto = auto
		},
	}
	appOut := tool.Execute(context.Background(), tcApprove, rawInput)
	if appOut.IsError || !approvedCalled || !enabledAuto {
		t.Fatalf("Approve 应成功并回调 OnPlanApproved(true): out=%+v approved=%v auto=%v", appOut, approvedCalled, enabledAuto)
	}
	var appDet workflow.PlanDetails
	if err := json.Unmarshal(appOut.Details, &appDet); err != nil {
		t.Fatalf("Approve Details 解析失败: %v", err)
	}
	if appDet.Status != "approved" || appDet.Phase != workflow.PhaseRunning || appDet.PlanID != "plan-unified-1" {
		t.Fatalf("Approve 应原地锁定同一 PlanID 进入 PhaseRunning: %+v", appDet)
	}
	if len(appDet.Steps) != 2 || appDet.Steps[0].ID != "step-2" || appDet.Steps[1].ID != "step-1" {
		t.Fatalf("Approve 应清理空行并锁定重排后步骤: %+v", appDet.Steps)
	}
	if appDet.RevisionDiff == nil || !appDet.RevisionDiff.Reordered {
		t.Fatalf("Approve Details 应携带重排 RevisionDiff: %+v", appDet.RevisionDiff)
	}
	diskRaw, err := os.ReadFile(appDet.File)
	if err != nil || !strings.Contains(string(diskRaw), "按新顺序执行") || !strings.Contains(string(diskRaw), "更新工具协议") {
		t.Fatalf("批准后落盘文件应同步修订版计划与附注: err=%v raw=%q", err, string(diskRaw))
	}
}

func TestAskUserToolSingleTrackMultiKind(t *testing.T) {
	tool := askUserTool{}
	def := tool.Definition()
	topProps := def.InputSchema["properties"].(map[string]any)
	qSchema := topProps["questions"].(map[string]any)
	itemProps := qSchema["items"].(map[string]any)["properties"].(map[string]any)
	for _, key := range []string{"id", "header", "question", "kind", "options", "min", "max", "step", "unit"} {
		if _, ok := itemProps[key]; !ok {
			t.Fatalf("ask_user question schema missing field %q", key)
		}
	}
	if _, ok := topProps["action"]; !ok {
		t.Fatalf("ask_user top-level schema missing action")
	}

	rawMulti := json.RawMessage(`{
		"questions": [
			{
				"header": "策略",
				"question": "选择缓存策略",
				"kind": "choice",
				"options": [
					{"label": "LRU", "recommended": true, "preview": "### LRU\n固定内存上限"},
					{"label": "LFU"}
				]
			},
			{"header": "前缀", "question": "请输入 Key 前缀", "kind": "text", "placeholder": "app:"},
			{"header": "容量", "question": "最大条目数", "kind": "number", "min": 10, "max": 1000, "step": 10, "unit": "items"}
		],
		"action": {"url": "https://example.com/docs", "label": "查看文档"}
	}`)

	// 1. 多题三题型正常作答，不写入多余 Details 载荷。
	numVal := 200.0
	tcAnswer := &agent.ToolContext{
		SessionID: "sess-ask-1",
		HumanRequester: func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
			var norm workflow.AskUserInput
			if err := json.Unmarshal(req.Payload, &norm); err != nil {
				t.Fatalf("decode normalized AskUserInput: %v", err)
			}
			if len(norm.Questions) != 3 || norm.Questions[0].ID != "q1" || norm.Questions[1].Kind != workflow.AskKindText || norm.Questions[2].Kind != workflow.AskKindNumber {
				t.Fatalf("unexpected normalized questions: %+v", norm.Questions)
			}
			replyRaw, _ := json.Marshal(workflow.AskUserReply{
				Outcome: workflow.AskOutcomeAnswered,
				Answers: []workflow.AskAnswer{
					{QuestionID: "q1", Selected: []int{0}},
					{QuestionID: "q2", CustomText: "plume:"},
					{QuestionID: "q3", Number: &numVal},
				},
			})
			return workflow.HumanResponse{Payload: replyRaw}, nil
		},
	}
	out := tool.Execute(context.Background(), tcAnswer, rawMulti)
	if out.IsError || out.Status != "" {
		t.Fatalf("multi-kind ask_user failed: %+v", out)
	}
	if len(out.Details) != 0 {
		t.Fatalf("ask_user must not emit obsolete replay Details payload, got %s", string(out.Details))
	}
	if !strings.Contains(out.Content, "LRU") || !strings.Contains(out.Content, "plume:") || !strings.Contains(out.Content, "200") {
		t.Fatalf("multi-kind ask_user content missing answers: %q", out.Content)
	}

	// 2. 传输层 Expired/Declined 正确映射为 AskOutcomeExpired / AskOutcomeDismissed。
	tcExp := &agent.ToolContext{
		SessionID: "sess-ask-exp",
		HumanRequester: func(_ context.Context, _ workflow.HumanRequest) (workflow.HumanResponse, error) {
			return workflow.HumanResponse{Expired: true}, nil
		},
	}
	expOut := tool.Execute(context.Background(), tcExp, rawMulti)
	if expOut.IsError || expOut.Status != "unanswered" || !strings.Contains(expOut.Content, "LRU") {
		t.Fatalf("expired ask_user should auto-proceed with recommended option: %+v", expOut)
	}

	tcDecline := &agent.ToolContext{
		SessionID: "sess-ask-dec",
		HumanRequester: func(_ context.Context, _ workflow.HumanRequest) (workflow.HumanResponse, error) {
			return workflow.HumanResponse{Declined: true}, nil
		},
	}
	decOut := tool.Execute(context.Background(), tcDecline, rawMulti)
	if decOut.IsError || decOut.Status != "denied" {
		t.Fatalf("declined ask_user should map to denied status: %+v", decOut)
	}
}
