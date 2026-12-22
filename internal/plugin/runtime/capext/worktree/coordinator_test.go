// coordinator_test.go 验证 capext/worktree 纯领域适配器的配置读写、工作树查询与启动期孤儿维护。
package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Plume Test",
			"GIT_AUTHOR_EMAIL=test@plume.local",
			"GIT_COMMITTER_NAME=Plume Test",
			"GIT_COMMITTER_EMAIL=test@plume.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "initial")
	return dir
}

func TestCoordinatorWorktreeOpsAndStartupMaintenance(t *testing.T) {
	if NewCoordinatorWorktreeOps(nil, CoordinatorWorktreeHooks{}) != nil {
		t.Fatal("nil coordinator must yield nil WorktreeOps")
	}

	ctx := context.Background()
	repo := initTestRepo(t)
	coord := wt.NewCoordinator(t.TempDir())
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	kept, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}

	existing, active, err := CollectWorktreeSessionSets(ctx, store)
	if err != nil || !existing[kept.ID] || !existing[archived.ID] || !active[kept.ID] || active[archived.ID] {
		t.Fatalf("unexpected session sets: existing=%v active=%v err=%v", existing, active, err)
	}

	changedCalls := 0
	ops := NewCoordinatorWorktreeOps(coord, CoordinatorWorktreeHooks{
		Store:        store,
		ProjectNames: func(context.Context) map[string]string { return map[string]string{"p1": "Demo"} },
		OnChanged:    func(context.Context, string) { changedCalls++ },
	})
	pickResp, err := ops.SetProjectPick(ctx, pluginapi.WorktreeSetProjectPickRequest{ProjectID: "p1", Enabled: true})
	if err != nil || !pickResp.Enabled || changedCalls != 1 {
		t.Fatalf("SetProjectPick unexpected: %+v err=%v changed=%d", pickResp, err, changedCalls)
	}
	projSt, err := ops.Status(ctx, pluginapi.WorktreeStatusRequest{ProjectID: "p1"})
	if err != nil || !projSt.ProjectPicked {
		t.Fatalf("project status unexpected: %+v err=%v", projSt, err)
	}
	cfgResp, err := ops.SaveConfig(ctx, pluginapi.WorktreeSaveConfigRequest{
		Config: pluginapi.WorktreeConfig{AutoClean: true, KeepLimit: 2},
	})
	if err != nil || !cfgResp.Config.AutoClean || strings.TrimSpace(cfgResp.ResolvedRootDir) == "" {
		t.Fatalf("SaveConfig unexpected: %+v err=%v", cfgResp, err)
	}

	sel := true
	if _, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: kept.ID, ProjectID: "p1", ProjectRoot: repo, FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	}); err != nil {
		t.Fatalf("prepare kept: %v", err)
	}
	if _, err := coord.PrepareTurnWorkspace(ctx, wt.TurnWorkspaceRequest{
		SessionID: "orphan-1", ProjectID: "p1", ProjectRoot: repo, FallbackCWD: repo, IsNewSession: true, WorktreeSelected: &sel,
	}); err != nil {
		t.Fatalf("prepare orphan: %v", err)
	}

	st, err := ops.Status(ctx, pluginapi.WorktreeStatusRequest{SessionID: kept.ID, Refresh: true})
	if err != nil || !st.HasActiveWorktree || !st.Exists || st.Base != "main" {
		t.Fatalf("unexpected status: %+v err=%v", st, err)
	}
	listResp, err := ops.List(ctx, pluginapi.WorktreeListRequest{Refresh: true})
	if err != nil || len(listResp.Items) < 2 {
		t.Fatalf("unexpected list: %+v err=%v", listResp, err)
	}

	maintained, err := StartupMaintainWorktrees(ctx, coord, store)
	if err != nil || !maintained {
		t.Fatalf("StartupMaintainWorktrees = (%v, %v), want (true, nil)", maintained, err)
	}
	if _, ok := LookupWorktreeRecord(coord, "orphan-1"); ok {
		t.Fatal("orphan-1 should have been pruned")
	}
	if _, ok := LookupWorktreeRecord(coord, kept.ID); !ok {
		t.Fatalf("kept session %s should remain", kept.ID)
	}
}
