// tool_glob.go 实现全能 glob 文件查找：git ls-files 优先、显式忽略目录直走、无命中提示、剥 ./ 拆绝对路径、{a,b}/[abc]、mtime 降序、目录折叠与统一相对 cwd 路径。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/locales"
)

const (
	globDefaultLimit = 500
	globSortCap      = 10_000
)

type globTool struct{}

// ReadOnly 返回 true，文件名通配检索属于只读操作。
func (globTool) ReadOnly() bool { return true }

// Meta 返回 glob 路径通配查找工具的元数据。
func (globTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "glob", Kind: prompt.ToolKindFind, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 glob 工具的 JSON Schema 定义。
func (globTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "glob",
		Description: "Find files matching a glob pattern (*, ?, **, {a,b}, [abc]). Respects .gitignore via git ls-files when available, sorted by modification time descending.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern":     map[string]any{"type": "string", "description": "Glob pattern such as **/*.{go,ts} or src/*.go"},
				"path":        map[string]any{"type": "string", "description": "Search root directory or registered scheme:// URI (defaults to current working directory)"},
				"limit":       map[string]any{"type": "integer", "description": "Maximum number of files to return (default and max 500)"},
				"description": map[string]any{"type": "string", "description": "Optional brief description"},
			},
			"required": []string{"pattern"},
		},
	}
}

// Execute 按路径边界策略在工作区或目标目录执行文件通配检索并按修改时间排序返回。
func (globTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizeSearchArgs(input)
	var args struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal(rawInput, &args); err != nil || strings.TrimSpace(args.Pattern) == "" {
		return agent.ToolOutput{Content: "缺少 pattern 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("glob")}
	}
	limit := args.Limit
	if limit <= 0 || limit > globDefaultLimit {
		limit = globDefaultLimit
	}

	rawPath, rawPat := args.Path, args.Pattern
	if tc != nil && tc.Resources != nil {
		if pOut, patOut, ok := resources.SplitGlobURI(tc.Resources, rawPath, rawPat); ok {
			rawPath, rawPat = pOut, patOut
		}
	}
	var resTarget resources.SearchTarget
	usedResource := false
	if tc != nil && tc.Resources != nil && strings.TrimSpace(rawPath) != "" {
		scratchDir := ""
		if len(tc.Scope.ScratchDirs) > 0 {
			scratchDir = tc.Scope.ScratchDirs[0]
		}
		resCtx, resScope := resourceAuthScope(ctx, tc, scratchDir)
		tgt, handled, rerr := tc.Resources.ResolveSearchTarget(resCtx, rawPath, resScope, false)
		if rerr != nil {
			return agent.ToolOutput{Content: rerr.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGlob()}
		}
		if handled {
			usedResource = true
			resTarget = tgt
		}
	}

	var effectivePath, effectivePat, root string
	if usedResource {
		effectivePat = strings.TrimLeft(filepath.ToSlash(strings.TrimSpace(rawPat)), "./")
		if effectivePat == "" {
			effectivePat = "*"
		}
		re, err := toolsruntime.GlobToRegexp(effectivePat)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGlob()}
		}
		if resTarget.Virtual {
			matched, total := resources.MatchVirtualGlob(resTarget, re, effectivePat, limit)
			if len(matched) == 0 {
				return agent.ToolOutput{Content: "未找到匹配的文件。", Summary: locales.ToolSummaryGlobMatches(args.Pattern, 0)}
			}
			out := strings.Join(matched, "\n")
			if total > len(matched) {
				out += fmt.Sprintf("\n\n…（共匹配 %d 个资源，已显示前 %d 个）", total, len(matched))
			}
			return agent.ToolOutput{Content: out, Summary: locales.ToolSummaryGlobMatches(args.Pattern, len(matched))}
		}
		root = resTarget.LocalPath
		effectivePath = rawPath
	} else {
		baseArg, err := resolveScratchURI(tc, rawPath)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGlob()}
		}
		// 剥离 ./ 并把绝对路径模式中的非通配目录前缀拆为搜索根。
		effectivePath, effectivePat = locateGlobPattern(baseArg, rawPat)
		var denied *agent.ToolOutput
		root, denied = checkReadApproval(ctx, tc, "glob", effectivePath)
		if denied != nil {
			return *denied
		}
	}
	info, err := os.Stat(root)
	if err != nil {
		if isUnmaterializedChatWorkspace(tc.Scope, root, err) {
			return agent.ToolOutput{Content: "未找到匹配的文件。", Summary: locales.ToolSummaryGlobMatches(args.Pattern, 0)}
		}
		return agent.ToolOutput{Content: fmt.Sprintf("目录不存在或不可访问：%s (%v)", workspace.DisplayPath(tc.Scope.CWD, root), err), IsError: true, Summary: locales.ToolSummaryInvalidGlob()}
	}
	if !info.IsDir() {
		return agent.ToolOutput{Content: fmt.Sprintf("路径不是目录：%s", workspace.DisplayPath(tc.Scope.CWD, root)), IsError: true, Summary: locales.ToolSummaryInvalidGlob()}
	}

	re, err := toolsruntime.GlobToRegexp(effectivePat)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGlob()}
	}

	wantHidden := patternTargetsHidden(effectivePat)
	explicitSubdir := strings.TrimSpace(effectivePath) != "" && workspace.Canonical(root) != workspace.Canonical(tc.Scope.CWD)
	usedGit := false
	var absCandidates []string
	scratchDirs := tc.Scope.ScratchDirs
	if usedResource && resTarget.LocalPath != "" {
		scratchDirs = append(append([]string(nil), scratchDirs...), resTarget.LocalPath)
	}

	// 若未显式点名被忽略的目录，优先使用纯 Go .gitignore 仓库遍历（零 git 子进程且覆盖未忽略隐藏文件）。
	if !usedResource && !(explicitSubdir && defaultSkipDirs[filepath.Base(root)]) {
		if gitFiles, ok := toolsruntime.ListGitSearchFiles(ctx, root, nil); ok {
			usedGit = true
			if len(gitFiles) > 0 {
				absCandidates = gitFiles
			} else if explicitSubdir {
				usedGit = false
			}
		}
	}
	if !usedGit {
		absCandidates = walkFilesFallback(ctx, root, tc.Scope.DataDir, scratchDirs, globWalkOpts{
			wantHidden:     wantHidden,
			explicitSubdir: explicitSubdir,
		})
	}

	var matched []string
	for _, abs := range absCandidates {
		if workspace.IsSecretPath(abs) || (workspace.IsDataDirPath(tc.Scope.DataDir, abs) && !workspace.IsScratchPath(scratchDirs, abs)) {
			continue
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			continue
		}
		slash := filepath.ToSlash(rel)
		if re.MatchString(slash) || (!strings.Contains(effectivePat, "/") && re.MatchString(filepath.Base(slash))) {
			matched = append(matched, abs)
		}
	}

	if len(matched) == 0 {
		msg := "未找到匹配的文件。"
		if usedGit {
			msg += "（已遵循 .gitignore；如需查找被忽略目录内的文件，请在 path 中显式指定该子目录。）"
		}
		return agent.ToolOutput{Content: msg, Summary: locales.ToolSummaryGlobMatches(args.Pattern, 0)}
	}

	// 按 mtime 降序排序（超过 SORT_CAP=10000 仅对前 10000 个做 stat）。
	sortCapped := len(matched) > globSortCap
	sortSlice := matched
	if sortCapped {
		sortSlice = matched[:globSortCap]
	}
	mtimes := statMtimesConcurrent(sortSlice)
	sort.Slice(sortSlice, func(i, j int) bool {
		mi, mj := mtimes[sortSlice[i]], mtimes[sortSlice[j]]
		if mi != mj {
			return mi > mj
		}
		return sortSlice[i] < sortSlice[j]
	})

	total := len(matched)
	if len(sortSlice) > limit {
		sortSlice = sortSlice[:limit]
	}
	displayList := make([]string, len(sortSlice))
	for i, abs := range sortSlice {
		if usedResource {
			displayList[i] = resTarget.FormatLocalURI(abs)
		} else {
			displayList[i] = filepath.ToSlash(workspace.DisplayPath(tc.Scope.CWD, abs))
		}
	}

	var out string
	if usedResource {
		out = strings.Join(displayList, "\n")
	} else {
		out = toolsruntime.FormatGlobByDirectory(displayList)
	}
	if total > len(displayList) {
		out += fmt.Sprintf("\n\n…（共匹配 %d 个文件，已显示最近修改的前 %d 个）", total, len(displayList))
	}
	if sortCapped {
		out += fmt.Sprintf("\n（候选数超过 %d，仅对前 %d 项按修改时间排序）", globSortCap, globSortCap)
	}
	return agent.ToolOutput{
		Content: out,
		Summary: locales.ToolSummaryGlobMatches(args.Pattern, len(displayList)),
	}
}

func locateGlobPattern(rawPath, rawPat string) (pathOut, patOut string) {
	pat := filepath.ToSlash(strings.TrimSpace(rawPat))
	for strings.HasPrefix(pat, "./") {
		pat = pat[2:]
	}
	if strings.TrimSpace(rawPath) == "" && filepath.IsAbs(rawPat) {
		// 将绝对路径中首个通配符之前的目录前缀拆作 root。
		parts := strings.Split(pat, "/")
		splitIdx := len(parts)
		for i, seg := range parts {
			if strings.ContainsAny(seg, "*?[{") {
				splitIdx = i
				break
			}
		}
		if splitIdx >= 1 && splitIdx < len(parts) {
			prefix := strings.Join(parts[:splitIdx], "/")
			if prefix == "" {
				prefix = "/"
			}
			rest := strings.Join(parts[splitIdx:], "/")
			return filepath.FromSlash(prefix), rest
		}
	}
	return rawPath, pat
}

func patternTargetsHidden(pat string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(pat), "/") {
		if strings.HasPrefix(seg, ".") && seg != "." && seg != ".." {
			return true
		}
	}
	return false
}

type globWalkOpts struct {
	wantHidden     bool
	explicitSubdir bool
}

func walkFilesFallback(ctx context.Context, root, dataDir string, scratchDirs []string, opts globWalkOpts) []string {
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if workspace.IsSecretPath(p) || (dataDir != "" && workspace.IsDataDirPath(dataDir, p) && !workspace.IsScratchPath(scratchDirs, p)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != root {
				name := d.Name()
				if name == ".git" {
					return filepath.SkipDir
				}
				if !opts.explicitSubdir && defaultSkipDirs[name] {
					return filepath.SkipDir
				}
				if !opts.wantHidden && strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
			}
			return nil
		}
		files = append(files, p)
		return nil
	})
	return files
}

func statMtimesConcurrent(paths []string) map[string]int64 {
	res := make(map[string]int64, len(paths))
	var mu sync.Mutex
	workers := min(16, max(4, runtime.NumCPU()*2))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for _, p := range paths {
		wg.Add(1)
		sem <- struct{}{}
		go func(target string) {
			defer wg.Done()
			defer func() { <-sem }()
			if st, err := os.Stat(target); err == nil {
				mu.Lock()
				res[target] = st.ModTime().UnixNano()
				mu.Unlock()
			}
		}(p)
	}
	wg.Wait()
	return res
}
