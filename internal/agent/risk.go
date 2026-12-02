package agent

import (
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/locales"
	"plume/internal/workspace"
)

// CommandRisk 描述对一条 shell 命令的风险判定。
type CommandRisk struct {
	Risky        bool
	Reason       string
	MustAskHuman bool // 命中保护目录或密钥时，连完全访问模式也必须人工确认
	AllowAlways  bool
}

var (
	pipeToShellPattern   = regexp.MustCompile(`(?i)\b(curl|wget)\b[^|]*\|\s*(?:sudo\s+)?(?:sh|bash|zsh|dash|fish|python[0-9.]*|perl|ruby|node)\b`)
	gitForcePushPattern  = regexp.MustCompile(`(?i)\bgit\s+(?:-\S+\s+)*push\b.*(?:\s--force\b|\s--force-with-lease\b|\s-f\b)`)
	gitHardResetPattern  = regexp.MustCompile(`(?i)\bgit\s+(?:-\S+\s+)*(?:reset\s+--hard|clean\s+-[a-z]*f|checkout\s+--\s+\.)`)
	rmRecursivePattern   = regexp.MustCompile(`(?i)\brm\s+(?:-[a-zA-Z]*[rR][a-zA-Z]*|--recursive)\b`)
	findDeletePattern    = regexp.MustCompile(`(?i)\bfind\b.*(?:-delete\b|-exec(?:dir)?\b|-ok(?:dir)?\b)`)
	privEscPattern       = regexp.MustCompile(`(?i)(?:^|[;&|]\s*)(?:sudo|su|doas)\b`)
	diskDestructPattern  = regexp.MustCompile(`(?i)\b(?:mkfs(?:\.\w+)?|dd\s+.*\bof=|diskutil\s+erase|shutdown|reboot|halt)\b`)
	shellStartupPattern  = regexp.MustCompile(`(?i)(?:^|[/\\\s"'])(\.(?:zshrc|zprofile|zshenv|bashrc|bash_profile|profile)|/etc/|/System/|/Library/)`)
	writeRedirectPattern = regexp.MustCompile(`(?:>|>>|\btee\b|\brm\b|\bmv\b|\bcp\b|\bsed\s+-i|\bchmod\b|\bchown\b|\btouch\b|\bmkdir\b)`)
)

// AssessCommand 评估一条 shell 命令在「帮我批准」和「完全访问」下的风险（对齐旧版 packages/builtin/approval/risk.ts 思路：
// 默认放行正常开发命令，专门拦住不可逆删除、强推、远程脚本直接进 shell、提权以及写入密钥/系统/数据目录）。
func AssessCommand(command string, scope workspace.Scope) CommandRisk {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return CommandRisk{}
	}

	// 1. 写入 Plume 自身数据目录：任何档位都必须人工确认，且禁止「以后不再问」。
	if scope.DataDir != "" && writeRedirectPattern.MatchString(cmd) {
		normData := filepath.ToSlash(workspace.Canonical(scope.DataDir))
		baseData := filepath.Base(normData)
		slashCmd := filepath.ToSlash(cmd)
		if strings.Contains(slashCmd, normData) || strings.Contains(slashCmd, "~/"+baseData) || strings.Contains(slashCmd, "$HOME/"+baseData) {
			return CommandRisk{
				Risky:        true,
				Reason:       locales.RiskModifyDataDir(),
				MustAskHuman: true,
				AllowAlways:  false,
			}
		}
	}

	// 2. 碰本机密钥文件。
	if workspace.IsSecretPath(cmd) {
		return CommandRisk{
			Risky:        true,
			Reason:       locales.RiskTouchSecret(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}

	// 3. 明确危险命令规则。
	switch {
	case privEscPattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskPrivEsc(), AllowAlways: false}
	case diskDestructPattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskDiskDestruct(), AllowAlways: false}
	case pipeToShellPattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskPipeToShell(), AllowAlways: false}
	case gitForcePushPattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskGitForcePush(), AllowAlways: false}
	case gitHardResetPattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskGitHardReset(), AllowAlways: true}
	case rmRecursivePattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: true}
	case findDeletePattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskFindDelete(), AllowAlways: true}
	case writeRedirectPattern.MatchString(cmd) && shellStartupPattern.MatchString(cmd):
		return CommandRisk{Risky: true, Reason: locales.RiskShellStartup(), AllowAlways: false}
	}
	return CommandRisk{}
}

// readOnlyPrograms 仅列出纯读取、不能执行任意外部子命令的程序（严禁包含 env 等命令包装器）。
var readOnlyPrograms = map[string]bool{
	"ls": true, "ll": true, "pwd": true, "cat": true, "head": true, "tail": true,
	"wc": true, "which": true, "whoami": true, "uname": true, "date": true,
	"echo": true, "printf": true, "rg": true, "grep": true, "egrep": true, "fgrep": true,
	"fd": true, "tree": true, "stat": true, "file": true, "du": true, "df": true,
	"printenv": true, "id": true, "ps": true, "diff": true,
}

var readOnlyGitSubs = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "branch": true,
	"rev-parse": true, "ls-files": true, "blame": true, "describe": true,
}

var readOnlyGoSubs = map[string]bool{
	"version": true, "env": true, "list": true, "doc": true, "vet": true,
}

// IsCompoundCommand 判断命令是否包含管道、重定向、后台符或子 Shell 等复合语法。
// 复合命令禁止绑定「按首词以后不再问」，防止借白名单首词拼接任意命令绕过审批。
func IsCompoundCommand(command string) bool {
	return strings.ContainsAny(command, "><;&|`\n") || strings.Contains(command, "$(")
}

// IsReadOnlyCommand 粗判一条简单命令是否为纯只读（用于在「请求批准」档减少对只读查看命令的打扰）。
func IsReadOnlyCommand(command string) bool {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return true
	}
	// 包含重定向、子 shell、后台符 & 或链式命令时保守视为非只读。
	if strings.ContainsAny(cmd, "><;&`\n") || strings.Contains(cmd, "$(") {
		return false
	}
	// 管道只允许每段都是只读程序。
	segments := strings.Split(cmd, "|")
	for _, seg := range segments {
		fields := strings.Fields(strings.TrimSpace(seg))
		if len(fields) == 0 {
			return false
		}
		prog := strings.ToLower(filepath.Base(fields[0]))
		if readOnlyPrograms[prog] {
			continue
		}
		if prog == "find" {
			if findDeletePattern.MatchString(seg) {
				return false
			}
			continue
		}
		if prog == "git" && len(fields) >= 2 && readOnlyGitSubs[strings.ToLower(fields[1])] {
			// 排除 git branch -d/-D/-m
			if strings.ToLower(fields[1]) == "branch" {
				for _, f := range fields[2:] {
					if f == "-d" || f == "-D" || f == "-m" || f == "-M" || f == "--delete" {
						return false
					}
				}
			}
			continue
		}
		if prog == "go" && len(fields) >= 2 && readOnlyGoSubs[strings.ToLower(fields[1])] {
			// 排除 go vet -vettool=<任意外部程序>
			if strings.ToLower(fields[1]) == "vet" {
				for _, f := range fields[2:] {
					if strings.HasPrefix(f, "-vettool") || strings.HasPrefix(f, "--vettool") {
						return false
					}
				}
			}
			continue
		}
		return false
	}
	return true
}
