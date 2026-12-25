// shell_split.go 实现 POSIX 与 PowerShell 双语法命令行分段/切词与命令替换提取。
package approval

import (
	"path/filepath"
	"strconv"
	"strings"
)

// ShellWord 表示切分后的单个词元及其是否被引号包裹。
type ShellWord struct {
	Text   string
	Quoted bool
}

// SplitPieces 按引号与方言感知规则将命令行按 ;、\n、&&、||、& 拆成独立语句（保留 | 以便管道分析）。
func SplitPieces(cmd string, dialect Dialect) []string {
	var pieces []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if quote != 0 {
			if dialect == DialectPOSIX && ch == '\\' && quote == '"' && i+1 < len(cmd) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			if dialect == DialectPowerShell && ch == '`' && quote == '"' && i+1 < len(cmd) {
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
		if dialect == DialectPOSIX && ch == '$' && i+1 < len(cmd) && cmd[i+1] == '\'' {
			end := skipANSICQuote(cmd, i)
			cur.WriteString(cmd[i : end+1])
			i = end
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if (dialect == DialectPOSIX && ch == '\\') || (dialect == DialectPowerShell && ch == '`') {
			if i+1 < len(cmd) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(cmd[i])
				continue
			}
		}
		// 保留重定向操作符 &> / &>> / >& / >|。
		if ch == '&' && ((i+1 < len(cmd) && cmd[i+1] == '>') || (i > 0 && cmd[i-1] == '>')) {
			cur.WriteByte(ch)
			continue
		}
		if ch == '|' && i > 0 && cmd[i-1] == '>' {
			cur.WriteByte(ch)
			continue
		}
		if (ch == '|' && i+1 < len(cmd) && cmd[i+1] == '|') || (ch == '&' && i+1 < len(cmd) && cmd[i+1] == '&') {
			if s := strings.TrimSpace(cur.String()); s != "" {
				pieces = append(pieces, s)
			}
			cur.Reset()
			i++
			continue
		}
		if ch == ';' || ch == '\n' || ch == '&' {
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

// SplitPipeline 将单条语句按引号外未转义的 | 切分为管道阶段，并保留 >| 重定向。
func SplitPipeline(stmt string, dialect Dialect) []string {
	var stages []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(stmt); i++ {
		ch := stmt[i]
		if quote != 0 {
			if ((dialect == DialectPOSIX && ch == '\\') || (dialect == DialectPowerShell && ch == '`')) && quote == '"' && i+1 < len(stmt) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(stmt[i])
				continue
			}
			if ch == quote {
				quote = 0
			}
			cur.WriteByte(ch)
			continue
		}
		if dialect == DialectPOSIX && ch == '$' && i+1 < len(stmt) && stmt[i+1] == '\'' {
			end := skipANSICQuote(stmt, i)
			cur.WriteString(stmt[i : end+1])
			i = end
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			cur.WriteByte(ch)
			continue
		}
		if (dialect == DialectPOSIX && ch == '\\') || (dialect == DialectPowerShell && ch == '`') {
			if i+1 < len(stmt) {
				cur.WriteByte(ch)
				i++
				cur.WriteByte(stmt[i])
				continue
			}
		}
		if ch == '|' && !(i > 0 && stmt[i-1] == '>') {
			if s := strings.TrimSpace(cur.String()); s != "" {
				stages = append(stages, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		stages = append(stages, s)
	}
	return stages
}

// extractStageSegmentContaining 提取单行命令中包含偏移 pos 的引号外最小命令/管道阶段片段。
func extractStageSegmentContaining(line string, pos int) string {
	start, end := 0, len(line)
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		next, quoted := stepPOSIXQuoteState(line, i, &inSingle, &inDouble)
		if quoted {
			i = next
			continue
		}
		ch := line[i]
		isSep := ch == ';' || ch == '|' || ch == '&'
		if ch == '&' && ((i+1 < len(line) && line[i+1] == '>') || (i > 0 && line[i-1] == '>')) {
			isSep = false
		}
		if ch == '|' && i > 0 && line[i-1] == '>' {
			isSep = false
		}
		if isSep {
			if i < pos {
				start = i + 1
			} else if i > pos {
				end = i
				break
			}
		}
	}
	return strings.TrimSpace(line[start:end])
}

// SplitWords 按指定方言将单段命令拆分为词元列表，独立拆出引号外重定向符号。
func SplitWords(piece string, dialect Dialect) []ShellWord {
	var words []ShellWord
	var cur strings.Builder
	var quote byte
	hasQuote := false
	subParenDepth := 0
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, ShellWord{Text: cur.String(), Quoted: hasQuote})
			cur.Reset()
		}
		hasQuote = false
	}
	for i := 0; i < len(piece); i++ {
		ch := piece[i]
		if quote != 0 {
			if dialect == DialectPOSIX && ch == '\\' && quote == '"' && i+1 < len(piece) {
				next := piece[i+1]
				// POSIX 双引号内反斜杠仅转义 $、`、"、\、\n，其余（如 \'）保留字面反斜杠以免破坏内层单引号转义序列。
				if next == '$' || next == '`' || next == '"' || next == '\\' || next == '\n' {
					i++
					cur.WriteByte(next)
					continue
				}
			}
			if dialect == DialectPowerShell && ch == '`' && quote == '"' && i+1 < len(piece) {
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
		if dialect == DialectPOSIX && ch == '$' && i+1 < len(piece) && piece[i+1] == '\'' {
			hasQuote = true
			i += 2
			for i < len(piece) && piece[i] != '\'' {
				if piece[i] == '\\' && i+1 < len(piece) {
					decoded, nextIdx := decodeANSICEscape(piece, i)
					cur.WriteString(decoded)
					i = nextIdx
					continue
				}
				cur.WriteByte(piece[i])
				i++
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			hasQuote = true
			continue
		}
		if dialect == DialectPOSIX && ch == '\\' && i+1 < len(piece) {
			i++
			cur.WriteByte(piece[i])
			continue
		}
		if dialect == DialectPowerShell && ch == '`' && i+1 < len(piece) {
			i++
			cur.WriteByte(piece[i])
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			flush()
			continue
		}
		if dialect == DialectPOSIX && ch == '(' {
			if subParenDepth > 0 || (i > 0 && (piece[i-1] == '$' || piece[i-1] == '<' || piece[i-1] == '>')) {
				subParenDepth++
			}
			cur.WriteByte(ch)
			continue
		}
		if dialect == DialectPOSIX && ch == ')' {
			if subParenDepth > 0 {
				subParenDepth--
				cur.WriteByte(ch)
				continue
			}
			// POSIX 引号外且非命令替换内的 `)` 是独立元字符，拆开以防 `"a")FOO="1"` 或 `a)'sudo'` 粘连绕过。
			flush()
			words = append(words, ShellWord{Text: ")", Quoted: false})
			continue
		}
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
			words = append(words, ShellWord{Text: op, Quoted: false})
			continue
		}
		cur.WriteByte(ch)
	}
	flush()
	return words
}

func normalizeProgName(raw string) string {
	clean := strings.TrimLeft(cleanWord(raw), "({&")
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(clean, `\`, "/")))
	return strings.TrimSuffix(base, ".exe")
}

func joinWords(words []ShellWord) string {
	parts := make([]string, 0, len(words))
	for _, w := range words {
		if w.Quoted {
			parts = append(parts, `"`+w.Text+`"`)
		} else {
			parts = append(parts, w.Text)
		}
	}
	return strings.Join(parts, " ")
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

func cleanWord(w string) string {
	return strings.TrimSpace(strings.Trim(w, `"'`+"`"))
}

// decodeANSICEscape 完整解码 POSIX $'...' 中的 \xHH、\0-\377 八进制、\uHHHH、\UHHHHHHHH、\cX 与标准转义。
func decodeANSICEscape(s string, slashIdx int) (string, int) {
	if slashIdx+1 >= len(s) {
		return `\`, slashIdx + 1
	}
	ch := s[slashIdx+1]
	switch ch {
	case 'a':
		return "\a", slashIdx + 2
	case 'b':
		return "\b", slashIdx + 2
	case 'e', 'E':
		return "\x1b", slashIdx + 2
	case 'f':
		return "\f", slashIdx + 2
	case 'n':
		return "\n", slashIdx + 2
	case 'r':
		return "\r", slashIdx + 2
	case 't':
		return "\t", slashIdx + 2
	case 'v':
		return "\v", slashIdx + 2
	case '\\', '\'', '"', '?':
		return string(ch), slashIdx + 2
	case 'c':
		if slashIdx+2 < len(s) {
			return string(byte(s[slashIdx+2] & 0x1f)), slashIdx + 3
		}
		return "", slashIdx + 2
	case 'x':
		end := slashIdx + 2
		for end < len(s) && end < slashIdx+4 && isHexByte(s[end]) {
			end++
		}
		if end > slashIdx+2 {
			if v, err := strconv.ParseUint(s[slashIdx+2:end], 16, 8); err == nil {
				return string([]byte{byte(v)}), end
			}
		}
		return "x", slashIdx + 2
	case 'u', 'U':
		maxDigits := 4
		if ch == 'U' {
			maxDigits = 8
		}
		end := slashIdx + 2
		for end < len(s) && end < slashIdx+2+maxDigits && isHexByte(s[end]) {
			end++
		}
		if end > slashIdx+2 {
			if v, err := strconv.ParseUint(s[slashIdx+2:end], 16, 32); err == nil {
				return string(rune(v)), end
			}
		}
		return string(ch), slashIdx + 2
	default:
		if ch >= '0' && ch <= '7' {
			end := slashIdx + 1
			for end < len(s) && end < slashIdx+4 && s[end] >= '0' && s[end] <= '7' {
				end++
			}
			if v, err := strconv.ParseUint(s[slashIdx+1:end], 8, 16); err == nil {
				return string([]byte{byte(v & 0xff)}), end
			}
		}
		return string(ch), slashIdx + 2
	}
}

func isHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}
