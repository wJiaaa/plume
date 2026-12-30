package workspace

import (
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

func stringsJoinLines(lines ...string) string {
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out
}
