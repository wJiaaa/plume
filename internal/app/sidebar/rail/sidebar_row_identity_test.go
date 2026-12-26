// sidebar_row_identity_test.go 验证侧栏常驻分区与稳定 ID ui.For 在重命名、增删会话、切语言及吸顶切换时保留其余行实例身份。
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
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSidebarSessionRenameAndMutationsKeepSiblingRowIdentity(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		SidebarOpen: true,
		Prefs:       state.NewPrefsStore(state.DefaultPreferences()),
		Projects: []project.Project{
			{ID: "p1", Name: "工程甲", Path: "/tmp/p1"},
			{ID: "p2", Name: "工程乙", Path: "/tmp/p2"},
		},
		Sessions: []session.Summary{
			{ID: "s-pin", Title: "置顶任务", Pinned: true, MessageCount: 1, UpdatedAt: now - 1000},
			{ID: "s-g1", Title: "组会话一", GroupID: "g1", MessageCount: 1, UpdatedAt: now - 2000},
			{ID: "s-g2", Title: "组会话二", GroupID: "g1", MessageCount: 1, UpdatedAt: now - 3000},
			{ID: "s-p1", Title: "项目会话一", ProjectID: "p1", MessageCount: 1, UpdatedAt: now - 4000},
			{ID: "s-p2", Title: "项目会话二", ProjectID: "p1", MessageCount: 1, UpdatedAt: now - 5000},
			{ID: "s-p3", Title: "工程乙会话", ProjectID: "p2", MessageCount: 1, UpdatedAt: now - 6000},
			{ID: "s-l1", Title: "散聊会话一", MessageCount: 1, UpdatedAt: now - 7000},
			{ID: "s-l2", Title: "散聊会话二", MessageCount: 1, UpdatedAt: now - 8000},
			{ID: "s-untitled-parent", Title: "", MessageCount: 1, UpdatedAt: now - 9000},
			{
				ID: "s-untitled-child", Title: "无标题子会话", MessageCount: 1, UpdatedAt: now - 9500,
				SpawnedFromMeta: &session.SpawnedFromInfo{SessionID: "s-untitled-parent"},
			},
		},
		SessionList: sidebarsess.NewSessionListState(),
	}
	a.SessionList.Groups.Items = []session.Group{
		{ID: "g1", Name: "迭代组"},
		{ID: "g2", Name: "归档前组"},
	}

	var h *Host
	sessHost := &sidebarsess.Host{
		HasAnyOverlayOpen:            func() bool { return false },
		HasPendingApprovalForSession: func(string) bool { return false },
	}
	projHost := &sidebarproj.Host{Sessions: sessHost}
	h = &Host{
		Projects: projHost,
		Sessions: sessHost,
	}

	tester := newPermanentSidebarTester(t, a, h, true, 260)

	// 采集首帧挂载后的全部项目、分组与会话行活体元素身份。
	projP1 := a.SessionList.ProjEls["p1"]
	projP2 := a.SessionList.ProjEls["p2"]
	grpG1 := a.SessionList.Groups.Els["g1"]
	grpG2 := a.SessionList.Groups.Els["g2"]
	sessG1 := a.SessionList.SessEls["group:g1:s-g1"]
	sessG2 := a.SessionList.SessEls["group:g1:s-g2"]
	sessP1 := a.SessionList.SessEls["p1:s-p1"]
	sessP2 := a.SessionList.SessEls["p1:s-p2"]
	sessP3 := a.SessionList.SessEls["p2:s-p3"]
	sessL1 := a.SessionList.SessEls["loose::s-l1"]
	sessL2 := a.SessionList.SessEls["loose::s-l2"]

	for name, el := range map[string]ui.Element{
		"proj-p1": projP1, "proj-p2": projP2, "grp-g1": grpG1, "grp-g2": grpG2,
		"sess-g1": sessG1, "sess-g2": sessG2, "sess-p1": sessP1, "sess-p2": sessP2,
		"sess-p3": sessP3, "sess-l1": sessL1, "sess-l2": sessL2,
	} {
		if !el.Valid() {
			t.Fatalf("首帧挂载后 %s 应拥有有效活体句柄", name)
		}
	}

	assertUnchanged := func(phase string, checks map[string]struct{ want, got ui.Element }) {
		t.Helper()
		for name, pair := range checks {
			if pair.got != pair.want || !pair.want.Valid() {
				t.Fatalf("%s 后 %s 实例身份发生重建或失效：valid=%v same=%v", phase, name, pair.want.Valid(), pair.got == pair.want)
			}
		}
	}

	// 1. 重命名单条会话（s-p1）：目标行标题原位更新，同列表其余会话行与跨分区容器实例身份保持不变。
	a.PatchSessionSummary("s-p1", func(s *session.Summary) {
		s.Title = "已重命名项目会话"
		s.TitleEdited = true
	})
	a.SidebarSignals().BumpSessions()
	tester.Frame()

	if !tester.HasText("已重命名项目会话") || tester.HasText("项目会话一") {
		t.Fatalf("重命名后应原位呈现新标题，texts=%q", tester.Texts())
	}
	assertUnchanged("重命名单条会话", map[string]struct{ want, got ui.Element }{
		"proj-p1": {projP1, a.SessionList.ProjEls["p1"]},
		"proj-p2": {projP2, a.SessionList.ProjEls["p2"]},
		"grp-g1":  {grpG1, a.SessionList.Groups.Els["g1"]},
		"grp-g2":  {grpG2, a.SessionList.Groups.Els["g2"]},
		"sess-g1": {sessG1, a.SessionList.SessEls["group:g1:s-g1"]},
		"sess-g2": {sessG2, a.SessionList.SessEls["group:g1:s-g2"]},
		"sess-p1": {sessP1, a.SessionList.SessEls["p1:s-p1"]},
		"sess-p2": {sessP2, a.SessionList.SessEls["p1:s-p2"]},
		"sess-p3": {sessP3, a.SessionList.SessEls["p2:s-p3"]},
		"sess-l1": {sessL1, a.SessionList.SessEls["loose::s-l1"]},
		"sess-l2": {sessL2, a.SessionList.SessEls["loose::s-l2"]},
	})

	// 2. 在 p1 新增一条会话并移除散聊 s-l2：其余相邻会话行与分区块均不被重建。
	a.InsertSessionSummary(session.Summary{
		ID: "s-p4", Title: "新增兄弟会话", ProjectID: "p1", MessageCount: 1, UpdatedAt: now + 1000,
	}, 0)
	a.RemoveSessionSummaries(map[string]bool{"s-l2": true})
	tester.Frame()

	if !tester.HasText("新增兄弟会话") || tester.HasText("散聊会话二") {
		t.Fatalf("增删会话后视图应同步更新，texts=%q", tester.Texts())
	}
	if !a.SessionList.SessEls["p1:s-p4"].Valid() {
		t.Fatal("新增会话 s-p4 应注册有效句柄")
	}
	if _, exists := a.SessionList.SessEls["loose::s-l2"]; exists {
		t.Fatal("已移除会话 s-l2 的句柄应在清理期摘除")
	}
	assertUnchanged("增删兄弟会话", map[string]struct{ want, got ui.Element }{
		"proj-p1": {projP1, a.SessionList.ProjEls["p1"]},
		"proj-p2": {projP2, a.SessionList.ProjEls["p2"]},
		"grp-g1":  {grpG1, a.SessionList.Groups.Els["g1"]},
		"sess-g1": {sessG1, a.SessionList.SessEls["group:g1:s-g1"]},
		"sess-g2": {sessG2, a.SessionList.SessEls["group:g1:s-g2"]},
		"sess-p1": {sessP1, a.SessionList.SessEls["p1:s-p1"]},
		"sess-p2": {sessP2, a.SessionList.SessEls["p1:s-p2"]},
		"sess-p3": {sessP3, a.SessionList.SessEls["p2:s-p3"]},
		"sess-l1": {sessL1, a.SessionList.SessEls["loose::s-l1"]},
	})

	// 3. 动态重命名项目与逻辑分组，以及往返切换中英文：所有容器与会话行身份保持不变。
	sidebarproj.RenameProject(a, "p1", "新工程甲")
	sidebarsess.RenameGroup(a, "g1", "新迭代组")
	tester.Frame()
	if !tester.HasText("新工程甲") || !tester.HasText("新迭代组") {
		t.Fatalf("项目与分组重命名应原位更新，texts=%q", tester.Texts())
	}

	tester.SetLocale("en")
	tester.Frame()
	if !tester.HasText(locales.In("en").SidebarSectionProjects()) {
		t.Fatalf("切英文后分区标题应切换，texts=%q", tester.Texts())
	}

	// 4. 无标题父会话折叠按钮：中文挂载后热切英文，滚入视口并悬停验证无标题兜底读屏标签随语言实时切换且父行实例不重建。
	untitledParentEl := a.SessionList.SessEls["loose::s-untitled-parent"]
	if !untitledParentEl.Valid() {
		t.Fatal("无标题父会话应拥有有效活体句柄")
	}
	a.SidebarScroll.ScrollTo(0, a.SidebarScroll.MaxY())
	tester.Frame()
	tester.Frame()
	untitledBounds := untitledParentEl.Bounds()
	if untitledBounds.H <= 0 {
		t.Fatalf("滚入视口后无标题父会话应可见，bounds=%+v", untitledBounds)
	}
	tester.MoveTo(ui.Point{X: untitledBounds.X + 20, Y: untitledBounds.Y + 16})
	tester.Frame()
	wantEnFold := locales.In("en").SidebarCollapseFollowUpsOne(locales.In("en").TrayNewSessionFallback())
	if _, ok := tester.AccessByRole(ui.RoleButton, wantEnFold); !ok {
		t.Fatalf("切英文后无标题父会话折叠按钮无障碍标签应更新为 %q，all=%+v", wantEnFold, tester.AccessAll())
	}

	tester.SetLocale("zh-Hans")
	tester.Frame()
	wantZhFold := locales.In("zh-Hans").SidebarCollapseFollowUpsOne(locales.In("zh-Hans").TrayNewSessionFallback())
	if _, ok := tester.AccessByRole(ui.RoleButton, wantZhFold); !ok {
		t.Fatalf("切回中文后无标题父会话折叠按钮无障碍标签应更新为 %q，all=%+v", wantZhFold, tester.AccessAll())
	}
	assertUnchanged("项目/分组改名与中英切换", map[string]struct{ want, got ui.Element }{
		"proj-p1":         {projP1, a.SessionList.ProjEls["p1"]},
		"proj-p2":         {projP2, a.SessionList.ProjEls["p2"]},
		"grp-g1":          {grpG1, a.SessionList.Groups.Els["g1"]},
		"sess-g1":         {sessG1, a.SessionList.SessEls["group:g1:s-g1"]},
		"sess-p1":         {sessP1, a.SessionList.SessEls["p1:s-p1"]},
		"sess-p2":         {sessP2, a.SessionList.SessEls["p1:s-p2"]},
		"sess-l1":         {sessL1, a.SessionList.SessEls["loose::s-l1"]},
		"untitled-parent": {untitledParentEl, a.SessionList.SessEls["loose::s-untitled-parent"]},
	})

	assertCleanRailSignals(t, tester)
	if dm := tester.DisposedMemos(); len(dm) > 0 {
		t.Fatalf("存在已释放 Memo 误读：%v", dm)
	}
}

func TestSidebarStickyLifecycleAndProjectReorderOrder(t *testing.T) {
	now := time.Now().UnixMilli()
	var sessions []session.Summary
	for i := range 6 {
		sessions = append(sessions, session.Summary{
			ID: fmt.Sprintf("sp1-%d", i), Title: fmt.Sprintf("甲会话-%d", i),
			ProjectID: "p1", MessageCount: 1, UpdatedAt: now - int64(i*1000),
		})
	}
	for i := range 6 {
		sessions = append(sessions, session.Summary{
			ID: fmt.Sprintf("sp2-%d", i), Title: fmt.Sprintf("乙会话-%d", i),
			ProjectID: "p2", MessageCount: 1, UpdatedAt: now - int64((i+10)*1000),
		})
	}
	sessions = append(sessions, session.Summary{
		ID: "s-pin-sticky", Title: "置顶吸顶项", Pinned: true, MessageCount: 1, UpdatedAt: now,
	})

	a := &state.App{
		SidebarOpen: true,
		Prefs:       state.NewPrefsStore(state.DefaultPreferences()),
		Projects: []project.Project{
			{ID: "p1", Name: "吸顶项目甲", Path: "/tmp/p1"},
			{ID: "p2", Name: "吸顶项目乙", Path: "/tmp/p2"},
		},
		Sessions:    sessions,
		SessionList: sidebarsess.NewSessionListState(),
	}
	sessHost := &sidebarsess.Host{
		HasAnyOverlayOpen:            func() bool { return false },
		HasPendingApprovalForSession: func(string) bool { return false },
	}
	h := &Host{
		Projects: &sidebarproj.Host{Sessions: sessHost},
		Sessions: sessHost,
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(260), s.Height(260)).Children(func() {
			BuildSidebar(a, h, 260, 1, 0)
		})
	}, 280, 260)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	projP1Before := a.SessionList.ProjEls["p1"]
	projP2Before := a.SessionList.ProjEls["p2"]
	if !projP1Before.Valid() || !projP2Before.Valid() {
		t.Fatal("项目容器应已挂载有效句柄")
	}

	// 向下滚动进入「项目」分区并触发 L1+L2 吸顶槽，再执行项目重排（末项 p2 移至首位）。
	a.SidebarScroll.ScrollTo(0, 140)
	tester.Frame()
	tester.Frame()

	sidebarproj.MoveProject(a, 1, 0)
	tester.Frame()
	tester.Frame()

	if a.SessionList.ProjEls["p1"] != projP1Before || a.SessionList.ProjEls["p2"] != projP2Before {
		t.Fatal("重排项目顺序后 ui.For 应复用既有项目容器句柄而非销毁重建")
	}

	// 取消置顶让置顶分区自然卸载，验证 L1 吸顶自动清理且无 OwnedWrites / 残留状态。
	sidebarsess.SetSessionPinned(a, sessHost, "s-pin-sticky", false)
	tester.Frame()
	tester.Frame()

	assertCleanRailSignals(t, tester)
	if dm := tester.DisposedMemos(); len(dm) > 0 {
		t.Fatalf("吸顶与分区卸载后存在已释放 Memo 误读：%v", dm)
	}
}
