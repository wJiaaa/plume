// windows_cmd_test.go 跨平台覆盖 Windows .cmd/.bat 检测、System32 绝对路径解析、安全命令行转义与防注入校验。
package procstdio

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestWindowsBatchDetectionAndSystem32Path(t *testing.T) {
	for _, path := range []string{
		`C:\Users\Alice\AppData\Roaming\npm\codex.cmd`,
		`C:\Tools\CLAUDE.CMD`,
		`C:\Tools\gemini.bat`,
		`D:\bin\Tool.BAT`,
	} {
		if !isWindowsBatchPath(path) {
			t.Fatalf("isWindowsBatchPath(%q) = false, want true", path)
		}
	}
	for _, path := range []string{
		`C:\Tools\codex.exe`,
		`/usr/local/bin/codex`,
		`.cmd`,
		`.bat`,
		``,
	} {
		if isWindowsBatchPath(path) {
			t.Fatalf("isWindowsBatchPath(%q) = true, want false", path)
		}
	}

	if got := windowsSystem32Binary(`D:\WinDir`, "taskkill.exe"); got != `D:\WinDir\System32\taskkill.exe` {
		t.Fatalf("windowsSystem32Binary(custom) = %q", got)
	}
	if got := windowsSystem32Binary(`D:\WinDir\`, "cmd.exe"); got != `D:\WinDir\System32\cmd.exe` {
		t.Fatalf("windowsSystem32Binary(trailing slash) = %q", got)
	}
	if got := windowsSystem32Binary("", "taskkill.exe"); got != `C:\Windows\System32\taskkill.exe` {
		t.Fatalf("windowsSystem32Binary(empty fallback) = %q", got)
	}
}

func TestBuildWindowsCmdLineQuotingAndInjectionGuard(t *testing.T) {
	bin := `C:\Users\Alice Smith\AppData\Roaming\npm\codex.cmd`
	cmdExe, cmdLine, err := buildWindowsCmdLine(
		`C:\Windows`,
		bin,
		[]string{
			"--version",
			"--model=o3",
			"hello & whoami",
			`a"b&calc`,
			`C:\dir\`,
			`C:\my dir\`,
			`%PATH%`,
			"",
		},
	)
	if err != nil {
		t.Fatalf("buildWindowsCmdLine failed: %v", err)
	}
	if cmdExe != `C:\Windows\System32\cmd.exe` {
		t.Fatalf("cmdExe = %q, want C:\\Windows\\System32\\cmd.exe", cmdExe)
	}
	want := `"C:\Windows\System32\cmd.exe" /d /s /c ""C:\Users\Alice Smith\AppData\Roaming\npm\codex.cmd" --version "--model=o3" "hello & whoami" "a""b&calc" "C:\dir\\" "C:\my dir\\" ^%"PATH"^% """`
	if cmdLine != want {
		t.Fatalf("cmdLine =\n  %s\nwant:\n  %s", cmdLine, want)
	}

	// 含 NUL / CR / LF 的参数与路径必须直接拒绝，杜绝命令行截断注入。
	for _, badArg := range []string{"ok\ncalc", "ok\rcalc", "ok\x00calc"} {
		if _, _, err := buildWindowsCmdLine(`C:\Windows`, bin, []string{badArg}); err == nil {
			t.Fatalf("expected error for forbidden arg %q", badArg)
		} else {
			assertErrCode(t, err, pluginapi.CodeInvalidArgument)
		}
	}
	for _, badBin := range []string{`C:\a"b.cmd`, "C:\\a\nb.cmd", "C:\\a\rb.cmd", "C:\\a\x00b.cmd"} {
		if _, _, err := buildWindowsCmdLine(`C:\Windows`, badBin, nil); err == nil {
			t.Fatalf("expected error for forbidden binaryPath %q", badBin)
		} else {
			assertErrCode(t, err, pluginapi.CodeInvalidArgument)
		}
	}
}

func TestBuildPlatformExecCmdForWindowsBatchAndExe(t *testing.T) {
	var capturedCmdLine string
	prevHook := setWindowsRawCmdLine
	setWindowsRawCmdLine = func(_ *exec.Cmd, cmdLine string) {
		capturedCmdLine = cmdLine
	}
	defer func() { setWindowsRawCmdLine = prevHook }()

	batchBin := `C:\Users\Dev\npm\claude.cmd`
	cmd, err := buildPlatformExecCmdForOS("windows", `E:\Windows`, batchBin, []string{"--print", "hi | calc"}, SandboxModeNone, `C:\work`, "", nil)
	if err != nil {
		t.Fatalf("buildPlatformExecCmdForOS(.cmd) failed: %v", err)
	}
	if cmd.Path != `E:\Windows\System32\cmd.exe` {
		t.Fatalf("cmd.Path = %q, want E:\\Windows\\System32\\cmd.exe", cmd.Path)
	}
	if !strings.Contains(capturedCmdLine, `/d /s /c ""C:\Users\Dev\npm\claude.cmd" --print "hi | calc""`) {
		t.Fatalf("unexpected captured CmdLine: %s", capturedCmdLine)
	}

	// 非批处理 .exe 不走 cmd.exe 包装。
	capturedCmdLine = ""
	exeBin := `C:\Tools\claude.exe`
	exeCmd, err := buildPlatformExecCmdForOS("windows", `E:\Windows`, exeBin, []string{"--version"}, SandboxModeNone, `C:\work`, "", nil)
	if err != nil {
		t.Fatalf("buildPlatformExecCmdForOS(.exe) failed: %v", err)
	}
	if exeCmd.Path != exeBin || capturedCmdLine != "" {
		t.Fatalf(".exe must launch directly without cmd.exe wrapper: path=%q cmdLine=%q", exeCmd.Path, capturedCmdLine)
	}
}
