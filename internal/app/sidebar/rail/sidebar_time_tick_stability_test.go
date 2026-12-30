// sidebar_time_tick_stability_test.go 验证左侧边栏在 30 秒时间跳动与会话 UpdatedAt 更新时不销毁重建整棵树，悬停状态稳定且行尾时间局部刷新。
package rail

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarNoRebuildOnTimeTickOrUpdatedAt(t *testing.T) {
	now := time.Now()
	a := &state.App{
		SidebarOpen: true,
		Sessions: []session.Summary{
			{ID: "s1", Title: "项目会话一", ProjectID: "p1", UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
			{ID: "s2", Title: "项目会话二", ProjectID: "p1", UpdatedAt: now.Add(-15 * time.Minute).UnixMilli()},
			{ID: "s3", Title: "松散会话一", UpdatedAt: now.Add(-20 * time.Minute).UnixMilli()},
		},
	}
	a.ReplaceProjects([]project.Project{
		{ID: "p1", Name: "Alpha", Path: "/tmp/alpha"},
		{ID: "p2", Name: "Beta", Path: "/tmp/beta"},
	})
	var h *Host
	projHost := &sidebarproj.Host{Deps: sidebarproj.Deps{
		Sessions: &sidebarsess.Host{Deps: sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}},
	}}
	h = &Host{Deps: Deps{
		Projects: projHost,
		Sessions: projHost.Sessions,
	}}

	tester := newPermanentSidebarTester(t, a, h, true, 260)

	projEl, _ := projHost.ViewState().ProjectEl("p1")
	sessEl, _ := projHost.Sessions.ViewState().SessionEl("p1:s1")
	if !projEl.Valid() || !sessEl.Valid() {
		t.Fatalf("首帧挂载后应注册有效的 ProjEls 与 SessEls：proj=%v sess=%v", projEl.Valid(), sessEl.Valid())
	}

	// 先悬停在「项目会话一」上，验证后续 30s tick 与 UpdatedAt 刷新不会破坏悬停动作条。
	rowRect := mustFind(t, tester, "项目会话一")
	tester.MoveTo(ui.Point{X: rowRect.X + rowRect.W/2, Y: rowRect.Y + rowRect.H/2})
	tester.Frame()
	if _, ok := tester.Find("归档会话「项目会话一」"); !ok {
		t.Fatalf("悬停后应浮现行尾动作按钮，当前文本=%q", tester.Texts())
	}

	// 推进 30 秒相对时间定时器，核验 TimeTickSignal 递增且整棵树节点句柄保持不变、悬停态不丢失。
	tester.Advance(sidebarsess.SessionTimeRefreshStep)
	tester.Frame()
	if sig := projHost.Sessions.TimeTickSignal(); sig == nil || sig.Peek() == 0 {
		t.Fatalf("推进 30 秒后 TimeTickSignal 应递增")
	}
	if gotProj, _ := projHost.ViewState().ProjectEl("p1"); gotProj != projEl || !projEl.Valid() {
		t.Fatalf("30 秒时间刷新不应销毁重建项目分组节点")
	}
	if gotSess, _ := projHost.Sessions.ViewState().SessionEl("p1:s1"); gotSess != sessEl || !sessEl.Valid() {
		t.Fatalf("30 秒时间刷新不应销毁重建会话行节点")
	}
	if _, ok := tester.Find("归档会话「项目会话一」"); !ok {
		t.Fatalf("30 秒时间刷新后会话行悬停态不应丢失")
	}

	// 移开指针露出行尾相对时间，先确认当前为「5 分钟」，再更新 UpdatedAt（不改变排序），核验整树 0 重建且行尾时间局部刷新。
	tester.MoveTo(ui.Point{X: 0, Y: 0})
	tester.Frame()
	if _, ok := tester.Find("5 分钟"); !ok {
		t.Fatalf("移开悬停后应显示「5 分钟」，当前文本=%q", tester.Texts())
	}
	a.PatchSessionSummary(a.Sessions[0].ID, func(s *session.Summary) {
		s.UpdatedAt = time.Now().Add(-10 * time.Second).UnixMilli()
	})
	a.SidebarSignals().BumpSessions()
	tester.Frame()
	if gotProj, _ := projHost.ViewState().ProjectEl("p1"); gotProj != projEl || !projEl.Valid() {
		t.Fatalf("仅更新 UpdatedAt（不改排序）不应销毁重建项目分组节点")
	}
	if gotSess, _ := projHost.Sessions.ViewState().SessionEl("p1:s1"); gotSess != sessEl || !sessEl.Valid() {
		t.Fatalf("仅更新 UpdatedAt（不改排序）不应销毁重建会话行节点")
	}
	if _, ok := tester.Find("5 分钟"); ok {
		t.Fatalf("更新 UpdatedAt 后旧读数「5 分钟」应被局部替换，当前文本=%q", tester.Texts())
	}
	if _, ok := tester.Find("刚刚"); !ok {
		t.Fatalf("更新 UpdatedAt 后行尾相对时间应局部刷新为「刚刚」，当前文本=%q", tester.Texts())
	}

	if got := tester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态无依赖 Effect：%v", got)
	}
}

func TestSidebarNoRebuildOnTitleUpdateAndPlaysReveal(t *testing.T) {
	now := time.Now()
	a := &state.App{
		SidebarOpen: true,
		Sessions: []session.Summary{
			{ID: "s1", Title: "初始侧栏会话标题", ProjectID: "p1", UpdatedAt: now.Add(-2 * time.Minute).UnixMilli()},
			{ID: "s2", Title: "相邻会话保持不变", ProjectID: "p1", UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
		},
	}
	a.ReplaceProjects([]project.Project{
		{ID: "p1", Name: "Alpha", Path: "/tmp/alpha"},
		{ID: "p2", Name: "Beta", Path: "/tmp/beta"},
	})
	var h *Host
	projHost := &sidebarproj.Host{Deps: sidebarproj.Deps{
		Sessions: &sidebarsess.Host{Deps: sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}},
	}}
	h = &Host{Deps: Deps{
		Projects: projHost,
		Sessions: projHost.Sessions,
	}}

	// 关闭 Reduced 以便实测两段式模糊聚焦动效全流程。
	tester := newPermanentSidebarTester(t, a, h, false, 260)

	projEl, _ := projHost.ViewState().ProjectEl("p1")
	sessEl, _ := projHost.Sessions.ViewState().SessionEl("p1:s1")
	if !projEl.Valid() || !sessEl.Valid() {
		t.Fatalf("首帧挂载后应注册有效的 ProjEls 与 SessEls：proj=%v sess=%v", projEl.Valid(), sessEl.Valid())
	}
	if tester.Animating() {
		t.Fatal("侧栏首帧挂载不应启动标题动效")
	}

	// 更新会话标题：整棵侧栏树不重建，并启动 200ms 模糊退场 + 逐字聚焦入场。
	a.PatchSessionSummary(a.Sessions[0].ID, func(s *session.Summary) {
		s.Title = "智能概括新标题"
	})
	a.SidebarSignals().BumpSessions()
	tester.Frame()

	if gotProj, _ := projHost.ViewState().ProjectEl("p1"); gotProj != projEl || !projEl.Valid() {
		t.Fatal("修改会话标题不应销毁重建项目分组节点")
	}
	if gotSess, _ := projHost.Sessions.ViewState().SessionEl("p1:s1"); gotSess != sessEl || !sessEl.Valid() {
		t.Fatal("修改会话标题不应销毁重建会话行节点")
	}
	if !tester.Animating() {
		t.Fatal("修改会话标题后侧栏行应启动模糊聚焦动画")
	}

	// 推进越过 200ms 退场进入逐字聚焦阶段。
	tester.Advance(220 * time.Millisecond)
	tester.Frame()
	if !tester.Animating() || !tester.HasText("智能概括新标题") {
		t.Fatalf("退场后应进入新标题逐字显影，animating=%v texts=%q", tester.Animating(), tester.Texts())
	}

	// 推进至完整收敛，确认 0fps 停钟且切回稳态 PlumeScrollTextWithClear。
	for range 25 {
		tester.Advance(20 * time.Millisecond)
		tester.Frame()
	}
	if tester.Animating() {
		t.Fatal("侧栏标题动效结束后应 0fps 停钟")
	}
	if _, ok := tester.Find("智能概括新标题"); !ok {
		t.Fatalf("收敛后侧栏行应显示并可命中新标题，texts=%q", tester.Texts())
	}
	if got := tester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := tester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在反应体内写信号：%v", got)
	}
	if got := tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态无依赖 Effect：%v", got)
	}
}

func TestSidebarLargeListTimeTickAndSingleUpdateAvoidRedundantTreeEval(t *testing.T) {
	now := time.Now()
	const count = 200
	sessions := make([]session.Summary, count)
	for i := range count {
		updated := now.Add(-time.Duration(i+5) * time.Minute)
		if i == 0 {
			// 第 0 行距今 20 秒（四舍五入为 0 分钟「刚刚」），推进 30 秒后到 50 秒（四舍五入为「1 分钟」），
			// 验证跨分钟边界尾标原地刷新零重建。
			updated = now.Add(-20 * time.Second)
		}
		sessions[i] = session.Summary{
			ID:        fmt.Sprintf("perf-row-%03d", i),
			Title:     fmt.Sprintf("侧栏会话 %03d", i),
			UpdatedAt: updated.UnixMilli(),
		}
	}

	// 1. 验证 buildLiveSessionTree 对 nodesFn 单次求值且 30s TimeTickSignal 零触发 nodesFn 重算。
	aTree := &state.App{SidebarOpen: true, Sessions: append([]session.Summary(nil), sessions...)}
	hTree := &Host{Deps: Deps{Sessions: &sidebarsess.Host{Deps: sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}}}}
	tickSig := hTree.Sessions.TimeTickSignal()
	var nodesFnCalls atomic.Int64
	treeTester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		v := newView(aTree, hTree)
		groupsMemo := v.newSidebarGroupsMemo()
		ui.Column().Style(s.Width(260), s.Height(600)).Children(func() {
			v.buildLiveSessionTree("sess-", "loose", "", func() []sidebarsess.SessionTreeNode {
				nodesFnCalls.Add(1)
				return groupsMemo.Get().cache.LooseTree
			}, true, time.Time{})
		})
	}, 260, 600)
	t.Cleanup(treeTester.Close)
	treeTester.SetLocale("zh-Hans")
	treeTester.Frame()

	if got := nodesFnCalls.Load(); got > 2 {
		t.Fatalf("挂载 %d 行时 nodesFn 仅应求值 1 次（防 O(N²) 扇出），实际=%d", count, got)
	}

	beforeTickCalls := nodesFnCalls.Load()
	beforeTickRemakes := len(treeTester.Remakes())
	tickSig.Set(tickSig.Peek() + 1)
	treeTester.Frame()
	if delta := nodesFnCalls.Load() - beforeTickCalls; delta != 0 {
		t.Fatalf("30 秒时间滴答不应触发侧栏分组树 nodesFn 重算，实际新增调用=%d", delta)
	}
	if delta := len(treeTester.Remakes()) - beforeTickRemakes; delta != 0 {
		t.Fatalf("30 秒时间滴答仅应原地更新相对时间文本，不应触发尾标节点重建，新增 remakes=%d", delta)
	}

	beforePatchCalls := nodesFnCalls.Load()
	aTree.PatchSessionSummary(aTree.Sessions[0].ID, func(sum *session.Summary) {
		sum.Title = "单条变更后的会话标题"
	})
	aTree.SidebarSignals().BumpSessions()
	treeTester.Frame()
	if delta := nodesFnCalls.Load() - beforePatchCalls; delta > 1 {
		t.Fatalf("单条会话变更时 nodesFn 最多重算 1 次（防 O(N²) 扇出），实际新增调用=%d", delta)
	}
	if got := treeTester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := treeTester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在反应体内写信号：%v", got)
	}
	if got := treeTester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态无依赖 Effect：%v", got)
	}

	// 2. 验证完整侧栏在 200 会话下跨分钟边界推进 30s 定时器时零尾标节点重建且文案刷新正确。
	aFull := &state.App{SidebarOpen: true, Sessions: append([]session.Summary(nil), sessions...)}
	projHost := &sidebarproj.Host{Deps: sidebarproj.Deps{
		Sessions: &sidebarsess.Host{Deps: sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}},
	}}
	fullTester := newPermanentSidebarTester(t, aFull, &Host{Deps: Deps{Projects: projHost, Sessions: projHost.Sessions}}, true, 260)
	if !fullTester.HasText("刚刚") {
		t.Fatalf("初始 20 秒前的会话应显示「刚刚」，实际文本数=%d", len(fullTester.Texts()))
	}
	fullRemakesBefore := len(fullTester.Remakes())
	fullTester.Advance(sidebarsess.SessionTimeRefreshStep)
	fullTester.Frame()
	if delta := len(fullTester.Remakes()) - fullRemakesBefore; delta != 0 {
		t.Fatalf("完整侧栏 30 秒跨分钟时间刷新不应触发任何节点重建，新增 remakes=%d", delta)
	}
	if !fullTester.HasText("1 分钟") {
		t.Fatalf("推进 30 秒后第 0 行相对时间应从「刚刚」原地更新为「1 分钟」")
	}
	if got := fullTester.Untracked(); len(got) > 0 {
		t.Fatalf("完整侧栏存在未追踪信号读取：%v", got)
	}
	if got := fullTester.OwnedWrites(); len(got) > 0 {
		t.Fatalf("完整侧栏存在反应体内写信号：%v", got)
	}
	if got := fullTester.StaticEffects(); len(got) > 0 {
		t.Fatalf("完整侧栏存在静态无依赖 Effect：%v", got)
	}
}
