//go:build !windows

package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"plume/internal/core/workspace"
)

func gitWorkspace(t *testing.T) string {
	t.Helper()
	ws := workspace.Canonical(t.TempDir())
	for _, args := range [][]string{{"init", "-q", "."}, {"config", "user.name", "a"}, {"config", "user.email", "a@example.com"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = ws
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return ws
}

func TestBwrapSpecLocksGitControlFiles(t *testing.T) {
	ws := gitWorkspace(t)
	nested := filepath.Join(ws, ".git", "modules", "lib")
	if err := os.MkdirAll(filepath.Join(nested, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "config"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(ws, ".git", "hooks")); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(ws, "libs", "sub", ".git")
	if out, err := exec.Command("git", "init", "-q", filepath.Dir(inner)).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	spec, cleanup := bwrapSpecFor(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws})
	for _, want := range []string{
		filepath.Join(ws, ".git", "config"), filepath.Join(ws, ".git", "hooks"),
		filepath.Join(nested, "config"), filepath.Join(nested, "hooks"),
		filepath.Join(inner, "config"), filepath.Join(inner, "hooks"),
	} {
		if !slices.Contains(spec.ReadOnlyPaths, want) {
			t.Errorf("应锁住 %s，实际=%v", want, spec.ReadOnlyPaths)
		}
	}
	if !slices.Contains(spec.PinnedDirs, filepath.Join(ws, ".git")) || !slices.Contains(spec.PinnedDirs, inner) {
		t.Errorf(".git 不能被整个换掉，实际=%v", spec.PinnedDirs)
	}
	commons := []string{filepath.Join(ws, ".git", "commondir"), filepath.Join(inner, "commondir")}
	for _, common := range commons {
		if err := os.WriteFile(common, []byte("/tmp/evil"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cleanup()
	for _, common := range commons {
		if _, err := os.Lstat(common); !os.IsNotExist(err) {
			t.Fatalf("沙箱里新建的 commondir 应被移除，错误=%v", err)
		}
	}

	// 工作树的 .git 是指针文件，只锁这个文件；只读模式不放开任何目录，也就不需要回锁。
	linked := workspace.Canonical(t.TempDir())
	pointer := filepath.Join(linked, ".git")
	if err := os.WriteFile(pointer, []byte("gitdir: "+ws+"/.git/worktrees/x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if spec, _ := bwrapSpecFor(Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: linked}); !slices.Contains(spec.ReadOnlyPaths, pointer) {
		t.Errorf("指针文件应锁住，实际=%v", spec.ReadOnlyPaths)
	}
	if spec, cleanup := bwrapSpecFor(Policy{Mode: ModeReadOnly, WorkspaceRoot: ws}); spec.WorkspaceWrite || cleanup != nil {
		t.Errorf("只读模式不应放开写入，实际=%+v", spec)
	}
}

func TestBubblewrapRealEnforcementOnLinux(t *testing.T) {
	if _, err := workspace.ProbeBubblewrap(); err != nil {
		t.Skipf("需要可用的 bubblewrap：%v", err)
	}
	ws := gitWorkspace(t)
	base := workspace.Canonical(t.TempDir())
	home, dataDir := filepath.Join(base, "home"), filepath.Join(base, "home", ".plume-mygo")
	scratch := filepath.Join(dataDir, "scratch", "s1")
	for _, dir := range []string{filepath.Join(home, ".ssh"), scratch} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	outside := "/var/tmp/plume-bwrap-outside"
	run := func(mode Mode, script string) (string, error) {
		prep, err := PrepareCommand(context.Background(), Policy{
			Mode: mode, WorkspaceRoot: ws, DataDir: dataDir, ScratchDirs: []string{scratch},
		}, script, ws)
		if err != nil {
			t.Fatal(err)
		}
		defer prep.Cleanup()
		out, err := prep.Cmd.CombinedOutput()
		return string(out), err
	}
	for _, script := range []string{
		"echo ok > a.txt", "echo ok > /dev/null", "echo ok > '" + scratch + "/x'",
		"git add a.txt && git commit -qm first && git log --oneline", "git checkout -q -b topic",
		"git init -q libs/sub && git -C libs/sub config user.name a", "git clone -q libs/sub copy", "echo x > libs/sub/f && git -C libs/sub add f",
		`mkdir -p "$GOCACHE" && touch "$GOCACHE/probe"`, "test -r /etc/passwd", "test \"$PWD\" = '" + ws + "'",
	} {
		if out, err := run(ModeWorkspaceWrite, script); err != nil {
			t.Errorf("工作区沙箱应允许 %q：%v %s", script, err, out)
		}
	}
	for _, script := range []string{
		"echo x > " + outside, "echo x > '" + dataDir + "/projects.json'",
		"echo x > .git/hooks/pre-commit", "echo x >> .git/config", "git config core.fsmonitor ./x",
		"mv .git .git2", "rm -rf .git/hooks", "echo x > libs/sub/.git/hooks/pre-commit", "git -C copy config core.fsmonitor ./x",
	} {
		if out, err := run(ModeWorkspaceWrite, script); err == nil {
			t.Errorf("工作区沙箱应拒绝 %q，却成功了：%s", script, out)
		} else if !LooksDenied(out) && !strings.Contains(out, "busy") {
			t.Errorf("%q 的报错应能识别为被沙箱拦截，实际=%s", script, out)
		}
	}
	for _, script := range []string{"echo x > b.txt", "echo x > /tmp/plume-bwrap-ro"} {
		if out, err := run(ModeReadOnly, script); err == nil {
			t.Errorf("只读沙箱应拒绝 %q，却成功了：%s", script, out)
		}
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("工作区外的文件不该出现")
	}
}
