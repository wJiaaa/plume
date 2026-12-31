// command_writes.go 解析命令行写目标、DataDir 改写检测与安全 cp 只读备份白名单。
package approval

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/core/workspace"
)

var (
	writesEveryArgPrograms = map[string]bool{
		"rm": true, "rmdir": true, "unlink": true, "touch": true, "mkdir": true,
		"chmod": true, "chown": true, "chflags": true, "xattr": true, "truncate": true,
		"tee": true, "mv": true,
		"set-content": true, "add-content": true, "out-file": true, "new-item": true,
		"remove-item": true, "rename-item": true, "move-item": true, "clear-content": true,
		"del": true, "erase": true, "move": true, "ren": true,
	}
	writesLastArgPrograms = map[string]bool{
		"cp": true, "install": true, "rsync": true, "ln": true,
		"copy-item": true, "copy": true, "xcopy": true, "robocopy": true,
	}
	editsInPlacePrograms = map[string]bool{
		"sed": true, "gsed": true, "perl": true,
	}
	writePrefixWrappers = map[string]bool{
		"sudo": true, "env": true, "nohup": true, "time": true,
		"nice": true, "command": true, "exec": true, "doas": true,
	}
	redirectPrefixRe = regexp.MustCompile(`^\d*(?:>>|>\||>&|>|&>>|&>)`)
	inlineRedirectRe = regexp.MustCompile(`(?:\d*(?:>>|>\||>&|>)|&>>|&>)([^>&\s]+)`)
	inPlaceFlagRe    = regexp.MustCompile(`^-[a-zA-Z]*i`)
	writeWrapperVal  = map[string]bool{"-n": true, "-u": true, "-c": true, "-s": true}
)

// ExpandShellHomePrefix 展开 $HOME、${HOME}、$env:USERPROFILE 与 %USERPROFILE% 前缀，保留原始 ".." 段供 workspace.ExpandAndAbs 先解软链。
func ExpandShellHomePrefix(tok, homeDir string) string {
	if homeDir == "" {
		return tok
	}
	joinRaw := func(base, rest string) string {
		trimmed := strings.TrimRight(base, `/\`)
		cleanRest := strings.TrimLeft(rest, `/\`)
		if cleanRest == "" {
			return base
		}
		if filepath.Separator == '/' {
			cleanRest = strings.ReplaceAll(cleanRest, `\`, "/")
		}
		return trimmed + string(filepath.Separator) + cleanRest
	}
	switch {
	case strings.HasPrefix(tok, "$HOME/"), strings.HasPrefix(tok, `$HOME\`):
		return joinRaw(homeDir, tok[len("$HOME/"):])
	case strings.HasPrefix(tok, "${HOME}/"), strings.HasPrefix(tok, `${HOME}\`):
		return joinRaw(homeDir, tok[len("${HOME}/"):])
	case tok == "$HOME" || tok == "${HOME}":
		return homeDir
	}
	low := strings.ToLower(tok)
	for _, pfx := range []string{"$env:userprofile", "%userprofile%"} {
		if low == pfx {
			return homeDir
		}
		if strings.HasPrefix(low, pfx+"/") || strings.HasPrefix(low, pfx+`\`) {
			return joinRaw(homeDir, tok[len(pfx)+1:])
		}
	}
	return tok
}

func expandShellHomePrefix(tok, homeDir string) string {
	return ExpandShellHomePrefix(tok, homeDir)
}

var winUserProfileEnvRe = regexp.MustCompile(`(?i)(?:\$env:userprofile|%userprofile%)[/\\]`)

func replaceHomeEnvInToken(tok, homeSlash string) string {
	if !strings.Contains(strings.ToLower(tok), "userprofile") {
		return tok
	}
	return winUserProfileEnvRe.ReplaceAllString(tok, homeSlash+"/")
}

func isPathSegmentBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '"', '\'', '`', ',', ';', ')', ']', '}', '|', '&', '<', '>':
		return true
	}
	return false
}

// tokenTouchesProtectedDataDir 逐段扫描词元中所有命中 Plume 数据目录的路径片段（支持粘连引号/括号如 Path("...") 与 ~/、$HOME/ 展开）：
// 仅当全部命中片段均落在当前会话允许的 ScratchDirs 或默认工作树子目录（排除 worktrees 根目录与元数据文件）且无 .. 越界时才豁免；
// 任意受保护 DataDir 引用均返回 true 强拦。
func tokenTouchesProtectedDataDir(tok, homeDir, dataDir string, scratchDirs []string) bool {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(tok) == "" {
		return false
	}
	expanded := tok
	if homeDir != "" {
		homeSlash := strings.TrimRight(filepath.ToSlash(homeDir), "/")
		expanded = strings.ReplaceAll(expanded, "${HOME}/", homeSlash+"/")
		expanded = strings.ReplaceAll(expanded, "$HOME/", homeSlash+"/")
		expanded = strings.ReplaceAll(expanded, "~/", homeSlash+"/")
		expanded = strings.ReplaceAll(expanded, `~\`, homeSlash+"/")
		expanded = replaceHomeEnvInToken(expanded, homeSlash)
	}
	slashTok := filepath.ToSlash(expanded)
	lowTok := strings.ToLower(slashTok)
	canonNeedle := strings.ToLower(strings.TrimRight(filepath.ToSlash(workspace.Canonical(dataDir)), "/"))
	cleanNeedle := strings.ToLower(strings.TrimRight(filepath.ToSlash(filepath.Clean(dataDir)), "/"))
	if canonNeedle != "" && scanProtectedDataDirNeedle(slashTok, lowTok, canonNeedle, dataDir, scratchDirs) {
		return true
	}
	return cleanNeedle != "" && cleanNeedle != canonNeedle &&
		scanProtectedDataDirNeedle(slashTok, lowTok, cleanNeedle, dataDir, scratchDirs)
}

func scanProtectedDataDirNeedle(slashTok, lowTok, normData, dataDir string, scratchDirs []string) bool {
	for offset := 0; offset < len(lowTok); {
		rel := strings.Index(lowTok[offset:], normData)
		if rel < 0 {
			return false
		}
		idx := offset + rel
		afterData := idx + len(normData)
		if afterData < len(lowTok) && lowTok[afterData] != '/' && !isPathSegmentBoundary(lowTok[afterData]) {
			offset = afterData
			continue
		}
		end := afterData
		for end < len(slashTok) && !isPathSegmentBoundary(slashTok[end]) {
			end++
		}
		seg := filepath.FromSlash(slashTok[idx:end])
		pair := workspace.PathPair{Lexical: seg, Canon: workspace.Canonical(seg)}
		if !workspace.IsScratchPath(scratchDirs, pair.Canon) && workspace.IsDataDirPair(dataDir, pair) {
			return true
		}
		offset = end
	}
	return false
}

// CommandWriteTargets 提取 shell 命令中明确声明的写目标绝对路径（逐段追踪 cd、递归展开包装器，支持 POSIX 与 PowerShell）。
func CommandWriteTargets(command, cwd string) []string {
	pairs, _ := commandWriteTargetsChecked(command, cwd)
	seen := make(map[string]bool, len(pairs))
	out := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if pair.Canon != "" && !seen[pair.Canon] {
			seen[pair.Canon] = true
			out = append(out, pair.Canon)
		}
	}
	return out
}

// commandWriteTargetsChecked 逐段追踪 cd（同时保留未解软链词法目录与规范目录）提取双视写目标；
// 若经历未知目录（如 cd $VAR / cd - / popd）后发生相对路径写入则 fail-closed 标记。
func commandWriteTargetsChecked(command, cwd string) ([]workspace.PathPair, bool) {
	homeDir, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []workspace.PathPair
	unknownDirWrite := false

	for _, dialect := range []Dialect{DialectPOSIX, DialectPowerShell} {
		for _, expandedCmd := range UnwrapCommands(command, dialect) {
			curDir := cwd
			curLexDir := cwd
			unknownDir := false
			for _, piece := range SplitPieces(expandedCmd, dialect) {
				for _, stage := range SplitPipeline(piece, dialect) {
					words := SplitWords(stage, dialect)
					prog, args := extractStageCommand(words)
					if isChangeDirCmd(prog) || prog == "popd" {
						curDir, curLexDir, unknownDir = advanceCommandDirs(prog, args, curDir, curLexDir, homeDir)
						continue
					}
					addTarget := func(raw string) {
						tok := cleanWord(raw)
						if tok == "" || tok == "/dev/null" || strings.EqualFold(tok, "nul") || strings.EqualFold(tok, "$null") || len(tok) > 400 {
							return
						}
						expanded := expandShellHomePrefix(tok, homeDir)
						if idx := strings.IndexAny(expanded, "*?["); idx >= 0 {
							expanded = filepath.Dir(expanded[:idx])
						}
						if unknownDir && !filepath.IsAbs(expanded) && !strings.HasPrefix(expanded, "~") {
							unknownDirWrite = true
							return
						}
						pair, ok := resolveCommandWritePair(curDir, curLexDir, expanded)
						if !ok {
							return
						}
						key := pair.Lexical + "\x00" + pair.Canon
						if !seen[key] {
							seen[key] = true
							out = append(out, pair)
						}
					}
					collectStageWriteTargets(stage, dialect, addTarget)
				}
			}
		}
	}
	return out, unknownDirWrite
}

func advanceCommandDirs(prog string, args []string, curDir, curLexDir, homeDir string) (nextDir, nextLex string, unknown bool) {
	if prog == "popd" {
		return "", "", true
	}
	var known bool
	nextDir, known = advanceTrackedCWD(curDir, args, homeDir)
	if !known {
		return "", "", true
	}
	nextLex, lexKnown := advanceTrackedLexicalCWD(curLexDir, args, homeDir)
	if !lexKnown {
		nextLex = nextDir
	}
	return nextDir, nextLex, false
}

func resolveCommandWritePair(curDir, curLexDir, expanded string) (workspace.PathPair, bool) {
	canonPair, _ := workspace.ExpandPathPair(curDir, expanded)
	lexPair, _ := workspace.ExpandPathPair(curLexDir, expanded)
	pair := workspace.PathPair{Lexical: lexPair.Lexical, Canon: canonPair.Canon}
	if pair.Canon == "" && pair.Lexical == "" {
		return workspace.PathPair{}, false
	}
	return pair, true
}

func advanceTrackedLexicalCWD(curLexDir string, args []string, homeDir string) (string, bool) {
	target := ""
	endOpts := false
	for _, raw := range args {
		t := cleanWord(raw)
		if t == "" {
			continue
		}
		if !endOpts && t == "--" {
			endOpts = true
			continue
		}
		if !endOpts && strings.HasPrefix(t, "-") && t != "-" {
			continue
		}
		target = t
		break
	}
	if target == "" {
		if homeDir == "" {
			return "", false
		}
		return filepath.Clean(homeDir), true
	}
	if target == "-" || strings.ContainsAny(target, "$%") {
		return "", false
	}
	expanded := expandShellHomePrefix(target, homeDir)
	if curLexDir == "" && !filepath.IsAbs(expanded) && !strings.HasPrefix(expanded, "~") {
		return "", false
	}
	pair, _ := workspace.ExpandPathPair(curLexDir, expanded)
	return pair.Lexical, pair.Lexical != ""
}

func collectStageWriteTargets(stage string, dialect Dialect, addTarget func(string)) {
	words := SplitWords(stage, dialect)
	if len(words) == 0 {
		return
	}
	var cmdWords []string
	for i := 0; i < len(words); i++ {
		sw := words[i]
		w := sw.Text
		if !sw.Quoted {
			w = strings.TrimLeft(w, "({")
			if loc := redirectPrefixRe.FindStringIndex(w); loc != nil {
				op := w[:loc[1]]
				rest := w[loc[1]:]
				isFDJoin := strings.HasSuffix(op, ">&")
				if rest != "" {
					if !isFDJoin || !isFDTarget(rest) {
						addTarget(rest)
					}
				} else if i+1 < len(words) {
					i++
					nextTok := words[i].Text
					if !isFDJoin || !isFDTarget(nextTok) {
						addTarget(nextTok)
					}
				}
				continue
			}
			if idx := strings.IndexByte(w, '>'); idx > 0 {
				if m := inlineRedirectRe.FindStringSubmatch(w[idx:]); len(m) == 2 && !strings.HasPrefix(m[1], "&") {
					addTarget(m[1])
					w = w[:idx]
				}
			}
			if strings.HasPrefix(w, "<") {
				continue
			}
		}
		if w != "" {
			cmdWords = append(cmdWords, w)
		}
	}

	start := 0
	for start < len(cmdWords) {
		w := strings.ToLower(cleanWord(cmdWords[start]))
		if envAssignRe.MatchString(cmdWords[start]) {
			start++
			continue
		}
		if writePrefixWrappers[w] {
			start++
			for start < len(cmdWords) {
				opt := cleanWord(cmdWords[start])
				if !strings.HasPrefix(opt, "-") {
					break
				}
				start++
				if writeWrapperVal[opt] && start < len(cmdWords) {
					start++
				}
			}
			continue
		}
		break
	}
	if start >= len(cmdWords) {
		return
	}
	prog := normalizeProgName(cmdWords[start])
	args := cmdWords[start+1:]

	var operands []string
	hasInPlace := false
	parseTargetDir := writesLastArgPrograms[prog] || prog == "mv"
	for i := 0; i < len(args); i++ {
		clean := cleanWord(args[i])
		if clean == "--" {
			for _, rest := range args[i+1:] {
				operands = append(operands, cleanWord(rest))
			}
			break
		}
		if strings.HasPrefix(clean, "-") {
			if inPlaceFlagRe.MatchString(clean) {
				hasInPlace = true
			}
			if parseTargetDir {
				if td, consumedNext := extractTargetDirOption(clean, args, i); td != "" {
					addTarget(td)
					if consumedNext {
						i++
					}
				}
			}
			continue
		}
		operands = append(operands, clean)
	}

	switch {
	case writesEveryArgPrograms[prog]:
		for _, op := range operands {
			addTarget(op)
		}
	case writesLastArgPrograms[prog]:
		if len(operands) > 0 {
			addTarget(operands[len(operands)-1])
		}
	case editsInPlacePrograms[prog] && hasInPlace:
		for _, op := range operands {
			addTarget(op)
		}
	case prog == "dd":
		for _, a := range args {
			clean := cleanWord(a)
			if strings.HasPrefix(strings.ToLower(clean), "of=") {
				addTarget(clean[3:])
			}
		}
	case prog == "curl":
		for i := 0; i < len(args); i++ {
			c := cleanWord(args[i])
			switch {
			case (c == "-o" || c == "--output") && i+1 < len(args):
				addTarget(args[i+1])
				i++
			case strings.HasPrefix(c, "--output="):
				addTarget(c[len("--output="):])
			case strings.HasPrefix(c, "-o") && len(c) > 2:
				addTarget(c[2:])
			}
		}
	case prog == "wget":
		for i := 0; i < len(args); i++ {
			c := cleanWord(args[i])
			switch {
			case (c == "-O" || c == "--output-document") && i+1 < len(args):
				addTarget(args[i+1])
				i++
			case strings.HasPrefix(c, "--output-document="):
				addTarget(c[len("--output-document="):])
			case strings.HasPrefix(c, "-O") && len(c) > 2:
				addTarget(c[2:])
			}
		}
	}
}

// CommandWritesOutsideWorkspace 判断命令行是否明确向工作区、附加目录、临时目录及 ScratchDirs 之外的路径执行写操作。
func CommandWritesOutsideWorkspace(command string, scope workspace.Scope) bool {
	if strings.TrimSpace(scope.CWD) == "" {
		return false
	}
	for _, abs := range CommandWriteTargets(command, scope.CWD) {
		if !isWithinAllowedWriteScope(scope, abs) {
			return true
		}
	}
	return false
}

func isWithinAllowedWriteScope(scope workspace.Scope, abs string) bool {
	if workspace.WithinOrIs(scope.CWD, abs) {
		return true
	}
	if workspace.IsScratchPath(scope.ScratchDirs, abs) {
		return true
	}
	for _, extra := range scope.ExtraRoots {
		if strings.TrimSpace(extra) != "" && workspace.WithinOrIs(extra, abs) {
			return true
		}
	}
	if tmp := strings.TrimSpace(os.TempDir()); tmp != "" && workspace.WithinOrIs(tmp, abs) {
		return true
	}
	// Git Bash / POSIX 脚本常向 /tmp 写临时文件，跨平台允许该系统临时目录。
	if workspace.WithinOrIs("/tmp", abs) {
		return true
	}
	return false
}

// CommandWritesDataDir 判断命令行是否明确向 Plume 数据目录执行写/改/删操作（豁免同脉 ScratchDirs）。
func CommandWritesDataDir(command string, scope workspace.Scope) bool {
	if scope.DataDir == "" {
		return false
	}
	homeDir, _ := os.UserHomeDir()
	pairs, _ := commandWriteTargetsChecked(command, scope.CWD)
	for _, pair := range pairs {
		if workspace.IsScratchPath(scope.ScratchDirs, pair.Canon) {
			continue
		}
		if workspace.IsDataDirPair(scope.DataDir, pair) ||
			tokenTouchesProtectedDataDir(pair.Canon, homeDir, scope.DataDir, scope.ScratchDirs) ||
			tokenTouchesProtectedDataDir(pair.Lexical, homeDir, scope.DataDir, scope.ScratchDirs) {
			return true
		}
	}
	return false
}

// CommandWritesProjectPlumeConfig 判断命令行是否明确写入、删除或重命名任意 .plume/config.json、.plume/skills/* 或 .plume 目录。
// 该检查不豁免 ScratchDirs，防止模型借临时目录或插件数据目录篡改项目上限配置或写穿技能目录。
func CommandWritesProjectPlumeConfig(command string, scope workspace.Scope) bool {
	pairs, _ := commandWriteTargetsChecked(command, scope.CWD)
	for _, pair := range pairs {
		if workspace.IsPlumeProtectedPair(pair) {
			return true
		}
	}
	return commandMutatesPlumeDir(command, scope.CWD)
}

var destructivePlumeDirProgs = map[string]bool{
	"rm": true, "rmdir": true, "unlink": true, "mv": true, "ln": true,
	"remove-item": true, "rename-item": true, "move-item": true,
	"del": true, "erase": true, "move": true, "ren": true,
}

func commandMutatesPlumeDir(command, cwd string) bool {
	homeDir, _ := os.UserHomeDir()
	for _, dialect := range []Dialect{DialectPOSIX, DialectPowerShell} {
		for _, expandedCmd := range UnwrapCommands(command, dialect) {
			if expandedCommandMutatesPlumeDir(expandedCmd, dialect, cwd, homeDir) {
				return true
			}
		}
	}
	return false
}

func expandedCommandMutatesPlumeDir(expandedCmd string, dialect Dialect, cwd, homeDir string) bool {
	curDir, curLexDir := cwd, cwd
	for _, piece := range SplitPieces(expandedCmd, dialect) {
		for _, stage := range SplitPipeline(piece, dialect) {
			prog, args := extractStageCommand(SplitWords(stage, dialect))
			if isChangeDirCmd(prog) || prog == "popd" {
				nextDir, nextLex, unknown := advanceCommandDirs(prog, args, curDir, curLexDir, homeDir)
				if unknown {
					curDir, curLexDir = "", ""
				} else {
					curDir, curLexDir = nextDir, nextLex
				}
				continue
			}
			if destructivePlumeDirProgs[prog] && argsMutatePlumeDir(args, curDir, curLexDir, homeDir) {
				return true
			}
		}
	}
	return false
}

func argsMutatePlumeDir(args []string, curDir, curLexDir, homeDir string) bool {
	for _, raw := range args {
		tok := cleanWord(raw)
		if tok == "" || strings.HasPrefix(tok, "-") {
			continue
		}
		expanded := expandShellHomePrefix(tok, homeDir)
		pair, ok := resolveCommandWritePair(curDir, curLexDir, expanded)
		if !ok {
			continue
		}
		if (pair.Canon != "" && strings.EqualFold(filepath.Base(pair.Canon), ".plume")) ||
			(pair.Lexical != "" && strings.EqualFold(filepath.Base(pair.Lexical), ".plume")) {
			return true
		}
	}
	return false
}

// tokenTouchesProjectPlumeConfig 扫描词元中是否引用了任意 .plume/config.json 或 .plume/skills/* 路径
// （含引号/括号粘连写法），先于 ScratchDirs 拦截。
func tokenTouchesProjectPlumeConfig(tok, homeDir, baseDir string) bool {
	if strings.TrimSpace(tok) == "" {
		return false
	}
	expanded := tok
	if homeDir != "" {
		homeSlash := strings.TrimRight(filepath.ToSlash(homeDir), "/")
		expanded = strings.ReplaceAll(expanded, "${HOME}/", homeSlash+"/")
		expanded = strings.ReplaceAll(expanded, "$HOME/", homeSlash+"/")
		expanded = strings.ReplaceAll(expanded, "~/", homeSlash+"/")
		expanded = strings.ReplaceAll(expanded, `~\`, homeSlash+"/")
		expanded = replaceHomeEnvInToken(expanded, homeSlash)
	}
	slashTok := filepath.ToSlash(expanded)
	lowTok := strings.ToLower(slashTok)
	if matchPlumeProtectedNeedle(lowTok, ".plume/config.json", false) ||
		matchPlumeProtectedNeedle(lowTok, ".plume/skills", true) {
		return true
	}
	abs := workspace.ExpandAndAbs(baseDir, expandShellHomePrefix(tok, homeDir))
	return workspace.IsPlumeProtectedConfigOrSkillsPath(abs)
}

func matchPlumeProtectedNeedle(lowTok, needle string, allowChildSlash bool) bool {
	for offset := 0; offset < len(lowTok); {
		rel := strings.Index(lowTok[offset:], needle)
		if rel < 0 {
			return false
		}
		idx := offset + rel
		after := idx + len(needle)
		validBefore := idx == 0 || lowTok[idx-1] == '/' || isPathSegmentBoundary(lowTok[idx-1])
		validAfter := after == len(lowTok) || isPathSegmentBoundary(lowTok[after]) ||
			(allowChildSlash && lowTok[after] == '/')
		if validBefore && validAfter {
			return true
		}
		offset = after
	}
	return false
}

func extractTargetDirOption(opt string, args []string, idx int) (string, bool) {
	lower := strings.ToLower(opt)
	if lower == "--target-directory" {
		if idx+1 < len(args) {
			return cleanWord(args[idx+1]), true
		}
		return "", false
	}
	if strings.HasPrefix(lower, "--target-directory=") {
		return opt[len("--target-directory="):], false
	}
	if !strings.HasPrefix(opt, "--") && strings.HasPrefix(opt, "-") && len(opt) >= 2 {
		if pos := strings.IndexByte(opt[1:], 't'); pos >= 0 {
			rest := opt[pos+2:]
			if rest != "" {
				return rest, false
			}
			if idx+1 < len(args) {
				return cleanWord(args[idx+1]), true
			}
		}
	}
	return "", false
}

func isFDTarget(s string) bool {
	if s == "-" {
		return true
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
