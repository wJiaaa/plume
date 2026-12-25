// shell_quote.go 提供 POSIX ANSI-C 引号跳过、命令替换提取（支持 case...esac）与逐段 cd 工作目录追踪。
package approval

import (
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
)

// skipANSICQuote 跳过 POSIX ANSI-C 引号字面量 $'...'（正确处理 \' 与 \\ 转义），返回闭合单引号（或串尾）下标。
func skipANSICQuote(s string, dollarIdx int) int {
	for j := dollarIdx + 2; j < len(s); j++ {
		if s[j] == '\\' && j+1 < len(s) {
			j++
			continue
		}
		if s[j] == '\'' {
			return j
		}
	}
	return len(s) - 1
}

// stepPOSIXQuoteState 按 POSIX 规则推进单步引号与转义状态；返回消耗后的下标以及当前字符是否处于引号/转义内部。
func stepPOSIXQuoteState(s string, i int, inSingle, inDouble *bool) (int, bool) {
	ch := s[i]
	if *inSingle {
		if ch == '\'' {
			*inSingle = false
		}
		return i, true
	}
	if *inDouble {
		if ch == '\\' && i+1 < len(s) {
			return i + 1, true
		}
		if ch == '"' {
			*inDouble = false
		}
		return i, true
	}
	if ch == '$' && i+1 < len(s) && s[i+1] == '\'' {
		return skipANSICQuote(s, i), true
	}
	if ch == '\\' && i+1 < len(s) {
		return i + 1, true
	}
	if ch == '\'' {
		*inSingle = true
		return i, true
	}
	if ch == '"' {
		*inDouble = true
		return i, true
	}
	return i, false
}

// advanceLineQuoteState 按行推进跨行 POSIX 引号状态（在引号外遇到注释起点 # 时停止扫描该行余部）。
func advanceLineQuoteState(line string, inSingle, inDouble bool) (bool, bool) {
	for i := 0; i < len(line); i++ {
		next, quoted := stepPOSIXQuoteState(line, i, &inSingle, &inDouble)
		if quoted {
			i = next
			continue
		}
		if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t' || line[i-1] == ';') {
			break
		}
	}
	return inSingle, inDouble
}

// ExtractSubstitutions 按完整 POSIX 引号状态机（含 $'...' 与 case...esac）提取命令替换内容。
func ExtractSubstitutions(cmd string) []string {
	var out []string
	inSingle := false
	inDouble := false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' && i+1 < len(cmd) {
				i++
				continue
			}
			if ch == '"' {
				inDouble = false
				continue
			}
			if ch == '$' && i+1 < len(cmd) && cmd[i+1] == '(' {
				if inner, endIdx, ok := scanBalancedSub(cmd, i+2); ok {
					if inner != "" {
						out = append(out, inner)
					}
					i = endIdx
				}
				continue
			}
			if ch == '`' {
				if inner, endIdx, ok := scanBacktickSub(cmd, i+1); ok {
					if inner != "" {
						out = append(out, inner)
					}
					i = endIdx
				}
			}
			continue
		}
		if ch == '$' && i+1 < len(cmd) && cmd[i+1] == '\'' {
			i = skipANSICQuote(cmd, i)
			continue
		}
		if ch == '\'' {
			inSingle = true
			continue
		}
		if ch == '"' {
			inDouble = true
			continue
		}
		if ch == '\\' && i+1 < len(cmd) {
			i++
			continue
		}
		if (ch == '$' || ch == '<' || ch == '>') && i+1 < len(cmd) && cmd[i+1] == '(' {
			if inner, endIdx, ok := scanBalancedSub(cmd, i+2); ok {
				if inner != "" {
					out = append(out, inner)
				}
				i = endIdx
			}
			continue
		}
		if ch == '`' {
			if inner, endIdx, ok := scanBacktickSub(cmd, i+1); ok {
				if inner != "" {
					out = append(out, inner)
				}
				i = endIdx
			}
		}
	}
	return out
}

// scanBalancedSub 在 $(...) / <(...) 内部平衡扫描括号，兼容 $'...' 引号与 case ... a) ... esac 分支右括号。
func scanBalancedSub(cmd string, start int) (string, int, bool) {
	depth := 1
	caseDepth := 0
	inSingle := false
	inDouble := false
	var word strings.Builder
	flushWord := func() {
		if word.Len() == 0 {
			return
		}
		switch word.String() {
		case "case":
			caseDepth++
		case "esac":
			if caseDepth > 0 {
				caseDepth--
			}
		}
		word.Reset()
	}
	for j := start; j < len(cmd); j++ {
		ch := cmd[j]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' && j+1 < len(cmd) {
				j++
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if ch == '$' && j+1 < len(cmd) && cmd[j+1] == '\'' {
			flushWord()
			j = skipANSICQuote(cmd, j)
			continue
		}
		if ch == '\\' && j+1 < len(cmd) {
			flushWord()
			j++
			continue
		}
		if ch == '\'' {
			flushWord()
			inSingle = true
			continue
		}
		if ch == '"' {
			flushWord()
			inDouble = true
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			word.WriteByte(ch)
			continue
		}
		flushWord()
		if ch == '(' {
			depth++
		} else if ch == ')' {
			if depth == 1 && caseDepth > 0 {
				// case 模式分支的 `pattern)` 不闭合外层命令替换。
				continue
			}
			depth--
			if depth == 0 {
				return strings.TrimSpace(cmd[start:j]), j, true
			}
		}
	}
	return "", start, false
}

func scanBacktickSub(cmd string, start int) (string, int, bool) {
	for j := start; j < len(cmd); j++ {
		if cmd[j] == '\\' && j+1 < len(cmd) {
			j++
			continue
		}
		if cmd[j] == '`' {
			return strings.TrimSpace(cmd[start:j]), j, true
		}
	}
	return "", start, false
}

// trackedPathToken 表示结合当前语句 cd 上下文提取出的命令行路径词元。
type trackedPathToken struct {
	Token      string
	BaseDir    string
	DirChanged bool // 当前语句已离开原始 scope.CWD
	UnknownDir bool // 经过无法静态确定的 cd 目标（如 cd - / cd $DIR）
}

// advanceTrackedCWD 根据 cd / pushd 参数推进当前工作目录状态；无参 cd 进入 homeDir，动态目标标记未知。
func advanceTrackedCWD(curDir string, args []string, homeDir string) (nextDir string, known bool) {
	target := ""
	endOpts := false
	for _, a := range args {
		t := cleanWord(a)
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
		return workspace.Canonical(homeDir), true
	}
	if target == "-" || strings.ContainsAny(target, "$%") {
		return "", false
	}
	expanded := expandShellHomePrefix(target, homeDir)
	if curDir == "" && !filepath.IsAbs(expanded) && !strings.HasPrefix(expanded, "~") {
		return "", false
	}
	return workspace.ExpandAndAbs(curDir, expanded), true
}

// extractPathTokensWithCWD 逐语句追踪 cd 后的当前工作目录并提取全部路径词元。
func extractPathTokensWithCWD(cmd, baseCWD, homeDir string) []trackedPathToken {
	var out []trackedPathToken
	curDir := baseCWD
	baseCanon := workspace.Canonical(baseCWD)
	unknownDir := false

	addTok := func(tok, dir string, changed, unknown bool) {
		clean := cleanWord(tok)
		if clean == "" {
			return
		}
		out = append(out, trackedPathToken{Token: clean, BaseDir: dir, DirChanged: changed, UnknownDir: unknown})
		if idx := strings.IndexByte(clean, '='); idx > 0 && idx+1 < len(clean) {
			val := strings.Trim(clean[idx+1:], `"'`)
			if val != "" {
				out = append(out, trackedPathToken{Token: val, BaseDir: dir, DirChanged: changed, UnknownDir: unknown})
			}
		}
	}

	for _, piece := range SplitPieces(cmd, DialectPOSIX) {
		for _, stage := range SplitPipeline(piece, DialectPOSIX) {
			words := SplitWords(stage, DialectPOSIX)
			prog, args := extractStageCommand(words)
			if isChangeDirCmd(prog) {
				prevDir := curDir
				prevUnknown := unknownDir
				nextDir, known := advanceTrackedCWD(curDir, args, homeDir)
				if !known {
					unknownDir = true
					curDir = ""
					// 未知目录目标（如 cd $VAR && ls）必须产出 UnknownDir 哨兵 token 触发读边界审批。
					out = append(out, trackedPathToken{Token: ".", BaseDir: "", DirChanged: true, UnknownDir: true})
				} else {
					unknownDir = false
					curDir = nextDir
				}
				changed := unknownDir || (baseCanon != "" && curDir != "" && !workspace.WithinOrIs(baseCanon, curDir))
				// 无参 cd（目标 $HOME）或 cd 软链目标本身必须送入读审批，防止 cd && ls / cd && rg 零审批检索 $HOME。
				if known && curDir != "" {
					addTok(curDir, curDir, changed, false)
				}
				prevChanged := prevUnknown || (baseCanon != "" && prevDir != "" && !workspace.WithinOrIs(baseCanon, prevDir))
				for _, a := range args {
					addTok(a, prevDir, prevChanged, prevUnknown)
				}
				continue
			}
			changed := unknownDir || (baseCanon != "" && curDir != "" && !workspace.WithinOrIs(baseCanon, curDir))
			for idx, w := range words {
				if idx == 0 {
					continue
				}
				addTok(w.Text, curDir, changed, unknownDir)
			}
		}
	}

	// 保留原始非结构化切词兜底，避免极端引号拼接遗漏密钥路径。
	raw := strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' ||
			r == '|' || r == ';' || r == '&' || r == '<' || r == '>' || r == '(' || r == ')'
	})
	for _, tok := range raw {
		addTok(tok, baseCWD, false, false)
	}
	return out
}

func isPSEncodedFlag(flag string) bool {
	if !strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "/") {
		return false
	}
	f := flag[1:]
	return f == "e" || f == "ec" || f == "enc" || (strings.HasPrefix("encodedcommand", f) && len(f) >= 2)
}

func isPSCommandFlag(flag string) bool {
	if !strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "/") {
		return false
	}
	f := flag[1:]
	return f == "c" || (strings.HasPrefix("command", f) && len(f) >= 2)
}

func unwrapPowerShellArgs(rest []ShellWord) []string {
	var positional []ShellWord
	for j := 0; j < len(rest); j++ {
		raw := cleanWord(rest[j].Text)
		low := strings.ToLower(raw)
		if colon := strings.IndexByte(low, ':'); colon > 1 && (strings.HasPrefix(low, "-") || strings.HasPrefix(low, "/")) {
			flagPart, valPart := low[:colon], raw[colon+1:]
			if isPSEncodedFlag(flagPart) {
				if decoded, ok := DecodePowerShellEncodedCommand(valPart); ok && decoded != "" {
					return []string{decoded}
				}
				return nil
			}
			if isPSCommandFlag(flagPart) {
				tail := strings.TrimSpace(valPart)
				if j+1 < len(rest) {
					tail = strings.TrimSpace(tail + " " + joinUnquotedScript(rest[j+1:]))
				}
				if tail != "" {
					return []string{tail}
				}
				return nil
			}
			continue
		}
		if isPSEncodedFlag(low) && j+1 < len(rest) {
			if decoded, ok := DecodePowerShellEncodedCommand(rest[j+1].Text); ok && decoded != "" {
				return []string{decoded}
			}
			return nil
		}
		if isPSCommandFlag(low) && j+1 < len(rest) {
			return []string{joinUnquotedScript(rest[j+1:])}
		}
		if low == "-f" || low == "-file" || low == "/f" || low == "/file" {
			return nil
		}
		if isPSValueFlag(low) && j+1 < len(rest) {
			j++
			continue
		}
		if strings.HasPrefix(low, "-") || strings.HasPrefix(low, "/") {
			continue
		}
		positional = rest[j:]
		break
	}
	if script := joinUnquotedScript(positional); script != "" {
		return []string{script}
	}
	return nil
}

func isPSValueFlag(low string) bool {
	if !strings.HasPrefix(low, "-") && !strings.HasPrefix(low, "/") {
		return false
	}
	f := low[1:]
	switch f {
	case "ep", "w", "of", "if", "v", "wd":
		return true
	}
	for _, full := range []string{
		"executionpolicy", "windowstyle", "outputformat", "inputformat",
		"version", "workingdirectory", "configurationname", "custompipename", "settingsfile",
	} {
		if len(f) >= 2 && strings.HasPrefix(full, f) {
			return true
		}
	}
	return false
}
