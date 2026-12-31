// terminal_exec_test.go 验证跨方言终端命令包装、尾行注释哨兵闭合、cmd.exe fail-closed 转义与纯文本哨兵解析。
package bgjobs

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestBuildTerminalCommandTrailingCommentClosesBlock(t *testing.T) {
	token := "0123456789abcdef01234567"

	posixStmt, err := BuildTerminalCommand(TerminalShellPOSIX, "", "echo ok # trailing comment", nil, true, token)
	if err != nil {
		t.Fatalf("POSIX 拼装失败：%v", err)
	}
	if !strings.Contains(posixStmt, "{ echo ok # trailing comment\n};") {
		t.Fatalf("POSIX 哨兵模板必须用换行闭合复合块以防尾行注释吃掉 };，got=%q", posixStmt)
	}

	fishStmt, err := BuildTerminalCommand(TerminalShellFish, "", "echo ok # trailing comment", nil, true, token)
	if err != nil {
		t.Fatalf("Fish 拼装失败：%v", err)
	}
	if !strings.Contains(fishStmt, "begin; echo ok # trailing comment\nend;") {
		t.Fatalf("Fish 哨兵模板必须用换行闭合 begin/end 块，got=%q", fishStmt)
	}

	psStmt, err := BuildTerminalCommand(TerminalShellPowerShell, "", "Write-Output ok # trailing comment", nil, true, token)
	if err != nil {
		t.Fatalf("PowerShell 拼装失败：%v", err)
	}
	if !strings.Contains(psStmt, "& { Write-Output ok # trailing comment\n};") {
		t.Fatalf("PowerShell 哨兵模板必须用换行闭合脚本块，got=%q", psStmt)
	}

	if runtime.GOOS != "windows" {
		out, err := exec.Command("/bin/sh", "-c", posixStmt).CombinedOutput()
		if err != nil {
			t.Fatalf("POSIX 含尾注释哨兵语句执行失败：%v output=%q", err, string(out))
		}
		code, ok := ParseExitSentinelPlain(string(out), token)
		if !ok || code != 0 {
			t.Fatalf("POSIX 含尾注释哨兵未正常输出退出码 0：ok=%v code=%d out=%q", ok, code, string(out))
		}
	}
}

func TestCmdExeQuotingFailClosedAcrossCDEnvAndPaths(t *testing.T) {
	unsafeValues := []string{
		`C:\b"c.txt`,
		`C:\tmp\%PATH%\x.txt`,
		"C:\\tmp\\a\ncalc.exe",
		"C:\\tmp\\a\rcalc.exe",
		"C:\\tmp\\a\tfile.txt",
	}
	for _, bad := range unsafeValues {
		if _, err := FormatTerminalCDCommand(TerminalShellCmd, bad); !errors.Is(err, ErrUnsafeCmdArgument) {
			t.Errorf("cmd cd 遇到危险目录 %q 应 fail-closed 返回 ErrUnsafeCmdArgument，got=%v", bad, err)
		}
		if _, err := BuildTerminalCommand(TerminalShellCmd, "", "echo hi", map[string]string{"FOO": bad}, false, ""); !errors.Is(err, ErrUnsafeCmdArgument) {
			t.Errorf("cmd env 遇到危险值 %q 应 fail-closed 返回 ErrUnsafeCmdArgument，got=%v", bad, err)
		}
		if q, ok := QuoteTerminalPath(TerminalShellCmd, bad); ok || q != "" {
			t.Errorf("cmd QuoteTerminalPath 遇到危险路径 %q 应拒绝，got=(%q, %v)", bad, q, ok)
		}
	}

	// 合法值：单百分号、空格、常见元字符（无引号/控制符/双百分号）应安全通过。
	if stmt, err := FormatTerminalCDCommand(TerminalShellCmd, `C:\work\100% done`); err != nil || stmt != `cd /d "C:\work\100% done"` {
		t.Fatalf("合法 cmd cd 格式化异常：stmt=%q err=%v", stmt, err)
	}
	if stmt, err := BuildTerminalCommand(TerminalShellCmd, `C:\work`, "echo hi", map[string]string{"RATE": "100%"}, false, ""); err != nil || !strings.Contains(stmt, `set "RATE=100%"`) {
		t.Fatalf("合法 cmd env 拼装异常：stmt=%q err=%v", stmt, err)
	}
	gotPaths := QuoteTerminalPaths(TerminalShellCmd, []string{
		`C:\tmp\plain.txt`,
		`C:\Users\my app\100% done.txt`,
		`C:\b"c.txt`,
		`C:\tmp\%PATH%\x.txt`,
		"C:\\tmp\\a\ncalc.exe",
	})
	if want := `C:\tmp\plain.txt "C:\Users\my app\100% done.txt" `; gotPaths != want {
		t.Fatalf("QuoteTerminalPaths cmd fail-closed 过滤结果异常：got=%q want=%q", gotPaths, want)
	}
}

func TestPowerShellCurlyQuoteEscapingAndPlainSentinelParser(t *testing.T) {
	got, ok := QuoteTerminalPath(TerminalShellPowerShell, "C:\\Users\\o\u2019neil\\a'b.txt")
	if !ok || got != "'C:\\Users\\o\u2019\u2019neil\\a''b.txt'" {
		t.Fatalf("PowerShell 弯单引号与 ASCII 单引号均应双写转义，got=%q ok=%v", got, ok)
	}

	token := "abcdef0123456789abcdef01"
	plain := "build ok\n__PLUME_EXIT_" + token + "__:127\n"
	if code, ok := ParseExitSentinelPlain(plain, token); !ok || code != 127 {
		t.Fatalf("ParseExitSentinelPlain 解析失败：code=%d ok=%v", code, ok)
	}
	if code, ok := ParseExitSentinelPlain("prefix __PLUME_EXIT_"+token+"__:-3\n", token); !ok || code != -3 {
		t.Fatalf("ParseExitSentinelPlain 负数退出码解析失败：code=%d ok=%v", code, ok)
	}
	if _, ok := ParseExitSentinelPlain("prefix __PLUME_EXIT_"+token+"__:\n", token); ok {
		t.Fatal("缺少数字退出码时 ParseExitSentinelPlain 应返回 false")
	}
	ansi := "line\x1b[32m\n__PLUME_EXIT_" + token + "__:9\x1b[0m\n"
	if code, ok := ParseExitSentinel(ansi, token); !ok || code != 9 {
		t.Fatalf("ParseExitSentinel 带 ANSI 解析失败：code=%d ok=%v", code, ok)
	}
}
