// todo_card_010_regression_test.go 回归验证需求 #010-B/C/D 全三项极简减法规格：
//  1. #010-B：UnifiedPlan 进入 PhaseDone（即使携带完整 PlanReport）及纯 todo_write 全完成时，
//     计划卡平滑退场消失且绝不渲染灰底总报告/绿框验证结论/查看完整报告，同时底部停靠槽高度（dockH）严格归 0；
//  2. #010-C：Running/Paused 执行态完全不渲染底栏（无「正在执行第」「暂停」「继续」），Draft 态保留三操作；
//  3. #010-D：点击步骤仅原地展开/折叠子项明细（或草案态编辑），卡片 Host 已移除右侧计划栏联动，绝不打开右侧计划栏。
package cards

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/tokens/theme"
)

func TestRequirement010PlanDoneAutoHidesZeroDockHeightAndNoRightPanelLink(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	sid := "s-010-unified"
	a := &state.App{CurrentID: sid}
	a.AgentRuntime.Workflow.EnsureInit()
	plans := a.AgentRuntime.Workflow.Plans

	view := &state.SessionView{
		Id:     sid,
		Cancel: func() {},
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "极简计划卡片改造", Done: true},
			{Id: 2, Seq: 1, Text: "按计划推进。", Done: false},
		},
	}

	host := &Host{}

	// 1. 挂载模拟底部 composer-stack（s.Gap(8) + 停靠计划槽 + 固定 64px 输入框盒），监测 dockH 真实变化。
	var dockEl ui.Element
	const composerBaseH float32 = 64

	draft := &workflow.UnifiedPlan{
		PlanID: "plan-010",
		Title:  "需求 010 计划极简减法",
		Goal:   "去总报告、去执行底栏、去右侧栏联动",
		Phase:  workflow.PhaseDraft,
		Steps: []workflow.PlanStep{
			{ID: "s1", Title: "删除总报告与绿框验证结论", State: workflow.TodoPending},
			{ID: "s2", Title: "取消执行态底栏与右侧联动", State: workflow.TodoPending},
		},
	}
	plans.LoadDraft(sid, "req-010", draft)

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(12), s.Gap(12)).Children(func() {
				BuildTranscriptTodoCard(a, host, view)
				ui.Spacer()
				ui.Column().Key("mock-composer-dock").Ref(&dockEl).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					BuildDockedComposerPlanLive(a, host, view)
					ui.Box().Key("mock-composer-box").Style(s.Width(s.Fill), s.Height(composerBaseH), s.Background(p.Float))
				})
			})
		})
	}, 640, 680)
	tt.Frame()
	tt.Frame()

	// Draft 态：对话流中展示草案卡，保留添加步骤/继续规划/批准执行，底部停靠槽 0 占位（dockH == 64）。
	for _, want := range []string{"添加步骤", "继续规划", "批准执行"} {
		if !tt.HasText(want) {
			t.Fatalf("Draft 态缺少操作按钮 %q，画面=%q", want, tt.Texts())
		}
	}
	if h := dockEl.Bounds().H; math.Abs(float64(h-composerBaseH)) > 0.5 {
		t.Fatalf("Draft 态底部停靠槽不应占位（期望 dockH=%.1f），实际=%.1f", composerBaseH, h)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "查看节点详情: 删除总报告与绿框验证结论"); ok {
		t.Fatal("Draft 态不应渲染右侧详情联动按钮")
	}

	// 2. 进入 Running 态（含步骤子项）：落入底部停靠槽、默认收起、无执行态底栏；展开并点击步骤仅原地展开/收起子项。
	plans.SyncExecutionPlan(sid, &workflow.UnifiedPlan{
		PlanID: "plan-010",
		Title:  draft.Title,
		Goal:   draft.Goal,
		Phase:  workflow.PhaseRunning,
		Steps: []workflow.PlanStep{
			{
				ID: "s1", Title: "删除总报告与绿框验证结论", State: workflow.TodoCompleted, DurationSec: 15,
				Substeps: []string{"Edited plan_card.go", "Deleted plan_report.go"},
			},
			{
				ID: "s2", Title: "取消执行态底栏与右侧联动", State: workflow.TodoInProgress,
				Substeps: []string{"Edited plan_footer.go"},
			},
		},
	})
	a.Signals.Notify(kit.DomainChat, kit.DomainOverlays)
	tt.Frame()
	tt.Frame()

	dockRunningCollapsedH := dockEl.Bounds().H
	if dockRunningCollapsedH <= composerBaseH+20 {
		t.Fatalf("Running 态停靠计划卡应正常渲染于底部停靠槽，dockH=%.1f", dockRunningCollapsedH)
	}
	if err := tt.Click("计划 · 2 步 1/2"); err != nil {
		t.Fatalf("点击底部停靠计划卡顶栏展开失败: %v (texts=%q)", err, tt.Texts())
	}
	tt.Advance(320 * time.Millisecond)
	tt.Frame()

	for _, banned := range []string{"正在执行第", "已暂停于第", "暂停", "继续", "添加步骤", "继续规划", "批准执行"} {
		if tt.HasText(banned) {
			t.Fatalf("Running 态绝不应渲染执行底栏或 Draft 按钮 %q，画面=%q", banned, tt.Texts())
		}
	}

	// 点击步骤 1：原地展开子项，不触及任何右侧面板状态。
	if err := tt.Click("删除总报告与绿框验证结论 · 2 条"); err != nil {
		t.Fatalf("点击步骤 1 展开子项失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Deleted plan_report.go") {
		t.Fatalf("点击步骤 1 后应原地展开子项明细，画面=%q", tt.Texts())
	}
	if a.Panels.PanelOpen || a.FindPanelTabByKind(state.PanelPlan) != nil {
		t.Fatalf("点击计划步骤展开子项绝不应打开右侧计划栏：open=%v tab=%+v",
			a.Panels.PanelOpen, a.FindPanelTabByKind(state.PanelPlan))
	}

	// 再次点击步骤 1：原地收起子项，仍绝不打开右侧计划栏。
	if err := tt.Click("删除总报告与绿框验证结论 · 2 条"); err != nil {
		t.Fatalf("再次点击步骤 1 收起子项失败: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if tt.HasText("Deleted plan_report.go") {
		t.Fatalf("再次点击步骤 1 后子项应平滑收起，画面=%q", tt.Texts())
	}
	if a.Panels.PanelOpen || a.FindPanelTabByKind(state.PanelPlan) != nil {
		t.Fatalf("点击计划步骤收起子项绝不应打开右侧计划栏：open=%v tab=%+v",
			a.Panels.PanelOpen, a.FindPanelTabByKind(state.PanelPlan))
	}

	// 3. 切入 Paused 态：同样无执行态底栏。
	plans.SetPhase(sid, workflow.PhasePaused)
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	for _, banned := range []string{"已暂停于第", "继续"} {
		if tt.HasText(banned) {
			t.Fatalf("Paused 态绝不应渲染执行底栏 %q，画面=%q", banned, tt.Texts())
		}
	}
	for _, btnLbl := range []string{"暂停", "继续"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, btnLbl); ok {
			t.Fatalf("Paused 态绝不应渲染执行底栏 %q 按钮", btnLbl)
		}
	}

	// 4. 进入 PhaseDone 且携带完整 PlanReport：计划卡平滑退场彻底消失，绝不渲染总报告/验证结论/查看完整报告，dockH 精准归 64.0px！
	plans.SyncExecutionPlan(sid, &workflow.UnifiedPlan{
		PlanID: "plan-010",
		Title:  draft.Title,
		Goal:   draft.Goal,
		Phase:  workflow.PhaseDone,
		Steps: []workflow.PlanStep{
			{ID: "s1", Title: "删除总报告与绿框验证结论", State: workflow.TodoCompleted, DurationSec: 15},
			{ID: "s2", Title: "取消执行态底栏与右侧联动", State: workflow.TodoCompleted, DurationSec: 18},
		},
		Report: &workflow.PlanReport{
			Summary:          "全部计划步骤已完成并验证通过。",
			Highlights:       []string{"移除灰底总报告与验证结论框"},
			FilesChanged:     []string{"plan_card.go"},
			Verification:     "go test -race 全绿",
			TotalDurationSec: 33,
			CompletedCount:   2,
		},
	})
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	if ShouldEmbedPlanInTranscript(a, view, sid) || HasDockedComposerPlan(a, view, sid) || HasVisiblePlanCard(a, view, sid) {
		t.Fatal("PhaseDone 后 ShouldEmbedPlanInTranscript / HasDockedComposerPlan / HasVisiblePlanCard 必须全部为 false")
	}
	tt.Advance(260 * time.Millisecond)
	tt.Frame()

	for _, banned := range []string{
		"去总报告、去执行底栏、去右侧栏联动", "删除总报告与绿框验证结论",
		"全部计划步骤已完成并验证通过。", "验证结论", "核心产出", "查看完整报告", "go test -race 全绿",
	} {
		if tt.HasText(banned) {
			t.Fatalf("PhaseDone 后计划卡片与总报告必须全部消失，不应残留 %q，画面=%q", banned, tt.Texts())
		}
	}
	if dockDoneH := dockEl.Bounds().H; math.Abs(float64(dockDoneH-composerBaseH)) > 0.5 {
		t.Fatalf("PhaseDone 退场完成后底部停靠区高度必须精准回落到纯输入框 %.1f（零空白占位/零多余 gap），实际=%.1f",
			composerBaseH, dockDoneH)
	}
	if a.Panels.PanelOpen || a.FindPanelTabByKind(state.PanelPlan) != nil {
		t.Fatalf("全流程绝不应打开右侧计划栏：open=%v tab=%+v",
			a.Panels.PanelOpen, a.FindPanelTabByKind(state.PanelPlan))
	}
	assertCleanReactive(t, tt)
}

func TestRequirement010LegacyTodoWriteAllDoneHidesAndZeroesDockHeight(t *testing.T) {
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	sid := "s-010-legacy"
	a := &state.App{CurrentID: sid}
	a.AgentRuntime.Workflow.EnsureInit()

	runDet, _ := json.Marshal(workflow.TodoDetails{
		Goal: "纯 todo_write 完成态自动隐藏测试",
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "步骤一已完成", Status: workflow.TodoCompleted},
			{ID: "2", Content: "步骤二进行中", Status: workflow.TodoInProgress},
		},
	})
	view := &state.SessionView{
		Id:     sid,
		Cancel: func() {},
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请跑纯 todo_write", Done: true},
			{
				Id: 2, Seq: 1, Done: false,
				ToolCalls: []*state.ToolCallEntry{{Id: "td-1", Name: "todo_write", Done: true, Details: runDet}},
			},
		},
	}

	var dockEl ui.Element
	const composerBaseH float32 = 60
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Justify(s.End), s.Padding(12)).Children(func() {
				ui.Column().Key("legacy-composer-dock").Ref(&dockEl).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					BuildInlineTodoCard(a, nil, view, 860)
					ui.Box().Style(s.Width(s.Fill), s.Height(composerBaseH), s.Background(p.Float))
				})
			})
		})
	}, 860, 480)
	tt.Frame()
	tt.Frame()

	if dockEl.Bounds().H <= composerBaseH+20 {
		t.Fatalf("未完成纯 todo_write 应渲染于底部停靠区，dockH=%.1f", dockEl.Bounds().H)
	}

	// 全部 todo_write 步骤完成（附带 Report）：卡片平滑退场消失且 dockH 精准归回纯输入框高度。
	doneDet, _ := json.Marshal(workflow.TodoDetails{
		Goal: "纯 todo_write 完成态自动隐藏测试",
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "步骤一已完成", Status: workflow.TodoCompleted},
			{ID: "2", Content: "步骤二进行中", Status: workflow.TodoCompleted},
		},
		Report: &workflow.PlanReport{Summary: "不应显示的遗留总报告", Verification: "不应显示的验证结论"},
	})
	view.Messages[1].ToolCalls = append(view.Messages[1].ToolCalls, &state.ToolCallEntry{
		Id: "td-2", Name: "todo_write", Done: true, Details: doneDet,
	})
	view.Cancel = nil
	a.Signals.Notify(kit.DomainChat)
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	tt.Frame()

	if HasOpenSessionTodos(a, view) || ShouldEmbedPlanInTranscript(a, view, sid) {
		t.Fatal("纯 todo_write 全部完成后不应再存在活跃/可见待办")
	}
	if tt.HasText("纯 todo_write 完成态自动隐藏测试") || tt.HasText("不应显示的遗留总报告") || tt.HasText("不应显示的验证结论") {
		t.Fatalf("纯 todo_write 全部完成后卡片及总报告应彻底消失，画面=%q", tt.Texts())
	}
	if h := dockEl.Bounds().H; math.Abs(float64(h-composerBaseH)) > 0.5 {
		t.Fatalf("纯 todo_write 全部完成后 dockH 必须精准归回 %.1f，实际=%.1f", composerBaseH, h)
	}
	_ = statewf.DetailTabNode
	assertCleanReactive(t, tt)
}
