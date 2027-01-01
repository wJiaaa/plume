// worktree_test.go 在真实临时 Git 仓库中验证 CommonDir 跨主仓/worktree/软链归一化与 60s 缓存竞态。
package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestCommonDirConsistencyAcrossMainSubdirWorktreeAndSymlink(t *testing.T) {
	ctx := context.Background()
	repo := initTestWorktreeRepo(t)
	wtPath := filepath.Join(t.TempDir(), "wt-default")
	runTestGit(t, repo, "worktree", "add", "-b", "plume/session-test", "--", wtPath)
	t.Cleanup(func() { _, _ = runGitWorktreeMutation(ctx, repo, "worktree", "remove", "--force", "--", wtPath) })

	// CommonDir 跨主仓根、主仓子目录、软链路径、worktree 根、worktree 子目录完全一致。
	mainCommon, err := CommonDir(ctx, repo)
	if err != nil || mainCommon == "" {
		t.Fatalf("主仓 CommonDir 失败：dir=%q err=%v", mainCommon, err)
	}
	subCommon, err := CommonDir(ctx, filepath.Join(repo, "pkg", "sub"))
	if err != nil || subCommon != mainCommon {
		t.Fatalf("主仓子目录 CommonDir 不一致：got=%q want=%q err=%v", subCommon, mainCommon, err)
	}
	wtCommon, err := CommonDir(ctx, wtPath)
	if err != nil || wtCommon != mainCommon {
		t.Fatalf("worktree 根 CommonDir 不一致：got=%q want=%q err=%v", wtCommon, mainCommon, err)
	}
	wtSubCommon, err := CommonDir(ctx, filepath.Join(wtPath, "pkg", "sub"))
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

	// 移除 worktree 并失效缓存后，CommonDir 不应返回过期命中。
	runTestGit(t, repo, "worktree", "remove", "--force", "--", wtPath)
	defaultCommonDirCache.invalidate(wtPath)
	if got, err := CommonDir(ctx, wtPath); err != nil || got != "" {
		t.Fatalf("移除 worktree 后 CommonDir 不应返回过期命中：got=%q err=%v", got, err)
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

func TestWorktreeSecurityHooksDisabledAndBranchDelete(t *testing.T) {
	ctx := context.Background()
	repo := initTestWorktreeRepo(t)
	wtRoot := t.TempDir()

	// 在仓库安装恶意 post-checkout 钩子与自定义 [filter "evil"] smudge，runGitWorktreeMutation 期间绝不能被触发。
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
	const branch = "plume/session-sec-test"
	if _, err := runGitWorktreeMutation(ctx, repo, "worktree", "add", "-b", branch, "--", wtPath); err != nil {
		t.Fatalf("worktree add failed: %v", err)
	}
	if _, statErr := os.Stat(pwnFile); statErr == nil {
		t.Fatalf("malicious post-checkout hook executed during runGitWorktreeMutation!")
	}
	if _, statErr := os.Stat(filterPwnFile); statErr == nil {
		t.Fatalf("malicious custom git filter.evil.smudge executed during runGitWorktreeMutation!")
	}
	if _, err := runGitWorktreeMutation(ctx, repo, "worktree", "remove", "--force", "--", wtPath); err != nil {
		t.Fatalf("worktree remove cleanup failed: %v", err)
	}
	if _, err := runGitWorktreeMutation(ctx, repo, "branch", "-D", "--", branch); err != nil {
		t.Fatalf("cleanup worktree branch failed: %v", err)
	}
}
