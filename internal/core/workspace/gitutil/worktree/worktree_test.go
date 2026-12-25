// worktree_test.go 使用真实临时 Git 仓库端到端验证 Worktree 生命周期、2.38+ 无检出合并、同步冲突、子目录映射与 RCE 防护。
package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initRepoWithSubdir(t *testing.T) (repo string, subDir string) {
	t.Helper()
	repo = filepath.Join(t.TempDir(), "my-app")
	subDir = filepath.Join(repo, "apps", "web")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Test")
	runTestGit(t, repo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "index.ts"), []byte("export const v = 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", ".")
	runTestGit(t, repo, "commit", "-m", "init")
	return canonicalPath(repo), canonicalPath(subDir)
}

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	dataDir := t.TempDir()
	eng := NewEngine(dataDir)
	eng.homeDir = t.TempDir()
	return eng
}

func TestConfigStoreAndPathResolution(t *testing.T) {
	eng := newTestEngine(t)
	cfg, err := eng.Config()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FetchFirst || cfg.AutoClean || cfg.KeepLimit != DefaultKeepLimit {
		t.Fatalf("默认配置异常：%+v", cfg)
	}

	// 验证相对路径按家目录解析、KeepLimit 自动钳制 1..100。
	if err := eng.SaveConfig(Config{RootDir: "custom/wt", FetchFirst: true, AutoClean: true, KeepLimit: 999}); err != nil {
		t.Fatal(err)
	}
	loaded, err := eng.Config()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.KeepLimit != MaxKeepLimit || !loaded.FetchFirst || !loaded.AutoClean {
		t.Fatalf("保存后读取配置不符：%+v", loaded)
	}
	resolved := eng.ResolvedRootDir(loaded)
	want := filepath.Join(eng.homeDir, "custom", "wt")
	if resolved != want {
		t.Fatalf("相对家目录解析错误：got=%q want=%q", resolved, want)
	}

	if got := ResolveRootDir("~/wt-dir", "/data", "/Users/alice"); got != filepath.Join("/Users/alice", "wt-dir") {
		t.Fatalf("~/ 路径解析错误：got=%q", got)
	}
}

func TestLifecycle_CreateSubDirDetachRestoreDelete(t *testing.T) {
	ctx := context.Background()
	repo, subDir := initRepoWithSubdir(t)
	eng := newTestEngine(t)

	// 1. 从子目录 apps/web 创建工作树：验证分支名、目录名与子目录映射。
	rec, err := eng.Create(ctx, CreateOptions{
		SessionID: "1234567890abcdef",
		ProjectID: "proj-1",
		SourceCWD: subDir,
	})
	if err != nil {
		t.Fatalf("创建工作树失败：%v", err)
	}
	if rec.Branch != "plume/session-12345678" || rec.Base != "main" {
		t.Fatalf("分支/基分支异常：%+v", rec)
	}
	if filepath.Base(rec.Root) != "my-app-12345678" {
		t.Fatalf("工作树目录命名不符合 <repoBase>-<id[:8]>：got=%q", rec.Root)
	}
	if rec.SubDir != "apps/web" || rec.CWD != filepath.Join(rec.Root, "apps", "web") {
		t.Fatalf("子目录映射失败：subDir=%q cwd=%q root=%q", rec.SubDir, rec.CWD, rec.Root)
	}

	// 2. 脏工作树归档时不收回。
	if err := os.WriteFile(filepath.Join(rec.Root, "dirty.txt"), []byte("uncommitted\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dres, err := eng.DetachOnArchive(ctx, "1234567890abcdef")
	if err != nil || !dres.SkippedDirty {
		t.Fatalf("脏工作树应跳过收回：res=%+v err=%v", dres, err)
	}
	if !dirExists(rec.Root) {
		t.Fatal("脏工作树目录不应被移除")
	}

	// 3. 提交改动后（未并入 main）归档：收回目录但保留 plume/session- 分支。
	runTestGit(t, rec.Root, "add", "dirty.txt")
	runTestGit(t, rec.Root, "commit", "-m", "feat: work")
	dres, err = eng.DetachOnArchive(ctx, "1234567890abcdef")
	if err != nil || !dres.Detached || dres.BranchDeleted {
		t.Fatalf("干净未并入工作树应收回并保留分支：res=%+v err=%v", dres, err)
	}
	if dirExists(rec.Root) {
		t.Fatal("归档收回后目录应已删除")
	}
	if !branchExists(ctx, repo, rec.Branch) {
		t.Fatal("未并入基分支的会话分支应保留")
	}

	// 4. 取消归档/下轮自动在原处检出并恢复子目录映射。
	rres, err := eng.EnsureCheckedOut(ctx, "1234567890abcdef", subDir)
	if err != nil || !rres.Restored || rres.FellBack || rres.CWD != filepath.Join(rec.Root, "apps", "web") {
		t.Fatalf("自动原处检出失败：res=%+v err=%v", rres, err)
	}
	if !dirExists(rres.CWD) {
		t.Fatal("恢复检出后子目录应存在")
	}

	// 5. 若目录与分支都缺失，EnsureCheckedOut 应安全回落到项目目录。
	if err := os.RemoveAll(rec.Root); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "worktree", "prune")
	runTestGit(t, repo, "branch", "-D", rec.Branch)
	fbRes, err := eng.EnsureCheckedOut(ctx, "1234567890abcdef", subDir)
	if err != nil || !fbRes.FellBack || fbRes.CWD != subDir {
		t.Fatalf("分支缺失时应回落项目目录：res=%+v err=%v", fbRes, err)
	}

	// 6. 已完全并入基分支的工作树归档收回时应顺删 plume/session- 分支。
	rec2, err := eng.Create(ctx, CreateOptions{
		SessionID: "abcdef123456",
		ProjectID: "proj-1",
		SourceCWD: repo,
	})
	if err != nil {
		t.Fatal(err)
	}
	dres2, err := eng.DetachOnArchive(ctx, "abcdef123456")
	if err != nil || !dres2.Detached || !dres2.BranchDeleted {
		t.Fatalf("已完全并入基分支的工作树归档时应顺删分支：res=%+v err=%v", dres2, err)
	}
	if branchExists(ctx, repo, rec2.Branch) {
		t.Fatal("已并入分支应已被顺手删除")
	}

	// 7. 删对话强制删脏工作树与 plume/session- 分支。
	rec3, err := eng.Create(ctx, CreateOptions{
		SessionID: "deadbeef9999",
		ProjectID: "proj-1",
		SourceCWD: repo,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rec3.Root, "temp.txt"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := eng.RemoveOnDelete(ctx, "deadbeef9999"); err != nil {
		t.Fatalf("RemoveOnDelete 失败：%v", err)
	}
	if dirExists(rec3.Root) || branchExists(ctx, repo, rec3.Branch) {
		t.Fatal("删对话应强制删除工作树目录与 plume/session- 分支")
	}
}

func TestMergeToBase_AllThreePathsAndSyncConflict(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithSubdir(t)
	eng := newTestEngine(t)

	// === 路径 A：基分支检出在主仓 -> 原地合并成功 + 冲突立即 merge --abort ===
	recA, err := eng.Create(ctx, CreateOptions{SessionID: "aaaa1111", ProjectID: "p1", SourceCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recA.Root, "feature_a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, recA.Root, "add", "feature_a.txt")
	runTestGit(t, recA.Root, "commit", "-m", "feat: a")

	// 运行中拒绝合并。
	if _, err := eng.MergeToBase(ctx, "aaaa1111", true); !errors.Is(err, ErrSessionRunning) {
		t.Fatalf("运行中应拒绝合并：err=%v", err)
	}
	mresA, err := eng.MergeToBase(ctx, "aaaa1111", false)
	if err != nil || mresA.Method != "in-place" || mresA.Commits != 1 {
		t.Fatalf("主仓原地合并应成功并返回提交数：res=%+v err=%v", mresA, err)
	}

	// 制造冲突：主仓与工作树改同一行 README.md -> 探测 ahead/behind 均为 1，合并失败返回冲突文件且主仓零污染。
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("main-line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "README.md")
	runTestGit(t, repo, "commit", "-m", "main edit")

	if err := os.WriteFile(filepath.Join(recA.Root, "README.md"), []byte("wt-line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, recA.Root, "add", "README.md")
	runTestGit(t, recA.Root, "commit", "-m", "wt conflict edit")

	stA := ProbeSession(ctx, recA)
	if stA.UnmergedCount != 1 || stA.BehindCount != 1 {
		t.Fatalf("ProbeSession 应准确统计领先/落后提交数：got ahead=%d behind=%d", stA.UnmergedCount, stA.BehindCount)
	}
	if mresConflict, err := eng.MergeToBase(ctx, "aaaa1111", false); !errors.Is(err, ErrMergeConflict) || len(mresConflict.ConflictFiles) == 0 {
		t.Fatalf("主仓合并冲突应返回 ErrMergeConflict 及冲突文件：res=%+v err=%v", mresConflict, err)
	}
	if isMergeInProgress(ctx, repo) || runTestGit(t, repo, "status", "--porcelain") != "" {
		t.Fatal("主仓冲突后必须立即 merge --abort 保证工作区干净零污染")
	}

	// === 从基分支同步冲突：保留现场列冲突文件 + AbortSync 恢复 ===
	sres, err := eng.SyncFromBase(ctx, "aaaa1111", false)
	if err != nil || !sres.Conflicted || len(sres.ConflictFiles) == 0 {
		t.Fatalf("从基分支同步冲突应保留现场并列出冲突文件：res=%+v err=%v", sres, err)
	}
	if !isMergeInProgress(ctx, recA.Root) {
		t.Fatal("同步冲突必须保留 MERGE_HEAD 现场")
	}
	if err := eng.AbortSync(ctx, "aaaa1111"); err != nil {
		t.Fatalf("AbortSync 失败：%v", err)
	}
	if isMergeInProgress(ctx, recA.Root) {
		t.Fatal("AbortSync 后不应残留 MERGE_HEAD")
	}

	// === 路径 B：基分支未在任何处检出 -> Git 2.38+ 无检出 merge-tree + commit-tree + update-ref CAS ===
	// 先建一个分支 develop，并切主仓回 main 使 develop 未在任何工作树检出。
	runTestGit(t, repo, "branch", "develop", "main")
	recB, err := eng.Create(ctx, CreateOptions{SessionID: "bbbb2222", ProjectID: "p1", SourceCWD: repo, BaseBranch: "develop"})
	if err != nil {
		t.Fatal(err)
	}
	// 让 develop 和 recB 产生非冲突分叉，强制走 3-way merge-tree（而非 fast-forward）。
	runTestGit(t, repo, "checkout", "develop")
	if err := os.WriteFile(filepath.Join(repo, "dev_only.txt"), []byte("dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "dev_only.txt")
	runTestGit(t, repo, "commit", "-m", "dev commit")
	runTestGit(t, repo, "checkout", "main") // 现在 develop 未在任何处检出

	if err := os.WriteFile(filepath.Join(recB.Root, "wt_only.txt"), []byte("wt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, recB.Root, "add", "wt_only.txt")
	runTestGit(t, recB.Root, "commit", "-m", "wt commit")

	// 先验证 Git < 2.38 拒绝。
	eng.gitVersionOverride = "git version 2.37.1"
	if _, err := eng.MergeToBase(ctx, "bbbb2222", false); !errors.Is(err, ErrGitTooOldForMergeTree) {
		t.Fatalf("Git < 2.38 应拒绝无检出合并：err=%v", err)
	}
	eng.gitVersionOverride = ""

	// 正常 2.38+ 走 merge-tree --write-tree + commit-tree + update-ref CAS。
	mresB, err := eng.MergeToBase(ctx, "bbbb2222", false)
	if err != nil || mresB.Method != "merge-tree" {
		t.Fatalf("无检出 merge-tree 合并应成功：res=%+v err=%v", mresB, err)
	}
	if !isBranchMergedInto(ctx, repo, recB.Branch, "develop") {
		t.Fatal("合并后 develop 应包含工作树分支提交")
	}

	// === 路径 C：基分支检出在其他工作树 -> 拒绝并报出路径 ===
	otherWT := filepath.Join(t.TempDir(), "other-develop-wt")
	runTestGit(t, repo, "worktree", "add", otherWT, "develop")
	if err := os.WriteFile(filepath.Join(recB.Root, "more.txt"), []byte("m\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, recB.Root, "add", "more.txt")
	runTestGit(t, recB.Root, "commit", "-m", "more")

	_, err = eng.MergeToBase(ctx, "bbbb2222", false)
	if !errors.Is(err, ErrBaseCheckedOutElsewhere) || !strings.Contains(err.Error(), filepath.Base(otherWT)) {
		t.Fatalf("基分支检出在别处时应拒绝并报路径：err=%v", err)
	}

	// === 路径 D：目录已归档收回但分支保留 -> 仍可直接把提交合并回主仓基分支 ===
	recD, err := eng.Create(ctx, CreateOptions{SessionID: "dddd4444", ProjectID: "p1", SourceCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recD.Root, "detached_ok.txt"), []byte("ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, recD.Root, "add", "detached_ok.txt")
	runTestGit(t, recD.Root, "commit", "-m", "feat: detached merge")
	if dres, derr := eng.DetachOnArchive(ctx, "dddd4444"); derr != nil || !dres.Detached {
		t.Fatalf("归档收回目录失败：res=%+v err=%v", dres, derr)
	}
	mresD, err := eng.MergeToBase(ctx, "dddd4444", false)
	if err != nil || mresD.Commits != 1 {
		t.Fatalf("收回目录但分支保留的工作树应支持直接合并：res=%+v err=%v", mresD, err)
	}
}

func TestAutoCleanPruneOrphansAndMaliciousHookBlocked(t *testing.T) {
	ctx := context.Background()
	repo, _ := initRepoWithSubdir(t)
	eng := newTestEngine(t)

	// 1. 安全测试：向仓库写入恶意 post-checkout hook，验证创建工作树不会执行该 hook。
	if runtime.GOOS != "windows" {
		marker := filepath.Join(t.TempDir(), "pwned")
		hooksDir := filepath.Join(t.TempDir(), "evil-hooks")
		if err := os.MkdirAll(hooksDir, 0o755); err != nil {
			t.Fatal(err)
		}
		hookPath := filepath.Join(hooksDir, "post-checkout")
		script := "#!/bin/sh\ntouch " + marker + "\n"
		if err := os.WriteFile(hookPath, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, repo, "config", "core.hooksPath", hooksDir)

		if _, err := eng.Create(ctx, CreateOptions{SessionID: "safe0001", ProjectID: "p1", SourceCWD: repo}); err != nil {
			t.Fatalf("带恶意 hook 仓库建树应安全通过：%v", err)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("安全红线破损：创建工作树执行了恶意 post-checkout hook！")
		}
		runTestGit(t, repo, "config", "--unset", "core.hooksPath")
	}

	// 2. 自动清理：配置 autoClean=true, keepLimit=1，创建 3 个干净工作树，仅 1 个在活跃会话中。
	if err := eng.SaveConfig(Config{AutoClean: true, KeepLimit: 1}); err != nil {
		t.Fatal(err)
	}
	r1, err := eng.Create(ctx, CreateOptions{SessionID: "clean001", ProjectID: "p1", SourceCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := eng.Create(ctx, CreateOptions{SessionID: "clean002", ProjectID: "p1", SourceCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	r3, err := eng.Create(ctx, CreateOptions{SessionID: "clean003", ProjectID: "p1", SourceCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	// 故意让 r1 更早、r3 处于脏态。
	r1.UpdatedAt = 100
	_ = eng.Store().PutSession("clean001", r1)
	if err := os.WriteFile(filepath.Join(r3.Root, "wip.txt"), []byte("wip\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cres, err := eng.AutoClean(ctx, map[string]bool{"clean002": true}, false)
	if err != nil {
		t.Fatalf("AutoClean 失败：%v", err)
	}
	if len(cres.CleanedSessionIDs) == 0 || dirExists(r1.Root) {
		t.Fatalf("应清理闲置干净的 clean001 目录：res=%+v", cres)
	}
	if !branchExists(ctx, repo, r1.Branch) {
		t.Fatal("自动清理必须保留分支")
	}
	if !dirExists(r2.Root) || !dirExists(r3.Root) {
		t.Fatal("未归档活跃会话(clean002)与脏工作树(clean003)绝不可被清理")
	}

	// 3. 启动清理孤儿记录。
	pruned, err := eng.PruneOrphans(ctx, map[string]bool{"clean002": true, "clean003": true})
	if err != nil || pruned < 1 {
		t.Fatalf("PruneOrphans 应清理已不存在会话的孤儿记录：pruned=%d err=%v", pruned, err)
	}
	if _, ok, _ := eng.Store().GetSession("clean001"); ok {
		t.Fatal("孤儿记录 clean001 应已被移除")
	}

	// 4. fetchFirst 取消传播验证。
	bare := filepath.Join(t.TempDir(), "remote.git")
	runTestGit(t, repo, "init", "--bare", bare)
	runTestGit(t, repo, "remote", "add", "origin", bare)
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	fetchOn := true
	failRec, err := eng.Create(canceledCtx, CreateOptions{
		SessionID:          "canc1234",
		ProjectID:          "p1",
		SourceCWD:          repo,
		FetchFirstOverride: &fetchOn,
		FetchTimeout:       2 * time.Second,
	})
	if err == nil || failRec.Error == "" {
		t.Fatalf("取消 fetchFirst 应返回错误并持久化失败原话：rec=%+v err=%v", failRec, err)
	}
}

func TestBuildGitVersionCommandConfiguresProcessGroup(t *testing.T) {
	cmd := buildGitVersionCommand(context.Background())
	if cmd.SysProcAttr == nil {
		t.Fatal("git --version 探测命令必须通过 platform.ConfigureProcessGroup 初始化 SysProcAttr（隐藏 Windows 控制台与进程组隔离）")
	}
	if cmd.Cancel == nil || cmd.WaitDelay <= 0 {
		t.Fatalf("git --version 探测命令必须配置进程树 Cancel 与 WaitDelay：cancel=%v waitDelay=%v", cmd.Cancel != nil, cmd.WaitDelay)
	}
}
