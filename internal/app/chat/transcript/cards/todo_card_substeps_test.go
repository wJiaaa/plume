// todo_card_substeps_test.go 高保真回归验证需求 #004 的 5 层根因修复：
// 单步并发派发 7 个多智能体 + 混排工具 0 漏采、并发前路状态更新签名实时刷新、
// 已完成步骤历史 Substeps 完整留存并支持 260ms 弹簧点击展开/收起、以及 Footer 单一描边暂停/继续控制钮。
package cards

import (
	"encoding/json"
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
	agentCalls := []*state.ToolCallEntry{
		{Id: "ag-1", Name: "task", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "router", "description": "实现路由限流中间件"})},
		{Id: "ag-2", Name: "mcp__plume__task", Done: true, DurationMs: 4200, Input: mustJSON(map[string]any{"subagent_type": "storage", "description": "实现令牌桶存储层"})},
		{Id: "ag-3", Name: "mcp__plume_direct__task", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "metrics", "description": "接入指标与监控上报"})},
		{Id: "ag-4", Name: "mcp__plume-direct__task", Done: false, Summary: "", PartialInput: `{"subagent_type":"config","description":"解析动态配额配置`},
		{Id: "ag-5", Name: "subagent", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "docs", "description": "补充 OpenAPI 限流文档"})},
		{Id: "ag-6", Name: "spawn_session", Done: true, DurationMs: 2100, Input: mustJSON(map[string]any{"title": "独立压测基准脚本"})},
		{Id: "ag-7", Name: "task", Done: false, Summary: "", Input: mustJSON(map[string]any{"subagent_type": "audit", "description": "审查并发锁与边界条件"})},
	}
	step2Tools := append([]*state.ToolCallEntry{
		{Id: "td-2", Name: "todo_write", Done: true, Details: todoStep2, FinishedAt: t0.Add(22 * time.Second)},
		{Id: "rd-2", Name: "read", Done: true, Input: mustJSON(map[string]any{"path": "internal/api/limiter.go"})},
	}, agentCalls...)
	step2Tools = append(step2Tools,
		&state.ToolCallEntry{Id: "tst-2", Name: "bash", Done: true, Input: mustJSON(map[string]any{"command": "go test ./internal/api/...", "description": "运行 12 项限流单测"})},
		&state.ToolCallEntry{Id: "src-2", Name: "grep", Done: true, Input: mustJSON(map[string]any{"pattern": "router.get", "path": "src"})},
	)

	a := &state.App{
		CurrentID: "s-seven",
		Models:    []state.ComposerModel{{Id: "anthropic/claude", ModelID: "claude-sonnet-4", Name: "Claude Sonnet 4"}},
	}
	view := &state.SessionView{
		Id:     "s-seven",
		Cancel: func() {},
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "为公共 API 加上分布式限流", Done: true, CreatedAt: t0},
			{
				Id: 2, Seq: 1, ModelID: "claude-sonnet-4", Done: true,
				ToolCalls: []*state.ToolCallEntry{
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

	// 3. UI 渲染与交互全链路校验：全量 10 条明细呈现、已完成步点击展开/收起、Footer 仅保留单一暂停/继续钮。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	stoppedID, carrySID, carryPrompt := "", "", ""
	host := &Host{
		StopSession:    func(id string) { stoppedID = id },
		CarryOnSession: func(id, prompt string) { carrySID, carryPrompt = id, prompt },
	}
	a.Prefs.TodoPosition = "transcript"

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12)).Children(func() {
				BuildTranscriptTodoCard(a, host, view)
			})
		})
	}, 620, 760)
	tt.Frame()
	tt.Frame()

	// #018/#021/#008：非 Draft 态计划卡默认收起；点击顶栏展开计划卡后，所有步骤子项默认同样收起并仅展示计数芯片，
	// 点击步骤 2 后平滑展开默认最新 3 条明细，再点击「展开全部 10 条」呈现全量明细。
	if tt.HasText("搜索 router.get") {
		t.Fatalf("非 Draft 运行态计划卡默认应处于收起态，画面=%q", tt.Texts())
	}
	if err := tt.Click("计划 · 3 步 1/3 · 1 项待处理"); err != nil {
		t.Fatalf("点击顶栏展开运行态计划卡失败: %v", err)
	}
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if tt.HasText("派发 @audit · 审查并发锁与边界条件") {
		t.Fatalf("#021/#008 展开计划卡后进行中步骤子项默认应保持收起，画面=%q", tt.Texts())
	}
	if !tt.HasText("10 条") || !tt.HasText("3 条") {
		t.Fatalf("步骤子项默认收起时行尾应展示子项计数芯片，画面=%q", tt.Texts())
	}
	if err := tt.Click("并行派发 7 个智能体编写各模块 · 10 条"); err != nil {
		t.Fatalf("点击步骤 2 展开子项明细失败: %v", err)
	}
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"派发 @audit · 审查并发锁与边界条件", "运行 12 项限流单测", "搜索 router.get", "展开全部 10 条执行记录", "3 条"} {
		if !tt.HasText(want) {
			t.Fatalf("展开步骤 2 后默认最新 3 条明细缺少 %q，画面=%q", want, tt.Texts())
		}
	}
	if tt.HasText("派发 @router · 实现路由限流中间件") {
		t.Fatalf("默认克制 3 条模式下不应直接铺开早期明细")
	}
	if err := tt.Click("展开全部 10 条执行记录"); err != nil {
		t.Fatalf("点击展开全部 10 条执行记录失败: %v", err)
	}
	tt.Frame()

	// 步骤 2 的全部 7 个智能体 + 混排工具明细全部清晰呈现在画面中。
	for _, want := range []string{
		"派发 @router · 实现路由限流中间件",
		"派发 @storage · 实现令牌桶存储层",
		"派发 @metrics · 接入指标与监控上报",
		"派发 @config · 解析动态配额配置",
		"派发 @docs · 补充 OpenAPI 限流文档",
		"派发 独立压测基准脚本",
		"派发 @audit · 审查并发锁与边界条件",
		"读取 limiter.go",
		"运行 12 项限流单测",
		"搜索 router.get",
		"3 条",
	} {
		if !tt.HasText(want) {
			t.Fatalf("步骤 2 全量执行明细缺少 %q，画面=%q", want, tt.Texts())
		}
	}

	// 已完成步骤 1 默认折叠，不占屏；点击后 260ms 弹簧平滑展开全部 3 条历史轨迹，再点击收起。
	if tt.HasText("读取 routes.go") {
		t.Fatal("已完成步骤 1 历史轨迹默认应折叠隐藏")
	}
	histBtn, ok := tt.AccessByRole(ui.RoleButton, "梳理公共路由与限流架构 · 3 条")
	if !ok {
		t.Fatalf("已完成步骤 1 应提供可点击展开历史轨迹按钮，画面=%q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: histBtn.Bounds.X + 40, Y: histBtn.Bounds.Y + histBtn.Bounds.H/2})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"读取 routes.go", "搜索 RegisterPublicRoute", "搜索 v1"} {
		if !tt.HasText(want) {
			t.Fatalf("点击展开已完成步骤 1 后应完整显示历史轨迹 %q，画面=%q", want, tt.Texts())
		}
	}
	// 再次点击平滑收起。
	tt.ClickAt(ui.Point{X: histBtn.Bounds.X + 40, Y: histBtn.Bounds.Y + histBtn.Bounds.H/2})
	tt.Advance(320 * time.Millisecond)
	tt.Frame()
	if tt.HasText("读取 routes.go") {
		t.Fatal("再次点击已完成步骤 1 后历史轨迹应收起卸载")
	}

	// 整张卡片运行态有且仅有 1 个「暂停」按钮（Footer 右侧），Header 与步骤行零重复。
	if cnt := countAccessButtonsByLabel(tt, "暂停"); cnt != 1 {
		t.Fatalf("整张卡片运行态应仅有 1 个 Footer 暂停按钮（消除 Header/步骤行重复），实际=%d", cnt)
	}
	if err := tt.Click("暂停"); err != nil {
		t.Fatalf("点击 Footer 暂停按钮失败: %v", err)
	}
	if stoppedID != "s-seven" {
		t.Fatalf("点击 Footer 暂停应触发 StopSession(s-seven)，实际=%q", stoppedID)
	}

	// 切换至暂停态：Footer 显示单一「继续」按钮并触发 CarryOnSession。
	view.Cancel = nil
	view.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	if cnt := countAccessButtonsByLabel(tt, "继续"); cnt != 1 {
		t.Fatalf("暂停态应仅有 1 个 Footer 继续按钮，实际=%d", cnt)
	}
	if err := tt.Click("继续"); err != nil {
		t.Fatalf("点击 Footer 继续按钮失败: %v", err)
	}
	if carrySID != "s-seven" || !strings.Contains(carryPrompt, "暂停") {
		t.Fatalf("点击 Footer 继续应发送暂停续跑指令，实际 sid=%q prompt=%q", carrySID, carryPrompt)
	}

	assertCleanReactive(t, tt)
}
