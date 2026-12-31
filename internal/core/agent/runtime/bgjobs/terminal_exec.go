// terminal_exec.go 定义纯 Go 跨模块 terminal.exec 抽象契约与退出码哨兵/环境变量/方言命令包装及路径安全转义纯函数。
package bgjobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// ErrCmdExeWaitUnsupported 表示 cmd.exe 不支持 waitForExit 退出码哨兵，需改用 PowerShell。
var ErrCmdExeWaitUnsupported = errors.New("waiting for script completion is not supported in cmd.exe; please use PowerShell instead")

// ErrUnsafeCmdArgument 表示参数含 cmd.exe 无法安全转义的控制字符、双引号或成对百分号，按 fail-closed 拒绝拼装。
var ErrUnsafeCmdArgument = errors.New("unsafe argument for cmd.exe: control characters, double quotes, and multiple percent signs are not supported")

// TerminalShellDialect 标识交互终端的 Shell 方言。
type TerminalShellDialect string

// TerminalShellPOSIX 等常量标识终端执行器当前托管交互壳层的 Shell 方言。
const (
	TerminalShellPOSIX      TerminalShellDialect = "posix"
	TerminalShellFish       TerminalShellDialect = "fish"
	TerminalShellPowerShell TerminalShellDialect = "powershell"
	TerminalShellCmd        TerminalShellDialect = "cmd"
)

// TerminalRunOptions 描述一次向会话终端派发命令的完整请求（对齐 Electron terminal.exec 契约）。
type TerminalRunOptions struct {
	SessionID   string
	CWD         string
	Command     string
	Env         map[string]string
	Title       string
	Tag         string
	ReuseIdle   bool
	Reveal      bool
	WaitForExit bool
}

// TerminalRunResult 返回派发后的终端标签标识及可选的退出码等待通道。
type TerminalRunResult struct {
	TabID      string
	Completion <-chan TerminalExitResult
}

// TerminalExitResult 表示带 waitForExit 哨兵的终端命令执行结束态（HasCode=false 表示终端关闭或取消）。
type TerminalExitResult struct {
	ExitCode int
	HasCode  bool
	Err      error
}

// TerminalExecutor 是纯 Go 抽象契约，由 UI 终端层实现，供项目脚本与工作树初始化零环调用。
type TerminalExecutor interface {
	Run(ctx context.Context, opts TerminalRunOptions) (TerminalRunResult, error)
	Reveal(sessionID, tabID string)
	CloseByTag(sessionID, tag string)
}

var (
	envNameStrictRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	ansiStripRe     = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)
)

// NewExitSentinelToken 生成 12 字节随机十六进制哨兵令牌，防输出撞词。
func NewExitSentinelToken() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "plumesentinel01"
	}
	return hex.EncodeToString(raw[:])
}

// BuildTerminalCommand 按方言拼装带前导空格（抑制 Shell 历史）、可选切目录、环境变量注入与退出码哨兵的执行语句。
// 若 waitForExit=true 且 dialect==TerminalShellCmd，返回 ErrCmdExeWaitUnsupported；
// 若 dialect==TerminalShellCmd 且目录或环境变量值触发 fail-closed 拒接规则，返回 ErrUnsafeCmdArgument。
func BuildTerminalCommand(dialect TerminalShellDialect, cwd, command string, env map[string]string, waitForExit bool, token string) (string, error) {
	if waitForExit && dialect == TerminalShellCmd {
		return "", ErrCmdExeWaitUnsupported
	}
	var segs []string
	if cleanCWD := strings.TrimSpace(cwd); cleanCWD != "" {
		stmt, err := FormatTerminalCDCommand(dialect, cleanCWD)
		if err != nil {
			return "", err
		}
		segs = append(segs, stmt)
	}
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			if envNameStrictRe.MatchString(k) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			stmt, err := formatEnvStmt(dialect, k, env[k])
			if err != nil {
				return "", err
			}
			segs = append(segs, stmt)
		}
	}
	body := strings.TrimSpace(command)
	if body != "" {
		segs = append(segs, body)
	}
	joined := joinStmts(dialect, segs)
	if !waitForExit {
		// 前导空格在 bash/zsh/fish 下抑制历史记录。
		return " " + joined, nil
	}
	if token == "" {
		token = NewExitSentinelToken()
	}
	switch dialect {
	case TerminalShellFish:
		// 块尾显式换行，避免命令尾行含 # 注释时吞掉闭合关键字导致哨兵永久挂死。
		return fmt.Sprintf(" begin; %s\nend; set __plume_rc $status; printf '\\n__PLUME_EXIT_%%s__:%s\\n' '%s' $__plume_rc", joined, "%d", token), nil
	case TerminalShellPowerShell:
		return fmt.Sprintf(" $global:LASTEXITCODE = $null; & { %s\n}; if ($null -ne $LASTEXITCODE) { $__plume_rc = $LASTEXITCODE } elseif ($?) { $__plume_rc = 0 } else { $__plume_rc = 1 }; Write-Host (\"__PLUME_EXIT_\" + \"%s\" + \"__:\" + $__plume_rc)", joined, token), nil
	default:
		// POSIX sh/bash/zsh：用换行闭合复合块防止尾行 # 注释吃掉 };，并拆分 printf 格式串与 token 防回显误命中。
		return fmt.Sprintf(" { %s\n}; __plume_rc=$?; printf '\\n__PLUME_EXIT_%%s__:%%d\\n' '%s' \"$__plume_rc\"", joined, token), nil
	}
}

// ParseExitSentinelPlain 在不含 ANSI 转义序列的纯终端文本中零正则、零拷贝查找指定 token 的退出码哨兵。
func ParseExitSentinelPlain(text, token string) (int, bool) {
	if text == "" || token == "" {
		return 0, false
	}
	needle := "__PLUME_EXIT_" + token + "__:"
	idx := strings.LastIndex(text, needle)
	if idx < 0 {
		return 0, false
	}
	rest := text[idx+len(needle):]
	end := 0
	if end < len(rest) && rest[end] == '-' {
		end++
	}
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 || (end == 1 && rest[0] == '-') {
		return 0, false
	}
	code, err := strconv.Atoi(rest[:end])
	if err != nil {
		return 0, false
	}
	return code, true
}

// ParseExitSentinel 从终端屏幕/历史文本中剥离可能存在的 ANSI 序列并查找指定 token 的退出码哨兵。
func ParseExitSentinel(text, token string) (int, bool) {
	if text == "" || token == "" {
		return 0, false
	}
	// 无 ESC 字节时直接走纯文本快路径，避免对 10MB 终端历史做整串正则拷贝。
	if !strings.ContainsRune(text, '\x1b') {
		return ParseExitSentinelPlain(text, token)
	}
	clean := ansiStripRe.ReplaceAllString(text, "")
	return ParseExitSentinelPlain(clean, token)
}

// FormatTerminalCDCommand 按目标 Shell 方言构造安全切换目录命令；
// cmd.exe 遇到控制字符、双引号或两个及以上百分号时按 fail-closed 返回 ErrUnsafeCmdArgument。
func FormatTerminalCDCommand(dialect TerminalShellDialect, dir string) (string, error) {
	switch dialect {
	case TerminalShellPowerShell:
		return "Set-Location -LiteralPath " + psSingleQuote(dir), nil
	case TerminalShellCmd:
		if !isCmdSafeLiteral(dir) {
			return "", ErrUnsafeCmdArgument
		}
		return fmt.Sprintf(`cd /d "%s"`, dir), nil
	default:
		return "cd -- " + posixSingleQuote(dir), nil
	}
}

// QuoteTerminalPath 按目标 Shell 方言安全转义单个路径参数；
// cmd.exe 对齐 MyGo quoteCmd fail-closed 策略，遇到控制字符、双引号或两个及以上百分号时返回 ("", false)。
func QuoteTerminalPath(dialect TerminalShellDialect, path string) (string, bool) {
	if path == "" {
		return "", false
	}
	switch dialect {
	case TerminalShellCmd:
		if !isCmdSafeLiteral(path) {
			return "", false
		}
		if strings.ContainsAny(path, " &()[]{}^=;!'+,`~|<>") {
			return `"` + path + `"`, true
		}
		return path, true
	case TerminalShellPowerShell:
		return psSingleQuote(path), true
	default:
		if !strings.ContainsFunc(path, unicode.IsControl) && !strings.ContainsAny(path, " \t\n'\"\\$`!&*()[]{}|;<>?~#") {
			return path, true
		}
		return posixSingleQuote(path), true
	}
}

// QuoteTerminalPaths 按目标 Shell 方言安全转义路径列表并以空格拼接，末尾附带空格便于继续输入。
// 跳过空路径与在 cmd.exe 下不满足 fail-closed 校验的危险路径。
func QuoteTerminalPaths(dialect TerminalShellDialect, paths []string) string {
	quoted := make([]string, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if q, ok := QuoteTerminalPath(dialect, p); ok {
			quoted = append(quoted, q)
		}
	}
	if len(quoted) == 0 {
		return ""
	}
	return strings.Join(quoted, " ") + " "
}

// isCmdSafeLiteral 对齐 MyGo terminal.quoteCmd 的 fail-closed 策略：
// cmd.exe 无法在粘贴行内安全转义控制符、双引号或成对 %VAR% 展开，统一拒绝以防命令注入。
func isCmdSafeLiteral(s string) bool {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return false
	}
	if strings.ContainsRune(s, '"') {
		return false
	}
	if strings.Count(s, "%") > 1 {
		return false
	}
	return true
}

func formatEnvStmt(dialect TerminalShellDialect, k, v string) (string, error) {
	switch dialect {
	case TerminalShellFish:
		return fmt.Sprintf("set -gx %s %s", k, posixSingleQuote(v)), nil
	case TerminalShellPowerShell:
		return fmt.Sprintf("$env:%s = %s", k, psSingleQuote(v)), nil
	case TerminalShellCmd:
		if !isCmdSafeLiteral(v) {
			return "", ErrUnsafeCmdArgument
		}
		return fmt.Sprintf(`set "%s=%s"`, k, v), nil
	default:
		return fmt.Sprintf("export %s=%s", k, posixSingleQuote(v)), nil
	}
}

func joinStmts(dialect TerminalShellDialect, segs []string) string {
	switch dialect {
	case TerminalShellCmd:
		return strings.Join(segs, " && ")
	default:
		return strings.Join(segs, "; ")
	}
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func psSingleQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for _, r := range s {
		b.WriteRune(r)
		// PowerShell 将 ASCII 单引号与弯单引号均视为字符串定界符，全部双写防跳出。
		if r == '\'' || r == '\u2018' || r == '\u2019' || r == '\u201a' || r == '\u201b' {
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
