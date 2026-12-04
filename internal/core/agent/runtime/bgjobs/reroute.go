// reroute.go 实现 bash 两层改道规则：无歧义 cat/ls/rg/grep 当场改道专用工具，以及 7 类可替代命令拦截建议（含 cd && 前缀提示与白名单放行）。
package bgjobs

import (
	"fmt"
	"regexp"
	"strings"
)

// ShortcutCall 描述无歧义 bash 命令当场改道至专用工具的目标与参数。
type ShortcutCall struct {
	Tool string
	Args map[string]any
}

// RerouteAdvice 描述拦截并建议换用专用工具的原因。
type RerouteAdvice struct {
	Tool    string
	Message string
}

var (
	simpleWordPatRe  = regexp.MustCompile(`^[\w-]+$`)
	cdPrefixRe       = regexp.MustCompile(`^cd\s+(?:"[^"]+"|'[^']+'|\S+)\s*&&\s*(.+)$`)
	headShortCountRe = regexp.MustCompile(`^-\d+$`)
	sedRangePrintRe  = regexp.MustCompile(`^\d+(?:,\d+)?p$`)
)

// TranslateDirectShortcut 判断单行无元字符 bash 命令能否无歧义当场改道至 read/ls/grep；
// 若带提权、后台运行、多行或任何 shell 元字符，一律返回 nil 交由真实 bash 执行。
func TranslateDirectShortcut(command string, escalate, runInBackground bool, hasTool func(name string) bool) *ShortcutCall {
	if escalate || runInBackground || hasTool == nil {
		return nil
	}
	cmd := strings.TrimSpace(command)
	if cmd == "" || hasUnquotedShellMeta(cmd) {
		return nil
	}
	tokens := splitSimpleTokens(cmd)
	if len(tokens) == 0 {
		return nil
	}
	prog := tokens[0]
	args := tokens[1:]

	switch prog {
	case "cat":
		if len(args) == 1 && !strings.HasPrefix(args[0], "-") && hasTool("read") {
			return &ShortcutCall{Tool: "read", Args: map[string]any{"path": args[0]}}
		}
	case "ls":
		if !hasTool("ls") {
			return nil
		}
		all := false
		var rest []string
		for _, a := range args {
			switch a {
			case "-l":
				// 忽略长格式，ls 专用工具已输出完整类型/大小
			case "-a", "-la", "-al":
				all = true
			default:
				if strings.HasPrefix(a, "-") {
					return nil
				}
				rest = append(rest, a)
			}
		}
		if len(rest) <= 1 {
			p := "."
			if len(rest) == 1 {
				p = rest[0]
			}
			return &ShortcutCall{Tool: "ls", Args: map[string]any{"path": p, "all": all}}
		}
	case "rg", "grep":
		if !hasTool("grep") {
			return nil
		}
		var pos []string
		for _, a := range args {
			if a == "-n" {
				continue
			}
			if strings.HasPrefix(a, "-") {
				return nil
			}
			pos = append(pos, a)
		}
		if len(pos) == 2 && simpleWordPatRe.MatchString(pos[0]) && !strings.HasPrefix(pos[0], "-") {
			return &ShortcutCall{
				Tool: "grep",
				Args: map[string]any{"pattern": pos[0], "path": pos[1]},
			}
		}
	}
	return nil
}

// CheckRerouteAdvice 检查 bash 命令是否属于应改用 read/grep/glob/ls 的裸命令（对齐旧版 rerouteShellCommand）。
// 明确放行 tail、多行脚本、管道/重定向/串联、fgrep、grep -c/-v/-o/-A/-B、rg -c/-v/-o/-t、ls -R/-t、cat -A/-v 等。
func CheckRerouteAdvice(command string, escalate, runInBackground bool, hasTool func(name string) bool) *RerouteAdvice {
	if escalate || runInBackground || hasTool == nil {
		return nil
	}
	trimmed := strings.TrimSpace(command)
	if trimmed == "" || strings.ContainsRune(trimmed, '\n') {
		return nil
	}
	hadCD := false
	if m := cdPrefixRe.FindStringSubmatch(trimmed); len(m) == 2 {
		hadCD = true
		trimmed = strings.TrimSpace(m[1])
	}
	if trimmed == "" || hasUnquotedShellMeta(trimmed) {
		return nil
	}
	tokens := splitSimpleTokens(trimmed)
	if len(tokens) == 0 {
		return nil
	}
	prog := tokens[0]
	args := tokens[1:]

	var targetTool, hint string
	switch prog {
	case "tail":
		// 明确放行 tail（read 不知文件总行数，改道会多一轮往返）。
		return nil
	case "cat":
		if hasTool("read") && len(args) >= 1 && flagsWithin(args, "n", nil) {
			if countNonFlagArgs(args, nil) == 1 {
				targetTool = "read"
				hint = "Use the `read` tool instead of `cat` to inspect file contents."
			}
		}
	case "head":
		if hasTool("read") && isHeadReroutable(args) {
			targetTool = "read"
			hint = "Use the `read` tool with `offset`/`limit` instead of `head`."
		}
	case "sed":
		if hasTool("read") && isSedRangePrint(args) {
			targetTool = "read"
			hint = "Use the `read` tool with `offset`/`limit` instead of `sed -n`."
		}
	case "grep", "egrep":
		if hasTool("grep") && flagsWithin(args, "rRnHhiIlEs", map[string]bool{"-C": true, "--context": true, "--include": true}) {
			targetTool = "grep"
			hint = "Use the `grep` tool instead of running `grep` in bash."
		}
	case "rg":
		if hasTool("grep") && flagsWithin(args, "nHiIlS", map[string]bool{"-C": true, "--context": true, "-g": true, "--glob": true}) {
			targetTool = "grep"
			hint = "Use the `grep` tool instead of running `rg` in bash."
		}
	case "find":
		if hasTool("glob") && isFindGlobEquivalent(args) {
			targetTool = "glob"
			hint = "Use the `glob` tool instead of `find` to locate files by pattern."
		}
	case "fd":
		if hasTool("glob") && isFdGlobEquivalent(args) {
			targetTool = "glob"
			hint = "Use the `glob` tool instead of `fd` to locate files by pattern."
		}
	case "ls":
		if hasTool("ls") && flagsWithin(args, "alhAF1", nil) {
			targetTool = "ls"
			hint = "Use the `ls` tool instead of running `ls` in bash."
		}
	}

	if targetTool == "" {
		return nil
	}
	if hadCD {
		hint += " Dedicated tools do not follow `cd`; pass paths relative to the workspace root or absolute paths."
	}
	return &RerouteAdvice{Tool: targetTool, Message: hint}
}

// ShortcutNoticeSuffix 返回当场改道成功时追加到结果末尾的统一提示。
func ShortcutNoticeSuffix(tool string) string {
	return fmt.Sprintf("\n[Executed with %s; use that tool directly next time.]", tool)
}

func splitSimpleTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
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
		if ch == ' ' || ch == '\t' {
			flush()
			continue
		}
		cur.WriteByte(ch)
	}
	flush()
	return out
}

func flagsWithin(args []string, allowedShort string, valueFlags map[string]bool) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		if valueFlags != nil {
			if valueFlags[a] {
				if i+1 >= len(args) {
					return false
				}
				i++
				continue
			}
			// 支持 --flag=value 形式。
			if eq := strings.IndexByte(a, '='); eq > 0 && valueFlags[a[:eq]] {
				continue
			}
		}
		if strings.HasPrefix(a, "--") {
			return false
		}
		for k := 1; k < len(a); k++ {
			if !strings.ContainsRune(allowedShort, rune(a[k])) {
				return false
			}
		}
	}
	return true
}

func countNonFlagArgs(args []string, valueFlags map[string]bool) int {
	n := 0
	afterDash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !afterDash && a == "--" {
			afterDash = true
			continue
		}
		if !afterDash && strings.HasPrefix(a, "-") && a != "-" {
			if valueFlags != nil && valueFlags[a] {
				i++
			}
			continue
		}
		n++
	}
	return n
}

func isHeadReroutable(args []string) bool {
	if len(args) == 0 {
		return false
	}
	files := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-n" {
			if i+1 >= len(args) || !isAllDigits(args[i+1]) {
				return false
			}
			i++
			continue
		}
		if headShortCountRe.MatchString(a) {
			continue
		}
		if strings.HasPrefix(a, "-") {
			return false
		}
		files++
	}
	return files == 1
}

func isSedRangePrint(args []string) bool {
	if len(args) != 3 || args[0] != "-n" {
		return false
	}
	return sedRangePrintRe.MatchString(strings.TrimSpace(args[1])) && !strings.HasPrefix(args[2], "-")
}

func isFindGlobEquivalent(args []string) bool {
	if len(args) < 2 {
		return false
	}
	i := 0
	if !strings.HasPrefix(args[0], "-") {
		i = 1
	}
	sawName := false
	for ; i < len(args); i++ {
		if args[i] == "-name" && i+1 < len(args) {
			sawName = true
			i++
		} else if args[i] == "-type" && i+1 < len(args) && args[i+1] == "f" {
			i++
		} else {
			return false
		}
	}
	return sawName
}

func isFdGlobEquivalent(args []string) bool {
	pos := 0
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-g", "--glob":
		case "-e", "--extension":
			if i+1 >= len(args) {
				return false
			}
			i++
		case "-t", "--type":
			if i+1 >= len(args) || (args[i+1] != "f" && args[i+1] != "file") {
				return false
			}
			i++
		default:
			if strings.HasPrefix(a, "-") || pos >= 2 {
				return false
			}
			pos++
		}
	}
	return pos > 0
}

func isAllDigits(s string) bool {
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

// hasUnquotedShellMeta 检测引号外 shell 元字符（单引号内放行字面量如 '*.go'，双引号内仍拦 $/`）。
func hasUnquotedShellMeta(s string) bool {
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote == '\'' {
			if ch == '\'' {
				quote = 0
			}
			continue
		}
		if quote == '"' {
			if ch == '\\' && i+1 < len(s) {
				i++
			} else if ch == '"' {
				quote = 0
			} else if ch == '$' || ch == '`' {
				return true
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
		} else if strings.ContainsRune("\n|<>;&`$*?{}[]~\\", rune(ch)) {
			return true
		}
	}
	return quote != 0
}
