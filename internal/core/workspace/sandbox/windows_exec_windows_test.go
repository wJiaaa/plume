//go:build windows

package sandbox

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestWindowsShellExecutionAndCodePageDecoding(t *testing.T) {
	ws := t.TempDir()

	// 1. read-only / workspace-write / danger-full-access 均应可正常启动且不再报 0xc0000142。
	for _, mode := range []Mode{ModeReadOnly, ModeWorkspaceWrite, ModeFullAccess} {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		prep, err := PrepareCommand(ctx, Policy{Mode: mode, WorkspaceRoot: ws}, "echo plume-win-ok", ws)
		if err != nil {
			cancel()
			t.Fatalf("mode=%s PrepareCommand 失败：%v", mode, err)
		}
		var out bytes.Buffer
		dec := NewOutputDecoder(&out)
		prep.Cmd.Stdout = dec
		prep.Cmd.Stderr = dec
		runErr := prep.Run()
		_ = dec.Flush()
		cancel()
		if runErr != nil {
			t.Fatalf("mode=%s 执行失败：%v output=%q", mode, runErr, out.String())
		}
		if !strings.Contains(out.String(), "plume-win-ok") {
			t.Fatalf("mode=%s 输出异常：%q", mode, out.String())
		}
	}

	// 2. 验证 Git Bash 优先探测、提示词标签及 PYTHONUTF8=1 / 工作目录语义。
	if gb := findGitBash(); gb != "" {
		spec := ResolveShell(ModeWorkspaceWrite, "")
		if spec.Kind != ShellPOSIX || spec.Name != "bash" {
			t.Fatalf("已安装 Git Bash (%s) 时应优先选中，实际=%+v", gb, spec)
		}
		if kind, label := DescribeShell(spec); kind != "bash" || label != "Git Bash" {
			t.Fatalf("Git Bash 提示词标签异常：kind=%q label=%q", kind, label)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		prep, err := PrepareCommand(ctx, Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, `echo "pyutf8=$PYTHONUTF8" && pwd`, ws)
		if err != nil {
			cancel()
			t.Fatalf("PrepareCommand Git Bash 失败：%v", err)
		}
		var out bytes.Buffer
		prep.Cmd.Stdout = &out
		prep.Cmd.Stderr = &out
		runErr := prep.Run()
		cancel()
		if runErr != nil || !strings.Contains(out.String(), "pyutf8=1") {
			t.Fatalf("Git Bash 环境变量或命令执行异常：err=%v out=%q", runErr, out.String())
		}
	}

	// 3. 验证 PLUME_SHELL=powershell.exe 回落到 PowerShell 可正常执行。
	t.Setenv("PLUME_SHELL", "powershell.exe")
	{
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		prep, err := PrepareCommand(ctx, Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, `Write-Output "ps-ok-$env:PYTHONUTF8"`, ws)
		if err != nil {
			cancel()
			t.Fatalf("PrepareCommand PowerShell 失败：%v", err)
		}
		var out bytes.Buffer
		prep.Cmd.Stdout = &out
		prep.Cmd.Stderr = &out
		runErr := prep.Run()
		cancel()
		if runErr != nil || !strings.Contains(out.String(), "ps-ok-1") {
			t.Fatalf("PowerShell 执行异常：err=%v out=%q", runErr, out.String())
		}
	}
	t.Setenv("PLUME_SHELL", "")

	// 4. 验证 curl.exe --output NUL 访问 HTTPS 正常返回（不再触发 0xc0000142 或 Schannel SEC_E_NO_CREDENTIALS）。
	if _, err := exec.LookPath("curl.exe"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmdStr := "curl.exe --silent --show-error --location --max-time 12 --dump-header - --output NUL https://example.com/"
		prep, err := PrepareCommand(ctx, Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, cmdStr, ws)
		if err != nil {
			t.Fatalf("PrepareCommand curl 失败：%v", err)
		}
		var out bytes.Buffer
		dec := NewOutputDecoder(&out)
		prep.Cmd.Stdout = dec
		prep.Cmd.Stderr = dec
		runErr := prep.Run()
		_ = dec.Flush()
		if runErr != nil {
			t.Fatalf("curl.exe HTTPS 失败：%v output=%q", runErr, out.String())
		}
		if !strings.Contains(out.String(), "200") {
			t.Fatalf("curl.exe HTTPS 未返回 200：%q", out.String())
		}
	}

	// 5. 验证中文系统代码页（如 CP936）经 cmd.exe 输出到管道时解码为合法 UTF-8 且无 U+FFFD 乱码。
	if cp := windowsConsoleCodePage(); cp != 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "cmd.exe", "/C", "echo 中文管道测试")
		var out bytes.Buffer
		dec := NewOutputDecoder(&out)
		cmd.Stdout = dec
		cmd.Stderr = dec
		if err := cmd.Run(); err != nil {
			t.Fatalf("cmd.exe echo 失败：%v", err)
		}
		_ = dec.Flush()
		if !strings.Contains(out.String(), "中文管道测试") || strings.ContainsRune(out.String(), '\uFFFD') {
			t.Fatalf("代码页 %d 中文输出转码失败：got=%q", cp, out.String())
		}
	}

	// 6. 验证 Kill(true) 能经 Job Object + taskkill /T /F 快速终止子进程树。
	{
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		prep, err := PrepareCommand(ctx, Policy{Mode: ModeWorkspaceWrite, WorkspaceRoot: ws}, "ping -n 30 127.0.0.1", ws)
		if err != nil {
			t.Fatalf("PrepareCommand ping 失败：%v", err)
		}
		proc, err := prep.Start()
		if err != nil {
			t.Fatalf("Start ping 失败：%v", err)
		}
		time.Sleep(300 * time.Millisecond)
		started := time.Now()
		_ = proc.Kill(true)
		_ = proc.Wait()
		if elapsed := time.Since(started); elapsed > 5*time.Second {
			t.Fatalf("Kill(true) 回收子进程树耗时过长：%s", elapsed)
		}
	}
}
