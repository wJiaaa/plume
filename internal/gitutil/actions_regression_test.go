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
	if _, err := runGit(ctx, repo, "init"); err != nil {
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
