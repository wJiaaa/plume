package environment

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

func newGitSectionTester(st *State, host *Host, width, height int) *ui.Tester {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true
	return ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		sections := BuildSections(c, p, m, st, *host)
		ui.Box(c.Key("stage")).Fill().Children(func() {
			BuildCard(c, p, m, st, *host, float32(width), sections)
		})
		ui.Overlay(c, func() {})
		BuildOverlays(c, p, m, st, *host, sections)
	}, width, height)
}

func TestGitActionsInitVisibilityAndClick(t *testing.T) {
	m := testMessages()
	st := &State{}
	var initCWD string
	host := Host{
		SessionID:      "sess-init",
		CWD:            "/work/plain-project",
		HasProject:     false,
		Reduced:        true,
		Prefs:          Prefs{Open: true},
		GitRepoChecked: true,
		GitIsRepo:      false,
		OnInitGit: func(cwd string) {
			initCWD = cwd
		},
	}

	tester := newGitSectionTester(st, &host, 720, 480)
	tester.Frame()
	if tester.HasText(m.EnvGitInit()) {
		t.Fatalf("无项目聊天目录不应显示「初始化 Git」，画面=%q", tester.Texts())
	}

	// 属于项目目录但非 Git 仓库：出现「初始化 Git」，点击触发回调。
	host.HasProject = true
	tester.Frame()
	if !tester.HasText(m.EnvGitInit()) {
		t.Fatalf("非 Git 项目目录应显示 %q，画面=%q", m.EnvGitInit(), tester.Texts())
	}
	if err := tester.Click(m.EnvGitInit()); err != nil {
		t.Fatalf("点击「初始化 Git」失败: %v", err)
	}
	if initCWD != "/work/plain-project" {
		t.Fatalf("OnInitGit cwd=%q, want /work/plain-project", initCWD)
	}

	// 初始化进行中显示进行中文案且禁用点击。
	initCWD = ""
	st.GitWork.Initializing = true
	tester.Frame()
	if !tester.HasText(m.EnvGitInitializing()) {
		t.Fatalf("初始化中应显示 %q，画面=%q", m.EnvGitInitializing(), tester.Texts())
	}
	if rect, ok := tester.Find(m.EnvGitInitializing()); ok {
		tester.ClickAt(rect.X+rect.W/2, rect.Y+rect.H/2)
		tester.Frame()
	}
	if initCWD != "" {
		t.Fatalf("初始化进行中点击不应重复触发 OnInitGit")
	}
}

func TestGitBranchWorktreeReadonlyRow(t *testing.T) {
	st := &State{}
	loadCalled := false
	host := Host{
		SessionID:      "sess-wt",
		CWD:            "/work/wt",
		HasProject:     true,
		Reduced:        true,
		Prefs:          Prefs{Open: true},
		GitRepoChecked: true,
		GitIsRepo:      true,
		GitStatus: &gitutil.Status{
			IsRepo:      true,
			Branch:      DefaultWorktreeBranchPrefix + "1234abcd",
			RemoteState: gitutil.RemoteNone,
		},
		OnLoadBranches: func(string) { loadCalled = true },
	}

	tester := newGitSectionTester(st, &host, 720, 480)
	tester.Frame()

	branch := DefaultWorktreeBranchPrefix + "1234abcd"
	rect, ok := tester.Find(branch)
	if !ok {
		t.Fatalf("worktree 会话分支应只读渲染分支名 %q，画面=%q", branch, tester.Texts())
	}
	tester.ClickAt(rect.X+rect.W/2, rect.Y+rect.H/2)
	tester.Frame()
	if st.BranchMenu || loadCalled {
		t.Fatalf("worktree 只读分支行点击不应展开菜单或拉取分支列表: menu=%v load=%v", st.BranchMenu, loadCalled)
	}
}

func TestGitBranchMenuSearchSwitchAndCreate(t *testing.T) {
	m := testMessages()
	st := &State{}
	var loadedCWD, switchedBranch, createdBranch string
	host := Host{
		SessionID:      "sess-br",
		CWD:            "/work/repo",
		HasProject:     true,
		Reduced:        true,
		Prefs:          Prefs{Open: true},
		GitRepoChecked: true,
		GitIsRepo:      true,
		GitStatus: &gitutil.Status{
			IsRepo:      true,
			Branch:      "main",
			Upstream:    "origin/main",
			Ahead:       2,
			Behind:      1,
			RemoteState: gitutil.RemoteTracking,
		},
		OnLoadBranches: func(cwd string) { loadedCWD = cwd },
		OnSwitchBranch: func(_, b string) { switchedBranch = b },
		OnCreateBranch: func(_, b string) { createdBranch = b },
	}

	tester := newGitSectionTester(st, &host, 760, 520)
	tester.Frame()

	// 点击分支行展开菜单并触发 OnLoadBranches（未加载前显示骨架）。
	if err := tester.Click(m.EnvGitBranchLabel("main")); err != nil {
		t.Fatalf("点击分支行失败: %v", err)
	}
	tester.Frame()
	if !st.BranchMenu || loadedCWD != "/work/repo" {
		t.Fatalf("点击分支行应展开菜单并回调 OnLoadBranches: open=%v cwd=%q", st.BranchMenu, loadedCWD)
	}

	// 注入分支列表：展示本地与远端分组，并可切换分支。
	host.GitBranches = &gitutil.BranchList{
		Current: "main",
		Local:   []string{"main", "feat/ui"},
		Remote:  []string{"origin/release"},
	}
	tester.Frame()
	if !tester.HasText("feat/ui") || !tester.HasText("origin/release") || !tester.HasText(m.BranchMenuRemoteSection()) {
		t.Fatalf("分支菜单应列出本地与远端分支，画面=%q", tester.Texts())
	}

	if err := tester.Click("feat/ui"); err != nil {
		t.Fatalf("点击本地分支 feat/ui 失败: %v", err)
	}
	tester.Frame()
	if st.BranchMenu || switchedBranch != "feat/ui" {
		t.Fatalf("点击分支应关闭菜单并切换: open=%v switched=%q", st.BranchMenu, switchedBranch)
	}

	// 再次展开，输入不存在的新分支名：顶部显示创建项并回调 OnCreateBranch。
	if err := tester.Click(m.EnvGitBranchLabel("main")); err != nil {
		t.Fatalf("再次展开分支菜单失败: %v", err)
	}
	tester.Frame()
	st.BranchQuery = "feat new card"
	tester.Frame()
	wantCreate := m.EnvGitCreateBranch("feat-new-card")
	if !tester.HasText(wantCreate) {
		t.Fatalf("输入新分支后应显示 %q，画面=%q", wantCreate, tester.Texts())
	}
	if err := tester.Click(wantCreate); err != nil {
		t.Fatalf("点击新建分支项失败: %v", err)
	}
	tester.Frame()
	if st.BranchMenu || createdBranch != "feat-new-card" {
		t.Fatalf("点击新建项应关闭菜单并回调 OnCreateBranch: open=%v created=%q", st.BranchMenu, createdBranch)
	}
}

func TestGitActionsQuickActionDefaultConfirmAndMenu(t *testing.T) {
	m := testMessages()
	st := &State{}
	var ranActions []GitActionKind
	var openedCommitCWD string
	var refreshedCWD string

	host := Host{
		SessionID:      "sess-act",
		CWD:            "/work/repo",
		HasProject:     true,
		Reduced:        true,
		Prefs:          Prefs{Open: true},
		GitRepoChecked: true,
		GitIsRepo:      true,
		GitStatus: &gitutil.Status{
			IsRepo:          true,
			Branch:          "feat/demo",
			IsDefaultBranch: false,
			RemoteState:     gitutil.RemoteTracking,
			Remote:          "origin",
			Upstream:        "origin/feat/demo",
			Changes:         []gitutil.FileChange{{Path: "a.go", Unstaged: true}},
		},
		OnRefreshGit:       func(cwd string) { refreshedCWD = cwd },
		OnOpenCommitDialog: func(cwd string) { openedCommitCWD = cwd },
		OnGitAction: func(_ string, action GitActionKind, _ string) {
			ranActions = append(ranActions, action)
		},
	}

	tester := newGitSectionTester(st, &host, 760, 520)
	tester.Frame()

	// 1. 非默认分支有改动且可推送：主按钮为「提交并推送」，左击直接触发。
	if err := tester.Click(m.EnvGitCommitAndPush()); err != nil {
		t.Fatalf("点击主按钮「提交并推送」失败: %v", err)
	}
	if len(ranActions) != 1 || ranActions[0] != GitActionCommitPush {
		t.Fatalf("非默认分支应直接触发 commit_push，实际=%v", ranActions)
	}

	// 2. 行内成功反馈显示并在 6 秒后自动过期。
	st.GitWork.InlineSuccess = m.EnvGitCommittedAndPushed()
	tester.Frame()
	if !tester.HasText(m.EnvGitCommittedAndPushed()) {
		t.Fatalf("应展示行内成功反馈 %q，画面=%q", m.EnvGitCommittedAndPushed(), tester.Texts())
	}
	tester.Advance(inlineSuccessDuration + 100*time.Millisecond)
	tester.Frame()
	if st.GitWork.InlineSuccess != "" {
		t.Fatalf("6 秒后行内成功反馈应自动清空，实际=%q", st.GitWork.InlineSuccess)
	}

	// 3. 默认分支：点击主按钮先弹二次确认框，取消不执行，确认才执行。
	ranActions = nil
	host.GitStatus.Branch = "main"
	host.GitStatus.IsDefaultBranch = true
	tester.Frame()

	if err := tester.Click(m.EnvGitCommitAndPush()); err != nil {
		t.Fatalf("默认分支点击主按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmDefault == nil || !st.HasOpenOverlay() {
		t.Fatalf("默认分支提交并推送应打开二次确认弹窗")
	}
	if !tester.HasText(m.EnvGitDefaultBranchTitle()) || !tester.HasText(m.EnvGitDefaultBranchCommitPushBody("main")) {
		t.Fatalf("确认弹窗应展示标题与正文，画面=%q", tester.Texts())
	}
	if len(ranActions) != 0 {
		t.Fatalf("未确认前不得执行 Git 动作: %v", ranActions)
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击取消按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmDefault != nil || len(ranActions) != 0 {
		t.Fatalf("取消后应关闭确认框且不执行动作: confirm=%v actions=%v", st.GitWork.ConfirmDefault, ranActions)
	}

	// 再次点击并确认执行。
	if err := tester.Click(m.EnvGitCommitAndPush()); err != nil {
		t.Fatalf("再次点击主按钮失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.EnvGitDefaultBranchConfirm()); err != nil {
		t.Fatalf("点击确认推送按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmDefault != nil || len(ranActions) != 1 || ranActions[0] != GitActionCommitPush {
		t.Fatalf("确认后应关闭弹窗并执行 commit_push: confirm=%v actions=%v", st.GitWork.ConfirmDefault, ranActions)
	}

	// 4. 右半下拉菜单：展开触发 OnRefreshGit，点击「提交」打开提交弹窗；落后上游时顶部显示提醒且推送禁用。
	if err := tester.Click(m.EnvGitMoreActions()); err != nil {
		t.Fatalf("点击右半下拉箭头失败: %v", err)
	}
	tester.Frame()
	if !st.GitActionsMenu || refreshedCWD != "/work/repo" {
		t.Fatalf("展开下拉菜单应刷新 Git 状态: open=%v refreshed=%q", st.GitActionsMenu, refreshedCWD)
	}
	if err := tester.Click(m.GitCommit()); err != nil {
		t.Fatalf("点击下拉菜单中的「提交」失败: %v", err)
	}
	tester.Frame()
	if st.GitActionsMenu || openedCommitCWD != "/work/repo" {
		t.Fatalf("点击菜单「提交」应关闭菜单并调用 OnOpenCommitDialog: open=%v cwd=%q", st.GitActionsMenu, openedCommitCWD)
	}

	// 干净且落后上游：菜单应显示落后提醒条，推送项禁用不触发。
	ranActions = nil
	host.GitStatus.Changes = nil
	host.GitStatus.Behind = 3
	host.GitStatus.Ahead = 0
	tester.Frame()
	if err := tester.Click(m.EnvGitMoreActions()); err != nil {
		t.Fatalf("落后态打开下拉菜单失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText(m.EnvGitBehindBanner(3)) {
		t.Fatalf("干净落后态菜单顶部应显示提醒 %q，画面=%q", m.EnvGitBehindBanner(3), tester.Texts())
	}
	if pushRect, ok := tester.Find(m.GitPush()); ok {
		tester.ClickAt(pushRect.X+pushRect.W/2, pushRect.Y+pushRect.H/2)
		tester.Frame()
	}
	if len(ranActions) != 0 {
		t.Fatalf("禁用状态的推送菜单项点击不应触发动作: %v", ranActions)
	}
}

func TestGitSectionsRightClickHideAndRestore(t *testing.T) {
	m := testMessages()
	st := &State{}
	prefs := Prefs{Open: true}
	host := Host{
		SessionID:      "sess-hide",
		CWD:            "/work/repo",
		HasProject:     true,
		Reduced:        true,
		Prefs:          prefs,
		GitRepoChecked: true,
		GitIsRepo:      true,
		GitStatus: &gitutil.Status{
			IsRepo:      true,
			Branch:      "feat/hide-me",
			RemoteState: gitutil.RemoteNone,
			Changes:     []gitutil.FileChange{{Path: "x.go", Unstaged: true}},
		},
		OnSavePrefs: func(next Prefs) { prefs = next },
	}

	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		host.Prefs = prefs
		c.Root().Background(p.Shell)
		sections := BuildSections(c, p, m, st, host)
		ui.Box(c.Key("stage")).Fill().Children(func() {
			BuildCard(c, p, m, st, host, 760, sections)
		})
		ui.Overlay(c, func() {})
		BuildOverlays(c, p, m, st, host, sections)
	}, 760, 520)
	tester.Frame()

	brRect, ok := tester.Find("feat/hide-me")
	if !ok {
		t.Fatalf("初始应渲染分支行 feat/hide-me，画面=%q", tester.Texts())
	}
	if !tester.HasText(m.GitCommit()) {
		t.Fatalf("初始应渲染 Git 操作行 %q，画面=%q", m.GitCommit(), tester.Texts())
	}

	// 右键卡片打开显隐菜单，独立隐藏「分支」与「Git 操作」。
	tester.RightClickAt(brRect.X+brRect.W/2, brRect.Y+brRect.H/2)
	tester.Frame()
	if !st.SectionsMenu {
		t.Fatalf("右键卡片应打开显隐菜单")
	}
	if err := tester.Click(m.EnvSectionBranch()); err != nil {
		t.Fatalf("点击隐藏「分支」失败: %v", err)
	}
	tester.Frame()
	if !prefs.IsHidden(SectionGitBranch) || tester.HasText("feat/hide-me") {
		t.Fatalf("隐藏分支后分支行应消失: hidden=%v texts=%q", prefs.Hidden, tester.Texts())
	}
	if !tester.HasText(m.GitCommit()) {
		t.Fatalf("隐藏分支后 Git 操作行仍应保留，画面=%q", tester.Texts())
	}

	if err := tester.Click(m.EnvSectionGitActions()); err != nil {
		t.Fatalf("点击隐藏「Git 操作」失败: %v", err)
	}
	tester.Frame()
	if !prefs.IsHidden(SectionGitActions) || !tester.HasText(m.EnvChooseSections()) {
		t.Fatalf("隐藏全部有内容分区后应展示空态按钮 %q，画面=%q", m.EnvChooseSections(), tester.Texts())
	}

	// 再次勾选恢复「分支」与「Git 操作」。
	if err := tester.Click(m.EnvSectionBranch()); err != nil {
		t.Fatalf("恢复「分支」失败: %v", err)
	}
	if err := tester.Click(m.EnvSectionGitActions()); err != nil {
		t.Fatalf("恢复「Git 操作」失败: %v", err)
	}
	tester.Frame()
	if prefs.IsHidden(SectionGitBranch) || prefs.IsHidden(SectionGitActions) {
		t.Fatalf("恢复后两节均不应再隐藏: %+v", prefs.Hidden)
	}
	if !tester.HasText("feat/hide-me") || !tester.HasText(m.GitCommit()) {
		t.Fatalf("恢复后两节内容应重新可见，画面=%q", tester.Texts())
	}
}
