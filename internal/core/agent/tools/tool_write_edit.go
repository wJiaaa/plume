// tool_write_edit.go 实现全能 write 与 edit 工具：覆写前先读未改 3 类校验、8 级容错编辑、BOM/CRLF 保真、写前串行队列与 scratch://。
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

// --- write ---

type writeTool struct{}

// ReadOnly 返回 false，写入文件会修改磁盘或虚拟资源。
func (writeTool) ReadOnly() bool { return false }

// Meta 返回 write 文件写入工具的元数据。
func (writeTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "write", Kind: prompt.ToolKindCreate, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 write 工具的 JSON Schema 定义。
func (writeTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "write",
		Description: "Create a new file or write full text content to a file (supports scratch:// and preserves existing BOM/CRLF). Always read an existing file completely before overwriting; prefer edit for targeted changes to large files.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":    map[string]any{"type": "string", "description": "Workspace-relative path, absolute path, or scratch:// URI"},
				"content": map[string]any{"type": "string", "description": "Complete text content to write"},
			},
			"required": []string{"path", "content"},
		},
	}
}

// Execute 校验路径与审批权限后以失败原子性方式覆写或新建目标文件并登记变更快照。
func (writeTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizePathAlias(input)
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rawInput, &args); err != nil || strings.TrimSpace(args.Path) == "" {
		return agent.ToolOutput{Content: "缺少有效的 path 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("write")}
	}
	resolvedArg, err := resolveScratchURI(tc, args.Path)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	if msg := rejectEmptyCWDRelativePath(tc.Scope, resolvedArg); msg != "" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	abs := workspace.ExpandAndAbs(tc.Scope.CWD, resolvedArg)
	shown := workspace.DisplayPath(tc.Scope.CWD, abs)

	// 审批前仅对已有读权限的目标预读旧文本供审批 Diff 展示，避免未经审批 os.Stat 探测外部路径存在性；
	// 写前先读（checkReadBeforeModify）与 TOCTOU 校验统一在审批通过并持写锁后强制执行。
	existed := false
	checkedBefore := false
	var oldText string
	var beforeHash [32]byte
	hasBeforeHash := false
	layout := textLayout{eol: "\n"}
	if workspace.CheckRead(tc.Scope, resolvedArg).Verdict == workspace.VerdictAllow {
		checkedBefore = true
		if info, statErr := os.Stat(abs); statErr == nil && !info.IsDir() {
			existed = true
			if oldBytes, rerr := os.ReadFile(abs); rerr == nil {
				beforeHash = sha256.Sum256(oldBytes)
				hasBeforeHash = true
				oldText, layout = decodeTextLayout(oldBytes)
			}
		}
	}

	// 审批前快照规范化路径，审批通过并持锁后实时比对防期间父目录/目标被软链替换（TOCTOU）。
	canonBefore := workspace.Canonical(abs)
	approvedPath, denied := checkWriteApproval(ctx, tc, "write", resolvedArg, oldText, args.Content)
	if denied != nil {
		return *denied
	}
	unlock := lockFileWritePath(approvedPath)
	defer unlock()
	if !verifyApprovedWriteTarget(tc.Scope, resolvedArg, approvedPath, canonBefore) {
		return agent.ToolOutput{Content: locales.ToolEditConflictModified(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	if afterInfo, statErr := os.Stat(approvedPath); statErr == nil && !afterInfo.IsDir() {
		if checkedBefore && !existed {
			return agent.ToolOutput{Content: locales.ToolEditConflictModified(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
		}
		existed = true
		if msg := checkReadBeforeModify(tc.Scope.DataDir, tc.SessionID, approvedPath, shown, true); msg != "" {
			return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
		}
		if hasBeforeHash {
			if curBytes, rerr := os.ReadFile(approvedPath); rerr != nil || sha256.Sum256(curBytes) != beforeHash {
				return agent.ToolOutput{Content: locales.ToolEditConflictModified(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
			}
		} else if curBytes, rerr := os.ReadFile(approvedPath); rerr == nil {
			oldText, layout = decodeTextLayout(curBytes)
		}
	}
	releaseFC, beforeSnap, beforeStat, preWarn, fcErr := tc.FileChanges.CaptureBeforeToolWrite(approvedPath, tc.Scope.DataDir)
	if fcErr != nil {
		return agent.ToolOutput{Content: fcErr.Error(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	defer releaseFC()
	if tc.Scope.ChatWorkspace && workspace.WithinOrIs(tc.Scope.CWD, approvedPath) {
		if err := workspace.EnsureScopeWorkspace(tc.Scope); err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryCreateDirFailed()}
		}
	}
	if err := os.MkdirAll(filepath.Dir(approvedPath), 0o755); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryCreateDirFailed()}
	}
	encoded := encodeTextLayout(args.Content, layout)
	if err := writeFileAtomic(approvedPath, encoded); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	changeRef := tc.FileChanges.RecordAfterToolWrite(tc.SessionID, tc.Scope.CWD, approvedPath, beforeSnap, beforeStat, string(encoded), preWarn)
	MarkFileRead(tc.Scope.DataDir, tc.SessionID, approvedPath, false, true)
	shown = workspace.DisplayPath(tc.Scope.CWD, approvedPath)
	lineCount := strings.Count(args.Content, "\n") + 1
	verb := "Created"
	if existed {
		verb = "Updated"
	}
	return agent.ToolOutput{
		Content:  fmt.Sprintf("%s %s (%d lines, %d bytes).", verb, shown, lineCount, len(encoded)),
		Summary:  locales.ToolSummaryWritePath(shown),
		DiffPath: shown,
		DiffOld:  oldText,
		DiffNew:  args.Content,
		Changes:  changeRef,
	}
}

// --- edit ---

type editTool struct{}

// ReadOnly 返回 false，编辑文件会修改磁盘内容。
func (editTool) ReadOnly() bool { return false }

// Meta 返回 edit 文件编辑工具的元数据。
func (editTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "edit", Kind: prompt.ToolKindModify, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 edit 工具的 JSON Schema 定义。
func (editTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "edit",
		Description: "Replace old_string with new_string in an existing file (supports scratch://, preserves BOM/CRLF, and tolerates minor whitespace/quote/indentation drift). Always read the file before editing.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":        map[string]any{"type": "string", "description": "File path or scratch:// URI"},
				"old_string":  map[string]any{"type": "string", "description": "Exact existing text fragment to replace"},
				"new_string":  map[string]any{"type": "string", "description": "Replacement text"},
				"replace_all": map[string]any{"type": "boolean", "description": "Replace every occurrence instead of requiring a unique match (default false)"},
			},
			"required": []string{"path", "old_string", "new_string"},
		},
	}
}

// Execute 校验先读后改与精确匹配约束，原子落盘局部文本替换并登记变更记录。
func (editTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	rawInput := normalizePathAlias(input)
	var args struct {
		Path       string `json:"path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal(rawInput, &args); err != nil || strings.TrimSpace(args.Path) == "" || args.OldString == "" {
		return agent.ToolOutput{Content: "缺少有效的 path 或 old_string 参数", IsError: true, Summary: locales.ToolSummaryInvalidArgs("edit")}
	}
	resolvedArg, err := resolveScratchURI(tc, args.Path)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	if msg := rejectEmptyCWDRelativePath(tc.Scope, resolvedArg); msg != "" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	// 编辑前先校验读权限，防止审批前借匹配报错探测敏感文件内容；审批通过后再持写锁复核防跨审批阻塞。
	abs, readDenied := checkReadApproval(ctx, tc, "edit", resolvedArg)
	if readDenied != nil {
		return *readDenied
	}

	shown := workspace.DisplayPath(tc.Scope.CWD, abs)
	if msg := checkReadBeforeModify(tc.Scope.DataDir, tc.SessionID, abs, shown, false); msg != "" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryEditConflict()}
	}

	raw, err := os.ReadFile(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	beforeHash := sha256.Sum256(raw)
	oldText, layout := decodeTextLayout(raw)
	normOld := strings.ReplaceAll(args.OldString, "\r\n", "\n")
	normNew := strings.ReplaceAll(args.NewString, "\r\n", "\n")

	newText, count, _, errMsg := applyFuzzyEdit(oldText, normOld, normNew, args.ReplaceAll)
	if errMsg != "" {
		summary := locales.ToolSummaryMatchNotFound()
		if strings.Contains(errMsg, "次") || strings.Contains(errMsg, "歧义") {
			summary = locales.ToolSummaryMatchNotUnique()
		}
		return agent.ToolOutput{Content: errMsg, IsError: true, Summary: summary}
	}

	canonBefore := workspace.Canonical(abs)
	approvedPath, denied := checkWriteApproval(ctx, tc, "edit", resolvedArg, oldText, newText)
	if denied != nil {
		return *denied
	}
	unlock := lockFileWritePath(approvedPath)
	defer unlock()
	if !verifyApprovedWriteTarget(tc.Scope, resolvedArg, approvedPath, canonBefore) {
		return agent.ToolOutput{Content: locales.ToolEditConflictModified(), IsError: true, Summary: locales.ToolSummaryEditConflict()}
	}
	if afterRaw, rerr := os.ReadFile(approvedPath); rerr != nil || sha256.Sum256(afterRaw) != beforeHash {
		return agent.ToolOutput{Content: locales.ToolEditConflictModified(), IsError: true, Summary: locales.ToolSummaryEditConflict()}
	}
	releaseFC, beforeSnap, beforeStat, preWarn, fcErr := tc.FileChanges.CaptureBeforeToolWrite(approvedPath, tc.Scope.DataDir)
	if fcErr != nil {
		return agent.ToolOutput{Content: fcErr.Error(), IsError: true, Summary: locales.ToolSummarySaveFailed()}
	}
	defer releaseFC()

	encoded := encodeTextLayout(newText, layout)
	if err := writeFileAtomic(approvedPath, encoded); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFailed()}
	}
	changeRef := tc.FileChanges.RecordAfterToolWrite(tc.SessionID, tc.Scope.CWD, approvedPath, beforeSnap, beforeStat, string(encoded), preWarn)
	MarkFileRead(tc.Scope.DataDir, tc.SessionID, approvedPath, false, true)
	shown = workspace.DisplayPath(tc.Scope.CWD, approvedPath)
	echo := formatChangedEcho(oldText, newText)
	msg := fmt.Sprintf("已更新 %s（替换 %d 处）。", shown, count)
	if echo != "" {
		msg += "\n" + echo
	}
	return agent.ToolOutput{
		Content:  msg,
		Summary:  locales.ToolSummaryEditPath(shown),
		DiffPath: shown,
		DiffOld:  oldText,
		DiffNew:  newText,
		Changes:  changeRef,
	}
}

func stripCommonIndent(lines []string) []string {
	minInd := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		ind := leadingSpacesLen(l)
		if minInd < 0 || ind < minInd {
			minInd = ind
		}
	}
	if minInd <= 0 {
		return append([]string(nil), lines...)
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if len(l) >= minInd {
			out[i] = l[minInd:]
		} else {
			out[i] = strings.TrimLeft(l, " \t")
		}
	}
	return out
}

func leadingSpacesLen(s string) int {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func reindentReplacement(origMatched, oldStr, newStr string) string {
	origLines := strings.Split(origMatched, "\n")
	oldLines := strings.Split(oldStr, "\n")
	origIndent := commonIndentPrefix(origLines)
	oldIndent := commonIndentPrefix(oldLines)
	if origIndent == oldIndent {
		return newStr
	}
	newLines := strings.Split(newStr, "\n")
	if !hasNonEmptyLine(newLines) || commonIndentPrefix(newLines) != oldIndent {
		return newStr
	}
	for i, l := range newLines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		newLines[i] = origIndent + strings.TrimPrefix(l, oldIndent)
	}
	return strings.Join(newLines, "\n")
}

func hasNonEmptyLine(lines []string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			return true
		}
	}
	return false
}

func unescapeReplacementBasic(oldStr, newStr string) string {
	return toolsruntime.UnescapeReplacementBasic(oldStr, newStr, unescapeBasicLiterals)
}

func commonIndentPrefix(lines []string) string {
	best := ""
	first := true
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		pref := l[:leadingSpacesLen(l)]
		if first {
			best = pref
			first = false
			continue
		}
		n := min(len(best), len(pref))
		k := 0
		for k < n && best[k] == pref[k] {
			k++
		}
		best = best[:k]
	}
	return best
}
