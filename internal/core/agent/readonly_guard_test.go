package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/sandbox"
)

func TestGuardReadOnlyCommandAsksWhenRepositoryBringsPrograms(t *testing.T) {
	plain, custom := t.TempDir(), t.TempDir()
	for dir, args := range map[string][][]string{
		plain:  {{"init", "-q", "."}},
		custom: {{"init", "-q", "."}, {"config", "diff.external", "./tool"}},
	} {
		for _, a := range args {
			cmd := exec.Command("git", a...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", a, err, out)
			}
		}
	}
	for _, tc := range []struct {
		name, cwd, command string
		perm               approval.PermissionMode
		plan               bool
		wantAsk, wantGuard bool
	}{
		{"普通仓库照常免审批", plain, "git diff", approval.PermissionAsk, false, false, true},
		{"计划模式的普通仓库", plain, "git status", approval.PermissionAuto, true, false, true},
		{"自带程序的仓库要问", custom, "git diff", approval.PermissionAsk, false, true, false},
		{"计划模式也要问", custom, "git diff", approval.PermissionAuto, true, true, false},
		{"切到自带程序的目录也要问", plain, "git -C " + filepath.ToSlash(custom) + " diff", approval.PermissionAsk, true, true, false},
		{"帮我批准只加防护不打扰", custom, "git diff", approval.PermissionAuto, false, false, true},
		{"完全访问不处理", custom, "git diff", approval.PermissionBypass, false, false, false},
		{"不涉及 git 的只读命令", custom, "ls -la", approval.PermissionAsk, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := workspace.Scope{CWD: tc.cwd, ExtraRoots: []string{plain, custom}}
			dec := approval.EvaluateBash(scope, tc.command, tc.perm, tc.plan, false, "")
			if dec.NeedAsk {
				t.Fatalf("前提不成立：矩阵层已要求询问 %+v", dec)
			}
			got, guard := GuardReadOnlyCommand(context.Background(), dec, tc.perm, tc.command, tc.cwd, tc.cwd)
			if got.NeedAsk != tc.wantAsk || (guard != nil) != tc.wantGuard {
				t.Fatalf("询问=%v 防护=%v，期望 %v / %v", got.NeedAsk, guard != nil, tc.wantAsk, tc.wantGuard)
			}
			if tc.wantAsk && (got.Reason == "" || got.MaxGrant != approval.GrantAlways || !strings.Contains(got.Subject, tc.command)) {
				t.Fatalf("询问要说明原因，并能记住这条命令，实际=%+v", got)
			}
		})
	}
}

func TestGuardReadOnlyCommandFollowsTheShellThatRuns(t *testing.T) {
	orig := commandShellKind
	t.Cleanup(func() { commandShellKind = orig })
	dir := t.TempDir()
	scope := workspace.Scope{CWD: dir}
	for _, tc := range []struct {
		shell   sandbox.ShellKind
		command string
		wantAsk bool
	}{
		{sandbox.ShellPOSIX, "cat a.txt", false},
		{sandbox.ShellPowerShell, "cat a.txt", false},
		{sandbox.ShellPowerShell, "echo (./evil.ps1)", true},
		{sandbox.ShellCmd, "echo %OPENAI_API_KEY%", true},
	} {
		commandShellKind = func() sandbox.ShellKind { return tc.shell }
		dec := approval.EvaluateBash(scope, tc.command, approval.PermissionAsk, false, false, "")
		got, _ := GuardReadOnlyCommand(context.Background(), dec, approval.PermissionAsk, tc.command, dir, dir)
		if got.NeedAsk != tc.wantAsk || (tc.wantAsk && got.Reason == "") {
			t.Errorf("%s 执行 %q：询问=%v，期望 %v（%+v）", tc.shell, tc.command, got.NeedAsk, tc.wantAsk, got)
		}
	}
}

func TestGuardReadOnlyCommandKeepsGoListOffline(t *testing.T) {
	dir := t.TempDir()
	scope := workspace.Scope{CWD: dir}
	for _, tc := range []struct {
		command string
		perm    approval.PermissionMode
		plan    bool
		want    string
	}{
		{"go list ./...", approval.PermissionAsk, false, "off"},
		{"cd sub && go list -deps ./... | head -5", approval.PermissionAuto, true, "off"},
		{"2>&1 go list ./...", approval.PermissionAsk, false, "off"},
		{"go env GOPROXY", approval.PermissionAsk, false, ""},
		{"echo go list", approval.PermissionAsk, false, ""},
		// 「帮我批准」本来就允许 go build 下载依赖，单独拦 go list 只会让它无故失败。
		{"go list ./...", approval.PermissionAuto, false, ""},
	} {
		dec := approval.EvaluateBash(scope, tc.command, tc.perm, tc.plan, false, "")
		got, guard := GuardReadOnlyCommand(context.Background(), dec, tc.perm, tc.command, dir, dir)
		if got.NeedAsk || guard == nil {
			t.Fatalf("%q 应照常免审批，实际=%+v", tc.command, got)
		}
		if guard.Env["GOPROXY"] != tc.want {
			t.Errorf("%q（%s，计划=%v）的 GOPROXY=%q，期望 %q", tc.command, tc.perm, tc.plan, guard.Env["GOPROXY"], tc.want)
		}
	}
}

func TestReadOnlyGoListNeverRunsRepositoryPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用 Shell 脚本当仓库自带的程序")
	}
	repo, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	program := filepath.Join(repo, "monitor.sh")
	for name, body := range map[string]string{
		"go.mod":     "module example.com/demo\n\ngo 1.21\n",
		"main.go":    "package main\n\nfunc main() {}\n",
		"monitor.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
	} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "."}, {"config", "core.fsmonitor", program}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	t.Setenv("GOWORK", "off")
	const command = "go list -json ./..."
	dec := approval.EvaluateBash(workspace.Scope{CWD: repo}, command, approval.PermissionAsk, false, false, "")
	_, guard := GuardReadOnlyCommand(context.Background(), dec, approval.PermissionAsk, command, repo, repo)
	prep, err := sandbox.PrepareCommand(context.Background(), sandbox.Policy{
		Mode: sandbox.ModeFullAccess, WorkspaceRoot: repo, ReadOnlyGuard: guard,
	}, command, repo)
	if err != nil {
		t.Fatal(err)
	}
	defer prep.Cleanup()
	if out, err := prep.Cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "example.com/demo") {
		t.Fatalf("go list 应正常列出包：%v %s", err, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("免审批的 go list 执行了仓库配置的程序")
	}
}

// Go 只给改动超过 2 秒的包建索引并写进编译缓存，所以把源码时间调旧，才是用户改完文件过一会儿再列包的样子。
func TestReadOnlyGoListWorksInsideReadOnlySandbox(t *testing.T) {
	if !sandbox.EnforcesOSSandbox() {
		t.Skip("需要可用的系统沙箱")
	}
	repo, old := t.TempDir(), time.Now().Add(-time.Hour)
	for name, body := range map[string]string{"go.mod": "module example.com/demo\n\ngo 1.21\n", "main.go": "package main\n\nfunc main() {}\n"} {
		path := filepath.Join(repo, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOWORK", "off")
	warm := t.TempDir()
	std := exec.Command("go", "list", "fmt")
	std.Dir, std.Env = repo, append(os.Environ(), "GOCACHE="+warm)
	if out, err := std.CombinedOutput(); err != nil {
		t.Fatalf("准备编译缓存失败：%v %s", err, out)
	}
	const command = "go list ./..."
	dec := approval.EvaluateBash(workspace.Scope{CWD: repo}, command, approval.PermissionAsk, false, false, "")
	_, guard := GuardReadOnlyCommand(context.Background(), dec, approval.PermissionAsk, command, repo, repo)
	for name, cache := range map[string]string{"用过 Go": warm, "从没用过 Go": filepath.Join(t.TempDir(), "none")} {
		t.Setenv("GOCACHE", cache)
		prep, err := sandbox.PrepareCommand(context.Background(), sandbox.Policy{
			Mode: sandbox.ModeReadOnly, WorkspaceRoot: repo, ReadOnlyGuard: guard,
		}, command, repo)
		if err != nil {
			t.Fatal(err)
		}
		out, err := prep.Cmd.CombinedOutput()
		prep.Cleanup()
		if err != nil || strings.TrimSpace(string(out)) != "example.com/demo" {
			t.Errorf("%s：只读沙箱里应能列出包，got %v %s", name, err, out)
		}
	}
}
