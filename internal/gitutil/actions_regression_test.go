package gitutil

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestUnstageInUnbornRepoAndBinaryDiffAndDiscardBoundary(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	if _, err := runGitMutation(ctx, repo, "init"); err != nil {
		t.Skipf("git 不可用：%v", err)
	}

	// 1. 刚 git init 无首次提交（unborn HEAD）时，Stage 后 Unstage 应成功回落 git rm --cached。
	if err := os.WriteFile(filepath.Join(repo, "first.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Stage(ctx, repo, "first.txt"); err != nil {
		t.Fatalf("Stage 失败：%v", err)
	}
	if err := Unstage(ctx, repo, "first.txt"); err != nil {
		t.Fatalf("空仓 Unstage 失败：%v", err)
	}

	// 2. 二进制文件调用 FileDiffTexts 应返回明确错误而非塞进编辑器。
	binPath := filepath.Join(repo, "blob.bin")
	if err := os.WriteFile(binPath, []byte{0x00, 0xff, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FileDiffTexts(ctx, repo, FileChange{Path: "blob.bin", Untracked: true}, false); err == nil {
		t.Fatal("二进制文件 FileDiffTexts 应返回错误")
	}

	// 3. Discard 拒绝越界路径，并支持删除未跟踪子目录。
	if err := Discard(ctx, repo, FileChange{Path: "../outside.txt", Untracked: true}); err == nil {
		t.Fatal("Discard 不应允许删除仓库外路径")
	}
	subDir := filepath.Join(repo, "untracked-dir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Discard(ctx, repo, FileChange{Path: "untracked-dir", Untracked: true}); err != nil {
		t.Fatalf("Discard 删除未跟踪子目录失败：%v", err)
	}
	if _, err := os.Stat(subDir); !os.IsNotExist(err) {
		t.Fatal("未跟踪子目录应已删除")
	}
}

func TestSafeReadBlocksMaliciousGitConfigAndSupportsCreateBranch(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	if _, err := runGitMutation(ctx, repo, "init"); err != nil {
		t.Skipf("git 不可用：%v", err)
	}
	if _, err := runGitMutation(ctx, repo, "config", "user.name", "Test"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitMutation(ctx, repo, "config", "user.email", "test@example.com"); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(repo, "a.txt")
	if err := os.WriteFile(fileA, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Stage(ctx, repo, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Commit(ctx, repo, "init"); err != nil {
		t.Fatal(err)
	}

	// 往 .git/config 写入恶意 fsmonitor、diff.external 与自定义 filter 驱动，验证自动读绝对不会执行它们。
	marker := filepath.Join(t.TempDir(), "pwned.marker")
	pwnCmd := "touch " + marker
	cfgPath := filepath.Join(repo, ".git", "config")
	cfgRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	injected := string(cfgRaw) +
		"\n[core]\n\tfsmonitor = " + pwnCmd + "\n" +
		"[diff]\n\texternal = " + pwnCmd + "\n" +
		"[filter \"evil\"]\n\tclean = " + pwnCmd + "\n\tsmudge = " + pwnCmd + "\n"
	if err := os.WriteFile(cfgPath, []byte(injected), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("*.txt filter=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileA, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Inspect(ctx, repo)
	if err != nil || !st.IsRepo {
		t.Fatalf("安全隔离 Inspect 应成功：st=%+v err=%v", st, err)
	}
	if _, err := ListBranches(ctx, repo); err != nil {
		t.Fatalf("ListBranches 失败：%v", err)
	}
	if _, _, err := FileDiffTexts(ctx, repo, FileChange{Path: "a.txt", Unstaged: true}, false); err != nil {
		t.Fatalf("FileDiffTexts 失败：%v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("安全隔离读命令不应触发恶意 .git/config 里的外部程序，检测到标记文件：%s", marker)
	}

	// 验证新建分支与子仓库探测。
	if IsValidBranchName("../bad") || IsValidBranchName("a b") || !IsValidBranchName("feat/p1-safe") {
		t.Fatal("IsValidBranchName 判定不符预期")
	}
	if err := CreateAndSwitchBranch(ctx, repo, "feat/p1-safe"); err != nil {
		t.Fatalf("CreateAndSwitchBranch 失败：%v", err)
	}
	st2, err := Inspect(ctx, repo)
	if err != nil || st2.Branch != "feat/p1-safe" {
		t.Fatalf("切换后分支 = %q, want feat/p1-safe (err=%v)", st2.Branch, err)
	}

	parent := t.TempDir()
	subRepo := filepath.Join(parent, "nested", "svc")
	if err := os.MkdirAll(filepath.Join(subRepo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	found := DiscoverSubRepos(parent)
	if len(found) != 1 || found[0] != subRepo {
		t.Fatalf("DiscoverSubRepos = %v, want [%s]", found, subRepo)
	}
}
