package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

func TestLogicalGroupsPriorityPinAndSafeDelete(t *testing.T) {
	ctx := context.Background()
	store := openSessionTestStore(t)
	dataDir := t.TempDir()

	sProj, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "项目任务",
		ProjectID: "p1",
		CWD:       "/workspace/p1",
	})
	if err != nil {
		t.Fatal(err)
	}
	sLoose, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title: "自由聊任务",
	})
	if err != nil {
		t.Fatal(err)
	}
	sStayProj, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "留在项目里",
		ProjectID: "p1",
		CWD:       "/workspace/p1",
	})
	if err != nil {
		t.Fatal(err)
	}

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	defer rt.Close(time.Second, nil, nil)

	a := &state.App{
		RT:       rt,
		DataDir:  dataDir,
		Sessions: []session.Summary{sProj, sLoose, sStayProj},
		Views: map[string]*state.SessionView{
			// 模拟 sProj 正在运行中：移入逻辑分组必须放行，不能因运行态被拦截。
			sProj.ID: {Id: sProj.ID, Cancel: func() {}},
		},
		SessionList: NewSessionListState(),
	}
	a.ReplaceProjects([]project.Project{{ID: "p1", Name: "Alpha", Path: "/workspace/p1"}})
	a.PushHistory("")
	host := &Host{}

	// 1. 新建分组并自动附带正在运行的项目会话 sProj。
	grp := CreateGroup(a, host, "本周发布", sProj.ID)
	if grp == nil {
		t.Fatal("CreateGroup returned nil")
	}
	gid := grp.ID
	MoveSessionToGroup(a, host, sLoose.ID, gid)
	rt.Data.FlushDB()
	rt.Data.GroupWriter.Flush()

	// 验证 sProj 保留原 ProjectID 与 CWD。
	gotProj, ok := a.FindSession(sProj.ID)
	if !ok || gotProj.GroupID != gid || gotProj.ProjectID != "p1" || gotProj.CWD != "/workspace/p1" {
		t.Fatalf("运行中项目会话入组应保留 ProjectID/CWD：got=%+v", gotProj)
	}

	// 验证分组桶去重：sProj 与 sLoose 只出现在 ByGroup，不重复出现在 ByProject 或 Loose。
	buckets := SidebarGroups(a, host)
	if len(buckets.ByGroup[gid]) != 2 {
		t.Fatalf("expected 2 sessions in group, got %d", len(buckets.ByGroup[gid]))
	}
	if len(buckets.ByProject["p1"]) != 1 || buckets.ByProject["p1"][0].ID != sStayProj.ID {
		t.Fatalf("expected only sStayProj in project p1, got %+v", buckets.ByProject["p1"])
	}
	if len(buckets.Loose) != 0 {
		t.Fatalf("expected 0 loose sessions, got %+v", buckets.Loose)
	}

	// 2. 置顶优先：sProj 置顶后移至 Pinned，同时保留 GroupID；取消置顶后自动回到分组。
	SetSessionPinned(a, host, sProj.ID, true)
	rt.Data.FlushDB()
	buckets = SidebarGroups(a, host)
	if len(buckets.Pinned) != 1 || buckets.Pinned[0].ID != sProj.ID {
		t.Fatalf("expected sProj in Pinned, got %+v", buckets.Pinned)
	}
	if len(buckets.ByGroup[gid]) != 1 || buckets.ByGroup[gid][0].ID != sLoose.ID {
		t.Fatalf("expected only sLoose in group while sProj is pinned, got %+v", buckets.ByGroup[gid])
	}
	SetSessionPinned(a, host, sProj.ID, false)
	rt.Data.FlushDB()
	buckets = SidebarGroups(a, host)
	if len(buckets.ByGroup[gid]) != 2 {
		t.Fatalf("unpinning sProj should restore it to logical group, got %+v", buckets.ByGroup[gid])
	}

	// 3. 安全删除分组：不删不归档，sProj 退回项目 p1，sLoose 退回聊天区，且磁盘同步持久化。
	DeleteGroup(a, host, gid)
	rt.Data.FlushDB()
	rt.Data.GroupWriter.Flush()

	if len(a.SessionList.Groups.Items) != 0 {
		t.Fatalf("expected 0 groups after delete, got %+v", a.SessionList.Groups.Items)
	}
	buckets = SidebarGroups(a, host)
	if len(buckets.ByProject["p1"]) != 2 {
		t.Fatalf("expected sProj restored to project p1 (2 total), got %+v", buckets.ByProject["p1"])
	}
	if len(buckets.Loose) != 1 || buckets.Loose[0].ID != sLoose.ID {
		t.Fatalf("expected sLoose restored to Loose, got %+v", buckets.Loose)
	}

	persistedGroups, err := session.LoadGroups(dataDir)
	if err != nil {
		t.Fatalf("LoadGroups after delete failed: %v", err)
	}
	if len(persistedGroups) != 0 {
		t.Fatalf("expected 0 persisted groups, got %+v", persistedGroups)
	}
	dbSessions, err := store.List(ctx)
	if err != nil {
		t.Fatalf("store.List failed: %v", err)
	}
	for _, item := range dbSessions {
		if item.GroupID != "" || item.Archived {
			t.Fatalf("deleting group must clear GroupID without archiving: %+v", item)
		}
	}
}

func TestGroupDialogUndoRedoAndSave(t *testing.T) {
	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: openSessionTestStore(t)})
	defer rt.Close(time.Second, nil, nil)
	a := &state.App{RT: rt, DataDir: dataDir, SessionList: NewSessionListState()}
	tt := ui.NewTester(func() { BuildGroupDialog(a, nil) }, 640, 420)
	defer tt.Close()
	OpenGroupCreateDialog(a, "")
	tt.Frame()
	dialog := a.SessionList.Groups.Dialog
	if dialog == nil {
		t.Fatal("新建分组弹窗未打开")
	}
	tt.Type("hello")
	if dialog.Draft != "hello" {
		t.Fatalf("输入后分组草稿为 %q", dialog.Draft)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if dialog.Draft != "" {
		t.Fatalf("撤销后分组草稿应为空，仍为 %q", dialog.Draft)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	if dialog.Draft != "hello" {
		t.Fatalf("重做后分组草稿为 %q", dialog.Draft)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	rt.Data.GroupWriter.Flush()
	groups, err := session.LoadGroups(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if a.SessionList.Groups.Dialog != nil || len(groups) != 1 || groups[0].Name != "hello" {
		t.Fatalf("重做后提交应关闭弹窗并只保存一次分组，得到 %v", groups)
	}
	assertCleanSessionSignals(t, tt)
}

func TestSessionMenuMoveToGroupRunningAndQuickCreate(t *testing.T) {
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-run", Title: "运行中讨论", ProjectID: "p1", CWD: "/workspace/p1", MessageCount: 2, UpdatedAt: time.Now().UnixMilli()},
		},
		Views: map[string]*state.SessionView{
			"s-run": {Id: "s-run", Cancel: func() {}},
		},
		SessionList: NewSessionListState(),
	}
	a.ReplaceProjects([]project.Project{{ID: "p1", Name: "Repo", Path: "/workspace/p1"}})
	a.SessionList.Groups.Items = []session.Group{
		{ID: "g1", Name: "冲刺组"},
	}
	host := &Host{}

	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(420), s.Height(420))
		BuildSessionMenu(a, host)
		BuildGroupDialog(a, host)
	}, 420, 420)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })

	// 打开运行中会话的右键菜单，点击「移到分组」（不得因运行态禁用）。
	OpenSessionMenuAtPoint(a, "s-run", ui.Point{X: 40, Y: 40})
	tester.Frame()
	if err := tester.Click(locales.In("zh-Hans").SessionMenuMoveToGroup()); err != nil {
		t.Fatalf("运行中会话菜单中点击「移到分组」失败：%v", err)
	}
	tester.Frame()
	if a.SessionList.Menu == nil || a.SessionList.Menu.Mode != "groups" {
		t.Fatalf("菜单应原地切到 groups 页：%+v", a.SessionList.Menu)
	}

	// 选中已有分组「冲刺组」。
	if err := tester.Click("冲刺组"); err != nil {
		t.Fatalf("点击目标分组失败：%v", err)
	}
	tester.Frame()
	sum, _ := a.FindSession("s-run")
	if sum.GroupID != "g1" || sum.ProjectID != "p1" || sum.CWD != "/workspace/p1" {
		t.Fatalf("点击移入分组后应更新 GroupID 且保持 ProjectID/CWD：%+v", sum)
	}

	// 再次打开菜单 → 移到分组 → 点击「新建分组…」，弹出带附带会话 ID 的建组弹窗。
	OpenSessionMenuAtPoint(a, "s-run", ui.Point{X: 40, Y: 40})
	tester.Frame()
	if err := tester.Click(locales.In("zh-Hans").SessionMenuMoveToGroup()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click(locales.In("zh-Hans").SessionMenuNewGroup()); err != nil {
		t.Fatalf("点击「新建分组…」失败：%v", err)
	}
	tester.Frame()
	if a.SessionList.Groups.Dialog == nil || a.SessionList.Groups.Dialog.AttachSessionID != "s-run" {
		t.Fatalf("应打开带 AttachSessionID 的新建分组弹窗：%+v", a.SessionList.Groups.Dialog)
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestMoveSessionToGroupAsyncGenerationAndRollback(t *testing.T) {
	ctx := context.Background()
	store := openSessionTestStore(t)
	created, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "并发移组"})
	if err != nil {
		t.Fatal(err)
	}
	dispatchCh := make(chan func(), 16)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Store:    store,
		Dispatch: func(fn func()) { dispatchCh <- fn },
	})
	defer rt.Close(time.Second, nil, nil)

	a := &state.App{
		RT:          rt,
		Sessions:    []session.Summary{created},
		SessionList: NewSessionListState(),
	}
	a.SessionList.Groups.Items = []session.Group{
		{ID: "g1", Name: "一"},
		{ID: "g2", Name: "二"},
	}
	host := &Host{}

	barrier := make(chan struct{})
	if !rt.Data.DBWriter.Submit(func() { <-barrier }) {
		t.Fatal("failed to submit barrier")
	}

	// 连续快速移组 g1 -> g2：先到回包被旧代际拦截，最终收敛为 g2。
	MoveSessionToGroup(a, host, created.ID, "g1")
	MoveSessionToGroup(a, host, created.ID, "g2")
	close(barrier)
	drainSessionDispatch(t, dispatchCh, 2)

	got, _ := a.FindSession(created.ID)
	if got.GroupID != "g2" {
		t.Fatalf("expected final groupId g2, got %q", got.GroupID)
	}
}

func TestSessionGroupsDisabledPreservesDataAndHidesMenuEntry(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Sessions: []session.Summary{
			{ID: "s-proj", Title: "项目会话", GroupID: "g1", ProjectID: "p1", CWD: "/workspace/p1", MessageCount: 1, UpdatedAt: now},
			{ID: "s-loose", Title: "散聊会话", GroupID: "g1", MessageCount: 1, UpdatedAt: now - 1000},
		},
		SessionList: NewSessionListState(),
	}
	a.ReplaceProjects([]project.Project{{ID: "p1", Name: "Repo", Path: "/workspace/p1"}})
	a.SessionList.Groups.Items = []session.Group{{ID: "g1", Name: "重点"}}
	host := &Host{}

	// 1. 关闭分组开关：会话自动回到原项目与散聊桶，且原有 GroupID 与分组定义不被破坏。
	a.Prefs.SetSessionGroupsEnabled(false)
	buckets := SidebarGroups(a, host)
	if len(buckets.ByGroup["g1"]) != 0 || len(buckets.AllGroupSessions) != 0 {
		t.Fatalf("关闭分组开关后不应继续按逻辑分组归桶：%+v", buckets.ByGroup)
	}
	if len(buckets.ByProject["p1"]) != 1 || buckets.ByProject["p1"][0].ID != "s-proj" {
		t.Fatalf("关闭分组开关后项目会话应回到原项目桶：%+v", buckets.ByProject["p1"])
	}
	if len(buckets.Loose) != 1 || buckets.Loose[0].ID != "s-loose" {
		t.Fatalf("关闭分组开关后散聊会话应回到聊天桶：%+v", buckets.Loose)
	}
	if got, _ := a.FindSession("s-proj"); got.GroupID != "g1" {
		t.Fatalf("关闭分组开关不得清空既有 GroupID：%+v", got)
	}

	// 2. 会话右键菜单不再展示「移到分组」，且尝试打开建组弹窗会被门控忽略。
	tester := ui.NewTester(func() {
		ui.Box().Style(s.Width(420), s.Height(420))
		BuildSessionMenu(a, host)
	}, 420, 420)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })

	OpenSessionMenuAtPoint(a, "s-proj", ui.Point{X: 40, Y: 40})
	tester.Frame()
	if tester.HasText(locales.In("zh-Hans").SessionMenuMoveToGroup()) {
		t.Fatal("关闭分组开关后右键菜单不应展示「移到分组」")
	}
	OpenGroupCreateDialog(a, "s-proj")
	if a.SessionList.Groups.Dialog != nil {
		t.Fatal("关闭分组开关后不应打开建组弹窗")
	}

	// 3. 重新开启分组开关：原有分组归属与菜单项自动恢复。
	a.Prefs.SetSessionGroupsEnabled(true)
	tester.Frame()
	buckets = SidebarGroups(a, host)
	if len(buckets.ByGroup["g1"]) != 2 {
		t.Fatalf("重新开启分组开关后应恢复原有分组内 2 条会话：%+v", buckets.ByGroup["g1"])
	}
	if !tester.HasText(locales.In("zh-Hans").SessionMenuMoveToGroup()) {
		t.Fatal("重新开启分组开关后右键菜单应恢复「移到分组」")
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestSaveGroupsBlockedAfterUnquarantinedLoadError(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := openSessionTestStore(t)
	s1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	groupsPath := filepath.Join(dataDir, "session_groups.json")
	const originalRaw = `{"groups":[{"id":"orig","name":"原分组"}]}`
	if err := os.WriteFile(groupsPath, []byte(originalRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	defer rt.Close(time.Second, nil, nil)
	rt.Data.BlockGroupSave(errors.New("permission denied"))

	a := &state.App{
		RT:          rt,
		DataDir:     dataDir,
		Sessions:    []session.Summary{s1},
		SessionList: NewSessionListState(),
	}
	// 1. 入口层拦截 CreateGroup：不改内存、不把悬空 GroupID 写入 SQLite、只弹 1 条 error Toast。
	if created := CreateGroup(a, nil, "被阻断分组", s1.ID); created != nil {
		t.Fatalf("写盘阻断期间 CreateGroup 必须返回 nil，got=%+v", created)
	}
	if len(a.SessionList.Groups.Items) != 0 {
		t.Fatalf("写盘阻断期间不得修改内存 Groups，got=%+v", a.SessionList.Groups.Items)
	}
	if len(a.PendingToasts) != 1 || a.PendingToasts[0].Type != "error" {
		t.Fatalf("CreateGroup 阻断时应仅弹出 1 条 error Toast，got=%+v", a.PendingToasts)
	}
	rt.Data.FlushDB()
	if gotSum, gerr := store.Get(ctx, s1.ID); gerr != nil || gotSum.GroupID != "" {
		t.Fatalf("写盘阻断期间不得将悬空 GroupID 写入 SQLite: got=%+v err=%v", gotSum, gerr)
	}

	// 2. 直接 saveGroups 同样被拦截且不覆写磁盘原文件。
	a.PendingToasts = nil
	a.SessionList.Groups.Items = []session.Group{{ID: "new", Name: "新分组"}}
	newView(a, nil).saveGroups()
	rt.Data.GroupWriter.Flush()

	afterRaw, err := os.ReadFile(groupsPath)
	if err != nil || string(afterRaw) != originalRaw {
		t.Fatalf("写盘阻断期间不得覆写 session_groups.json: got=%q err=%v", afterRaw, err)
	}
	if len(a.PendingToasts) != 1 || a.PendingToasts[0].Type != "error" {
		t.Fatalf("写盘阻断时应弹出错误提示 Toast，got=%+v", a.PendingToasts)
	}
}
