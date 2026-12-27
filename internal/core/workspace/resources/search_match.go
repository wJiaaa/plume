// search_match.go 实现虚拟资源（session://、artifact://、skill://、mcp:// 等）的内存通配与正则检索匹配。
package resources

import (
	"fmt"
	"iter"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// VirtualGrepOptions 控制内存虚拟资源正则检索的输出格式与预算上限。
type VirtualGrepOptions struct {
	OutputMode string
	Offset     int
	Multiline  bool
	MatchType  func(string) bool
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

// GrepPage 收集审批通过的命中，跳过的条目不占用内存与输出预算。
type GrepPage struct {
	Hits       []string
	Offset     int
	Limit      int
	CharBudget int
}

// Add 消费一条匹配结果，返回是否已达到当前页的条数或字符上限。
func (p *GrepPage) Add(entry string) bool {
	if p.Offset > 0 {
		p.Offset--
		return false
	}
	p.Hits = append(p.Hits, entry)
	p.CharBudget -= len(entry) + 1
	return len(p.Hits) >= p.Limit || p.CharBudget <= 0
}

// GrepVirtualFiles 在虚拟资源上按文件过滤，分页单位与本地搜索一致。
func GrepVirtualFiles(target SearchTarget, re, fileRe *regexp.Regexp, opts VirtualGrepOptions) []string {
	page := GrepPage{Offset: opts.Offset, Limit: opts.Limit, CharBudget: opts.CharBudget}
	if page.Limit <= 0 {
		page.Limit = 200
	}
	if page.CharBudget <= 0 {
		page.CharBudget = 12_000
	}
	for _, f := range target.Files {
		rel := strings.TrimLeft(filepath.ToSlash(f.RelPath), "/")
		if fileRe != nil && !fileRe.MatchString(rel) && !fileRe.MatchString(path.Base(rel)) && !fileRe.MatchString(f.URL) {
			continue
		}
		if opts.MatchType != nil && !opts.MatchType(rel) {
			continue
		}
		for entry := range GrepText(f.URL, f.Content, re, opts) {
			if page.Add(entry) {
				return page.Hits
			}
		}
	}
	return page.Hits
}

type textMatch struct {
	first, last int
	spans       [][2]int
}

// GrepText 逐条生成单份文本中的命中，本地文件和虚拟资源共用计数与上下文规则。
func GrepText(name, text string, re *regexp.Regexp, opts VirtualGrepOptions) iter.Seq[string] {
	return func(yield func(string) bool) {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		lines := splitLines(text)
		count, nextLine := 0, 0
		for match := range textMatches(text, lines, re, opts) {
			switch opts.OutputMode {
			case "files_with_matches":
				yield(name)
				return
			case "count":
				count++
				continue
			}
			if opts.Context > 0 {
				from := max(nextLine, match.first-opts.Context)
				nextLine = min(len(lines), match.last+opts.Context+1)
				for i := from; i < nextLine; i++ {
					sep := "-"
					if i >= match.first && i <= match.last {
						sep = ":"
					}
					line := lines[i]
					if r := []rune(line); len(r) > 300 {
						line = string(r[:300]) + "…"
					}
					if !yield(fmt.Sprintf("%s%s%d%s %s", name, sep, i+1, sep, line)) {
						return
					}
				}
				continue
			}
			line := strings.Join(lines[match.first:match.last+1], "\n")
			var entry string
			if opts.FormatLine != nil {
				entry = opts.FormatLine(name, match.first+1, line, match.spans)
			} else {
				entry = fmt.Sprintf("%s:%d: %s", name, match.first+1, line)
			}
			if !yield(entry) {
				return
			}
		}
		if count > 0 {
			yield(fmt.Sprintf("%s:%d", name, count))
		}
	}
}

func textMatches(text string, lines []string, re *regexp.Regexp, opts VirtualGrepOptions) iter.Seq[textMatch] {
	return func(yield func(textMatch) bool) {
		if opts.Multiline {
			yieldMultilineMatches(text, lines, re, yield)
			return
		}
		for i, line := range lines {
			if opts.OutputMode == "files_with_matches" || opts.OutputMode == "count" || opts.Context > 0 {
				if re.MatchString(line) && !yield(textMatch{first: i, last: i}) {
					return
				}
				continue
			}
			locs := re.FindAllStringIndex(line, -1)
			if len(locs) == 0 {
				continue
			}
			match := textMatch{first: i, last: i, spans: make([][2]int, len(locs))}
			for j, loc := range locs {
				match.spans[j] = [2]int{loc[0], loc[1]}
			}
			if !yield(match) {
				return
			}
		}
	}
}

// 匹配按字节索引升序返回，沿行起点单向推进，避免逐命中从头统计换行。
func yieldMultilineMatches(text string, lines []string, re *regexp.Regexp, yield func(textMatch) bool) {
	if len(lines) == 0 {
		return
	}
	first, start, base := 0, 0, 0
	var current textMatch
	for _, loc := range re.FindAllStringIndex(text, -1) {
		for first < len(lines) && start+len(lines[first]) < loc[0] {
			start += len(lines[first]) + 1
			first++
		}
		if first == len(lines) {
			break
		}
		end := loc[1]
		if end > loc[0] && text[end-1] == '\n' {
			end--
		}
		last := first + strings.Count(text[loc[0]:end], "\n")
		if len(current.spans) > 0 && first > current.last {
			if !yield(current) {
				return
			}
			current = textMatch{}
		}
		if len(current.spans) == 0 {
			current.first = first
			base = start
		}
		current.last = last
		current.spans = append(current.spans, [2]int{loc[0] - base, end - base})
	}
	if len(current.spans) > 0 {
		yield(current)
	}
}
