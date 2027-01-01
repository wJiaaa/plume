package gitutil

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func runTestGit(t *testing.T, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	// 因为 GitHub Runner 等宿主会在全局/系统 gitconfig 预置 git-lfs 过滤器（required=true），
	// 所以夹具命令隔离宿主配置，避免准备阶段被宿主过滤器劫持；被测生产路径仍运行在真实宿主配置下。
	cmd.Env = append(CleanEnv(os.Environ()), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
}

func TestInspectStageDiffAndCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	ctx := context.Background()
	repo := t.TempDir()
	mustGit := func(args ...string) {
		t.Helper()
		runTestGit(t, repo, args...)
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
	detail, err := LoadFileDiffDetail(ctx, st.Root, st.Changes[0], false)
	if err != nil || detail.Binary || detail.OldText != "v1\n" || detail.NewText != "v2\n" {
		t.Fatalf("LoadFileDiffDetail 异常：%+v err=%v", detail, err)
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
		runTestGit(t, repo, args...)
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

func TestCleanEnvAndInspectIgnoreInheritedGitDir(t *testing.T) {
	cleaned := CleanEnv([]string{
		"PATH=/usr/bin",
		"GIT_DIR=/tmp/host/.git/worktrees/wt",
		"git_work_tree=/tmp/host",
		"GIT_INDEX_FILE=/tmp/host/.git/index",
		"GIT_COMMON_DIR=/tmp/host/.git",
		"GIT_CONFIG_PARAMETERS='core.bare=true'",
		"GIT_QUARANTINE_PATH=/tmp/q",
		"GIT_AUTHOR_NAME=Plume",
		"SSH_AUTH_SOCK=/tmp/ssh.sock",
	})
	want := []string{
		"PATH=/usr/bin",
		"GIT_AUTHOR_NAME=Plume",
		"SSH_AUTH_SOCK=/tmp/ssh.sock",
	}
	if !slices.Equal(cleaned, want) {
		t.Fatalf("CleanEnv 过滤结果 = %v, want %v", cleaned, want)
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}

	// 准备一个独立的“宿主仓库”，模拟在 git worktree pre-commit 钩子内执行测试的场景：
	// 即使进程环境变量中存在指向宿主仓库的 GIT_DIR / GIT_WORK_TREE / GIT_INDEX_FILE，
	// 临时仓库初始化、配置与 gitutil.Inspect/Stage/Commit 也绝不能串库或污染宿主 .git/config。
	hostRepo := t.TempDir()
	runTestGit(t, hostRepo, "init", "-b", "main")
	runTestGit(t, hostRepo, "config", "user.name", "Host Author")
	runTestGit(t, hostRepo, "config", "user.email", "host@example.com")
	if err := os.WriteFile(filepath.Join(hostRepo, "host.txt"), []byte("host\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, hostRepo, "add", "host.txt")
	runTestGit(t, hostRepo, "commit", "-m", "host init")

	hostConfigPath := filepath.Join(hostRepo, ".git", "config")
	beforeHostConfig, err := os.ReadFile(hostConfigPath)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_DIR", filepath.Join(hostRepo, ".git"))
	t.Setenv("GIT_WORK_TREE", hostRepo)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(hostRepo, ".git", "index"))
	t.Setenv("GIT_COMMON_DIR", filepath.Join(hostRepo, ".git"))

	targetRepo := t.TempDir()
	runTestGit(t, targetRepo, "init", "-b", "main")
	runTestGit(t, targetRepo, "config", "user.name", "Plume Test")
	runTestGit(t, targetRepo, "config", "user.email", "test@plume.local")
	if err := os.WriteFile(filepath.Join(targetRepo, "target.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, targetRepo, "add", "target.txt")
	runTestGit(t, targetRepo, "commit", "-m", "target init")
	if err := os.WriteFile(filepath.Join(targetRepo, "target.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	st, err := Inspect(ctx, targetRepo)
	if err != nil || !st.IsRepo {
		t.Fatalf("带继承 GIT_DIR 时 Inspect 目标仓库失败：%+v err=%v", st, err)
	}
	wantRoot, err := filepath.EvalSymlinks(targetRepo)
	if err != nil {
		wantRoot = targetRepo
	}
	gotRoot, err := filepath.EvalSymlinks(st.Root)
	if err != nil {
		gotRoot = st.Root
	}
	if gotRoot != wantRoot {
		t.Fatalf("Inspect 串库：gotRoot=%q wantRoot=%q", gotRoot, wantRoot)
	}
	if len(st.Changes) != 1 || st.Changes[0].Path != "target.txt" {
		t.Fatalf("目标仓库改动列表异常：%+v", st.Changes)
	}
	if err := Stage(ctx, st.Root, "target.txt"); err != nil {
		t.Fatalf("Stage 目标仓库失败：%v", err)
	}
	if err := Commit(ctx, st.Root, "update target"); err != nil {
		t.Fatalf("Commit 目标仓库失败：%v", err)
	}

	afterHostConfig, err := os.ReadFile(hostConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeHostConfig, afterHostConfig) {
		t.Fatalf("宿主仓库 .git/config 被污染：\nbefore:\n%s\nafter:\n%s", beforeHostConfig, afterHostConfig)
	}
}

func TestInspectDetectsUnmergedConflictsAndTruncatesOverLimit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}

	// 1. 解析全部 7 种未合并冲突组合：独立标记 Conflict=true、Staged=false、Unstaged=true。
	raw := "## main\x00UU uu.txt\x00AA aa.txt\x00DD dd.txt\x00AU au.txt\x00UA ua.txt\x00DU du.txt\x00UD ud.txt\x00M  staged.txt\x00"
	_, parsed := parseStatusZ(raw)
	if len(parsed) != 8 {
		t.Fatalf("预期解析 8 条状态，实际 %d", len(parsed))
	}
	for i := range 7 {
		ch := parsed[i]
		if !ch.Conflict || ch.Staged || !ch.Unstaged {
			t.Fatalf("冲突条目 %q 标记异常：%+v", ch.Path, ch)
		}
	}
	if parsed[7].Conflict || !parsed[7].Staged || parsed[7].Unstaged {
		t.Fatalf("普通暂存条目标记异常：%+v", parsed[7])
	}

	// 2. 真实合并冲突仓库：Inspect 返回单一冲突条目，且 LoadFileDiffDetail 不因 stage-0 缺失报错。
	ctx := context.Background()
	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Plume Test")
	runTestGit(t, repo, "config", "user.email", "test@plume.local")
	if err := os.WriteFile(filepath.Join(repo, "c.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "c.txt")
	runTestGit(t, repo, "commit", "-m", "base")
	runTestGit(t, repo, "checkout", "-b", "side")
	if err := os.WriteFile(filepath.Join(repo, "c.txt"), []byte("side\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "commit", "-am", "side")
	runTestGit(t, repo, "checkout", "main")
	if err := os.WriteFile(filepath.Join(repo, "c.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "commit", "-am", "main")
	mergeCmd := exec.Command("git", "merge", "side")
	mergeCmd.Dir = repo
	mergeCmd.Env = append(CleanEnv(os.Environ()), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	_ = mergeCmd.Run() // 制造真实合并冲突

	st, err := Inspect(ctx, repo)
	if err != nil || !st.IsRepo || len(st.Changes) != 1 {
		t.Fatalf("冲突仓库 Inspect 异常：%+v err=%v", st, err)
	}
	if !st.Changes[0].Conflict || st.Changes[0].Staged || !st.Changes[0].Unstaged {
		t.Fatalf("真实 UU 冲突应标记 Conflict=true 且仅归入未暂存：%+v", st.Changes[0])
	}
	detail, err := LoadFileDiffDetail(ctx, st.Root, st.Changes[0], false)
	if err != nil || detail.OldText != "main\n" || !strings.Contains(detail.NewText, "<<<<<<<") {
		t.Fatalf("冲突文件 LoadFileDiffDetail 异常：old=%q new=%q err=%v", detail.OldText, detail.NewText, err)
	}

	// 3. 超过 500 个改动文件时截断至 MaxDiffFilesLimit 并返回准确 TruncatedCount。
	manyRepo := t.TempDir()
	runTestGit(t, manyRepo, "init", "-b", "main")
	for i := range MaxDiffFilesLimit + 5 {
		p := filepath.Join(manyRepo, fmt.Sprintf("f_%04d.txt", i))
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manySt, err := Inspect(ctx, manyRepo)
	if err != nil || len(manySt.Changes) != MaxDiffFilesLimit || manySt.TruncatedCount != 5 {
		t.Fatalf("超限状态应返回 500 条并上报 TruncatedCount=5：len=%d trunc=%d err=%v",
			len(manySt.Changes), manySt.TruncatedCount, err)
	}
}
