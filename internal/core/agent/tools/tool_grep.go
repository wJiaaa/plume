// tool_grep.go 实现全能 grep 检索工具：全协议 scheme://、rg（含显式忽略 --no-ignore）与纯 Go（优先 git ls-files）兜底、坏正则原文重试与密钥按文件二次审批。
package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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
				"files_only":       map[string]any{"type": "boolean", "description": "Return matching file paths when output_mode is omitted"},
				"output_mode":      map[string]any{"type": "string", "enum": []string{"content", "files_with_matches", "count"}, "description": "Matching lines (default), file paths, or matching line counts per file"},
				"type":             map[string]any{"type": "string", "description": "Filter by ripgrep file type, e.g. go, ts, py, rust, js, md"},
				"multiline":        map[string]any{"type": "boolean", "description": "Allow matches to span lines, including with ."},
				"offset":           map[string]any{"type": "integer", "minimum": 0, "description": "Skip this many matching entries before returning results"},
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
	OutputMode      string `json:"output_mode"`
	FileType        string `json:"type"`
	Multiline       bool   `json:"multiline"`
	Offset          int    `json:"offset"`
	Limit           int    `json:"limit"`
}

// Execute 优先经 ripgrep、失败回退纯 Go 实现在授权路径范围内检索匹配文本行。
func (grepTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizeSearchArgs(input)
	var args grepArgs
	if err := json.Unmarshal(rawInput, &args); err != nil || strings.TrimSpace(args.Pattern) == "" {
		return agent.ToolOutput{Content: "缺少 pattern 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("grep")}
	}
	if err := args.normalize(); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidArgs("grep")}
	}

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
		re, fileRe, opts, literal := goGrepOptions(tc, args)
		hits := resources.GrepVirtualFiles(resTarget, re, fileRe, opts)
		return finalizeGrepOutput(ctx, tc, args, grepResult{hits: hits, literal: literal})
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
			return finalizeGrepOutput(ctx, tc, args, grepResult{})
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

	search := grepSearch{tc: effTC, root: root, args: args, display: displayFn, approved: map[string]bool{}}
	if rgBin := findRipgrepBinary(effTC.Scope); rgBin != "" && (args.Context == 0 || args.OutputMode != "content") {
		if result, ok := search.runRipgrepSearch(ctx, rgBin, explicitIgnored); ok {
			return finalizeGrepOutput(ctx, tc, args, result)
		}
	}
	result := search.runGoGrepSearch(ctx, info, goGrepFilterOpts{explicitIgnored: explicitIgnored, usedResource: usedResource})
	return finalizeGrepOutput(ctx, tc, args, result)
}

// 同一次搜索的所有后端和重试复用逐文件授权，拒批条目不参与计数或分页。
type grepSearch struct {
	tc       *agent.ToolContext
	root     string
	args     grepArgs
	display  func(string) string
	approved map[string]bool
}

type grepResult struct {
	hits            []string
	literal         bool
	partialTimedOut bool
}

func grepCharBudget(tc *agent.ToolContext) int {
	if tc != nil && tc.Artifacts != nil {
		return 256 * 1024
	}
	return grepMaxOutputChars
}

type goGrepFilterOpts struct {
	explicitIgnored bool
	usedResource    bool
}

func (s grepSearch) runRipgrepSearch(ctx context.Context, bin string, noIgnore bool) (grepResult, bool) {
	args := s.args
	spec := toolsruntime.RipgrepArgsSpec{
		Pattern: args.Pattern, Root: s.root, Glob: args.Glob, FileType: args.FileType,
		OutputMode: args.OutputMode, CaseInsensitive: args.CaseInsensitive, Multiline: args.Multiline,
		Limit: args.Limit, Offset: args.Offset, NoIgnore: noIgnore,
	}
	for {
		result, err := s.execRipgrepOnce(ctx, bin, spec)
		if err == nil || ctx.Err() != nil {
			return result, true
		}
		msg := strings.ToLower(err.Error())
		switch {
		case !spec.SingleThread && (strings.Contains(msg, "os error 11") || strings.Contains(msg, "resource temporarily unavailable") || strings.Contains(msg, "eagain")):
			spec.SingleThread = true
		case !spec.FixedStrings && (strings.Contains(msg, "regex parse error") || strings.Contains(msg, "look-around")):
			spec.FixedStrings = true
		default:
			return grepResult{}, false
		}
	}
}

func buildRipgrepCommand(ctx context.Context, rgBin string, rgArgs []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, rgBin, rgArgs...)
	// 因为 Plume 在 Windows 下以 GUI 子系统运行，直接拉起控制台程序 rg.exe 会弹出终端窗口，
	// 所以统一套用进程组隔离与隐藏控制台配置，同时确保提前达到上限取消时回收子进程。
	platform.ConfigureProcessGroup(cmd)
	return cmd
}

func (s grepSearch) execRipgrepOnce(ctx context.Context, bin string, spec toolsruntime.RipgrepArgsSpec) (grepResult, error) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := buildRipgrepCommand(rctx, bin, toolsruntime.BuildRipgrepArgs(spec))
	stderr := &cappedBuffer{limit: 64 * 1024}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return grepResult{}, err
	}
	if err := cmd.Start(); err != nil {
		return grepResult{}, err
	}
	page := s.page()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	emitted := false
	for scanner.Scan() {
		emitted = true
		entry, ok := s.ripgrepEntry(ctx, scanner.Text())
		if ok && page.Add(entry) {
			cancel()
			break
		}
	}
	if scanner.Err() != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	result := grepResult{hits: page.Hits, literal: spec.FixedStrings}
	if ctx.Err() != nil {
		result.partialTimedOut = len(result.hits) > 0
		return result, nil
	}
	if scanner.Err() != nil {
		return grepResult{}, scanner.Err()
	}
	if waitErr != nil && len(page.Hits) == 0 {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 1 {
			return result, nil
		}
		if !emitted && stderr.String() != "" {
			return grepResult{}, errors.New(stderr.String())
		}
		return grepResult{}, waitErr
	}
	return result, nil
}

func (s grepSearch) runGoGrepSearch(ctx context.Context, info os.FileInfo, filterOpts goGrepFilterOpts) grepResult {
	tc, root := s.tc, s.root
	re, fileRe, opts, literal := goGrepOptions(tc, s.args)
	page := s.page()
	searchFile := func(fullPath string) bool {
		if !s.args.matchesType(fullPath) || skipGrepPath(tc, root, fullPath) {
			return false
		}
		if fileRe != nil && info.IsDir() {
			rel, err := filepath.Rel(root, fullPath)
			if err != nil || (!fileRe.MatchString(filepath.ToSlash(rel)) && !fileRe.MatchString(filepath.Base(fullPath))) {
				return false
			}
		}
		st, err := os.Stat(fullPath)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 4*1024*1024 || isCloudPlaceholderFile(st) {
			return false
		}
		raw, err := os.ReadFile(fullPath)
		if err != nil || bytes.IndexByte(raw, 0) >= 0 {
			return false
		}
		decoded, _ := decodeTextLayout(raw)
		for entry := range resources.GrepText(s.display(fullPath), decoded, re, opts) {
			if !authorizeGrepFileHit(ctx, tc, root, fullPath, s.approved) {
				return false
			}
			if page.Add(entry) {
				return true
			}
		}
		return false
	}
	if info.IsDir() {
		s.walkGrepFiles(ctx, filterOpts, searchFile)
	} else {
		searchFile(root)
	}
	return grepResult{hits: page.Hits, literal: literal}
}

func (s grepSearch) walkGrepFiles(ctx context.Context, opts goGrepFilterOpts, searchFile func(string) bool) {
	root := s.root
	// 显式点名被忽略目录时不使用遵循 .gitignore 的仓库清单。
	if !opts.usedResource && !opts.explicitIgnored {
		if files, ok := toolsruntime.ListGitSearchFiles(ctx, root, nil); ok {
			for _, p := range files {
				if ctx.Err() != nil || searchFile(p) {
					break
				}
			}
			return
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
			if shouldSkipGrepDir(s.tc, root, p, d.Name(), opts.explicitIgnored) {
				return filepath.SkipDir
			}
			return nil
		}
		if searchFile(p) {
			return fs.SkipAll
		}
		return nil
	})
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
