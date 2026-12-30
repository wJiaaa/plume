// projects_worktree_chip_test.go 回归验证工作区栏原生工作树芯片：活跃分支芯片/下拉菜单实时探测、
// 合并与同步操作、冲突解决提示回填、建树失败浮层清错以及停用开关联动。
package projects

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func initChipTestRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitInDir(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, repo, "add", "app.txt")
	runGitInDir(t, repo, "commit", "-m", "init")
	return repo
}

func runGitInDir(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=PlumeTest",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=PlumeTest",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
}

func TestNativeWorktreeChipMenuMergeRevealAndDisableToggle(t *testing.T) {
	repo := initChipTestRepo(t)
	coord := wt.NewCoordinator(t.TempDir())
	ctx := context.Background()

	prep, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID:        "sess-wt",
		ProjectID:        "p-git",
		ProjectRoot:      repo,
		FallbackCWD:      repo,
		IsNewSession:     true,
		WorktreeSelected: func() *bool { v := true; return &v }(),
	})
	if err != nil || !prep.Created {
		t.Fatalf("prepare worktree failed: res=%+v err=%v", prep, err)
	}
	if err := os.WriteFile(filepath.Join(prep.CWD, "feature.txt"), []byte("feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, prep.CWD, "add", "feature.txt")
	runGitInDir(t, prep.CWD, "commit", "-m", "add feature")
	if _, _, err := coord.ProbeAndCache(ctx, "sess-wt"); err != nil {
		t.Fatal(err)
	}

	a := &state.App{
		Sessions: []session.Summary{{ID: "sess-wt", ProjectID: "p-git", CWD: prep.CWD}},
		Workspace: state.WorkspaceUIState{
			WorkspaceCache: map[string]*state.WorkspaceCacheEntry{
				prep.CWD: {HasGit: true, GitStatus: gitutil.Status{IsRepo: true, Root: prep.CWD, Branch: prep.Record.Branch}},
			},
		},
	}
	a.ReplaceProjects([]project.Project{{ID: "p-git", Name: "GitProj", Path: repo}})
	a.CommitActiveSession("sess-wt")
	a.SyncStageNav()

	var revealed []string
	mutated := 0
	pluginOn := true
	host := &Host{Deps: Deps{
		Worktree: coord,
		IsPluginEnabled: func(pid string) bool {
			return pid == "plume.worktree" && pluginOn
		},
		IsWorktreeSessionRunning: func(context.Context, string) bool { return false },
		RevealWorktree: func(sid string) error {
			revealed = append(revealed, sid)
			return nil
		},
		OnWorktreeMutated: func(string) {
			mutated++
			a.Workspace.BumpWorkspace()
		},
	}}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	v := newView(a, host)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v.buildComposerWorkspaceBarFor(nil)
		})
	}, 760, 420)
	t.Cleanup(func() {
		tt.SetLocale("")
		tt.Close()
	})
	tt.SetLocale("zh-Hans")
	tt.Frame()

	m := locales.In("zh-Hans")
	// 1. 渲染分支芯片且带 ↑1 领先标记。
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, prep.Record.Branch) || !strings.Contains(joined, "↑1") {
		t.Fatalf("expected worktree branch chip with ahead marker, texts=%v", tt.Texts())
	}

	// 2. 点击芯片展开菜单，点击定位目录应触发 RevealWorktree。
	if err := tt.Click(prep.Record.Branch); err != nil {
		t.Fatalf("click worktree chip: %v", err)
	}
	tt.Frame()
	if err := tt.Click(wtRevealMenuLabel()); err != nil {
		t.Fatalf("click reveal menu item: %v", err)
	}
	tt.Frame()
	if len(revealed) != 1 || revealed[0] != "sess-wt" {
		t.Fatalf("revealed=%v, want [sess-wt]", revealed)
	}

	// 3. 重新打开菜单并执行合并回 main：主仓应出现 feature.txt，菜单保持展开并展示归档项。
	if err := tt.Click(prep.Record.Branch); err != nil {
		t.Fatalf("reopen worktree chip: %v", err)
	}
	tt.Frame()
	if err := tt.Click(m.WtMenuMergeToBase("main")); err != nil {
		t.Fatalf("click merge menu item: %v", err)
	}
	tt.Frame()
	if _, err := os.Stat(filepath.Join(repo, "feature.txt")); err != nil {
		t.Fatalf("merged file missing in main repo: %v", err)
	}
	if mutated == 0 {
		t.Fatal("expected OnWorktreeMutated called after merge")
	}
	if !tt.HasText(m.WtMenuArchive()) {
		t.Fatalf("expected archive action button visible in menu footer after merge, texts=%v", tt.Texts())
	}

	// 4. 关闭 plume.worktree 后芯片应立即隐藏。
	pluginOn = false
	a.PluginsSignals().BumpCatalog()
	tt.Frame()
	if tt.HasText(prep.Record.Branch) {
		t.Fatal("disabling plume.worktree should hide native worktree chip")
	}
	assertCleanProjectSignals(t, tt)
}

func TestNativeWorktreeChipFailedErrorDismissAndConflictResolve(t *testing.T) {
	repo := initChipTestRepo(t)
	coord := wt.NewCoordinator(t.TempDir())
	coord.SetRecordSnapshot("sess-fail", wt.SessionRecord{
		Project: "p-git",
		Base:    "main",
		Error:   "git worktree add failed: branch already exists",
	}, nil)

	a := &state.App{
		Sessions: []session.Summary{{ID: "sess-fail", ProjectID: "p-git"}},
	}
	a.ReplaceProjects([]project.Project{{ID: "p-git", Name: "GitProj", Path: repo}})
	a.CommitActiveSession("sess-fail")
	a.SyncStageNav()

	host := &Host{Deps: Deps{
		Worktree: coord,
		OnWorktreeMutated: func(string) {
			a.Workspace.BumpWorkspace()
		},
	}}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	v := newView(a, host)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v.buildComposerWorkspaceBarFor(nil)
		})
	}, 760, 420)
	t.Cleanup(func() {
		tt.SetLocale("")
		tt.Close()
	})
	tt.SetLocale("zh-Hans")
	tt.Frame()

	m := locales.In("zh-Hans")
	if err := tt.Click(m.WtFailedTitle()); err != nil {
		t.Fatalf("click failed worktree chip: %v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "branch already exists") {
		t.Fatalf("expected error detail in failed popover, texts=%v", tt.Texts())
	}
	if err := tt.Click(m.WtCreateFailedDismiss()); err != nil {
		t.Fatalf("click clear error button: %v", err)
	}
	tt.Frame()
	if err := tt.Click(m.WtFailedTitle()); err == nil {
		t.Fatal("failed chip should disappear after clearing error")
	}

	// 2. 冲突状态芯片：在真实工作树中制造冲突，点击“交给这个对话解决”应将冲突提示词回填给 ApplyWorktreeDiffComments。
	var draftedSID, draftedText string
	host.ApplyWorktreeDiffComments = func(sid, text string) error {
		draftedSID, draftedText = sid, text
		return nil
	}
	sel := true
	ws, err := coord.PrepareTurnWorkspace(context.Background(), wt.TurnWorkspaceRequest{
		SessionID: "sess-fail", ProjectID: "p-git", ProjectRoot: repo,
		FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	})
	if err != nil || !ws.Created {
		t.Fatalf("PrepareTurnWorkspace failed: %+v err=%v", ws, err)
	}
	if err := os.WriteFile(filepath.Join(ws.CWD, "a.go"), []byte("package wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, ws.CWD, "add", "a.go")
	runGitInDir(t, ws.CWD, "commit", "-m", "wt change a.go")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitInDir(t, repo, "add", "a.go")
	runGitInDir(t, repo, "commit", "-m", "main change a.go")
	// 同步触发真实冲突并刷新缓存。
	_, _ = coord.SyncFromBase(context.Background(), "sess-fail", false)
	a.Workspace.BumpWorkspace()
	tt.Frame()

	if err := tt.Click(ws.Record.Branch); err != nil {
		t.Fatalf("click active conflicted worktree chip %q: %v", ws.Record.Branch, err)
	}
	tt.Frame()
	if err := tt.Click(m.WtMenuResolveConflict()); err != nil {
		t.Fatalf("click resolve conflict menu item: %v", err)
	}
	tt.Frame()
	if draftedSID != "sess-fail" || !strings.Contains(draftedText, "a.go") {
		t.Fatalf("conflict resolve callback mismatch: sid=%q text=%q", draftedSID, draftedText)
	}
	assertCleanProjectSignals(t, tt)
}
