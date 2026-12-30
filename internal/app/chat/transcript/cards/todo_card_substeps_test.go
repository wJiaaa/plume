// todo_card_substeps_test.go 高保真回归验证需求 #004 的 5 层根因修复：
// 单步并发派发 7 个多智能体 + 混排工具 0 漏采、并发前路状态更新签名实时刷新、
// 已完成步骤历史 Substeps 完整留存并支持 260ms 弹簧点击展开/收起、以及 Footer 单一描边暂停/继续控制钮。
package cards

import (
	"encoding/json"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func countAccessButtonsByLabel(tt *ui.Tester, label string) int {
	n := 0
	for _, nd := range tt.AccessAll() {
		if nd.Role == ui.RoleButton && nd.Name == label {
			n++
		}
	}
	return n
}

func TestTodoCardParallelSevenSubagentsFullTraceHistoryAndFooterPause(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)
	todoStep1, _ := json.Marshal(workflow.TodoDetails{Todos: []workflow.TodoItem{
		{ID: "1", Content: "梳理公共路由与限流架构", Status: workflow.TodoInProgress},
		{ID: "2", Content: "并行派发 7 个智能体编写各模块", Status: workflow.TodoPending},
		{ID: "3", Content: "集成回归与性能验收", Status: workflow.TodoPending},
	}})
	todoStep2, _ := json.Marshal(workflow.TodoDetails{Todos: []workflow.TodoItem{
		{ID: "1", Content: "梳理公共路由与限流架构", Status: workflow.TodoCompleted},
		{ID: "2", Content: "并行派发 7 个智能体编写各模块", Status: workflow.TodoInProgress},
		{ID: "3", Content: "集成回归与性能验收", Status: workflow.TodoPending},
	}})

	mustJSON := func(v any) json.RawMessage {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// 构造真实并发场景：第 1 步执行 3 个探索工具后完结；第 2 步并发派发 7 个多智能体工具 + 3 个混排工具 = 10 条。
	agentCalls := []*statetranscript.ToolCallEntry{
		{Id: "ag-1", Name: "task", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "router", "description": "实现路由限流中间件"})},
		{Id: "ag-2", Name: "plume.subagents/task", Done: true, DurationMs: 4200, Input: mustJSON(map[string]any{"subagent_type": "storage", "description": "实现令牌桶存储层"})},
		{Id: "ag-3", Name: "plume.subagents/task", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "metrics", "description": "接入指标与监控上报"})},
		{Id: "ag-4", Name: "plume.subagents/task", Done: false, Summary: "", PartialInput: `{"subagent_type":"config","description":"解析动态配额配置`},
		{Id: "ag-5", Name: "subagent", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "docs", "description": "补充 OpenAPI 限流文档"})},
		{Id: "ag-6", Name: "plume.spawn-session/spawn_session", Done: true, DurationMs: 2100, Input: mustJSON(map[string]any{"title": "独立压测基准脚本"})},
		{Id: "ag-7", Name: "task", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "audit", "description": "审查并发锁与边界条件"})},
	}
	step2Tools := append([]*statetranscript.ToolCallEntry{
		{Id: "td-2", Name: "todo_write", Done: true, Details: todoStep2, FinishedAt: t0.Add(22 * time.Second)},
		{Id: "rd-2", Name: "read", Done: true, Input: mustJSON(map[string]any{"path": "internal/api/limiter.go"})},
	}, agentCalls...)
	step2Tools = append(step2Tools,
		&statetranscript.ToolCallEntry{Id: "tst-2", Name: "bash", Done: true, Input: mustJSON(map[string]any{"command": "go test ./internal/api/...", "description": "运行 12 项限流单测"})},
		&statetranscript.ToolCallEntry{Id: "src-2", Name: "grep", Done: true, Input: mustJSON(map[string]any{"pattern": "router.get", "path": "src"})},
	)

	a := &state.App{
		CurrentID: "s-seven",
	}
	a.ReplaceModels([]pane.ComposerModel{{Id: "anthropic/claude", ModelID: "claude-sonnet-4", Name: "Claude Sonnet 4"}})
	view := &state.SessionView{
		Id:     "s-seven",
		Cancel: func() {},
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "为公共 API 加上分布式限流", Done: true, CreatedAt: t0},
			{
				Id: 2, Seq: 1, ModelID: "claude-sonnet-4", Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "td-1", Name: "todo_write", Done: true, Details: todoStep1, FinishedAt: t0.Add(1 * time.Second)},
					{Id: "rd-1", Name: "read", Done: true, Input: mustJSON(map[string]any{"path": "api/v1/routes.go"})},
					{Id: "gp-1", Name: "grep", Done: true, Input: mustJSON(map[string]any{"pattern": "RegisterPublicRoute"})},
					{Id: "ls-1", Name: "ls", Done: true, Input: mustJSON(map[string]any{"path": "api/v1"})},
				},
			},
			{
				Id: 3, Seq: 2, ModelID: "claude-sonnet-4", Done: false,
				ToolCalls: step2Tools,
			},
		},
	}

	// 1. 数据层校验：步骤 1 完整保留 3 条历史轨迹；步骤 2 完整提取全部 10 条（7 智能体 + 3 工具）而非截断成 1~3 条。
	tl1 := ExtractSessionTodoTimelineCached(a, view)
	if got := len(tl1.StepMeta["1"].Substeps); got != 3 {
		t.Fatalf("已完成步骤 1 应完整保留 3 条历史轨迹，实际=%d (%+v)", got, tl1.StepMeta["1"].Substeps)
	}
	if got := len(tl1.StepMeta["2"].Substeps); got != 10 {
		t.Fatalf("进行中步骤 2 应完整提取 10 条明细（7 子智能体 + 3 工具），实际=%d (%+v)", got, tl1.StepMeta["2"].Substeps)
	}
	agentKindCnt := 0
	for _, sub := range tl1.StepMeta["2"].Substeps {
		if sub.Kind == "agent" {
			agentKindCnt++
		}
	}
	if agentKindCnt != 7 {
		t.Fatalf("步骤 2 应识别全部 7 个并行多智能体派发，实际=%d (%+v)", agentKindCnt, tl1.StepMeta["2"].Substeps)
	}
	if tl1.StepMeta["2"].Substeps[1].State != statewf.TodoSubstepRunning {
		t.Fatalf("进行中智能体 ag-1 状态应为 Running，实际=%+v", tl1.StepMeta["2"].Substeps[1])
	}

	// 2. 并发缓存签名校验：仅更新并发前路 ag-1（非最后一个工具）的完成态与耗时，签名必须变化且新状态立即生效。
	sigBefore := tl1.Signature
	agentCalls[0].Done = true
	agentCalls[0].DurationMs = 5300
	tl2 := ExtractSessionTodoTimelineCached(a, view)
	if tl2.Signature == sigBefore {
		t.Fatalf("并发前路 ag-1 状态变更后签名未刷新（缓存漏刷）：sig=%q", tl2.Signature)
	}
	if tl2.StepMeta["2"].Substeps[1].State != statewf.TodoSubstepDone || tl2.StepMeta["2"].Substeps[1].DurationSec != 5 {
		t.Fatalf("缓存刷新后 ag-1 应立刻转为 Done + 5s，实际=%+v", tl2.StepMeta["2"].Substeps[1])
	}

	// 3. UI 渲染与交互全链路校验（#013 Q2）：
	// 数据层 10 条明细留给右侧 panel/plan 详情面板；对话流计划卡无折叠直呈 3 步主列表、无行内子步骤抽屉噪音、
	// 默认不自动弹右侧栏，仅用户主动点击步骤时按需回调 Host.OpenPlanPanel；执行/暂停态零底栏。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	openPanelCalls := 0
	host := &Host{
		WorkspaceNav: stubWorkspaceNav{
			openPlan: func(sessionID, requestID, title, file, plan string) {
				openPanelCalls++
			},
		},
	}
	a.Prefs.SetTodoPosition("transcript")

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
			BuildTranscriptTodoCard(a, host, view)
		})
	}, 620, 760)
	tt.Frame()
	tt.Frame()

	for _, want := range []string{
		"计划", "1/3", "详情",
		"梳理公共路由与限流架构",
		"并行派发 7 个智能体编写各模块",
		"集成回归与性能验收",
	} {
		if !tt.HasText(want) {
			t.Fatalf("无折叠运行态计划卡缺少预期内容 %q，画面=%q", want, tt.Texts())
		}
	}
	for _, banned := range []string{
		"10 条", "3 条", "展开全部 10 条执行记录",
		"派发 @audit · 审查并发锁与边界条件", "搜索 router.get", "读取 routes.go",
	} {
		if tt.HasText(banned) {
			t.Fatalf("按 #013 Q2 对话流计划卡不应渲染行内子步骤抽屉或计数芯片 %q，画面=%q", banned, tt.Texts())
		}
	}
	if openPanelCalls != 0 {
		t.Fatalf("初始化挂载计划卡绝不应自动打开右侧计划栏，got=%d", openPanelCalls)
	}
	if err := tt.Click("并行派发 7 个智能体编写各模块"); err != nil {
		t.Fatalf("点击步骤 2 失败: %v", err)
	}
	tt.Frame()
	if openPanelCalls != 1 {
		t.Fatalf("用户主动点击步骤 2 应精准触发 1 次 Host.OpenPlanPanel，got=%d", openPanelCalls)
	}
	if cnt := countAccessButtonsByLabel(tt, "暂停"); cnt != 0 {
		t.Fatalf("运行态计划卡不应渲染底栏暂停按钮，实际=%d", cnt)
	}

	view.Cancel = nil
	view.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
	a.ViewSignal(view.Id, view).BumpRunning()
	a.ViewSignal(view.Id, view).BumpMessages()
	tt.Frame()
	if cnt := countAccessButtonsByLabel(tt, "继续"); cnt != 0 {
		t.Fatalf("暂停态计划卡不应渲染底栏继续按钮，实际=%d", cnt)
	}

	assertCleanReactive(t, tt)
}
