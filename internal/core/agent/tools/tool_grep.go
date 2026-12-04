// tool_grep.go 实现全能 grep 检索工具：rg（PLUME_RIPGREP/随包/PATH）与纯 Go 兜底、坏正则自动原文重试、同行多命中 12 段窗口、files_only/context/case_insensitive 与密钥按文件二次审批。
package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

const (
	grepDefaultLimit      = 200
	grepMaxOutputChars    = 12_000
	grepLongLineThreshold = 2000
	grepWindowChars       = 400
	grepMaxSpansPerLine   = 12
)

type grepTool struct{}

func (grepTool) ReadOnly() bool { return true }

// Meta 返回 grep 文本正则检索工具的元数据。
func (grepTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "grep", Kind: prompt.ToolKindSearch, Plugin: "plume.tools", Builtin: true}
}

func (grepTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "grep",
		Description: "在文件或目录中用正则表达式搜索内容（优先 ripgrep，无 rg 回落纯 Go；坏正则自动原文重试；支持 case_insensitive、context、files_only、limit 与长行多命中窗口）。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern":          map[string]any{"type": "string", "description": "正则表达式（非法正则自动降级为原文匹配）"},
				"path":             map[string]any{"type": "string", "description": "文件或目录路径（默认当前工作目录，支持 scratch://）"},
				"glob":             map[string]any{"type": "string", "description": "可选文件名通配过滤，如 *.go"},
				"case_insensitive": map[string]any{"type": "boolean", "description": "忽略大小写"},
				"context":          map[string]any{"type": "integer", "description": "每条命中附带上下各 N 行上下文"},
				"files_only":       map[string]any{"type": "boolean", "description": "仅输出命中文件路径列表"},
				"limit":            map[string]any{"type": "integer", "description": "最多返回命中数（默认并上限 200）"},
				"description":      map[string]any{"type": "string", "description": "可选简短说明"},
			},
			"required": []string{"pattern"},
		},
	}
}

type grepArgs struct {
	Pattern         string `json:"pattern"`
	Path            string `json:"path"`
	Glob            string `json:"glob"`
	CaseInsensitive bool   `json:"case_insensitive"`
	Context         int    `json:"context"`
	FilesOnly       bool   `json:"files_only"`
	Limit           int    `json:"limit"`
}

func (grepTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizeSearchArgs(input)
	var args grepArgs
	if err := json.Unmarshal(rawInput, &args); err != nil || strings.TrimSpace(args.Pattern) == "" {
		return agent.ToolOutput{Content: "缺少 pattern 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("grep")}
	}
	if args.Limit <= 0 || args.Limit > grepDefaultLimit {
		args.Limit = grepDefaultLimit
	}
	if args.Context < 0 {
		args.Context = 0
	}
	if args.Context > 10 {
		args.Context = 10
	}

	resolvedArg, err := resolveScratchURI(tc, args.Path)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGrepPath()}
	}
	root, denied := checkReadApproval(ctx, tc, "grep", resolvedArg)
	if denied != nil {
		return *denied
	}
	info, err := os.Stat(root)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGrepPath()}
	}

	var hits []string
	var deniedFiles []string
	usedLiteralFallback := false

	if rgBin := findRipgrepBinary(); rgBin != "" && args.Context == 0 {
		rgHits, literal, ok := runRipgrepSearch(ctx, rgBin, tc, root, args, &deniedFiles)
		if ok {
			hits = rgHits
			usedLiteralFallback = literal
		} else {
			hits, usedLiteralFallback = runGoGrepSearch(ctx, tc, root, info, args, &deniedFiles)
		}
	} else {
		hits, usedLiteralFallback = runGoGrepSearch(ctx, tc, root, info, args, &deniedFiles)
	}

	if ctx.Err() != nil {
		return agent.ToolOutput{Content: "搜索已中止。", IsError: true, Status: "stopped", Summary: locales.ToolSummaryGrepMatches(args.Pattern, len(hits))}
	}
	var b strings.Builder
	if usedLiteralFallback {
		b.WriteString("[提示] 正则语法无效，已自动按字面文本匹配。\n")
	}
	if len(hits) == 0 {
		b.WriteString("未找到匹配内容。")
	} else {
		b.WriteString(strings.Join(hits, "\n"))
	}
	if len(deniedFiles) > 0 {
		fmt.Fprintf(&b, "\n[matches in %s are not shown]", strings.Join(deniedFiles, ", "))
	}
	out := b.String()
	// 注入 ArtifactStore 时交由上层 compaction.FreshView（>32KiB 自动落盘 artifact://），否则按 12k 字节安全 UTF-8 边界截断。
	if (tc == nil || tc.Artifacts == nil) && len(out) > grepMaxOutputChars {
		out = trimUTF8Prefix(out, grepMaxOutputChars) + "\n…（已达到 12000 字符上限，请缩小 path/glob 或提高 pattern 精度）"
	}
	return agent.ToolOutput{
		Content: out,
		Summary: locales.ToolSummaryGrepMatches(args.Pattern, len(hits)),
	}
}

func grepCharBudget(tc *agent.ToolContext) int {
	if tc != nil && tc.Artifacts != nil {
		return 256 * 1024
	}
	return grepMaxOutputChars
}

func runRipgrepSearch(ctx context.Context, rgBin string, tc *agent.ToolContext, root string, args grepArgs, deniedFiles *[]string) ([]string, bool, bool) {
	hits, ok, badRegex := execRipgrepOnce(ctx, rgBin, tc, root, args, false, deniedFiles)
	if ok {
		return hits, false, true
	}
	if badRegex {
		hits2, ok2, _ := execRipgrepOnce(ctx, rgBin, tc, root, args, true, deniedFiles)
		if ok2 {
			return hits2, true, true
		}
	}
	return nil, false, false
}

func execRipgrepOnce(ctx context.Context, rgBin string, tc *agent.ToolContext, root string, args grepArgs, fixedStrings bool, deniedFiles *[]string) ([]string, bool, bool) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()

	rgArgs := []string{"--no-config", "--crlf", "--no-heading", "--color", "never"}
	if args.FilesOnly {
		rgArgs = append(rgArgs, "--files-with-matches")
	} else {
		rgArgs = append(rgArgs, "--json", "--max-count", strconv.Itoa(args.Limit))
	}
	if args.CaseInsensitive {
		rgArgs = append(rgArgs, "-i")
	}
	if fixedStrings {
		rgArgs = append(rgArgs, "--fixed-strings")
	}
	if strings.TrimSpace(args.Glob) != "" {
		rgArgs = append(rgArgs, "--glob", args.Glob)
	}
	rgArgs = append(rgArgs, "--glob", "!.git", "--", args.Pattern, root)

	cmd := exec.CommandContext(rctx, rgBin, rgArgs...)
	stderr := &cappedBuffer{limit: 64 * 1024}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false, false
	}

	var hits []string
	totalChars := 0
	approvedCache := map[string]bool{}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if args.FilesOnly {
			abs := workspace.ExpandAndAbs(root, strings.TrimSpace(line))
			if skipGrepPath(tc, root, abs) || !authorizeGrepFileHit(ctx, tc, root, abs, approvedCache, deniedFiles) {
				continue
			}
			disp := filepath.ToSlash(workspace.DisplayPath(tc.Scope.CWD, abs))
			hits = append(hits, disp)
			totalChars += len(disp) + 1
		} else {
			formatted, abs, ok := parseRGJSONMatch(line, tc, root)
			if !ok {
				continue
			}
			if !authorizeGrepFileHit(ctx, tc, root, abs, approvedCache, deniedFiles) {
				continue
			}
			hits = append(hits, formatted)
			totalChars += len(formatted) + 1
		}
		if len(hits) >= args.Limit || totalChars >= grepCharBudget(tc) {
			cancel()
			break
		}
	}
	waitErr := cmd.Wait()
	if waitErr != nil && len(hits) == 0 {
		errTxt := strings.ToLower(stderr.String())
		if strings.Contains(errTxt, "regex parse error") || strings.Contains(errTxt, "look-around") {
			return nil, false, true
		}
		// exit code 1 在 rg 中代表 0 命中。
		if exitErr, ok := waitErr.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil, true, false
		}
		return nil, false, false
	}
	return hits, true, false
}

func parseRGJSONMatch(raw string, tc *agent.ToolContext, root string) (string, string, bool) {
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
		return "", "", false
	}
	abs := ev.Data.Path.Text
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	disp := filepath.ToSlash(workspace.DisplayPath(tc.Scope.CWD, abs))
	lineText := strings.TrimRight(ev.Data.Lines.Text, "\r\n")
	var spans [][2]int
	for _, sm := range ev.Data.Submatches {
		spans = append(spans, [2]int{sm.Start, sm.End})
	}
	rendered := formatGrepLineWithWindows(disp, ev.Data.LineNumber, lineText, spans)
	return rendered, abs, true
}

func runGoGrepSearch(ctx context.Context, tc *agent.ToolContext, root string, info os.FileInfo, args grepArgs, deniedFiles *[]string) ([]string, bool) {
	pat := args.Pattern
	if args.CaseInsensitive {
		pat = "(?i)" + pat
	}
	usedLiteral := false
	re, err := regexp.Compile(pat)
	if err != nil {
		usedLiteral = true
		lit := regexp.QuoteMeta(args.Pattern)
		if args.CaseInsensitive {
			lit = "(?i)" + lit
		}
		re = regexp.MustCompile(lit)
	}
	var fileRe *regexp.Regexp
	if strings.TrimSpace(args.Glob) != "" {
		fileRe, _ = globToRegexp(args.Glob)
	}

	var hits []string
	totalChars := 0
	approvedCache := map[string]bool{}

	searchFile := func(fullPath string) bool {
		if skipGrepPath(tc, root, fullPath) {
			return false
		}
		st, err := os.Stat(fullPath)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 4*1024*1024 {
			return false
		}
		raw, err := os.ReadFile(fullPath)
		if err != nil || bytes.IndexByte(raw, 0) >= 0 {
			return false
		}
		decoded, _ := decodeTextLayout(raw)
		lines := strings.Split(decoded, "\n")
		disp := filepath.ToSlash(workspace.DisplayPath(tc.Scope.CWD, fullPath))
		matchedInFile := false
		emittedLine := map[int]bool{}

		for idx, line := range lines {
			locs := re.FindAllStringIndex(line, -1)
			if len(locs) == 0 {
				continue
			}
			// 无论是否 files_only，命中密钥文件均须走按文件审批，堵死 .env Boolean Oracle 侧信道。
			if !authorizeGrepFileHit(ctx, tc, root, fullPath, approvedCache, deniedFiles) {
				return false
			}
			if args.FilesOnly {
				hits = append(hits, disp)
				totalChars += len(disp) + 1
				return len(hits) >= args.Limit || totalChars >= grepCharBudget(tc)
			}
			matchedInFile = true
			if args.Context > 0 {
				from := max(0, idx-args.Context)
				to := min(len(lines)-1, idx+args.Context)
				for k := from; k <= to; k++ {
					if emittedLine[k] {
						continue
					}
					emittedLine[k] = true
					sep := "-"
					if k == idx {
						sep = ":"
					}
					entry := fmt.Sprintf("%s%s%d%s %s", disp, sep, k+1, sep, trimLongContextLine(lines[k]))
					hits = append(hits, entry)
					totalChars += len(entry) + 1
				}
			} else {
				spans := make([][2]int, 0, len(locs))
				for _, l := range locs {
					spans = append(spans, [2]int{l[0], l[1]})
				}
				entry := formatGrepLineWithWindows(disp, idx+1, line, spans)
				hits = append(hits, entry)
				totalChars += len(entry) + 1
			}
			if len(hits) >= args.Limit || totalChars >= grepCharBudget(tc) {
				return true
			}
		}
		_ = matchedInFile
		return false
	}

	if !info.IsDir() {
		searchFile(root)
		return hits, usedLiteral
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (defaultSkipDirs[d.Name()] || workspace.IsSecretPath(p) || (tc.Scope.DataDir != "" && workspace.IsDataDirPath(tc.Scope.DataDir, p) && !workspace.IsScratchPath(tc.Scope.ScratchDirs, p))) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 && !workspace.WithinOrIs(root, p) {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		slash := filepath.ToSlash(rel)
		if fileRe != nil && !fileRe.MatchString(slash) && !fileRe.MatchString(d.Name()) {
			return nil
		}
		if searchFile(p) {
			return fs.SkipAll
		}
		return nil
	})
	return hits, usedLiteral
}
