package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIgnoreMatcherDefaultsAndGitignoreRules(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("*.local\nscratch/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitignore := stringsJoinLines(
		"# comment",
		"*.log",
		"!important.log",
		"/rootonly.txt",
		"gen/",
		"!gen/keep.go",
		"docs/**/draft.md",
		"out/*",
		"!out/sub/",
		"logs/**",
		"!logs/.gitkeep",
		"!vendor/",
		`trail\ `,
	)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(gitignore), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewIgnoreMatcher(root)
	cases := []struct {
		rel   string
		isDir bool
		want  bool
	}{
		{".", true, false},
		{".git", true, true},
		{".git/index", false, true},
		{"node_modules", true, true},
		{"pkg/node_modules/a.js", false, true},
		{"target", true, true},
		// 普通文件名恰与默认忽略目录重名时绝不可误拦。
		{"scripts/build", false, false},
		{"cmd/target", false, false},
		{".DS_Store", false, true},
		// .gitignore 显式 !vendor/ 可反选默认构建/依赖目录。
		{"vendor", true, false},
		{"vendor/lib.go", false, false},
		{"src/main.go", false, false},
		{"debug.local", false, true},
		{"scratch/tmp.txt", false, true},
		{"app.log", false, true},
		{"sub/app.log", false, true},
		{"sub/important.log", false, false},
		{"rootonly.txt", false, true},
		{"nested/rootonly.txt", false, false},
		// 按真 Git 语义，父目录 gen/ 被忽略时其内部子文件一并忽略（与 WalkDir 目录剪枝一致）。
		{"gen", true, true},
		{"gen/drop.go", false, true},
		{"gen/keep.go", false, true},
		{"docs/draft.md", false, true},
		{"docs/a/b/draft.md", false, true},
		// out/* 后跟 !out/sub/ 反选子目录后，out/sub 及其内部文件均不被忽略。
		{"out/drop.txt", false, true},
		{"out/sub", true, false},
		{"out/sub/secret.txt", false, false},
		// logs/** 仅匹配 logs 内部条目，不误忽略目录 logs 本身，故 !logs/.gitkeep 生效。
		{"logs", true, false},
		{"logs/app.txt", false, true},
		{"logs/.gitkeep", false, false},
		// 转义尾随空格与含首尾空格的合法文件名。
		{"trail ", false, true},
		{" leadingspace.txt", false, false},
	}
	for _, tc := range cases {
		if got := m.ShouldIgnore(tc.rel, tc.isDir); got != tc.want {
			t.Errorf("ShouldIgnore(%q, isDir=%v) = %v, want %v", tc.rel, tc.isDir, got, tc.want)
		}
	}
}

func TestIgnoreMatcherPathologicalGlobNoBacktrackingHang(t *testing.T) {
	root := t.TempDir()
	evilRule := strings.Repeat("**/", 20) + "target.txt\n"
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(evilRule), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewIgnoreMatcher(root)
	deep := strings.Repeat("a/", 20) + "other.txt"
	if m.ShouldIgnore(deep, false) {
		t.Fatalf("non-matching deep path should not be ignored")
	}
	matchDeep := strings.Repeat("a/", 20) + "target.txt"
	if !m.ShouldIgnore(matchDeep, false) {
		t.Fatalf("matching deep path should be ignored")
	}
}

func TestIgnoreMatcherLoadsWorktreeCommonExclude(t *testing.T) {
	base := t.TempDir()
	commonGit := filepath.Join(base, "repo.git")
	wtGit := filepath.Join(commonGit, "worktrees", "wt1")
	wtRoot := filepath.Join(base, "wt1")
	if err := os.MkdirAll(filepath.Join(commonGit, "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wtRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(commonGit, "info", "exclude"), []byte("*.wtignore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGit, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, ".git"), []byte("gitdir: "+wtGit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewIgnoreMatcher(wtRoot)
	if !m.ShouldIgnore("foo.wtignore", false) {
		t.Fatal("worktree should inherit common gitdir info/exclude rules")
	}
}

func TestIgnoreMatcherNestedGitignoreScopesAndNegation(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ws, ".git", "info", "exclude"), []byte("*.local\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("# comment\nbuild/\n*.tmp\n!keep.tmp\n/root_only.txt\n"), 0o644)

	mkFile := func(rel, content string) {
		p := filepath.Join(ws, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(content), 0o644)
	}
	mkFile("main.go", "package main")
	mkFile(".github/ci.yml", "name: ci")
	mkFile("build/out.bin", "bin")
	mkFile("a.tmp", "tmp")
	mkFile("keep.tmp", "keep")
	mkFile("root_only.txt", "ignored-at-root")
	mkFile("sub/root_only.txt", "kept-in-sub")
	mkFile("sub/.gitignore", "nested_skip/\n*.bak\n!special.tmp\n/sub_only.txt\n")
	mkFile("sub/nested_skip/x.go", "skip")
	mkFile("sub/old.bak", "skip")
	mkFile("sub/special.tmp", "unignored-by-child")
	mkFile("sub/sub_only.txt", "ignored-at-sub")
	mkFile("sub/deep/sub_only.txt", "kept-in-deep")
	mkFile("sub/ok.go", "ok")
	mkFile("secret.local", "excluded")

	// 1. 嵌套匹配器应准确应用子目录 .gitignore 作用域、子目录反选与锚定规则。
	gm := NewGitIgnoreMatcher(ws)
	cases := []struct {
		rel   string
		isDir bool
		want  bool
	}{
		{"build", true, true},
		{"build/out.bin", false, true},
		{"keep.tmp", false, false},
		{"root_only.txt", false, true},
		{"sub/root_only.txt", false, false},
		{"sub/nested_skip", true, true},
		{"sub/nested_skip/x.go", false, true},
		{"sub/old.bak", false, true},
		{"sub/special.tmp", false, false},
		{"sub/sub_only.txt", false, true},
		{"sub/deep/sub_only.txt", false, false},
		{"sub/ok.go", false, false},
		{"secret.local", false, true},
	}
	for _, tc := range cases {
		if got := gm.ShouldIgnore(tc.rel, tc.isDir); got != tc.want {
			t.Errorf("NewGitIgnoreMatcher.ShouldIgnore(%q, isDir=%v) = %v, want %v", tc.rel, tc.isDir, got, tc.want)
		}
	}

	// 2. MatchGitIgnorePath 与 WalkGitSearchFiles 复用同一套嵌套匹配器（零外部 git 进程）。
	if ignored, inRepo := MatchGitIgnorePath(filepath.Join(ws, "sub", "old.bak")); !inRepo || !ignored {
		t.Fatalf("MatchGitIgnorePath 应识别子目录 .gitignore 规则 *.bak：ignored=%v inRepo=%v", ignored, inRepo)
	}
	if ignored, inRepo := MatchGitIgnorePath(filepath.Join(ws, "sub", "special.tmp")); !inRepo || ignored {
		t.Fatalf("MatchGitIgnorePath 应支持子目录 !special.tmp 反选父规则：ignored=%v inRepo=%v", ignored, inRepo)
	}

	files, ok := WalkGitSearchFiles(context.Background(), ws)
	if !ok {
		t.Fatal("WalkGitSearchFiles 在 .git 仓库内应返回 ok=true")
	}
	joined := strings.Join(files, "\n")
	for _, want := range []string{"main.go", ".github", "keep.tmp", filepath.Join("sub", "root_only.txt"), filepath.Join("sub", "special.tmp"), filepath.Join("sub", "deep", "sub_only.txt"), filepath.Join("sub", "ok.go")} {
		if !strings.Contains(joined, want) {
			t.Fatalf("WalkGitSearchFiles 缺少预期文件 %q：%v", want, files)
		}
	}
	for _, forbid := range []string{"out.bin", "a.tmp", "nested_skip", "old.bak", "secret.local", string(filepath.Separator) + ".git" + string(filepath.Separator)} {
		if strings.Contains(joined, forbid) {
			t.Fatalf("WalkGitSearchFiles 不应包含被忽略路径 %q：%v", forbid, files)
		}
	}

	// 显式指向被忽略子目录时返回空列表 + ok=true。
	ignFiles, ignOK := WalkGitSearchFiles(context.Background(), filepath.Join(ws, "build"))
	if !ignOK || len(ignFiles) != 0 {
		t.Fatalf("对被忽略子目录 WalkGitSearchFiles 应返回空列表：ok=%v files=%v", ignOK, ignFiles)
	}

	// 3. 在 monorepo 子目录构造匹配器时自动继承祖先仓库 .gitignore，且不误判未列入 .gitignore 的 dist 目录。
	subMatcher := NewGitIgnoreMatcher(filepath.Join(ws, "sub"))
	if !subMatcher.ShouldIgnore("old.bak", false) || !subMatcher.ShouldIgnore("any.local", false) {
		t.Fatal("子目录匹配器应同时继承仓库根 .git/info/exclude 与当前子目录 .gitignore")
	}
	if subMatcher.ShouldIgnore("dist", true) {
		t.Fatal("纯 Git 忽略匹配器不应把未写入 .gitignore 的 dist 误判为已忽略")
	}
}

func stringsJoinLines(lines ...string) string {
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out
}
