// grep_helper.go 提供 grep 工具复用的 Git 忽略探测、git ls-files 候选清单、正则回退编译与 ripgrep 参数/JSON 解析辅助。
package runtime

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitRunFunc 抽象隔离只读 Git 命令执行器（生产路径由 tools 包注入 gitutil.RunSafeReadLimited）。
type GitRunFunc func(ctx context.Context, dir string, args ...string) (string, error)

// IsGitIgnoredPath 使用 git check-ignore -q 判定显式指定的目录或文件是否命中仓库 .gitignore 规则。
func IsGitIgnoredPath(ctx context.Context, target string, runGit GitRunFunc) bool {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		return false
	}
	info, err := os.Stat(trimmed)
	if err != nil {
		return false
	}
	gctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	execFn := runGit
	if execFn == nil {
		execFn = runGitReadFallback
	}
	parent := filepath.Dir(trimmed)
	base := filepath.Base(trimmed)
	if parent != "" && parent != trimmed && base != "" && base != "." {
		if _, err := execFn(gctx, parent, "check-ignore", "-q", "--", base); err == nil {
			return true
		}
	}
	if info.IsDir() {
		if _, err := execFn(gctx, trimmed, "check-ignore", "-q", "--", "."); err == nil {
			return true
		}
	}
	return false
}

// ListGitSearchFiles 在 Git 仓库目录内按 git ls-files -co --exclude-standard 列出所有应检索的绝对文件路径。
func ListGitSearchFiles(ctx context.Context, root string, runGit GitRunFunc) ([]string, bool) {
	if strings.TrimSpace(root) == "" {
		return nil, false
	}
	gctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	execFn := runGit
	if execFn == nil {
		execFn = runGitReadFallback
	}
	out, err := execFn(gctx, root,
		"-c", "core.fsmonitor=false",
		"-c", "core.untrackedCache=false",
		"ls-files", "-co", "--exclude-standard", "-z",
	)
	if err != nil {
		return nil, false
	}
	var files []string
	for _, raw := range strings.Split(out, "\x00") {
		if raw == "" {
			continue
		}
		files = append(files, filepath.Join(root, filepath.FromSlash(raw)))
	}
	return files, true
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

// BuildRipgrepArgs 构造 ripgrep 命令行参数；当显式搜索被 .gitignore 忽略路径时自动追加 --no-ignore。
func BuildRipgrepArgs(pattern, root, glob string, caseInsensitive, filesOnly, fixedStrings, noIgnore bool, limit int) []string {
	rgArgs := []string{"--no-config", "--crlf", "--no-heading", "--color", "never"}
	if filesOnly {
		rgArgs = append(rgArgs, "--files-with-matches")
	} else {
		rgArgs = append(rgArgs, "--json", "--max-count", strconv.Itoa(limit))
	}
	if caseInsensitive {
		rgArgs = append(rgArgs, "-i")
	}
	if fixedStrings {
		rgArgs = append(rgArgs, "--fixed-strings")
	}
	if noIgnore {
		rgArgs = append(rgArgs, "--no-ignore")
	}
	if strings.TrimSpace(glob) != "" {
		rgArgs = append(rgArgs, "--glob", glob)
	}
	return append(rgArgs, "--glob", "!.git", "--", pattern, root)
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
				Text string `json:"text"`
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
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	lineText = strings.TrimRight(ev.Data.Lines.Text, "\r\n")
	spans = make([][2]int, 0, len(ev.Data.Submatches))
	for _, sm := range ev.Data.Submatches {
		spans = append(spans, [2]int{sm.Start, sm.End})
	}
	return abs, ev.Data.LineNumber, lineText, spans, true
}

func runGitReadFallback(ctx context.Context, dir string, args ...string) (string, error) {
	fullArgs := append([]string{
		"--no-pager",
		"-c", "core.quotepath=false",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "protocol.ext.allow=never",
	}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "LANG=C")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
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
