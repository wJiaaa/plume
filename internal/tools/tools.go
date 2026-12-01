// Package tools 提供 Plume 的 7 个基础内置工具：read、write、edit、ls、glob、grep、bash。
// 所有工具都通过 internal/agent 的 Tool 接口注册，并统一遵守 internal/workspace 的路径边界与 internal/sandbox 的命令沙箱。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/sandbox"
	"plume/internal/workspace"
)

const (
	maxToolOutputBytes = 24 * 1024
	defaultReadLines   = 250
	maxReadLines       = 1000
	defaultBashTimeout = 30 * time.Second
	maxBashTimeout     = 120 * time.Second
)

// RegisterBuiltins 向 agent.Registry 注册全部 7 个基础内置工具。
func RegisterBuiltins(reg *agent.Registry) {
	reg.RegisterTool(readTool{})
	reg.RegisterTool(writeTool{})
	reg.RegisterTool(editTool{})
	reg.RegisterTool(lsTool{})
	reg.RegisterTool(globTool{})
	reg.RegisterTool(grepTool{})
	reg.RegisterTool(bashTool{})
}

func truncateOutput(s string) string {
	if len(s) <= maxToolOutputBytes {
		return s
	}
	head := maxToolOutputBytes * 2 / 3
	tail := maxToolOutputBytes / 3
	return s[:head] + fmt.Sprintf("\n\n…（输出过长，中间已省略 %d 字节）…\n\n", len(s)-head-tail) + s[len(s)-tail:]
}

func checkReadApproval(ctx context.Context, tc *agent.ToolContext, toolName, rawPath string) (string, *agent.ToolOutput) {
	dec := workspace.CheckRead(tc.Scope, rawPath)
	if dec.Verdict == workspace.VerdictAllow {
		return dec.Path, nil
	}
	// 完全访问档仅对 MustAskHuman（密钥）请求确认。
	if tc.Permission == agent.PermissionFull && !dec.MustAskHuman {
		return dec.Path, nil
	}
	shown := workspace.DisplayPath(tc.Scope.CWD, dec.Path)
	subj := ""
	if dec.AllowAlways {
		subj = "read:" + filepath.Dir(dec.Path)
	}
	ok, err := tc.Approve(ctx, agent.ApprovalRequest{
		ToolName:    toolName,
		Title:       locales.ToolAskReadTitle(),
		Summary:     shown,
		Reason:      dec.Reason,
		Detail:      dec.Path,
		Subject:     subj,
		AllowAlways: dec.AllowAlways,
	})
	if err != nil || !ok {
		status := "denied"
		if ctx.Err() != nil {
			status = "stopped"
		}
		return "", &agent.ToolOutput{Content: "用户拒绝了读取：" + shown, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedRead(filepath.Base(shown))}
	}
	return dec.Path, nil
}

func checkWriteApproval(ctx context.Context, tc *agent.ToolContext, toolName, rawPath, oldText, newText string) (string, *agent.ToolOutput) {
	dec := workspace.CheckWrite(tc.Scope, rawPath)
	shown := workspace.DisplayPath(tc.Scope.CWD, dec.Path)
	needAsk := dec.Verdict == workspace.VerdictAsk || tc.Permission == agent.PermissionAsk
	if tc.Permission == agent.PermissionFull && !dec.MustAskHuman {
		needAsk = false
	}
	if !needAsk {
		return dec.Path, nil
	}
	reason := dec.Reason
	if reason == "" {
		reason = locales.ToolAskWriteReasonModeAsk()
	}
	allowAlways := dec.AllowAlways && !dec.MustAskHuman
	subj := ""
	if allowAlways {
		if dec.Verdict == workspace.VerdictAllow {
			subj = "write:workspace"
		} else {
			subj = "write:" + filepath.Dir(dec.Path)
		}
	}
	title := locales.ToolAskEditTitle()
	if toolName == "write" {
		title = locales.ToolAskWriteTitle()
	}
	ok, err := tc.Approve(ctx, agent.ApprovalRequest{
		ToolName:    toolName,
		Title:       title,
		Summary:     shown,
		Reason:      reason,
		Detail:      dec.Path,
		DiffPath:    shown,
		DiffOld:     oldText,
		DiffNew:     newText,
		Subject:     subj,
		AllowAlways: allowAlways,
	})
	if err != nil || !ok {
		status := "denied"
		if ctx.Err() != nil {
			status = "stopped"
		}
		return "", &agent.ToolOutput{Content: "用户拒绝了写入：" + shown, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedEdit(filepath.Base(shown))}
	}
	return dec.Path, nil
}

// --- read ---

type readTool struct{}

func (readTool) ReadOnly() bool { return true }

func (readTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "read",
		Description: "读取文本文件内容并附带行号，可指定起始行 offset（从 1 开始）与行数上限 limit。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":   map[string]any{"type": "string", "description": "相对工作目录或绝对文件路径"},
				"offset": map[string]any{"type": "integer", "description": "起始行号（从 1 开始，默认 1）"},
				"limit":  map[string]any{"type": "integer", "description": "最多读取行数（默认 250，上限 1000）"},
			},
			"required": []string{"path"},
		},
	}
}

func (readTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return agent.ToolOutput{Content: "缺少有效的 path 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("read")}
	}
	abs, denied := checkReadApproval(ctx, tc, "read", args.Path)
	if denied != nil {
		return *denied
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(filepath.Base(abs))}
	}
	if !utf8.Valid(raw) {
		return agent.ToolOutput{
			Content: fmt.Sprintf("二进制文件（%d 字节），无法按文本读取。", len(raw)),
			IsError: true,
			Summary: locales.ToolSummaryBinaryUnreadable(filepath.Base(abs)),
		}
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	start := max(1, args.Offset)
	limit := args.Limit
	if limit <= 0 {
		limit = defaultReadLines
	}
	if limit > maxReadLines {
		limit = maxReadLines
	}
	shown := workspace.DisplayPath(tc.Scope.CWD, abs)
	if start > len(lines) {
		return agent.ToolOutput{
			Content: fmt.Sprintf("%s 共 %d 行，offset=%d 超出范围。", shown, len(lines), start),
			Summary: locales.ToolSummaryReadPath(shown),
		}
	}
	end := min(len(lines), start-1+limit)
	var b strings.Builder
	for i := start - 1; i < end; i++ {
		fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "\n…（已显示第 %d–%d 行，共 %d 行）", start, end, len(lines))
	}
	return agent.ToolOutput{
		Content: truncateOutput(b.String()),
		Summary: locales.ToolSummaryReadPathLines(shown, end-(start-1)),
	}
}

// --- write ---

type writeTool struct{}

func (writeTool) ReadOnly() bool { return false }

func (writeTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "write",
		Description: "创建新文件或整文件写入文本内容（自动创建缺失父目录）。修改已有大文件请优先用 edit。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "相对工作目录或绝对文件路径"},
				"content": map[string]any{"type": "string", "description": "完整的文件文本内容"},
			},
			"required": []string{"path", "content"},
		},
	}
}

func (writeTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return agent.ToolOutput{Content: "缺少有效的 path 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("write")}
	}
	abs := workspace.ExpandAndAbs(tc.Scope.CWD, args.Path)
	oldBytes, _ := os.ReadFile(abs)
	oldText := string(oldBytes)

	approvedPath, denied := checkWriteApproval(ctx, tc, "write", args.Path, oldText, args.Content)
	if denied != nil {
		return *denied
	}
	if err := os.MkdirAll(filepath.Dir(approvedPath), 0o755); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryCreateDirFailed()}
	}
	tmp := approvedPath + ".plume.tmp"
	if err := os.WriteFile(tmp, []byte(args.Content), 0o644); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryWriteFailed()}
	}
	if err := os.Rename(tmp, approvedPath); err != nil {
		_ = os.Remove(tmp)
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	shown := workspace.DisplayPath(tc.Scope.CWD, approvedPath)
	return agent.ToolOutput{
		Content:  fmt.Sprintf("已写入 %s（%d 字节）。", shown, len(args.Content)),
		Summary:  locales.ToolSummaryWritePath(shown),
		DiffPath: shown,
		DiffOld:  oldText,
		DiffNew:  args.Content,
	}
}

// --- edit ---

type editTool struct{}

func (editTool) ReadOnly() bool { return false }

func (editTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "edit",
		Description: "在已有文件中将 old_string 精确替换为 new_string。默认要求 old_string 在文件中唯一出现（除非 replace_all=true）。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":        map[string]any{"type": "string", "description": "文件路径"},
				"old_string":  map[string]any{"type": "string", "description": "要替换的原文本片段"},
				"new_string":  map[string]any{"type": "string", "description": "替换后的新文本"},
				"replace_all": map[string]any{"type": "boolean", "description": "是否替换所有匹配项（默认 false）"},
			},
			"required": []string{"path", "old_string", "new_string"},
		},
	}
}

func (editTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Path       string `json:"path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Path) == "" || args.OldString == "" {
		return agent.ToolOutput{Content: "缺少有效的 path 或 old_string 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("edit")}
	}
	abs := workspace.ExpandAndAbs(tc.Scope.CWD, args.Path)
	raw, err := os.ReadFile(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	oldText := string(raw)
	count := strings.Count(oldText, args.OldString)
	if count == 0 {
		return agent.ToolOutput{Content: "在文件中未找到完全匹配的 old_string。", IsError: true, Summary: locales.ToolSummaryMatchNotFound()}
	}
	if count > 1 && !args.ReplaceAll {
		return agent.ToolOutput{
			Content: fmt.Sprintf("old_string 在文件中出现了 %d 次，请提供更多上下文使其唯一，或设置 replace_all=true。", count),
			IsError: true,
			Summary: locales.ToolSummaryMatchNotUnique(),
		}
	}
	var newText string
	if args.ReplaceAll {
		newText = strings.ReplaceAll(oldText, args.OldString, args.NewString)
	} else {
		newText = strings.Replace(oldText, args.OldString, args.NewString, 1)
	}

	approvedPath, denied := checkWriteApproval(ctx, tc, "edit", args.Path, oldText, newText)
	if denied != nil {
		return *denied
	}
	tmp := approvedPath + ".plume.tmp"
	if err := os.WriteFile(tmp, []byte(newText), 0o644); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryWriteFailed()}
	}
	if err := os.Rename(tmp, approvedPath); err != nil {
		_ = os.Remove(tmp)
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFailed()}
	}
	shown := workspace.DisplayPath(tc.Scope.CWD, approvedPath)
	return agent.ToolOutput{
		Content:  fmt.Sprintf("已更新 %s（替换 %d 处）。", shown, map[bool]int{true: count, false: 1}[args.ReplaceAll]),
		Summary:  locales.ToolSummaryEditPath(shown),
		DiffPath: shown,
		DiffOld:  oldText,
		DiffNew:  newText,
	}
}

// --- ls ---

type lsTool struct{}

func (lsTool) ReadOnly() bool { return true }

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
		if err != nil || ctx.Err() != nil {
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
			if err != nil || ctx.Err() != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && skippedWalkDirs[d.Name()] {
					return filepath.SkipDir
				}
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
	return agent.ToolOutput{
		Content: truncateOutput(out),
		Summary: locales.ToolSummaryGrepMatches(args.Pattern, len(hits)),
	}
}

// --- bash ---

type bashTool struct{}

func (bashTool) ReadOnly() bool { return false }

func (bashTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "bash",
		Description: "在当前工作目录执行 shell 命令（受当前权限模式与沙箱约束）。如需离开沙箱执行，传 escalate=true 并说明 reason。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command":     map[string]any{"type": "string", "description": "要执行的 shell 命令"},
				"description": map[string]any{"type": "string", "description": "一句话说明这条命令要做什么"},
				"timeout_sec": map[string]any{"type": "integer", "description": "超时秒数（默认 30，上限 120）"},
				"escalate":    map[string]any{"type": "boolean", "description": "是否申请离开沙箱运行（必须人工批准）"},
				"reason":      map[string]any{"type": "string", "description": "申请提权的理由"},
			},
			"required": []string{"command"},
		},
	}
}

func (bashTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		TimeoutSec  int    `json:"timeout_sec"`
		Escalate    bool   `json:"escalate"`
		Reason      string `json:"reason"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Command) == "" {
		return agent.ToolOutput{Content: "缺少 command 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("bash")}
	}

	desc := strings.TrimSpace(args.Description)
	label := desc
	if label == "" {
		label = args.Command
		if r := []rune(label); len(r) > 42 {
			label = string(r[:42]) + "…"
		}
	}

	// 决定沙箱策略与是否需要审批。
	risk := agent.AssessCommand(args.Command, tc.Scope)
	policy := sandbox.Policy{WorkspaceRoot: tc.Scope.CWD}
	needAsk := false
	askTitle := locales.ToolAskBashTitle()
	askReason := risk.Reason
	allowAlways := risk.AllowAlways
	subject := "bash:" + firstCommandWord(args.Command)

	switch {
	case args.Escalate:
		// 提权离开沙箱：任何档位都必须人点头且不允许「以后不再问」。
		policy.Mode = sandbox.ModeFullAccess
		needAsk = true
		askTitle = locales.ToolAskBashEscalateTitle()
		askReason = strings.TrimSpace(args.Reason)
		if askReason == "" {
			askReason = locales.ToolAskBashEscalateReason()
		}
		allowAlways = false
		subject = ""
	case risk.MustAskHuman:
		policy.Mode = sandbox.ModeWorkspaceWrite
		if tc.Permission == agent.PermissionFull {
			policy.Mode = sandbox.ModeFullAccess
		}
		needAsk = true
		allowAlways = false
		subject = ""
	case tc.Permission == agent.PermissionFull:
		policy.Mode = sandbox.ModeFullAccess
	case tc.Permission == agent.PermissionAsk:
		policy.Mode = sandbox.ModeReadOnly
		if !agent.IsReadOnlyCommand(args.Command) {
			needAsk = true
			policy.Mode = sandbox.ModeWorkspaceWrite
			if askReason == "" {
				askReason = locales.ToolAskBashReasonModeAsk()
			}
			allowAlways = !risk.Risky || risk.AllowAlways
		}
	default: // PermissionAuto
		policy.Mode = sandbox.ModeWorkspaceWrite
		if risk.Risky {
			needAsk = true
		}
	}

	if needAsk {
		ok, err := tc.Approve(ctx, agent.ApprovalRequest{
			ToolName:    "bash",
			Title:       askTitle,
			Summary:     label,
			Reason:      askReason,
			Detail:      args.Command,
			Subject:     subject,
			AllowAlways: allowAlways,
		})
		if err != nil || !ok {
			status := "denied"
			if ctx.Err() != nil {
				status = "stopped"
			}
			return agent.ToolOutput{Content: "用户拒绝了执行命令：" + args.Command, IsError: true, Status: status, Summary: locales.ToolSummaryDeniedRun(label)}
		}
	}

	timeout := defaultBashTimeout
	if args.TimeoutSec > 0 {
		timeout = min(time.Duration(args.TimeoutSec)*time.Second, maxBashTimeout)
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd, err := sandbox.Command(runCtx, policy, args.Command, tc.Scope.CWD)
	if err != nil {
		if errors.Is(err, sandbox.ErrUnavailable) {
			return agent.ToolOutput{
				Content: err.Error() + "。如确实需要运行，可带 escalate=true 并说明理由向用户申请提权。",
				IsError: true,
				Summary: locales.ToolSummarySandboxUnavailable(label),
			}
		}
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryStartCmdFailed()}
	}

	streamW := &liveToolWriter{emit: tc.EmitOutput}
	cmd.Stdout = streamW
	cmd.Stderr = streamW
	runErr := cmd.Run()
	streamW.Flush()
	output := truncateOutput(strings.TrimRight(streamW.String(), "\n"))
	if output == "" {
		output = "（没有输出）"
	}

	if runErr != nil {
		if ctx.Err() != nil {
			return agent.ToolOutput{
				Content: output,
				IsError: true,
				Status:  "stopped",
				Summary: locales.ToolSummaryStoppedCmd(label),
			}
		}
		if runCtx.Err() == context.DeadlineExceeded {
			return agent.ToolOutput{
				Content: fmt.Sprintf("命令超时（%s）：\n%s", timeout, output),
				IsError: true,
				Summary: locales.ToolSummaryTimeoutCmd(label),
			}
		}
		if policy.Mode != sandbox.ModeFullAccess && sandbox.LooksDenied(output) {
			output += "\n\n[提示] 命令可能被沙箱拦截；如确需访问工作区外或受限系统服务，可向用户说明原因后带 escalate=true 重新申请。"
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf("命令退出失败（%v）：\n%s", runErr, output),
			IsError: true,
			Summary: locales.ToolSummaryFailedCmd(label),
		}
	}
	summary := locales.ToolSummaryRanCmd(label)
	if desc != "" {
		summary = desc
	}
	return agent.ToolOutput{
		Content: output,
		Summary: summary,
	}
}

type liveToolWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	pending bytes.Buffer
	last    time.Time
	emit    func(string)
}

func (w *liveToolWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	var flush string
	if w.emit != nil {
		w.pending.Write(p)
		now := time.Now()
		if now.Sub(w.last) >= 80*time.Millisecond || w.pending.Len() >= 1024 {
			flush = w.pending.String()
			w.pending.Reset()
			w.last = now
		}
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
	return len(p), nil
}

func (w *liveToolWriter) Flush() {
	w.mu.Lock()
	var flush string
	if w.emit != nil && w.pending.Len() > 0 {
		flush = w.pending.String()
		w.pending.Reset()
	}
	w.mu.Unlock()
	if flush != "" {
		w.emit(flush)
	}
}

func (w *liveToolWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func firstCommandWord(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return filepath.Base(fields[0])
}
