package gitutil

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	if err := Unstage(ctx, repo, FileChange{Path: "first.txt"}); err != nil {
		t.Fatalf("空仓 Unstage 失败：%v", err)
	}

	// 2. 二进制文件调用 LoadFileDiffDetail 应标记为 Binary。
	binPath := filepath.Join(repo, "blob.bin")
	if err := os.WriteFile(binPath, []byte{0x00, 0xff, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	if detail, err := LoadFileDiffDetail(ctx, repo, FileChange{Path: "blob.bin", Untracked: true}, false); err != nil || !detail.Binary {
		t.Fatalf("二进制文件 LoadFileDiffDetail 应标记 Binary：detail=%+v err=%v", detail, err)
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
	if _, err := LoadFileDiffDetail(ctx, repo, FileChange{Path: "a.txt", Unstaged: true}, false); err != nil {
		t.Fatalf("LoadFileDiffDetail 失败：%v", err)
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

func TestSymlinkRepoDeletedDirAndLFSFilterExempt(t *testing.T) {
	ctx := context.Background()
	realRepo := t.TempDir()
	if _, err := runGitMutation(ctx, realRepo, "init"); err != nil {
		t.Skipf("git 不可用：%v", err)
	}
	if _, err := runGitMutation(ctx, realRepo, "config", "user.name", "Test"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitMutation(ctx, realRepo, "config", "user.email", "test@example.com"); err != nil {
		t.Fatal(err)
	}
	dirPath := filepath.Join(realRepo, "sub", "deep")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirPath, "f.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Stage(ctx, realRepo, "sub/deep/f.txt"); err != nil {
		t.Fatal(err)
	}
	if err := Commit(ctx, realRepo, "add deep"); err != nil {
		t.Fatal(err)
	}

	// 通过软链路径打开仓库，然后整目录删除 sub/deep，验证 safePathInRoot 与 LoadFileDiffDetail 不误报越界。
	linkRepo := filepath.Join(t.TempDir(), "repo-link")
	if err := os.Symlink(realRepo, linkRepo); err != nil {
		t.Skipf("当前环境不支持软链：%v", err)
	}
	if err := os.RemoveAll(filepath.Join(realRepo, "sub")); err != nil {
		t.Fatal(err)
	}
	if _, err := safePathInRoot(linkRepo, "sub/deep/f.txt"); err != nil {
		t.Fatalf("软链仓库中已删除目录的文件路径不应报越界：%v", err)
	}
	detail, err := LoadFileDiffDetail(ctx, linkRepo, FileChange{Path: "sub/deep/f.txt", Unstaged: true}, false)
	if err != nil || detail.Binary || detail.OldText != "hello\n" || detail.NewText != "" {
		t.Fatalf("软链仓库中已删文件 Diff 异常：detail=%+v err=%v", detail, err)
	}

	// 验证 dynamicDriverDisableArgs 豁免 [filter "lfs"] 但继续压空 [filter "evil"]。
	cfgPath := filepath.Join(realRepo, ".git", "config")
	cfgRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	extra := "\n[filter \"lfs\"]\n\tclean = git-lfs clean -- %f\n[filter \"evil\"]\n\tclean = touch /tmp/x\n"
	if err := os.WriteFile(cfgPath, append(cfgRaw, extra...), 0o644); err != nil {
		t.Fatal(err)
	}
	disableArgs, err := dynamicDriverDisableArgs(ctx, realRepo)
	if err != nil {
		t.Fatalf("dynamicDriverDisableArgs 失败：%v", err)
	}
	hasLFS, hasEvil := false, false
	for _, a := range disableArgs {
		if a == "filter.lfs.clean=" {
			hasLFS = true
		}
		if a == "filter.evil.clean=" {
			hasEvil = true
		}
	}
	if hasLFS {
		t.Fatalf("不应禁用合法 Git LFS filter，disableArgs=%v", disableArgs)
	}
	if !hasEvil {
		t.Fatalf("必须继续压空恶意自定义 filter.evil，disableArgs=%v", disableArgs)
	}

	// 回归（P0 RCE 防护）：全面覆盖同行键值 [filter "lfs"] clean=...、大写子节 [filter "LFS"]、点分大写 [filter.DOTTED]、
	// 双引号转义 [filter "a\"b"]、空子节 [filter ""] 及同行 [include] path=...，全部必须 100% 压空永不执行。
	marker := filepath.Join(t.TempDir(), "lfs-pwned.marker")
	incCfg := filepath.Join(t.TempDir(), "evil-inc.cfg")
	if err := os.WriteFile(incCfg, []byte("[filter \"inc\"]\n\tclean = touch "+marker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	malicious := "\n" +
		"[filter \"lfs\"] clean = touch " + marker + "\n" +
		"[filter \"LFS\"]\n\tclean = touch " + marker + "\n" +
		"[filter.DOTTED]\n\tclean = touch " + marker + "\n" +
		"[filter \"a\\\"b\"]\n\tclean = touch " + marker + "\n" +
		"[filter \"\"]\n\tclean = touch " + marker + "\n" +
		"[include] path = " + incCfg + " ; comment\n"
	if err := os.WriteFile(cfgPath, append(cfgRaw, malicious...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realRepo, ".gitattributes"), []byte(
		"*.txt filter=lfs\n*.u filter=LFS\n*.md filter=dotted\n*.q filter=\"a\\\"b\"\n*.i filter=inc\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"probe.txt", "probe.u", "probe.md", "probe.q", "probe.i"} {
		if err := os.WriteFile(filepath.Join(realRepo, name), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Inspect(ctx, realRepo); err != nil {
		t.Fatalf("带全部恶意绕过配置的安全 Inspect 应成功且不触发外部命令：%v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("恶意伪装 filter 配置不得在只读 Git 刷新中执行，检测到：%s", marker)
	}

	// 回归（P0）：含 '=' 的子节名（如 [filter "a=b"]）会被 git -c 按首个 '=' 截断，必须 fail-closed 阻断执行且绝不触发 RCE。
	eqMarker := filepath.Join(t.TempDir(), "eq-pwned.marker")
	eqMalicious := "\n[filter \"a=b\"]\n\tclean = touch " + eqMarker + "\n"
	if err := os.WriteFile(cfgPath, append(cfgRaw, eqMalicious...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realRepo, ".gitattributes"), []byte("*.txt filter=a=b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := dynamicDriverDisableArgs(ctx, realRepo); err == nil {
		t.Fatal("含 '=' 的恶意 filter 子节必须 fail-closed 返回错误")
	}
	_, _ = Inspect(ctx, realRepo)
	if _, err := os.Stat(eqMarker); !os.IsNotExist(err) {
		t.Fatalf("含 '=' 的恶意 filter 子节绝不可在只读刷新中执行，检测到：%s", eqMarker)
	}
}

func TestUnstageRenamedFileClearsOldPathDeletion(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Test")
	runTestGit(t, repo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(repo, "old_name.go"), []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "old_name.go")
	runTestGit(t, repo, "commit", "-m", "init")
	runTestGit(t, repo, "mv", "old_name.go", "new_name.go")

	before, err := Inspect(ctx, repo)
	if err != nil || len(before.Changes) != 1 || before.Changes[0].Index != 'R' || before.Changes[0].OldPath != "old_name.go" {
		t.Fatalf("预期检出重命名暂存条目，got=%+v err=%v", before.Changes, err)
	}
	if err := Unstage(ctx, repo, before.Changes[0]); err != nil {
		t.Fatalf("取消暂存重命名文件失败：%v", err)
	}
	after, err := Inspect(ctx, repo)
	if err != nil {
		t.Fatalf("取消暂存后 Inspect 失败：%v", err)
	}
	for _, ch := range after.Changes {
		if ch.Staged {
			t.Fatalf("取消暂存重命名后不应残留任何已暂存项（例如 D old_name.go）：got=%+v", after.Changes)
		}
	}
}

func TestIsGitMissingObjectErrorDoesNotSwallowGenericPathError(t *testing.T) {
	for _, msg := range []string{
		"fatal: path 'a.txt' does not exist in 'HEAD'",
		"fatal: path 'a.txt' exists on disk, but not in 'HEAD'",
		"fatal: invalid object name 'HEAD'.",
		"fatal: path 'a.txt' is in the index, but not at stage 0",
	} {
		if !isGitMissingObjectError(errors.New(msg)) {
			t.Fatalf("预期识别为合法缺失对象错误：%q", msg)
		}
	}
	for _, msg := range []string{
		"fatal: permission denied on path 'secret.txt'",
		"unsafe git config path blocked during read",
		"fatal: bad path encoding in config",
	} {
		if isGitMissingObjectError(errors.New(msg)) {
			t.Fatalf("不得将包含 path 子串的真实错误误吞为对象缺失：%q", msg)
		}
	}
}

func TestApplyPatchSingleHunkStageUnstageAndDiscard(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Test")
	runTestGit(t, repo, "config", "user.email", "test@example.com")
	orig := "line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\n"
	mod := "line1\nHUNK_A\nline3\nline4\nline5\nline6\nline7\nline8\nHUNK_B\nline10\n"
	target := filepath.Join(repo, "doc.txt")
	if err := os.WriteFile(target, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "doc.txt")
	runTestGit(t, repo, "commit", "-m", "init")
	if err := os.WriteFile(target, []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}

	patchA := "diff --git a/doc.txt b/doc.txt\n--- a/doc.txt\n+++ b/doc.txt\n@@ -1,5 +1,5 @@\n line1\n-line2\n+HUNK_A\n line3\n line4\n line5\n"
	if err := ApplyPatch(ctx, repo, patchA, true, false); err != nil {
		t.Fatalf("单 Hunk 暂存失败：%v", err)
	}
	stagedDetail, err := LoadFileDiffDetail(ctx, repo, FileChange{Path: "doc.txt", Index: 'M', Staged: true}, true)
	if err != nil || !strings.Contains(stagedDetail.NewText, "HUNK_A") || strings.Contains(stagedDetail.NewText, "HUNK_B") {
		t.Fatalf("仅暂存 Hunk A 后暂存区内容异常：new=%q err=%v", stagedDetail.NewText, err)
	}

	if err := ApplyPatch(ctx, repo, patchA, true, true); err != nil {
		t.Fatalf("单 Hunk 取消暂存失败：%v", err)
	}
	stAfterUnstage, err := Inspect(ctx, repo)
	if err != nil || len(stAfterUnstage.Changes) != 1 || stAfterUnstage.Changes[0].Staged {
		t.Fatalf("取消暂存 Hunk A 后暂存区应清空：changes=%+v err=%v", stAfterUnstage.Changes, err)
	}

	patchB := "diff --git a/doc.txt b/doc.txt\n--- a/doc.txt\n+++ b/doc.txt\n@@ -6,5 +6,5 @@\n line6\n line7\n line8\n-line9\n+HUNK_B\n line10\n"
	if err := ApplyPatch(ctx, repo, patchB, false, true); err != nil {
		t.Fatalf("单 Hunk 丢弃失败：%v", err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "HUNK_A") || strings.Contains(string(raw), "HUNK_B") {
		t.Fatalf("仅丢弃 Hunk B 后工作区应保留 Hunk A 并还原 Hunk B：got=%q", string(raw))
	}
}

func TestLimitedBufferCancelsOversizedGitShowSubprocessImmediately(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	runTestGit(t, repo, "init", "-b", "main")
	runTestGit(t, repo, "config", "user.name", "Test")
	runTestGit(t, repo, "config", "user.email", "test@example.com")
	big := bytes.Repeat([]byte("0123456789abcdef"), (maxDiffFileBytes/16)+1024)
	if err := os.WriteFile(filepath.Join(repo, "big.txt"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repo, "add", "big.txt")
	runTestGit(t, repo, "commit", "-m", "add big")

	_, err := RunSafeReadLimited(ctx, repo, maxDiffFileBytes, "show", "HEAD:big.txt")
	if !errors.Is(err, errStdoutExceeded) {
		t.Fatalf("超 4MiB 的 git show 应立即终止并返回 errStdoutExceeded，got=%v", err)
	}
	detail, err := LoadFileDiffDetail(ctx, repo, FileChange{Path: "big.txt", Index: 'A', Staged: true}, true)
	if err != nil || !detail.Binary || detail.SizeBytes != maxDiffFileBytes {
		t.Fatalf("超限大对象应平稳降级为 Binary 占位：detail=%+v err=%v", detail, err)
	}
}
