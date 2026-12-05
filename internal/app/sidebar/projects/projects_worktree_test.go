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
		Projects: []project.Project{
			{ID: "p-git", Name: "GitProj", Path: gitDir},
			{ID: "p-plain", Name: "PlainProj", Path: nonGitDir},
		},
		WorkspaceCache: map[string]*state.WorkspaceCacheEntry{
			gitDir:    {HasGit: true, GitStatus: gitutil.Status{IsRepo: true, Root: gitDir, Branch: "main"}},
			nonGitDir: {HasGit: true, GitStatus: gitutil.Status{IsRepo: false}},
		},
		HostBridgeState: state.HostBridgeState{
			Update: func(func()) {},
		},
	}
	a.Prefs.SelectedProjectID = "p-git"
	a.GitStatusPath = gitDir
	a.GitStatus = &gitutil.Status{IsRepo: true, Root: gitDir, Branch: "main"}

	barDelegated := false
	a.Bus.BuildWorktreeComposerBar = func(c *ui.Context, p theme.Palette, _ string) {
		barDelegated = true
		ui.Text(c, "wt-chip-delegated")
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	v := &view{App: a}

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

	// 3. 已有会话应委托 Bus.BuildWorktreeComposerBar。
	a.Prefs.SelectedProjectID = "p-git"
	a.CurrentID = "sess-existing"
	tester.Frame()
	if !barDelegated || !strings.Contains(strings.Join(tester.Texts(), "\n"), "wt-chip-delegated") {
		t.Fatalf("已有会话应委托渲染工作树签：delegated=%v texts=%v", barDelegated, tester.Texts())
	}
}
