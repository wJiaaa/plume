package rail

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarLogicalGroupsOrderCrossDragAndUngroup(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		SidebarOpen: true,
		Prefs:       prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "s-pin", Title: "置顶会话", Pinned: true, MessageCount: 1, UpdatedAt: now - 1000},
			{ID: "s-g1", Title: "组内会话一", GroupID: "g1", MessageCount: 1, UpdatedAt: now - 2000},
			{ID: "s-g2", Title: "组内会话二", GroupID: "g1", MessageCount: 1, UpdatedAt: now - 3000},
			{ID: "s-proj", Title: "项目内会话", ProjectID: "p1", CWD: "/workspace/plume", MessageCount: 1, UpdatedAt: now - 4000},
			{ID: "s-loose", Title: "散聊会话", MessageCount: 1, UpdatedAt: now - 5000},
		},
		SessionList: sidebarsess.NewSessionListState(),
	}
	a.ReplaceProjects([]project.Project{{ID: "p1", Name: "PlumeRepo", Path: "/workspace/plume"}})
	a.SessionList.Groups.Items = []session.Group{
		{ID: "g1", Name: "冲刺组"},
		{ID: "g2", Name: "调研组"},
	}
	// 将 g2 预先折叠，验证跨区拖拽可直接投放到折叠态逻辑分组上并自动展开。
	a.Prefs.SetCollapsedSections([]string{statenav.GroupKeyPrefix + "g2"})

	var railHost Host
	sessHost := &sidebarsess.Host{Deps: sidebarsess.Deps{
		HasPendingApprovalForSession: func(string) bool { return false },
		WatchAnyOverlayOpen:          func() bool { return false },
	}}
	projHost := &sidebarproj.Host{Deps: sidebarproj.Deps{
		Sessions: sessHost,
	}}
	railHost = Host{Deps: Deps{
		Projects: projHost,
		Sessions: sessHost,
		OpenSession: func(sid string) {
			a.CommitActiveSession(sid)
			a.SyncStageNav()
		},
		IsSessionHighlightedInSidebar: func(sid string) bool { return sid == a.CurrentID },
	}}

	sidebarNotifies := 0
	tester := ui.NewTester(func() {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		ui.Current().Root().Style(s.Background(p.WindowBg))
		firstWatch := true
		sb := a.SidebarSignals()
		ui.Watch(func() uint64 {
			h := kit.FnvMixUint64(14695981039346656037, sb.WatchDrag())
			h = kit.FnvMixUint64(h, sb.WatchMenus())
			h = kit.FnvMixUint64(h, sb.WatchProjects())
			h = kit.FnvMixUint64(h, sb.WatchGroups())
			return kit.FnvMixUint64(h, sb.WatchSessions())
		}, func(_, _ uint64) {
			if firstWatch {
				firstWatch = false
				return
			}
			sidebarNotifies++
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			renderSidebar(a, &railHost, 260, 1, 0)
		})
		sidebarproj.BuildSidebarCarriedPill(a)
	}, 360, 680)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 验证四段分区纵坐标顺序严格为：置顶 < 分组 < 项目 < 聊天。
	pinHead, okPin := tester.Find(locales.In("zh-Hans").SidebarSectionPinned())
	grpHead, okGrp := tester.Find(locales.In("zh-Hans").SidebarSectionGroups())
	projHead, okProj := tester.Find(locales.In("zh-Hans").SidebarSectionProjects())
	chatHead, okChat := tester.Find(locales.In("zh-Hans").SidebarSectionChats())
	if !okPin || !okGrp || !okProj || !okChat {
		t.Fatalf("四段分区标题缺失：pin=%v grp=%v proj=%v chat=%v", okPin, okGrp, okProj, okChat)
	}
	if !(pinHead.Y < grpHead.Y && grpHead.Y < projHead.Y && projHead.Y < chatHead.Y) {
		t.Fatalf("四段顺序应为 置顶 < 分组 < 项目 < 聊天，实际 Y=%.1f/%.1f/%.1f/%.1f", pinHead.Y, grpHead.Y, projHead.Y, chatHead.Y)
	}

	// 2. 从「项目」区把 s-proj 直接拖到折叠态逻辑分组 g2 上：入组、自动展开 g2、且不改 ProjectID/CWD。
	sProjRect, ok := tester.Find("项目内会话")
	if !ok {
		t.Fatal("未找到「项目内会话」行")
	}
	g2Rect, ok := tester.Find(locales.In("zh-Hans").SidebarGroupLabel("调研组"))
	if !ok {
		t.Fatal("未找到折叠态分组「调研组」")
	}
	start := sProjRect.Center()
	tester.Press(start, 0)
	tester.MoveTo(ui.Point{X: start.X, Y: start.Y - 8})
	tester.Frame()
	if !a.SessionList.SessDrag().Started {
		t.Fatal("越过阈值后项目内单条会话应启动跨区拖拽")
	}
	// 悬停在 g2 内部连续微移：确认命中 g2 且同目标微移零侧栏信号风暴。
	g2Target := g2Rect.Center()
	tester.MoveTo(g2Target)
	tester.Frame()
	if got := a.SessionList.SessDrag().HoverGroupID; got != "g2" {
		t.Fatalf("拖至「调研组」上应高亮 g2，实际 HoverGroupID=%q", got)
	}
	notifiesAfterHit := sidebarNotifies
	if notifiesAfterHit == 0 {
		t.Fatal("拖拽启停与目标切换必须触发真实侧栏信号，避免监听失效导致永零假绿")
	}
	tester.MoveTo(ui.Point{X: g2Target.X + 2, Y: g2Target.Y + 2})
	tester.Frame()
	if sidebarNotifies != notifiesAfterHit {
		t.Fatalf("同目标内像素微移不得重复广播侧栏信号：before=%d after=%d", notifiesAfterHit, sidebarNotifies)
	}
	tester.Release(g2Target)
	tester.Frame()

	movedProj, _ := a.FindSession("s-proj")
	if movedProj.GroupID != "g2" || movedProj.ProjectID != "p1" || movedProj.CWD != "/workspace/plume" {
		t.Fatalf("项目会话拖入分组后应更新 GroupID 且保持原 ProjectID/CWD：%+v", movedProj)
	}
	if sidebarsess.IsSectionCollapsed(a, statenav.GroupKeyPrefix+"g2") {
		t.Fatal("拖入折叠态分组后应自动展开目标分组")
	}

	// 3. 把「聊天」区散聊会话 s-loose 拖入 g1。
	sLooseRect, ok := tester.Find("散聊会话")
	if !ok {
		t.Fatal("未找到「散聊会话」行")
	}
	g1Rect, ok := tester.Find(locales.In("zh-Hans").SidebarGroupLabel("冲刺组"))
	if !ok {
		t.Fatal("未找到分组「冲刺组」")
	}
	tester.Press(sLooseRect.Center(), 0)
	tester.MoveTo(ui.Point{X: sLooseRect.Center().X, Y: sLooseRect.Center().Y - 8})
	tester.Frame()
	tester.MoveTo(g1Rect.Center())
	tester.Frame()
	tester.Release(g1Rect.Center())
	tester.Frame()
	movedLoose, _ := a.FindSession("s-loose")
	if movedLoose.GroupID != "g1" {
		t.Fatalf("散聊会话应已移入 g1，实际 GroupID=%q", movedLoose.GroupID)
	}

	// 4. 将分组内会话 s-proj 向下拖到「项目」区松手：移出分组并退回项目 p1。
	sProjInGrp, ok := tester.Find("项目内会话")
	if !ok {
		t.Fatal("未在分组内找到「项目内会话」")
	}
	projDrop, ok := tester.Find(locales.In("zh-Hans").SidebarSectionProjects())
	if !ok {
		t.Fatal("未找到「项目」分区标题")
	}
	tester.Press(sProjInGrp.Center(), 0)
	tester.MoveTo(ui.Point{X: sProjInGrp.Center().X, Y: sProjInGrp.Center().Y + 8})
	tester.Frame()
	tester.MoveTo(projDrop.Center())
	tester.Frame()
	if got := a.SessionList.SessDrag().HoverUngroup; got != "projects" {
		t.Fatalf("拖到「项目」区应进入移出分组高亮态，实际 HoverUngroup=%q", got)
	}
	tester.Release(projDrop.Center())
	tester.Frame()
	ungrouped, _ := a.FindSession("s-proj")
	if ungrouped.GroupID != "" || ungrouped.ProjectID != "p1" {
		t.Fatalf("拖出后应清空 GroupID 并退回项目 p1：%+v", ungrouped)
	}

	// 5. 分组内会话上下拖拽手动重排：将 s-g1 拖到 s-g2 之后。
	rG1, ok1 := tester.Find("组内会话一")
	rG2, ok2 := tester.Find("组内会话二")
	if !ok1 || !ok2 {
		t.Fatalf("未找到组内会话行：ok=%v/%v", ok1, ok2)
	}
	tester.Press(rG1.Center(), 0)
	tester.MoveTo(ui.Point{X: rG1.Center().X, Y: rG1.Center().Y + 8})
	tester.Frame()
	dropBelowG2 := ui.Point{X: rG2.Center().X, Y: rG2.Y + rG2.H - 2}
	tester.MoveTo(dropBelowG2)
	tester.Frame()
	tester.Release(dropBelowG2)
	tester.Frame()
	grp1, _ := a.FindGroup("g1")
	if grp1 == nil || grp1.SortMode != "manual" || len(grp1.SessionOrder) < 2 {
		t.Fatalf("组内重排后应切换为 manual 排序并保存顺序：%+v", grp1)
	}

	// 6. 分组头之间拖拽排序：把 g1 拖到 g2 下方。
	g1Head, ok1 := tester.Find(locales.In("zh-Hans").SidebarGroupLabel("冲刺组"))
	g2Head, ok2 := tester.Find(locales.In("zh-Hans").SidebarGroupLabel("调研组"))
	if !ok1 || !ok2 {
		t.Fatalf("未找到分组头：ok=%v/%v", ok1, ok2)
	}
	tester.Press(g1Head.Center(), 0)
	tester.MoveTo(ui.Point{X: g1Head.Center().X, Y: g1Head.Center().Y + 8})
	tester.Frame()
	dropAfterG2 := ui.Point{X: g2Head.Center().X, Y: g2Head.Y + g2Head.H - 2}
	tester.MoveTo(dropAfterG2)
	tester.Frame()
	tester.Release(dropAfterG2)
	tester.Frame()
	if a.SessionList.Groups.Items[0].ID != "g2" || a.SessionList.Groups.Items[1].ID != "g1" {
		t.Fatalf("分组头拖拽重排失败：got=[%s, %s]", a.SessionList.Groups.Items[0].ID, a.SessionList.Groups.Items[1].ID)
	}

	// 7. 关闭「启用会话分组」配置项：隐藏「分组」区并将已归组会话恢复回原项目/聊天区，重新开启后完整还原。
	a.DismissSessionGroupUI()
	a.Prefs.SetSessionGroupsEnabled(false)
	a.SidebarSignals().BumpGroups()
	tester.Frame()
	if _, ok := tester.Find(locales.In("zh-Hans").SidebarSectionGroups()); ok {
		t.Fatal("关闭分组开关后侧栏不应显示「分组」分区")
	}
	if _, ok := tester.Find("组内会话一"); !ok {
		t.Fatal("关闭分组开关后原组内散聊会话应在「聊天」区可见")
	}
	if got, _ := a.FindSession("s-g1"); got.GroupID != "g1" {
		t.Fatalf("关闭分组开关应保留既有 GroupID 数据：%+v", got)
	}

	a.Prefs.SetSessionGroupsEnabled(true)
	a.SidebarSignals().BumpGroups()
	tester.Frame()
	if _, ok := tester.Find(locales.In("zh-Hans").SidebarSectionGroups()); !ok {
		t.Fatal("重新开启分组开关后应恢复显示「分组」分区")
	}
	if _, ok := tester.Find(locales.In("zh-Hans").SidebarGroupLabel("冲刺组")); !ok {
		t.Fatal("重新开启分组开关后应恢复已有分组「冲刺组」")
	}

	assertCleanRailSignals(t, tester)
}

func TestSidebarGroupPagination(t *testing.T) {
	now := time.Now().UnixMilli()
	sessions := make([]session.Summary, 0, 12)
	for i := 1; i <= 12; i++ {
		sessions = append(sessions, session.Summary{
			ID:           fmt.Sprintf("grp-pg-%02d", i),
			Title:        fmt.Sprintf("分组分页会话 %02d", i),
			GroupID:      "g1",
			MessageCount: 2,
			CreatedAt:    now - int64(i)*1000,
			UpdatedAt:    now - int64(i)*1000,
		})
	}
	a := &state.App{
		SidebarOpen: true,
		Prefs:       prefs.NewStore(prefs.DefaultPreferences()),
		Sessions:    sessions,
		SessionList: sidebarsess.NewSessionListState(),
	}
	a.SessionList.Groups.Items = []session.Group{{ID: "g1", Name: "分页分组"}}

	sessHost := &sidebarsess.Host{Deps: sidebarsess.Deps{
		HasPendingApprovalForSession: func(string) bool { return false },
		WatchAnyOverlayOpen:          func() bool { return false },
	}}
	projHost := &sidebarproj.Host{Deps: sidebarproj.Deps{Sessions: sessHost}}
	railHost := &Host{Deps: Deps{Projects: projHost, Sessions: sessHost}}

	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			renderSidebar(a, railHost, 260, 1, 40)
		})
	}, 320, 760)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() {
		tester.SetLocale("")
		tester.Close()
	})
	tester.Frame()

	if !tester.HasText("分组分页会话 05") || tester.HasText("分组分页会话 06") {
		t.Fatalf("逻辑分组初始应只展示 5 条会话，画面上是 %q", tester.Texts())
	}
	moreBtn, ok := tester.Find("展开显示（7）")
	if !ok {
		t.Fatalf("缺少「展开显示（7）」，画面上是 %q", tester.Texts())
	}

	tester.ClickAt(moreBtn.Center())
	tester.Frame()
	if !tester.HasText("分组分页会话 10") || tester.HasText("分组分页会话 11") {
		t.Fatalf("首次展开后应显示 10 条，画面上是 %q", tester.Texts())
	}
	more2, ok := tester.Find("展开显示（2）")
	if !ok || !tester.HasText("收起") {
		t.Fatalf("中间页应同时显示「展开显示（2）」与「收起」，画面上是 %q", tester.Texts())
	}

	tester.ClickAt(more2.Center())
	tester.Frame()
	if !tester.HasText("分组分页会话 12") || tester.HasText("展开显示") {
		t.Fatalf("二次展开后应显示全部 12 条且隐藏「展开显示」，画面上是 %q", tester.Texts())
	}
	colBtn, ok := tester.AccessByRole(ui.RoleButton, "收起")
	if !ok {
		t.Fatal("全部展示后应显示「收起」按钮")
	}

	tester.ClickAt(colBtn.Bounds.Center())
	tester.Frame()
	if tester.HasText("分组分页会话 06") || !tester.HasText("展开显示（7）") {
		t.Fatalf("点击收起后应回到 5 条并恢复「展开显示（7）」，画面上是 %q", tester.Texts())
	}

	assertCleanRailSignals(t, tester)
}
