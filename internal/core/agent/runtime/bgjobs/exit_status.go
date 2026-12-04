// exit_status.go 解析 POSIX 常见工具退出码语义与信号名，避免 grep/diff/test 无命中退出码 1 被误标为命令失败。
package bgjobs

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ExitInterpretation 描述一条命令退出码的人可读语义及是否应被视为真正执行失败。
type ExitInterpretation struct {
	Code    int
	Failed  bool
	Meaning string
}

var signalNames = map[int]string{
	1:  "SIGHUP",
	2:  "SIGINT",
	3:  "SIGQUIT",
	6:  "SIGABRT",
	9:  "SIGKILL",
	11: "SIGSEGV",
	13: "SIGPIPE",
	14: "SIGALRM",
	15: "SIGTERM",
}

// InterpretExitStatus 结合命令名与退出码判断是否为语义性非零成功（如 grep/rg/diff/test/git diff --quiet 返 1）。
func InterpretExitStatus(command string, exitCode int, hasOutput bool) ExitInterpretation {
	if exitCode == 0 {
		return ExitInterpretation{Code: 0, Failed: false}
	}
	if exitCode == 126 {
		return ExitInterpretation{Code: 126, Failed: true, Meaning: "command found but not executable (exit 126)"}
	}
	if exitCode == 127 {
		return ExitInterpretation{Code: 127, Failed: true, Meaning: "command not found (exit 127)"}
	}
	if exitCode > 128 && exitCode <= 192 {
		sig := exitCode - 128
		if name, ok := signalNames[sig]; ok {
			return ExitInterpretation{Code: exitCode, Failed: true, Meaning: fmt.Sprintf("terminated by %s (exit %d)", name, exitCode)}
		}
		return ExitInterpretation{Code: exitCode, Failed: true, Meaning: fmt.Sprintf("terminated by signal %d (exit %d)", sig, exitCode)}
	}
	if exitCode != 1 {
		return ExitInterpretation{Code: exitCode, Failed: true}
	}

	// 取最终管道阶段命令（POSIX 管道退出码默认由末阶段决定）。
	prog, args := lastPipelineStageCommand(command)
	switch prog {
	case "grep", "egrep", "fgrep", "rg", "ag":
		return ExitInterpretation{Code: 1, Failed: false, Meaning: "no matches found (exit 1)"}
	case "diff", "cmp":
		return ExitInterpretation{Code: 1, Failed: false, Meaning: "differences found (exit 1)"}
	case "test", "[", "[[":
		return ExitInterpretation{Code: 1, Failed: false, Meaning: "condition evaluated to false (exit 1)"}
	case "lsof":
		if !hasOutput {
			return ExitInterpretation{Code: 1, Failed: false, Meaning: "no open files or listeners matched (exit 1)"}
		}
	case "kill":
		for _, a := range args {
			if a == "-0" || a == "-s0" {
				return ExitInterpretation{Code: 1, Failed: false, Meaning: "process not running or not signalled (exit 1)"}
			}
		}
	case "nc", "ncat":
		for _, a := range args {
			if a == "-z" || strings.HasPrefix(a, "-z") {
				return ExitInterpretation{Code: 1, Failed: false, Meaning: "port closed or unreachable (exit 1)"}
			}
		}
	case "git":
		hasDiff := false
		hasQuiet := false
		for _, a := range args {
			if a == "diff" {
				hasDiff = true
			}
			if a == "--quiet" || a == "--exit-code" {
				hasQuiet = true
			}
		}
		if hasDiff && hasQuiet {
			return ExitInterpretation{Code: 1, Failed: false, Meaning: "git diff found changes (exit 1)"}
		}
	}
	return ExitInterpretation{Code: exitCode, Failed: true}
}

func lastPipelineStageCommand(command string) (string, []string) {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return "", nil
	}
	// 简单按最后一个未被引用的 | 取末段。
	var quote byte
	lastPipe := -1
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(trimmed) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == '|' {
			if (i+1 < len(trimmed) && trimmed[i+1] == '|') || (i > 0 && trimmed[i-1] == '|') {
				continue
			}
			lastPipe = i
		}
	}
	stage := trimmed
	if lastPipe >= 0 && lastPipe+1 < len(trimmed) {
		stage = strings.TrimSpace(trimmed[lastPipe+1:])
	}
	toks := splitSimpleTokens(stage)
	idx := 0
	for idx < len(toks) && strings.Contains(toks[idx], "=") && !strings.HasPrefix(toks[idx], "-") {
		idx++
	}
	if idx >= len(toks) {
		return "", nil
	}
	prog := strings.ToLower(filepath.Base(toks[idx]))
	return prog, toks[idx+1:]
}
