// worktree_test.go 在真实临时 Git 仓库中验证 worktree 创建/安全校验/移除/清理及 CommonDir 归一化与 60s 缓存竞态。
package gitutil

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func initTestWorktreeRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Plume Test")
	runTestGit(t, repo, "config", "user.email", "test@plume.local")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "sub", "code.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "-A")
	runTestGit(t, repo, "commit", "-m", "initial commit")
	return repo
}

func TestWorktreeLifecycleValidationAndCommonDirConsistency(t *testing.T) {
	ctx := context.Background()
	repo := initTestWorktreeRepo(t)
	wtRoot := t.TempDir()

	// 1. 路径穿越、空路径、目录冲突与非法分支必须被拒绝。
	rawTraversal := wtRoot + string(filepath.Separator) + ".." + string(filepath.Separator) + "escape"
	for _, badTarget := range []string{"", "   ", "../escape-wt", rawTraversal, filepath.Join(repo, ".git", "evil")} {
		if _, err := AddWorktree(ctx, repo, "", badTarget); !errors.Is(err, ErrInvalidWorktreePath) {
			t.Fatalf("危险目标路径 %q 应返回 ErrInvalidWorktreePath，got=%v", badTarget, err)
		}
	}
	existingDir := filepath.Join(wtRoot, "occupied")
	if err := os.MkdirAll(existingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := AddWorktree(ctx, repo, "", existingDir); !errors.Is(err, ErrWorktreePathConflict) {
		t.Fatalf("已存在目录应返回 ErrWorktreePathConflict，got=%v", err)
	}
	if _, err := AddWorktree(ctx, repo, "-bad-branch", filepath.Join(wtRoot, "bad-b")); !errors.Is(err, ErrInvalidWorktreeBranch) {
		t.Fatalf("非法分支名应返回 ErrInvalidWorktreeBranch，got=%v", err)
	}

	// 2. 默认分支前缀 plume/session- 创建 worktree。
	wt1Path := filepath.Join(wtRoot, "wt-default")
	info1, err := AddWorktree(ctx, repo, "", wt1Path)
	if err != nil {
		t.Fatalf("AddWorktree 默认分支失败：%v", err)
	}
	if !strings.HasPrefix(info1.Branch, DefaultWorktreeBranchPrefix) || info1.Head == "" || info1.CommonDir == "" {
		t.Fatalf("WorktreeInfo 字段异常：%+v", info1)
	}

	// 3. CommonDir 跨主仓根、主仓子目录、软链路径、worktree 根、worktree 子目录完全一致。
	mainCommon, err := CommonDir(ctx, repo)
	if err != nil || mainCommon == "" {
		t.Fatalf("主仓 CommonDir 失败：dir=%q err=%v", mainCommon, err)
	}
	subCommon, err := CommonDir(ctx, filepath.Join(repo, "pkg", "sub"))
	if err != nil || subCommon != mainCommon {
		t.Fatalf("主仓子目录 CommonDir 不一致：got=%q want=%q err=%v", subCommon, mainCommon, err)
	}
	wtCommon, err := CommonDir(ctx, info1.Path)
	if err != nil || wtCommon != mainCommon {
		t.Fatalf("worktree 根 CommonDir 不一致：got=%q want=%q err=%v", wtCommon, mainCommon, err)
	}
	wtSubCommon, err := CommonDir(ctx, filepath.Join(info1.Path, "pkg", "sub"))
	if err != nil || wtSubCommon != mainCommon {
		t.Fatalf("worktree 子目录 CommonDir 不一致：got=%q want=%q err=%v", wtSubCommon, mainCommon, err)
	}
	if runtime.GOOS != "windows" {
		symRepo := filepath.Join(t.TempDir(), "repo-link")
		if err := os.Symlink(repo, symRepo); err != nil {
			t.Fatal(err)
		}
		symCommon, err := CommonDir(ctx, symRepo)
		if err != nil || symCommon != mainCommon {
			t.Fatalf("软链路径 CommonDir 不一致：got=%q want=%q err=%v", symCommon, mainCommon, err)
		}
	}

	// 非 Git 目录应返回 ("", nil)。
	nonGit := t.TempDir()
	if got, err := CommonDir(ctx, nonGit); err != nil || got != "" {
		t.Fatalf("非 Git 目录 CommonDir 应返回空且无错：got=%q err=%v", got, err)
	}

	// 4. 禁止移除主仓库根；脏 worktree 仅在 force=true 时移除。
	if err := RemoveWorktree(ctx, repo, repo, true); !errors.Is(err, ErrInvalidWorktreePath) {
		t.Fatalf("禁止移除主仓根应返回 ErrInvalidWorktreePath，got=%v", err)
	}
	if err := os.WriteFile(filepath.Join(info1.Path, "dirty.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, repo, info1.Path, false); err == nil {
		t.Fatal("未设 force 时移除脏 worktree 应失败")
	}
	if err := RemoveWorktree(ctx, repo, info1.Path, true); err != nil {
		t.Fatalf("force=true 移除脏 worktree 失败：%v", err)
	}
	if _, err := os.Stat(info1.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("移除后 worktree 目录应不存在，err=%v", err)
	}
	// 移除后 CommonDir 缓存必须失效，不再返回旧的仓库路径。
	if got, err := CommonDir(ctx, info1.Path); err != nil || got != "" {
		t.Fatalf("移除 worktree 后 CommonDir 不应返回过期命中：got=%q err=%v", got, err)
	}

	// 5. 手工删目录后 PruneWorktrees 清理失效记录。
	wt2Path := filepath.Join(wtRoot, "wt-prune")
	info2, err := AddWorktree(ctx, repo, "plume/session-custom", wt2Path)
	if err != nil {
		t.Fatalf("创建自定义分支 worktree 失败：%v", err)
	}
	if info2.Branch != "plume/session-custom" {
		t.Fatalf("自定义分支名不符：%q", info2.Branch)
	}
	if err := os.RemoveAll(info2.Path); err != nil {
		t.Fatal(err)
	}
	if err := PruneWorktrees(ctx, repo); err != nil {
		t.Fatalf("PruneWorktrees 失败：%v", err)
	}
	// Prune 后 worktree 列表应仅剩主仓 1 项。
	listOut, err := runGitSafe(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(listOut, "worktree ") != 1 {
		t.Fatalf("Prune 后应仅剩主仓 1 个 worktree，实际输出：\n%s", listOut)
	}
}

func TestCommonDirCacheTTLNegativeAndRace(t *testing.T) {
	ctx := context.Background()
	repo := initTestWorktreeRepo(t)
	nonGit := t.TempDir()

	// 使用可注入时钟与计数器的独立缓存实例验证 60s 正/负缓存与过期重查（零 time.Sleep）。
	var nowMu sync.Mutex
	curTime := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	var lookups atomic.Int32

	cache := newCommonDirCache()
	cache.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return curTime
	}
	cache.lookupFn = func(ctx context.Context, absDir string) (string, bool, error) {
		lookups.Add(1)
		return lookupCommonDirGit(ctx, absDir)
	}

	// 正缓存命中。
	d1, err := cache.get(ctx, repo)
	if err != nil || d1 == "" {
		t.Fatalf("首次正查失败：dir=%q err=%v", d1, err)
	}
	d2, err := cache.get(ctx, repo)
	if err != nil || d2 != d1 || lookups.Load() != 1 {
		t.Fatalf("60s 内正查应命中缓存：d2=%q lookups=%d err=%v", d2, lookups.Load(), err)
	}

	// 负缓存命中（非 Git 目录）。
	if got, err := cache.get(ctx, nonGit); err != nil || got != "" {
		t.Fatalf("首次负查异常：got=%q err=%v", got, err)
	}
	if got, err := cache.get(ctx, nonGit); err != nil || got != "" || lookups.Load() != 2 {
		t.Fatalf("60s 内非 Git 目录应命中负缓存：got=%q lookups=%d err=%v", got, lookups.Load(), err)
	}

	// 时钟推进 61s 后缓存过期触发重查。
	nowMu.Lock()
	curTime = curTime.Add(61 * time.Second)
	nowMu.Unlock()

	d3, err := cache.get(ctx, repo)
	if err != nil || d3 != d1 || lookups.Load() != 3 {
		t.Fatalf("TTL 过期后应重新查询：d3=%q lookups=%d err=%v", d3, lookups.Load(), err)
	}

	// 多 goroutine 并发读写 CommonDir 与 invalidate 验证 -race。
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 10 {
				target := repo
				if (id+i)%2 == 0 {
					target = nonGit
				}
				if _, err := CommonDir(ctx, target); err != nil {
					errCh <- err
					return
				}
				if i == 5 {
					defaultCommonDirCache.invalidate(target)
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("并发调用 CommonDir 出错：%v", err)
	}
}

func TestWorktreeSecurityHooksDisabledAndMainRepoProtected(t *testing.T) {
	ctx := context.Background()
	repo := initTestWorktreeRepo(t)
	wtRoot := t.TempDir()

	// 1. 相对路径必须被显式拒绝。
	if _, err := AddWorktree(ctx, repo, "", "relative-wt-dir"); !errors.Is(err, ErrInvalidWorktreePath) {
		t.Fatalf("expected ErrInvalidWorktreePath for relative target, got %v", err)
	}

	// 2. 在仓库安装恶意 post-checkout 钩子与自定义 [filter "evil"] smudge，AddWorktree 期间绝不能被触发。
	pwnFile := filepath.Join(t.TempDir(), "hook-ran")
	filterPwnFile := filepath.Join(t.TempDir(), "filter-ran")
	hookPath := filepath.Join(repo, ".git", "hooks", "post-checkout")
	hookScript := "#!/bin/sh\necho pwned > " + pwnFile + "\n"
	if err := os.WriteFile(hookPath, []byte(hookScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("*.txt filter=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", ".gitattributes")
	runTestGit(t, repo, "commit", "-m", "add evil attr")
	runTestGit(t, repo, "config", "filter.evil.smudge", "sh -c 'echo pwned > "+filterPwnFile+"; cat'")

	wtPath := filepath.Join(wtRoot, "safe-wt")
	info, err := AddWorktree(ctx, repo, "", wtPath)
	if err != nil {
		t.Fatalf("AddWorktree failed: %v", err)
	}
	if _, statErr := os.Stat(pwnFile); statErr == nil {
		t.Fatalf("malicious post-checkout hook executed during AddWorktree!")
	}
	if _, statErr := os.Stat(filterPwnFile); statErr == nil {
		t.Fatalf("malicious custom git filter.evil.smudge executed during AddWorktree!")
	}

	// 3. 在 worktree 上下文中调用 RemoveWorktree 试图删除主仓根目录必须被拒绝。
	if err := RemoveWorktree(ctx, info.Path, repo, true); !errors.Is(err, ErrInvalidWorktreePath) {
		t.Fatalf("expected ErrInvalidWorktreePath when removing main repo from worktree, got %v", err)
	}

	if err := RemoveWorktree(ctx, repo, info.Path, true); err != nil {
		t.Fatalf("RemoveWorktree cleanup failed: %v", err)
	}
	if err := DeleteWorktreeBranch(ctx, repo, info.Branch); err != nil {
		t.Fatalf("DeleteWorktreeBranch failed: %v", err)
	}
}
