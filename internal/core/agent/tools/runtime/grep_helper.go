// grep_helper.go 提供 grep/glob/edit 工具复用的正则回退编译、通配符转正则、目录折叠格式化与转义还原辅助。
package runtime

import (
	"path/filepath"
	"regexp"
	"strings"
)

// CompileGrepRegexp 编译 grep 正则表达式；语法非法时自动降级为 QuoteMeta 原文匹配并标记 usedLiteral=true。
func CompileGrepRegexp(pattern string, caseInsensitive bool) (*regexp.Regexp, bool) {
	pat := pattern
	if caseInsensitive {
		pat = "(?i)" + pat
	}
	if re, err := regexp.Compile(pat); err == nil {
		return re, false
	}
	lit := regexp.QuoteMeta(pattern)
	if caseInsensitive {
		lit = "(?i)" + lit
	}
	return regexp.MustCompile(lit), true
}

// GlobToRegexp 将通配模式（支持 *、?、**、{a,b}、[abc]、[!x]）编译为正则表达式。
func GlobToRegexp(pattern string) (*regexp.Regexp, error) {
	pat := filepath.ToSlash(strings.TrimSpace(pattern))
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pat); i++ {
		switch pat[i] {
		case '*':
			if i+1 < len(pat) && pat[i+1] == '*' {
				if i+2 < len(pat) && pat[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 2
				} else {
					b.WriteString(".*")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '{':
			end := strings.IndexByte(pat[i+1:], '}')
			if end > 0 {
				alts := strings.Split(pat[i+1:i+1+end], ",")
				b.WriteString("(?:")
				for k, alt := range alts {
					if k > 0 {
						b.WriteByte('|')
					}
					b.WriteString(regexp.QuoteMeta(alt))
				}
				b.WriteByte(')')
				i += end + 1
			} else {
				b.WriteString(regexp.QuoteMeta("{"))
			}
		case '[':
			end := strings.IndexByte(pat[i+1:], ']')
			if end > 0 {
				cls := pat[i+1 : i+1+end]
				if strings.HasPrefix(cls, "!") {
					cls = "^" + cls[1:]
				}
				b.WriteString("[" + cls + "]")
				i += end + 1
			} else {
				b.WriteString(regexp.QuoteMeta("["))
			}
		default:
			b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// FormatGlobByDirectory 对同目录 ≥2 个文件折叠为 dir/\n  file1\n  file2，单文件目录保留完整路径 dir/file。
func FormatGlobByDirectory(paths []string) string {
	dirCounts := map[string]int{}
	for _, p := range paths {
		d := filepath.ToSlash(filepath.Dir(p))
		if d != "." && d != "/" {
			dirCounts[d]++
		}
	}
	var lines []string
	emittedDir := map[string]bool{}
	for _, p := range paths {
		d := filepath.ToSlash(filepath.Dir(p))
		if d == "." || d == "/" || dirCounts[d] < 2 {
			lines = append(lines, p)
			continue
		}
		if emittedDir[d] {
			continue
		}
		emittedDir[d] = true
		lines = append(lines, d+"/")
		for _, q := range paths {
			if filepath.ToSlash(filepath.Dir(q)) == d {
				lines = append(lines, "  "+filepath.Base(q))
			}
		}
	}
	return strings.Join(lines, "\n")
}

// UnescapeReplacementBasic 在 edit 第 4 级转义定位命中时同步还原 new_string：
// 若 old_string 含 \" 或 \'（整段双重转义），交由全量还原器；否则仅还原引号外结构性 \n/\t/\r/\\，保护源码字符串字面量。
func UnescapeReplacementBasic(oldStr, newStr string, fullUnescape func(string) string) string {
	if !strings.Contains(newStr, `\`) {
		return newStr
	}
	if strings.Contains(oldStr, `\"`) || strings.Contains(oldStr, `\'`) {
		if fullUnescape != nil {
			return fullUnescape(newStr)
		}
		return newStr
	}
	var b strings.Builder
	b.Grow(len(newStr))
	var quote byte
	for i := 0; i < len(newStr); i++ {
		ch := newStr[i]
		if quote != 0 {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < len(newStr) && quote != '`' {
				i++
				b.WriteByte(newStr[i])
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if (ch == '"' || ch == '`' || (ch == '\'' && !isWordByteBefore(newStr, i))) && hasClosingQuote(newStr, i+1, ch) {
			quote = ch
			b.WriteByte(ch)
			continue
		}
		if ch == '\\' && i+1 < len(newStr) {
			switch newStr[i+1] {
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case 't':
				b.WriteByte('\t')
				i++
				continue
			case 'r':
				b.WriteByte('\r')
				i++
				continue
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			}
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func isWordByteBefore(s string, idx int) bool {
	if idx <= 0 {
		return false
	}
	c := s[idx-1]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func hasClosingQuote(s string, from int, q byte) bool {
	for i := from; i < len(s); i++ {
		if s[i] == '\\' && q != '`' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == q {
			return true
		}
	}
	return false
}
