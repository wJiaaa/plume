// command_writes.go 解析单行 shell 命令中明确声明的写目标路径，用于完全访问下区分只读与改写 Plume 数据目录。
package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/workspace"
)

var (
	// writesEveryArgPrograms 所有位置参数均为写入/变更目标的命令（含 POSIX 与 PowerShell/cmd）。
	writesEveryArgPrograms = map[string]bool{
		"rm": true, "rmdir": true, "unlink": true, "touch": true, "mkdir": true,
		"chmod": true, "chown": true, "chflags": true, "xattr": true, "truncate": true,
		"tee": true, "mv": true,
		"set-content": true, "add-content": true, "out-file": true, "new-item": true,
		"remove-item": true, "rename-item": true, "move-item": true, "clear-content": true,
		"del": true, "erase": true, "move": true, "ren": true,
	}

	// writesLastArgPrograms 仅最后一个位置参数是写入目标的命令（源路径仅读取）。
	writesLastArgPrograms = map[string]bool{
		"cp": true, "install": true, "rsync": true, "ln": true,
		"copy-item": true, "copy": true, "xcopy": true, "robocopy": true,
	}

	// editsInPlacePrograms 携带 -i 参数时会原地改写操作数的命令。
	editsInPlacePrograms = map[string]bool{
		"sed": true, "gsed": true, "perl": true,
	}

	// commandPrefixWrappers 写在真正命令前面的前缀包装词。
	commandPrefixWrappers = map[string]bool{
		"sudo": true, "env": true, "nohup": true, "time": true,
		"nice": true, "command": true, "exec": true, "doas": true,
	}

	redirectPrefixRe = regexp.MustCompile(`^\d*(?:>>?|&>>?)`)
	inlineRedirectRe = regexp.MustCompile(`(?:\d*>>?|&>>?)([^>&\s]+)`)
	envAssignRe      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	inPlaceFlagRe    = regexp.MustCompile(`^-[a-zA-Z]*i`)
	wrapperValueFlag = map[string]bool{"-n": true, "-u": true, "-c": true, "-s": true}
)

// CommandWriteTargets 提取 shell 命令中明确声明的写目标绝对路径（支持重定向、写文件命令、sed -i 与 dd of=）。
func CommandWriteTargets(command, cwd string) []string {
	homeDir, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []string
	addTarget := func(raw string) {
		tok := cleanCommandWord(raw)
		if tok == "" || tok == "/dev/null" {
			return
		}
		expanded := expandShellHomePrefix(tok, homeDir)
		// 通配符截断到通配符之前的目录前缀，避免通配符逃逸目录归属判定。
		if idx := strings.IndexAny(expanded, "*?["); idx >= 0 {
			expanded = filepath.Dir(expanded[:idx])
		}
		abs := workspace.ExpandAndAbs(cwd, expanded)
		if abs != "" && !seen[abs] {
			seen[abs] = true
			out = append(out, abs)
		}
	}

	for _, piece := range splitShellPieces(command) {
		words := splitShellWords(piece)
		if len(words) == 0 {
			continue
		}
		// 先剥离所有重定向（包含行首裸重定向 > target、1>target、&> target 以及无空格 echo x>target），
		// 剩余位置词再做包装器与命令名解析。
		var cmdWords []string
		for i := 0; i < len(words); i++ {
			w := strings.TrimLeft(words[i], "({")
			if loc := redirectPrefixRe.FindStringIndex(w); loc != nil && !strings.HasPrefix(w[loc[1]:], "&") {
				rest := w[loc[1]:]
				if rest != "" {
					addTarget(rest)
				} else if i+1 < len(words) {
					i++
					addTarget(words[i])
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
			if w != "" {
				cmdWords = append(cmdWords, w)
			}
		}

		start := 0
		for start < len(cmdWords) {
			w := strings.ToLower(cleanCommandWord(cmdWords[start]))
			if envAssignRe.MatchString(cmdWords[start]) {
				start++
				continue
			}
			if commandPrefixWrappers[w] {
				start++
				// 跳过包装器自身选项（如 env -i / nice -n 10 / command -p）。
				for start < len(cmdWords) {
					opt := cleanCommandWord(cmdWords[start])
					if !strings.HasPrefix(opt, "-") {
						break
					}
					start++
					if wrapperValueFlag[opt] && start < len(cmdWords) {
						start++
					}
				}
				continue
			}
			break
		}
		if start >= len(cmdWords) {
			continue
		}
		prog := strings.ToLower(filepath.Base(cleanCommandWord(cmdWords[start])))
		prog = strings.TrimSuffix(prog, ".exe")
		args := cmdWords[start+1:]

		var operands []string
		hasInPlace := false
		for _, a := range args {
			clean := cleanCommandWord(a)
			if strings.HasPrefix(clean, "-") {
				if inPlaceFlagRe.MatchString(clean) {
					hasInPlace = true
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
				clean := cleanCommandWord(a)
				if strings.HasPrefix(strings.ToLower(clean), "of=") {
					addTarget(clean[3:])
				}
			}
		}
	}
	return out
}

// CommandWritesDataDir 判断命令行是否明确向 Plume 数据目录执行写/改/删操作。
func CommandWritesDataDir(command string, scope workspace.Scope) bool {
	if scope.DataDir == "" {
		return false
	}
	for _, abs := range CommandWriteTargets(command, scope.CWD) {
		if workspace.IsDataDirPath(scope.DataDir, abs) || matchesDataDirAlias(abs, scope.DataDir) {
			return true
		}
	}
	return false
}

// isSafeDataDirCopyOut 允许单段简单 `cp <dataDir>/non-secret <outside>` 只读备份，禁止复合符、重定向、-t/--target-directory 与向 DataDir 内写入。
func isSafeDataDirCopyOut(command string, scope workspace.Scope) bool {
	if scope.DataDir == "" || IsCompoundCommand(command) {
		return false
	}
	words := splitShellWords(strings.TrimSpace(command))
	if len(words) < 3 {
		return false
	}
	prog := strings.ToLower(strings.TrimSuffix(filepath.Base(cleanCommandWord(words[0])), ".exe"))
	if prog != "cp" && prog != "copy" && prog != "copy-item" {
		return false
	}
	var operands []string
	for _, w := range words[1:] {
		clean := cleanCommandWord(w)
		if strings.HasPrefix(clean, "-") {
			lower := strings.ToLower(clean)
			if lower == "-t" || strings.HasPrefix(lower, "--target-directory") {
				return false
			}
			continue
		}
		operands = append(operands, clean)
	}
	if len(operands) < 2 {
		return false
	}
	homeDir, _ := os.UserHomeDir()
	dst := workspace.ExpandAndAbs(scope.CWD, expandShellHomePrefix(operands[len(operands)-1], homeDir))
	if dst == "" || workspace.IsDataDirPath(scope.DataDir, dst) || matchesDataDirAlias(dst, scope.DataDir) {
		return false
	}
	return true
}

// commandTouchesDataDir 判断命令是否以任何形式引用了 Plume 数据目录（含 $PLUME_MYGO_HOME 环境变量引用）。
func commandTouchesDataDir(command string, scope workspace.Scope, homeDir string) bool {
	if scope.DataDir == "" {
		return false
	}
	upper := strings.ToUpper(command)
	if strings.Contains(upper, "PLUME_MYGO_HOME") {
		return true
	}
	for _, tok := range extractCommandPathTokens(command) {
		expanded := expandShellHomePrefix(tok, homeDir)
		abs := workspace.ExpandAndAbs(scope.CWD, expanded)
		if workspace.IsDataDirPath(scope.DataDir, abs) || matchesDataDirAlias(expanded, scope.DataDir) {
			return true
		}
	}
	return false
}

func splitShellPieces(cmd string) []string {
	var pieces []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(cmd) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		// 保留重定向操作符 &> / &>> / >&，不把单个 & 当作命令分隔符切断。
		if ch == '&' {
			if (i+1 < len(cmd) && cmd[i+1] == '>') || (i > 0 && cmd[i-1] == '>') {
				cur.WriteByte(ch)
				continue
			}
		}
		if ch == ';' || ch == '\n' || ch == '|' || ch == '&' {
			if s := strings.TrimSpace(cur.String()); s != "" {
				pieces = append(pieces, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		pieces = append(pieces, s)
	}
	return pieces
}

func splitShellWords(piece string) []string {
	var words []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(piece); i++ {
		ch := piece[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(piece) {
				i++
				cur.WriteByte(piece[i])
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' {
			if cur.Len() > 0 {
				words = append(words, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}

func cleanCommandWord(w string) string {
	return strings.TrimSpace(strings.Trim(w, `"'`+"`"))
}
