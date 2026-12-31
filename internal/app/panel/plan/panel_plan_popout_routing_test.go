// panel_plan_popout_routing_test.go 验证计划面板多窗/弹出窗跨会话动作隔离、首帧卸载防引用计数泄漏、
// 历史已批准文档视图路由、实时原文刷新、完成态/弹出窗执行档案完整性与英文多语切换。
package plan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	statewf "plume/internal/app/state/workflow"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPlanPopoutActionsIsolatedByExplicitSessionID(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-main",
		Sessions: []session.Summary{
			{ID: "sess-main", CWD: "/workspace/main"},
			{ID: "sess-popout", CWD: "/workspace/popout"},
		},
	}
	a.AgentRuntime.Workflow.EnsureInit()
	plans := a.AgentRuntime.Workflow.Plans

	// 主窗会话处于 Draft，弹出窗会话 A（Draft）与会话 B（Exec Failed）分别验证全部 6 个显式 sessionID 回调。
	plans.LoadDraft("sess-main", "req-main", &corewf.UnifiedPlan{
		PlanID:    "plan-main",
		SessionID: "sess-main",
		Goal:      "主窗会话计划",
		Phase:     corewf.PhaseDraft,
		Steps: []corewf.PlanStep{
			{ID: "m1", Title: "主窗步骤", Files: []string{"main.go"}},
		},
	})
	plans.LoadDraft("sess-popout-draft", "req-pop-draft", &corewf.UnifiedPlan{
		PlanID:    "plan-pop-draft",
		SessionID: "sess-popout-draft",
		Goal:      "弹出窗草案计划",
		Phase:     corewf.PhaseDraft,
		Steps: []corewf.PlanStep{
			{ID: "p1", Title: "弹出窗草案步骤", Files: []string{"popout_draft.go"}},
		},
	})
	plans.SyncExecutionPlan("sess-popout-exec", &corewf.UnifiedPlan{
		PlanID:    "plan-pop-exec",
		SessionID: "sess-popout-exec",
		Goal:      "弹出窗执行计划",
		Phase:     corewf.PhaseRunning,
		Steps: []corewf.PlanStep{
			{
				ID:    "pe1",
				Title: "弹出窗失败步骤",
				Files: []string{"popout_exec.go"},
				State: corewf.TodoFailed,
				Error: "boom in popout",
			},
		},
	})
	plans.SelectStep("sess-popout-exec", "pe1")

	var (
		openedFiles []string
		retried     []string
		skipped     []string
		kept        []string
		approved    []string
	)
	host := &Host{
		Deps: Deps{
			OnOpenFile:     func(sid, path string) { openedFiles = append(openedFiles, sid+":"+path) },
			OnRetryStep:    func(sid, stepID string) { retried = append(retried, sid+":"+stepID) },
			OnSkipStep:     func(sid, stepID string) { skipped = append(skipped, sid+":"+stepID) },
			OnKeepPlanning: func(sid string) { kept = append(kept, sid) },
			OnApprovePlan:  func(sid string) { approved = append(approved, sid) },
		},
	}

	// 在同一 Host 中同时注册主窗停靠标签与两个独立弹出窗标签，且 CurrentID 始终指向 sess-main。
	mainRef := statewf.PanelTabRef{ID: 1, Kind: "plan", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-main"}}
	popDraftRef := statewf.PanelTabRef{ID: 2, Kind: "plan", Owner: statewf.PanelOwnerKey{WindowID: "panel-2", SessionID: "sess-popout-draft"}}
	popExecRef := statewf.PanelTabRef{ID: 3, Kind: "plan", Owner: statewf.PanelOwnerKey{WindowID: "panel-3", SessionID: "sess-popout-exec"}}
	host.ensureTabState(mainRef)
	host.ensureTabState(popDraftRef)
	host.ensureTabState(popExecRef)

	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	m := locales.In("")

	ttDraft := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPlanPane(a, host, popDraftRef)
	}, 460, 760)
	defer ttDraft.Close()
	ttDraft.Frame()
	ttDraft.Frame()

	if err := ttDraft.Click("popout_draft.go"); err != nil {
		t.Fatalf("点击弹出窗草案文件失败: %v", err)
	}
	if err := ttDraft.Click(m.PlanDetailKeepPlanning()); err != nil {
		t.Fatalf("点击弹出窗继续规划失败: %v", err)
	}
	if err := ttDraft.Click(m.PlanDetailApprovePlan()); err != nil {
		t.Fatalf("点击弹出窗批准执行失败: %v", err)
	}
	ttDraft.Frame()

	ttExec := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPlanPane(a, host, popExecRef)
	}, 460, 760)
	defer ttExec.Close()
	ttExec.Frame()
	ttExec.Frame()

	if err := ttExec.Click("popout_exec.go"); err != nil {
		t.Fatalf("点击弹出窗执行文件失败: %v", err)
	}
	if err := ttExec.Click(m.PlanNodeRetryButton()); err != nil {
		t.Fatalf("点击弹出窗重试失败: %v", err)
	}
	if err := ttExec.Click(m.PlanNodeSkipButton()); err != nil {
		t.Fatalf("点击弹出窗跳过失败: %v", err)
	}
	ttExec.Frame()

	if len(openedFiles) != 2 || openedFiles[0] != "sess-popout-draft:popout_draft.go" || openedFiles[1] != "sess-popout-exec:popout_exec.go" {
		t.Fatalf("OnOpenFile 必须按所属会话隔离，got=%v", openedFiles)
	}
	if len(kept) != 1 || kept[0] != "sess-popout-draft" {
		t.Fatalf("OnKeepPlanning 必须携带弹出窗会话 sess-popout-draft，got=%v", kept)
	}
	if len(approved) != 1 || approved[0] != "sess-popout-draft" {
		t.Fatalf("OnApprovePlan 必须携带弹出窗会话 sess-popout-draft，got=%v", approved)
	}
	if len(retried) != 1 || retried[0] != "sess-popout-exec:pe1" {
		t.Fatalf("OnRetryStep 必须携带弹出窗会话 sess-popout-exec，got=%v", retried)
	}
	if len(skipped) != 1 || skipped[0] != "sess-popout-exec:pe1" {
		t.Fatalf("OnSkipStep 必须携带弹出窗会话 sess-popout-exec，got=%v", skipped)
	}
	assertNoReactiveIssues(t, ttDraft)
	assertNoReactiveIssues(t, ttExec)
}

func TestPlanDraftOpenCounterGuardsSameFrameUnmount(t *testing.T) {
	sid := "sess-unmount-guard"
	a, ref := newTestUnifiedDraftApp(sid)
	host := &Host{
		Deps: Deps{
			OnKeepPlanning: func(string) {},
			OnApprovePlan:  func(string) {},
		},
	}
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	mounted := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Show(mounted.Get, func() {
			BuildPlanPane(a, host, ref)
		})
	}, 460, 760)
	defer tt.Close()

	// 首帧挂载排队了 c.Post(AddPlanPanelDraftOpen(+1))，立即同帧卸载必须在 Post 执行前被 disposed 守卫拦截。
	mounted.Set(false)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if a.AgentRuntime.Workflow.IsPlanPanelDraftOpen(sid) {
		t.Fatal("首帧同帧卸载后不得残留 planPanelDraftCount > 0，否则将永久隐藏左侧批准按钮")
	}

	// 重新挂载并稳定呈现后应登记为 true，再次卸载后归零为 false。
	mounted.Set(true)
	tt.Frame()
	tt.Frame()
	if !a.AgentRuntime.Workflow.IsPlanPanelDraftOpen(sid) {
		t.Fatal("正常挂载 Draft 计划面板后 IsPlanPanelDraftOpen 应为 true")
	}
	mounted.Set(false)
	tt.Frame()
	tt.Frame()
	if a.AgentRuntime.Workflow.IsPlanPanelDraftOpen(sid) {
		t.Fatal("关闭 Draft 计划面板后 IsPlanPanelDraftOpen 应归零为 false")
	}
	assertNoReactiveIssues(t, tt)
}

func TestPlanHistoricalMarkdownNotHijackedAndLiveRawRefreshAndReturnToSameStep(t *testing.T) {
	tmp := t.TempDir()
	histPath := filepath.Join(tmp, "historical-approved.md")
	const histBody = "# 历史已批准架构方案\n\n这是归档在磁盘上的旧计划正文。\n"
	if err := os.WriteFile(histPath, []byte(histBody), 0o600); err != nil {
		t.Fatal(err)
	}

	sid := "sess-routing"
	a, ref := newTestUnifiedDraftApp(sid)
	host := &Host{
		Deps: Deps{
			OpenPlanTab: func(sessionID string, init func(ref statewf.PanelTabRef, created, poppedOut bool) error) (statewf.PanelTabRef, bool) {
				tabRef := statewf.PanelTabRef{ID: ref.ID, Kind: "plan", Owner: statewf.PanelOwnerKey{SessionID: sessionID}}
				if init != nil {
					if err := init(tabRef, false, false); err != nil {
						return statewf.PanelTabRef{}, false
					}
				}
				return tabRef, false
			},
		},
	}
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	m := locales.In("")

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPlanPane(a, host, ref)
	}, 520, 780)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 1. Draft 态修改步骤标题、保留首行缩进的详案与节点批注后点「查看计划原文」，必须实时渲染最新修改而非旧缓存。
	a.AgentRuntime.Workflow.Plans.RenameStep(sid, "step-1", "最新修订后的节点标题")
	a.AgentRuntime.Workflow.Plans.UpdateStepDetail(sid, "step-1", "    indentedBlock()\n实时原文验证正文", []string{"fresh.go"}, "实时批注约束")
	tt.Frame()

	if err := tt.Click(m.PlanDetailOpenRawMarkdown()); err != nil {
		t.Fatalf("点击查看计划原文失败: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"最新修订后的节点标题", "实时原文验证正文", "实时批注约束"} {
		if !tt.HasText(want) {
			t.Fatalf("查看计划原文应实时渲染最新 UnifiedPlan 修改 %q，画面=%q", want, tt.Texts())
		}
	}

	// 2. Draft 态切原文后，仅调用 plans.SelectStep(sid, "step-1")（同一步骤、不调 OpenPlanPanel）即应切回统一计划详情，且不污染 SessionSignal。
	revBefore := a.AgentRuntime.Workflow.Plans.SessionSignal(sid).Peek()
	if a.AgentRuntime.Workflow.Plans.SelectStep(sid, "step-1") {
		t.Fatal("重复选中 step-1 不应返回 true")
	}
	if got := a.AgentRuntime.Workflow.Plans.SessionSignal(sid).Peek(); got != revBefore {
		t.Fatalf("重复 SelectStep 不应递增 SessionSignal，before=%d after=%d", revBefore, got)
	}
	tt.Frame()
	if !tt.HasText(m.PlanNodeTitleLabel()) {
		t.Fatalf("Draft 态切原文后仅点选左卡同一步骤（SelectStep）应切回统一计划详情，画面=%q", tt.Texts())
	}

	// 3. 在同会话存在活跃/已完结 UnifiedPlan 时，从环境卡打开磁盘历史已批准 .md 计划，绝不可被 UnifiedPlan 劫持。
	a.AgentRuntime.Workflow.Plans.ApprovePlan(sid)
	for _, step := range a.AgentRuntime.Workflow.Plans.ActivePlan(sid).Steps {
		a.AgentRuntime.Workflow.Plans.UpdateStepState(sid, step.ID, corewf.TodoCompleted, "")
	}
	OpenPlanPanel(a, host, sid, "", "历史已批准架构方案", histPath, "")
	tt.Frame()
	tt.Frame()
	if !tt.HasText("这是归档在磁盘上的旧计划正文。") {
		t.Fatalf("打开历史已批准 .md 计划不应被已完结 UnifiedPlan 劫持，画面=%q", tt.Texts())
	}
	if got := TabLabel(host, ref.ID, m); got != "历史已批准架构方案" {
		t.Fatalf("历史只读计划标签标题应保持自身标题，got=%q", got)
	}
	if !tt.HasText(m.PlanDetailBackToUnified()) {
		t.Fatalf("存在 UnifiedPlan 时查看历史文档顶栏应提供返回计划详情按钮，画面=%q", tt.Texts())
	}
	if err := tt.Click(m.PlanDetailBackToUnified()); err != nil {
		t.Fatalf("点击返回计划详情失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText(m.PlanExecAllStepsHeading()) {
		t.Fatalf("点击返回计划详情应回到统一计划执行详情视图，画面=%q", tt.Texts())
	}

	// 4. 从历史 .md 返回计划详情后，再点「查看计划原文」不得残留旧历史 FilePath：
	// 4a. 活跃 UnifiedPlan.PlanFile 为空时应清空旧历史 FilePath。
	if err := tt.Click(m.PlanDetailOpenRawMarkdown()); err != nil {
		t.Fatalf("返回详情后再点查看计划原文失败: %v", err)
	}
	tt.Frame()
	if st := host.tabState(ref.ID); st == nil || st.FilePath != "" {
		t.Fatalf("活跃计划无 PlanFile 时，切原文不得残留历史 FilePath，got=%q", st.FilePath)
	}
	if !tt.HasText("最新修订后的节点标题") || tt.HasText("这是归档在磁盘上的旧计划正文。") {
		t.Fatalf("再点查看计划原文应展示活跃计划最新正文而非旧历史正文，画面=%q", tt.Texts())
	}

	// 4b. 活跃 UnifiedPlan.PlanFile 非空时，再看历史 .md -> 返回详情 -> 查看原文，应覆写为活跃计划自身的 PlanFile。
	activePlanPath := filepath.Join(tmp, "current-active-plan.md")
	a.AgentRuntime.Workflow.Plans.Get(sid).Plan.PlanFile = activePlanPath
	OpenPlanPanel(a, host, sid, "", "历史已批准架构方案", histPath, "")
	tt.Frame()
	if err := tt.Click(m.PlanDetailBackToUnified()); err != nil {
		t.Fatalf("二次点击返回计划详情失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click(m.PlanDetailOpenRawMarkdown()); err != nil {
		t.Fatalf("二次点击查看计划原文失败: %v", err)
	}
	tt.Frame()
	if st := host.tabState(ref.ID); st == nil || st.FilePath != activePlanPath {
		t.Fatalf("活跃计划有 PlanFile 时，切原文应覆写为 %q，got=%q", activePlanPath, st.FilePath)
	}
	assertNoReactiveIssues(t, tt)
}

func TestPlanExecPopoutAndDonePhaseShowFullTimelineAndLocaleSwitch(t *testing.T) {
	sid := "sess-done-popout"
	d1, _ := json.Marshal(corewf.TodoDetails{
		Goal: "完成多语与共享时间线收口",
		Todos: []corewf.TodoItem{
			{ID: "s1", Content: "下沉共享时间线", Status: corewf.TodoInProgress},
			{ID: "s2", Content: "补齐英文词条", Status: corewf.TodoPending},
		},
	})
	d2, _ := json.Marshal(corewf.TodoDetails{
		Goal: "完成多语与共享时间线收口",
		Todos: []corewf.TodoItem{
			{ID: "s1", Content: "下沉共享时间线", Status: corewf.TodoCompleted, DurationSec: 12},
			{ID: "s2", Content: "补齐英文词条", Status: corewf.TodoCompleted, DurationSec: 8},
		},
	})
	a := &state.App{
		CurrentID: "other-main-session",
		Views: map[string]*state.SessionView{
			sid: {
				Id: sid,
				Messages: []*statetranscript.ChatMessage{{
					Id:   1,
					Text: "已完成时间线引擎下沉并验证零缓存穿透。",
					Done: true,
					ToolCalls: []*statetranscript.ToolCallEntry{
						{Id: "tw1", Name: "todo_write", Done: true, Details: d1},
						{Id: "e1", Name: "edit", Done: true, DurationMs: 1200, Input: json.RawMessage(`{"path":"internal/app/state/workflow/todo_timeline_extract.go"}`)},
						{Id: "tw2", Name: "todo_write", Done: true, Details: d2},
					},
				}},
			},
		},
	}
	a.AgentRuntime.Workflow.EnsureInit()
	// 故意保持 TodoCache 为空（模拟独立弹出窗或 PhaseDone 左侧卡片已退场卸载），验证直接从共享引擎完整推导。
	a.AgentRuntime.Workflow.Plans.SyncTodos(sid, "完成多语与共享时间线收口", []corewf.TodoItem{
		{ID: "s1", Content: "下沉共享时间线", Status: corewf.TodoCompleted, DurationSec: 12},
		{ID: "s2", Content: "补齐英文词条", Status: corewf.TodoCompleted, DurationSec: 8},
	})
	a.AgentRuntime.Workflow.Plans.SelectStep(sid, "s1")

	ref := statewf.PanelTabRef{ID: 77, Kind: "plan", Owner: statewf.PanelOwnerKey{WindowID: "panel-77", SessionID: sid}}
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPlanPane(a, &Host{}, ref)
	}, 480, 820)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	tt.Frame()

	en := locales.In("en")
	for _, want := range []string{
		en.PlanDetailOverviewProgress(2, 2),
		en.PlanExecDeliverySummary(),
		en.PlanExecActivityHeading(),
		en.PlanExecAllStepsHeading(),
		"todo_timeline_extract.go",
		"已完成时间线引擎下沉并验证零缓存穿透。",
	} {
		if !tt.HasText(want) {
			t.Fatalf("弹出窗 PhaseDone 英文态应完整展示时间线、摘要、文件与英文文案 %q，画面=%q", want, tt.Texts())
		}
	}
	if _, ok := a.AgentRuntime.Workflow.TodoCache[sid]; !ok {
		t.Fatal("共享时间线推导后应将签名与结果回写至 TodoCache")
	}
	// 英文态下不应出现任何遗留硬编码中文。
	for _, bannedZh := range []string{"执行摘要", "执行记录", "全部步骤", "已完成 2 / 2 步"} {
		if tt.HasText(bannedZh) {
			t.Fatalf("英文态下出现未迁移的硬编码中文 %q，画面=%q", bannedZh, tt.Texts())
		}
	}
	if strings.TrimSpace(a.AgentRuntime.Workflow.TodoCache[sid].Signature) == "" {
		t.Fatal("TodoCache 写入条目必须带非空消息签名")
	}
	assertNoReactiveIssues(t, tt)
}
