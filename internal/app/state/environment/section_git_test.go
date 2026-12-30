package environment

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/ui/tokens/theme"
)

func newGitSectionTester(st *State, host *Host, hostRev *ui.Signal[int], width, height float32) *ui.Tester {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true
	return ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.DynamicOn(hostRev.Get, func(int) {
			cur := *host
			sections := BuildSections(m, st, cur)
			ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildCard(m, st, cur, width, sections)
			})
			ui.Overlay(func() {})
			BuildOverlays(m, st, cur, sections)
		})
	}, width, height)
}

func TestGitActionsInitVisibilityAndClick(t *testing.T) {
	m := testMessages()
	st := &State{}
	hostRev := ui.NewSignal(0)
	var initCWD string
	host := Host{
		ContextHost: ContextHost{
			SessionID:  "sess-init",
			CWD:        "/work/plain-project",
			HasProject: false,
			Reduced:    true,
			Prefs:      func() Prefs { return Prefs{Open: true} },
		},
		GitStatusHost: GitStatusHost{
			GitRepoChecked: true,
			GitIsRepo:      false,
		},
		GitActionsHost: GitActionsHost{
			OnInitGit: func(cwd string) {
				initCWD = cwd
			},
		},
	}

	tester := newGitSectionTester(st, &host, hostRev, 720, 480)
	tester.Frame()
	if tester.HasText(m.EnvGitInit()) {
		t.Fatalf("无项目聊天目录不应显示「初始化 Git」，画面=%q", tester.Texts())
	}

	host.HasProject = true
	hostRev.Set(hostRev.Peek() + 1)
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

	initCWD = ""
	st.GitWork.Initializing = true
	st.Touch()
	tester.Frame()
	if !tester.HasText(m.EnvGitInitializing()) {
		t.Fatalf("初始化中应显示 %q，画面=%q", m.EnvGitInitializing(), tester.Texts())
	}
	if rect, ok := tester.Find(m.EnvGitInitializing()); ok {
		tester.ClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
		tester.Frame()
	}
	if initCWD != "" {
		t.Fatalf("初始化进行中点击不应重复触发 OnInitGit")
	}
}

func TestGitBranchWorktreeReadonlyRow(t *testing.T) {
	st := &State{}
	hostRev := ui.NewSignal(0)
	loadCalled := false
	host := Host{
		ContextHost: ContextHost{
			SessionID:  "sess-wt",
			CWD:        "/work/wt",
			HasProject: true,
			Reduced:    true,
			Prefs:      func() Prefs { return Prefs{Open: true} },
		},
		GitStatusHost: GitStatusHost{
			GitRepoChecked: true,
			GitIsRepo:      true,
			GitStatus: &gitutil.Status{
				IsRepo:      true,
				Branch:      DefaultWorktreeBranchPrefix + "1234abcd",
				RemoteState: gitutil.RemoteNone,
			},
		},
		GitActionsHost: GitActionsHost{
			OnLoadBranches: func(string) { loadCalled = true },
		},
	}

	tester := newGitSectionTester(st, &host, hostRev, 720, 480)
	tester.Frame()

	branch := DefaultWorktreeBranchPrefix + "1234abcd"
	rect, ok := tester.Find(branch)
	if !ok {
		t.Fatalf("worktree 会话分支应只读渲染分支名 %q，画面=%q", branch, tester.Texts())
	}
	tester.ClickAt(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	tester.Frame()
	if st.BranchMenu || loadCalled {
		t.Fatalf("worktree 只读分支行点击不应展开菜单或拉取分支列表: menu=%v load=%v", st.BranchMenu, loadCalled)
	}
}

func TestGitBranchMenuSearchSwitchAndCreate(t *testing.T) {
	m := testMessages()
	st := &State{}
	hostRev := ui.NewSignal(0)
	branchesSig := ui.NewSignalFunc[*gitutil.BranchList](nil, nil)
	var loadedCWD, switchedBranch, createdBranch string
	host := Host{
		ContextHost: ContextHost{
			SessionID:  "sess-br",
			CWD:        "/work/repo",
			HasProject: true,
			Reduced:    true,
			Prefs:      func() Prefs { return Prefs{Open: true} },
		},
		GitStatusHost: GitStatusHost{
			GitRepoChecked: true,
			GitIsRepo:      true,
			GitBranches:    branchesSig.Get,
			GitStatus: &gitutil.Status{
				IsRepo:      true,
				Branch:      "main",
				Upstream:    "origin/main",
				Ahead:       2,
				Behind:      1,
				RemoteState: gitutil.RemoteTracking,
			},
		},
		GitActionsHost: GitActionsHost{
			OnLoadBranches: func(cwd string) { loadedCWD = cwd },
			OnSwitchBranch: func(_, b string) { switchedBranch = b },
			OnCreateBranch: func(_, b string) { createdBranch = b },
		},
	}

	tester := newGitSectionTester(st, &host, hostRev, 760, 520)
	tester.Frame()

	if err := tester.Click(m.EnvGitBranchLabel("main")); err != nil {
		t.Fatalf("点击分支行失败: %v", err)
	}
	tester.Frame()
	if !st.BranchMenu || loadedCWD != "/work/repo" {
		t.Fatalf("点击分支行应展开菜单并回调 OnLoadBranches: open=%v cwd=%q", st.BranchMenu, loadedCWD)
	}

	branchesSig.Set(&gitutil.BranchList{
		Current: "main",
		Local:   []string{"main", "feat/ui"},
		Remote:  []string{"origin/release"},
	})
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

	if err := tester.Click(m.EnvGitBranchLabel("main")); err != nil {
		t.Fatalf("再次展开分支菜单失败: %v", err)
	}
	tester.Frame()
	st.SetBranchQuery("feat new card")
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
	hostRev := ui.NewSignal(0)
	var ranActions []GitActionKind
	var openedCommitCWD string
	var refreshedCWD string

	host := Host{
		ContextHost: ContextHost{
			SessionID:  "sess-act",
			CWD:        "/work/repo",
			HasProject: true,
			Reduced:    true,
			Prefs:      func() Prefs { return Prefs{Open: true} },
		},
		GitStatusHost: GitStatusHost{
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
		},
		GitActionsHost: GitActionsHost{
			OnRefreshGit:       func(cwd string) { refreshedCWD = cwd },
			OnOpenCommitDialog: func(cwd string) { openedCommitCWD = cwd },
			OnGitAction: func(_ string, action GitActionKind, _ string) {
				ranActions = append(ranActions, action)
			},
		},
	}

	tester := newGitSectionTester(st, &host, hostRev, 760, 520)
	tester.Frame()

	if err := tester.Click(m.EnvGitCommitAndPush()); err != nil {
		t.Fatalf("点击主按钮「提交并推送」失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction == nil || !st.HasOpenOverlay() {
		t.Fatalf("非默认分支提交并推送也应先打开二次确认弹窗")
	}
	if !tester.HasText(m.EnvGitConfirmCommitPushTitle()) || !tester.HasText(m.EnvGitConfirmCommitPushBody("feat/demo")) {
		t.Fatalf("常规分支确认弹窗文案缺失，画面=%q", tester.Texts())
	}
	if len(ranActions) != 0 {
		t.Fatalf("未确认前不得执行 Git 动作: %v", ranActions)
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击取消按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction != nil || len(ranActions) != 0 {
		t.Fatalf("取消后应关闭确认框且不执行动作: confirm=%v actions=%v", st.GitWork.ConfirmAction, ranActions)
	}

	if err := tester.Click(m.EnvGitCommitAndPush()); err != nil {
		t.Fatalf("再次点击主按钮「提交并推送」失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.EnvGitConfirmCommitPushOk()); err != nil {
		t.Fatalf("点击确认提交并推送按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction != nil || len(ranActions) != 1 || ranActions[0] != GitActionCommitPush {
		t.Fatalf("确认后应关闭弹窗并执行 commit_push: confirm=%v actions=%v", st.GitWork.ConfirmAction, ranActions)
	}

	st.GitWork.InlineSuccess = m.EnvGitCommittedAndPushed()
	st.Touch()
	tester.Frame()
	if !tester.HasText(m.EnvGitCommittedAndPushed()) {
		t.Fatalf("应展示行内成功反馈 %q，画面=%q", m.EnvGitCommittedAndPushed(), tester.Texts())
	}
	tester.Advance(inlineSuccessDuration + 100*time.Millisecond)
	tester.Frame()
	if st.GitWork.InlineSuccess != "" {
		t.Fatalf("6 秒后行内成功反馈应自动清空，实际=%q", st.GitWork.InlineSuccess)
	}

	ranActions = nil
	host.GitStatus.Branch = "main"
	host.GitStatus.IsDefaultBranch = true
	hostRev.Set(hostRev.Peek() + 1)
	tester.Frame()

	if err := tester.Click(m.EnvGitCommitAndPush()); err != nil {
		t.Fatalf("默认分支点击主按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction == nil || !st.HasOpenOverlay() {
		t.Fatalf("默认分支提交并推送应打开二次确认弹窗")
	}
	if !tester.HasText(m.EnvGitDefaultBranchTitle()) || !tester.HasText(m.EnvGitDefaultBranchCommitPushBody("main")) {
		t.Fatalf("确认弹窗应展示默认分支标题与正文，画面=%q", tester.Texts())
	}
	if len(ranActions) != 0 {
		t.Fatalf("未确认前不得执行 Git 动作: %v", ranActions)
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击取消按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction != nil || len(ranActions) != 0 {
		t.Fatalf("取消后应关闭确认框且不执行动作: confirm=%v actions=%v", st.GitWork.ConfirmAction, ranActions)
	}

	if err := tester.Click(m.EnvGitCommitAndPush()); err != nil {
		t.Fatalf("再次点击主按钮失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.EnvGitDefaultBranchConfirm()); err != nil {
		t.Fatalf("点击确认推送按钮失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction != nil || len(ranActions) != 1 || ranActions[0] != GitActionCommitPush {
		t.Fatalf("确认后应关闭弹窗并执行 commit_push: confirm=%v actions=%v", st.GitWork.ConfirmAction, ranActions)
	}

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
	if st.GitActionsMenu || st.GitWork.ConfirmAction != nil || openedCommitCWD != "/work/repo" {
		t.Fatalf("点击菜单「提交」应关闭菜单并直接打开提交弹窗: open=%v confirm=%v cwd=%q",
			st.GitActionsMenu, st.GitWork.ConfirmAction, openedCommitCWD)
	}

	// 非默认分支经下拉菜单点击「推送」与「拉取」均须先弹确认弹窗。
	ranActions = nil
	host.GitStatus.Branch = "feat/demo"
	host.GitStatus.IsDefaultBranch = false
	host.GitStatus.Upstream = "origin/feat/demo"
	host.GitStatus.Ahead = 2
	host.GitStatus.Behind = 0
	hostRev.Set(hostRev.Peek() + 1)
	tester.Frame()
	if err := tester.Click(m.EnvGitMoreActions()); err != nil {
		t.Fatalf("打开下拉菜单失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.GitPush()); err != nil {
		t.Fatalf("点击下拉菜单「推送」失败: %v", err)
	}
	tester.Frame()
	if st.GitActionsMenu || st.GitWork.ConfirmAction == nil || st.GitWork.ConfirmAction.Action != GitActionPush {
		t.Fatalf("菜单点击推送应关闭菜单并打开推送确认框: menu=%v confirm=%+v", st.GitActionsMenu, st.GitWork.ConfirmAction)
	}
	if !tester.HasText(m.EnvGitConfirmPushTitle()) || !tester.HasText(m.EnvGitConfirmPushBody("feat/demo")) {
		t.Fatalf("推送确认框文案缺失，画面=%q", tester.Texts())
	}
	if err := tester.Click(m.EnvGitConfirmPushOk()); err != nil {
		t.Fatalf("点击确认推送失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction != nil || len(ranActions) != 1 || ranActions[0] != GitActionPush {
		t.Fatalf("确认推送后应执行 push: confirm=%v actions=%v", st.GitWork.ConfirmAction, ranActions)
	}

	ranActions = nil
	if err := tester.Click(m.EnvGitMoreActions()); err != nil {
		t.Fatalf("再次打开下拉菜单失败: %v", err)
	}
	tester.Frame()
	if err := tester.Click(m.GitPull()); err != nil {
		t.Fatalf("点击下拉菜单「拉取」失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction == nil || st.GitWork.ConfirmAction.Action != GitActionPull {
		t.Fatalf("菜单点击拉取应打开拉取确认框: confirm=%+v", st.GitWork.ConfirmAction)
	}
	if !tester.HasText(m.EnvGitConfirmPullTitle()) || !tester.HasText(m.EnvGitConfirmPullBody("feat/demo")) {
		t.Fatalf("拉取确认框文案缺失，画面=%q", tester.Texts())
	}
	if err := tester.Click(m.EnvGitConfirmPullOk()); err != nil {
		t.Fatalf("点击确认拉取失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction != nil || len(ranActions) != 1 || ranActions[0] != GitActionPull {
		t.Fatalf("确认拉取后应执行 pull: confirm=%v actions=%v", st.GitWork.ConfirmAction, ranActions)
	}

	// 游离 HEAD 下主按钮「提交」应弹出游离 HEAD 提交确认框，确认后执行 commit。
	ranActions = nil
	host.GitStatus.Branch = "@a1b2c3d"
	host.GitStatus.Head = "a1b2c3d"
	host.GitStatus.RemoteState = gitutil.RemoteDetached
	host.GitStatus.Changes = []gitutil.FileChange{{Path: "a.go", Unstaged: true}}
	hostRev.Set(hostRev.Peek() + 1)
	tester.Frame()
	if err := tester.Click(m.GitCommit()); err != nil {
		t.Fatalf("游离 HEAD 点击主按钮「提交」失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction == nil || st.GitWork.ConfirmAction.Action != GitActionCommit || st.GitWork.ConfirmAction.Branch != "" {
		t.Fatalf("游离 HEAD 提交应打开无分支名确认框: confirm=%+v", st.GitWork.ConfirmAction)
	}
	if !tester.HasText(m.EnvGitConfirmCommitDetachedBody()) {
		t.Fatalf("游离 HEAD 确认框应展示游离 HEAD 文案，画面=%q", tester.Texts())
	}
	if err := tester.Click(m.EnvGitConfirmCommitOk()); err != nil {
		t.Fatalf("点击确认提交失败: %v", err)
	}
	tester.Frame()
	if st.GitWork.ConfirmAction != nil || len(ranActions) != 1 || ranActions[0] != GitActionCommit {
		t.Fatalf("确认后应执行 commit: confirm=%v actions=%v", st.GitWork.ConfirmAction, ranActions)
	}

	ranActions = nil
	host.GitStatus.Branch = "main"
	host.GitStatus.Head = ""
	host.GitStatus.IsDefaultBranch = true
	host.GitStatus.RemoteState = gitutil.RemoteTracking
	host.GitStatus.Upstream = "origin/main"
	host.GitStatus.Changes = nil
	host.GitStatus.Behind = 3
	host.GitStatus.Ahead = 0
	hostRev.Set(hostRev.Peek() + 1)
	tester.Frame()
	if err := tester.Click(m.EnvGitMoreActions()); err != nil {
		t.Fatalf("落后态打开下拉菜单失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText(m.EnvGitBehindBanner(3)) {
		t.Fatalf("干净落后态菜单顶部应显示提醒 %q，画面=%q", m.EnvGitBehindBanner(3), tester.Texts())
	}
	if pushRect, ok := tester.Find(m.GitPush()); ok {
		tester.ClickAt(ui.Point{X: pushRect.X + pushRect.W/2, Y: pushRect.Y + pushRect.H/2})
		tester.Frame()
	}
	if len(ranActions) != 0 || st.GitWork.ConfirmAction != nil {
		t.Fatalf("禁用状态的推送菜单项点击不应触发动作或确认框: actions=%v confirm=%+v", ranActions, st.GitWork.ConfirmAction)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("存在未跟踪信号读取: %v", u)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无依赖 Effect: %v", se)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("存在构建期信号写入: %v", ow)
	}
}

func TestGitSectionsRightClickHideAndRestore(t *testing.T) {
	m := testMessages()
	st := &State{}
	prefsSig := ui.NewSignalFunc(Prefs{Open: true}, nil)
	host := Host{
		ContextHost: ContextHost{
			SessionID:   "sess-hide",
			CWD:         "/work/repo",
			HasProject:  true,
			Reduced:     true,
			Prefs:       prefsSig.Get,
			OnSavePrefs: func(next Prefs) { prefsSig.Set(next) },
		},
		GitStatusHost: GitStatusHost{
			GitRepoChecked: true,
			GitIsRepo:      true,
			GitStatus: &gitutil.Status{
				IsRepo:      true,
				Branch:      "feat/hide-me",
				RemoteState: gitutil.RemoteNone,
				Changes:     []gitutil.FileChange{{Path: "x.go", Unstaged: true}},
			},
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		sections := BuildSections(m, st, host)
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCard(m, st, host, 760, sections)
		})
		ui.Overlay(func() {})
		BuildOverlays(m, st, host, sections)
	}, 760, 520)
	tester.Frame()

	brRect, ok := tester.Find("feat/hide-me")
	if !ok {
		t.Fatalf("初始应渲染分支行 feat/hide-me，画面=%q", tester.Texts())
	}
	if !tester.HasText(m.GitCommit()) {
		t.Fatalf("初始应渲染 Git 操作行 %q，画面=%q", m.GitCommit(), tester.Texts())
	}

	tester.RightClickAt(ui.Point{X: brRect.X + brRect.W/2, Y: brRect.Y + brRect.H/2})
	tester.Frame()
	if !st.SectionsMenu {
		t.Fatalf("右键卡片应打开显隐菜单")
	}
	if err := tester.Click(m.EnvSectionBranch()); err != nil {
		t.Fatalf("点击隐藏「分支」失败: %v", err)
	}
	tester.Frame()
	if !prefsSig.Peek().IsHidden(SectionGitBranch) || tester.HasText("feat/hide-me") {
		t.Fatalf("隐藏分支后分支行应消失: hidden=%v texts=%q", prefsSig.Peek().Hidden, tester.Texts())
	}
	if !tester.HasText(m.GitCommit()) {
		t.Fatalf("隐藏分支后 Git 操作行仍应保留，画面=%q", tester.Texts())
	}

	if err := tester.Click(m.EnvSectionGitActions()); err != nil {
		t.Fatalf("点击隐藏「Git 操作」失败: %v", err)
	}
	tester.Frame()
	if !prefsSig.Peek().IsHidden(SectionGitActions) || !tester.HasText(m.EnvChooseSections()) {
		t.Fatalf("隐藏全部有内容分区后应展示空态按钮 %q，画面=%q", m.EnvChooseSections(), tester.Texts())
	}

	if err := tester.Click(m.EnvSectionBranch()); err != nil {
		t.Fatalf("恢复「分支」失败: %v", err)
	}
	if err := tester.Click(m.EnvSectionGitActions()); err != nil {
		t.Fatalf("恢复「Git 操作」失败: %v", err)
	}
	tester.Frame()
	if prefsSig.Peek().IsHidden(SectionGitBranch) || prefsSig.Peek().IsHidden(SectionGitActions) {
		t.Fatalf("恢复后两节均不应再隐藏: %+v", prefsSig.Peek().Hidden)
	}
	if !tester.HasText("feat/hide-me") || !tester.HasText(m.GitCommit()) {
		t.Fatalf("恢复后两节内容应重新可见，画面=%q", tester.Texts())
	}
}
