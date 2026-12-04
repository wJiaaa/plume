// workflow_phase4_ui_test.go 真渲染验证 P4-06/P4-07 UI：待办浮卡、ask_user 问答卡、choices 选择卡、/plan 计划芯片、计划审批卡与右侧计划面板评论同步。
package shell

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
)

func TestPhase4TodoCardChoicesAndAskUserRender(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.Sessions = []session.Summary{sess}

	todoDet, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "完成设计文档", Status: workflow.TodoCompleted},
			{ID: "2", Content: "实现核心逻辑", Status: workflow.TodoInProgress},
		},
	})
	choicesMD := "请决定下一步：\n```choices\n{\"question\":\"先做哪一步？\",\"choices\":[{\"label\":\"立刻实现\",\"description\":\"直接写代码\",\"send\":\"开始实现\",\"recommended\":true},{\"label\":\"先写单测\",\"send\":\"先写单测\"}]}\n```"

	view := &state.SessionView{
		Id: sess.ID,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "帮我规划任务", Done: true},
			{
				Id:   2,
				Seq:  1,
				Text: choicesMD,
				Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "tc-todo", Name: "todo_write", Done: true, Details: todoDet},
				},
			},
		},
	}
	h.app.Views[sess.ID] = view
	h.app.CurrentID = sess.ID

	// 同时推入一条 30 分钟 ask_user 问答卡片。
	respCh := make(chan workflow.HumanResponse, 1)
	h.app.Approvals = append(h.app.Approvals, &state.PendingApproval{
		Kind: statewf.RequestKindQuestion,
		Req: agent.ApprovalRequest{
			ID:        "ask-1",
			SessionID: sess.ID,
			Title:     "使用哪种数据库？",
			ToolName:  "ask_user",
		},
		HumanRespCh: respCh,
		AskPayload: &statewf.AskUserPayload{
			Question:      "使用哪种数据库？",
			SelectionMode: "single",
			AllowSkip:     true,
			Options: []statewf.AskUserOption{
				{Label: "SQLite", Recommended: true},
				{Label: "PostgreSQL"},
			},
		},
		ExpiresAt: time.Now().Add(30 * time.Minute),
	})
	h.settle()

	if !h.tester.HasText("待办清单 1/2") || !h.tester.HasText("实现核心逻辑") {
		t.Fatalf("应渲染待办清单浮卡与进行中条目，画面=%q", h.tester.Texts())
	}
	if !h.tester.HasText("先做哪一步？") || !h.tester.HasText("立刻实现") {
		t.Fatalf("应渲染 ```choices 决策选择卡，画面=%q", h.tester.Texts())
	}
	if !h.tester.HasText("使用哪种数据库？") || !h.tester.HasText("SQLite") {
		t.Fatalf("应渲染 ask_user 问答卡片，画面=%q", h.tester.Texts())
	}

	// 验证选择卡被用户发出的匹配消息后折叠为「已选择」态。
	view.Messages = append(view.Messages, &state.ChatMessage{
		Id: 3, Seq: 2, Mine: true, Text: "开始实现", Done: true,
	})
	h.settle()
	if !h.tester.HasText("已选择：立刻实现") {
		t.Fatalf("后续消息匹配 send 后选择卡应转为已选态，画面=%q", h.tester.Texts())
	}

	// 验证全部待办勾选完成后待办浮卡自动隐藏。
	doneDet, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "完成设计文档", Status: workflow.TodoCompleted},
			{ID: "2", Content: "实现核心逻辑", Status: workflow.TodoCompleted},
		},
	})
	view.Messages[1].ToolCalls[0].Details = doneDet
	h.settle()
	if h.tester.HasText("待办清单 2/2") {
		t.Fatalf("全部待办完成后待办浮卡应自动隐藏，画面=%q", h.tester.Texts())
	}
}

func TestPhase4PlanChipApprovalCardAndPanelCommentSync(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.Sessions = []session.Summary{sess}
	planDet, _ := json.Marshal(workflow.PlanDetails{
		Title:  "历史已批计划",
		Plan:   "## Goal\n历史目标",
		File:   "/tmp/old-plan.md",
		Status: "approved",
	})
	view := &state.SessionView{
		Id: sess.ID,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "规划改造", Done: true},
			{
				Id: 2, Seq: 1, Text: "历史已批准。", Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "sp-0", Name: "submit_plan", Done: true, Details: planDet},
				},
			},
		},
	}
	h.app.Views[sess.ID] = view
	h.app.CurrentID = sess.ID
	h.app.AgentRuntime.Workflow.EnsureInit()

	// 点击输入框「计划」芯片切换计划模式。
	h.settle()
	if !h.tester.HasText("计划") {
		t.Fatalf("顶层会话输入框应显示「计划」模式芯片，画面=%q", h.tester.Texts())
	}
	h.app.Bus.TogglePlanMode(nil)
	if !h.app.AgentRuntime.Workflow.PlanModeBySess[sess.ID] {
		t.Fatalf("TogglePlanMode 应开启会话计划模式")
	}

	// 注入待审批计划卡片，并点「展开计划」打开隐藏的右侧计划面板。
	reqID := "plan-req-1"
	h.app.AgentRuntime.Workflow.PlanReviews[reqID] = &statewf.PlanReviewState{
		RequestID: reqID,
		Comments: []statewf.PlanComment{
			{ID: "c1", Quote: "阶段二", Note: "请补充回滚方案"},
		},
	}
	h.app.Approvals = append(h.app.Approvals, &state.PendingApproval{
		Kind: statewf.RequestKindPlan,
		Req: agent.ApprovalRequest{
			ID:        reqID,
			SessionID: sess.ID,
			Title:     "核心重构计划",
			ToolName:  "submit_plan",
		},
		HumanRespCh: make(chan workflow.HumanResponse, 1),
		PlanPayload: &statewf.PlanPayload{
			Title: "核心重构计划",
			Plan:  "## Goal\n完成模块重构\n## Approach\n分阶段落地",
			File:  "/tmp/plan-20261204.md",
		},
		ExpiresAt: time.Now().Add(30 * time.Minute),
	})
	h.settle()

	if !h.tester.HasText("核心重构计划") || !h.tester.HasText("接受计划") || !h.tester.HasText("新会话执行") {
		t.Fatalf("应渲染计划审批卡全部主决策按钮，画面=%q", h.tester.Texts())
	}
	if !h.tester.HasText("已添加 1 条评审评论") {
		t.Fatalf("计划审批卡应实时同步并展示右侧计划面板评论计数，画面=%q", h.tester.Texts())
	}
	if err := h.tester.Click("展开计划"); err != nil {
		t.Fatalf("应可点击「展开计划」打开隐藏右侧计划面板: %v", err)
	}
	h.settle()
	planTab := h.app.FindPanelTabByKind(state.PanelPlan)
	if !h.app.PanelOpen || planTab == nil || planTab.Plan == nil || planTab.Plan.RequestID != reqID {
		t.Fatalf("应打开隐藏 PanelPlan 并绑定等批请求 %s，实际=%+v", reqID, planTab)
	}
}
