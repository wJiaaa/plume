// shell_unwrap.go 递归拆解命令包装器（bash -c、powershell -Command/-EncodedCommand、cmd /c、eval、find -exec、env/xargs 等）。
package approval

import (
	"encoding/base64"
	"strings"
	"unicode/utf16"
)

const maxUnwrapDepth = 4

// DecodePowerShellEncodedCommand 解码 PowerShell -EncodedCommand 的 Base64 UTF-16LE（或回退 UTF-8）命令串。
func DecodePowerShellEncodedCommand(encoded string) (string, bool) {
	clean := strings.TrimSpace(strings.Trim(encoded, `"'`))
	if clean == "" {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(clean)
		if err != nil {
			return "", false
		}
	}
	if len(raw) == 0 {
		return "", false
	}
	if len(raw)%2 == 0 {
		u16 := make([]uint16, len(raw)/2)
		hasZeroHigh := false
		for i := 0; i < len(u16); i++ {
			lo, hi := uint16(raw[2*i]), uint16(raw[2*i+1])
			if hi == 0 && lo >= 0x20 && lo < 0x7f {
				hasZeroHigh = true
			}
			u16[i] = lo | (hi << 8)
		}
		if hasZeroHigh {
			return strings.TrimSpace(string(utf16.Decode(u16))), true
		}
	}
	return strings.TrimSpace(string(raw)), true
}

// UnwrapCommands 按指定方言递归拆解全部命令替换与包装器，最多展开 maxUnwrapDepth 层。
func UnwrapCommands(command string, dialect Dialect) []string {
	res, _ := UnwrapCommandsChecked(command, dialect)
	return res
}

// UnwrapCommandsChecked 在 UnwrapCommands 基础上报告是否触及最大递归深度且仍有待展开子层（供风控引擎 fail-closed）。
// 同步解包完整闭合且使用静态字面量分界符的 Shell Here-Doc（如 bash/sh <<'EOF' ... EOF）正文递归审查。
func UnwrapCommandsChecked(command string, dialect Dialect) ([]string, bool) {
	seen := map[string]bool{}
	seenResult := map[string]bool{}
	var result []string
	depthExceeded := false
	var walk func(cmd string, depth int)
	walk = func(cmd string, depth int) {
		trimmed := strings.TrimSpace(cmd)
		if trimmed == "" || seen[trimmed] {
			return
		}
		seen[trimmed] = true

		outer := trimmed
		var nextItems []string
		if stripped, bodies, ok := unwrapStaticShellHeredocs(trimmed); ok {
			outer = strings.TrimSpace(stripped)
			nextItems = append(nextItems, bodies...)
		}
		if outer != "" && !seenResult[outer] {
			seenResult[outer] = true
			result = append(result, outer)
		}

		if outer != "" {
			for _, sub := range ExtractSubstitutions(outer) {
				nextItems = append(nextItems, sub)
			}
			for _, piece := range SplitPieces(outer, dialect) {
				for _, stage := range SplitPipeline(piece, dialect) {
					words := SplitWords(stage, dialect)
					nextItems = append(nextItems, unwrapStageWords(words)...)
				}
			}
		}
		if len(nextItems) == 0 {
			return
		}
		if depth >= maxUnwrapDepth {
			for _, item := range nextItems {
				if t := strings.TrimSpace(item); t != "" && !seen[t] {
					depthExceeded = true
					return
				}
			}
			return
		}
		for _, item := range nextItems {
			walk(item, depth+1)
		}
	}
	walk(command, 0)
	return result, depthExceeded
}

func unwrapStageWords(words []ShellWord) []string {
	words = skipLeadingShellSyntax(words)
	if len(words) == 0 {
		return nil
	}
	prog := normalizeProgName(words[0].Text)
	rest := words[1:]
	var out []string

	if prog == "env" {
		if splitCmd := extractEnvSplitString(rest); splitCmd != "" {
			out = append(out, splitCmd)
		}
	}
	if commandPrefixWrappers[prog] {
		j := skipWrapperOptions(prog, rest)
		if j < len(rest) {
			out = append(out, joinWords(rest[j:]))
		}
		return out
	}
	if prog == "eval" && len(rest) > 0 {
		return []string{joinUnquotedScript(rest)}
	}
	if prog == "powershell" || prog == "pwsh" {
		return unwrapPowerShellArgs(rest)
	}
	if prog == "cmd" {
		for j := 0; j < len(rest); j++ {
			flag := strings.ToLower(cleanWord(rest[j].Text))
			if (flag == "/c" || flag == "/k") && j+1 < len(rest) {
				return []string{joinUnquotedScript(rest[j+1:])}
			}
		}
		return out
	}
	if shellWrappers[prog] {
		return unwrapShellCScript(rest)
	}
	if prog == "find" {
		startPath := "."
		for j := 0; j < len(rest); j++ {
			t := cleanWord(rest[j].Text)
			if t == "-H" || t == "-L" || t == "-P" || strings.HasPrefix(t, "-O") {
				continue
			}
			if t == "-D" && j+1 < len(rest) {
				j++
				continue
			}
			if strings.HasPrefix(t, "-") || t == "!" || t == "(" {
				break
			}
			if t != "" {
				startPath = t
				break
			}
		}
		for j := 0; j < len(rest); j++ {
			flag := strings.ToLower(cleanWord(rest[j].Text))
			if flag == "-exec" || flag == "-execdir" || flag == "-ok" || flag == "-okdir" {
				var sub []string
				for k := j + 1; k < len(rest); k++ {
					tok := cleanWord(rest[k].Text)
					if tok == ";" || tok == `\;` || tok == "+" {
						break
					}
					if tok == "{}" {
						tok = startPath
					}
					sub = append(sub, tok)
				}
				if len(sub) > 0 {
					out = append(out, strings.Join(sub, " "))
				}
			}
		}
	}
	return out
}

func skipWrapperOptions(prog string, rest []ShellWord) int {
	j := 0
	for j < len(rest) {
		tok := cleanWord(rest[j].Text)
		if tok == "--" {
			return j + 1
		}
		if envAssignRe.MatchString(tok) && prog == "env" {
			j++
			continue
		}
		if strings.HasPrefix(tok, "-") {
			j++
			if wrapperTakesValue(prog, tok) && j < len(rest) {
				j++
			}
			continue
		}
		if prog == "timeout" && isDurationLike(tok) {
			j++
			continue
		}
		break
	}
	return j
}

func isDurationLike(s string) bool {
	if s == "" {
		return false
	}
	trimmed := strings.TrimRight(s, "smhdSMHD")
	if trimmed == "" {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if (trimmed[i] < '0' || trimmed[i] > '9') && trimmed[i] != '.' {
			return false
		}
	}
	return true
}

// unwrapShellCScript 遵循 POSIX shell 语义：-c 为无参开关，跳过后续选项及每个 o/O/--rcfile/--init-file 消耗的参数后取首个位置参数为脚本。
func unwrapShellCScript(rest []ShellWord) []string {
	hasC := false
	endOpts := false
	for j := 0; j < len(rest); j++ {
		tok := cleanWord(rest[j].Text)
		if !endOpts && (tok == "--" || tok == "-") {
			endOpts = true
			continue
		}
		if !endOpts && (strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "+")) && len(tok) >= 2 {
			if isShortCFlag(tok) || tok == "--command" {
				hasC = true
			}
			j += shellOptionConsumedArgs(tok)
			continue
		}
		if hasC {
			if tok != "" {
				return []string{tok}
			}
			return nil
		}
		break
	}
	return nil
}

func shellOptionConsumedArgs(tok string) int {
	if tok == "--rcfile" || tok == "--init-file" {
		return 1
	}
	if strings.HasPrefix(tok, "--") || len(tok) < 2 || (tok[0] != '-' && tok[0] != '+') {
		return 0
	}
	// 短选项团中每个 o/O（如 -oc / -Oc / -oo / -oco / +o）各自消耗 1 个独立选项名参数。
	n := 0
	for i := 1; i < len(tok); i++ {
		if tok[i] == 'o' || tok[i] == 'O' {
			n++
		}
	}
	return n
}

// skipLeadingShellSyntax 跳过前导环境变量赋值与 Shell 控制流前缀（if/then/elif/else/do/!/case...in...pat)），
// 并持续迭代剥离紧贴 case 分支 `pat)` 后的前导赋值或关键字（如 `a)FOO=1 cmd`、`a)! cmd`），返回剩余命令词切片。
func skipLeadingShellSyntax(words []ShellWord) []ShellWord {
	cur := words
	for len(cur) > 0 {
		if !cur[0].Quoted && cur[0].Text == ")" && len(cur) > 1 && !isRedirectWord(cur[1]) {
			cur = cur[1:]
			continue
		}
		raw := cleanWord(cur[0].Text)
		t := strings.TrimLeft(raw, "({")
		if envAssignRe.MatchString(t) {
			cur = cur[1:]
			continue
		}
		switch strings.ToLower(t) {
		case "!", "if", "then", "elif", "else", "do", "while", "until", "coproc":
			cur = cur[1:]
			continue
		case "case":
			j := 1
			for j < len(cur) {
				if !cur[j].Quoted {
					tok := cleanWord(cur[j].Text)
					if idx := strings.IndexByte(tok, ')'); idx >= 0 {
						cur = prependCaseTail(tok[idx+1:], cur[j+1:])
						j = -1
						break
					}
				}
				j++
			}
			if j != -1 {
				return nil
			}
			continue
		}
		// 后续 case 分支经 SplitWords 将引号外 `)` 拆成独立词：pat ) cmd...
		if len(cur) >= 3 && !cur[1].Quoted && cur[1].Text == ")" && !isRedirectWord(cur[2]) {
			cur = cur[2:]
			continue
		}
		if !cur[0].Quoted {
			if idx := strings.IndexByte(raw, ')'); idx >= 0 {
				tail := strings.TrimSpace(raw[idx+1:])
				if tail != "" || (len(cur) > 1 && !isRedirectWord(cur[1])) {
					cur = prependCaseTail(tail, cur[1:])
					continue
				}
			}
		}
		break
	}
	return cur
}

func prependCaseTail(tail string, rest []ShellWord) []ShellWord {
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return rest
	}
	out := make([]ShellWord, 0, 1+len(rest))
	out = append(out, ShellWord{Text: tail})
	return append(out, rest...)
}

func isRedirectWord(w ShellWord) bool {
	return !w.Quoted && strings.ContainsAny(w.Text, "><")
}

func isShortCFlag(flag string) bool {
	if !strings.HasPrefix(flag, "-") || strings.HasPrefix(flag, "--") || len(flag) < 2 {
		return false
	}
	for i := 1; i < len(flag); i++ {
		ch := flag[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')) {
			return false
		}
	}
	return strings.ContainsRune(flag[1:], 'c')
}

func extractEnvSplitString(rest []ShellWord) string {
	for j := 0; j < len(rest); j++ {
		tok := cleanWord(rest[j].Text)
		if tok == "--" {
			break
		}
		var val string
		tailIdx := j + 1
		switch {
		case tok == "-S" || tok == "--split-string":
			if j+1 >= len(rest) {
				return ""
			}
			val = strings.TrimSpace(rest[j+1].Text)
			tailIdx = j + 2
		case strings.HasPrefix(tok, "--split-string="):
			val = strings.TrimSpace(tok[len("--split-string="):])
		case strings.HasPrefix(tok, "-S") && len(tok) > 2:
			val = strings.TrimSpace(tok[2:])
		default:
			continue
		}
		if tailIdx < len(rest) {
			val = strings.TrimSpace(val + " " + joinWords(rest[tailIdx:]))
		}
		return val
	}
	return ""
}

// joinUnquotedScript 将 eval / powershell -Command / cmd /c 后的参数去掉外层包裹引号拼成内层脚本。
func joinUnquotedScript(words []ShellWord) string {
	parts := make([]string, 0, len(words))
	for _, w := range words {
		if t := strings.TrimSpace(w.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}
