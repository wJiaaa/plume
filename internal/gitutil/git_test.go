package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInspectStageDiffAndCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	ctx := context.Background()
	repo := t.TempDir()
	mustGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}
	mustGit("init")
	mustGit("config", "user.name", "Plume Test")
	mustGit("config", "user.email", "test@plume.local")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit("add", "a.txt")
	mustGit("commit", "-m", "init")

	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Inspect(ctx, repo)
	if err != nil || !st.IsRepo || len(st.Changes) != 2 {
		t.Fatalf("Inspect 异常：%+v err=%v", st, err)
	}
	oldTxt, newTxt, err := FileDiffTexts(ctx, st.Root, st.Changes[0], false)
	if err != nil || oldTxt != "v1\n" || newTxt != "v2\n" {
		t.Fatalf("FileDiffTexts 异常：old=%q new=%q err=%v", oldTxt, newTxt, err)
	}
	if err := Stage(ctx, st.Root, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Commit(ctx, st.Root, "update a"); err != nil {
		t.Fatal(err)
	}
	st2, err := Inspect(ctx, repo)
	if err != nil || len(st2.Changes) != 1 || st2.Changes[0].Path != "b.txt" {
		t.Fatalf("提交后状态异常：%+v err=%v", st2, err)
	}
}

func TestInspectDiffStatsAndBranches(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	ctx := context.Background()
	repo := t.TempDir()
	mustGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}
	mustGit("init", "-b", "main")
	mustGit("config", "user.name", "Plume Test")
	mustGit("config", "user.email", "test@plume.local")

	// 无提交（unborn HEAD）时也能统计未跟踪文本行数，且跳过二进制文件。
	if err := os.WriteFile(filepath.Join(repo, "seed.txt"), []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "bin.dat"), []byte{0x00, 0x01, 0x02, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	unborn, err := Inspect(ctx, repo)
	if err != nil || !unborn.IsRepo || unborn.Branch != "main" {
		t.Fatalf("无提交仓库 Inspect 异常：%+v err=%v", unborn, err)
	}
	if unborn.Added != 3 || unborn.Removed != 0 {
		t.Fatalf("无提交仓库行数统计应为 +3/-0，实际 +%d/-%d", unborn.Added, unborn.Removed)
	}

	mustGit("add", "seed.txt")
	mustGit("commit", "-m", "init")
	_ = os.Remove(filepath.Join(repo, "bin.dat"))

	// 修改已跟踪文件（删除 1 行、新增 2 行）+ 新增未跟踪文本文件（2 行）+ 二进制未跟踪文件（0 行）。
	if err := os.WriteFile(filepath.Join(repo, "seed.txt"), []byte("line1\nline2-mod\nline2-extra\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "fresh.txt"), []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "img.bin"), []byte{0x89, 'P', 'N', 'G', 0x00, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := Inspect(ctx, repo)
	if err != nil || !st.IsRepo {
		t.Fatalf("Inspect 异常：%+v err=%v", st, err)
	}
	if st.Added != 4 || st.Removed != 1 {
		t.Fatalf("工作区改动统计应为 +4/-1，实际 +%d/-%d", st.Added, st.Removed)
	}

	// 提交改动后测试分支列举与切换。
	mustGit("add", "-A")
	mustGit("commit", "-m", "second")
	mustGit("branch", "feature/top-bar")

	branches, err := ListBranches(ctx, repo)
	if err != nil {
		t.Fatalf("ListBranches 失败：%v", err)
	}
	if branches.Current != "main" || len(branches.Local) != 2 {
		t.Fatalf("分支列表异常：%+v", branches)
	}
	if err := SwitchBranch(ctx, repo, "feature/top-bar"); err != nil {
		t.Fatalf("SwitchBranch 失败：%v", err)
	}
	after, err := Inspect(ctx, repo)
	if err != nil || after.Branch != "feature/top-bar" {
		t.Fatalf("切分支后 Inspect 应显示 feature/top-bar，实际 %+v err=%v", after, err)
	}
}
