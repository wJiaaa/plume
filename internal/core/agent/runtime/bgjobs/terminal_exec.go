// terminal_exec.go 定义纯 Go 跨模块 terminal.exec 抽象契约与退出码哨兵/环境变量/方言命令包装纯函数。
package bgjobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ErrCmdExeWaitUnsupported 表示 cmd.exe 不支持 waitForExit 退出码哨兵，需改用 PowerShell。
var ErrCmdExeWaitUnsupported = errors.New("waiting for script completion is not supported in cmd.exe; please use PowerShell instead")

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
// 若 waitForExit=true 且 dialect==TerminalShellCmd，返回 ErrCmdExeWaitUnsupported。
func BuildTerminalCommand(dialect TerminalShellDialect, cwd, command string, env map[string]string, waitForExit bool, token string) (string, error) {
	if waitForExit && dialect == TerminalShellCmd {
		return "", ErrCmdExeWaitUnsupported
	}
	var segs []string
	if strings.TrimSpace(cwd) != "" {
		segs = append(segs, formatCDStmt(dialect, cwd))
	}
	for k, v := range env {
		if !envNameStrictRe.MatchString(k) {
			continue
		}
		segs = append(segs, formatEnvStmt(dialect, k, v))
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
		return fmt.Sprintf(" begin; %s; end; set __plume_rc $status; printf '\\n__PLUME_EXIT_%%s__:%s\\n' '%s' $__plume_rc", joined, "%d", token), nil
	case TerminalShellPowerShell:
		return fmt.Sprintf(" $global:LASTEXITCODE = $null; & { %s }; if ($null -ne $LASTEXITCODE) { $__plume_rc = $LASTEXITCODE } elseif ($?) { $__plume_rc = 0 } else { $__plume_rc = 1 }; Write-Host (\"__PLUME_EXIT_\" + \"%s\" + \"__:\" + $__plume_rc)", joined, token), nil
	default:
		// POSIX sh/bash/zsh：拆分 printf 格式串与 token，防止 PTY 命令回显误命中哨兵正则。
		return fmt.Sprintf(" { %s; }; __plume_rc=$?; printf '\\n__PLUME_EXIT_%%s__:%%d\\n' '%s' \"$__plume_rc\"", joined, token), nil
	}
}

// ParseExitSentinel 从终端屏幕/历史文本中剥离 ANSI 序列并查找指定 token 的退出码哨兵。
func ParseExitSentinel(text, token string) (int, bool) {
	if text == "" || token == "" {
		return 0, false
	}
	clean := ansiStripRe.ReplaceAllString(text, "")
	needle := "__PLUME_EXIT_" + token + "__:"
	idx := strings.LastIndex(clean, needle)
	if idx < 0 {
		return 0, false
	}
	rest := clean[idx+len(needle):]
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

func formatCDStmt(dialect TerminalShellDialect, dir string) string {
	switch dialect {
	case TerminalShellPowerShell:
		return "Set-Location -LiteralPath " + psSingleQuote(dir)
	case TerminalShellCmd:
		return fmt.Sprintf(`cd /d "%s"`, strings.ReplaceAll(dir, `"`, `\"`))
	default:
		return "cd -- " + posixSingleQuote(dir)
	}
}

func formatEnvStmt(dialect TerminalShellDialect, k, v string) string {
	switch dialect {
	case TerminalShellFish:
		return fmt.Sprintf("set -gx %s %s", k, posixSingleQuote(v))
	case TerminalShellPowerShell:
		return fmt.Sprintf("$env:%s = %s", k, psSingleQuote(v))
	case TerminalShellCmd:
		return fmt.Sprintf(`set "%s=%s"`, k, strings.ReplaceAll(v, `"`, `\"`))
	default:
		return fmt.Sprintf("export %s=%s", k, posixSingleQuote(v))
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
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
