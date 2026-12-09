// projects_workspace_cache_test.go 验证双分屏不同项目目录按 WorkspaceCache[cwd] 隔离渲染 Git 与配置，互不覆写。
package projects

import (
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/tokens/theme"
)

func TestWorkspaceCacheIsolatesDualPaneGitAndConfig(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dirB, ".plume"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, ".plume", "config.json"), []byte(`{"permissionMode":"ask"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	a := &state.App{
		Prefs: state.DefaultPreferences(),
		Projects: []project.Project{
			{ID: "p-a", Name: "AlphaRepo", Path: dirA, Folders: []string{dirA}},
			{ID: "p-b", Name: "BetaRepo", Path: dirB, Folders: []string{dirB}},
		},
		Sessions: []session.Summary{
			{ID: "sess-a", ProjectID: "p-a", CWD: dirA},
			{ID: "sess-b", ProjectID: "p-b", CWD: dirB},
		},
		Workspace: state.WorkspaceUIState{
			GitStatusPath: dirA,
			GitStatus:     &gitutil.Status{IsRepo: true, Branch: "main-alpha"},
			ProjectCfgCWD: dirA,
		},
	}
	a.WorkspaceCacheEntryFor(dirA).GitStatus = gitutil.Status{IsRepo: true, Branch: "main-alpha"}
	a.WorkspaceCacheEntryFor(dirA).HasGit = true
	a.WorkspaceCacheEntryFor(dirB).GitStatus = gitutil.Status{IsRepo: true, Branch: "feat-beta"}
	a.WorkspaceCacheEntryFor(dirB).HasGit = true

	left := pane.NewChatPane("left", pane.ModeFull)
	left.SessionID = "sess-a"
	right := pane.NewChatPane("right", pane.ModeFull)
	right.SessionID = "sess-b"
	a.Composer.Panes.Primary = left
	a.Composer.Panes.Secondary = right
	a.Composer.Panes.ActiveID = left.ID
	a.CurrentID = "sess-a"

	p := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	tester := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Grow(1)).Children(func() { BuildComposerWorkspaceBarFor(a, nil, left) })
				ui.Column().Style(s.Grow(1)).Children(func() { BuildComposerWorkspaceBarFor(a, nil, right) })
			})
		})
	}, 1000, 120)
	tester.Frame()

	for _, want := range []string{"AlphaRepo", "main-alpha", "BetaRepo", "feat-beta"} {
		if !tester.HasText(want) {
			t.Fatalf("双屏工作区条应分别渲染两个项目的分支状态，缺失 %q，画面=%q", want, tester.Texts())
		}
	}
	// 非激活目录 dirB 的配置加载应落入 WorkspaceCache[dirB]，不覆写激活窗格的 ProjectCfgCWD / GitStatus。
	if a.Workspace.GitStatusPath != dirA || a.Workspace.GitStatus == nil || a.Workspace.GitStatus.Branch != "main-alpha" {
		t.Fatalf("渲染右屏不得覆写主槽位 GitStatus，path=%q st=%+v", a.Workspace.GitStatusPath, a.Workspace.GitStatus)
	}
	if a.Workspace.ProjectCfgCWD != dirA {
		t.Fatalf("渲染右屏不得覆写主槽位 ProjectCfgCWD，got=%q", a.Workspace.ProjectCfgCWD)
	}
	if eB := a.WorkspaceCacheEntryFor(dirB); !eB.HasCfg || eB.ProjectCfg.PermissionMode != "ask" {
		t.Fatalf("dirB 的项目配置应写入 WorkspaceCache[dirB]，got=%+v", eB)
	}
	assertCleanProjectSignals(t, tester)
}
