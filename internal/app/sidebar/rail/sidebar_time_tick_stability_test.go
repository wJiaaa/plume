// sidebar_time_tick_stability_test.go 验证左侧边栏在 30 秒时间跳动与会话 UpdatedAt 更新时不销毁重建整棵树，悬停状态稳定且行尾时间局部刷新。
package rail

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
)

func TestSidebarNoRebuildOnTimeTickOrUpdatedAt(t *testing.T) {
	now := time.Now()
	a := &state.App{
		SidebarOpen: true,
		Projects: []project.Project{
			{ID: "p1", Name: "Alpha", Path: "/tmp/alpha"},
			{ID: "p2", Name: "Beta", Path: "/tmp/beta"},
		},
		Sessions: []session.Summary{
			{ID: "s1", Title: "项目会话一", ProjectID: "p1", UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
			{ID: "s2", Title: "项目会话二", ProjectID: "p1", UpdatedAt: now.Add(-15 * time.Minute).UnixMilli()},
			{ID: "s3", Title: "松散会话一", UpdatedAt: now.Add(-20 * time.Minute).UnixMilli()},
		},
	}
	var h *Host
	projHost := &sidebarproj.Host{
		Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
		BuildSessionTreeNodes: func(kp, pid string, nodes []state.SessionTreeNode, roots []string, drag bool, ts time.Time) {
			BuildSessionTreeNodes(a, h, kp, pid, nodes, roots, drag, ts)
		},
	}
	h = &Host{
		Projects: projHost,
		Sessions: projHost.Sessions,
	}

	tester := newPermanentSidebarTester(t, a, h, true, 260)

	projEl := a.SessionList.ProjEls["p1"]
	sessEl := a.SessionList.SessEls["p1:s1"]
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

	// 推进 30 秒相对时间定时器，核验 TimeTickSig 递增且整棵树节点句柄保持不变、悬停态不丢失。
	tester.Advance(sidebarsess.SessionTimeRefreshStep)
	tester.Frame()
	if a.SessionList.TimeTickSig == nil || a.SessionList.TimeTickSig.Peek() == 0 {
		t.Fatalf("推进 30 秒后 TimeTickSig 应递增")
	}
	if a.SessionList.ProjEls["p1"] != projEl || !projEl.Valid() {
		t.Fatalf("30 秒时间刷新不应销毁重建项目分组节点")
	}
	if a.SessionList.SessEls["p1:s1"] != sessEl || !sessEl.Valid() {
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
	if a.SessionList.ProjEls["p1"] != projEl || !projEl.Valid() {
		t.Fatalf("仅更新 UpdatedAt（不改排序）不应销毁重建项目分组节点")
	}
	if a.SessionList.SessEls["p1:s1"] != sessEl || !sessEl.Valid() {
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
		Projects: []project.Project{
			{ID: "p1", Name: "Alpha", Path: "/tmp/alpha"},
			{ID: "p2", Name: "Beta", Path: "/tmp/beta"},
		},
		Sessions: []session.Summary{
			{ID: "s1", Title: "初始侧栏会话标题", ProjectID: "p1", UpdatedAt: now.Add(-2 * time.Minute).UnixMilli()},
			{ID: "s2", Title: "相邻会话保持不变", ProjectID: "p1", UpdatedAt: now.Add(-5 * time.Minute).UnixMilli()},
		},
	}
	var h *Host
	projHost := &sidebarproj.Host{
		Sessions: &sidebarsess.Host{HasAnyOverlayOpen: func() bool { return false }},
		BuildSessionTreeNodes: func(kp, pid string, nodes []state.SessionTreeNode, roots []string, drag bool, ts time.Time) {
			BuildSessionTreeNodes(a, h, kp, pid, nodes, roots, drag, ts)
		},
	}
	h = &Host{
		Projects: projHost,
		Sessions: projHost.Sessions,
	}

	// 关闭 Reduced 以便实测两段式模糊聚焦动效全流程。
	tester := newPermanentSidebarTester(t, a, h, false, 260)

	projEl := a.SessionList.ProjEls["p1"]
	sessEl := a.SessionList.SessEls["p1:s1"]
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

	if a.SessionList.ProjEls["p1"] != projEl || !projEl.Valid() {
		t.Fatal("修改会话标题不应销毁重建项目分组节点")
	}
	if a.SessionList.SessEls["p1:s1"] != sessEl || !sessEl.Valid() {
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
