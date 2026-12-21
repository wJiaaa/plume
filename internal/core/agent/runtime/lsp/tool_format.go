// tool_format.go 实现与 read/write 对齐的权限校验器 ScopeAuthorizer、工作区语言推断及 LSP 结果可读格式化。
package lsp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/redact"
)

// ApprovalPrompt 传递需宿主人工确认的读写审批信息（与 agent.ApprovalRequest 一一对应）。
type ApprovalPrompt struct {
	Write       bool
	Path        string
	DisplayPath string
	Reason      string
	Subject     string
	Plugin      string
	AllowAlways bool
}

// Authorizer 抽象工作区读写门禁，确保 lsp 与内置 read / write 工具遵循同一安全边界。
type Authorizer interface {
	AuthorizeRead(ctx context.Context, rawPath string) (absPath string, err error)
	AuthorizeWrite(ctx context.Context, rawPath string, reason string) (absPath string, err error)
	CanReadQuiet(absPath string) bool
}

// ScopeAuthorizer 基于 workspace.Scope 与 approval 三档矩阵实现的标准权限校验器。
type ScopeAuthorizer struct {
	Scope             workspace.Scope
	Permission        approval.PermissionMode
	EffectiveReadOnly bool
	Ask               func(ctx context.Context, prompt ApprovalPrompt) (bool, error)
}

// AuthorizeRead 按 read 工具完全一致的边界与三档审批矩阵校验读权限。
func (a *ScopeAuthorizer) AuthorizeRead(ctx context.Context, rawPath string) (string, error) {
	dec := approval.EvaluateRead(a.Scope, rawPath, a.Permission)
	if dec.Denied {
		return "", fmt.Errorf("%w: %s", ErrUnauthorized, dec.DenyMessage)
	}
	if !dec.NeedAsk {
		return dec.Path, nil
	}
	shown := workspace.DisplayPath(a.Scope.CWD, dec.Path)
	if a.Ask == nil {
		return "", fmt.Errorf("%w: 缺少人工审批通道，无法读取 %s（%s）", ErrUnauthorized, shown, dec.Reason)
	}
	ok, err := a.Ask(ctx, ApprovalPrompt{
		Write: false, Path: dec.Path, DisplayPath: shown,
		Reason: dec.Reason, Subject: dec.Subject, Plugin: dec.Plugin, AllowAlways: dec.AllowAlways,
	})
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%w: 用户拒绝了读取 %s", ErrUnauthorized, shown)
	}
	return dec.Path, nil
}

// AuthorizeWrite 按 write/edit 一致的边界、计划模式只读硬拦截与审批矩阵校验写权限。
func (a *ScopeAuthorizer) AuthorizeWrite(ctx context.Context, rawPath string, reason string) (string, error) {
	dec := approval.EvaluateWrite(a.Scope, rawPath, a.Permission, a.EffectiveReadOnly)
	shown := workspace.DisplayPath(a.Scope.CWD, dec.Path)
	if dec.Denied {
		return "", fmt.Errorf("%w: %s", ErrUnauthorized, dec.DenyMessage)
	}
	if !dec.NeedAsk {
		return dec.Path, nil
	}
	if a.Ask == nil {
		return "", fmt.Errorf("%w: 缺少人工审批通道，无法写入 %s", ErrUnauthorized, shown)
	}
	r := firstNonEmpty(dec.Reason, reason)
	ok, err := a.Ask(ctx, ApprovalPrompt{
		Write: true, Path: dec.Path, DisplayPath: shown,
		Reason: r, Subject: dec.Subject, Plugin: dec.Plugin, AllowAlways: dec.AllowAlways,
	})
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("%w: 用户拒绝了写入 %s", ErrUnauthorized, shown)
	}
	return dec.Path, nil
}

// CanReadQuiet 无弹窗判断降级搜索能否静默读取某文件（拦截密钥与受保护数据目录，防止越权泄漏）。
func (a *ScopeAuthorizer) CanReadQuiet(absPath string) bool {
	dec := approval.EvaluateRead(a.Scope, absPath, a.Permission)
	return !dec.NeedAsk && !dec.Denied
}

func isReadOnlyAuthorizer(auth Authorizer) bool {
	if sa, ok := auth.(*ScopeAuthorizer); ok && sa != nil {
		return sa.EffectiveReadOnly
	}
	return false
}

func authorizerDataDir(auth Authorizer) string {
	if sa, ok := auth.(*ScopeAuthorizer); ok && sa != nil {
		return strings.TrimSpace(sa.Scope.DataDir)
	}
	return ""
}

// resolveProtectedDataDirs 返回需禁止写入的 Plume 数据目录集合；当 Authorizer 未声明 DataDir 时，
// 兜底保护 PLUME_MYGO_HOME、~/.plume-mygo 与 ~/.plume，防止直接调用导出 API 覆写数据目录。
func resolveProtectedDataDirs(auth Authorizer) []string {
	if d := authorizerDataDir(auth); d != "" {
		return []string{d}
	}
	var dirs []string
	if envHome := strings.TrimSpace(os.Getenv("PLUME_MYGO_HOME")); envHome != "" {
		dirs = append(dirs, workspace.ExpandAndAbs("", envHome))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		dirs = append(dirs,
			filepath.Join(home, ".plume-mygo"),
			filepath.Join(home, ".plume"),
		)
	}
	return dirs
}

func authorizeReadTarget(ctx context.Context, rawPath string, opts ExecuteOptions) (string, error) {
	if opts.Authorizer == nil {
		return workspace.ExpandAndAbs(opts.WorkspaceRoot, rawPath), nil
	}
	return opts.Authorizer.AuthorizeRead(ctx, rawPath)
}

func resolveRequestPosition(op Operation, content string, req ToolRequest) (Position, error) {
	if op == OpDocumentSymbol || op == OpDiagnostics {
		return Position{}, nil
	}
	if req.Line > 0 {
		return ResolvePositionInLine(content, req.Line, req.Character, req.Symbol), nil
	}
	if strings.TrimSpace(req.Symbol) != "" {
		pos, ok := ResolveSymbolPosition(content, req.Symbol)
		if !ok {
			return Position{}, fmt.Errorf("在文件 %s 中未找到符号 %q", req.Path, req.Symbol)
		}
		return pos, nil
	}
	return Position{}, fmt.Errorf("操作 %s 需提供 line 或 symbol 参数", op)
}

func inferWorkspaceLanguage(req ToolRequest, workspaceRoot string) (Language, bool) {
	if req.Language != "" {
		if l, ok := ParseLanguage(req.Language); ok {
			return l, true
		}
	}
	if req.Path != "" {
		if l, _, ok := DetectLanguage(req.Path); ok {
			return l, true
		}
	}
	markers := []struct {
		file string
		lang Language
	}{
		{"tsconfig.json", LangTypeScript},
		{"package.json", LangTypeScript},
		{"go.mod", LangGo},
		{"Cargo.toml", LangRust},
		{"pyproject.toml", LangPython},
		{"requirements.txt", LangPython},
		{"compile_commands.json", LangCPP},
		{"CMakeLists.txt", LangCPP},
	}
	for _, mk := range markers {
		if _, err := os.Stat(filepath.Join(workspaceRoot, mk.file)); err == nil {
			return mk.lang, true
		}
	}
	return "", false
}

func formatToolSummary(op Operation, label string) string {
	if label == "" {
		return fmt.Sprintf("LSP %s", op)
	}
	switch op {
	case OpRename:
		return "重命名符号 " + label
	case OpDiagnostics:
		return "检查诊断 " + label
	default:
		return "查符号 " + label
	}
}

func formatTextFallbackOutput(workspaceRoot string, lang Language, query string, matches []TextMatch, truncated, starting bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "文本搜索找到 %d 处 %q", len(matches), query)
	if truncated {
		b.WriteString("（已达上限截断）")
	}
	b.WriteString("：")
	for _, m := range matches {
		shown := workspace.DisplayPath(workspaceRoot, m.FilePath)
		fmt.Fprintf(&b, "\n  - %s:%d:%d  %s", shown, m.Line, m.Column, redact.Text(m.LineText))
	}
	if starting {
		fmt.Fprintf(&b, "\n\n[注意] %s 语言服务器正在后台冷启动，本次先返回文本搜索结果（可能漏掉别名导入、重导出链与作用域遮蔽），稍后重试即可使用精确语义查询。", LanguageDisplayName(lang))
	} else {
		fmt.Fprintf(&b, "\n\n[注意] 当前为文本搜索降级结果，可能漏掉别名导入、重导出链与作用域遮蔽。\n%s", InstallHint(lang))
	}
	return b.String()
}

func formatLocations(workspaceRoot, kind string, locs []Location, canRead func(string) bool) string {
	if len(locs) == 0 {
		return fmt.Sprintf("未找到 %s 结果。", kind)
	}
	if canRead == nil {
		canRead = defaultQuietReadFilter(workspaceRoot)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "找到 %d 处 %s：", len(locs), kind)
	for _, loc := range locs {
		p, err := URIToPath(loc.URI)
		shown := loc.URI
		snippet := ""
		if err == nil {
			shown = workspace.DisplayPath(workspaceRoot, p)
			snippet = readSourceLine(p, loc.Range.Start.Line, canRead)
		}
		if snippet != "" {
			fmt.Fprintf(&b, "\n  - %s:%d:%d  %s", shown, loc.Range.Start.Line+1, loc.Range.Start.Character+1, snippet)
		} else {
			fmt.Fprintf(&b, "\n  - %s:%d:%d", shown, loc.Range.Start.Line+1, loc.Range.Start.Character+1)
		}
	}
	return b.String()
}

func readSourceLine(absPath string, lineZeroBased int, canRead func(string) bool) string {
	if lineZeroBased < 0 {
		return ""
	}
	raw, ok := readFileBoundedSafe(absPath, canRead, maxPreviewReadBytes)
	if !ok {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if lineZeroBased >= len(lines) {
		return ""
	}
	return redact.Text(strings.TrimSpace(lines[lineZeroBased]))
}

func formatDocSymbols(displayPath string, tree []DocumentSymbol, flat []SymbolInformation) (string, int) {
	if len(tree) == 0 && len(flat) == 0 {
		return fmt.Sprintf("%s 未发现文档符号。", displayPath), 0
	}
	var b strings.Builder
	count := 0
	fmt.Fprintf(&b, "%s 文档符号：", displayPath)
	var walk func(items []DocumentSymbol, depth int)
	walk = func(items []DocumentSymbol, depth int) {
		indent := strings.Repeat("  ", depth+1)
		for _, it := range items {
			count++
			fmt.Fprintf(&b, "\n%s- [%s] %s (%s:%d)", indent, SymbolKindName(it.Kind), it.Name, displayPath, it.SelectionRange.Start.Line+1)
			if len(it.Children) > 0 {
				walk(it.Children, depth+1)
			}
		}
	}
	if len(tree) > 0 {
		walk(tree, 0)
		return b.String(), count
	}
	for _, it := range flat {
		count++
		fmt.Fprintf(&b, "\n  - [%s] %s (%s:%d)", SymbolKindName(it.Kind), it.Name, displayPath, it.Location.Range.Start.Line+1)
	}
	return b.String(), count
}

func formatWorkspaceSymbols(workspaceRoot, query string, syms []SymbolInformation) string {
	if len(syms) == 0 {
		return fmt.Sprintf("工作区中未找到匹配 %q 的符号。", query)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "工作区符号 %q（共 %d 条）：", query, len(syms))
	for _, s := range syms {
		shown := s.Location.URI
		if p, err := URIToPath(s.Location.URI); err == nil {
			shown = workspace.DisplayPath(workspaceRoot, p)
		}
		container := ""
		if s.ContainerName != "" {
			container = " (" + s.ContainerName + ")"
		}
		fmt.Fprintf(&b, "\n  - [%s] %s%s  %s:%d", SymbolKindName(s.Kind), s.Name, container, shown, s.Location.Range.Start.Line+1)
	}
	return b.String()
}

func formatCallHierarchy(
	workspaceRoot string,
	items []CallHierarchyItem,
	incoming []CallHierarchyIncomingCall,
	outgoing []CallHierarchyOutgoingCall,
) string {
	if len(items) == 0 {
		return "该位置未找到调用层级信息。"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "调用层级 [%s] %s：", SymbolKindName(items[0].Kind), items[0].Name)
	if len(incoming) > 0 {
		fmt.Fprintf(&b, "\n上游调用者（%d）：", len(incoming))
		for _, in := range incoming {
			shown := displayURI(workspaceRoot, in.From.URI)
			fmt.Fprintf(&b, "\n  - %s (%s:%d)", in.From.Name, shown, in.From.SelectionRange.Start.Line+1)
		}
	}
	if len(outgoing) > 0 {
		fmt.Fprintf(&b, "\n下游被调目标（%d）：", len(outgoing))
		for _, out := range outgoing {
			shown := displayURI(workspaceRoot, out.To.URI)
			fmt.Fprintf(&b, "\n  - %s (%s:%d)", out.To.Name, shown, out.To.SelectionRange.Start.Line+1)
		}
	}
	if len(incoming) == 0 && len(outgoing) == 0 {
		b.WriteString("\n  （无上下游调用记录）")
	}
	return b.String()
}

func displayURI(workspaceRoot, rawURI string) string {
	if p, err := URIToPath(rawURI); err == nil {
		return workspace.DisplayPath(workspaceRoot, p)
	}
	return rawURI
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" && s != "." {
			return s
		}
	}
	return ""
}

// ToolInputSchema 返回供大模型注册的 lsp 工具 JSON Schema 定义。
func ToolInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"operation": map[string]any{
				"type":        "string",
				"enum":        []string{"definition", "references", "hover", "documentSymbol", "workspaceSymbol", "implementation", "callHierarchy", "diagnostics", "rename"},
				"description": "LSP 操作类型：definition/references/hover/documentSymbol/workspaceSymbol/implementation/callHierarchy/diagnostics/rename",
			},
			"path":                map[string]any{"type": "string", "description": "目标源文件路径（workspaceSymbol 可省略）"},
			"symbol":              map[string]any{"type": "string", "description": "符号名（未给 line 时自动在文件内定位该符号）"},
			"line":                map[string]any{"type": "integer", "description": "1-based 行号（可选）"},
			"character":           map[string]any{"type": "integer", "description": "1-based 列号（可选）"},
			"query":               map[string]any{"type": "string", "description": "workspaceSymbol 搜索关键词"},
			"language":            map[string]any{"type": "string", "description": "workspaceSymbol 可选语言提示（ts/py/go/rust/cpp）"},
			"new_name":            map[string]any{"type": "string", "description": "rename 的新符号名（兼容别名 newName）"},
			"direction":           map[string]any{"type": "string", "enum": []string{"incoming", "outgoing", "both"}, "description": "callHierarchy 方向（默认 both）"},
			"include_declaration": map[string]any{"type": "boolean", "description": "references 是否包含声明本身（默认 true）"},
			"apply":               map[string]any{"type": "boolean", "description": "rename 是否直接应用修改（默认 false 仅输出需修改清单供 edit 逐个修改）"},
		},
		"required": []string{"operation"},
	}
}
