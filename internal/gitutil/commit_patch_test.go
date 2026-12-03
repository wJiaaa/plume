// commit_patch_test.go 验证 CollectCommitPatch 的暂存优先、工作区回落、UTF-8 安全截断、安全隔离与大 Diff 性能基准。
package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func initCommitPatchTestRepo(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = CleanEnv(os.Environ())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.name", "Plume Test")
	runGit("config", "user.email", "test@plume.local")
	return repo
}

func commitPatchGit(t testing.TB, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	cmd.Env = CleanEnv(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v 失败：%v\n%s", args, err, out)
	}
}

func TestCollectCommitPatchLifecycleAndPriority(t *testing.T) {
	ctx := context.Background()
	repo := initCommitPatchTestRepo(t)

	// 1. 刚初始化且无任何文件时应返回 ok=false, err=nil。
	got, ok, err := CollectCommitPatch(ctx, repo)
	if err != nil || ok || got.Patch != "" {
		t.Fatalf("空仓库 CollectCommitPatch = (%+v, %v, %v), want empty/false/nil", got, ok, err)
	}

	// 2. 仅未跟踪文件时走 unstaged 并附带 Untracked files 列表。
	if err := os.WriteFile(filepath.Join(repo, "alpha.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok, err = CollectCommitPatch(ctx, repo)
	if err != nil || !ok || got.Source != CommitPatchUnstaged {
		t.Fatalf("仅未跟踪文件 CollectCommitPatch = (%+v, %v, %v), want unstaged/true/nil", got, ok, err)
	}
	if !strings.Contains(got.Patch, "Untracked files:\n  alpha.txt") {
		t.Fatalf("未跟踪文件补丁缺少列表：%q", got.Patch)
	}

	// 3. 首次提交前暂存文件也应返回 staged 补丁。
	commitPatchGit(t, repo, "add", "alpha.txt")
	got, ok, err = CollectCommitPatch(ctx, repo)
	if err != nil || !ok || got.Source != CommitPatchStaged {
		t.Fatalf("空仓暂存 CollectCommitPatch = (%+v, %v, %v), want staged/true/nil", got, ok, err)
	}
	if !strings.Contains(got.Patch, "+hello") {
		t.Fatalf("暂存补丁内容缺失：%q", got.Patch)
	}

	// 提交后工作区干净应返回 ok=false。
	commitPatchGit(t, repo, "commit", "-m", "init")
	got, ok, err = CollectCommitPatch(ctx, repo)
	if err != nil || ok {
		t.Fatalf("干净工作区 CollectCommitPatch = (%+v, %v, %v), want false/nil", got, ok, err)
	}

	// 4. 工作区未暂存改动 + 新未跟踪文件应一并返回 unstaged。
	if err := os.WriteFile(filepath.Join(repo, "alpha.txt"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(repo, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "new.txt"), []byte("note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 同时验证从子目录调用也能定位到仓库根并返回完整补丁。
	got, ok, err = CollectCommitPatch(ctx, subDir)
	if err != nil || !ok || got.Source != CommitPatchUnstaged {
		t.Fatalf("未暂存改动 CollectCommitPatch = (%+v, %v, %v), want unstaged/true/nil", got, ok, err)
	}
	if !strings.Contains(got.Patch, "+world") || !strings.Contains(got.Patch, "Untracked files:\n  sub/new.txt") {
		t.Fatalf("未暂存补丁应包含 diff 与未跟踪文件，实际：\n%s", got.Patch)
	}

	// 5. 同时存在已暂存与未暂存改动时，必须优先返回已暂存补丁且不包含未暂存内容。
	if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged-only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "add", "staged.txt")
	got, ok, err = CollectCommitPatch(ctx, repo)
	if err != nil || !ok || got.Source != CommitPatchStaged {
		t.Fatalf("暂存优先 CollectCommitPatch = (%+v, %v, %v), want staged/true/nil", got, ok, err)
	}
	if !strings.Contains(got.Patch, "+staged-only") {
		t.Fatalf("暂存优先补丁应包含 staged.txt，实际：\n%s", got.Patch)
	}
	if strings.Contains(got.Patch, "+world") || strings.Contains(got.Patch, "Untracked files:") {
		t.Fatalf("暂存优先补丁不应混入未暂存改动或未跟踪列表，实际：\n%s", got.Patch)
	}
}

func TestCollectCommitPatchTruncatesUTF8Safely(t *testing.T) {
	ctx := context.Background()
	repo := initCommitPatchTestRepo(t)

	target := filepath.Join(repo, "zh.txt")
	if err := os.WriteFile(target, []byte("初始行\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "add", "zh.txt")
	commitPatchGit(t, repo, "commit", "-m", "init")

	// 构造超过 16000 字节的中文 + 4 字节表情改动，确保截断点命中多字节字符边界时仍保持合法 UTF-8。
	line := "中文提交补丁测试行🚀\n"
	content := strings.Repeat(line, 1200)
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	got, ok, err := CollectCommitPatch(ctx, repo)
	if err != nil || !ok || got.Source != CommitPatchUnstaged {
		t.Fatalf("大 diff CollectCommitPatch = (%v, %v), want ok=true err=nil", ok, err)
	}
	if !strings.HasSuffix(got.Patch, commitPatchTruncNote) {
		t.Fatalf("超长补丁应以 %q 结尾", commitPatchTruncNote)
	}
	prefix := strings.TrimSuffix(got.Patch, commitPatchTruncNote)
	if len(prefix) > commitPatchMaxBytes {
		t.Fatalf("截断前缀字节数 = %d, 超出上限 %d", len(prefix), commitPatchMaxBytes)
	}
	if len(prefix) < commitPatchMaxBytes-utf8.UTFMax {
		t.Fatalf("截断前缀过短 = %d, 期望接近 %d", len(prefix), commitPatchMaxBytes)
	}
	if !utf8.ValidString(got.Patch) {
		t.Fatal("截断后的补丁破坏了 UTF-8 编码")
	}
}

func TestCollectCommitPatchBlocksMaliciousDiffExternal(t *testing.T) {
	ctx := context.Background()
	repo := initCommitPatchTestRepo(t)

	target := filepath.Join(repo, "app.txt")
	if err := os.WriteFile(target, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitPatchGit(t, repo, "add", "app.txt")
	commitPatchGit(t, repo, "commit", "-m", "init")

	// 往 .git/config 注入恶意 diff.external 与 textconv 命令，断言 CollectCommitPatch 绝不触发执行。
	marker := filepath.Join(t.TempDir(), "diff-ext-pwned.marker")
	pwnCmd := "sh -c 'echo pwned > " + marker + "'"
	cfgPath := filepath.Join(repo, ".git", "config")
	cfgRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	injected := string(cfgRaw) +
		"\n[diff]\n\texternal = " + pwnCmd + "\n" +
		"[diff \"evil\"]\n\ttextconv = " + pwnCmd + "\n"
	if err := os.WriteFile(cfgPath, []byte(injected), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("*.txt diff=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, ok, err := CollectCommitPatch(ctx, repo)
	if err != nil || !ok || !strings.Contains(got.Patch, "+v2") {
		t.Fatalf("含恶意 diff.external 时 CollectCommitPatch 应安全返回真实补丁：got=%+v ok=%v err=%v", got, ok, err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("CollectCommitPatch 触发了恶意 diff.external/textconv，检测到标记文件：%s", marker)
	}
}

func TestCollectCommitPatchNonRepoReturnsError(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("系统未安装 git")
	}
	dir := t.TempDir()
	_, ok, err := CollectCommitPatch(context.Background(), dir)
	if err == nil || ok {
		t.Fatalf("非 Git 目录应返回明确错误：ok=%v err=%v", ok, err)
	}
}

func BenchmarkCollectCommitPatchLargeDiff(b *testing.B) {
	ctx := context.Background()
	repo := initCommitPatchTestRepo(b)

	target := filepath.Join(repo, "large.txt")
	if err := os.WriteFile(target, []byte("base\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	commitPatchGit(b, repo, "add", "large.txt")
	commitPatchGit(b, repo, "commit", "-m", "init")

	// 生成约 512 KiB 改动文件，覆盖截断前大 diff 采集开销。
	chunk := "payload line for large commit patch benchmark 0123456789abcdef\n"
	largeBody := strings.Repeat(chunk, (512*1024)/len(chunk)+1)
	if err := os.WriteFile(target, []byte(largeBody), 0o644); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, ok, err := CollectCommitPatch(ctx, repo)
		if err != nil || !ok || got.Source != CommitPatchUnstaged || !strings.HasSuffix(got.Patch, commitPatchTruncNote) {
			b.Fatalf("CollectCommitPatch 基准异常：ok=%v source=%q err=%v", ok, got.Source, err)
		}
	}
}
