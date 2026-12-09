// todo_card_test.go 无头真渲染验证重构后的 Arc Agent Plan 待办卡片：
// 自动时间线推导、缓存命中、零整卡重建、6 态与失败内联 Retry/Skip、悬停零跳动、弹出让位动画与四落位互斥。
package cards

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func makeTodoSessionView(sid string, items []workflow.TodoItem, running bool, stopReason session.TurnStopReason, failedMsg string) *state.SessionView {
	det, _ := json.Marshal(workflow.TodoDetails{Todos: items})
	assistant := &state.ChatMessage{
		Id:     2,
		Seq:    1,
		Done:   !running,
		Failed: failedMsg,
		ToolCalls: []*state.ToolCallEntry{
			{Id: "tc-todo", Name: "todo_write", Done: true, Details: det},
		},
	}
	view := &state.SessionView{
		Id: sid,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请按清单推进", Done: true},
			assistant,
		},
	}
	if running {
		view.Cancel = func() {}
	}
	if stopReason != "" {
		view.LastStop = &session.TurnStop{Reason: stopReason}
	}
	return view
}

func TestTodoCardArcLayoutHeaderOrderAndCollapse(t *testing.T) {
	items := []workflow.TodoItem{
		{ID: "1", Content: "梳理工作区未提交改动的归属与完成度", Status: workflow.TodoCompleted, DurationSec: 21},
		{ID: "2", Content: "确认 windows_session_submit.go 新文件的职责边界以及多窗口提交链路", ActiveForm: "正在核对提交链路", Status: workflow.TodoInProgress},
		{ID: "3", Content: "跑 make check-fast 验证当前改动是否全绿", Status: workflow.TodoPending},
	}
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)

	a := &state.App{CurrentID: "s-run"}
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.TodoOpen["s-run"] = true
	var stoppedID string
	host := &Host{
		StopSession: func(id string) { stoppedID = id },
	}
	view := makeTodoSessionView("s-run", items, true, "", "")

	// 宽屏 1280px 与 960px 下纯 todo_write 会话亦统一落位于 TodoPlacementInline（输入框正上方停靠区），绝不漂浮右上角。
	if got := ResolveTodoPlacement(a, false, 1280); got != TodoPlacementInline {
		t.Fatalf("宽屏单栏历史 todo_write 应统一落位 TodoPlacementInline，实际=%v", got)
	}
	ttFloat := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				BuildFloatingTodoCard(a, host, view, 960, 640)
			})
		})
	}, 960, 640)
	ttFloat.Frame()
	if ttFloat.HasText("1/3") {
		t.Fatalf("宽屏单栏不应再渲染右上角漂浮 todo 卡片，画面=%q", ttFloat.Texts())
	}

	// 停靠在输入框正上方窄/宽列时均完整渲染，且 320px 紧凑宽度下超长条目单行不折行。
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(320), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				BuildInlineTodoCard(a, host, view, 960)
			})
		})
	}, 320, 640)
	tt.Frame()
	tt.Frame()

	for _, want := range []string{"计划", "3 步", "请按清单推进", "1/3", "21s", "正在执行第 2 步"} {
		if !tt.HasText(want) {
			t.Fatalf("运行态 Arc Plan 卡片缺少预期文案 %q，画面=%q", want, tt.Texts())
		}
	}

	cardBtn, ok := tt.AccessByRole(ui.RoleButton, "计划 · 3 步 1/3")
	if !ok {
		t.Fatalf("未找到顶栏折叠按钮，画面=%q", tt.Texts())
	}

	// 验证 Header 彻底清爽无重复暂停按钮，仅 Footer 右侧保留单一精致描边「暂停」按钮，点击触发停止且不误收起列表。
	countRect, ok := tt.Find("1/3")
	if !ok {
		t.Fatalf("未找到进度计数 1/3")
	}
	actAcc, ok := tt.AccessByRole(ui.RoleButton, "暂停")
	if !ok {
		t.Fatalf("运行态 Footer 应显示单一「暂停」动作按钮，画面=%q", tt.Texts())
	}
	if actAcc.Bounds.Y <= countRect.Y+countRect.H+40 {
		t.Fatalf("暂停按钮应位于 Footer 而非 Header：count=%+v act=%+v", countRect, actAcc.Bounds)
	}

	// 紧凑列（320px）下超长条目文本本身应单行省略不折行（文本高度 ≤ 24px，宽不超 320px）。
	longTextAcc, ok := tt.AccessByRole(ui.RoleText, items[1].Content)
	if !ok {
		t.Fatalf("未找到进行中长条目文本节点，画面=%q", tt.Texts())
	}
	if longTextAcc.Bounds.H > 24 || longTextAcc.Bounds.W > 320 {
		t.Fatalf("紧凑停靠卡长条目文本应单行不折行（期望高度 ≤ 24px 且 W ≤ 320），实际=%+v", longTextAcc.Bounds)
	}

	// 点击 Footer「暂停」触发 StopSession，且不误收起列表。
	tt.ClickAt(ui.Point{X: actAcc.Bounds.X + actAcc.Bounds.W/2, Y: actAcc.Bounds.Y + actAcc.Bounds.H/2})
	tt.Frame()
	if stoppedID != "s-run" {
		t.Fatalf("点击 Footer 暂停钮应调用 StopSession(s-run)，实际=%q", stoppedID)
	}
	if open, ok := a.AgentRuntime.Workflow.TodoOpen[view.UiKey()]; ok && !open {
		t.Fatalf("点击 Footer 暂停钮不应误收起清单")
	}

	// 点击标题栏左侧区域切换收起。
	tt.ClickAt(ui.Point{X: cardBtn.Bounds.X + 40, Y: cardBtn.Bounds.Y + 18})
	tt.Frame()
	if a.AgentRuntime.Workflow.TodoOpen[view.UiKey()] {
		t.Fatalf("点击标题栏应切换清单为收起态")
	}
	assertCleanReactive(t, tt)
}

func TestTodoCardCarryOnRetrySkipAndZeroJumpHoverOffer(t *testing.T) {
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)
	baseItems := []workflow.TodoItem{
		{ID: "1", Content: "拉取依赖", Status: workflow.TodoCompleted},
		{ID: "2", Content: "执行迁移脚本", ActiveForm: "正在执行迁移", Status: workflow.TodoInProgress},
	}

	// 1. 人为暂停（aborted）-> Footer「已暂停于第 2 步」+ 单一精致「继续」按钮，步骤行悬停零跳动且无冗余暂停按钮。
	aPaused := &state.App{CurrentID: "s-pause"}
	aPaused.AgentRuntime.Workflow.EnsureInit()
	aPaused.AgentRuntime.Workflow.TodoOpen["s-pause"] = true
	var gotSID, gotPrompt string
	hostPaused := &Host{
		CarryOnSession: func(id, prompt string) { gotSID, gotPrompt = id, prompt },
	}
	vPaused := makeTodoSessionView("s-pause", baseItems, false, session.StopReasonAborted, "")
	ttPaused := ui.NewTester(func() {
		theme.With(p, func() {
			BuildInlineTodoCard(aPaused, hostPaused, vPaused, 640)
		})
	}, 640, 360)
	ttPaused.Frame()
	ttPaused.Frame()

	if !ttPaused.HasText("已暂停于第 2 步") {
		t.Fatalf("暂停态 Footer 应显示「已暂停于第 2 步」，画面=%q", ttPaused.Texts())
	}
	txtBefore, ok := ttPaused.Find("执行迁移脚本")
	if !ok {
		t.Fatalf("未找到进行中条目文本")
	}
	ttPaused.MoveTo(ui.Point{X: txtBefore.X + 12, Y: txtBefore.Y + txtBefore.H/2})
	ttPaused.Frame()
	ttPaused.Advance(1100 * time.Millisecond)
	ttPaused.Frame()
	txtAfter, ok := ttPaused.Find("执行迁移脚本")
	if !ok {
		t.Fatalf("悬停后未找到进行中条目文本")
	}
	if math.Abs(float64(txtBefore.X-txtAfter.X)) > 0.5 || math.Abs(float64(txtBefore.Y-txtAfter.Y)) > 0.5 {
		t.Fatalf("悬停步骤行时文本位置应零跳动：before=%+v after=%+v", txtBefore, txtAfter)
	}
	if err := ttPaused.Click("继续"); err != nil {
		t.Fatalf("点击 Footer 继续按钮失败: %v", err)
	}
	ttPaused.Frame()
	if want := statewf.TodoCarryOnPrompt(false, string(session.StopReasonAborted), 1); gotSID != "s-pause" || gotPrompt != want {
		t.Fatalf("暂停态点击继续应发 %q，实际 sid=%q prompt=%q", want, gotSID, gotPrompt)
	}
	assertCleanReactive(t, ttPaused)

	// 2. 失败态 -> Footer「第 2 步失败」、失败摘要 + 内联「重试」与「跳过」按钮。
	aFail := &state.App{CurrentID: "s-fail"}
	aFail.AgentRuntime.Workflow.EnsureInit()
	aFail.AgentRuntime.Workflow.TodoOpen["s-fail"] = true
	gotSID, gotPrompt = "", ""
	hostFail := &Host{
		CarryOnSession: func(id, prompt string) { gotSID, gotPrompt = id, prompt },
	}
	vFail := makeTodoSessionView("s-fail", baseItems, false, session.StopReasonError, "2 of 12 tests failed: timeout")
	ttFail := ui.NewTester(func() {
		theme.With(p, func() {
			BuildInlineTodoCard(aFail, hostFail, vFail, 640)
		})
	}, 640, 420)
	ttFail.Frame()
	ttFail.Frame()

	for _, want := range []string{"第 2 步失败", "失败", "2 of 12 tests failed: timeout", "重试", "跳过"} {
		if !ttFail.HasText(want) {
			t.Fatalf("失败态缺少预期元素 %q，画面=%q", want, ttFail.Texts())
		}
	}
	if err := ttFail.Click("重试"); err != nil {
		t.Fatalf("点击内联重试失败: %v", err)
	}
	if want := statewf.TodoCarryOnPrompt(true, "", 1); gotSID != "s-fail" || gotPrompt != want {
		t.Fatalf("失败态点击重试应发 %q，实际 sid=%q prompt=%q", want, gotSID, gotPrompt)
	}

	gotSID, gotPrompt = "", ""
	if err := ttFail.Click("跳过"); err != nil {
		t.Fatalf("点击内联跳过失败: %v", err)
	}
	if gotSID != "s-fail" || !strings.Contains(gotPrompt, "skipped") || !strings.Contains(gotPrompt, "id=2") {
		t.Fatalf("失败态点击跳过应发送含 skipped 与步骤 id 的指令，实际 sid=%q prompt=%q", gotSID, gotPrompt)
	}
	assertCleanReactive(t, ttFail)

	// 3. 仅有 pending 项（无 in_progress）-> Footer「待开始」，隐藏快捷继续钮。
	notStartedItems := []workflow.TodoItem{
		{ID: "1", Content: "第一步", Status: workflow.TodoPending},
		{ID: "2", Content: "第二步", Status: workflow.TodoPending},
	}
	aNotStart := &state.App{CurrentID: "s-ns"}
	aNotStart.AgentRuntime.Workflow.EnsureInit()
	aNotStart.AgentRuntime.Workflow.TodoOpen["s-ns"] = true
	vNotStart := makeTodoSessionView("s-ns", notStartedItems, false, "", "")
	ttNS := ui.NewTester(func() {
		theme.With(p, func() {
			BuildInlineTodoCard(aNotStart, nil, vNotStart, 640)
		})
	}, 640, 360)
	ttNS.Frame()
	if !ttNS.HasText("待开始") || !ttNS.HasText("0/2") {
		t.Fatalf("无进行中项时应显示「待开始」与 0/2，画面=%q", ttNS.Texts())
	}
	if _, ok := ttNS.AccessByRole(ui.RoleButton, "继续"); ok {
		t.Fatalf("无进行中项时不应显示「继续」按钮")
	}
	assertCleanReactive(t, ttNS)

	if want := statewf.TodoCarryOnPrompt(false, "", 1); resolveTodoCarryOnPrompt(todoStepState{Idle: true}, 1) != want {
		t.Fatalf("干净收尾未完成项应返回 %q", want)
	}
	if want := statewf.TodoCarryOnPrompt(false, string(session.StopReasonInterrupted), 1); resolveTodoCarryOnPrompt(todoStepState{Idle: true, StopReason: session.StopReasonInterrupted}, 1) != want {
		t.Fatalf("中断态应返回 %q", want)
	}
}

func TestTodoTimelineAutoDerivationCachingAndZeroRebuild(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	planDet, _ := json.Marshal(workflow.PlanDetails{
		Title:  "API 限流与重试改造",
		Status: "approved",
	})
	todo1, _ := json.Marshal(workflow.TodoDetails{Todos: []workflow.TodoItem{
		{ID: "1", Content: "梳理路由", Status: workflow.TodoInProgress},
		{ID: "2", Content: "编写限流测试", Status: workflow.TodoPending},
	}})
	todo2, _ := json.Marshal(workflow.TodoDetails{Todos: []workflow.TodoItem{
		{ID: "1", Content: "梳理路由", Status: workflow.TodoCompleted},
		{ID: "extra", Content: "补充内存回退", Status: workflow.TodoCompleted},
		{ID: "2", Content: "编写限流测试", Status: workflow.TodoInProgress},
	}})
	writeIn, _ := json.Marshal(map[string]any{"path": "internal/api/rate_limit_test.go"})
	bashIn, _ := json.Marshal(map[string]any{"command": "go test ./internal/api/...", "description": "运行 12 个限流测试"})

	a := &state.App{
		CurrentID: "s-derive",
		Models:    []state.ComposerModel{{Id: "anthropic/claude", ModelID: "claude-sonnet-4", Name: "Claude Sonnet 4"}},
	}
	view := &state.SessionView{
		Id: "s-derive",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请帮我加限流", Done: true, CreatedAt: t0},
			{
				Id: 2, Seq: 1, ModelID: "claude-sonnet-4", Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "sp-1", Name: "submit_plan", Done: true, Details: planDet, FinishedAt: t0.Add(2 * time.Second)},
					{Id: "td-1", Name: "todo_write", Done: true, Details: todo1, FinishedAt: t0.Add(10 * time.Second)},
				},
			},
			{
				Id: 3, Seq: 2, ModelID: "claude-sonnet-4", Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "td-2", Name: "todo_write", Done: true, Details: todo2, FinishedAt: t0.Add(34 * time.Second)},
					{Id: "wr-1", Name: "write", Done: true, Input: writeIn, FinishedAt: t0.Add(40 * time.Second)},
					{Id: "sh-1", Name: "bash", Done: true, IsError: true, Input: bashIn, Result: "2 of 12 tests failed: window reset late\ndetail line", FinishedAt: t0.Add(45 * time.Second)},
				},
			},
		},
	}

	tl1 := ExtractSessionTodoTimelineCached(a, view)
	if tl1.PlanTitle != "API 限流与重试改造" {
		t.Fatalf("应优先取已批准 submit_plan 标题，实际=%q", tl1.PlanTitle)
	}
	if tl1.ModelID != "claude-sonnet-4" || tl1.ModelName != "Claude Sonnet 4" {
		t.Fatalf("应推导会话模型标识，实际 id=%q name=%q", tl1.ModelID, tl1.ModelName)
	}
	if got := tl1.StepMeta["1"].DurationSec; got != 24 {
		t.Fatalf("步骤 1 自动推导耗时应为 24s，实际=%ds", got)
	}
	if !tl1.StepMeta["extra"].AddedByAgent {
		t.Fatalf("首轮建表后新增的步骤 extra 应自动标记 AddedByAgent=true")
	}
	if tl1.StepMeta["1"].AddedByAgent {
		t.Fatalf("首轮已有步骤 1 不应标记 AddedByAgent")
	}
	subs := tl1.StepMeta["2"].Substeps
	if len(subs) != 2 || subs[0].Kind != "create" || subs[0].Target != "rate_limit_test.go" || subs[1].Kind != "test" {
		t.Fatalf("当前步应自动推导最近工具子活动痕迹，实际=%+v", subs)
	}
	if !strings.Contains(tl1.StepMeta["2"].Error, "2 of 12 tests failed") {
		t.Fatalf("应从失败工具调用自动推导紧凑错误摘要，实际=%q", tl1.StepMeta["2"].Error)
	}

	// 二次读取命中缓存签名，不重复构造。
	tl2 := ExtractSessionTodoTimelineCached(a, view)
	if tl2.Signature == "" || tl2.Signature != tl1.Signature {
		t.Fatalf("相同消息流应命中签名缓存：%q vs %q", tl1.Signature, tl2.Signature)
	}

	// 验证在运行期刷新 todo_write 不销毁重建整张卡片（用户手动收起后刷新数据仍保持收起态）。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.TodoOpen[view.UiKey()] = true
	view.Cancel = func() {}
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			BuildInlineTodoCard(a, nil, view, 640)
		})
	}, 640, 420)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("API 限流与重试改造") || !tt.HasText("由 Agent 新增") || !tt.HasText("2 条") {
		t.Fatalf("卡片应渲染推导出的标题、由 Agent 新增微标与子项计数芯片，画面=%q", tt.Texts())
	}
	if tt.HasText("创建 rate_limit_test.go") {
		t.Fatalf("#021/#008 进行中步骤子活动行默认应处于收起态，画面=%q", tt.Texts())
	}
	if err := tt.Click("编写限流测试 · 2 条"); err != nil {
		t.Fatalf("点击步骤 2 展开子活动行失败: %v", err)
	}
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("创建 rate_limit_test.go") {
		t.Fatalf("点击步骤 2 展开后应渲染推导出的子活动行，画面=%q", tt.Texts())
	}

	// 收起卡片，然后推进一次新的 todo_write 刷新：卡片不得重建重置为展开态！
	headBtn, ok := tt.AccessByRole(ui.RoleButton, "计划 · 3 步 2/3")
	if !ok {
		t.Fatalf("未找到顶栏按钮，画面=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: headBtn.Bounds.X + 40, Y: headBtn.Bounds.Y + 16})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if tt.HasText("梳理路由") {
		t.Fatal("收起后列表应隐藏")
	}

	todo3, _ := json.Marshal(workflow.TodoDetails{Todos: []workflow.TodoItem{
		{ID: "1", Content: "梳理路由", Status: workflow.TodoCompleted},
		{ID: "extra", Content: "补充内存回退", Status: workflow.TodoCompleted},
		{ID: "2", Content: "编写限流测试", Status: workflow.TodoInProgress},
		{ID: "3", Content: "收尾文档", Status: workflow.TodoPending},
	}})
	view.Messages[2].ToolCalls = append(view.Messages[2].ToolCalls, &state.ToolCallEntry{
		Id: "td-3", Name: "todo_write", Done: true, Details: todo3, FinishedAt: t0.Add(50 * time.Second),
	})
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	if !tt.HasText("4 步") || !tt.HasText("2/4") {
		t.Fatalf("刷新 todo_write 后顶栏步数与进度应增量更新至 4 步 2/4，画面=%q", tt.Texts())
	}
	if tt.HasText("梳理路由") || a.AgentRuntime.Workflow.TodoOpen[view.UiKey()] {
		t.Fatal("刷新 todo_write 时不应重建卡片或意外重置用户的折叠态")
	}
	assertCleanReactive(t, tt)
}

func TestTodoCardFloatingPopupAndEnvSlideAnimation(t *testing.T) {
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)
	a := &state.App{CurrentID: "s-wide-history"}
	a.AgentRuntime.Workflow.EnsureInit()
	view := &state.SessionView{
		Id: "s-wide-history",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "排查 8 智能体内存问题并补全 19 项核验", Done: true},
			{Id: 2, Seq: 1, Done: false},
		},
	}

	// 宽屏单栏（1280px）同时挂载旧浮卡槽与输入框正上方停靠槽：
	// 1. 无待办时均不渲染；
	// 2. 注入历史 todo_write（HasActiveUnifiedPlan == false，含 19 条子项）后仅在停靠槽默认收起呈现，右上角浮卡槽 0 渲染；
	// 3. 点击顶栏展开计划卡、再点击含 19 条子项的步骤并点「展开全部 19 条执行记录」，全部子项正常渲染不被裁切隐形。
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End), s.Background(p.Shell), s.Padding(16)).Children(func() {
				BuildFloatingTodoCard(a, nil, view, 1280, 760)
				ui.Box().Style(s.Width(760)).Children(func() {
					BuildInlineTodoCard(a, nil, view, 1280)
				})
			})
		})
	}, 1280, 760)

	tt.Frame()
	if tt.HasText("0/2") {
		t.Fatalf("无待办时不应渲染卡片")
	}

	substeps := make([]string, 0, 19)
	for i := 1; i <= 19; i++ {
		substeps = append(substeps, fmt.Sprintf("检查子项 #%02d 内存分配与边界", i))
	}
	det, _ := json.Marshal(workflow.TodoDetails{
		Goal: "历史 8 智能体排查清单",
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "收集全量 19 项运行指标", Status: workflow.TodoInProgress, Substeps: substeps},
			{ID: "2", Content: "输出最终复核结论", Status: workflow.TodoPending},
		},
	})
	view.Messages[1].ToolCalls = []*state.ToolCallEntry{{Id: "tc-1", Name: "todo_write", Done: true, Details: det}}
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	tt.Frame()

	if HasActiveUnifiedPlan(a, view, "") {
		t.Fatal("历史纯 todo_write 测试夹具应保持 HasActiveUnifiedPlan == false")
	}
	head, ok := tt.AccessByRole(ui.RoleButton, "计划 · 2 步 0/2 · 1 项待处理")
	if !ok {
		t.Fatalf("宽屏单栏历史 todo_write 应落位于底部停靠槽，画面=%q", tt.Texts())
	}
	if head.Bounds.Y < 400 {
		t.Fatalf("历史 todo_write 卡片应停靠在底部输入框上方而非右上角（期望 Y >= 400），实际=%+v", head.Bounds)
	}
	if tt.HasText("收集全量 19 项运行指标") {
		t.Fatalf("历史 todo_write 停靠卡默认应保持收起，画面=%q", tt.Texts())
	}

	// 展开外层卡片 -> 仍保持步骤子项默认收起 -> 点击步骤展开 -> 点击「展开全部 19 条执行记录」。
	tt.ClickAt(ui.Point{X: head.Bounds.X + 40, Y: head.Bounds.Y + head.Bounds.H/2})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("19 条") || tt.HasText("检查子项 #19 内存分配与边界") {
		t.Fatalf("展开卡片后应显示 19 条计数且子项默认收起，画面=%q", tt.Texts())
	}
	if err := tt.Click("收集全量 19 项运行指标 · 19 条"); err != nil {
		t.Fatalf("点击步骤展开 19 条子项失败：%v", err)
	}
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("检查子项 #19 内存分配与边界") || !tt.HasText("展开全部 19 条执行记录") {
		t.Fatalf("点击步骤后应呈现最新 3 条与展开全部按钮，画面=%q", tt.Texts())
	}
	if err := tt.Click("展开全部 19 条执行记录"); err != nil {
		t.Fatalf("点击展开全部 19 条执行记录失败：%v", err)
	}
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	firstRect, ok1 := tt.Find("检查子项 #01 内存分配与边界")
	lastRect, ok2 := tt.Find("检查子项 #19 内存分配与边界")
	if !ok1 || !ok2 || firstRect.H <= 0 || lastRect.H <= 0 {
		t.Fatalf("展开全部 19 条后首尾子项均应具备可见绘制几何（零裁切隐形）：ok1=%v r1=%+v ok2=%v r2=%+v", ok1, firstRect, ok2, lastRect)
	}
	assertCleanReactive(t, tt)
}

func TestTodoCardTranscriptPositionModeSwitch(t *testing.T) {
	p := theme.Compute(true, s.Hex("#e06c4d"), 0)
	items := []workflow.TodoItem{
		{ID: "1", Content: "完成调研", Status: workflow.TodoCompleted},
		{ID: "2", Content: "嵌入消息流末尾", Status: workflow.TodoInProgress},
	}
	view := makeTodoSessionView("s-pos", items, false, "", "")

	a := &state.App{CurrentID: "s-pos"}
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.TodoOpen[view.UiKey()] = true
	a.Prefs.TodoPosition = "transcript"
	ttCornerSkipped := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildFloatingTodoCard(a, nil, view, 960, 640)
				BuildDockedTodoCard(a, nil, view, 640)
				BuildInlineTodoCard(a, nil, view, 600)
			})
		})
	}, 960, 640)
	ttCornerSkipped.Frame()
	if ttCornerSkipped.HasText("1/2") || ttCornerSkipped.HasText("嵌入消息流末尾") {
		t.Fatalf("会话末尾模式下右上角/并排栏/输入框上方均不应渲染待办卡片，画面=%q", ttCornerSkipped.Texts())
	}
	assertCleanReactive(t, ttCornerSkipped)

	ttTranscript := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
				BuildTranscriptTodoCard(a, nil, view)
			})
		})
	}, 720, 420)
	ttTranscript.Frame()
	if !ttTranscript.HasText("计划") || !ttTranscript.HasText("1/2") || !ttTranscript.HasText("停在第 2 步") {
		t.Fatalf("会话末尾模式下 BuildTranscriptTodoCard 应渲染完整待办卡片，画面=%q", ttTranscript.Texts())
	}

	a.Prefs.TodoPosition = "corner"
	a.Signals.Notify(kit.DomainSettings)
	ttTranscript.Frame()
	if ttTranscript.HasText("1/2") {
		t.Fatalf("切回右上角模式后 BuildTranscriptTodoCard 不应再渲染，画面=%q", ttTranscript.Texts())
	}
	assertCleanReactive(t, ttTranscript)
}

// TestTodoCardIntegratedHooksChevronAndSwapStatus 验证批次 1 跨模块联动接线：
//  1. #010 统一 DropdownChevronDynamic 接到 Agent Plan 顶栏，正常态 150ms 平滑旋转、热切 ReduceMotion 单帧瞬切；
//  2. #011 新版 PlumeSwapText 接到 Agent Plan Footer 状态切词（glide=false），切换过程旧句冻结先滚出、新句后滚入零叠字，
//     ReduceMotion 下首帧瞬切到位，且全程零 StaticEffects/Untracked/OwnedWrites。
func TestTodoCardIntegratedHooksChevronAndSwapStatus(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	a := &state.App{CurrentID: "s-hooks"}
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.TodoOpen["s-hooks"] = true
	step1Items := []workflow.TodoItem{
		{ID: "1", Content: "收集依赖", ActiveForm: "正在收集依赖", Status: workflow.TodoInProgress},
		{ID: "2", Content: "运行门禁", ActiveForm: "正在运行门禁", Status: workflow.TodoPending},
	}
	view := makeTodoSessionView("s-hooks", step1Items, true, "", "")

	tt := ui.NewTester(func() {
		theme.ApplyContextWithFont(p, "")
		palMemo := ui.NewMemo(func() theme.Palette {
			_ = a.Signals.Watch(kit.DomainSettings)
			cur := p
			cur.Reduced = a.ReduceMotion()
			return cur
		})
		theme.Bind(palMemo)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
			BuildInlineTodoCard(a, nil, view, 640)
		})
	}, 640, 420)
	tt.Frame()
	tt.Frame()

	initFooterRect, ok := tt.Find("正在执行第 1 步")
	if !ok {
		t.Fatalf("初始运行第 1 步 Footer 应显示「正在执行第 1 步」，画面=%q", tt.Texts())
	}
	footerInkWeight := func(tester *ui.Tester, rect ui.Rect) int {
		img := tester.Image()
		b := img.Bounds()
		x0, y0 := max(b.Min.X, int(rect.X)-4), max(b.Min.Y, int(rect.Y)-6)
		x1, y1 := min(b.Max.X, int(rect.X+rect.W)+40), min(b.Max.Y, int(rect.Y+rect.H)+6)
		bgOff := img.PixOffset(max(b.Min.X, x1-2), max(b.Min.Y, y0))
		bgR, bgG, bgB := int(img.Pix[bgOff]), int(img.Pix[bgOff+1]), int(img.Pix[bgOff+2])
		absDiff := func(a, b int) int {
			if a >= b {
				return a - b
			}
			return b - a
		}
		sum := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				if d := absDiff(int(img.Pix[off]), bgR) + absDiff(int(img.Pix[off+1]), bgG) + absDiff(int(img.Pix[off+2]), bgB); d > 18 {
					sum += d
				}
			}
		}
		return sum
	}
	baseInk := footerInkWeight(tt, initFooterRect)
	if baseInk < 500 {
		t.Fatalf("初始 Footer 文本墨水强度异常偏低：baseInk=%d rect=%+v", baseInk, initFooterRect)
	}

	// 1. 触发 Footer 状态从「正在执行第 1 步」切换至「正在执行第 2 步」，校验 PlumeSwapText 错峰净滚出/滚入：
	// 旧句先经 70ms 退场淡尽，新句因 AfterExits:true 在旧句淡尽后才从 Opacity=0 滑入，
	// 因此在 T≈64..88ms 交接窗口必须观测到清晰的像素墨水低谷（< 20% 基准），杜绝新旧叠字。
	step2Det, _ := json.Marshal(workflow.TodoDetails{Todos: []workflow.TodoItem{
		{ID: "1", Content: "收集依赖", Status: workflow.TodoCompleted, DurationSec: 12},
		{ID: "2", Content: "运行门禁", ActiveForm: "正在运行门禁", Status: workflow.TodoInProgress},
	}})
	view.Messages[1].ToolCalls = append(view.Messages[1].ToolCalls, &state.ToolCallEntry{
		Id: "tc-todo-2", Name: "todo_write", Done: true, Details: step2Det,
	})
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()

	minMidInk := baseInk
	sawAnimating := false
	for step := 0; step < 30; step++ {
		if step > 0 {
			tt.Advance(8 * time.Millisecond)
		}
		if tt.Animating() {
			sawAnimating = true
		}
		if w := footerInkWeight(tt, initFooterRect); w < minMidInk {
			minMidInk = w
		}
	}
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if !sawAnimating {
		t.Fatal("正常动效下 Footer 状态切词应激活 PlumeSwapText 错峰动画")
	}
	if minMidInk > baseInk/5 {
		t.Fatalf("PlumeSwapText 交接窗口应出现旧句淡尽再新句入场的低墨水谷底（防叠字），baseInk=%d minMidInk=%d", baseInk, minMidInk)
	}
	finalInk := footerInkWeight(tt, initFooterRect)
	if finalInk < baseInk/2 {
		t.Fatalf("Footer 新状态词落定后应恢复清晰墨水，baseInk=%d finalInk=%d", baseInk, finalInk)
	}
	newFooterRect, ok := tt.Find("正在执行第 2 步")
	if !ok || math.Abs(float64(newFooterRect.Y-initFooterRect.Y)) > 2 {
		t.Fatalf("Footer 切词落定后应显示「正在执行第 2 步」且纵坐标稳定：init=%+v new=%+v", initFooterRect, newFooterRect)
	}

	// 2. 验证顶栏统一 DropdownChevronDynamic 在正常态平滑过渡，热切 ReduceMotion="on" 后点击展开/收起单帧瞬切。
	headBtn, ok := tt.AccessByRole(ui.RoleButton, "计划 · 2 步 1/2")
	if !ok {
		t.Fatalf("未找到顶栏折叠按钮，画面=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: headBtn.Bounds.X + 40, Y: headBtn.Bounds.Y + 16})
	tt.Advance(48 * time.Millisecond)
	if !tt.Animating() {
		t.Fatal("正常动效下点击 Agent Plan 顶栏收起 48ms 时应处于动画过渡中")
	}
	tt.Advance(260 * time.Millisecond)
	tt.Frame()

	a.Prefs.ReduceMotion = "on"
	a.Signals.Notify(kit.DomainSettings)
	tt.Frame()
	tt.ClickAt(ui.Point{X: headBtn.Bounds.X + 40, Y: headBtn.Bounds.Y + 16})
	tt.Frame()
	if !tt.HasText("正在执行第 2 步") {
		t.Fatalf("热切 ReduceMotion=on 后重新展开应单帧到位并显示 Footer 状态，画面=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)

	// 3. 验证 ReduceMotion 初始开启态下 Footer 状态切词首帧瞬切到位（无退场等待期）。
	pRed := theme.Compute(true, theme.AccentBlue, 0.5)
	pRed.Reduced = true
	aRed := &state.App{CurrentID: "s-hooks-red"}
	aRed.AgentRuntime.Workflow.EnsureInit()
	aRed.AgentRuntime.Workflow.TodoOpen["s-hooks-red"] = true
	aRed.Prefs.ReduceMotion = "on"
	vRed := makeTodoSessionView("s-hooks-red", step1Items, true, "", "")
	ttRed := ui.NewTester(func() {
		theme.ApplyContextWithFont(pRed, "")
		theme.With(pRed, func() {
			BuildInlineTodoCard(aRed, nil, vRed, 640)
		})
	}, 640, 420)
	ttRed.Frame()
	if !ttRed.HasText("正在执行第 1 步") {
		t.Fatalf("ReduceMotion 初始态应显示「正在执行第 1 步」，画面=%q", ttRed.Texts())
	}
	vRed.Cancel, vRed.LastStop = nil, &session.TurnStop{Reason: session.StopReasonAborted}
	aRed.Signals.Notify(kit.DomainChat)
	ttRed.Frame()
	if !ttRed.HasText("已暂停于第 1 步") || ttRed.HasText("正在执行第 1 步") {
		t.Fatalf("ReduceMotion 下 Footer 状态切词应单帧瞬切至「已暂停于第 1 步」，画面=%q", ttRed.Texts())
	}
	assertCleanReactive(t, ttRed)
}
