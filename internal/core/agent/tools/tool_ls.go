// tool_ls.go 实现目录列举工具 ls：支持 all 隐藏文件控制、400 上限、目录软链识别、文件大小与 scratch://。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

const lsMaxEntries = 400

type lsTool struct{}

// ReadOnly 返回 true，目录列举属于只读操作。
func (lsTool) ReadOnly() bool { return true }

// Meta 返回 ls 目录列举工具的元数据。
func (lsTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "ls", Kind: prompt.ToolKindList, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 ls 工具的 JSON Schema 定义。
func (lsTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "ls",
		Description: "List files and subdirectories in a directory (hides dot-entries unless all=true; resolves directory symlinks and shows file sizes; supports scratch:// and registered scheme:// URIs).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "Directory path or scheme:// URI (defaults to current working directory)"},
				"all":  map[string]any{"type": "boolean", "description": "Include hidden dot-entries (default false)"},
			},
		},
	}
}

type lsEntry struct {
	name  string
	isDir bool
	size  int64
	sized bool
}

// Execute 校验目录访问边界并按约定过滤规则列举目标目录条目。
func (lsTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizePathAlias(input)
	var args struct {
		Path string `json:"path"`
		All  bool   `json:"all"`
	}
	_ = json.Unmarshal(rawInput, &args)

	// 兼容已注册资源协议（如 artifact://），非本地 scratch:// 时直接交由 Resources 解析。
	if trimmed := strings.TrimSpace(args.Path); trimmed != "" && !strings.HasPrefix(trimmed, "scratch://") &&
		tc != nil && tc.Resources != nil && tc.Resources.CanResolve(trimmed) {
		resCtx, resScope := resourceAuthScope(ctx, tc, "")
		res, err := tc.Resources.Resolve(resCtx, trimmed, resScope)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryListDirFailed()}
		}
		lines := strings.Split(strings.TrimRight(res.Content, "\n"), "\n")
		return agent.ToolOutput{Content: res.Content, Summary: locales.ToolSummaryListDir(res.URL, len(lines))}
	}

	resolvedArg, err := resolveScratchURI(tc, args.Path)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryListDirFailed()}
	}
	abs, denied := checkReadApproval(ctx, tc, "ls", resolvedArg)
	if denied != nil {
		return *denied
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		if isUnmaterializedChatWorkspace(tc.Scope, abs, err) {
			shown := workspace.DisplayPath(tc.Scope.CWD, abs)
			return agent.ToolOutput{Content: "(empty directory)", Summary: locales.ToolSummaryListDir(shown, 0)}
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf("Not a directory or not found: %s", workspace.DisplayPath(tc.Scope.CWD, abs)),
			IsError: true,
			Summary: locales.ToolSummaryListDirFailed(),
		}
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryListDirFailed()}
	}

	items := make([]lsEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if !args.All && strings.HasPrefix(name, ".") {
			continue
		}
		isDir := e.IsDir()
		// 软链经 os.Stat 识别目标是否为目录（对齐旧版目录软链加 /）。
		if !isDir && e.Type()&fs.ModeSymlink != 0 {
			if targetInfo, serr := os.Stat(filepath.Join(abs, name)); serr == nil && targetInfo.IsDir() {
				isDir = true
			}
		}
		items = append(items, lsEntry{name: name, isDir: isDir})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].isDir != items[j].isDir {
			return items[i].isDir
		}
		return strings.ToLower(items[i].name) < strings.ToLower(items[j].name)
	})

	shown := workspace.DisplayPath(tc.Scope.CWD, abs)
	if len(items) == 0 {
		return agent.ToolOutput{
			Content: "(empty directory)",
			Summary: locales.ToolSummaryListDir(shown, 0),
		}
	}

	limit := min(len(items), lsMaxEntries)
	// 对前 400 个非目录项做有界并发 stat 获取文件大小。
	sem := make(chan struct{}, 32)
	var wg sync.WaitGroup
	for i := 0; i < limit; i++ {
		if items[i].isDir {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()
			if st, serr := os.Stat(filepath.Join(abs, items[idx].name)); serr == nil && !st.IsDir() {
				items[idx].size = st.Size()
				items[idx].sized = true
			}
		}(i)
	}
	wg.Wait()

	var b strings.Builder
	for i := 0; i < limit; i++ {
		it := items[i]
		if it.isDir {
			b.WriteString(it.name + "/\n")
		} else if it.sized {
			fmt.Fprintf(&b, "%s  (%s)\n", it.name, formatToolFileSize(it.size))
		} else {
			b.WriteString(it.name + "\n")
		}
	}
	if len(items) > lsMaxEntries {
		fmt.Fprintf(&b, "…（共 %d 项，已截断至前 %d 项）\n", len(items), lsMaxEntries)
	}
	return agent.ToolOutput{
		Content: strings.TrimRight(b.String(), "\n"),
		Summary: locales.ToolSummaryListDir(shown, len(items)),
	}
}

func formatToolFileSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// findRipgrepBinary 按优先级查找 rg：PLUME_RIPGREP -> 随包二进制目录 -> 系统 PATH。
func findRipgrepBinary(scope workspace.Scope) string {
	if envBin := strings.TrimSpace(os.Getenv("PLUME_RIPGREP")); envBin != "" {
		if info, err := os.Stat(envBin); err == nil && !info.IsDir() {
			return envBin
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, name := range []string{"rg", "rg.exe"} {
			cand := filepath.Join(dir, name)
			if info, serr := os.Stat(cand); serr == nil && !info.IsDir() {
				return cand
			}
		}
	}
	// PATH 中相对目录和工作区可控的可执行文件均不可信，软链按真实目标判定。
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		found, err := exec.LookPath(filepath.Join(dir, "rg"))
		if err != nil {
			continue
		}
		canon := workspace.Canonical(found)
		if workspace.WithinOrIs(scope.CWD, canon) || workspace.IsAllowedReadPath(scope.AllowedPaths, canon) || workspace.IsScratchPath(scope.ScratchDirs, canon) {
			continue
		}
		return canon
	}
	return ""
}

func skipGrepPath(tc *agent.ToolContext, root, abs string) bool {
	if tc == nil {
		return false
	}
	if !workspace.WithinOrIs(root, abs) {
		return true
	}
	if tc.Scope.DataDir != "" && workspace.IsDataDirPath(tc.Scope.DataDir, abs) && !workspace.IsScratchPath(tc.Scope.ScratchDirs, abs) {
		return true
	}
	return false
}

// authorizeGrepFileHit 对命中密钥文件的 grep 结果按文件二次走审批，拒批的路径和命中数均不得进入输出。
func authorizeGrepFileHit(ctx context.Context, tc *agent.ToolContext, root, abs string, cache map[string]bool) bool {
	canon := workspace.Canonical(abs)
	if ok, seen := cache[canon]; seen {
		return ok
	}
	if !workspace.WithinOrIs(root, canon) {
		cache[canon] = false
		return false
	}
	if tc.Scope.DataDir != "" && workspace.IsDataDirPath(tc.Scope.DataDir, canon) && !workspace.IsScratchPath(tc.Scope.ScratchDirs, canon) {
		cache[canon] = false
		return false
	}
	if !workspace.IsSecretPath(canon) {
		cache[canon] = true
		return true
	}
	dec := approval.EvaluateRead(tc.Scope, canon, approval.PermissionMode(tc.Permission))
	if !dec.NeedAsk && !dec.Denied {
		cache[canon] = true
		return true
	}
	_, denied := checkReadApproval(ctx, tc, "grep", canon)
	if denied != nil {
		cache[canon] = false
		return false
	}
	cache[canon] = true
	return true
}

// formatGrepLineWithWindows 在单行 >2000 字时将同行多处散落命中拆分为每段 400 字、最多 12 段并附 char_offset。
func formatGrepLineWithWindows(disp string, lineNo int, line string, byteSpans [][2]int) string {
	runes := []rune(line)
	if len(runes) <= grepLongLineThreshold {
		return fmt.Sprintf("%s:%d: %s", disp, lineNo, line)
	}
	if len(byteSpans) == 0 {
		return fmt.Sprintf("%s:%d: %s… [char_offset=1]", disp, lineNo, string(runes[:min(len(runes), grepWindowChars)]))
	}
	var windows []string
	lastEnd := -1
	for _, sp := range byteSpans {
		if len(windows) >= grepMaxSpansPerLine {
			break
		}
		runeIdx := len([]rune(line[:min(sp[0], len(line))]))
		if runeIdx < lastEnd {
			continue
		}
		start := max(0, runeIdx-grepWindowChars/3)
		end := min(len(runes), start+grepWindowChars)
		lastEnd = end
		windows = append(windows, fmt.Sprintf("[char_offset=%d] %s", start+1, string(runes[start:end])))
	}
	return fmt.Sprintf("%s:%d: %s", disp, lineNo, strings.Join(windows, " … "))
}
