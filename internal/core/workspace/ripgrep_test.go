package workspace

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFindRipgrepBinaryRejectsUntrustedRoots(t *testing.T) {
	cwd := t.TempDir()
	extra := t.TempDir()
	allowed := t.TempDir()
	scratch := t.TempDir()
	trusted := t.TempDir()
	name := "rg"
	if runtime.GOOS == "windows" {
		name = "rg.exe"
	}
	for _, dir := range []string{cwd, extra, allowed, scratch, trusted} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PLUME_RIPGREP", "")
	t.Setenv("PATH", strings.Join([]string{cwd, extra, allowed, scratch, trusted}, string(os.PathListSeparator)))
	got := FindRipgrepBinary(Scope{
		CWD:          cwd,
		ExtraRoots:   []string{extra},
		AllowedPaths: []string{allowed},
		ScratchDirs:  []string{scratch},
	})
	want := Canonical(filepath.Join(trusted, name))
	if got != want {
		t.Fatalf("FindRipgrepBinary 应拒绝工作区/ExtraRoots/AllowedPaths/ScratchDirs 中的 rg：got=%q want=%q", got, want)
	}
}

func TestBuildRipgrepCommandAndArgsAndParseJSONMatch(t *testing.T) {
	cmd := BuildRipgrepCommand(context.Background(), "rg", []string{"--version"})
	if cmd.SysProcAttr == nil || cmd.Cancel == nil || cmd.WaitDelay <= 0 {
		t.Fatalf("BuildRipgrepCommand 必须配置进程组隔离与取消：attr=%v cancel=%v delay=%v",
			cmd.SysProcAttr != nil, cmd.Cancel != nil, cmd.WaitDelay)
	}

	filesArgs := strings.Join(BuildRipgrepFilesArgs("/repo", []string{"node_modules", "dist"}), " ")
	for _, flag := range []string{"--no-config", "--files", "--hidden", "--no-require-git", "--glob !.git", "--glob !node_modules", "--glob !dist", "-- /repo"} {
		if !strings.Contains(filesArgs, flag) {
			t.Fatalf("BuildRipgrepFilesArgs 缺少 %q：%s", flag, filesArgs)
		}
	}

	raw := `{"type":"match","data":{"path":{"text":"src/main.go"},"lines":{"text":"hello world\r\n"},"line_number":42,"submatches":[{"start":6,"end":11}]}}`
	abs, lineNo, text, spans, ok := ParseRipgrepJSONMatch(raw, "/repo")
	if !ok || abs != filepath.Join("/repo", "src/main.go") || lineNo != 42 || text != "hello world" || len(spans) != 1 || spans[0] != [2]int{6, 11} {
		t.Fatalf("ParseRipgrepJSONMatch 解析结果异常：ok=%v abs=%q line=%d text=%q spans=%v", ok, abs, lineNo, text, spans)
	}

	badPath := `{"type":"match","data":{"path":{"bytes":"//8="},"lines":{"text":"x"},"line_number":1}}`
	if _, _, _, _, ok := ParseRipgrepJSONMatch(badPath, "/repo"); ok {
		t.Fatal("缺失 path.text 的非 UTF-8 路径事件应被拒绝")
	}
}
