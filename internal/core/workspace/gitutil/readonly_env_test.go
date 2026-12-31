package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// readOnlyRepo 是一个会记录「哪些程序被 git 启动过」的临时仓库。
type readOnlyRepo struct {
	t           *testing.T
	root, marks string
}

func newReadOnlyRepo(t *testing.T) *readOnlyRepo {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("标记脚本依赖 POSIX Shell")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(base, "gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	r := &readOnlyRepo{t: t, root: filepath.Join(base, "repo"), marks: filepath.Join(base, "marks")}
	for _, dir := range []string{r.root, r.marks} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.write("a.txt", "1\n")
	r.git(r.root, "init", "-q", ".")
	r.git(r.root, "add", ".")
	r.git(r.root, "commit", "-qm", "init")
	r.write("a.txt", "1\n2\n")
	return r
}

func (r *readOnlyRepo) write(rel, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, rel), []byte(body), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *readOnlyRepo) git(dir string, args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=a", "-c", "user.email=a@example.com", "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// marker 返回一条会留下标记文件的 Shell 命令。
func (r *readOnlyRepo) marker(name string) string {
	return "touch '" + filepath.Join(r.marks, name) + "'; false"
}

// run 用给定环境执行一条 Shell 命令，返回输出和被启动过的程序。
func (r *readOnlyRepo) run(env map[string]string, script string) (string, []string) {
	r.t.Helper()
	old, _ := filepath.Glob(filepath.Join(r.marks, "*"))
	for _, f := range old {
		_ = os.Remove(f) // 清不掉时下面的断言会直接失败
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = r.root
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, _ := cmd.CombinedOutput() // 退出码由各用例按输出判断
	ran, _ := filepath.Glob(filepath.Join(r.marks, "*"))
	for i := range ran {
		ran[i] = filepath.Base(ran[i])
	}
	return string(out), ran
}

func (r *readOnlyRepo) guard(dirs ...string) map[string]string {
	r.t.Helper()
	guard, err := InspectReadOnlyRepos(context.Background(), dirs)
	if err != nil {
		r.t.Fatal(err)
	}
	if len(guard.Programs) > 0 {
		r.t.Fatalf("不该要求询问，实际=%v", guard.Programs)
	}
	return guard.Env
}

func TestReadOnlyRepoGuardKeepsMonitorsAndHooksFromRunning(t *testing.T) {
	r := newReadOnlyRepo(t)
	r.git(r.root, "config", "core.fsmonitor", r.marker("fsmonitor"))
	hook := filepath.Join(r.root, ".git", "hooks", "post-index-change")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n"+r.marker("hook")+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ran := r.run(nil, "git status -s"); !slices.Contains(ran, "fsmonitor") || !slices.Contains(ran, "hook") {
		t.Fatalf("夹具应能触发监视器和钩子，实际=%v", ran)
	}
	env := r.guard(r.root)
	for script, want := range map[string]string{
		"git status -s": " M a.txt", "git diff": "+2", "git log -p -1": "+1", "git describe --always --dirty": "-dirty", "git ls-files -m": "a.txt",
	} {
		out, ran := r.run(env, script)
		if len(ran) > 0 || !strings.Contains(out, want) {
			t.Errorf("%s 启动了 %v，输出=%q，期望含 %q", script, ran, out, want)
		}
	}
}

func TestReadOnlyRepoGuardRefusesEmbeddedBareRepository(t *testing.T) {
	r := newReadOnlyRepo(t)
	bare := filepath.Join(r.root, "sub")
	for _, dir := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(bare, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.write("sub/HEAD", "ref: refs/heads/main\n")
	r.write("sub/config", "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = \".\"\n\tfsmonitor = \""+r.marker("embedded")+"\"\n")
	if _, ran := r.run(nil, "cd sub && git status"); !slices.Contains(ran, "embedded") {
		t.Fatalf("夹具应能触发内嵌裸仓库，实际=%v", ran)
	}
	if out, ran := r.run(r.guard(r.root, bare), "cd sub && git status"); len(ran) > 0 {
		t.Fatalf("内嵌裸仓库的程序不该执行，实际=%v，输出=%q", ran, out)
	}
}

func TestReadOnlyRepoGuardReportsProgramsWithoutSafeOff(t *testing.T) {
	for key, value := range map[string]string{
		"diff.external": "x", "diff.evil.textconv": "x", "diff.evil.command": "x", "filter.evil.clean": "x",
		"filter.evil.process": "x", "gpg.program": "x", "gpg.ssh.program": "x", "lfs.extension.evil.clean": "x",
	} {
		r := newReadOnlyRepo(t)
		r.git(r.root, "config", key, value)
		guard, err := InspectReadOnlyRepos(context.Background(), []string{r.root})
		if err != nil || !slices.Equal(guard.Programs, []string{key}) {
			t.Errorf("仓库自带的 %s 应要求询问，实际=%v，错误=%v", key, guard.Programs, err)
		}
	}

	// 用户自己全局配置的程序（difftastic、LFS）是可信的，日常仓库配置也不该打扰。
	r := newReadOnlyRepo(t)
	r.git(r.root, "config", "--global", "diff.external", "difft")
	r.git(r.root, "config", "--global", "filter.lfs.clean", "git-lfs clean -- %f")
	r.git(r.root, "config", "core.sshCommand", "ssh -i key")
	r.git(r.root, "config", "remote.origin.url", "https://example.com/a.git")
	if env := r.guard(r.root); env["GIT_CONFIG_COUNT"] == "" {
		t.Fatalf("普通仓库应得到防护环境，实际=%v", env)
	}
}

func TestReadOnlyRepoGuardCoversSubmodules(t *testing.T) {
	r := newReadOnlyRepo(t)
	src := filepath.Join(filepath.Dir(r.root), "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "s.txt"), []byte("s\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, ".gitattributes"), []byte("*.txt filter=sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(src, "init", "-q", ".")
	r.git(src, "add", ".")
	r.git(src, "commit", "-qm", "sub")
	r.git(r.root, "submodule", "--quiet", "add", src, "sub")
	r.git(r.root, "commit", "-qam", "add sub")
	r.write("sub/s.txt", "z\n") // 与原内容等长，git 才需要跑过滤器来比较

	// 干净的子模块照常显示改动。
	if out, _ := r.run(r.guard(r.root), "git status -s"); !strings.Contains(out, "sub") {
		t.Fatalf("子模块里的改动应照常显示，实际=%q", out)
	}
	r.git(filepath.Join(r.root, "sub"), "config", "filter.sub.clean", r.marker("subclean"))
	if _, ran := r.run(nil, "git status -s"); !slices.Contains(ran, "subclean") {
		t.Fatalf("夹具应能触发子模块自带的程序，实际=%v", ran)
	}
	guard, err := InspectReadOnlyRepos(context.Background(), []string{r.root})
	if err != nil || !slices.Contains(guard.Programs, "filter.sub.clean") {
		t.Fatalf("子模块自带的程序也要询问，实际=%v，错误=%v", guard.Programs, err)
	}

	// 没在 .gitmodules 登记的子仓库不会被检查，所以默认不进去看。
	r.git(r.root, "rm", "-q", "--cached", ".gitmodules")
	if err := os.Remove(filepath.Join(r.root, ".gitmodules")); err != nil {
		t.Fatal(err)
	}
	r.git(r.root, "config", "--remove-section", "submodule.sub")
	if _, ran := r.run(r.guard(r.root), "git status -s; git diff"); len(ran) > 0 {
		t.Fatalf("未登记的子仓库不该启动程序，实际=%v", ran)
	}
}
