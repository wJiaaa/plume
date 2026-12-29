// diagnostics_state_test.go 验证后台任务状态机、工作树等待条、上下文清单投影与滚动状态惰性初始化逻辑。
package diagnostics

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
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

func TestSetupStatusBar(t *testing.T) {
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
}

func TestJobsPanelStateEndpointsRev(t *testing.T) {
	var st JobsPanelState
	var rev uint64
	tt := ui.NewTester(func() {
		ui.DynamicOn(st.EndpointsRev, func(v uint64) { rev = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if rev != 0 {
		t.Fatalf("初始 EndpointsRev 应为 0，got=%d", rev)
	}
	st.SetEndpoints("s-1", map[string][]bgjobs.ServiceEndpoint{
		"job-1": {{Host: "127.0.0.1", Port: 3000, URL: "http://127.0.0.1:3000", IsHTTP: true}},
	}, "", time.Now())
	tt.Frame()
	if rev != 1 {
		t.Fatalf("SetEndpoints 后 EndpointsRev 应递增至 1，got=%d", rev)
	}
	st.ResetForSession("s-2")
	tt.Frame()
	if rev != 2 {
		t.Fatalf("切换会话清空 Endpoints 后 EndpointsRev 应递增至 2，got=%d", rev)
	}
}

func TestJobsPanelStateResetForSessionDeferred(t *testing.T) {
	var st JobsPanelState
	var epRev, modalRev uint64
	tt := ui.NewTester(func() {
		ui.DynamicOn(st.EndpointsRev, func(v uint64) { epRev = v })
		ui.DynamicOn(st.WatchModalRev, func(v uint64) { modalRev = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	st.ResetForSession("s-1")
	st.SetEndpoints("s-1", map[string][]bgjobs.ServiceEndpoint{
		"job-1": {{Host: "127.0.0.1", Port: 8080, URL: "http://127.0.0.1:8080", IsHTTP: true}},
	}, "", time.Now())
	st.OpenFullLog(bgjobs.JobSnapshot{ID: "job-1", Command: "pnpm dev"})
	tt.Frame()
	if epRev != 1 || modalRev != 1 {
		t.Fatalf("预设端口与完整日志抽屉后修订号应均为 1: ep=%d modal=%d", epRev, modalRev)
	}

	var queued []func()
	st.ResetForSessionDeferred("s-2", func(fn func()) {
		queued = append(queued, fn)
	})
	tt.Frame()
	if len(queued) != 2 || epRev != 1 || modalRev != 1 {
		t.Fatalf("post 回调执行前不得同步写信号: queued=%d ep=%d modal=%d", len(queued), epRev, modalRev)
	}
	if st.SessionID != "s-2" || len(st.Endpoints) != 0 || st.FullLogDrawerOpen {
		t.Fatalf("ResetForSessionDeferred 应立即清理本地状态: sid=%q eps=%d open=%v",
			st.SessionID, len(st.Endpoints), st.FullLogDrawerOpen)
	}

	for _, fn := range queued {
		fn()
	}
	tt.Frame()
	if epRev != 2 || modalRev != 2 {
		t.Fatalf("post 回调执行后 EndpointsRev 与 WatchModalRev 应均递增至 2: ep=%d modal=%d", epRev, modalRev)
	}

	// 无端口且无模态打开时再次切换会话，不应调度多余的延迟信号写入。
	queued = nil
	st.ResetForSessionDeferred("s-3", func(fn func()) {
		queued = append(queued, fn)
	})
	tt.Frame()
	if len(queued) != 0 || epRev != 2 || modalRev != 2 {
		t.Fatalf("无端口与模态态时切换会话不应调度回调或推进修订号: queued=%d ep=%d modal=%d", len(queued), epRev, modalRev)
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("未追踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("死监听：%v", got)
	}
}

func TestContextManifestFromAgentAndUsage(t *testing.T) {
	reasons := []string{"plan", "policy"}
	trimmed := []string{"plugin.notes"}
	snap := agent.ContextManifestSnapshot{
		SessionID:             "s-ctx",
		TurnID:                "t-1",
		StepIndex:             2,
		Epoch:                 7,
		PersonaPresetID:       "coding",
		PersonaCustom:         true,
		RoleID:                "architect",
		RoleOrigin:            "plugin",
		RolePluginID:          "plume.dev",
		PersonaPolicy:         "replace",
		MemoryAccess:          "read_only",
		EffectiveReadOnly:     true,
		ReadOnlyReasons:       reasons,
		IsolatedContext:       true,
		DirectToolCount:       4,
		DeferredToolCount:     9,
		TrimmedSegmentIDs:     trimmed,
		LastRebuildCause:      session.CacheAttributionCause("content"),
		LastDivergedSegmentID: "s3.mem",
		LastDivergedCategory:  session.SegmentCategory("knowledge"),
		LastCacheMetricsAvail: true,
		UpdatedAt:             1700000000,
		Segments: []agent.ContextManifestSegment{
			{
				ID:         "s0.charter",
				Layer:      "S0_charter",
				Category:   "system",
				Origin:     "core",
				TrustLevel: "trusted",
				Tokens:     1200,
				Chars:      4800,
				Trimmed:    false,
			},
		},
	}

	info := ContextManifestFromAgent(snap)
	reasons[0] = "mutated"
	trimmed[0] = "mutated"

	if info.SessionID != "s-ctx" || info.StepIndex != 2 || info.Epoch != 7 || !info.EffectiveReadOnly {
		t.Fatalf("核心清单元字段投影异常：%+v", info)
	}
	if !slices.Equal(info.ReadOnlyReasons, []string{"plan", "policy"}) {
		t.Fatalf("ReadOnlyReasons 应深拷贝防御外部修改，got=%v", info.ReadOnlyReasons)
	}
	if !slices.Equal(info.TrimmedSegmentIDs, []string{"plugin.notes"}) {
		t.Fatalf("TrimmedSegmentIDs 应深拷贝防御外部修改，got=%v", info.TrimmedSegmentIDs)
	}
	if len(info.Segments) != 1 || info.Segments[0].ID != "s0.charter" || info.Segments[0].Tokens != 1200 {
		t.Fatalf("上下文分段投影异常：%+v", info.Segments)
	}

	usage := ContextUsageInfo{
		UsedTokens:  32000,
		WindowTotal: 128000,
		Ratio:       0.25,
		Measured:    true,
		Segments:    []ContextSegment{{Key: "messages", Tokens: 32000}},
	}
	if usage.Segments[0].Key != "messages" || usage.Segments[0].Tokens != 32000 {
		t.Fatalf("ContextUsageInfo 分段数据异常：%+v", usage)
	}
}
