// tool.go 实现 lsp 工具 Schema、参数解析归一化、9 大语义操作分派与服务器缺失/冷启动降级（rename 坚决拒绝降级）。
package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
)

// Operation 枚举 lsp 工具支持的全部 9 种语言服务操作。
type Operation string

// OpDefinition 等常量枚举 LSP 工具支持的语义查询与重命名操作名。
const (
	OpDefinition      Operation = "definition"
	OpReferences      Operation = "references"
	OpHover           Operation = "hover"
	OpDocumentSymbol  Operation = "documentSymbol"
	OpWorkspaceSymbol Operation = "workspaceSymbol"
	OpImplementation  Operation = "implementation"
	OpCallHierarchy   Operation = "callHierarchy"
	OpDiagnostics     Operation = "diagnostics"
	OpRename          Operation = "rename"
)

// PermissionClass 标识工具操作所属权限类别（查询类对齐 read，rename 归写类）。
type PermissionClass string

// PermissionRead 与 PermissionWrite 区分 LSP 操作属于只读查询还是写入修改。
const (
	PermissionRead  PermissionClass = "read"
	PermissionWrite PermissionClass = "write"
)

// OperationPermissionClass 返回指定操作对应的权限类别；rename 始终按写类权限管控。
func OperationPermissionClass(op Operation) PermissionClass {
	if normalizeOperation(string(op)) == OpRename {
		return PermissionWrite
	}
	return PermissionRead
}

// ToolRequest 表示一次 lsp 工具执行的结构化入参。
type ToolRequest struct {
	Operation          Operation `json:"operation"`
	Path               string    `json:"path,omitempty"`
	Symbol             string    `json:"symbol,omitempty"`
	Line               int       `json:"line,omitempty"`      // 1-based
	Character          int       `json:"character,omitempty"` // 1-based
	Query              string    `json:"query,omitempty"`
	Language           string    `json:"language,omitempty"`
	NewName            string    `json:"new_name,omitempty"`
	Direction          string    `json:"direction,omitempty"` // incoming | outgoing | both
	IncludeDeclaration *bool     `json:"include_declaration,omitempty"`
	Apply              bool      `json:"apply,omitempty"` // rename 默认只读预览（对齐原版），true 时应用更改
}

// ResultDetails 记录工具结果的结构化元数据（供转录卡片与评测读取 confidence 等信息）。
type ResultDetails struct {
	Operation     Operation `json:"operation"`
	Language      Language  `json:"language,omitempty"`
	Server        string    `json:"server,omitempty"`
	Confidence    string    `json:"confidence"` // "exact" | "text" | "degraded"
	Degraded      bool      `json:"degraded,omitempty"`
	DegradeReason string    `json:"degrade_reason,omitempty"`
	Count         int       `json:"count,omitempty"`
	Symbol        string    `json:"symbol,omitempty"`
	ModifiedFiles []string  `json:"modified_files,omitempty"`
}

// ToolResult 为一次 lsp 工具执行的标准输出（可直接映射至 agent.ToolOutput）。
type ToolResult struct {
	Output     string
	IsError    bool
	Summary    string
	Permission PermissionClass
	Details    ResultDetails
}

// ExecuteOptions 传递执行上下文所需的工作区根目录与权限校验器。
type ExecuteOptions struct {
	WorkspaceRoot string
	Authorizer    Authorizer
}

// ParseToolRequest 解析并归一化 JSON 入参（兼容 camelCase 与 snake_case 常见别名）。
func ParseToolRequest(raw json.RawMessage) (ToolRequest, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ToolRequest{}, fmt.Errorf("invalid lsp arguments JSON: %w", err)
	}
	aliases := map[string]string{
		"op": "operation", "file": "path", "filePath": "path", "file_path": "path",
		"col": "character", "column": "character", "newName": "new_name",
		"includeDeclaration": "include_declaration",
	}
	for alias, canon := range aliases {
		if _, exists := m[canon]; !exists {
			if v, ok := m[alias]; ok {
				m[canon] = v
			}
		}
	}
	norm, err := json.Marshal(m)
	if err != nil {
		return ToolRequest{}, err
	}
	var req ToolRequest
	if err := json.Unmarshal(norm, &req); err != nil {
		return ToolRequest{}, fmt.Errorf("decode lsp arguments: %w", err)
	}
	req.Operation = normalizeOperation(string(req.Operation))
	return req, nil
}

func normalizeOperation(raw string) Operation {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "definition", "def":
		return OpDefinition
	case "references", "refs":
		return OpReferences
	case "hover":
		return OpHover
	case "documentsymbol", "document_symbol":
		return OpDocumentSymbol
	case "workspacesymbol", "workspace_symbol":
		return OpWorkspaceSymbol
	case "implementation", "impl":
		return OpImplementation
	case "callhierarchy", "call_hierarchy":
		return OpCallHierarchy
	case "diagnostics", "diagnostic", "diags":
		return OpDiagnostics
	case "rename":
		return OpRename
	default:
		return Operation(strings.TrimSpace(raw))
	}
}

// ExecuteTool 执行一次 lsp 工具调用，处理读写权限对齐、懒启动、慢启动首问降级、缺服降级与 rename 强拒。
func (m *Manager) ExecuteTool(ctx context.Context, req ToolRequest, opts ExecuteOptions) ToolResult {
	op := normalizeOperation(string(req.Operation))
	perm := OperationPermissionClass(op)
	label := firstNonEmpty(req.Symbol, req.Query, filepath.Base(strings.TrimSpace(req.Path)))
	summary := formatToolSummary(op, label)
	fail := func(msg string, det ResultDetails) ToolResult {
		det.Operation = op
		return ToolResult{Output: msg, IsError: true, Summary: summary, Permission: perm, Details: det}
	}
	if m == nil {
		return fail("LSP 管理器未初始化。", ResultDetails{Confidence: "degraded"})
	}
	if op == OpWorkspaceSymbol {
		return m.execWorkspaceSymbol(ctx, req, opts, summary)
	}
	if strings.TrimSpace(req.Path) == "" {
		return fail(fmt.Sprintf("操作 %s 缺少必需参数 path。", op), ResultDetails{Confidence: "degraded"})
	}
	lang, _, ok := DetectLanguage(req.Path)
	if !ok {
		return fail(fmt.Sprintf("文件 %s 所属语言暂不支持 LSP。", filepath.Base(req.Path)), ResultDetails{Confidence: "degraded"})
	}
	allowLocal := m.opts.AllowProjectBinaries && !isReadOnlyAuthorizer(opts.Authorizer)
	if op == OpRename {
		if isReadOnlyAuthorizer(opts.Authorizer) {
			return fail(fmt.Sprintf("%v: 计划模式（只读）下禁止执行 LSP rename 写操作。", ErrUnauthorized), ResultDetails{Language: lang, Confidence: "degraded", Symbol: req.Symbol})
		}
		if strings.TrimSpace(req.NewName) == "" {
			return fail("rename 操作缺少必需参数 new_name。", ResultDetails{Language: lang, Confidence: "degraded"})
		}
		// 缺服或冷启动时先拒绝，避免无谓触发审批；写审批统一收口到 ApplyWorkspaceEdit，消除主文件双重审批。
		cli, acqErr := m.acquireWithPolicy(ctx, opts.WorkspaceRoot, lang, allowLocal)
		if acqErr != nil {
			return m.handleAcquireDegrade(ctx, op, req, opts, lang, acqErr, summary)
		}
		absPath, err := authorizeReadTarget(ctx, req.Path, opts)
		if err != nil {
			return fail(err.Error(), ResultDetails{Language: lang, Confidence: "degraded", Symbol: req.Symbol})
		}
		rawBytes, err := os.ReadFile(absPath)
		if err != nil {
			return fail(fmt.Sprintf("读取文件失败：%v", err), ResultDetails{Language: lang, Confidence: "degraded"})
		}
		content := string(rawBytes)
		pos, posErr := resolveRequestPosition(op, content, req)
		if posErr != nil {
			return fail(posErr.Error(), ResultDetails{Language: lang, Confidence: "degraded", Symbol: req.Symbol})
		}
		reqCtx, cancel := context.WithTimeout(ctx, m.opts.RequestTimeout)
		defer cancel()
		return m.dispatchReadyOp(reqCtx, cli, op, req, opts, lang, absPath, content, pos, summary)
	}

	absPath, err := authorizeReadTarget(ctx, req.Path, opts)
	if err != nil {
		return fail(err.Error(), ResultDetails{Language: lang, Confidence: "degraded", Symbol: req.Symbol})
	}
	rawBytes, err := os.ReadFile(absPath)
	if err != nil {
		return fail(fmt.Sprintf("读取文件失败：%v", err), ResultDetails{Language: lang, Confidence: "degraded"})
	}
	content := string(rawBytes)

	pos, posErr := resolveRequestPosition(op, content, req)
	if posErr != nil {
		return fail(posErr.Error(), ResultDetails{Language: lang, Confidence: "degraded", Symbol: req.Symbol})
	}

	cli, acqErr := m.acquireWithPolicy(ctx, opts.WorkspaceRoot, lang, allowLocal)
	if acqErr != nil {
		return m.handleAcquireDegrade(ctx, op, req, opts, lang, acqErr, summary)
	}

	reqCtx, cancel := context.WithTimeout(ctx, m.opts.RequestTimeout)
	defer cancel()
	return m.dispatchReadyOp(reqCtx, cli, op, req, opts, lang, absPath, content, pos, summary)
}

func (m *Manager) handleAcquireDegrade(
	ctx context.Context, op Operation, req ToolRequest, opts ExecuteOptions, lang Language, acqErr error, summary string,
) ToolResult {
	starting := errors.Is(acqErr, ErrServerStarting)
	missing := errors.Is(acqErr, ErrServerNotFound)
	det := ResultDetails{Operation: op, Language: lang, Confidence: "degraded", Degraded: true, Symbol: req.Symbol}
	if op == OpRename {
		det.DegradeReason = "rename_requires_server"
		msg := fmt.Sprintf("拒绝执行 rename：缺少 %s 语言服务器，绝不降级为文本替换。\n%s", LanguageDisplayName(lang), InstallHint(lang))
		if starting {
			msg = fmt.Sprintf("拒绝执行 rename：%s 语言服务器正在后台冷启动，文本替换极易遗漏别名导入与作用域遮蔽，请稍后重试。", LanguageDisplayName(lang))
		}
		return ToolResult{Output: msg, IsError: true, Summary: summary, Permission: PermissionWrite, Details: det}
	}

	query := firstNonEmpty(req.Symbol, req.Query)
	if (op == OpReferences || op == OpDefinition || op == OpWorkspaceSymbol) && (missing || starting) && query != "" {
		canRead := resolveQuietReadFilter(opts.WorkspaceRoot, opts.Authorizer)
		matches, trunc, searchErr := FallbackTextSearch(ctx, opts.WorkspaceRoot, lang, query, defaultFallbackLimit, canRead)
		if searchErr != nil {
			return ToolResult{Output: fmt.Sprintf("降级文本搜索失败：%v", searchErr), IsError: true, Summary: summary, Permission: PermissionRead, Details: det}
		}
		det.Confidence, det.Count = "text", len(matches)
		if starting {
			det.DegradeReason = "server_starting"
		} else {
			det.DegradeReason = "server_missing"
		}
		return ToolResult{
			Output:  formatTextFallbackOutput(opts.WorkspaceRoot, lang, query, matches, trunc, starting),
			Summary: summary, Permission: PermissionRead, Details: det,
		}
	}

	if starting {
		det.DegradeReason = "server_starting"
		msg := fmt.Sprintf("%s 语言服务器正在后台冷启动，本次请求已快速返回；后台初始化仍在进行，请稍后重试即可使用精确 LSP 查询。", LanguageDisplayName(lang))
		return ToolResult{Output: msg, Summary: summary, Permission: PermissionRead, Details: det}
	}
	det.DegradeReason = "server_unavailable"
	return ToolResult{Output: acqErr.Error(), IsError: true, Summary: summary, Permission: PermissionRead, Details: det}
}

func (m *Manager) dispatchReadyOp(
	ctx context.Context, cli *Client, op Operation, req ToolRequest, opts ExecuteOptions,
	lang Language, absPath, content string, pos Position, summary string,
) ToolResult {
	perm := OperationPermissionClass(op)
	canRead := resolveQuietReadFilter(opts.WorkspaceRoot, opts.Authorizer)
	det := ResultDetails{Operation: op, Language: lang, Server: cli.Spec().Name, Confidence: "exact", Symbol: req.Symbol}
	fail := func(err error) ToolResult {
		return ToolResult{Output: fmt.Sprintf("LSP %s 失败：%v", op, err), IsError: true, Summary: summary, Permission: perm, Details: det}
	}

	switch op {
	case OpDefinition, OpImplementation:
		var (
			locs []Location
			err  error
		)
		if op == OpDefinition {
			locs, err = cli.Definition(ctx, absPath, content, pos)
		} else {
			locs, err = cli.Implementation(ctx, absPath, content, pos)
		}
		if err != nil {
			return fail(err)
		}
		det.Count = len(locs)
		return ToolResult{Output: formatLocations(opts.WorkspaceRoot, string(op), locs, canRead), Summary: summary, Permission: perm, Details: det}

	case OpReferences:
		incDecl := req.IncludeDeclaration == nil || *req.IncludeDeclaration
		locs, err := cli.References(ctx, absPath, content, pos, incDecl)
		if err != nil {
			return fail(err)
		}
		det.Count = len(locs)
		return ToolResult{Output: formatLocations(opts.WorkspaceRoot, "references", locs, canRead), Summary: summary, Permission: perm, Details: det}

	case OpHover:
		h, err := cli.Hover(ctx, absPath, content, pos)
		if err != nil {
			return fail(err)
		}
		text := ""
		if h != nil {
			text = extractMarkupText(h.Contents)
		}
		if text == "" {
			text = "该位置无悬停类型或文档信息。"
		}
		return ToolResult{Output: text, Summary: summary, Permission: perm, Details: det}

	case OpDocumentSymbol:
		tree, flat, err := cli.DocumentSymbol(ctx, absPath, content)
		if err != nil {
			return fail(err)
		}
		out, count := formatDocSymbols(workspace.DisplayPath(opts.WorkspaceRoot, absPath), tree, flat)
		det.Count = count
		return ToolResult{Output: out, Summary: summary, Permission: perm, Details: det}

	case OpCallHierarchy:
		items, in, out, err := cli.CallHierarchy(ctx, absPath, content, pos, req.Direction)
		if err != nil {
			return fail(err)
		}
		det.Count = len(in) + len(out)
		return ToolResult{Output: formatCallHierarchy(opts.WorkspaceRoot, items, in, out), Summary: summary, Permission: perm, Details: det}

	case OpDiagnostics:
		_, prevSeq := cli.CachedDiagnostics(absPath)
		if _, err := cli.SyncDocument(ctx, absPath, content, true); err != nil {
			return fail(err)
		}
		diags, _ := cli.WaitDiagnostics(ctx, absPath, prevSeq, m.opts.PostWriteTimeout)
		shown := workspace.DisplayPath(opts.WorkspaceRoot, absPath)
		formatted, _, total := FormatDiagnosticsForFile(shown, diags, false, 50)
		det.Count = total
		if formatted == "" {
			formatted = fmt.Sprintf("%s 无诊断问题。", shown)
		}
		return ToolResult{Output: formatted, Summary: summary, Permission: perm, Details: det}

	case OpRename:
		edit, err := cli.Rename(ctx, absPath, content, pos, strings.TrimSpace(req.NewName))
		if err != nil {
			return fail(err)
		}
		if req.Apply {
			msg, modified, err := ApplyWorkspaceEdit(ctx, opts.WorkspaceRoot, edit, opts.Authorizer)
			if err != nil {
				return fail(err)
			}
			det.Count, det.ModifiedFiles = len(modified), modified
			return ToolResult{Output: msg, Summary: summary, Permission: perm, Details: det}
		}
		preview, _, totalEdits, err := FormatWorkspaceEditPreview(opts.WorkspaceRoot, edit, canRead)
		if err != nil {
			return fail(err)
		}
		det.Count = totalEdits
		return ToolResult{Output: preview, Summary: summary, Permission: perm, Details: det}

	default:
		return ToolResult{Output: fmt.Sprintf("不支持的 lsp 操作：%s", op), IsError: true, Summary: summary, Permission: perm, Details: det}
	}
}

func degradedWorkspaceSymbolError(msg, summary string) ToolResult {
	return ToolResult{
		Output:     msg,
		IsError:    true,
		Summary:    summary,
		Permission: PermissionRead,
		Details: ResultDetails{
			Operation:  OpWorkspaceSymbol,
			Confidence: "degraded",
		},
	}
}

func (m *Manager) execWorkspaceSymbol(ctx context.Context, req ToolRequest, opts ExecuteOptions, summary string) ToolResult {
	query := firstNonEmpty(req.Query, req.Symbol)
	if query == "" {
		return degradedWorkspaceSymbolError("workspaceSymbol 缺少 query 参数。", summary)
	}
	lang, ok := inferWorkspaceLanguage(req, opts.WorkspaceRoot)
	if !ok {
		return degradedWorkspaceSymbolError("无法推断工作区语言，请提供 path 或 language 参数。", summary)
	}
	allowLocal := m.opts.AllowProjectBinaries && !isReadOnlyAuthorizer(opts.Authorizer)
	cli, err := m.acquireWithPolicy(ctx, opts.WorkspaceRoot, lang, allowLocal)
	if err != nil {
		return m.handleAcquireDegrade(ctx, OpWorkspaceSymbol, req, opts, lang, err, summary)
	}
	reqCtx, cancel := context.WithTimeout(ctx, m.opts.RequestTimeout)
	defer cancel()
	syms, err := cli.WorkspaceSymbol(reqCtx, query)
	det := ResultDetails{Operation: OpWorkspaceSymbol, Language: lang, Server: cli.Spec().Name, Confidence: "exact", Symbol: query, Count: len(syms)}
	if err != nil {
		return ToolResult{Output: fmt.Sprintf("LSP workspaceSymbol 失败：%v", err), IsError: true, Summary: summary, Permission: PermissionRead, Details: det}
	}
	return ToolResult{Output: formatWorkspaceSymbols(opts.WorkspaceRoot, query, syms), Summary: summary, Permission: PermissionRead, Details: det}
}
