// diagnostics_state_test.go 验证后台任务状态机、调用轨迹多维筛选/宽限位、脚本表单与工作树等待条纯状态逻辑。
package diagnostics

import (
	"testing"
	"time"

	"plume/internal/core/agent/runtime/bgjobs"
	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/core/workspace/project/scripts"
)

func TestJobsPanelStateForceKillAndLocate(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	fin := now.Add(-5 * time.Second)
	st := &JobsPanelState{}
	st.EnsureInit()

	runningJob := bgjobs.JobSnapshot{
		ID:        "job-1",
		Command:   "pnpm dev",
		Status:    bgjobs.StatusRunning,
		StartedAt: now.Add(-10 * time.Second),
	}
	stoppingJob := bgjobs.JobSnapshot{
		ID:        "job-2",
		Command:   "go test ./...",
		Status:    bgjobs.StatusStopping,
		StartedAt: now.Add(-20 * time.Second),
	}
	endedJob := bgjobs.JobSnapshot{
		ID:         "job-3",
		Command:    "npm run build",
		Status:     bgjobs.StatusExited,
		StartedAt:  now.Add(-30 * time.Second),
		FinishedAt: &fin,
	}

	// 运行中非 stopping 任务不允许直接弹强停确认框。
	if st.RequestForceKill(runningJob) {
		t.Fatal("StatusRunning 不应触发强停二次确认")
	}
	if !st.RequestForceKill(stoppingJob) || st.ConfirmForceKill == nil || st.ConfirmForceKill.JobID != "job-2" {
		t.Fatalf("StatusStopping 应进入强停二次确认态，got=%+v", st.ConfirmForceKill)
	}
	st.CancelForceKill()
	if st.ConfirmForceKill != nil {
		t.Fatal("CancelForceKill 应清空确认上下文")
	}

	// 仅看运行中筛选 + 折叠已结束分组时，外部定位已结束任务必须切回可见并展开+高亮。
	st.Filter = JobFilterRunning
	st.EndedOpen = false
	st.RequestLocate("job-3")
	found, id := st.ConsumeLocate([]bgjobs.JobSnapshot{runningJob, stoppingJob, endedJob}, now)
	if !found || id != "job-3" {
		t.Fatalf("ConsumeLocate 应定位到 job-3，got found=%v id=%q", found, id)
	}
	if !st.EndedOpen || !st.IsExpanded("job-3") || st.Filter != JobFilterAll {
		t.Fatalf("定位已结束任务应展开已结束分区、展开卡片并放开筛选：endedOpen=%v expanded=%v filter=%v",
			st.EndedOpen, st.IsExpanded("job-3"), st.Filter)
	}
	if lit, rem := st.IsHighlighted("job-3", now.Add(time.Second)); !lit || rem != time.Second {
		t.Fatalf("高亮窗口内应返回 true 及剩余 1s，got lit=%v rem=%v", lit, rem)
	}
	if lit, _ := st.IsHighlighted("job-3", now.Add(HighlightDuration+time.Millisecond)); lit {
		t.Fatal("超过高亮窗口后应自动熄灭")
	}

	// 分区排序：运行中按 StartedAt 降序（job-1 新于 job-2）。
	runList, endList := st.PartitionJobs([]bgjobs.JobSnapshot{endedJob, stoppingJob, runningJob})
	if len(runList) != 2 || runList[0].ID != "job-1" || runList[1].ID != "job-2" {
		t.Fatalf("运行中排序异常：%+v", runList)
	}
	if len(endList) != 1 || endList[0].ID != "job-3" {
		t.Fatalf("已结束分区异常：%+v", endList)
	}
}

func TestTracePanelStateFilterClampAndRows(t *testing.T) {
	st := &TracePanelState{}
	st.EnsureInit()

	// 宽度钳位 360–720px 与步进检查。
	if got := st.SetDetailWidth(120); got != DetailMinWidth {
		t.Fatalf("低于下限应钳位至 %v，got=%v", DetailMinWidth, got)
	}
	if got := st.SetDetailWidth(999); got != DetailMaxWidth {
		t.Fatalf("高于上限应钳位至 %v，got=%v", DetailMaxWidth, got)
	}
	st.SetDetailWidth(400)
	if got := st.StepDetailWidth(DetailStepWidth); got != 420 {
		t.Fatalf("步进 +20 应为 420，got=%v", got)
	}
	if got := st.StepDetailWidth(-200); got != DetailMinWidth {
		t.Fatalf("步进越界应钳位至 %v，got=%v", DetailMinWidth, got)
	}

	entries := []corediag.Entry{
		{ID: "e1", Seq: 1, Turn: 1, TS: 1000, Source: corediag.SourceUser, Summary: "fix login bug", Status: corediag.StatusDone},
		{ID: "e2", Seq: 2, Turn: 1, TS: 1200, StartedAt: 1200, FinishedAt: 1500, DurationMs: 300, Source: corediag.SourceRequest, Summary: "claude-sonnet", Status: corediag.StatusDone, RequestID: "r1", Usage: &corediag.UsageSnapshot{Input: 100, Output: 50, CostUSD: 0.02}},
		{ID: "e3", Seq: 3, Turn: 1, TS: 1600, StartedAt: 1600, FinishedAt: 2000, DurationMs: 400, Source: corediag.SourceToolCall, Summary: "bash go test", Status: corediag.StatusError, CallID: "c1"},
		{ID: "e4", Seq: 4, Turn: 2, TS: 2500, Source: corediag.SourceToolResult, Summary: "exit 1", Status: corediag.StatusError, CallID: "c1"},
	}

	// 多选 Source + Status + 关键词 + 时间范围联合筛选。
	st.ToggleSource(corediag.SourceToolCall)
	st.ToggleSource(corediag.SourceToolResult)
	st.SelectedStatus = corediag.StatusError
	st.SetTimeRange(1550, 2100)
	st.Query = "BASH"
	got := st.FilterEntries(entries)
	if len(got) != 1 || got[0].ID != "e3" {
		t.Fatalf("组合筛选应仅命中 e3，got=%+v", got)
	}

	// 清空筛选后检查按轮折叠行生成与关联记录查找。
	st.ClearSources()
	st.SelectedStatus = ""
	st.ClearTimeRange()
	st.Query = ""
	st.ToggleTurnCollapse(1)
	rows := st.BuildTraceRows(entries)
	// 第 1 轮仅 1 个轮次头，第 2 轮 1 个轮次头 + 1 个条目 = 3 行。
	if len(rows) != 3 || rows[0].Entry != nil || rows[0].Turn != 1 || rows[2].Entry == nil || rows[2].Entry.ID != "e4" {
		t.Fatalf("按轮折叠平铺行异常：%+v", rows)
	}
	rel := RelatedEntries(entries, entries[2])
	if len(rel) != 1 || rel[0].ID != "e4" {
		t.Fatalf("应按 CallID 关联到 e4，got=%+v", rel)
	}
	totals := SummarizeTotals(entries)
	if totals.Tools != 1 || totals.Tokens != 150 || totals.Cost != 0.02 {
		t.Fatalf("汇总统计异常：%+v", totals)
	}
}

func TestScriptEditorFormAndSetupStatusBar(t *testing.T) {
	var form ScriptEditorForm
	form.OpenCreate()
	if !form.Open || form.FocusField != "name" || form.Icon != scripts.IconPlay {
		t.Fatalf("OpenCreate 初始状态异常：%+v", form)
	}
	if _, errMsg := form.BuildScript("name req", "cmd req"); errMsg != "name req" {
		t.Fatalf("空名称应报校验错，got=%q", errMsg)
	}
	form.Name = "Dev"
	if _, errMsg := form.BuildScript("name req", "cmd req"); errMsg != "cmd req" {
		t.Fatalf("空命令应报校验错，got=%q", errMsg)
	}
	form.Command = "pnpm dev"
	form.WaitForSetup = true
	form.AutoOpenPreview = true
	built, errMsg := form.BuildScript("name req", "cmd req")
	if errMsg != "" {
		t.Fatalf("合法表单不应报错：%s", errMsg)
	}
	// RunOnWorktreeCreate=false 且 PreviewURL="" 时依赖布尔量必须自动关闭。
	if built.WaitForSetup || built.AutoOpenPreview {
		t.Fatalf("依赖开关未遵循不变量：%+v", built)
	}

	// SetupStatusBar 计时与打开终端回调。
	var openedSess, openedTab string
	bar := &SetupStatusBar{
		OnOpenTerminal: func(sid, tab string) {
			openedSess, openedTab = sid, tab
		},
	}
	t0 := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC)
	bar.ApplyFromCore(scripts.SetupBarState{
		Active:     true,
		SessionID:  "s-1",
		ScriptName: "Init Worktree",
		TabID:      "tab-9",
	}, t0)
	if sec := bar.ElapsedSeconds(t0.Add(14500 * time.Millisecond)); sec != 14 {
		t.Fatalf("整秒耗时应为 14，got=%d", sec)
	}
	if !bar.TriggerOpenTerminal() || openedSess != "s-1" || openedTab != "tab-9" {
		t.Fatalf("TriggerOpenTerminal 未按预期回调：sess=%q tab=%q", openedSess, openedTab)
	}
	bar.ApplyFromCore(scripts.SetupBarState{Active: false, SessionID: "s-1"}, t0.Add(15*time.Second))
	if bar.Active || bar.TriggerOpenTerminal() {
		t.Fatal("停用后不应再激活或触发回调")
	}
}

func TestScrollStateLazyInitAndSafeReset(t *testing.T) {
	var jobs JobsPanelState
	jobs.ResetForSession("s1")
	if jobs.Scroll == nil || jobs.Scroll.Y() != 0 {
		t.Fatalf("ResetForSession 应安全初始化并复位 Scroll，got=%v", jobs.Scroll)
	}
	jobs.OpenFullLog(bgjobs.JobSnapshot{ID: "j1"})
	if jobs.FullLogScroll == nil || jobs.FullLogScroll.Y() != 0 {
		t.Fatalf("OpenFullLog 应安全初始化 FullLogScroll，got=%v", jobs.FullLogScroll)
	}
	jobs.CloseFullLog()
	if got := jobs.ScrollState(); got != jobs.Scroll || got.Y() != 0 {
		t.Fatalf("ScrollState 应复用已初始化的实例")
	}
	if got := jobs.FullLogScrollState(); got != jobs.FullLogScroll || got.Y() != 0 {
		t.Fatalf("FullLogScrollState 应复用已初始化的实例")
	}
	cache := jobs.OutputCacheFor("j1")
	if cache.Scroll == nil || cache.ScrollState() != cache.Scroll || cache.Scroll.Y() != 0 {
		t.Fatalf("OutputCacheFor 应初始化有效 ScrollState")
	}
	var zeroCache JobOutputCache
	if sc := zeroCache.ScrollState(); sc == nil || zeroCache.Scroll != sc || sc.Y() != 0 {
		t.Fatalf("零值 JobOutputCache.ScrollState 应惰性初始化有效实例")
	}

	var scriptsSt ScriptsSettingsState
	if sc := scriptsSt.ScrollState(); sc == nil || scriptsSt.Scroll != sc || sc.Y() != 0 {
		t.Fatalf("ScriptsSettingsState.ScrollState 应惰性初始化有效实例")
	}

	var trace TracePanelState
	trace.SwitchSession("s1")
	if trace.ListScroll == nil || trace.DetailScroll == nil {
		t.Fatalf("SwitchSession 应安全初始化 ListScroll 与 DetailScroll")
	}
	trace.SelectEntry(corediag.Entry{ID: "e1", Turn: 1})
	if trace.ListScrollState() != trace.ListScroll || trace.DetailScrollState() != trace.DetailScroll {
		t.Fatalf("TracePanelState ScrollState 访问器应复用已初始化实例")
	}
	if trace.ListScroll.Y() != 0 || trace.DetailScroll.Y() != 0 {
		t.Fatalf("复位后滚动位置应为 0")
	}
}
