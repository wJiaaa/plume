//go:build !windows

package sandbox

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestWorkspaceSandboxProvidesWritableBuildCaches(t *testing.T) {
	if _, ok := ProbeSeatbelt(); !ok {
		t.Skip("需要可用的系统沙箱")
	}
	ws := t.TempDir()
	// 默认缓存在用户目录里，沙箱写不进去；不换位置的话 go build、npm install 一律失败。
	script := `for dir in "$GOCACHE" "$npm_config_cache" "$BUN_INSTALL_CACHE_DIR"; do mkdir -p "$dir" && touch "$dir/probe" && rm "$dir/probe" || exit 1; done; echo caches-ok`
	run := func(mode Mode) string {
		prep, err := PrepareCommand(context.Background(), Policy{Mode: mode, WorkspaceRoot: ws}, script, ws)
		if err != nil {
			t.Fatal(err)
		}
		defer prep.Cleanup()
		out, _ := prep.Cmd.CombinedOutput() // 成败由输出判断
		return string(out)
	}
	if out := run(ModeWorkspaceWrite); !strings.Contains(out, "caches-ok") {
		t.Fatalf("工作区沙箱里的构建缓存应可写，实际=%s", out)
	}

	dir := buildCacheRoot()
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("缓存目录应只有当前用户能访问，实际=%v，错误=%v", info, err)
	}
}

func TestBuildCacheRootRejectsForeignDirectory(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dir := buildCacheRoot()
	if dir == "" {
		t.Fatal("首次应能创建缓存目录")
	}
	// 公共临时目录里可能有别人抢先建好的同名目录或软链，不能往里读写编译结果。
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if got := buildCacheRoot(); got != "" {
		t.Fatalf("他人可写的目录不能用作缓存，实际=%q", got)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	if got := buildCacheRoot(); got != "" {
		t.Fatalf("软链不能用作缓存，实际=%q", got)
	}
}
