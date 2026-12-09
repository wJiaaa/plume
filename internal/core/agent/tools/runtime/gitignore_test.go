package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPureGoGitIgnoreRulesAndWalkWithoutSubprocess(t *testing.T) {
	ws := t.TempDir()
	// 纯目录伪造 .git（不调用外部 git 命令），验证零子进程工作。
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
	mkFile("sub/.gitignore", "nested_skip/\n*.bak\n")
	mkFile("sub/nested_skip/x.go", "skip")
	mkFile("sub/old.bak", "skip")
	mkFile("sub/ok.go", "ok")
	mkFile("secret.local", "excluded")

	if ignored, inRepo := MatchGitIgnorePath(filepath.Join(ws, "build")); !inRepo || !ignored {
		t.Fatalf("build/ 应被识别为仓库内忽略目录：ignored=%v inRepo=%v", ignored, inRepo)
	}
	if ignored, _ := MatchGitIgnorePath(filepath.Join(ws, "build", "out.bin")); !ignored {
		t.Fatal("build/out.bin 应因父目录被忽略而判定 ignored")
	}
	if ignored, _ := MatchGitIgnorePath(filepath.Join(ws, "keep.tmp")); ignored {
		t.Fatal("!keep.tmp 否定规则应生效")
	}
	if ignored, _ := MatchGitIgnorePath(filepath.Join(ws, "root_only.txt")); !ignored {
		t.Fatal("/root_only.txt 锚定规则应在根目录生效")
	}
	if ignored, _ := MatchGitIgnorePath(filepath.Join(ws, "sub", "root_only.txt")); ignored {
		t.Fatal("/root_only.txt 不应误杀子目录文件")
	}
	if ignored, _ := MatchGitIgnorePath(filepath.Join(ws, "secret.local")); !ignored {
		t.Fatal(".git/info/exclude 规则 *.local 应生效")
	}

	files, ok := WalkGitSearchFiles(context.Background(), ws)
	if !ok {
		t.Fatal("WalkGitSearchFiles 在 .git 仓库内应返回 ok=true")
	}
	joined := strings.Join(files, "\n")
	for _, want := range []string{"main.go", ".github", "keep.tmp", filepath.Join("sub", "root_only.txt"), filepath.Join("sub", "ok.go")} {
		if !strings.Contains(joined, want) {
			t.Fatalf("WalkGitSearchFiles 缺少预期文件 %q：%v", want, files)
		}
	}
	for _, forbid := range []string{"out.bin", "a.tmp", "nested_skip", "old.bak", "secret.local", string(filepath.Separator) + ".git" + string(filepath.Separator)} {
		if strings.Contains(joined, forbid) {
			t.Fatalf("WalkGitSearchFiles 不应包含被忽略路径 %q：%v", forbid, files)
		}
	}

	// 显式指向被忽略子目录时应返回空列表 + ok=true，供 glob 回退显式目录遍历。
	ignFiles, ignOK := WalkGitSearchFiles(context.Background(), filepath.Join(ws, "build"))
	if !ignOK || len(ignFiles) != 0 {
		t.Fatalf("对被忽略子目录 WalkGitSearchFiles 应返回空列表：ok=%v files=%v", ignOK, ignFiles)
	}

	// 验证 worktree .git 文件指向外部 gitdir 也能读取 info/exclude。
	wt := t.TempDir()
	extGit := filepath.Join(t.TempDir(), "wt-gitdir")
	_ = os.MkdirAll(filepath.Join(extGit, "info"), 0o755)
	_ = os.WriteFile(filepath.Join(extGit, "info", "exclude"), []byte("wt_skip.txt\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+extGit+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wt, "wt_skip.txt"), []byte("x"), 0o644)
	if ignored, inRepo := MatchGitIgnorePath(filepath.Join(wt, "wt_skip.txt")); !inRepo || !ignored {
		t.Fatalf("worktree .git 文件应正确解析 gitdir/info/exclude：ignored=%v inRepo=%v", ignored, inRepo)
	}
}
