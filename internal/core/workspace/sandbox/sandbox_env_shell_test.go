package sandbox

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSanitizeAndQuietEnvInjection(t *testing.T) {
	m := map[string]string{
		"PATH":                  "/usr/bin:/bin",
		"SHLVL":                 "3",
		"TERM_PROGRAM":          "iTerm.app",
		"ITERM_SESSION_ID":      "abc",
		"TMUX":                  "/tmp/tmux",
		"ELECTRON_RUN_AS_NODE":  "1",
		"DISABLE_AUTO_UPDATE":   "true",
		"CUSTOM_USER_API_TOKEN": "keep-me",
	}
	SanitizeEnvMap(m)
	for _, dropped := range []string{"SHLVL", "TERM_PROGRAM", "ITERM_SESSION_ID", "TMUX", "ELECTRON_RUN_AS_NODE", "DISABLE_AUTO_UPDATE"} {
		if _, ok := m[dropped]; ok {
			t.Errorf("瞬态/终端变量 %s 应被消毒剔除", dropped)
		}
	}
	if m["CUSTOM_USER_API_TOKEN"] != "keep-me" {
		t.Fatal("普通用户环境变量不应被误删")
	}

	t.Setenv("PLUME_RIPGREP", filepath.Join(t.TempDir(), "rg"))
	ci := runtime.GOOS == "windows"
	envMap := envSliceToMapCaseAware(CommandEnv(map[string]string{"EXTRA_TEST": "ok"}), ci)
	for k, want := range map[string]string{
		"TERM":                "dumb",
		"NO_COLOR":            "1",
		"GIT_PAGER":           "cat",
		"PAGER":               "cat",
		"GIT_EDITOR":          "true",
		"GIT_TERMINAL_PROMPT": "0",
		"PYTHONIOENCODING":    "utf-8",
		"PYTHONUTF8":          "1",
		"EXTRA_TEST":          "ok",
	} {
		if envMap[k] != want {
			t.Errorf("CommandEnv[%s] = %q, want %q", k, envMap[k], want)
		}
	}
	pathKey := findEnvKeyCaseAware(envMap, "PATH", ci)
	if !strings.Contains(envMap[pathKey], filepath.Dir(os.Getenv("PLUME_RIPGREP"))) {
		t.Errorf("PATH 应追加 PLUME_RIPGREP 所在目录，got=%q", envMap[pathKey])
	}
}

func TestShellSelectionAndPowerShellScriptFormat(t *testing.T) {
	// Unix 下 zsh 应带 +o nomatch -c
	zshSpec := ShellSpec{Path: "/bin/zsh", Kind: ShellPOSIX, Name: "zsh"}
	args, cleanup, err := BuildShellArgs(zshSpec, "ls *.go")
	if err != nil {
		t.Fatal(err)
	}
	if cleanup != nil {
		cleanup()
	}
	if len(args) != 4 || args[0] != "+o" || args[1] != "nomatch" || args[2] != "-c" {
		t.Fatalf("zsh 参数应为 [+o nomatch -c cmd]，got=%v", args)
	}

	// Unix 下不支持 fish，自动回落到 POSIX shell。
	gotUnix := resolveShellFor("darwin", ModeWorkspaceWrite, "", "/opt/homebrew/bin/fish", "")
	if gotUnix.Name == "fish" {
		t.Fatalf("不应直接将 fish 作为受控命令 Shell：%v", gotUnix)
	}

	// Windows 所有档位统一尊重 PLUME_SHELL（不再因 read-only/workspace-write 强切 PowerShell）。
	fakeBash := filepath.Join(t.TempDir(), "bash.exe")
	if err := os.WriteFile(fakeBash, []byte{}, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Mode{ModeReadOnly, ModeWorkspaceWrite, ModeFullAccess} {
		gotWin := resolveShellFor("windows", mode, fakeBash, "", "")
		if gotWin.Kind != ShellPOSIX || gotWin.Name != "bash" || gotWin.Path != fakeBash {
			t.Fatalf("Windows %s 模式应尊重 PLUME_SHELL 指定的 Git Bash，got=%+v", mode, gotWin)
		}
	}
	if kind, label := describeShellFor("windows", ShellSpec{Path: fakeBash, Kind: ShellPOSIX, Name: "bash"}); kind != "bash" || label != "Git Bash" {
		t.Fatalf("Windows bash 提示词描述异常：kind=%q label=%q", kind, label)
	}
	if kind, label := describeShellFor("windows", ShellSpec{Path: "pwsh.exe", Kind: ShellPowerShell, Name: "pwsh"}); kind != "powershell" || label != "PowerShell 7" {
		t.Fatalf("Windows pwsh 提示词描述异常：kind=%q label=%q", kind, label)
	}
	if kind, label := describeShellFor("windows", ShellSpec{Path: "powershell.exe", Kind: ShellPowerShell, Name: "powershell"}); kind != "powershell" || label != "Windows PowerShell 5.1" {
		t.Fatalf("Windows powershell 提示词描述异常：kind=%q label=%q", kind, label)
	}

	// PowerShell 脚本包装应含 UTF-8 BOM、UTF-8 编码声明与错误码透传。
	raw := FormatPowerShellScript("Write-Output 'hi'")
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("PowerShell .ps1 脚本必须带 UTF-8 BOM")
	}
	text := string(raw[3:])
	if !strings.Contains(text, "[Console]::OutputEncoding") || !strings.Contains(text, "$LASTEXITCODE") {
		t.Fatalf("PowerShell 脚本包装缺失编码或退出码透传：%q", text)
	}
}

func TestLooksDeniedOutputClassification(t *testing.T) {
	if !LooksDenied("Access is denied") || !LooksDenied("Operation not permitted") || !LooksDenied("Win32 error 5") {
		t.Fatal("LooksDenied 漏判真实沙箱拒绝输出")
	}
	if LooksDenied("git@github.com: Permission denied (publickey).") {
		t.Fatal("LooksDenied 不应误判 SSH 公钥认证失败")
	}
}

func TestCommandEnvContextBoundsSlowLoginProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不执行 Unix 登录 Shell 探测")
	}
	t.Setenv("TERM", "dumb")
	t.Setenv("TERM_PROGRAM", "")

	// 模拟进行中的慢速登录 Shell 探测，验证有界 ctx 会按时回退而不饿死调用方预算。
	blockCh := make(chan struct{})
	loginEnvMu.Lock()
	origDone, origWait, origCached := loginEnvDone, loginEnvWaitCh, loginEnvCached
	loginEnvDone = false
	loginEnvWaitCh = blockCh
	loginEnvCached = nil
	loginEnvMu.Unlock()
	t.Cleanup(func() {
		close(blockCh)
		loginEnvMu.Lock()
		loginEnvDone, loginEnvWaitCh, loginEnvCached = origDone, origWait, origCached
		loginEnvMu.Unlock()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	envMap := envSliceToMap(CommandEnvContext(ctx, map[string]string{"HOOK_EXTRA": "ok"}))
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("CommandEnvContext 未在 ctx 超时内回退：elapsed=%s", elapsed)
	}
	if envMap["HOOK_EXTRA"] != "ok" || envMap["NO_COLOR"] != "1" || envMap["TERM"] != "dumb" {
		t.Fatalf("回退环境缺少预期键：extra=%q no_color=%q term=%q", envMap["HOOK_EXTRA"], envMap["NO_COLOR"], envMap["TERM"])
	}
}

func TestProbeLoginShellEnvDoesNotHangInteractiveProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不执行 Unix 登录 Shell 探测")
	}
	if detectLoginShell() == "" {
		t.Skip("当前环境未检测到可用登录 Shell")
	}
	started := time.Now()
	probed := probeLoginShellEnv()
	elapsed := time.Since(started)
	if elapsed >= 3*time.Second {
		t.Fatalf("probeLoginShellEnv 耗时过长（疑似 Setpgid 下交互式 Shell 触发作业控制挂起）：elapsed=%s", elapsed)
	}
	if len(probed) == 0 {
		t.Fatalf("probeLoginShellEnv 应返回非空环境变量表（elapsed=%s）", elapsed)
	}
}
