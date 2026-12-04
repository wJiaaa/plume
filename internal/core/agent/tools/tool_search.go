// tool_search.go 实现工作区目录列举、通配符匹配与正则全文检索工具（ls / glob / grep）。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

// --- ls ---

type lsTool struct{}

func (lsTool) ReadOnly() bool { return true }

// Meta 返回 ls 目录列举工具的元数据。
func (lsTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "ls", Kind: prompt.ToolKindList, Plugin: "plume.tools", Builtin: true}
}

func (lsTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "ls",
		Description: "列出目录中的子目录与文件。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{"type": "string", "description": "目录路径（默认当前工作目录）"},
			},
		},
	}
}

func (lsTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(input, &args)
	abs, denied := checkReadApproval(ctx, tc, "ls", args.Path)
	if denied != nil {
		return *denied
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryListDirFailed()}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})
	var b strings.Builder
	const maxEntries = 200
	for i, e := range entries {
		if i >= maxEntries {
			fmt.Fprintf(&b, "…（共 %d 项，已截断）\n", len(entries))
			break
		}
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		b.WriteString(name + "\n")
	}
	shown := workspace.DisplayPath(tc.Scope.CWD, abs)
	return agent.ToolOutput{
		Content: strings.TrimRight(b.String(), "\n"),
		Summary: locales.ToolSummaryListDir(shown, len(entries)),
	}
}

// --- glob ---

type globTool struct{}

func (globTool) ReadOnly() bool { return true }

// Meta 返回 glob 路径通配查找工具的元数据。
func (globTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "glob", Kind: prompt.ToolKindFind, Plugin: "plume.tools", Builtin: true}
}

func (globTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "glob",
		Description: "在目录中按通配符（支持 *、?、**）查找匹配的文件路径。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string", "description": "如 **/*.go 或 src/*.ts"},
				"path":    map[string]any{"type": "string", "description": "搜索根目录（默认当前工作目录）"},
			},
			"required": []string{"pattern"},
		},
	}
}

var skippedWalkDirs = map[string]bool{
	".git": true, "node_modules": true, ".build": true, ".next": true, "dist": true, "target": true,
}

func (globTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Pattern) == "" {
		return agent.ToolOutput{Content: "缺少 pattern 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("glob")}
	}
	root, denied := checkReadApproval(ctx, tc, "glob", args.Path)
	if denied != nil {
		return *denied
	}
	re, err := globToRegexp(args.Pattern)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGlob()}
	}
	var matches []string
	const maxMatches = 200
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if workspace.IsSecretPath(p) || workspace.IsDataDirPath(tc.Scope.DataDir, p) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != root && skippedWalkDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if re.MatchString(slash) || re.MatchString(d.Name()) {
			matches = append(matches, slash)
			if len(matches) >= maxMatches {
				return fs.SkipAll
			}
		}
		return nil
	})
	sort.Strings(matches)
	out := strings.Join(matches, "\n")
	if out == "" {
		out = "未找到匹配的文件。"
	}
	return agent.ToolOutput{
		Content: out,
		Summary: locales.ToolSummaryGlobMatches(args.Pattern, len(matches)),
	}
}

func globToRegexp(pattern string) (*regexp.Regexp, error) {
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
		default:
			b.WriteString(regexp.QuoteMeta(pat[i : i+1]))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// --- grep ---

type grepTool struct{}

func (grepTool) ReadOnly() bool { return true }

// Meta 返回 grep 文本正则检索工具的元数据。
func (grepTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "grep", Kind: prompt.ToolKindSearch, Plugin: "plume.tools", Builtin: true}
}

func (grepTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "grep",
		Description: "在文件或目录中用正则表达式搜索文本行，返回 路径:行号: 内容。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"pattern": map[string]any{"type": "string", "description": "正则表达式"},
				"path":    map[string]any{"type": "string", "description": "文件或目录路径（默认当前工作目录）"},
				"glob":    map[string]any{"type": "string", "description": "可选文件名通配过滤，如 *.go"},
			},
			"required": []string{"pattern"},
		},
	}
}

func (grepTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
		Glob    string `json:"glob"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Pattern) == "" {
		return agent.ToolOutput{Content: "缺少 pattern 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("grep")}
	}
	root, denied := checkReadApproval(ctx, tc, "grep", args.Path)
	if denied != nil {
		return *denied
	}
	re, err := regexp.Compile(args.Pattern)
	if err != nil {
		return agent.ToolOutput{Content: "正则表达式无效：" + err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidRegex()}
	}
	var fileRe *regexp.Regexp
	if strings.TrimSpace(args.Glob) != "" {
		fileRe, err = globToRegexp(args.Glob)
		if err != nil {
			return agent.ToolOutput{Content: "glob 过滤无效：" + err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGlobFilter()}
		}
	}

	var hits []string
	const maxHits = 100
	searchFile := func(fullPath, display string) bool {
		info, err := os.Stat(fullPath)
		if err != nil || info.Size() > 2*1024*1024 {
			return false
		}
		raw, err := os.ReadFile(fullPath)
		if err != nil || bytes.IndexByte(raw, 0) >= 0 {
			return false
		}
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		for idx, line := range lines {
			if re.MatchString(line) {
				trimmed := line
				if len(trimmed) > 300 {
					trimmed = trimmed[:300] + "…"
				}
				hits = append(hits, fmt.Sprintf("%s:%d: %s", display, idx+1, trimmed))
				if len(hits) >= maxHits {
					return true
				}
			}
		}
		return false
	}

	info, err := os.Stat(root)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidGrepPath()}
	}
	if !info.IsDir() {
		searchFile(root, workspace.DisplayPath(tc.Scope.CWD, root))
	} else {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if err != nil {
				return nil
			}
			// 跳过密钥、Plume 数据目录以及指向检索根目录之外的符号链接文件，防止越权泄漏。
			if workspace.IsSecretPath(p) || workspace.IsDataDirPath(tc.Scope.DataDir, p) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if p != root && skippedWalkDirs[d.Name()] {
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
			if searchFile(p, slash) {
				return fs.SkipAll
			}
			return nil
		})
	}
	out := strings.Join(hits, "\n")
	if out == "" {
		out = "未找到匹配内容。"
	}
	content := out
	// 注入 ArtifactStore 时交由上层 compaction.FreshView（32 KiB 溢出落盘 artifact://），否则保留 24 KiB 硬截断。
	if tc == nil || tc.Artifacts == nil {
		content = truncateOutput(out)
	}
	return agent.ToolOutput{
		Content: content,
		Summary: locales.ToolSummaryGrepMatches(args.Pattern, len(hits)),
	}
}
