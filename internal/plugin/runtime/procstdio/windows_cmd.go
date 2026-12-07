// windows_cmd.go 实现 Windows 平台 .cmd/.bat 批处理垫片的安全 cmd.exe /d /s /c 命令行拼装与 System32 绝对路径解析。
package procstdio

import (
	"os/exec"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// setWindowsRawCmdLine 由 proc_windows.go 在 init 阶段注册，将预拼装的命令行写入 SysProcAttr.CmdLine。
var setWindowsRawCmdLine = func(_ *exec.Cmd, _ string) {}

// isWindowsBatchPath 判断可执行路径是否为 Windows 批处理脚本（.cmd / .bat）。
func isWindowsBatchPath(path string) bool {
	lower := strings.ToLower(strings.TrimSpace(path))
	return len(lower) > 4 && (strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat"))
}

// windowsSystem32Binary 解析 %SystemRoot%\System32\<exeName> 绝对路径，防止被 PATH 或当前工作目录劫持。
func windowsSystem32Binary(systemRoot, exeName string) string {
	root := strings.TrimRight(strings.TrimSpace(systemRoot), `\/`)
	if root == "" {
		root = `C:\Windows`
	}
	return root + `\System32\` + exeName
}

// buildWindowsCmdLine 为 Windows .cmd/.bat 构造安全的 cmd.exe /d /s /c 原始命令行（写入 SysProcAttr.CmdLine）。
// 拒绝包含 NUL/CR/LF 的参数与路径，对可执行路径及含空格、分隔符或元字符的参数执行防注入转义。
func buildWindowsCmdLine(systemRoot, binaryPath string, args []string) (cmdExe string, cmdLine string, err error) {
	if strings.ContainsAny(binaryPath, "\x00\r\n\"") {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "windows batch path contains forbidden character")
	}
	cmdExe = windowsSystem32Binary(systemRoot, "cmd.exe")
	if strings.ContainsAny(cmdExe, "\x00\r\n\"") {
		return "", "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid SystemRoot for cmd.exe")
	}
	quotedBin, err := quoteWindowsCmdArg(binaryPath, true)
	if err != nil {
		return "", "", err
	}
	var inner strings.Builder
	inner.WriteString(quotedBin)
	for _, arg := range args {
		quoted, qErr := quoteWindowsCmdArg(arg, false)
		if qErr != nil {
			return "", "", qErr
		}
		inner.WriteByte(' ')
		inner.WriteString(quoted)
	}
	cmdLine = `"` + cmdExe + `" /d /s /c "` + inner.String() + `"`
	return cmdExe, cmdLine, nil
}

func quoteWindowsCmdArg(arg string, forceQuote bool) (string, error) {
	if strings.ContainsAny(arg, "\x00\r\n") {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "windows batch arg contains forbidden control character")
	}
	if arg == "" {
		return `""`, nil
	}
	if !forceQuote && isSafeUnquotedWindowsArg(arg) {
		return arg, nil
	}
	var b strings.Builder
	inQuote := false
	backslashes := 0
	openQuote := func() {
		if !inQuote {
			b.WriteByte('"')
			inQuote = true
		}
	}
	closeQuote := func() {
		if inQuote {
			for i := 0; i < backslashes; i++ {
				b.WriteString(`\\`)
			}
			backslashes = 0
			b.WriteByte('"')
			inQuote = false
		}
	}
	flushBackslashes := func() {
		for i := 0; i < backslashes; i++ {
			b.WriteByte('\\')
		}
		backslashes = 0
	}
	for i := 0; i < len(arg); i++ {
		c := arg[i]
		switch c {
		case '\\':
			openQuote()
			backslashes++
		case '"':
			openQuote()
			for j := 0; j < backslashes; j++ {
				b.WriteString(`\\`)
			}
			backslashes = 0
			b.WriteString(`""`)
		case '%':
			// 在引号外输出 ^% 以阻断 cmd.exe 的 %VAR% 环境变量展开。
			closeQuote()
			b.WriteString(`^%`)
		default:
			openQuote()
			flushBackslashes()
			b.WriteByte(c)
		}
	}
	closeQuote()
	return b.String(), nil
}

func isSafeUnquotedWindowsArg(arg string) bool {
	if strings.HasSuffix(arg, `\`) {
		return false
	}
	for i := 0; i < len(arg); i++ {
		c := arg[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '-' || c == '.' || c == '/' || c == '\\' || c == ':' || c == '@' || c == '+'
		if !ok {
			return false
		}
	}
	return true
}
