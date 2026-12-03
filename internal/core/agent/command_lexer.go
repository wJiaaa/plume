// command_lexer.go 提供单行 shell 命令的分段切词、引号外重定向独立拆词与复制目标选项解析，供写目标审查复用。
package agent

import "strings"

type shellWord struct {
	text   string
	quoted bool
}

func extractTargetDirOption(opt string, args []string, idx int) (string, bool) {
	lower := strings.ToLower(opt)
	if lower == "--target-directory" {
		if idx+1 < len(args) {
			return cleanCommandWord(args[idx+1]), true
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
				return cleanCommandWord(args[idx+1]), true
			}
		}
	}
	return "", false
}

func isSafeCopyOutFlag(opt string) bool {
	if len(opt) < 2 || strings.HasPrefix(opt, "--") {
		return false
	}
	for i := 1; i < len(opt); i++ {
		switch opt[i] {
		case 'a', 'f', 'i', 'L', 'n', 'p', 'P', 'r', 'R', 'v', 'H', 'c':
		default:
			return false
		}
	}
	return true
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
		// 保留重定向操作符 &> / &>> / >& / >|，不把单个 & 或 >| 的 | 当作命令分隔符切断。
		if ch == '&' {
			if (i+1 < len(cmd) && cmd[i+1] == '>') || (i > 0 && cmd[i-1] == '>') {
				cur.WriteByte(ch)
				continue
			}
		}
		if ch == '|' && i > 0 && cmd[i-1] == '>' {
			cur.WriteByte(ch)
			continue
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

func splitShellWords(piece string) []shellWord {
	var words []shellWord
	var cur strings.Builder
	var quote byte
	hasQuote := false
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, shellWord{text: cur.String(), quoted: hasQuote})
			cur.Reset()
		}
		hasQuote = false
	}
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
			hasQuote = true
			continue
		}
		// 仅识别 POSIX 反斜杠转义空白（\  与 \<tab>），保留 Windows 路径反斜杠分隔符且防含空格路径被切断绕过。
		if ch == '\\' && i+1 < len(piece) && (piece[i+1] == ' ' || piece[i+1] == '\t') {
			i++
			cur.WriteByte(piece[i])
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' {
			flush()
			continue
		}
		// 引号外遇到重定向操作符 > / >> / >| / >& / \d+> / &> 时独立切分，保证紧跟引号的路径（如 >"/tmp/a"）也被精确解析。
		if ch == '>' {
			prefix := ""
			if !hasQuote && cur.Len() > 0 && isRedirectLead(cur.String()) {
				prefix = cur.String()
				cur.Reset()
			} else {
				flush()
			}
			op := prefix + ">"
			if i+1 < len(piece) && (piece[i+1] == '>' || piece[i+1] == '&' || piece[i+1] == '|') {
				i++
				op += string(piece[i])
			}
			words = append(words, shellWord{text: op, quoted: false})
			continue
		}
		cur.WriteByte(ch)
	}
	flush()
	return words
}

func isRedirectLead(s string) bool {
	if s == "&" {
		return true
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

func cleanCommandWord(w string) string {
	return strings.TrimSpace(strings.Trim(w, `"'`+"`"))
}
