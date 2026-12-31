// safety_test.go 验证 Worktree 防误删、软链穿越拦截、建树路径约束，以及 merge-tree 冲突与并发清理安全边界。
package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestRemoveOnDeleteProtectsNonManagedDirsAndPruneOrphansNeverForceDeletes(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithSubdir(t)
	eng := newTestEngine(t)

	// 1. 构造被篡改的会话记录：Root 指向主仓、$HOME、不含 .git 文件的外部目录、软链目录，RemoveOnDelete 绝不能误删。
	outsideDir := filepath.Join(t.TempDir(), "important-user-data")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outsideDir, "keep.txt")
	if err := os.WriteFile(outsideFile, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}

	homeMarker := filepath.Join(eng.homeDir, "home-keep.txt")
	if err := os.WriteFile(homeMarker, []byte("home"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 受管目录内假冒目录（.git 是目录而非文件，说明不是 attached worktree）。
	wtBase := eng.ResolvedRootDir(DefaultConfig())
	fakeGitDir := filepath.Join(wtBase, "fake-repo-dir")
	if err := os.MkdirAll(filepath.Join(fakeGitDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		sid       string
		root      string
		repoRoot  string
		checkPath string
	}{
		{"evil-main", repo, repo, filepath.Join(repo, "README.md")},
		{"evil-home", eng.homeDir, repo, homeMarker},
		{"evil-outside", outsideDir, filepath.Join(t.TempDir(), "missing-repo"), outsideFile},
		{"evil-fakegit", fakeGitDir, filepath.Join(t.TempDir(), "missing-repo"), filepath.Join(fakeGitDir, ".git")},
	}
	for _, tc := range cases {
		if err := eng.Store().PutSession(tc.sid, SessionRecord{
			Project:  "p1",
			Root:     tc.root,
			CWD:      tc.root,
			Branch:   "plume/session-" + tc.sid,
			Base:     "main",
			RepoRoot: tc.repoRoot,
		}); err != nil {
			t.Fatal(err)
		}
		if err := eng.RemoveOnDelete(ctx, tc.sid); err != nil {
			t.Fatalf("RemoveOnDelete(%s) 失败：%v", tc.sid, err)
		}
		if _, err := os.Stat(tc.checkPath); err != nil {
			t.Fatalf("RemoveOnDelete(%s) 误删了受保护路径 %s：%v", tc.sid, tc.checkPath, err)
		}
	}

	// 2. 软链指向受管目录外的场景同样必须拒绝删除目标。
	if runtime.GOOS != "windows" {
		linkInManaged := filepath.Join(wtBase, "link-wt")
		if err := os.Symlink(outsideDir, linkInManaged); err != nil {
			t.Fatal(err)
		}
		if eng.isManagedWorktreeDir(linkInManaged, repo) {
			t.Fatal("软链目录绝不可通过 isManagedWorktreeDir 校验")
		}
	}

	// 3. PruneOrphans 遇到非强制 git worktree remove 失败时绝不调用 os.RemoveAll 强删。
	// 构造一个未在主仓注册的独立目录（带伪 .git 指针或独立 git 仓），使 ProbeSession 认为干净但主仓 git worktree remove 报错。
	orphanRepo := filepath.Join(wtBase, "unregistered-orphan")
	if err := os.MkdirAll(orphanRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, orphanRepo, "init", "-b", "main")
	runTestGit(t, orphanRepo, "config", "user.name", "Test")
	runTestGit(t, orphanRepo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(orphanRepo, "keep.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, orphanRepo, "add", "keep.txt")
	runTestGit(t, orphanRepo, "commit", "-m", "init")
	if err := eng.Store().PutSession("orphan-unreg", SessionRecord{
		Project:  "p1",
		Root:     orphanRepo,
		CWD:      orphanRepo,
		Branch:   "plume/session-orphan01",
		Base:     "main",
		RepoRoot: repo, // 非法归属到 repo，导致 repo 上 git worktree remove 失败
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.PruneOrphans(ctx, map[string]bool{}); err != nil {
		t.Fatalf("PruneOrphans 返回意外错误：%v", err)
	}
	if _, err := os.Stat(filepath.Join(orphanRepo, "keep.txt")); err != nil {
		t.Fatalf("PruneOrphans 在 git worktree remove 失败后绝不可 os.RemoveAll 强删数据：%v", err)
	}
}

func TestMapSubDirTraversalAndCreateInsideRepoBlocked(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithSubdir(t)
	eng := newTestEngine(t)

	// 1. MapSubDir 拒绝 ../ 穿越、绝对路径与软链逃逸。
	wtRoot := filepath.Join(t.TempDir(), "wt")
	insideDir := filepath.Join(wtRoot, "pkg", "sub")
	outsideDir := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(insideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := MapSubDir(wtRoot, "../outside"); got != wtRoot {
		t.Fatalf("MapSubDir 应拒绝 .. 穿越，got=%q want=%q", got, wtRoot)
	}
	if got := MapSubDir(wtRoot, outsideDir); got != wtRoot {
		t.Fatalf("MapSubDir 应拒绝绝对路径，got=%q want=%q", got, wtRoot)
	}
	if got := MapSubDir(wtRoot, "pkg/sub"); got != insideDir {
		t.Fatalf("MapSubDir 应允许合法子目录，got=%q want=%q", got, insideDir)
	}
	if runtime.GOOS != "windows" {
		escapeLink := filepath.Join(wtRoot, "escape-link")
		if err := os.Symlink(outsideDir, escapeLink); err != nil {
			t.Fatal(err)
		}
		if got := MapSubDir(wtRoot, "escape-link"); got != wtRoot {
			t.Fatalf("MapSubDir 应拒绝指向 worktreeRoot 外的软链目录，got=%q want=%q", got, wtRoot)
		}
	}

	// 2. Create 当 RootDir 落入主仓或主仓 .git 时必须拒绝。
	for _, badRoot := range []string{repo, filepath.Join(repo, ".git"), filepath.Join(repo, "nested-wt"), eng.homeDir} {
		if err := eng.SaveConfig(Config{RootDir: badRoot}); err != nil {
			t.Fatal(err)
		}
		if _, err := eng.Create(ctx, CreateOptions{SessionID: "badroot01", ProjectID: "p1", SourceCWD: repo}); err == nil {
			t.Fatalf("Create 不应允许 RootDir=%q 落入主仓或家目录", badRoot)
		}
	}
}

func TestMergeTreeConflictFilesProbeMergeHeadAndCleanConcurrentSessions(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithSubdir(t)
	eng := newTestEngine(t)

	// 1. merge.go: 无检出 merge-tree 冲突时必须保留 stdout 并解析出具体冲突文件名。
	runTestGit(t, repo, "branch", "develop", "main")
	rec, err := eng.Create(ctx, CreateOptions{SessionID: "mtconf01", ProjectID: "p1", SourceCWD: repo, BaseBranch: "develop"})
	if err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "checkout", "develop")
	if err := os.WriteFile(filepath.Join(repo, "conflict_target.txt"), []byte("develop-version\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "conflict_target.txt")
	runTestGit(t, repo, "commit", "-m", "develop change")
	runTestGit(t, repo, "checkout", "main") // develop 现在未在任何工作树检出

	if err := os.WriteFile(filepath.Join(rec.Root, "conflict_target.txt"), []byte("worktree-version\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, rec.Root, "add", "conflict_target.txt")
	runTestGit(t, rec.Root, "commit", "-m", "wt change")

	_, merr := eng.MergeToBase(ctx, "mtconf01", false)
	if !errors.Is(merr, ErrMergeConflict) {
		t.Fatalf("无检出合并冲突应返回 ErrMergeConflict，got=%v", merr)
	}
	if !strings.Contains(merr.Error(), "conflict_target.txt") {
		t.Fatalf("merge-tree 冲突错误必须解析出冲突文件名 conflict_target.txt，got=%v", merr)
	}

	// 2. probe.go: 冲突已 git add 标记解决但 MERGE_HEAD 仍存在时，ProbeSession 必须仍报告 Conflicted=true。
	sres, err := eng.SyncFromBase(ctx, "mtconf01", false)
	if err != nil || !sres.Conflicted {
		t.Fatalf("SyncFromBase 应进入冲突态：res=%+v err=%v", sres, err)
	}
	if err := os.WriteFile(filepath.Join(rec.Root, "conflict_target.txt"), []byte("resolved\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, rec.Root, "add", "conflict_target.txt")
	st := ProbeSession(ctx, rec)
	if len(st.ConflictFiles) != 0 {
		t.Fatalf("全部冲突已 add 后 ConflictFiles 应为空，got=%v", st.ConflictFiles)
	}
	if !st.Conflicted {
		t.Fatal("MERGE_HEAD 仍存在时 ProbeSession 必须报告 Conflicted=true（修复原永假死代码）")
	}
	if err := eng.AbortSync(ctx, "mtconf01"); err != nil {
		t.Fatal(err)
	}

	// 3. clean.go: AutoClean 与 PruneOrphans 期间并发新增会话绝不可被覆写丢失。
	if err := eng.SaveConfig(Config{AutoClean: true, KeepLimit: 1}); err != nil {
		t.Fatal(err)
	}
	rOld, err := eng.Create(ctx, CreateOptions{SessionID: "oldclean1", ProjectID: "p1", SourceCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	rOld.UpdatedAt = 10
	_ = eng.Store().PutSession("oldclean1", rOld)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_ = eng.Store().PutSession("concurrent-new", SessionRecord{
				Project: "p1",
				Root:    "/tmp/concurrent-new-wt",
				Branch:  "plume/session-conc0001",
			})
		}
	}()
	if _, err := eng.AutoClean(ctx, map[string]bool{"mtconf01": true}, true); err != nil {
		t.Fatalf("AutoClean 失败：%v", err)
	}
	wg.Wait()
	if _, ok, err := eng.Store().GetSession("concurrent-new"); err != nil || !ok {
		t.Fatalf("AutoClean 差量更新不得覆写并发新建会话 concurrent-new：ok=%v err=%v", ok, err)
	}

	// 同样验证 PruneOrphans 差量删除不覆写并发新增会话。
	_ = eng.Store().PutSession("dead-orphan", SessionRecord{Project: "p1", Root: filepath.Join(t.TempDir(), "gone"), Branch: "plume/session-gone"})
	// 必须是真实的 Git 工作区：它若抢在清理取快照之前写完，指向不存在的目录会被正当地当成孤儿清掉。
	liveRoot, _ := initRepoWithSubdir(t)
	var wg2 sync.WaitGroup
	wg2.Add(1)
	go func() {
		defer wg2.Done()
		for i := 0; i < 10; i++ {
			_ = eng.Store().PutSession("concurrent-new-2", SessionRecord{
				Project: "p1",
				Root:    liveRoot,
				Branch:  "plume/session-conc0002",
			})
		}
	}()
	if _, err := eng.PruneOrphans(ctx, map[string]bool{"mtconf01": true, "concurrent-new": true}); err != nil {
		t.Fatalf("PruneOrphans 失败：%v", err)
	}
	wg2.Wait()
	if _, ok, err := eng.Store().GetSession("concurrent-new-2"); err != nil || !ok {
		t.Fatalf("PruneOrphans 差量删除不得覆写并发新建会话 concurrent-new-2：ok=%v err=%v", ok, err)
	}
	if _, ok, _ := eng.Store().GetSession("dead-orphan"); ok {
		t.Fatal("孤儿记录 dead-orphan 应已被移除")
	}
}
