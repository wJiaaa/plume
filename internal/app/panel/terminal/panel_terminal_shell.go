// panel_terminal_shell.go 提供全模块唯一的终端 Shell 身份解析器、CleanShellCommand 词法状态机及可取消的路径结尾唯一匹配。
package terminal

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace"
)

const (
	suffixMatchMaxDepth   = 8
	suffixMatchMaxEntries = 4000
)

var suffixMatchSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "dist": true, "build": true,
	".next": true, "__pycache__": true, ".venv": true, "vendor": true, "target": true,
}

type heredocEntry struct {
	delim     string
	stripTabs bool
}

type shellCleanState struct {
	quote        byte // 0, '\'' 或 '"'
	continuation bool
	heredocs     []heredocEntry
}

// CleanShellCommand 使用词法状态机清理代码块中的顶层纯注释行与 `$ ` 交互提示符，
// 同时完整保留 heredoc 正文、多行单/双引号字符串与反斜杠续行内的缩进、空行与 `#` 内容。
func CleanShellCommand(raw string) string {
	normalized := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")
	cleaned := make([]string, 0, len(lines))
	var st shellCleanState

	for _, line := range lines {
		if len(st.heredocs) > 0 && st.quote == 0 && !st.continuation {
			cleaned = append(cleaned, line)
			st.consumeHeredocLine(line)
			continue
		}
		if st.quote != 0 || st.continuation {
			cleaned = append(cleaned, line)
			st.scanLine(line)
			continue
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "$ ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "$ "))
		}
		if trimmed == "" {
			continue
		}
		cleaned = append(cleaned, trimmed)
		st.scanLine(trimmed)
	}
	return strings.Join(cleaned, "\n")
}

func (st *shellCleanState) consumeHeredocLine(line string) {
	cur := st.heredocs[0]
	cmp := line
	if cur.stripTabs {
		cmp = strings.TrimLeft(line, "\t")
	}
	if cmp == cur.delim {
		st.heredocs = st.heredocs[1:]
	}
}

func (st *shellCleanState) scanLine(line string) {
	st.continuation = false
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if st.quote == '\'' {
			if ch == '\'' {
				st.quote = 0
			}
			continue
		}
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' {
			if i == len(line)-1 {
				st.continuation = true
				return
			}
			escaped = true
			continue
		}
		if st.quote == '"' {
			if ch == '"' {
				st.quote = 0
			}
			continue
		}
		if next, stop := st.scanUnquotedByte(line, i); stop {
			return
		} else {
			i = next
		}
	}
}

func (st *shellCleanState) scanUnquotedByte(line string, i int) (int, bool) {
	switch line[i] {
	case '\'', '"':
		st.quote = line[i]
	case '#':
		if i == 0 || isShellCommentLead(line[i-1]) {
			return i, true
		}
	case '<':
		if i+1 < len(line) && line[i+1] == '<' {
			if i+2 < len(line) && line[i+2] == '<' {
				return i + 2, false
			}
			if entry, nextIdx, ok := parseHeredocToken(line, i+2); ok {
				st.heredocs = append(st.heredocs, entry)
				return nextIdx - 1, false
			}
		}
	}
	return i, false
}

func isShellCommentLead(prev byte) bool {
	return prev == ' ' || prev == '\t' || prev == ';' || prev == '&' || prev == '|' || prev == '('
}

func parseHeredocToken(line string, start int) (heredocEntry, int, bool) {
	i := start
	stripTabs := false
	if i < len(line) && line[i] == '-' {
		stripTabs = true
		i++
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return heredocEntry{}, i, false
	}
	var b strings.Builder
	var q byte
	escaped := false
	for i < len(line) {
		ch := line[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			i++
			continue
		}
		if q != 0 {
			if ch == q {
				q = 0
				i++
				continue
			}
			if q == '"' && ch == '\\' && i+1 < len(line) {
				escaped = true
				i++
				continue
			}
			b.WriteByte(ch)
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			q = ch
			i++
			continue
		}
		if ch == '\\' && i+1 < len(line) {
			escaped = true
			i++
			continue
		}
		if strings.ContainsRune(" \t;&|<>()", rune(ch)) {
			break
		}
		b.WriteByte(ch)
		i++
	}
	if b.Len() == 0 {
		return heredocEntry{}, i, false
	}
	return heredocEntry{delim: b.String(), stripTabs: stripTabs}, i, true
}

// resolvedTerminalShell 是新建终端时单点解析产出的权威启动命令与 Shell 方言。
type resolvedTerminalShell struct {
	Command []string
	Dialect bgjobs.TerminalShellDialect
}

// resolveTerminalShell 按单一优先级解析终端启动命令与权威方言：
//   - Windows：用户偏好 Shell -> PLUME_SHELL -> pwsh -> powershell -> COMSPEC -> cmd（绝不以 COMSPEC 反压 PowerShell）；
//   - Unix：用户偏好 Shell -> PLUME_SHELL -> SHELL -> darwin:/bin/zsh 其余 /bin/sh。
func resolveTerminalShell(prefShell, goos string, env []string) resolvedTerminalShell {
	getenv := func(key string) string {
		if len(env) > 0 {
			for i := len(env) - 1; i >= 0; i-- {
				k, v, ok := strings.Cut(env[i], "=")
				if !ok {
					continue
				}
				if goos == "windows" {
					if strings.EqualFold(k, key) {
						return v
					}
				} else if k == key {
					return v
				}
			}
		}
		return os.Getenv(key)
	}
	return resolveTerminalShellWith(prefShell, goos, getenv, exec.LookPath)
}

func resolveTerminalShellWith(
	prefShell, goos string,
	getenv func(string) string,
	lookPath func(string) (string, error),
) resolvedTerminalShell {
	readEnv := func(key string) string {
		if getenv == nil {
			return ""
		}
		return strings.TrimSpace(getenv(key))
	}
	if pref := strings.TrimSpace(prefShell); pref != "" {
		d := classifyShellDialect(pref, goos)
		return resolvedTerminalShell{
			Command: buildTerminalShellCommand(pref, goos, d, lookPath),
			Dialect: d,
		}
	}
	if plumeShell := readEnv("PLUME_SHELL"); plumeShell != "" {
		d := classifyShellDialect(plumeShell, goos)
		return resolvedTerminalShell{
			Command: buildTerminalShellCommand(plumeShell, goos, d, lookPath),
			Dialect: d,
		}
	}
	if goos == "windows" {
		return resolveWindowsDefaultShell(readEnv, lookPath)
	}
	shell := readEnv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
		if goos == "darwin" {
			shell = "/bin/zsh"
		}
	}
	d := classifyShellDialect(shell, goos)
	return resolvedTerminalShell{
		Command: buildTerminalShellCommand(shell, goos, d, lookPath),
		Dialect: d,
	}
}

func resolveWindowsDefaultShell(
	readEnv func(string) string,
	lookPath func(string) (string, error),
) resolvedTerminalShell {
	// 与 MyGo terminal.command 保持完全一致的探测序：优先 PowerShell（pwsh -> powershell），仅二者均缺席时才回退 cmd。
	for _, cand := range []struct {
		names   []string
		dialect bgjobs.TerminalShellDialect
	}{
		{names: []string{"pwsh.exe", "pwsh"}, dialect: bgjobs.TerminalShellPowerShell},
		{names: []string{"powershell.exe", "powershell"}, dialect: bgjobs.TerminalShellPowerShell},
	} {
		for _, name := range cand.names {
			if lookPath != nil {
				if found, err := lookPath(name); err == nil && found != "" {
					return resolvedTerminalShell{Command: []string{found}, Dialect: cand.dialect}
				}
			}
		}
	}
	if lookPath == nil {
		return resolvedTerminalShell{Command: []string{"powershell.exe"}, Dialect: bgjobs.TerminalShellPowerShell}
	}
	if comspec := readEnv("COMSPEC"); comspec != "" {
		if found, err := lookPath(comspec); err == nil && found != "" {
			return resolvedTerminalShell{
				Command: []string{found},
				Dialect: classifyShellDialect(found, "windows"),
			}
		}
	}
	if found, err := lookPath("cmd.exe"); err == nil && found != "" {
		return resolvedTerminalShell{Command: []string{found}, Dialect: bgjobs.TerminalShellCmd}
	}
	return resolvedTerminalShell{Command: []string{"cmd.exe"}, Dialect: bgjobs.TerminalShellCmd}
}

func classifyShellDialect(raw, goos string) bgjobs.TerminalShellDialect {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		if goos == "windows" {
			return bgjobs.TerminalShellPowerShell
		}
		return bgjobs.TerminalShellPOSIX
	}
	base := strings.TrimSuffix(filepath.Base(strings.ReplaceAll(s, `\`, "/")), ".exe")
	switch base {
	case "cmd":
		return bgjobs.TerminalShellCmd
	case "pwsh", "powershell":
		return bgjobs.TerminalShellPowerShell
	case "fish":
		return bgjobs.TerminalShellFish
	case "bash", "zsh", "sh", "dash", "ksh", "mksh":
		return bgjobs.TerminalShellPOSIX
	default:
		if goos == "windows" {
			return bgjobs.TerminalShellPowerShell
		}
		return bgjobs.TerminalShellPOSIX
	}
}

func buildTerminalShellCommand(
	raw, goos string,
	dialect bgjobs.TerminalShellDialect,
	lookPath func(string) (string, error),
) []string {
	exe := strings.TrimSpace(raw)
	if lookPath != nil {
		if found, err := lookPath(exe); err == nil && found != "" {
			exe = found
		}
	}
	if goos != "windows" && (dialect == bgjobs.TerminalShellPOSIX || dialect == bgjobs.TerminalShellFish) {
		base := strings.ToLower(filepath.Base(exe))
		switch base {
		case "zsh", "bash", "fish", "sh", "dash", "ksh", "mksh":
			// 显式以登录 Shell 启动，与 MyGo 默认 "-zsh" 语义对齐（加载用户 profile / PATH）。
			return []string{exe, "-l"}
		}
	}
	return []string{exe}
}

func dialectForTabState(st *TabState) bgjobs.TerminalShellDialect {
	if st != nil && st.Dialect != "" {
		return st.Dialect
	}
	return resolveTerminalShell("", runtime.GOOS, nil).Dialect
}

type suffixMatchState struct {
	want         string
	wantSuffix   string
	caseFold     bool
	visited      int
	matched      string
	matchedCanon string
	ambiguous    bool
}

// findUniqueSuffixMatchInRoots 在 roots 内执行受限深度与节点上限的文件路径结尾唯一匹配回退。
// 仅在命中唯一文件时返回该路径；无命中、命中多个候选或路径非法时返回 false。
func findUniqueSuffixMatchInRoots(roots []string, rel string) (string, bool) {
	return findUniqueSuffixMatchInRootsCtx(context.Background(), roots, rel)
}

// findUniqueSuffixMatchInRootsCtx 支持 ctx 取消的受限深度路径结尾唯一匹配，供后台协程调用以避免阻塞 UI 主线程。
func findUniqueSuffixMatchInRootsCtx(ctx context.Context, roots []string, rel string) (string, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return "", false
	}
	want := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel))), "./")
	if want == "" || want == "." || strings.HasPrefix(want, "/") || pathHasDotDotSegment(want) {
		return "", false
	}
	caseFold := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	if caseFold {
		want = strings.ToLower(want)
	}
	st := suffixMatchState{
		want:       want,
		wantSuffix: "/" + want,
		caseFold:   caseFold,
	}
	seenRoots := map[string]bool{}
	for _, rawRoot := range roots {
		if st.stop(ctx) {
			break
		}
		cleanRoot := filepath.Clean(strings.TrimSpace(rawRoot))
		if cleanRoot == "" || cleanRoot == "." || seenRoots[cleanRoot] {
			continue
		}
		seenRoots[cleanRoot] = true
		walkRootForUniqueSuffix(ctx, cleanRoot, &st)
	}
	if ctx.Err() != nil || st.ambiguous || st.matched == "" {
		return "", false
	}
	return st.matched, true
}

func (st *suffixMatchState) stop(ctx context.Context) bool {
	return st.ambiguous || st.visited >= suffixMatchMaxEntries || ctx.Err() != nil
}

func walkRootForUniqueSuffix(ctx context.Context, cleanRoot string, st *suffixMatchState) {
	// 只读路径后缀探测，跳过单目录权限错误继续遍历其余根目录。
	_ = filepath.WalkDir(cleanRoot, func(p string, d fs.DirEntry, err error) error {
		if st.stop(ctx) {
			return fs.SkipAll
		}
		if err != nil || p == cleanRoot {
			return nil
		}
		st.visited++
		relPath, rerr := filepath.Rel(cleanRoot, p)
		if rerr != nil {
			return nil
		}
		slash := filepath.ToSlash(relPath)
		if d.IsDir() {
			depth := strings.Count(slash, "/") + 1
			if suffixMatchSkipDirs[d.Name()] || depth >= suffixMatchMaxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		return st.recordCandidate(p, slash)
	})
}

func (st *suffixMatchState) recordCandidate(absPath, slashRel string) error {
	cmpPath := slashRel
	if st.caseFold {
		cmpPath = strings.ToLower(cmpPath)
	}
	if cmpPath != st.want && !strings.HasSuffix(cmpPath, st.wantSuffix) {
		return nil
	}
	canon := workspace.Canonical(absPath)
	if st.matched == "" {
		st.matched = filepath.Clean(absPath)
		st.matchedCanon = canon
		return nil
	}
	if !workspace.SameFilePath(st.matchedCanon, canon) {
		st.ambiguous = true
		return fs.SkipAll
	}
	return nil
}
