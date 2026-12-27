// tool_grep.go 实现全能 grep 检索工具：全协议 scheme://、rg（含显式忽略 --no-ignore）与纯 Go（优先 git ls-files）兜底、坏正则原文重试与密钥按文件二次审批。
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
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
)

const (
	grepDefaultLimit      = 200
	grepMaxOutputChars    = 12_000
	grepLongLineThreshold = 2000
	grepWindowChars       = 400
	grepMaxSpansPerLine   = 12
)

type grepTool struct{}

// ReadOnly 返回 true，文本正则搜索属于只读操作。
func (grepTool) ReadOnly() bool { return true }

// Meta 返回 grep 文本正则检索工具的元数据。
func (grepTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "grep", Kind: prompt.ToolKindSearch, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 grep 工具的 JSON Schema 定义。
func (grepTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "grep",
		Description: "Search text in files, directories, or registered scheme:// resources using regular expressions (uses ripgrep when available, falls back to Go; searches ignored paths when explicitly targeted; falls back to literal match on invalid regex).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern":          map[string]any{"type": "string", "description": "Regular expression pattern (falls back to literal search if invalid)"},
				"path":             map[string]any{"type": "string", "description": "File, directory path, or registered scheme:// URI (defaults to current working directory)"},
				"glob":             map[string]any{"type": "string", "description": "Optional filename glob filter, e.g. *.go"},
				"case_insensitive": map[string]any{"type": "boolean", "description": "Case-insensitive matching"},
				"context":          map[string]any{"type": "integer", "description": "Lines of before/after context per match (max 10)"},
				"files_only":       map[string]any{"type": "boolean", "description": "Return only matching file paths"},
				"limit":            map[string]any{"type": "integer", "description": "Maximum number of matches to return (default and max 200)"},
				"description":      map[string]any{"type": "string", "description": "Optional brief description"},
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

// Execute 优先经 ripgrep、失败回退纯 Go 实现在授权路径范围内检索匹配文本行。
func (grepTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizeSearchArgs(input)
	var args grepArgs
	if err := json.Unmarshal(rawInput, &args); err != nil || strings.TrimSpace(args.Pattern) == "" {
		return agent.ToolOutput{Content: "缺少 pattern 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("grep")}
	}
	if args.Limit <= 0 || args.Limit > grepDefaultLimit {
		args.Limit = grepDefaultLimit
	}
	args.Context = max(0, min(10, args.Context))

	var resTarget resources.SearchTarget
	usedResource := false
	if tc != nil && tc.Resources != nil && strings.TrimSpace(args.Path) != "" {
		scratchDir := ""
		if len(tc.Scope.ScratchDirs) > 0 {
			scratchDir = tc.Scope.ScratchDirs[0]
		}
		resCtx, resScope := resourceAuthScope(ctx, tc, scratchDir)
		tgt, handled, rerr := tc.Resources.ResolveSearchTarget(resCtx, args.Path, resScope, true)
		if rerr != nil {
			return agent.ToolOutput{Content: rerr.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGrepPath()}
		}
		if handled {
			usedResource = true
			resTarget = tgt
		}
	}
	if usedResource && resTarget.Virtual {
		re, usedLiteral := toolsruntime.CompileGrepRegexp(args.Pattern, args.CaseInsensitive)
		var fileRe *regexp.Regexp
		if strings.TrimSpace(args.Glob) != "" {
			fileRe, _ = toolsruntime.GlobToRegexp(args.Glob)
		}
		hits := resources.GrepVirtualFiles(resTarget, re, fileRe, resources.VirtualGrepOptions{
			FilesOnly:  args.FilesOnly,
			Context:    args.Context,
			Limit:      args.Limit,
			CharBudget: grepCharBudget(tc),
			FormatLine: formatGrepLineWithWindows,
		})
		return finalizeGrepOutput(ctx, tc, args.Pattern, hits, nil, usedLiteral)
	}

	var root string
	if usedResource {
		root = resTarget.LocalPath
	} else {
		resolvedArg, err := resolveScratchURI(tc, args.Path)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGrepPath()}
		}
		var denied *agent.ToolOutput
		root, denied = checkReadApproval(ctx, tc, "grep", resolvedArg)
		if denied != nil {
			return *denied
		}
	}
	info, err := os.Stat(root)
	if err != nil {
		if isUnmaterializedChatWorkspace(tc.Scope, root, err) {
			return finalizeGrepOutput(ctx, tc, args.Pattern, nil, nil, false)
		}
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGrepPath()}
	}

	explicitPath := strings.TrimSpace(args.Path) != "" && workspace.Canonical(root) != workspace.Canonical(tc.Scope.CWD)
	explicitIgnored := !usedResource && explicitPath && (defaultSkipDirs[filepath.Base(root)] || toolsruntime.IsGitIgnoredPath(ctx, root, nil))
	displayFn := func(abs string) string {
		if usedResource {
			return resTarget.FormatLocalURI(abs)
		}
		return filepath.ToSlash(workspace.DisplayPath(tc.Scope.CWD, abs))
	}
	effTC := tc
	if usedResource && tc != nil && resTarget.LocalPath != "" {
		cp := *tc
		cp.Scope.ScratchDirs = append(append([]string(nil), tc.Scope.ScratchDirs...), resTarget.LocalPath)
		effTC = &cp
	}

	var deniedFiles []string
	if rgBin := findRipgrepBinary(); rgBin != "" && args.Context == 0 {
		if rgHits, literal, ok := runRipgrepSearch(ctx, rgBin, effTC, root, args, explicitIgnored, displayFn, &deniedFiles); ok {
			return finalizeGrepOutput(ctx, tc, args.Pattern, rgHits, deniedFiles, literal)
		}
	}
	hits, usedLiteralFallback := runGoGrepSearch(ctx, effTC, root, info, args, goGrepFilterOpts{
		explicitIgnored: explicitIgnored,
		usedResource:    usedResource,
	}, displayFn, &deniedFiles)
	return finalizeGrepOutput(ctx, tc, args.Pattern, hits, deniedFiles, usedLiteralFallback)
}
func finalizeGrepOutput(ctx context.Context, tc *agent.ToolContext, pattern string, hits, deniedFiles []string, usedLiteralFallback bool) agent.ToolOutput {
	if ctx.Err() != nil {
		return agent.ToolOutput{Content: "搜索已中止。", IsError: true, Status: "stopped", Summary: locales.ToolSummaryGrepMatches(pattern, len(hits))}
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
		Summary: locales.ToolSummaryGrepMatches(pattern, len(hits)),
	}
}

func grepCharBudget(tc *agent.ToolContext) int {
	if tc != nil && tc.Artifacts != nil {
		return 256 * 1024
	}
	return grepMaxOutputChars
}

type ripgrepExecOpts struct {
	fixedStrings bool
	noIgnore     bool
}

type goGrepFilterOpts struct {
	explicitIgnored bool
	usedResource    bool
}

func runRipgrepSearch(
	ctx context.Context,
	rgBin string,
	tc *agent.ToolContext,
	root string,
	args grepArgs,
	noIgnore bool,
	displayFn func(string) string,
	deniedFiles *[]string,
) ([]string, bool, bool) {
	hits, ok, badRegex := execRipgrepOnce(ctx, rgBin, tc, root, args, ripgrepExecOpts{noIgnore: noIgnore}, displayFn, deniedFiles)
	if ok {
		return hits, false, true
	}
	if badRegex {
		hits2, ok2, _ := execRipgrepOnce(ctx, rgBin, tc, root, args, ripgrepExecOpts{fixedStrings: true, noIgnore: noIgnore}, displayFn, deniedFiles)
		if ok2 {
			return hits2, true, true
		}
	}
	return nil, false, false
}

func buildRipgrepCommand(ctx context.Context, rgBin string, rgArgs []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, rgBin, rgArgs...)
	// 因为 Plume 在 Windows 下以 GUI 子系统运行，直接拉起控制台程序 rg.exe 会弹出终端窗口，
	// 所以统一套用进程组隔离与隐藏控制台配置，同时确保提前达到上限取消时回收子进程。
	platform.ConfigureProcessGroup(cmd)
	return cmd
}

func execRipgrepOnce(
	ctx context.Context,
	rgBin string,
	tc *agent.ToolContext,
	root string,
	args grepArgs,
	execOpts ripgrepExecOpts,
	displayFn func(string) string,
	deniedFiles *[]string,
) ([]string, bool, bool) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()

	rgArgs := toolsruntime.BuildRipgrepArgs(args.Pattern, root, args.Glob, args.CaseInsensitive, args.FilesOnly, execOpts.fixedStrings, execOpts.noIgnore, args.Limit)
	cmd := buildRipgrepCommand(rctx, rgBin, rgArgs)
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
			disp := displayFn(abs)
			hits = append(hits, disp)
			totalChars += len(disp) + 1
		} else {
			abs, lineNo, lineText, spans, ok := toolsruntime.ParseRipgrepJSONMatch(line, root)
			if !ok || !authorizeGrepFileHit(ctx, tc, root, abs, approvedCache, deniedFiles) {
				continue
			}
			formatted := formatGrepLineWithWindows(displayFn(abs), lineNo, lineText, spans)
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
		if exitErr, ok := waitErr.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil, true, false
		}
		return nil, false, false
	}
	return hits, true, false
}

func runGoGrepSearch(
	ctx context.Context,
	tc *agent.ToolContext,
	root string,
	info os.FileInfo,
	args grepArgs,
	filterOpts goGrepFilterOpts,
	displayFn func(string) string,
	deniedFiles *[]string,
) ([]string, bool) {
	explicitIgnored, usedResource := filterOpts.explicitIgnored, filterOpts.usedResource
	re, usedLiteral := toolsruntime.CompileGrepRegexp(args.Pattern, args.CaseInsensitive)
	var fileRe *regexp.Regexp
	if strings.TrimSpace(args.Glob) != "" {
		fileRe, _ = toolsruntime.GlobToRegexp(args.Glob)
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
		disp := displayFn(fullPath)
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
		return false
	}

	if !info.IsDir() {
		searchFile(root)
		return hits, usedLiteral
	}
	// 常规 Git 仓库搜索优先按纯 Go .gitignore 清单遍历；显式点名被忽略目录时跳过清单直接遍历。
	if !usedResource && !explicitIgnored {
		if gitFiles, ok := toolsruntime.ListGitSearchFiles(ctx, root, nil); ok {
			for _, p := range gitFiles {
				if ctx.Err() != nil {
					break
				}
				rel, _ := filepath.Rel(root, p)
				slash := filepath.ToSlash(rel)
				if fileRe != nil && !fileRe.MatchString(slash) && !fileRe.MatchString(filepath.Base(p)) {
					continue
				}
				if searchFile(p) {
					break
				}
			}
			return hits, usedLiteral
		}
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if shouldSkipGrepDir(tc, root, p, d.Name(), explicitIgnored) {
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

func shouldSkipGrepDir(tc *agent.ToolContext, root, path, name string, explicitIgnored bool) bool {
	if path == root {
		return false
	}
	if name == ".git" || (!explicitIgnored && defaultSkipDirs[name]) || workspace.IsSecretPath(path) {
		return true
	}
	return tc.Scope.DataDir != "" &&
		workspace.IsDataDirPath(tc.Scope.DataDir, path) &&
		!workspace.IsScratchPath(tc.Scope.ScratchDirs, path)
}
