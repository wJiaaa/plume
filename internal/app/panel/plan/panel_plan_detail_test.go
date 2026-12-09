package plan

import (
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newTestUnifiedDraftApp(sid string) (*state.App, *state.PanelTab) {
	a := &state.App{}
	a.CurrentID = sid
	a.AgentRuntime.Workflow.EnsureInit()
	a.AgentRuntime.Workflow.Plans.LoadDraft(sid, "req-draft", &corewf.UnifiedPlan{
		PlanID:    "plan-006",
		SessionID: sid,
		Title:     "统一计划模式与节点详情联动",
		Goal:      "重构 Plan Mode 与 TodoList 为同一套全生命周期体验，并在右侧支持节点实时双向编辑",
		ModelName: "Claude Sonnet 4.6",
		Phase:     corewf.PhaseDraft,
		Steps: []corewf.PlanStep{
			{
				ID:             "step-1",
				Title:          "扩展计划面板右侧节点双向编辑视图",
				DetailMarkdown: "### 设计要点\n\n- 保持外层面板常驻，避免切换节点闪烁\n- 实时同步标题、详细说明、目标文件与批注",
				Files:          []string{"internal/app/panel/plan/entry.go", "internal/app/panel/plan/panel_plan_detail_draft.go"},
				Comments:       []string{"确保 ReduceMotion 下单帧瞬切"},
				Suggested:      true,
				State:          corewf.TodoPending,
			},
			{
				ID:             "step-2",
				Title:          "构建执行档案时间线与关联子智能体记录",
				DetailMarkdown: "聚合工具调用入参、输出、耗时及子智能体任务跳转入口。",
				Files:          []string{"internal/app/panel/plan/panel_plan_detail_exec.go"},
				State:          corewf.TodoPending,
			},
			{
				ID:             "step-3",
				Title:          "补全结构化完成报告与双主题回归测试",
				DetailMarkdown: "验证报告统计、文件跳转与点击步骤直达执行档案。",
				Files:          []string{"internal/app/panel/plan/panel_plan_detail_report.go"},
				State:          corewf.TodoPending,
			},
		},
	})
	tab := &state.PanelTab{
		Id:   10,
		Kind: state.PanelPlan,
		Plan: &statewf.PlanPanelState{SessionID: sid},
	}
	return a, tab
}

func savePNG2x(t *testing.T, dir, name string, img image.Image) {
	t.Helper()
	if dir == "" || img == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建截图文件失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("编码 PNG 失败: %v", err)
	}
}

func TestUnifiedPlanDraftBidirectionalEditAndActions(t *testing.T) {
	a, tab := newTestUnifiedDraftApp("sess-draft")
	plans := a.AgentRuntime.Workflow.Plans
	var openedFile string
	keepCnt, approveCnt := 0, 0
	host := &Host{
		OnOpenFile:     func(p string) { openedFile = p },
		OnKeepPlanning: func() { keepCnt++ },
		OnApprovePlan:  func() { approveCnt++ },
	}
	p := kit.PlumePalette(false, s.Hex("#339cff"), 0.5)
	m := locales.In("")

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			BuildPlanPane(a, host, tab)
		})
	}, 460, 860)
	tt.Frame()
	tt.Frame()

	// 验证草案首节点序位与 Suggested 徽标呈现。
	if !tt.HasText(m.PlanDetailStepCounter(1, 3)) || !tt.HasText(m.PlanNodeSuggestedBadge()) {
		t.Fatalf("草案节点详情应展示序位与 AI 建议徽标，画面=%q", tt.Texts())
	}

	// 1. 点击已有目标文件触发 Host.OnOpenFile。
	if err := tt.Click("internal/app/panel/plan/entry.go"); err != nil {
		t.Fatalf("点击目标文件失败: %v", err)
	}
	tt.Frame()
	if openedFile != "internal/app/panel/plan/entry.go" {
		t.Fatalf("期望打开 entry.go，got=%q", openedFile)
	}

	// 2. 在右侧实时编辑节点标题并同步回 Plans。
	if err := tt.Focus(m.PlanNodeTitlePlaceholder()); err != nil {
		t.Fatalf("聚焦节点标题框失败: %v", err)
	}
	tt.Type("·已修订")
	tt.Frame()
	step, _, ok := plans.SelectedStep("sess-draft")
	if !ok || !strings.Contains(step.Title, "·已修订") || !step.UserEdited {
		t.Fatalf("右侧修改标题应实时同步回 Plans 并标 UserEdited=true，got=%+v", step)
	}
	if !tt.HasText(m.PlanNodeEditedBadge()) {
		t.Fatalf("编辑后应显示「已编辑」轻徽标，画面=%q", tt.Texts())
	}

	// 3. 外部中栏改名反向同步到右侧输入框（再键入后缀直接证明输入框值已同步更新）。
	plans.RenameStep("sess-draft", "step-1", "中栏同步后的新标题")
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	if step, _, _ = plans.SelectedStep("sess-draft"); step.Title != "中栏同步后的新标题!" {
		t.Fatalf("外部 RenameStep 应双向同步至右侧标题输入框，got=%q", step.Title)
	}

	// 4. 在右侧多行编辑框实时补充详细设计说明，并切换 Markdown 预览。
	if err := tt.Focus(m.PlanNodeDesignPlaceholder()); err != nil {
		t.Fatalf("聚焦详细说明框失败: %v", err)
	}
	tt.Type("\n- 补充边界验收")
	tt.Frame()
	step, _, _ = plans.SelectedStep("sess-draft")
	if !strings.Contains(step.DetailMarkdown, "补充边界验收") {
		t.Fatalf("修改详细设计说明应实时写回 Plans，got=%q", step.DetailMarkdown)
	}
	if err := tt.Click(m.PlanNodeModePreview()); err != nil {
		t.Fatalf("切换预览模式失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("设计要点") {
		t.Fatalf("Markdown 预览应渲染设计要点，画面=%q", tt.Texts())
	}
	if err := tt.Click(m.PlanNodeModeEdit()); err != nil {
		t.Fatalf("切回编辑模式失败: %v", err)
	}
	tt.Frame()

	// 5. 添加目标文件与节点级批注实时写回 Plans。
	if err := tt.Focus(m.PlanNodeAddFilePlaceholder()); err != nil {
		t.Fatalf("聚焦添加目标文件框失败: %v", err)
	}
	tt.Type("internal/app/panel/plan/panel_plan_trace.go")
	tt.Frame()
	if err := tt.Click(m.PlanNodeAddFileButton()); err != nil {
		t.Fatalf("点击添加目标文件失败: %v", err)
	}
	tt.Frame()
	step, _, _ = plans.SelectedStep("sess-draft")
	if len(step.Files) != 3 || step.Files[2] != "internal/app/panel/plan/panel_plan_trace.go" {
		t.Fatalf("新增目标文件应写回 Plans，got=%v", step.Files)
	}

	if err := tt.Focus(m.PlanNodeAddCommentPlaceholder()); err != nil {
		t.Fatalf("聚焦添加批注框失败: %v", err)
	}
	tt.Type("需校验空路径与重复路径去重")
	tt.Frame()
	if err := tt.Click(m.PlanNodeAddCommentButton()); err != nil {
		t.Fatalf("点击添加批注失败: %v", err)
	}
	tt.Frame()
	step, _, _ = plans.SelectedStep("sess-draft")
	if len(step.Comments) != 2 || step.Comments[1] != "需校验空路径与重复路径去重" {
		t.Fatalf("新增节点批注应写回 Plans，got=%v", step.Comments)
	}

	// 6. 底部快捷动作按钮联动。
	if err := tt.Click(m.PlanDetailKeepPlanning()); err != nil {
		t.Fatalf("点击 Keep planning 失败: %v", err)
	}
	if err := tt.Click(m.PlanDetailApprovePlan()); err != nil {
		t.Fatalf("点击 Approve plan 失败: %v", err)
	}
	tt.Frame()
	if keepCnt != 1 || approveCnt != 1 {
		t.Fatalf("期望 KeepPlanning=1 ApprovePlan=1，got=%d/%d", keepCnt, approveCnt)
	}

	// 7. PhaseReviewing 锁定态呈现提示条。
	plans.BeginKeepPlanning("sess-draft", "补充安全检查")
	tt.Frame()
	if !tt.HasText(m.PlanNodeReviewingLockHint()) {
		t.Fatalf("Reviewing 态应展示锁定提示，画面=%q", tt.Texts())
	}

	assertNoReactiveIssues(t, tt)
}

func TestUnifiedPlanNodeSwitchSmoothTransitionAndReduceMotion(t *testing.T) {
	a, tab := newTestUnifiedDraftApp("sess-nav")
	plans := a.AgentRuntime.Workflow.Plans
	p := kit.PlumePalette(false, s.Hex("#339cff"), 0.5)
	m := locales.In("")

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			BuildPlanPane(a, &Host{}, tab)
		})
	}, 460, 760)
	tt.Frame()
	tt.Frame()

	// 点击下一节点：顶栏常驻、内容平滑切换至第 2 步。
	if err := tt.Click(m.PlanDetailNextStep()); err != nil {
		t.Fatalf("点击下一节点失败: %v", err)
	}
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(m.PlanDetailStepCounter(2, 3)) {
		t.Fatalf("切换至下一节点中帧应已呈现第 2 步内容，画面=%q", tt.Texts())
	}
	tt.Advance(240 * time.Millisecond)
	tt.Frame()

	// 切到计划总览，再点击步骤 3 切回节点详情。
	if err := tt.Click(m.PlanDetailTabOverview()); err != nil {
		t.Fatalf("切换计划总览失败: %v", err)
	}
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	if !tt.HasText(m.PlanDetailGoalHeading()) {
		t.Fatalf("计划总览应展示 Goal 标题，画面=%q", tt.Texts())
	}
	if err := tt.Click("补全结构化完成报告与双主题回归测试"); err != nil {
		t.Fatalf("在总览中点击步骤 3 失败: %v", err)
	}
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	if cur := plans.Get("sess-nav"); cur.SelectedStepID != "step-3" || cur.DetailTab != statewf.DetailTabNode {
		t.Fatalf("点击总览步骤应切入 DetailTabNode step-3，got tab=%s step=%s", cur.DetailTab, cur.SelectedStepID)
	}

	// 查看历史 Markdown 原文后再返回计划详情。
	if err := tt.Click(m.PlanDetailOpenRawMarkdown()); err != nil {
		t.Fatalf("点击查看计划原文失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.PlanDetailBackToUnified()) {
		t.Fatalf("切入原文视图后顶栏应提供返回计划详情按钮，画面=%q", tt.Texts())
	}
	if err := tt.Click(m.PlanDetailBackToUnified()); err != nil {
		t.Fatalf("点击返回计划详情失败: %v", err)
	}
	tt.Frame()

	// 开启 ReduceMotion 后切换上一节点应单帧瞬切无延迟。
	a.Prefs.ReduceMotion = "on"
	if err := tt.Click(m.PlanDetailPrevStep()); err != nil {
		t.Fatalf("ReduceMotion 下点击上一节点失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.PlanDetailStepCounter(2, 3)) {
		t.Fatalf("ReduceMotion 下应单帧切至第 2 步，画面=%q", tt.Texts())
	}

	assertNoReactiveIssues(t, tt)
}

func TestUnifiedPlanExecArchiveTraceSubagentsAndRetrySkip(t *testing.T) {
	sid := "sess-exec"
	a := &state.App{CurrentID: sid}
	a.AgentRuntime.Workflow.EnsureInit()

	// 构造真实会话消息流：todo_write 开启 step-2，伴随 read/test/agent 工具调用记录。
	todoIn, _ := json.Marshal(map[string]any{
		"todos": []corewf.TodoItem{
			{ID: "step-1", Content: "调研架构", Status: corewf.TodoCompleted},
			{ID: "step-2", Content: "实现并发限流器与测试", Status: corewf.TodoInProgress},
		},
	})
	bashIn, _ := json.Marshal(map[string]any{"command": "go test -race ./internal/api/limiter/...", "description": "运行限流器竞态测试"})
	agentIn, _ := json.Marshal(map[string]any{"subagent_type": "audit", "description": "审查锁边界与内存泄漏", "task_id": "sub-audit-7"})

	a.Views = map[string]*state.SessionView{
		sid: {
			Messages: []*state.ChatMessage{
				{
					ToolCalls: []*state.ToolCallEntry{
						{Id: "tw-1", Name: "todo_write", Input: todoIn, Done: true},
						{
							Id: "tc-edit", Name: "edit", Done: true, DurationMs: 640,
							DiffPath: "internal/api/limiter/bucket.go",
							Input:    json.RawMessage(`{"path":"internal/api/limiter/bucket.go","old_string":"cap := 10","new_string":"cap := 64"}`),
							Result:   "updated 1 hunk cleanly",
						},
						{
							Id: "tc-test", Name: "bash", Done: true, IsError: true, DurationMs: 2400,
							Input:  bashIn,
							Result: "FAIL TestTokenBucketBurst: expected 429 on 65th request, got 200",
						},
						{
							Id: "tc-agent", Name: "invoke_subagent", Done: true, DurationMs: 5200,
							Input:  agentIn,
							Result: "verified zero AB-BA lock inversions",
						},
					},
				},
			},
		},
	}

	plans := a.AgentRuntime.Workflow.Plans
	plans.SyncExecutionPlan(sid, &corewf.UnifiedPlan{
		PlanID:    "plan-exec",
		SessionID: sid,
		Goal:      "为公开 API 增加分布式限流保护",
		Phase:     corewf.PhaseRunning,
		Steps: []corewf.PlanStep{
			{ID: "step-1", Title: "调研架构", State: corewf.TodoCompleted, DurationSec: 18},
			{
				ID:             "step-2",
				Title:          "实现并发限流器与测试",
				DetailMarkdown: "采用令牌桶 + Redis Lua 原子扣减，并在高并发下通过 `-race`。",
				Comments:       []string{"429 响应必须携带 Retry-After 头"},
				Files:          []string{"internal/api/limiter/middleware.go"},
				State:          corewf.TodoFailed,
				AddedByAgent:   true,
				DurationSec:    34,
				Error:          "TestTokenBucketBurst failed: burst cap off-by-one under concurrent requests",
				Substeps:       []string{"Checked Redis Lua script syntax"},
			},
		},
	})
	plans.SelectStep(sid, "step-2")

	var retriedID, skippedID, openedFile, openedSubagent string
	host := &Host{
		OnOpenFile:     func(fp string) { openedFile = fp },
		OnRetryStep:    func(id string) { retriedID = id },
		OnSkipStep:     func(id string) { skippedID = id },
		OnOpenSubagent: func(id string) { openedSubagent = id },
	}
	tab := &state.PanelTab{Id: 11, Kind: state.PanelPlan, Plan: &statewf.PlanPanelState{SessionID: sid}}
	p := kit.PlumePalette(false, s.Hex("#339cff"), 0.5)
	m := locales.In("")

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			BuildPlanPane(a, host, tab)
		})
	}, 480, 1140)
	tt.Frame()
	tt.Frame()

	// 验证失败高亮区与内联 Retry / Skip 回调。
	if !tt.HasText("TestTokenBucketBurst failed") || !tt.HasText(m.PlanNodeAddedByAgentBadge()) {
		t.Fatalf("执行档案应展示失败报错与 AI 动态新增徽标，画面=%q", tt.Texts())
	}
	if err := tt.Click(m.PlanNodeRetryButton()); err != nil {
		t.Fatalf("点击重试失败: %v", err)
	}
	if err := tt.Click(m.PlanNodeSkipButton()); err != nil {
		t.Fatalf("点击跳过失败: %v", err)
	}
	tt.Frame()
	if retriedID != "step-2" || skippedID != "step-2" {
		t.Fatalf("Retry/Skip 应传递 step-2，got retry=%q skip=%q", retriedID, skippedID)
	}

	// 展开原始设计说明。
	if err := tt.Click(m.PlanNodeDesignSummaryToggle()); err != nil {
		t.Fatalf("展开原始设计说明失败: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("429 响应必须携带 Retry-After 头") {
		t.Fatalf("展开设计说明后应展示节点批注，画面=%q", tt.Texts())
	}

	// 点击工具调用时间线中第一条展开入参/输出。
	if err := tt.Click("bucket.go"); err != nil {
		t.Fatalf("点击工具调用行展开失败: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("updated 1 hunk cleanly") {
		t.Fatalf("展开工具调用时间线后应展示完整输出，画面=%q", tt.Texts())
	}

	// 展开原始设计说明与工具调用后页面高度增长，先收起原始设计说明并滚动底部后再点击涉及文件与子智能体。
	if err := tt.Click(m.PlanNodeDesignSummaryToggle()); err != nil {
		t.Fatalf("收起原始设计说明失败: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("bucket.go"); err != nil {
		t.Fatalf("收起工具调用详情失败: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	tt.Frame()

	// 点击涉及文件与关联子智能体跳转。
	if err := tt.Click("internal/api/limiter/middleware.go"); err != nil {
		t.Fatalf("点击涉及文件失败: %v", err)
	}
	if err := tt.Click(m.PlanNodeOpenSubagent()); err != nil {
		t.Fatalf("点击关联子智能体查看按钮失败: %v", err)
	}
	tt.Frame()
	if openedFile != "internal/api/limiter/middleware.go" {
		t.Fatalf("点击涉及文件应回调 OnOpenFile，got=%q", openedFile)
	}
	if openedSubagent != "sub-audit-7" {
		t.Fatalf("点击子智能体应回调 OnOpenSubagent(sub-audit-7)，got=%q", openedSubagent)
	}

	// 验证回调为 nil 时 Retry/Skip 按钮优雅隐藏。
	ttNil := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			BuildPlanPane(a, &Host{}, tab)
		})
	}, 460, 760)
	ttNil.Frame()
	if ttNil.HasText(m.PlanNodeRetryButton()) || ttNil.HasText(m.PlanNodeSkipButton()) {
		t.Fatalf("Host 回调为 nil 时应隐藏 Retry/Skip 按钮")
	}

	assertNoReactiveIssues(t, tt)
	assertNoReactiveIssues(t, ttNil)
}

func TestUnifiedPlanReportViewAndCrossLink(t *testing.T) {
	sid := "sess-done"
	a := &state.App{CurrentID: sid}
	a.AgentRuntime.Workflow.EnsureInit()
	plans := a.AgentRuntime.Workflow.Plans
	plans.SyncExecutionPlan(sid, &corewf.UnifiedPlan{
		PlanID:    "plan-done",
		SessionID: sid,
		Goal:      "交付统一计划模式双栏联动与完成报告",
		Phase:     corewf.PhaseDone,
		Steps: []corewf.PlanStep{
			{ID: "s1", Title: "重构统一状态底座", State: corewf.TodoCompleted, DurationSec: 42, Substeps: []string{"Edited unified_plan_store.go", "Tested internal/app/state/workflow"}},
			{ID: "s2", Title: "演进右侧节点详情与双向编辑", State: corewf.TodoCompleted, DurationSec: 65, Files: []string{"internal/app/panel/plan/panel_plan_detail_draft.go"}, Substeps: []string{"Created panel_plan_detail_draft.go"}},
			{ID: "s3", Title: "清理旧版实验开关", State: corewf.TodoSkipped},
		},
		Report: &corewf.PlanReport{
			Summary:          "已完整打通计划草案双向编辑、执行期工具调用档案与收口报告三态闭环，零重建零闪烁。",
			Highlights:       []string{"右侧常驻导航顶栏搭配纯 GPU 4px 淡切过渡", "草案态标题/详案/文件/批注实时回写 UnifiedPlanManager", "执行档案自动聚合消息流工具入参输出与子智能体"},
			FilesChanged:     []string{"internal/app/panel/plan/entry.go", "internal/app/panel/plan/panel_plan_detail_report.go"},
			Verification:     "go test -race ./internal/app/panel/plan/... 全部通过，mygo vet 与 6 项静态门禁 0 违规。",
			TotalDurationSec: 107,
			CompletedCount:   2,
			SkippedCount:     1,
		},
	})
	plans.OpenReportView(sid)

	var openedFile string
	host := &Host{OnOpenFile: func(fp string) { openedFile = fp }}
	tab := &state.PanelTab{Id: 12, Kind: state.PanelPlan, Plan: &statewf.PlanPanelState{SessionID: sid}}
	p := kit.PlumePalette(false, s.Hex("#339cff"), 0.5)

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			BuildPlanPane(a, host, tab)
		})
	}, 480, 920)
	tt.Frame()
	tt.Frame()

	for _, want := range []string{
		"1m 47s",
		"已完整打通计划草案双向编辑",
		"go test -race ./internal/app/panel/plan/...",
		"右侧常驻导航顶栏搭配纯 GPU 4px 淡切过渡",
	} {
		if !tt.HasText(want) {
			t.Fatalf("完成报告视图缺少关键内容 %q，画面=%q", want, tt.Texts())
		}
	}

	// 点击报告改动文件回调 OnOpenFile。
	if err := tt.Click("internal/app/panel/plan/entry.go"); err != nil {
		t.Fatalf("点击报告改动文件失败: %v", err)
	}
	tt.Frame()
	if openedFile != "internal/app/panel/plan/entry.go" {
		t.Fatalf("点击报告改动文件应触发 OnOpenFile，got=%q", openedFile)
	}

	// 点击报告内步骤清单项平滑切入该节点执行档案。
	if err := tt.Click("演进右侧节点详情与双向编辑"); err != nil {
		t.Fatalf("点击报告步骤项失败: %v", err)
	}
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	if cur := plans.Get(sid); cur.DetailTab != statewf.DetailTabNode || cur.SelectedStepID != "s2" {
		t.Fatalf("点击报告内步骤应切入 DetailTabNode s2，got tab=%s step=%s", cur.DetailTab, cur.SelectedStepID)
	}

	assertNoReactiveIssues(t, tt)
}

func TestUnifiedPlanReactiveThemeSwitchZeroRebuild(t *testing.T) {
	a, tab := newTestUnifiedDraftApp("sess-theme")
	light := kit.PlumePalette(false, s.Hex("#339cff"), 0.5)
	dark := kit.PlumePalette(true, s.Hex("#339cff"), 0.5)
	palSig := ui.NewSignal(light)
	m := locales.In("")

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.Color(func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildPlanPane(a, &Host{}, tab)
	}, 460, 820)
	tt.Frame()
	tt.Frame()

	// 聚焦标题框并输入文本，随后实时热切换至深色主题，验证零重建、焦点保留且无响应式告警。
	if err := tt.Focus(m.PlanNodeTitlePlaceholder()); err != nil {
		t.Fatalf("聚焦节点标题框失败: %v", err)
	}
	palSig.Set(dark)
	tt.Frame()
	tt.Type("·深色保留焦点")
	tt.Frame()

	step, _, ok := a.AgentRuntime.Workflow.Plans.SelectedStep("sess-theme")
	if !ok || !strings.Contains(step.Title, "·深色保留焦点") {
		t.Fatalf("热切换主题后标题输入框应保持焦点零重建，got=%q", step.Title)
	}
	assertNoReactiveIssues(t, tt)
}

func TestUnifiedPlanVisual2xPNG(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_PLAN_DETAIL_PNG_DIR"))
	if outDir == "" {
		return
	}
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		p := kit.PlumePalette(tc.dark, s.Hex("#339cff"), 0.5)
		m := locales.In("")

		// 1. Draft 节点双向编辑态 + 切换中帧
		aDraft, tabDraft := newTestUnifiedDraftApp("vis-draft-" + tc.name)
		hostDraft := &Host{OnOpenFile: func(string) {}, OnKeepPlanning: func() {}, OnApprovePlan: func() {}}
		ttDraft := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			theme.With(p, func() {
				BuildPlanPane(aDraft, hostDraft, tabDraft)
			})
		}, 460, 820)
		ttDraft.SetScale(2)
		ttDraft.Frame()
		ttDraft.Frame()
		savePNG2x(t, outDir, "draft_edit_"+tc.name+".png", ttDraft.Image())

		// 切换至第 2 节点抓取 60ms 微位移过渡中帧
		_ = ttDraft.Click(m.PlanDetailNextStep())
		ttDraft.Advance(60 * time.Millisecond)
		ttDraft.Frame()
		savePNG2x(t, outDir, "switch_midframe_"+tc.name+".png", ttDraft.Image())

		// 2. Running/Failed 节点执行档案态
		sidExec := "vis-exec-" + tc.name
		aExec := &state.App{CurrentID: sidExec}
		aExec.AgentRuntime.Workflow.EnsureInit()
		todoIn, _ := json.Marshal(map[string]any{"todos": []corewf.TodoItem{{ID: "s2", Content: "实现并发限流器与竞态测试", Status: corewf.TodoInProgress}}})
		aExec.Views = map[string]*state.SessionView{
			sidExec: {
				Messages: []*state.ChatMessage{{
					ToolCalls: []*state.ToolCallEntry{
						{Id: "tw", Name: "todo_write", Input: todoIn, Done: true},
						{Id: "t1", Name: "edit", Done: true, DurationMs: 520, DiffPath: "internal/api/limiter/bucket.go", Input: json.RawMessage(`{"path":"internal/api/limiter/bucket.go","lines":"42-68"}`), Result: "applied 1 hunk cleanly"},
						{Id: "t2", Name: "bash", Done: true, IsError: true, DurationMs: 2100, Input: json.RawMessage(`{"command":"go test -race ./internal/api/limiter/..."}`), Result: "FAIL TestTokenBucketBurst: expected 429 on 65th request, got 200"},
						{Id: "t3", Name: "invoke_subagent", Done: true, DurationMs: 4800, Input: json.RawMessage(`{"subagent_type":"audit","description":"核查并发锁边界与内存回收","task_id":"sub-7"}`), Result: "0 deadlocks found"},
					},
				}},
			},
		}
		aExec.AgentRuntime.Workflow.Plans.SyncExecutionPlan(sidExec, &corewf.UnifiedPlan{
			PlanID: "p-exec", SessionID: sidExec, Goal: "为公开 API 增加分布式限流保护", Phase: corewf.PhaseRunning,
			Steps: []corewf.PlanStep{
				{ID: "s1", Title: "梳理网关路由与限流配置项", State: corewf.TodoCompleted, DurationSec: 18},
				{
					ID: "s2", Title: "实现并发限流器与竞态测试", State: corewf.TodoFailed, AddedByAgent: true, DurationSec: 34,
					DetailMarkdown: "采用令牌桶 + Lua 原子扣减，高并发压测 0 竞态。",
					Files:          []string{"internal/api/limiter/middleware.go"},
					Error:          "TestTokenBucketBurst failed: burst cap off-by-one under 64 concurrent goroutines",
				},
			},
		})
		aExec.AgentRuntime.Workflow.Plans.SelectStep(sidExec, "s2")
		hostExec := &Host{OnOpenFile: func(string) {}, OnRetryStep: func(string) {}, OnSkipStep: func(string) {}, OnOpenSubagent: func(string) {}}
		tabExec := &state.PanelTab{Id: 20, Kind: state.PanelPlan, Plan: &statewf.PlanPanelState{SessionID: sidExec}}
		ttExec := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			theme.With(p, func() {
				BuildPlanPane(aExec, hostExec, tabExec)
			})
		}, 460, 880)
		ttExec.SetScale(2)
		ttExec.Frame()
		ttExec.Frame()
		savePNG2x(t, outDir, "exec_failed_"+tc.name+".png", ttExec.Image())

		// 3. Done 完整完成报告态
		sidRep := "vis-report-" + tc.name
		aRep := &state.App{CurrentID: sidRep}
		aRep.AgentRuntime.Workflow.EnsureInit()
		aRep.AgentRuntime.Workflow.Plans.SyncExecutionPlan(sidRep, &corewf.UnifiedPlan{
			PlanID: "p-rep", SessionID: sidRep, Goal: "交付统一计划模式双栏联动与完整完成报告", Phase: corewf.PhaseDone,
			Steps: []corewf.PlanStep{
				{ID: "s1", Title: "统一状态底座与双向选中信号", State: corewf.TodoCompleted, DurationSec: 42, Substeps: []string{"Edited unified_plan_store.go", "Ran go test -race"}},
				{ID: "s2", Title: "右侧节点详情双向编辑与执行档案", State: corewf.TodoCompleted, DurationSec: 65, Substeps: []string{"Created panel_plan_detail_draft.go", "Created panel_plan_detail_exec.go"}},
				{ID: "s3", Title: "清理旧版只读开关", State: corewf.TodoSkipped},
			},
			Report: &corewf.PlanReport{
				Summary:          "已完整打通计划草案双向编辑、执行期工具调用档案与结构化完成报告三态闭环，切换流畅零闪烁。",
				Highlights:       []string{"右侧常驻导航顶栏 + 纯 GPU 4px 淡切过渡", "草案态标题/设计说明/目标文件/批注实时回写 UnifiedPlanManager", "完成报告支持点击任意步骤直达节点执行档案"},
				FilesChanged:     []string{"internal/app/panel/plan/entry.go", "internal/app/panel/plan/panel_plan_detail_draft.go", "internal/app/panel/plan/panel_plan_detail_report.go"},
				Verification:     "go test -race ./internal/app/panel/plan/... 全部通过，6 项静态门禁 0 违规。",
				TotalDurationSec: 107, CompletedCount: 2, SkippedCount: 1,
			},
		})
		aRep.AgentRuntime.Workflow.Plans.OpenReportView(sidRep)
		tabRep := &state.PanelTab{Id: 21, Kind: state.PanelPlan, Plan: &statewf.PlanPanelState{SessionID: sidRep}}
		ttRep := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			theme.With(p, func() {
				BuildPlanPane(aRep, hostExec, tabRep)
			})
		}, 460, 860)
		ttRep.SetScale(2)
		ttRep.Frame()
		ttRep.Frame()
		savePNG2x(t, outDir, "report_done_"+tc.name+".png", ttRep.Image())
	}
}
