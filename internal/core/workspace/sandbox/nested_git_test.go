//go:build !windows

package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

func TestNestedGitDirsSkipsRootAndToolDirectories(t *testing.T) {
	ws := workspace.Canonical(t.TempDir())
	for _, dir := range []string{".git", "apps/web/.git", "node_modules/dep/.git", "build/_deps/lib/.git", ".cache2/lib/.git"} {
		if err := os.MkdirAll(filepath.Join(ws, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pointer := filepath.Join(ws, "libs", "sub", ".git")
	if err := os.MkdirAll(filepath.Dir(pointer), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pointer, []byte("gitdir: ../../.git/modules/sub\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(ws, "apps", "web", ".git"), pointer}
	if got := nestedGitDirs(ws); !slices.Equal(got, want) {
		t.Fatalf("嵌套仓库=%v，期望=%v", got, want)
	}

	// 工作区就是主目录时不去翻用户的文稿、下载等目录，否则系统会弹授权框。
	t.Setenv("HOME", ws)
	t.Setenv("USERPROFILE", ws)
	if got := nestedGitDirs(ws); len(got) != 0 {
		t.Fatalf("主目录作工作区时不应查找，实际=%v", got)
	}
}

func TestSeatbeltProtectsNestedRepositories(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("仅在 macOS 上测试真实 Seatbelt 拦截")
	}
	if _, ok := ProbeSeatbelt(); !ok {
		t.Skip("当前沙箱环境中不可嵌套 sandbox-exec")
	}
	ws := gitWorkspace(t)
	run := func(script string) (string, error) {
		prep, err := PrepareCommand(context.Background(), Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, script, ws)
		if err != nil {
			t.Fatal(err)
		}
		defer prep.Cleanup()
		out, err := prep.Cmd.CombinedOutput()
		return string(out), err
	}
	allow := func(script string) {
		t.Helper()
		if out, err := run(script); err != nil {
			t.Fatalf("沙箱应允许 %q：%v %s", script, err, out)
		}
	}
	deny := func(script string) {
		t.Helper()
		if out, err := run(script); err == nil {
			t.Errorf("沙箱应拒绝 %q，却成功了：%s", script, out)
		} else if !LooksDenied(out) {
			t.Errorf("%q 的报错应能识别为被沙箱拦截，实际=%s", script, out)
		}
	}

	identity := "git config user.name a && git config user.email a@example.com"
	allow("git init -q libs/sub && cd libs/sub && " + identity + " && echo a > a && git add a && git commit -qm first")
	allow("git clone -q libs/sub copy && cd copy && " + identity + " && git commit -q --allow-empty -m second")

	// 新建的仓库在同一条命令里也不能放钩子，自带的 .sample 示例不会被 git 执行，所以放行。
	deny("git init -q fresh && echo x > fresh/.git/hooks/pre-commit")
	for _, script := range []string{
		"echo x > libs/sub/.git/hooks/pre-commit",
		"echo x > hook && mv hook libs/sub/.git/hooks/pre-commit",
		"echo x > libs/sub/.git/hooks/a.sample && mv libs/sub/.git/hooks/a.sample libs/sub/.git/hooks/pre-push",
		"mkdir -p swap && echo x > swap/pre-commit && rm -rf libs/sub/.git/hooks && mv swap libs/sub/.git/hooks",
		"git -C copy config core.fsmonitor ./x",
		"echo /tmp/x > copy/.git/commondir",
		"cp -R copy/.git copy/.g && rm -rf copy/.git && mv copy/.g copy/.git",
		"mv .git .g",
	} {
		deny(script)
	}

	allow("git clone -q libs/sub again && cd again && git checkout -q -b topic && echo b > b && git add b && " +
		"git -c user.name=a -c user.email=a@example.com commit -qm third")
	allow("cd libs/sub && echo c > c && git add c && git commit -qm fourth && git checkout -q -b topic")
	allow("rm -rf again && ! test -e again")
	if _, err := os.Stat(filepath.Join(ws, ".git", "config")); err != nil {
		t.Fatalf("根仓库应原样保留：%v", err)
	}
	if prof := SeatbeltProfile(Policy{Mode: ModeReadOnly, WorkspaceRoot: ws}); strings.Contains(prof, ".sample") {
		t.Fatalf("只读模式不应放行任何写入：%s", prof)
	}
}
