package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestReadOnlyGuardIgnoresProgramsInsideWorkspace(t *testing.T) {
	ws, outside := t.TempDir(), t.TempDir()
	inside := filepath.Join(ws, "node_modules", ".bin")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", strings.Join([]string{inside, ".", "bin", outside, os.Getenv("PATH")}, string(os.PathListSeparator)))
	t.Setenv("CDPATH", outside)

	lookup := func(env []string, key string) (string, bool) {
		for _, kv := range env {
			if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, key) {
				return v, true
			}
		}
		return "", false
	}
	policy := Policy{Mode: ModeFullAccess, WorkspaceRoot: ws, ReadOnlyGuard: &ReadOnlyGuard{Env: map[string]string{"GIT_OPTIONAL_LOCKS": "0"}}}
	prep, err := PrepareCommand(context.Background(), policy, "echo ok", ws)
	if err != nil {
		t.Fatal(err)
	}
	defer prep.Cleanup()
	pathValue, _ := lookup(prep.Cmd.Env, "PATH")
	dirs := filepath.SplitList(pathValue)
	if slices.Contains(dirs, inside) || slices.Contains(dirs, ".") || slices.Contains(dirs, "bin") || !slices.Contains(dirs, outside) {
		t.Fatalf("PATH 应只去掉相对目录和工作区内的目录，实际=%v", dirs)
	}
	if _, found := lookup(prep.Cmd.Env, "CDPATH"); found {
		t.Fatal("CDPATH 会让 cd 跳到没检查过的目录，应移除")
	}
	if v, _ := lookup(prep.Cmd.Env, "GIT_OPTIONAL_LOCKS"); v != "0" {
		t.Fatalf("防护环境变量应叠加到命令上，实际=%q", v)
	}

	// 工作区就是主目录时，用户自己装在主目录下的工具仍要能用。
	home, tools := t.TempDir(), ""
	tools = filepath.Join(home, "go", "bin")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	homeKey := "HOME"
	if runtime.GOOS == "windows" {
		homeKey = "USERPROFILE"
	}
	t.Setenv(homeKey, home)
	if got := outsideWorkspacePath(tools, home); got != tools {
		t.Fatalf("主目录作工作区时不应剔除 %q，实际=%q", tools, got)
	}
}
