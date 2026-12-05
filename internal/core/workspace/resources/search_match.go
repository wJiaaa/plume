// search_match.go 实现虚拟资源（session://、artifact://、skill://、mcp:// 等）的内存通配与正则检索匹配。
package resources

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// VirtualGrepOptions 控制内存虚拟资源正则检索的输出格式与预算上限。
type VirtualGrepOptions struct {
	FilesOnly  bool
	Context    int
	Limit      int
	CharBudget int
	FormatLine func(displayPath string, lineNo int, line string, spans [][2]int) string
}

// MatchVirtualGlob 按已编译的 glob 正则过滤虚拟资源列表，返回排序并截断后的规范 URI 列表与总命中数。
func MatchVirtualGlob(target SearchTarget, re *regexp.Regexp, pattern string, limit int) ([]string, int) {
	hasSlash := strings.Contains(pattern, "/")
	var matched []string
	for _, f := range target.Files {
		rel := strings.TrimLeft(filepath.ToSlash(f.RelPath), "/")
		base := path.Base(rel)
		if re.MatchString(rel) || (!hasSlash && re.MatchString(base)) || re.MatchString(f.URL) {
			matched = append(matched, f.URL)
		}
	}
	sort.Strings(matched)
	total := len(matched)
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, total
}

// GrepVirtualFiles 在虚拟资源内容上执行正则检索，支持 files_only、context 上下文行与字符预算上限。
func GrepVirtualFiles(target SearchTarget, re *regexp.Regexp, fileRe *regexp.Regexp, opts VirtualGrepOptions) []string {
	if opts.Limit <= 0 {
		opts.Limit = 200
	}
	if opts.CharBudget <= 0 {
		opts.CharBudget = 12_000
	}
	var hits []string
	totalChars := 0
	for _, f := range target.Files {
		rel := strings.TrimLeft(filepath.ToSlash(f.RelPath), "/")
		if fileRe != nil && !fileRe.MatchString(rel) && !fileRe.MatchString(path.Base(rel)) && !fileRe.MatchString(f.URL) {
			continue
		}
		lines := splitLines(f.Content)
		emittedLine := map[int]bool{}
		for idx, line := range lines {
			locs := re.FindAllStringIndex(line, -1)
			if len(locs) == 0 {
				continue
			}
			if opts.FilesOnly {
				hits = append(hits, f.URL)
				totalChars += len(f.URL) + 1
				break
			}
			if opts.Context > 0 {
				from := max(0, idx-opts.Context)
				to := min(len(lines)-1, idx+opts.Context)
				for k := from; k <= to; k++ {
					if emittedLine[k] {
						continue
					}
					emittedLine[k] = true
					sep := "-"
					if k == idx {
						sep = ":"
					}
					txt := lines[k]
					if r := []rune(txt); len(r) > 300 {
						txt = string(r[:300]) + "…"
					}
					entry := fmt.Sprintf("%s%s%d%s %s", f.URL, sep, k+1, sep, txt)
					hits = append(hits, entry)
					totalChars += len(entry) + 1
				}
			} else {
				spans := make([][2]int, 0, len(locs))
				for _, l := range locs {
					spans = append(spans, [2]int{l[0], l[1]})
				}
				var entry string
				if opts.FormatLine != nil {
					entry = opts.FormatLine(f.URL, idx+1, line, spans)
				} else {
					entry = fmt.Sprintf("%s:%d: %s", f.URL, idx+1, line)
				}
				hits = append(hits, entry)
				totalChars += len(entry) + 1
			}
			if len(hits) >= opts.Limit || totalChars >= opts.CharBudget {
				return hits
			}
		}
		if len(hits) >= opts.Limit || totalChars >= opts.CharBudget {
			return hits
		}
	}
	return hits
}
