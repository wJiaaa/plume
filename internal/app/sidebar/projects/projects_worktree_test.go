// projects_worktree_test.go 回归验证工作区栏的新对话 Worktree 开关记忆、非 Git 隐藏与已有会话委托渲染。
package projects

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestWorkspaceBarWorktreeToggleAndDelegation(t *testing.T) {
	gitDir := t.TempDir()
	nonGitDir := t.TempDir()

	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(func()) {}}),
		Projects: []project.Project{
			{ID: "p-git", Name: "GitProj", Path: gitDir},
			{ID: "p-plain", Name: "PlainProj", Path: nonGitDir},
		},
		Workspace: state.WorkspaceUIState{
			WorkspaceCache: map[string]*state.WorkspaceCacheEntry{
				gitDir:    {HasGit: true, GitStatus: gitutil.Status{IsRepo: true, Root: gitDir, Branch: "main"}},
				nonGitDir: {HasGit: true, GitStatus: gitutil.Status{IsRepo: false}},
			},
			GitStatusPath: gitDir,
			GitStatus:     &gitutil.Status{IsRepo: true, Root: gitDir, Branch: "main"},
		},
	}
	a.Prefs.SelectedProjectID = "p-git"

	barDelegated := false
	var delegatedSID string
	host := &Host{
		BuildWorktreeComposerBar: func(c *ui.Context, p theme.Palette, sid string) {
			barDelegated = true
			delegatedSID = sid
			ui.Text(c, "wt-chip-delegated-"+sid)
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	v := &view{App: a, host: host}

	// 1. 新对话首条前 Git 项目展示 Worktree 开关，点击切换并写入偏好记忆。
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		v.buildComposerWorkspaceBarFor(c, p, nil)
	}, 640, 100)
	tester.Frame()
	if err := tester.Click(locales.WtToggleLabel()); err != nil {
		t.Fatalf("Git 项目新对话应展示工作树开关：%v (texts=%v)", err, tester.Texts())
	}
	if !a.Prefs.WorktreeEnabledForProject("p-git") {
		t.Fatal("点击工作树开关后应按项目记忆开启状态")
	}

	// 2. 切到非 Git 项目应隐藏开关。
	a.Prefs.SelectedProjectID = "p-plain"
	tester.Frame()
	if strings.Contains(strings.Join(tester.Texts(), "\n"), locales.WtToggleLabel()) {
		t.Fatalf("非 Git 项目不应展示工作树开关，texts=%v", tester.Texts())
	}

	// 3. 已有会话应委托 Host.BuildWorktreeComposerBar 并传入当前会话 ID。
	a.Prefs.SelectedProjectID = "p-git"
	a.CurrentID = "sess-existing"
	tester.Frame()
	if !barDelegated || delegatedSID != "sess-existing" || !strings.Contains(strings.Join(tester.Texts(), "\n"), "wt-chip-delegated-sess-existing") {
		t.Fatalf("已有会话应委托渲染工作树签：delegated=%v sid=%q texts=%v", barDelegated, delegatedSID, tester.Texts())
	}

	// 4. 非焦点分屏窗格必须透传该窗格自身的 SessionID，而非主焦点 a.CurrentID。
	secPane := &state.ChatPane{ID: "secondary", SessionID: "sess-secondary"}
	secTester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		v.buildComposerWorkspaceBarFor(c, p, secPane)
	}, 640, 100)
	secTester.Frame()
	if delegatedSID != "sess-secondary" || !strings.Contains(strings.Join(secTester.Texts(), "\n"), "wt-chip-delegated-sess-secondary") {
		t.Fatalf("非焦点分屏应传自身 SessionID，got sid=%q texts=%v", delegatedSID, secTester.Texts())
	}
}
