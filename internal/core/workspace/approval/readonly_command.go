// readonly_command.go 实现单一权威只读命令判定、复合命令检测与「以后不再问」命令合格性校验。
package approval

import "strings"

var (
	// readOnlyPrograms 严格不含 env/xargs 等任意命令转发器。
	readOnlyPrograms = map[string]bool{
		"ls": true, "ll": true, "pwd": true, "cat": true, "head": true, "tail": true,
		"wc": true, "which": true, "type": true, "whoami": true, "uname": true, "date": true,
		"echo": true, "printf": true, "rg": true, "grep": true, "egrep": true, "fgrep": true,
		"ag": true, "fd": true, "tree": true, "stat": true, "file": true, "du": true, "df": true,
		"printenv": true, "id": true, "ps": true, "diff": true, "cmp": true, "jq": true, "yq": true,
		"cut": true, "tr": true, "uniq": true, "nl": true, "column": true,
		"md5": true, "md5sum": true, "shasum": true, "sha256sum": true,
		"realpath": true, "dirname": true, "basename": true,
		"get-childitem": true, "get-content": true, "get-location": true, "select-string": true,
		"get-item": true, "test-path": true, "measure-object": true, "write-output": true,
	}
	readOnlyGitSubs = map[string]bool{
		"status": true, "log": true, "diff": true, "show": true, "branch": true,
		"remote": true, "config": true,
		"rev-parse": true, "ls-files": true, "ls-tree": true, "blame": true,
		"describe": true, "shortlog": true, "cat-file": true, "merge-base": true, "rev-list": true,
	}
	readOnlyGoSubs = map[string]bool{
		"version": true, "env": true, "list": true, "doc": true,
	}
	// goListUnsafeFlags 会让 go list 换掉工具链程序、编译包（含仓库里的 C 代码）或联网查版本。
	goListUnsafeFlags = map[string]bool{
		"vettool": true, "toolexec": true, "export": true, "compiled": true,
		"u": true, "versions": true, "retracted": true,
	}
	// safeStrictEnvVars 为高能力只读工具（git/go/rg/fd/sed/find/jq/yq/diff）唯一允许的前导本地化/着色环境变量。
	safeStrictEnvVars = map[string]bool{
		"LC_ALL": true, "LC_CTYPE": true, "LC_COLLATE": true, "LC_MESSAGES": true,
		"LANG": true, "TZ": true, "NO_COLOR": true, "TERM": true, "COLORTERM": true,
		"CLICOLOR": true, "CLICOLOR_FORCE": true, "FORCE_COLOR": true, "COLUMNS": true, "LINES": true,
	}
	strictEnvPrograms = map[string]bool{
		"git": true, "go": true, "rg": true, "fd": true, "sed": true, "find": true,
		"jq": true, "yq": true, "diff": true, "cmp": true, "sort": true,
	}
	// dangerousReadOnlyEnvVars 与前缀拦截动态链接、libc/malloc、Shell/解释器、工具链、终端配置与代理等高危注入变量。
	dangerousReadOnlyEnvVars = map[string]bool{
		"PATH": true, "FPATH": true, "CDPATH": true, "IFS": true, "ENV": true, "BASH_ENV": true,
		"GLOBIGNORE": true, "PROMPT_COMMAND": true, "PS4": true, "SHELL": true, "SHELLOPTS": true,
		"BASHOPTS": true, "ZDOTDIR": true, "HOME": true, "TMPDIR": true, "TEMP": true, "TMP": true,
		"PAGER": true, "MANPAGER": true, "EDITOR": true, "VISUAL": true, "BROWSER": true,
		"LESSOPEN": true, "LESSCLOSE": true, "LESSFILTER": true, "RIPGREP_CONFIG_PATH": true,
		"CC": true, "CXX": true, "GCCGO": true, "HOSTCC": true, "AR": true, "LD": true,
		"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true,
		"SSLKEYLOGFILE": true, "NODE_OPTIONS": true, "JAVA_TOOL_OPTIONS": true,
		"GCONV_PATH": true, "LOCPATH": true, "HOSTALIASES": true, "RESOLV_HOST_CONF": true,
		"RES_OPTIONS": true, "INPUTRC": true, "EXINIT": true, "VIMINIT": true,
		"GETCONF_DIR": true, "NLSPATH": true, "TZDIR": true, "LOCALDOMAIN": true,
	}
	dangerousReadOnlyEnvPrefixes = []string{
		"LD_", "DYLD_", "GIT_", "GO", "CGO_", "PKG_CONFIG", "MALLOC", "GLIBC_",
		"PYTHON", "PERL", "RUBY", "NODE_", "NPM_", "PNPM_", "YARN_", "JAVA_", "JDK_", "JVM_",
		"CARGO_", "RUST", "SSH_", "CURL_", "SSL_", "OPENSSL_", "AWS_", "BASH_", "ZSH_",
		"XDG_", "JQ_", "YQ_", "TERMINFO", "MAIL", "GSETTINGS_",
	}
	allowAlwaysBlockedWords = map[string]bool{
		"env": true, "command": true, "time": true, "nohup": true,
		"exec": true, "xargs": true, "nice": true, "timeout": true,
		"stdbuf": true, "builtin": true, "sh": true, "bash": true,
		"zsh": true, "dash": true, "fish": true, "powershell": true, "pwsh": true, "cmd": true,
		"eval": true, "sudo": true, "doas": true, "su": true,
	}
)

func isDangerousReadOnlyEnvVar(name string) bool {
	up := strings.ToUpper(strings.TrimSpace(name))
	if up == "" || dangerousReadOnlyEnvVars[up] {
		return true
	}
	for _, pfx := range dangerousReadOnlyEnvPrefixes {
		if strings.HasPrefix(up, pfx) {
			return true
		}
	}
	return false
}

// IsCompoundCommand 判断命令是否包含管道、重定向、后台符、链式符或子 Shell 等复合语法。
func IsCompoundCommand(command string) bool {
	return strings.ContainsAny(command, "><;&|`\n") || strings.Contains(command, "$(")
}

// CanAllowAlwaysCommand 判断命令是否允许记录「以后不再问」（拒绝变量赋值、包装器与复合命令）。
func CanAllowAlwaysCommand(cmd string) bool {
	if IsCompoundCommand(cmd) {
		return false
	}
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return false
	}
	if strings.Contains(fields[0], "=") {
		return false
	}
	word := normalizeProgName(fields[0])
	return word != "" && !allowAlwaysBlockedWords[word]
}

// IsReadOnlyCommand 是全仓单一权威只读命令判定（支持管道、引号、2>/dev/null、前导变量赋值、cd && 与严格参数白名单）。
func IsReadOnlyCommand(command string) bool {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return true
	}
	if hasDynamicShellSyntax(cmd) || expandsSecretEnv(cmd) {
		return false
	}
	// /proc/<pid>/environ 是进程的全部环境变量；分段 cd 或通配写法难以逐一还原，所以同时提到两者就不免审批。
	if strings.Contains(cmd, "/proc") && strings.Contains(cmd, "env") {
		return false
	}
	return stagesAreReadOnly(cmd, DialectPOSIX)
}

// nonPOSIXShellChars 在 PowerShell 或 cmd 里会取值、调用程序或转义；弯引号在 PowerShell 里等同直引号，能提前结束字符串。
const nonPOSIXShellChars = "(){}@$%^`\r\n\u2018\u2019\u201a\u201b\u201c\u201d\u201e"

// IsReadOnlyForNonPOSIXShell 判断命令交给 PowerShell 或 cmd 执行时是否仍然只读，供 IsReadOnlyCommand 通过之后复核：
// 那边按 Bash 规则拆命令，而 echo (./x.ps1) 在 PowerShell 里会真的执行 x.ps1。看不准的一律返回 false。
func IsReadOnlyForNonPOSIXShell(command string) bool {
	cmd := strings.TrimSpace(command)
	return !strings.ContainsAny(cmd, nonPOSIXShellChars) && !strings.Contains(strings.ReplaceAll(cmd, "&&", ""), "&") &&
		stagesAreReadOnly(cmd, DialectPowerShell)
}

func stagesAreReadOnly(cmd string, dialect Dialect) bool {
	pieces := SplitPieces(cmd, dialect)
	if len(pieces) == 0 {
		return false
	}
	hasRealRead := false
	for _, piece := range pieces {
		for _, stage := range SplitPipeline(piece, dialect) {
			reads, ok := evaluateReadOnlyStage(SplitWords(stage, dialect))
			if !ok {
				return false
			}
			hasRealRead = hasRealRead || reads
		}
	}
	return hasRealRead
}

// hasDynamicShellSyntax 识别无法静态看清最终执行内容的写法：命令替换、多行、编码引号与后台符。
func hasDynamicShellSyntax(cmd string) bool {
	return strings.ContainsAny(cmd, "`\n") || strings.Contains(cmd, "$(") || strings.Contains(cmd, "<(") ||
		hasEncodedANSICQuote(cmd) || hasUnquotedBackgroundAmp(cmd)
}

// evaluateReadOnlyStage 判断管道中的一段是否只读；reads 表示它真的读取了内容，而不只是赋值或切换目录。
func evaluateReadOnlyStage(words []ShellWord) (reads, ok bool) {
	if len(words) == 0 {
		return false, false
	}
	kept, ok := dropHarmlessRedirects(words)
	if !ok {
		return false, false
	}
	clean := make([]string, 0, len(kept))
	for _, w := range kept {
		clean = append(clean, cleanWord(w.Text))
	}
	idx := 0
	var envNames []string
	for idx < len(clean) && envAssignRe.MatchString(clean[idx]) {
		eq := strings.IndexByte(clean[idx], '=')
		if eq <= 0 || isDangerousReadOnlyEnvVar(clean[idx][:eq]) {
			return false, false
		}
		envNames = append(envNames, clean[idx][:eq])
		idx++
	}
	clean = clean[idx:]
	if len(clean) == 0 {
		return false, true
	}
	if !isTrustedProgramRef(clean[0]) {
		return false, false
	}
	prog, args := normalizeProgName(clean[0]), clean[1:]
	if strictEnvPrograms[prog] {
		for _, en := range envNames {
			if !safeStrictEnvVars[strings.ToUpper(en)] {
				return false, false
			}
		}
	}
	// 含通配符且可能匹配密钥/凭据文件时拒绝静默只读放行。
	for _, tok := range args {
		if matchesSecretGlob(tok) {
			return false, false
		}
	}
	if prog == "cd" || prog == "pushd" || prog == "popd" {
		return false, true
	}
	if !isReadOnlyStageSafe(prog, args) || readsEnvironmentSecrets(prog, args) {
		return false, false
	}
	return true, true
}

// dropHarmlessRedirects 去掉丢弃输出的重定向和输入重定向，返回其余词元；出现真正的写重定向时 ok 为 false。
func dropHarmlessRedirects(words []ShellWord) (kept []ShellWord, ok bool) {
	for i := 0; i < len(words); i++ {
		w := words[i]
		if !w.Quoted && strings.Contains(w.Text, ">") {
			if !isHarmlessStderrRedirect(words, &i) {
				return nil, false
			}
			continue
		}
		if !w.Quoted && strings.HasPrefix(w.Text, "<") {
			continue
		}
		kept = append(kept, w)
	}
	return kept, true
}

// readOnlyStageCommand 取出一段只读命令真正运行的程序和参数。
// 重定向可以写在程序名前面（2>/dev/null git diff），不先去掉就认不出程序，后面的防护会整个漏掉。
func readOnlyStageCommand(stage string, dialect Dialect) (prog string, args []string, ok bool) {
	kept, ok := dropHarmlessRedirects(SplitWords(stage, dialect))
	prog, args = extractStageCommand(kept)
	return prog, args, ok
}

func isReadOnlyStageSafe(prog string, args []string) bool {
	if readOnlyPrograms[prog] {
		return isReadOnlyProgramArgsSafe(prog, args)
	}
	switch prog {
	case "find":
		for _, a := range args {
			switch strings.ToLower(a) {
			case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
				return false
			}
		}
		return true
	case "sed":
		return isReadOnlySedArgs(args)
	case "sort":
		return isReadOnlySortArgs(args)
	case "git":
		return isReadOnlyGitCommand(args)
	case "go":
		return isReadOnlyGoCommand(args)
	default:
		return isReadOnlyVersionQuery(prog, args)
	}
}

func isReadOnlyProgramArgsSafe(prog string, args []string) bool {
	switch prog {
	case "fd":
		return isReadOnlyFdArgs(args)
	case "rg":
		return isReadOnlyRgArgs(args)
	case "yq":
		return isReadOnlyYqArgs(args)
	case "uniq":
		return isReadOnlyUniqArgs(args)
	case "tree":
		return isReadOnlyTreeArgs(args)
	default:
		return true
	}
}

func isReadOnlyGoCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	sub := strings.ToLower(args[0])
	if !readOnlyGoSubs[sub] {
		return false
	}
	if sub == "list" {
		return isReadOnlyGoListArgs(args[1:])
	}
	for _, f := range args[1:] {
		if sub == "env" && (f == "-w" || f == "--w" || f == "-u" || f == "--u" ||
			strings.HasPrefix(f, "-w=") || strings.HasPrefix(f, "--w=") ||
			strings.HasPrefix(f, "-u=") || strings.HasPrefix(f, "--u=")) {
			return false
		}
	}
	return true
}

func isReadOnlyGoListArgs(args []string) bool {
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			// 带版本号的模块查询要联网，禁网后必然失败，交给审批更合适。
			if strings.Contains(arg, "@") {
				return false
			}
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !hasValue && name == "mod" && i+1 < len(args) {
			value = args[i+1]
		}
		if goListUnsafeFlags[name] || (name == "mod" && value == "mod") || (name == "buildvcs" && value != "false") {
			return false
		}
	}
	return true
}

// ReadOnlyCommandEnv 返回免审批执行只读命令时要叠加的环境变量，目前只有 go list 需要。
//
// GOPROXY 和 GOVCS 挡住下载依赖、工具链和私有仓库；GOFLAGS 覆盖用户自己设的 -mod=mod，不设 -mod 时 Go 默认就不改 go.mod，
// 写死 -mod=readonly 反而会让带 vendor 目录的项目列不出包；-buildvcs=false 不让它调用 git，否则会执行仓库配置的程序。
// 不设 GOTOOLCHAIN=local：下载已经挡住，再设只会让用缓存里新版 Go 的项目直接报错。
// goindex=0 不让它把包索引写进编译缓存：只读沙箱里写不了，改过源码后再列包就会直接报错。
func ReadOnlyCommandEnv(command string, dialect Dialect) map[string]string {
	for _, piece := range SplitPieces(command, dialect) {
		for _, stage := range SplitPipeline(piece, dialect) {
			prog, args, _ := readOnlyStageCommand(stage, dialect)
			if prog == "go" && len(args) > 0 && strings.EqualFold(args[0], "list") {
				return map[string]string{"GOPROXY": "off", "GOVCS": "*:off", "GOFLAGS": "-buildvcs=false", "GODEBUG": "goindex=0"}
			}
		}
	}
	return nil
}

func hasEncodedANSICQuote(cmd string) bool {
	for i := 0; i+1 < len(cmd); i++ {
		if cmd[i] == '$' && cmd[i+1] == '\'' {
			end := skipANSICQuote(cmd, i)
			if end < i+2 || end >= len(cmd) || cmd[end] != '\'' {
				return true
			}
			body := cmd[i+2 : end]
			for j := 0; j+1 < len(body); j++ {
				if body[j] == '\\' {
					n := body[j+1]
					if n == 'x' || n == 'u' || n == 'U' || n == 'c' || (n >= '0' && n <= '7') {
						return true
					}
					j++
				}
			}
			i = end
		}
	}
	return false
}

func hasUnquotedBackgroundAmp(cmd string) bool {
	var quote byte
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '$' && i+1 < len(cmd) && cmd[i+1] == '\'' {
			i = skipANSICQuote(cmd, i)
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == '&' {
			if i+1 < len(cmd) && (cmd[i+1] == '&' || cmd[i+1] == '>') {
				i++
				continue
			}
			if i > 0 && cmd[i-1] == '>' {
				continue
			}
			return true
		}
	}
	return false
}

func isHarmlessStderrRedirect(words []ShellWord, idx *int) bool {
	tok := words[*idx].Text
	if tok == "2>&1" || tok == "1>&2" || tok == "2>/dev/null" || tok == ">/dev/null" {
		return true
	}
	if (tok == "2>" || tok == "1>" || tok == ">") && *idx+1 < len(words) && cleanWord(words[*idx+1].Text) == "/dev/null" {
		*idx++
		return true
	}
	if (tok == "2>&" || tok == "1>&") && *idx+1 < len(words) && isFDTarget(cleanWord(words[*idx+1].Text)) {
		*idx++
		return true
	}
	return false
}
