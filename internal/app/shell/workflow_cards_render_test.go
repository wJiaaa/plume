// workflow_cards_render_test.go 真渲染验证 P4-06/P4-07 UI：待办浮卡、ask_user 问答卡、choices 选择卡、/plan 计划芯片、计划审批卡与右侧计划面板评论同步。
package shell

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
)

func TestPhase4TodoCardChoicesAndAskUserRender(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.RT.Store.Create(context.Background())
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
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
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
	h.app.Signals.Notify()
	h.settle()

	if !h.tester.HasText("计划") || !h.tester.HasText("1/2") || !h.tester.HasText("实现核心逻辑") || !h.tester.HasText("停在第 2 步") {
		t.Fatalf("应渲染 Arc Agent Plan 待办清单顶栏、进度计数、进行中条目与状态底栏，画面=%q", h.tester.Texts())
	}
	floatHead, ok := h.tester.AccessByRole(ui.RoleButton, "计划 · 2 步 1/2")
	if !ok {
		t.Fatalf("默认右上角模式应找到待办浮卡标题按钮")
	}

	// 切换「待办清单位置 = 会话末尾」后，卡片应嵌进消息流末尾（随正文列宽拉宽、位于回复下方，不再浮于右上角 320px）。
	h.app.Prefs.TodoPosition = "transcript"
	h.app.Signals.Notify()
	h.settle()
	embHead, ok := h.tester.AccessByRole(ui.RoleButton, "计划 · 2 步 1/2")
	if !ok {
		t.Fatalf("会话末尾模式应将待办清单嵌进消息流末尾，画面=%q", h.tester.Texts())
	}
	if embHead.Bounds.W <= floatHead.Bounds.W+40 || embHead.Bounds.Y <= floatHead.Bounds.Y+40 {
		t.Fatalf("会话末尾模式待办卡片应按正文列宽嵌于消息流下方，float=%+v embedded=%+v", floatHead.Bounds, embHead.Bounds)
	}
	h.app.Prefs.TodoPosition = ""
	h.app.Signals.Notify()
	h.settle()
	if !h.tester.HasText("先做哪一步？") || !h.tester.HasText("立刻实现") {
		t.Fatalf("应渲染 ```choices 决策选择卡，画面=%q", h.tester.Texts())
	}
	if !h.tester.HasText("使用哪种数据库？") || !h.tester.HasText("SQLite") {
		t.Fatalf("应渲染 ask_user 问答卡片，画面=%q", h.tester.Texts())
	}

	// 验证选择卡被用户发出的匹配消息后转为 Electron 已选态：保留问题并展示选中答案，隐藏其余选项按钮与关闭按钮。
	view.Messages = append(view.Messages, &state.ChatMessage{
		Id: 3, Seq: 2, Mine: true, Text: "开始实现", Done: true,
	})
	h.app.Signals.Notify()
	h.settle()
	if !h.tester.HasText("先做哪一步？") || !h.tester.HasText("立刻实现") || h.tester.HasText("先写单测") || h.tester.Click("关闭") == nil {
		t.Fatalf("后续消息匹配 send 后选择卡应转为已选态（保留问题+答案、隐藏其余按钮与关闭），画面=%q", h.tester.Texts())
	}

	// 验证全部待办勾选完成后待办浮卡自动隐藏。
	doneDet, _ := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "完成设计文档", Status: workflow.TodoCompleted},
			{ID: "2", Content: "实现核心逻辑", Status: workflow.TodoCompleted},
		},
	})
	view.Messages[1].ToolCalls[0].Details = doneDet
	h.app.Signals.Notify()
	h.settle()
	if h.tester.HasText("2/2") || h.tester.HasText("完成设计文档") {
		t.Fatalf("全部待办完成后待办浮卡应自动隐藏，画面=%q", h.tester.Texts())
	}
}

func TestPhase4PlanChipApprovalCardAndPanelCommentSync(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.RT.Store.Create(context.Background())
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
	h.app.Signals.Notify()

	// 极简输入框底栏已移除「计划」按钮，通过 /plan 命令或 TogglePlanModeFor 切换计划模式依然生效。
	h.settle()
	if _, ok := h.tester.Find("计划"); ok {
		t.Fatalf("极简输入框底栏不应再渲染「计划」模式芯片，画面=%q", h.tester.Texts())
	}
	turnhost.TogglePlanModeFor(&h.app.App, h.app.CurrentID)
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
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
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
	h.app.Signals.Notify()
	h.settle()

	if !h.tester.HasText("Plume 提出了一个计划") || !h.tester.HasText("核心重构计划") || !h.tester.HasText("接受") || !h.tester.HasText("在新会话里执行") || !h.tester.HasText("修订") {
		t.Fatalf("应渲染计划审批卡全部主决策按钮与 Electron 标题结构，画面=%q", h.tester.Texts())
	}
	if !h.tester.HasText("阶段二") || !h.tester.HasText("请补充回滚方案") {
		t.Fatalf("计划审批卡应实时同步并展示带引文的右侧计划面板评论，画面=%q", h.tester.Texts())
	}
	if err := h.tester.Click("打开计划"); err != nil {
		t.Fatalf("应可点击「打开计划」打开隐藏右侧计划面板: %v", err)
	}
	h.settle()
	planTab := h.app.FindPanelTabByKind(state.PanelPlan)
	if !h.app.Panels.PanelOpen || planTab == nil || planTab.Plan == nil || planTab.Plan.RequestID != reqID {
		t.Fatalf("应打开隐藏 PanelPlan 并绑定等批请求 %s，实际=%+v", reqID, planTab)
	}
}

func TestPlanApprovalCardElectronAlignment(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.RT.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.Sessions = []session.Summary{sess}

	view := &state.SessionView{
		Id:     sess.ID,
		Cancel: func() {},
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请先调研方案", Done: true},
			{
				Id: 2, Seq: 1, Text: "这是调研结论摘要。", Done: false,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "tc-plan-1", Name: "submit_plan", Done: false},
				},
			},
		},
	}
	h.app.Views[sess.ID] = view
	h.app.CurrentID = sess.ID
	h.app.Panels.PanelOpen = false
	h.app.AgentRuntime.Workflow.EnsureInit()

	reqID := "plan-align-1"
	respCh := make(chan workflow.HumanResponse, 1)
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
		Kind: statewf.RequestKindPlan,
		Req: agent.ApprovalRequest{
			ID:        reqID,
			SessionID: sess.ID,
			Title:     "侧边栏调研方案",
			ToolName:  "submit_plan",
		},
		HumanRespCh: respCh,
		PlanPayload: &statewf.PlanPayload{
			Title: "侧边栏调研方案",
			Plan:  "## 目标\n完成侧边栏会话列表完整梳理\n## 方案\n只读调研不改代码",
			File:  "/tmp/plan-align.md",
		},
		ExpiresAt: time.Now().Add(30 * time.Minute),
	})
	h.app.Signals.Notify()
	h.settle()

	// 1. 宽屏（1200×800）：卡片位于消息流末尾、左对齐正文列、宽≤600、位于运行行与输入框上方，且卡内不画裸 Markdown 正文。
	cardAcc, ok := h.tester.AccessByRole(ui.RoleDialog, "Plume 提出了一个计划")
	if !ok {
		t.Fatalf("应以 RoleDialog 渲染计划审批卡，画面=%q", h.tester.Texts())
	}
	replyRect, ok := h.tester.Find("这是调研结论摘要。")
	if !ok {
		t.Fatalf("未找到回复正文，画面=%q", h.tester.Texts())
	}
	waitRect, ok := h.tester.Find("等待你确认计划")
	if !ok {
		t.Fatalf("运行行「等待你确认计划」应紧随计划审批卡下方，画面=%q", h.tester.Texts())
	}
	composerRect, ok := h.tester.Find("消息")
	if !ok {
		t.Fatalf("未找到底部主输入框，画面=%q", h.tester.Texts())
	}
	if cardAcc.Bounds.W > 601 {
		t.Fatalf("计划审批卡宽度不应超过 600px，actual=%.1f", cardAcc.Bounds.W)
	}
	if math.Abs(float64(cardAcc.Bounds.X-replyRect.X)) > 2 {
		t.Fatalf("计划审批卡应与消息正文左对齐而非居中悬浮：cardX=%.1f replyX=%.1f", cardAcc.Bounds.X, replyRect.X)
	}
	if cardAcc.Bounds.Y < replyRect.Y+replyRect.H-1 || cardAcc.Bounds.Y+cardAcc.Bounds.H > waitRect.Y+1 {
		t.Fatalf("计划审批卡应位于回复之后、运行行之前：reply=%+v card=%+v wait=%+v", replyRect, cardAcc.Bounds, waitRect)
	}
	if waitRect.Y+waitRect.H > composerRect.Y {
		t.Fatalf("计划审批卡与运行行应位于消息流内（输入框上方）：wait=%+v composer=%+v", waitRect, composerRect)
	}
	if h.tester.HasText("## 目标") || h.tester.HasText("完成侧边栏会话列表完整梳理") {
		t.Fatalf("宽窗口下计划审批卡内不应渲染计划正文框，画面=%q", h.tester.Texts())
	}
	if !slices.Contains(h.tester.Texts(), "Esc") {
		t.Fatalf("宽卡（>520px）应展示按钮键帽 Esc，画面=%q", h.tester.Texts())
	}

	// 2. 分体新会话模型下拉：支持 Esc 关闭菜单（且不触发卡片修订），选择模型后按钮更新且可再次点开切回「沿用当前模型」。
	if err := h.tester.Click("新会话用的模型"); err != nil {
		t.Fatalf("应可点击新会话模型下拉箭头: %v", err)
	}
	h.settle()
	if !h.tester.HasText("沿用当前模型") {
		t.Fatalf("展开模型菜单后应包含「沿用当前模型」，画面=%q", h.tester.Texts())
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.AgentRuntime.Workflow.PlanReviews[reqID].ModelMenuOpen || h.app.AgentRuntime.Workflow.PlanReviews[reqID].Revising {
		t.Fatalf("按 Esc 应关闭模型下拉菜单且不误触发修订态：%+v", h.app.AgentRuntime.Workflow.PlanReviews[reqID])
	}
	if err := h.tester.Click("新会话用的模型"); err != nil {
		t.Fatalf("关闭后应可再次点击模型下拉箭头: %v", err)
	}
	h.settle()
	if err := h.tester.Click("模型 A"); err != nil {
		t.Fatalf("应在模型菜单中可选中模型 A: %v", err)
	}
	h.settle()
	if !h.tester.HasText("用 模型 A 在新会话里执行") {
		t.Fatalf("选中模型 A 后交接按钮应更新文案，画面=%q", h.tester.Texts())
	}
	if err := h.tester.Click("新会话用的模型"); err != nil {
		t.Fatalf("选中模型后下拉箭头必须仍可再次点击: %v", err)
	}
	h.settle()
	if err := h.tester.Click("沿用当前模型"); err != nil {
		t.Fatalf("应可切回沿用当前模型: %v", err)
	}
	h.settle()
	if !h.tester.HasText("在新会话里执行") {
		t.Fatalf("切回沿用当前模型后交接按钮应恢复默认文案，画面=%q", h.tester.Texts())
	}

	// 3. 打开右侧面板将动作区挤窄至 ≤520px 时，硬断言已触达断点并自动收起键帽；超长模型名也不得将下拉箭头挤出卡片。
	h.app.Models = append(h.app.Models, state.ComposerModel{
		Id:       "prov/long-model",
		ModelID:  "long-model",
		Name:     "Ultra Long Reasoning Preview Model Name (200K Context Window)",
		Provider: "LongProvider",
	})
	h.app.AgentRuntime.Workflow.PlanReviews[reqID].HandoffModel = "prov/long-model"
	h.app.Panels.PanelOpen = true
	h.app.Prefs.PanelWidth = 520
	h.app.Signals.Notify()
	h.settle()
	h.settle()
	cardNarrow, ok := h.tester.AccessByRole(ui.RoleDialog, "Plume 提出了一个计划")
	if !ok {
		t.Fatal("打开右侧面板后计划审批卡仍应渲染")
	}
	if cardNarrow.Bounds.W-28 > 520 {
		t.Fatalf("测试夹具应把动作区宽度挤至 ≤520px 以验证键帽收起，actual=%.1f", cardNarrow.Bounds.W-28)
	}
	if slices.Contains(h.tester.Texts(), "Esc") {
		t.Fatalf("动作区宽 ≤520px 时应自动收起键帽，width=%.1f texts=%q", cardNarrow.Bounds.W-28, h.tester.Texts())
	}
	mBtnAcc, ok := h.tester.AccessNamed("新会话用的模型")
	if !ok || mBtnAcc.Bounds.X+mBtnAcc.Bounds.W > cardNarrow.Bounds.X+cardNarrow.Bounds.W+1 {
		t.Fatalf("超长模型名下新会话模型下拉箭头必须保留在卡片边界内：btn=%+v card=%+v", mBtnAcc.Bounds, cardNarrow.Bounds)
	}
	h.app.AgentRuntime.Workflow.PlanReviews[reqID].HandoffModel = ""
	h.app.Panels.PanelOpen = false
	h.app.Signals.Notify()
	h.settle()

	// 4. 短窗口（760×500）含多条评论时，评论区滚动收敛，底部「修订」与「接受」按钮仍落在卡片内可点击。
	h.tester = ui.NewTester(h.app.view, 760, 500)
	rev := h.app.AgentRuntime.Workflow.PlanReviews[reqID]
	for i := 1; i <= 6; i++ {
		rev.Comments = append(rev.Comments, statewf.PlanComment{
			ID:    "short-c-" + string(rune('0'+i)),
			Quote: "一段需要核对的计划引用内容",
			Note:  "请补充更详细的边界条件与回滚校验说明",
		})
	}
	h.app.Signals.Notify()
	h.settle()
	h.settle()
	shortCard, ok := h.tester.AccessByRole(ui.RoleDialog, "Plume 提出了一个计划")
	if !ok {
		t.Fatal("短窗口下应渲染计划审批卡")
	}
	shortRevBtn, ok := h.tester.AccessNamed("修订")
	if !ok {
		t.Fatalf("短窗口多评论态应渲染「修订」按钮，画面=%q", h.tester.Texts())
	}
	if shortRevBtn.Bounds.Y+shortRevBtn.Bounds.H > shortCard.Bounds.Y+shortCard.Bounds.H+1 {
		t.Fatalf("短窗口下多条评论不得把底部按钮裁出卡片外：btn=%+v card=%+v", shortRevBtn.Bounds, shortCard.Bounds)
	}
	rev.Comments = nil
	rev.Revising = false
	rev.Feedback = ""

	// 5. 窄窗口（680×800 compact）：不自动打开右侧计划面板，且卡内以 Markdown 排版渲染计划正文（非裸 ## 源码）。
	h.tester = ui.NewTester(h.app.view, 680, 800)
	h.settle()
	if !h.tester.HasText("完成侧边栏会话列表完整梳理") {
		t.Fatalf("窄窗口下计划审批卡内应渲染计划正文，画面=%q", h.tester.Texts())
	}
	if h.tester.HasText("## 目标") {
		t.Fatalf("窄窗口计划正文应经 Markdown 渲染而非直接输出裸 ## 源码，画面=%q", h.tester.Texts())
	}

	// 验证窄窗口下新到达的 submit_plan 请求不会自动展开盖住卡片的右侧计划面板。
	requester := turnhost.BuildHumanRequester(&h.app.App, &h.app.turnHost, sess.ID)
	compactPayload, _ := json.Marshal(statewf.PlanPayload{Title: "窄窗自动开板守卫", Plan: "## Goal\n不自动开板"})
	reqCtx, cancelReq := context.WithCancel(context.Background())
	reqErrCh := make(chan error, 1)
	go func() {
		_, rerr := requester(reqCtx, workflow.HumanRequest{
			ID: "plan-compact-guard", SessionID: sess.ID, Kind: workflow.HumanKindPlan,
			Title: "窄窗自动开板守卫", Payload: compactPayload,
		})
		reqErrCh <- rerr
	}()
	h.applyUntil("窄窗入队待批计划", func() bool {
		return h.app.AgentRuntime.Workflow.PlanReviews["plan-compact-guard"] != nil
	})
	if h.app.Panels.PanelOpen {
		t.Fatalf("窄窗口（LastWinW=%.0f < 760）收到 submit_plan 时不应自动展开右侧计划面板", h.app.Overlays.LastWinW)
	}
	cancelReq()
	<-reqErrCh
	h.applyUntil("取消窄窗计划请求后清理", func() bool {
		return h.app.AgentRuntime.Workflow.PlanReviews["plan-compact-guard"] == nil
	})

	// 6. 未提交修订草稿不得随「接受」泄露进 Note，且删掉最后一条评论后非空草稿框仍保持可见。
	h.tester = ui.NewTester(h.app.view, 1200, 800)
	rev.Comments = []statewf.PlanComment{{ID: "only-c", Quote: "阶段一", Note: "确认接口"}}
	rev.Feedback = "尚未决定提交的草稿想法"
	rev.Revising = false
	h.app.Signals.Notify()
	h.settle()
	rev.RemoveComment("only-c", 0)
	h.app.Signals.Notify()
	h.settle()
	if !h.tester.HasText("修订") {
		t.Fatalf("删掉最后一条评论但仍有未清空草稿时应保持修订输入框与「修订」按钮可见，画面=%q", h.tester.Texts())
	}
	if err := h.tester.Click("接受"); err != nil {
		t.Fatalf("点击「接受」失败: %v", err)
	}
	h.settle()
	select {
	case resp := <-respCh:
		var pr statewf.PlanReply
		if err := json.Unmarshal(resp.Payload, &pr); err != nil {
			t.Fatalf("解析 PlanReply 失败: %v", err)
		}
		if !pr.Accept || pr.Note != "" {
			t.Fatalf("未提交的修订草稿绝不得随「接受」写入 Note：%+v", pr)
		}
	default:
		t.Fatal("点击「接受」应提交批准响应")
	}

	// 7. 帧间立即回车提交：新挂一张计划卡，点「修改…」输入反馈后不等待 settle 直接回车，不应丢字或吞回车。
	reqID2 := "plan-align-2"
	respCh2 := make(chan workflow.HumanResponse, 1)
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
		Kind:        statewf.RequestKindPlan,
		Req:         agent.ApprovalRequest{ID: reqID2, SessionID: sess.ID, Title: "立即回车校验", ToolName: "submit_plan"},
		HumanRespCh: respCh2,
		PlanPayload: &statewf.PlanPayload{Title: "立即回车校验", Plan: "## 目标\n测试帧间提交"},
		ExpiresAt:   time.Now().Add(30 * time.Minute),
	})
	h.app.Signals.Notify()
	h.settle()
	if err := h.tester.Click("修改…"); err != nil {
		t.Fatalf("点击「修改…」失败: %v", err)
	}
	h.settle()
	h.tester.Type("请补充边界条件")
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	select {
	case resp := <-respCh2:
		var pr statewf.PlanReply
		if err := json.Unmarshal(resp.Payload, &pr); err != nil {
			t.Fatalf("解析 PlanReply 失败: %v", err)
		}
		if pr.Accept || pr.Feedback != "请补充边界条件" {
			t.Fatalf("帧间立即回车提交修订结果不符：%+v", pr)
		}
	default:
		t.Fatalf("在修订输入框键入后立即回车应直接提交最新文本")
	}
}

func TestAskUserCardElectronParity(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	sess, err := h.app.RT.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.Sessions = []session.Summary{sess}
	h.app.Views[sess.ID] = &state.SessionView{Id: sess.ID}
	h.app.CurrentID = sess.ID

	defIdx := 0
	longQ := "这张截图是我上一条架构梳理回复的末尾片段（左右都被裁切，只剩每行中段）。可见部分的加粗、行内代码、分段都正常，你想让我基于这张图做什么？"
	respCh := make(chan workflow.HumanResponse, 1)
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
		Kind: statewf.RequestKindQuestion,
		Req: agent.ApprovalRequest{
			ID:        "ask-parity-1",
			SessionID: sess.ID,
			Title:     longQ,
			ToolName:  "ask_user",
		},
		HumanRespCh: respCh,
		AskPayload: &statewf.AskUserPayload{
			Question:           longQ,
			SelectionMode:      "single",
			AllowCustomInput:   true,
			AllowSkip:          true,
			DefaultOptionIndex: &defIdx,
			Options: []statewf.AskUserOption{
				{Label: "展开讲某段内容", Description: "指明具体段落深入展开", Recommended: true},
				{Label: "聊天区渲染有问题", Description: "说明期望与实际表现"},
			},
		},
		ExpiresAt: time.Now().Add(30 * time.Minute),
	})
	h.app.Signals.Notify()
	h.settle()

	// 1. 紧凑顶栏直接呈现完整问题正文（不再堆叠独立「需要你的意见 / 这是业务提问…」说明行）、
	// 渲染顺排数字键帽 1/2/3、推荐徽标、自定义行与右上角关闭「取消」及底栏「跳过此步 / 确认选择」。
	for _, want := range []string{
		longQ,
		"展开讲某段内容",
		"推荐",
		"聊天区渲染有问题",
		"1",
		"2",
		"3",
		"其他",
		"跳过此步",
		"取消",
		"确认选择",
		"跳过将采用：展开讲某段内容",
	} {
		if !h.tester.HasText(want) {
			t.Fatalf("ask_user 卡片应渲染紧凑风格文案与数字键帽 %q，实际画面=%q", want, h.tester.Texts())
		}
	}
	if h.tester.HasText("这是业务提问。完全访问免除操作审批，仍需你决定问题的答案。") {
		t.Fatalf("紧凑问答卡不应再在顶栏下堆砌冗长说明行，画面=%q", h.tester.Texts())
	}

	// 2. 右上角关闭按钮「取消」位于卡片顶部，底栏「跳过此步」紧邻主按钮「确认选择」靠右排布，按钮高度紧凑对齐 28px 工具栏。
	skipRect, okSkip := h.tester.Find("跳过此步")
	cancelAcc, okCancel := h.tester.AccessNamed("取消")
	submitRect, okSubmit := h.tester.Find("确认选择")
	if !okSkip || !okCancel || !okSubmit {
		t.Fatalf("未找到动作按钮：skip=%v cancel=%v submit=%v", okSkip, okCancel, okSubmit)
	}
	if !(cancelAcc.Bounds.Y < skipRect.Y && skipRect.X < submitRect.X) {
		t.Fatalf("关闭按钮应居顶栏右侧、「跳过此步」应位于「确认选择」左侧：cancel=%+v skip=%+v submit=%+v", cancelAcc.Bounds, skipRect, submitRect)
	}
	if submitBtn, ok := h.tester.AccessByRole(ui.RoleButton, "确认选择"); !ok || submitBtn.Bounds.H > 29 {
		t.Fatalf("问答主操作按钮高度应紧凑对齐 28px 输入框工具栏，actual=%+v ok=%v", submitBtn.Bounds, ok)
	}

	// 3. 选中「其他」输入时，主按钮文案切换为「发送回答」，输入后点击提交可回传自定义答案。
	if err := h.tester.Click("其他"); err != nil {
		t.Fatalf("点击「其他」失败: %v", err)
	}
	h.settle()
	if !h.tester.HasText("发送回答") || h.tester.HasText("确认选择") {
		t.Fatalf("选中「其他」后主按钮应切换为「发送回答」，实际画面=%q", h.tester.Texts())
	}
	h.tester.Type("只看顶栏与选项区差异")
	h.settle()
	if err := h.tester.Click("发送回答"); err != nil {
		t.Fatalf("点击「发送回答」失败: %v", err)
	}
	h.settle()
	select {
	case resp := <-respCh:
		var ar statewf.AskUserReply
		if err := json.Unmarshal(resp.Payload, &ar); err != nil {
			t.Fatalf("解析 AskUserReply 失败: %v", err)
		}
		if ar.Answer != "只看顶栏与选项区差异" {
			t.Fatalf("自定义回答提交结果不符：%+v", ar)
		}
	default:
		t.Fatal("点击「发送回答」应提交自定义回答")
	}

	// 4. DefaultOptionIndex 预选：新挂一张卡不点任何选项，直接按 Enter 接受默认项（兼测深色模式渲染）。
	h.app.Prefs.Theme = "dark"
	respCh2 := make(chan workflow.HumanResponse, 1)
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		Req:         agent.ApprovalRequest{ID: "ask-parity-2", SessionID: sess.ID, Title: "默认预选测试", ToolName: "ask_user"},
		HumanRespCh: respCh2,
		AskPayload: &statewf.AskUserPayload{
			Question:           "默认预选测试",
			SelectionMode:      "single",
			AllowSkip:          true,
			DefaultOptionIndex: &defIdx,
			Options:            []statewf.AskUserOption{{Label: "默认方案"}, {Label: "备选方案"}},
		},
		ExpiresAt: time.Now().Add(30 * time.Minute),
	})
	h.app.Signals.Notify()
	h.settle()
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	select {
	case resp := <-respCh2:
		var ar statewf.AskUserReply
		_ = json.Unmarshal(resp.Payload, &ar)
		if ar.Answer != "默认方案" {
			t.Fatalf("DefaultOptionIndex 预选后按 Enter 应提交默认项，实际=%+v", ar)
		}
	default:
		t.Fatal("DefaultOptionIndex 预选后直接按 Enter 应提交默认项")
	}
}
