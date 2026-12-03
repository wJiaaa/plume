package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

// CommandRisk 描述对一条 shell 命令的风险判定。
type CommandRisk struct {
	Risky        bool
	Reason       string
	MustAskHuman bool // 命中保护目录或密钥时，连完全访问模式也必须人工确认
	AllowAlways  bool
}

var (
	pipeToShellPattern   = regexp.MustCompile(`(?i)\b(curl|wget)\b.*\|\s*(?:sudo\s+)?(?:sh|bash|zsh|dash|fish|python[0-9.]*|perl|ruby|node)\b`)
	gitForcePushPattern  = regexp.MustCompile(`(?i)\bgit\b.*\bpush\b.*(?:\s--force\b|\s--force-with-lease\b|\s-f\b|\s\+[^\s]+|\s[^\s:]+:\+[^\s]+)`)
	gitHardResetPattern  = regexp.MustCompile(`(?i)\bgit\b.*\b(?:reset\s+--hard|clean\s+-[a-z]*f|checkout\s+--\s+\.)`)
	rmRecursivePattern   = regexp.MustCompile(`(?i)\brm\b(?:\s+[^\s;&|]+)*\s+(?:-[a-zA-Z]*[rR][a-zA-Z]*|--recursive)\b`)
	findDeletePattern    = regexp.MustCompile(`(?i)\bfind\b.*(?:-delete\b|-exec(?:dir)?\b|-ok(?:dir)?\b|-fprint(?:0|f)?\b|-fls\b)`)
	privEscPattern       = regexp.MustCompile(`(?im)(?:^|[;&|(\s])(?:/[^\s]*/)?(?:sudo|su|doas)\b`)
	diskDestructPattern  = regexp.MustCompile(`(?i)\b(?:mkfs(?:\.\w+)?|dd\s+.*\bof=|diskutil\s+erase|shutdown|reboot|halt)\b`)
	shellStartupPattern  = regexp.MustCompile(`(?i)(?:^|[/\\\s"'])(\.(?:zshrc|zprofile|zshenv|bashrc|bash_profile|profile)|/etc/|/System/|/Library/)`)
	writeRedirectPattern = regexp.MustCompile(`(?:>|>>|\btee\b|\brm\b|\bmv\b|\bcp\b|\bsed\s+-i|\bchmod\b|\bchown\b|\btouch\b|\bmkdir\b)`)
)

// AssessCommand 评估一条 shell 命令在默认受限模式下的风险（任何档位对密钥和 Plume 数据目录均强拦截）。
func AssessCommand(command string, scope workspace.Scope) CommandRisk {
	return AssessCommandFor(command, scope, PermissionAuto)
}

// AssessCommandFor 按权限档位评估 shell 命令风险：
// - 任意档位下触碰密钥文件或写 Plume 数据目录一律强制人工确认且不可「以后不再问」；
// - 完全访问下仅拦截写 Plume 数据目录（只读非密钥文件如 projects.json 不误拦），受限档位下读写数据目录均拦截。
func AssessCommandFor(command string, scope workspace.Scope, perm PermissionMode) CommandRisk {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return CommandRisk{}
	}

	// 1. 逐词检查密钥文件与 Plume 数据目录。
	homeDir, _ := os.UserHomeDir()
	for _, tok := range extractCommandPathTokens(cmd) {
		expanded := expandShellHomePrefix(tok, homeDir)
		abs := workspace.ExpandAndAbs(scope.CWD, expanded)
		if workspace.IsSecretPath(expanded) || workspace.IsSecretPath(abs) || workspace.IsDataDirSecretPath(scope.DataDir, abs) {
			return CommandRisk{
				Risky:        true,
				Reason:       locales.RiskTouchSecret(),
				MustAskHuman: true,
				AllowAlways:  false,
			}
		}
	}
	if CommandWritesDataDir(cmd, scope) {
		return CommandRisk{
			Risky:        true,
			Reason:       locales.RiskModifyDataDir(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}
	if commandTouchesDataDir(cmd, scope, homeDir) {
		// 受限档位读写数据目录一律拦截；完全访问下对命中 DataDir 的命令走 fail-closed 白名单，
		// 仅明确只读命令或安全的单段 cp <dataDir>/non-secret <non-dataDir> 放行。
		if perm != PermissionFull || (!IsReadOnlyCommand(cmd) && !isSafeDataDirCopyOut(cmd, scope)) {
			return CommandRisk{
				Risky:        true,
				Reason:       locales.RiskModifyDataDir(),
				MustAskHuman: true,
				AllowAlways:  false,
			}
		}
	}

	// 2. 明确危险命令规则。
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
			if !isReadOnlyProgramArgsSafe(prog, fields[1:]) {
				return false
			}
			continue
		}
		if prog == "find" {
			if findDeletePattern.MatchString(seg) {
				return false
			}
			continue
		}
		if prog == "git" && len(fields) >= 2 && readOnlyGitSubs[strings.ToLower(fields[1])] {
			if !isReadOnlyGitArgsSafe(strings.ToLower(fields[1]), fields[2:]) {
				return false
			}
			continue
		}
		if prog == "go" && len(fields) >= 2 && readOnlyGoSubs[strings.ToLower(fields[1])] {
			if !isReadOnlyGoArgsSafe(strings.ToLower(fields[1]), fields[2:]) {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func isReadOnlyProgramArgsSafe(prog string, args []string) bool {
	for _, f := range args {
		switch prog {
		case "fd":
			if f == "-x" || f == "-X" || f == "--exec" || f == "--exec-batch" ||
				strings.HasPrefix(f, "--exec=") || strings.HasPrefix(f, "--exec-batch=") {
				return false
			}
		case "rg":
			if f == "--pre" || f == "--pre-glob" ||
				strings.HasPrefix(f, "--pre=") || strings.HasPrefix(f, "--pre-glob=") {
				return false
			}
		}
	}
	return true
}

func isReadOnlyGitArgsSafe(sub string, args []string) bool {
	for _, f := range args {
		if f == "-c" || f == "--config-env" || strings.HasPrefix(f, "--config-env=") ||
			f == "--output" || strings.HasPrefix(f, "--output=") {
			return false
		}
	}
	if sub == "branch" {
		// 仅允许纯查询参数，拒绝新建/强移/删除/重命名/改上游分支。
		for _, f := range args {
			switch {
			case f == "-a" || f == "--all" || f == "-r" || f == "--remotes" ||
				f == "-v" || f == "-vv" || f == "--verbose" ||
				f == "-l" || f == "--list" || f == "--show-current" ||
				f == "--contains" || f == "--no-contains" ||
				f == "--merged" || f == "--no-merged" ||
				strings.HasPrefix(f, "--sort=") || strings.HasPrefix(f, "--format="):
			default:
				return false
			}
		}
	}
	return true
}

func isReadOnlyGoArgsSafe(sub string, args []string) bool {
	for _, f := range args {
		switch sub {
		case "vet", "list":
			if strings.HasPrefix(f, "-vettool") || strings.HasPrefix(f, "--vettool") ||
				strings.HasPrefix(f, "-toolexec") || strings.HasPrefix(f, "--toolexec") {
				return false
			}
		case "env":
			if f == "-w" || f == "-u" || strings.HasPrefix(f, "-w=") || strings.HasPrefix(f, "-u=") {
				return false
			}
		}
	}
	return true
}

func extractCommandPathTokens(cmd string) []string {
	var out []string
	addTok := func(tok string) {
		clean := strings.Trim(strings.TrimSpace(tok), `"'`+"`")
		if clean == "" {
			return
		}
		out = append(out, clean)
		// 兼容 --file=/path 或 KEY=/path 形式的键值参数。
		if idx := strings.IndexByte(clean, '='); idx > 0 && idx+1 < len(clean) {
			val := strings.Trim(clean[idx+1:], `"'`)
			if val != "" {
				out = append(out, val)
			}
		}
	}
	// 先按引号感知的词法切分，完整保留带空格的引用路径（如 "/Users/my user/.plume-mygo/x"）。
	for _, piece := range splitShellPieces(cmd) {
		for _, w := range splitShellWords(piece) {
			addTok(w.text)
		}
	}
	// 再补充经典标点分隔切词以兼容括号/未切开粘连路径。
	raw := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' ||
			r == '|' || r == ';' || r == '&' || r == '<' || r == '>' || r == '(' || r == ')'
	})
	for _, tok := range raw {
		addTok(tok)
	}
	return out
}

func expandShellHomePrefix(tok, homeDir string) string {
	if homeDir == "" {
		return tok
	}
	joinRaw := func(base, rest string) string {
		// 保留原始 ".." 段交由 workspace.ExpandAndAbs 先解软链，避免 filepath.Join 提前词法消去。
		trimmed := strings.TrimRight(base, `/\`)
		cleanRest := strings.TrimLeft(rest, `/\`)
		if cleanRest == "" {
			return base
		}
		return trimmed + string(filepath.Separator) + cleanRest
	}
	switch {
	case strings.HasPrefix(tok, "$HOME/"):
		return joinRaw(homeDir, tok[len("$HOME/"):])
	case strings.HasPrefix(tok, "${HOME}/"):
		return joinRaw(homeDir, tok[len("${HOME}/"):])
	case tok == "$HOME" || tok == "${HOME}":
		return homeDir
	default:
		return tok
	}
}

func matchesDataDirAlias(tok, dataDir string) bool {
	normData := strings.ToLower(filepath.ToSlash(workspace.Canonical(dataDir)))
	normTok := strings.ToLower(filepath.ToSlash(tok))
	return normData != "" && strings.Contains(normTok, normData)
}
