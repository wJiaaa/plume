// tool_grep_modes.go 统一检索参数、逐文件汇总、分页预算与超时部分结果的展示。
package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"plume/internal/core/agent"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/locales"
)

func (args *grepArgs) normalize() error {
	switch args.OutputMode {
	case "":
		args.OutputMode = "content"
		if args.FilesOnly {
			args.OutputMode = "files_with_matches"
		}
	case "content", "files_with_matches", "count":
	default:
		return fmt.Errorf("output_mode 必须是 content、files_with_matches 或 count")
	}
	if args.Offset < 0 {
		return fmt.Errorf("offset 必须大于或等于 0")
	}
	if args.Limit <= 0 || args.Limit > grepDefaultLimit {
		args.Limit = grepDefaultLimit
	}
	args.Context = max(0, min(10, args.Context))
	args.FileType = strings.TrimSpace(args.FileType)
	return nil
}

func (s grepSearch) page() resources.GrepPage {
	return resources.GrepPage{Offset: s.args.Offset, Limit: s.args.Limit, CharBudget: grepCharBudget(s.tc)}
}

// count 使用最后一个冒号分隔路径与数字，保留 Windows 盘符及文件名中的冒号。
func (s grepSearch) ripgrepEntry(ctx context.Context, line string) (string, bool) {
	if !utf8.ValidString(line) {
		line = strings.ToValidUTF8(line, "\uFFFD")
	}
	var abs, text, count string
	var lineNo int
	var spans [][2]int
	switch s.args.OutputMode {
	case "count", "files_with_matches":
		if s.args.OutputMode == "count" {
			idx := strings.LastIndexByte(line, ':')
			if idx < 1 {
				return "", false
			}
			n, err := strconv.Atoi(line[idx+1:])
			if err != nil || n <= 0 {
				return "", false
			}
			count = line[idx:]
			line = line[:idx]
		}
		abs = workspace.ExpandAndAbs(s.root, line)
	default:
		var ok bool
		abs, lineNo, text, spans, ok = toolsruntime.ParseRipgrepJSONMatch(line, s.root)
		if !ok {
			return "", false
		}
	}
	// rg 的显式文件和正向 glob 会覆盖 --type，常用类型需与 Go 路径再做一次交集。
	if _, known := grepTypeExtensions[s.args.FileType]; known && !s.args.matchesType(abs) {
		return "", false
	}
	if !authorizeGrepFileHit(ctx, s.tc, s.root, abs, s.approved) {
		return "", false
	}
	name := s.display(abs)
	if s.args.OutputMode == "content" {
		return formatGrepLineWithWindows(name, lineNo, text, spans), true
	}
	return name + count, true
}

// shortcut: 纯 Go 只维护常用 rg 类型，未列出的类型按同名扩展名筛选，有需求时再补充别名。
var grepTypeExtensions = map[string][]string{
	"go":   {".go"},
	"ts":   {".cts", ".mts", ".ts", ".tsx"},
	"py":   {".py", ".pyi"},
	"rust": {".rs"},
	"js":   {".cjs", ".js", ".jsx", ".mjs", ".vue"},
	"md":   {".markdown", ".md", ".mdown", ".mdwn", ".mdx", ".mkd", ".mkdn"},
	"yaml": {".yml", ".yaml"},
}

func (args grepArgs) matchesType(path string) bool {
	if args.FileType == "" {
		return true
	}
	ext := filepath.Ext(path)
	if exts, ok := grepTypeExtensions[args.FileType]; ok {
		return slices.Contains(exts, ext)
	}
	return ext == "."+args.FileType
}

func goGrepOptions(tc *agent.ToolContext, args grepArgs) (*regexp.Regexp, *regexp.Regexp, resources.VirtualGrepOptions, bool) {
	re, literal := toolsruntime.CompileGrepRegexp(args.Pattern, args.CaseInsensitive)
	if args.Multiline && !literal {
		re = regexp.MustCompile("(?ms)" + re.String())
	}
	var fileRe *regexp.Regexp
	if strings.TrimSpace(args.Glob) != "" {
		fileRe, _ = toolsruntime.GlobToRegexp(args.Glob)
	}
	opts := resources.VirtualGrepOptions{
		OutputMode: args.OutputMode, Offset: args.Offset, Limit: args.Limit, Context: args.Context,
		Multiline: args.Multiline, MatchType: args.matchesType, CharBudget: grepCharBudget(tc), FormatLine: formatGrepLineWithWindows,
	}
	return re, fileRe, opts, literal
}

func finalizeGrepOutput(ctx context.Context, tc *agent.ToolContext, args grepArgs, result grepResult) agent.ToolOutput {
	n := len(result.hits)
	summary := locales.ToolSummaryGrepMatches(args.Pattern, n)
	if ctx.Err() != nil && !result.partialTimedOut {
		return agent.ToolOutput{Content: "搜索已中止。", IsError: true, Status: "stopped", Summary: summary}
	}
	var b strings.Builder
	if result.literal {
		b.WriteString("[提示] 正则语法无效，已自动按字面文本匹配。\n")
	}
	if n == 0 {
		b.WriteString("未找到匹配内容。")
	} else {
		b.WriteString(strings.Join(result.hits, "\n"))
	}
	out := b.String()
	if !utf8.ValidString(out) {
		out = strings.ToValidUTF8(out, "\uFFFD")
	}
	budget := grepCharBudget(tc)
	if len(out) > budget {
		out = trimUTF8Prefix(out, budget) + fmt.Sprintf("\n…（已达到 %d 字符上限，请缩小 path/glob 或提高 pattern 精度）", budget)
	}
	if args.Offset > 0 || n >= args.Limit || b.Len()+1 >= budget {
		out += fmt.Sprintf("\n[已跳过前 %d 条，显示 %d 条]", args.Offset, n)
	}
	if result.partialTimedOut {
		out += fmt.Sprintf("\n[搜索超时/中止，已返回前 %d 条部分结果；可缩小 path/glob/type 后重试]", n)
	}
	return agent.ToolOutput{Content: out, Summary: summary}
}
