// tool_write_edit.go 实现全能 write 与 edit 工具：覆写前先读未改 3 类校验、8 级容错编辑、BOM/CRLF 保真、写前串行队列与 scratch://。
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	toolsruntime "plume/internal/core/agent/tools/runtime"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

var reportMarkdown = regexp.MustCompile(`(?i)^(REPORT|SUMMARY|FINDINGS|ANALYSIS).*\.md$`)

func rejectSubagentReportMarkdown(tc *agent.ToolContext, rawPath, absPath string) string {
	if tc == nil || !tc.IsSubagent || strings.HasPrefix(strings.TrimSpace(rawPath), "scratch://") {
		return ""
	}
	if reportMarkdown.MatchString(filepath.Base(absPath)) {
		return "子代理不应在工作区写入临时报告 Markdown 文件，请直接将结论包含在最终回复正文中（如需中间草稿可写到 scratch://）。"
	}
	return ""
}

type writeSnapshot struct {
	exists bool
	hash   [32]byte
	text   string
	layout textLayout
}

// loadWriteSnapshot 用相同的常规文件检查保护审批预览和持锁后的写前复核。
func loadWriteSnapshot(abs, shown string, preview *writeSnapshot) (*writeSnapshot, error) {
	info, err := os.Stat(abs)
	if os.IsNotExist(err) {
		return &writeSnapshot{layout: textLayout{eol: "\n"}}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := validateReadFile(info, shown); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	if preview != nil && preview.exists && preview.hash == hash {
		return preview, nil
	}
	text, layout := decodeTextLayout(raw)
	return &writeSnapshot{exists: true, hash: hash, text: text, layout: layout}, nil
}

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
	if msg := rejectSubagentReportMarkdown(tc, args.Path, abs); msg != "" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	shown := workspace.DisplayPath(tc.Scope.CWD, abs)

	// 只有预先获得读权限的目标才可在审批卡上显示旧文本。
	var preview *writeSnapshot
	if workspace.CheckRead(tc.Scope, resolvedArg).Verdict == workspace.VerdictAllow {
		preview, err = loadWriteSnapshot(abs, shown, nil)
		if err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
		}
	}
	var oldText string
	if preview != nil {
		oldText = preview.text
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
	current, err := loadWriteSnapshot(approvedPath, shown, preview)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	if preview != nil && (preview.exists != current.exists || preview.hash != current.hash) {
		return agent.ToolOutput{Content: locales.ToolEditConflictModified(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	if current.exists {
		verdict := checkReadBeforeModify(tc.Scope.DataDir, tc.SessionID, approvedPath, shown, true, current.hash)
		if verdict.errMsg != "" {
			return agent.ToolOutput{Content: verdict.errMsg, IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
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
	encoded := encodeTextLayout(args.Content, current.layout)
	if err := writeFileAtomic(approvedPath, encoded); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummarySaveFileFailed()}
	}
	changeRef := tc.FileChanges.RecordAfterToolWrite(tc.SessionID, tc.Scope.CWD, approvedPath, beforeSnap, beforeStat, string(encoded), preWarn)
	markFileRead(tc.Scope.DataDir, tc.SessionID, approvedPath, readFileRecord{IsText: true}, encoded)
	shown = workspace.DisplayPath(tc.Scope.CWD, approvedPath)
	lineCount := strings.Count(args.Content, "\n") + 1
	verb := "Created"
	if current.exists {
		verb = "Updated"
	}
	return agent.ToolOutput{
		Content:  fmt.Sprintf("%s %s (%d lines, %d bytes).", verb, shown, lineCount, len(encoded)),
		Summary:  locales.ToolSummaryWritePath(shown),
		DiffPath: shown,
		DiffOld:  current.text,
		DiffNew:  args.Content,
		Changes:  changeRef,
	}
}

// edit 需在内存中同时保留原文、匹配位置和新文本，限制单次编辑的输入规模。
const editMaxFileBytes = 10 * 1024 * 1024

func statEditableFile(abs, shown string) error {
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if info.Size() > editMaxFileBytes {
		return fmt.Errorf("%s 文件大小超过 10 MiB 编辑上限，请改用脚本或分段处理。", shown)
	}
	return validateReadFile(info, shown)
}

type editOptions struct {
	replaceAll bool
	staleDisk  bool
}

func tryApplyEditText(oldText, normOld, normNew string, opts editOptions) (string, int, matchStrategy, string) {
	if !opts.staleDisk {
		return applyFuzzyEdit(oldText, normOld, normNew, opts.replaceAll)
	}
	// 外部修改后仅接受明确指定的精确替换，绝不尝试后续容错策略。
	spans := findAllExactSpans(oldText, normOld)
	if len(spans) == 0 || (!opts.replaceAll && len(spans) != 1) {
		return "", 0, "", "该文件自上次读取后已被外部修改，请先重新 read 获取最新内容后再改。"
	}
	if normOld == normNew {
		return "", 0, "", "old_string 与 new_string 完全相同，未产生任何改动。"
	}
	return commitSpans(oldText, spans, normOld, normNew, stratExact, opts.replaceAll)
}

func isFuzzyEditStrategy(strat matchStrategy) bool {
	return strat == stratLineTrimmed || strat == stratIndentFlexible || strat == stratBlockAnchor
}

func buildEditDetails(strat matchStrategy, staleDisk bool) json.RawMessage {
	det, _ := json.Marshal(map[string]any{
		"kind":           "edit",
		"matchStrategy":  string(strat),
		"staleRecovered": staleDisk,
	})
	return det
}

func formatEditNotices(strat matchStrategy, staleDisk bool) string {
	var b strings.Builder
	if isFuzzyEditStrategy(strat) {
		fmt.Fprintf(&b, "\n[提示] 本次编辑经 %s 容错匹配命中，请核对上方修改回显确认内容准确。", strat)
	}
	if staleDisk {
		b.WriteString("\n[提示] 该文件自上次 read 后曾被外部修改，本次 edit 已按精确匹配安全应用；文件包含其他未在上下文中的改动，后续依赖周边内容的编辑请先重新 read。")
	}
	return b.String()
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
		Description: "Replace old_string with new_string in an existing file (supports scratch://, preserves BOM/CRLF, and tolerates minor whitespace/quote/indentation drift). Always read the file before editing. Only UTF-8 files up to 10 MiB are editable. After external changes only exact matches are accepted.",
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
	if err := statEditableFile(abs, shown); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	if _, msg := classifyUnreadableBytes(raw); msg != "" {
		return agent.ToolOutput{Content: msg, IsError: true, Summary: locales.ToolSummaryReadTargetFailed()}
	}
	beforeHash := sha256.Sum256(raw)
	verdict := checkReadBeforeModify(tc.Scope.DataDir, tc.SessionID, abs, shown, false, beforeHash)
	if verdict.errMsg != "" {
		return agent.ToolOutput{Content: verdict.errMsg, IsError: true, Summary: locales.ToolSummaryEditConflict()}
	}
	oldText, layout := decodeTextLayout(raw)
	normOld := strings.ReplaceAll(args.OldString, "\r\n", "\n")
	normNew := strings.ReplaceAll(args.NewString, "\r\n", "\n")

	newText, count, strat, errMsg := tryApplyEditText(oldText, normOld, normNew, editOptions{replaceAll: args.ReplaceAll, staleDisk: verdict.staleDisk})
	if errMsg != "" {
		summary := locales.ToolSummaryMatchNotFound()
		if verdict.staleDisk {
			summary = locales.ToolSummaryEditConflict()
		} else if strings.Contains(errMsg, "次") || strings.Contains(errMsg, "歧义") {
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
	if err := statEditableFile(approvedPath, shown); err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: locales.ToolSummaryEditConflict()}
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
	markFileRead(tc.Scope.DataDir, tc.SessionID, approvedPath, readFileRecord{IsText: true}, encoded)
	shown = workspace.DisplayPath(tc.Scope.CWD, approvedPath)
	echo := formatChangedEcho(oldText, newText)
	msg := fmt.Sprintf("已更新 %s（替换 %d 处）。", shown, count)
	if echo != "" {
		msg += "\n" + echo
	}
	msg += formatEditNotices(strat, verdict.staleDisk)
	return agent.ToolOutput{
		Content:  msg,
		Summary:  locales.ToolSummaryEditPath(shown),
		DiffPath: shown,
		DiffOld:  oldText,
		DiffNew:  newText,
		Changes:  changeRef,
		Details:  buildEditDetails(strat, verdict.staleDisk),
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
