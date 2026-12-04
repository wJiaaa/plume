// tool_file.go 实现工作区内文件读取、写入与精确局部替换工具（read / write / edit）。
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/locales"
)

// --- read ---

type readTool struct{}

func (readTool) ReadOnly() bool { return true }

// Meta 返回 read 文件读取工具的元数据。
func (readTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "read", Kind: prompt.ToolKindView, Plugin: "plume.tools", Builtin: true}
}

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
	// 支持直接只读解析 artifact:// 与 scratch:// 等已注册资源协议，免文件审批且自带安全边界隔离。
	if tc != nil && tc.Resources != nil && tc.Resources.CanResolve(args.Path) {
		res, err := tc.Resources.Resolve(ctx, args.Path, resources.Scope{SessionID: tc.SessionID})
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadFailed(args.Path)}
		}
		text, lineCount := formatLineNumberedSlice(res.Content, res.URL, args.Offset, args.Limit)
		if res.Origin != "" {
			text = fmt.Sprintf("<resource url=%q origin=%q>\n%s\n</resource>", res.URL, res.Origin, text)
		}
		return agent.ToolOutput{Content: text, Summary: locales.ToolSummaryReadPathLines(res.URL, lineCount)}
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
	shown := workspace.DisplayPath(tc.Scope.CWD, abs)
	text, lineCount := formatLineNumberedSlice(string(raw), shown, args.Offset, args.Limit)
	if tc == nil || tc.Artifacts == nil {
		text = truncateOutput(text)
	}
	return agent.ToolOutput{
		Content: text,
		Summary: locales.ToolSummaryReadPathLines(shown, lineCount),
	}
}

func formatLineNumberedSlice(raw, shown string, offset, limit int) (string, int) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	start := max(1, offset)
	if limit <= 0 {
		limit = defaultReadLines
	}
	if limit > maxReadLines {
		limit = maxReadLines
	}
	if start > len(lines) {
		return fmt.Sprintf("%s 共 %d 行，offset=%d 超出范围。", shown, len(lines), start), 0
	}
	end := min(len(lines), start-1+limit)
	var b strings.Builder
	for i := start - 1; i < end; i++ {
		fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
	}
	if end < len(lines) {
		fmt.Fprintf(&b, "\n…（已显示第 %d–%d 行，共 %d 行）", start, end, len(lines))
	}
	return b.String(), end - (start - 1)
}

// --- write ---

type writeTool struct{}

func (writeTool) ReadOnly() bool { return false }

// Meta 返回 write 文件写入工具的元数据。
func (writeTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "write", Kind: prompt.ToolKindCreate, Plugin: "plume.tools", Builtin: true}
}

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
	// 仅在读权限已允许时预读旧内容以生成 diff 预览，避免审批前读取敏感或工作区外文件。
	var oldText string
	if workspace.CheckRead(tc.Scope, args.Path).Verdict == workspace.VerdictAllow {
		if oldBytes, err := os.ReadFile(abs); err == nil {
			oldText = string(oldBytes)
		}
	}

	approvedPath, denied := checkWriteApproval(ctx, tc, "write", args.Path, oldText, args.Content)
	if denied != nil {
		return *denied
	}
	if err := os.MkdirAll(filepath.Dir(approvedPath), 0o755); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryCreateDirFailed()}
	}
	if err := writeFileAtomic(approvedPath, []byte(args.Content)); err != nil {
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

// Meta 返回 edit 文件编辑工具的元数据。
func (editTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "edit", Kind: prompt.ToolKindModify, Plugin: "plume.tools", Builtin: true}
}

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
	// 编辑前先校验读权限，防止在写审批前通过匹配报错探测工作区外或敏感文件内容。
	abs, readDenied := checkReadApproval(ctx, tc, "edit", args.Path)
	if readDenied != nil {
		return *readDenied
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	beforeHash := sha256.Sum256(raw)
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
	// 审批后写前复核路径一致与文件内容哈希，防止等待人工审批期间用户修改或软链替换（TOCTOU）。
	if workspace.Canonical(approvedPath) != workspace.Canonical(abs) {
		return agent.ToolOutput{
			Content: locales.ToolEditConflictModified(),
			IsError: true,
			Summary: locales.ToolSummaryEditConflict(),
		}
	}
	if afterRaw, rerr := os.ReadFile(approvedPath); rerr != nil || sha256.Sum256(afterRaw) != beforeHash {
		return agent.ToolOutput{
			Content: locales.ToolEditConflictModified(),
			IsError: true,
			Summary: locales.ToolSummaryEditConflict(),
		}
	}
	if err := writeFileAtomic(approvedPath, []byte(newText)); err != nil {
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

// writeFileAtomic 通过同目录唯一临时文件与重命名原子写入，避免固定临时名被软链劫持，并保留已有文件权限。
func writeFileAtomic(target string, data []byte) error {
	perm := os.FileMode(0o644)
	if info, err := os.Stat(target); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".plume-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
