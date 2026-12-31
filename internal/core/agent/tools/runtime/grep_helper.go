// grep_helper.go 提供 grep/glob 工具复用的纯 Go Git 忽略探测与仓库清单遍历、正则回退编译与 ripgrep 参数/JSON 解析辅助。
package runtime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// GitRunFunc 保留只读 Git 命令执行器签名（当前忽略探测与文件清单遍历默认走纯 Go，零外部进程）。
type GitRunFunc func(ctx context.Context, dir string, args ...string) (string, error)

// IsGitIgnoredPath 纯 Go 判定显式指定的目录或文件是否命中仓库 .gitignore / .git/info/exclude 规则。
func IsGitIgnoredPath(_ context.Context, target string, _ GitRunFunc) bool {
	ignored, inRepo := MatchGitIgnorePath(target)
	return inRepo && ignored
}

// ListGitSearchFiles 在 Git 仓库目录内以纯 Go 遍历列出遵循 .gitignore 的绝对文件路径（零 git 子进程）。
func ListGitSearchFiles(ctx context.Context, root string, _ GitRunFunc) ([]string, bool) {
	return WalkGitSearchFiles(ctx, root)
}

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

// RipgrepArgsSpec 描述单次 rg 搜索的筛选、分页与失败重试选项。
type RipgrepArgsSpec struct {
	Pattern         string
	Root            string
	Glob            string
	OutputMode      string
	FileType        string
	CaseInsensitive bool
	Multiline       bool
	Limit           int
	Offset          int
	FixedStrings    bool
	NoIgnore        bool
	SingleThread    bool
}

// BuildRipgrepArgs 生成不读取用户配置的 rg 参数，模式与路径始终置于选项分隔符之后。
func BuildRipgrepArgs(spec RipgrepArgsSpec) []string {
	args := []string{"--no-config", "--crlf", "--no-heading", "--color", "never"}
	switch spec.OutputMode {
	case "files_with_matches":
		args = append(args, "--files-with-matches")
	case "count":
		args = append(args, "--count", "--with-filename")
	default:
		args = append(args, "--json")
		if spec.Offset == 0 && spec.Limit > 0 {
			args = append(args, "--max-count", strconv.Itoa(spec.Limit))
		}
	}
	if spec.CaseInsensitive {
		args = append(args, "-i")
	}
	if spec.Multiline {
		args = append(args, "-U", "--multiline-dotall")
	}
	if spec.FileType != "" {
		args = append(args, "--type", spec.FileType)
	}
	if spec.FixedStrings {
		args = append(args, "--fixed-strings")
	}
	if spec.NoIgnore {
		args = append(args, "--no-ignore")
	}
	if spec.SingleThread {
		args = append(args, "-j", "1")
	}
	if strings.TrimSpace(spec.Glob) != "" {
		args = append(args, "--glob", spec.Glob)
	}
	// 显式分页时固定遍历顺序，避免并行输出让相邻两页重复或漏项。
	if spec.Offset > 0 || spec.Limit < 200 {
		args = append(args, "--sort", "path")
	}
	return append(args, "--glob", "!.git", "--", spec.Pattern, spec.Root)
}

// ParseRipgrepJSONMatch 解析 rg --json 的单行 match 事件，返回绝对路径、行号、行文本与命中字节区间。
func ParseRipgrepJSONMatch(raw, root string) (absPath string, lineNo int, lineText string, spans [][2]int, ok bool) {
	var ev struct {
		Type string `json:"type"`
		Data struct {
			Path struct {
				Text string `json:"text"`
			} `json:"path"`
			LineNumber int `json:"line_number"`
			Lines      struct {
				Text  string `json:"text"`
				Bytes []byte `json:"bytes"`
			} `json:"lines"`
			Submatches []struct {
				Start int `json:"start"`
				End   int `json:"end"`
			} `json:"submatches"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(raw), &ev) != nil || ev.Type != "match" {
		return "", 0, "", nil, false
	}
	abs := ev.Data.Path.Text
	// rg 用 bytes 字段表示非 UTF-8 路径，不能把缺失的 text 当作已获批的根目录。
	if abs == "" {
		return "", 0, "", nil, false
	}
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	rawLine := ev.Data.Lines.Text
	if rawLine == "" && len(ev.Data.Lines.Bytes) > 0 {
		rawLine = strings.ToValidUTF8(string(ev.Data.Lines.Bytes), "\uFFFD")
	}
	lineText = strings.TrimRight(rawLine, "\r\n")
	spans = make([][2]int, 0, len(ev.Data.Submatches))
	for _, sm := range ev.Data.Submatches {
		spans = append(spans, [2]int{sm.Start, sm.End})
	}
	return abs, ev.Data.LineNumber, lineText, spans, true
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
