// worktree_security_test.go 回归验证 AddWorktree 阻断恶意仓库 post-checkout 钩子、拒绝相对路径及 RemoveWorktree 跨 worktree 防误删主仓。
package gitutil

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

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
