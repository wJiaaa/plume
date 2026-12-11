// editor_bridge.go 提供零 GUI 依赖的编辑器侧 LSP 消费数据结构与适配方法，字段与枚举 1:1 对齐 mygo/ui/editor/lsp.go。
package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// EditorSeverity 与 github.com/egoist/mygo/ui/editor.Severity 枚举值严格同序（0=Error, 1=Warning, 2=Info, 3=Hint）。
type EditorSeverity uint8

// EditorSeverityError 等常量定义桥接至内置代码编辑器的诊断严重等级。
const (
	EditorSeverityError EditorSeverity = iota
	EditorSeverityWarning
	EditorSeverityInfo
	EditorSeverityHint
)

// EditorDiagnostic 对齐 mygo/ui/editor.Diagnostic，以 UTF-8 字节偏移 [Start, End) 定位文档内波浪线与悬停诊断。
type EditorDiagnostic struct {
	Start    int
	End      int
	Severity EditorSeverity
	Message  string
	Source   string
}

// EditorCompletionKind 与 github.com/egoist/mygo/ui/editor.CompletionKind 枚举值严格同序。
type EditorCompletionKind uint8

// EditorCompletionText 等常量定义桥接至编辑器的补全项图标类别。
const (
	EditorCompletionText EditorCompletionKind = iota
	EditorCompletionKeyword
	EditorCompletionFunction
	EditorCompletionMethod
	EditorCompletionVariable
	EditorCompletionField
	EditorCompletionType
	EditorCompletionModule
	EditorCompletionConstant
	EditorCompletionSnippet
)

// EditorCompletion 对齐 mygo/ui/editor.Completion，供宿主总装阶段零转换损耗接入代码编辑器补全弹窗。
type EditorCompletion struct {
	Label         string
	Detail        string
	Kind          EditorCompletionKind
	Insert        string
	InsertSnippet string // InsertTextFormat == 2（LSP Snippet）时填充，供 editor.ParseSnippet 解析
	Documentation string
	FilterText    string
}

// EditorHover 描述编辑器悬停弹窗所需的字节区间与 Markdown 正文。
type EditorHover struct {
	Start    int
	End      int
	Markdown string
}

// ToEditorSeverity 将 LSP 1-based DiagnosticSeverity 转换为编辑器 0-based EditorSeverity。
func ToEditorSeverity(s DiagnosticSeverity) EditorSeverity {
	switch s {
	case SeverityError:
		return EditorSeverityError
	case SeverityWarning:
		return EditorSeverityWarning
	case SeverityInfo:
		return EditorSeverityInfo
	case SeverityHint:
		return EditorSeverityHint
	default:
		return EditorSeverityError
	}
}

// ToEditorCompletionKind 将 LSP CompletionItemKind（1..25）映射为编辑器图标分类枚举。
func ToEditorCompletionKind(lspKind int) EditorCompletionKind {
	switch lspKind {
	case 2: // Method
		return EditorCompletionMethod
	case 3, 4: // Function, Constructor
		return EditorCompletionFunction
	case 5, 10: // Field, Property
		return EditorCompletionField
	case 6: // Variable
		return EditorCompletionVariable
	case 7, 8, 13, 22, 23, 25: // Class, Interface, Enum, Struct, Event, TypeParameter
		return EditorCompletionType
	case 9: // Module
		return EditorCompletionModule
	case 14: // Keyword
		return EditorCompletionKeyword
	case 15: // Snippet
		return EditorCompletionSnippet
	case 20, 21: // EnumMember, Constant
		return EditorCompletionConstant
	default:
		return EditorCompletionText
	}
}

// ToEditorDiagnostics 将 LSP 诊断切片换算为指定文本对应的字节偏移编辑器诊断列表。
func ToEditorDiagnostics(content string, diags []Diagnostic) []EditorDiagnostic {
	if len(diags) == 0 {
		return nil
	}
	out := make([]EditorDiagnostic, 0, len(diags))
	for _, d := range diags {
		start := PositionToOffset(content, d.Range.Start)
		end := PositionToOffset(content, d.Range.End)
		if end < start {
			end = start
		}
		out = append(out, EditorDiagnostic{
			Start:    start,
			End:      end,
			Severity: ToEditorSeverity(d.Severity),
			Message:  strings.TrimSpace(d.Message),
			Source:   strings.TrimSpace(d.Source),
		})
	}
	return out
}

// ToEditorCompletions 将 LSP CompletionItem 切片转换为编辑器补全条目列表。
func ToEditorCompletions(items []CompletionItem) []EditorCompletion {
	if len(items) == 0 {
		return nil
	}
	out := make([]EditorCompletion, 0, len(items))
	for _, it := range items {
		insert := it.InsertText
		if it.TextEdit != nil && it.TextEdit.NewText != "" {
			insert = it.TextEdit.NewText
		}
		ec := EditorCompletion{
			Label:         it.Label,
			Detail:        strings.TrimSpace(it.Detail),
			Kind:          ToEditorCompletionKind(it.Kind),
			Documentation: extractMarkupText(it.Documentation),
			FilterText:    it.FilterText,
		}
		if it.InsertTextFormat == 2 && insert != "" {
			ec.InsertSnippet = insert
		} else {
			ec.Insert = insert
		}
		out = append(out, ec)
	}
	return out
}

// ToEditorHover 将 LSP Hover 响应转换为编辑器字节区间与 Markdown 正文。
func ToEditorHover(content string, h *Hover) *EditorHover {
	if h == nil {
		return nil
	}
	md := extractMarkupText(h.Contents)
	if md == "" {
		return nil
	}
	eh := &EditorHover{Markdown: md}
	if h.Range != nil {
		eh.Start = PositionToOffset(content, h.Range.Start)
		eh.End = PositionToOffset(content, h.Range.End)
		if eh.End < eh.Start {
			eh.End = eh.Start
		}
	}
	return eh
}

// EditorDiagnostics 零阻塞读取已就绪语言服务器缓存的该文件诊断，并转换为编辑器字节偏移格式。
func (m *Manager) EditorDiagnostics(workspaceRoot, filePath, content string) []EditorDiagnostic {
	if m == nil {
		return nil
	}
	lang, _, ok := DetectLanguage(filePath)
	if !ok {
		return nil
	}
	cli := m.GetReadyClient(workspaceRoot, lang)
	if cli == nil {
		return nil
	}
	diags, _ := cli.CachedDiagnostics(filePath)
	return ToEditorDiagnostics(content, diags)
}

// EditorComplete 在编辑器指定 UTF-8 字节偏移处请求代码补全（未安装或冷启动时返回对应错误供编辑器静默忽略）。
func (m *Manager) EditorComplete(ctx context.Context, workspaceRoot, filePath, content string, offset int, triggerChar string) ([]EditorCompletion, error) {
	lang, _, ok := DetectLanguage(filePath)
	if !ok {
		return nil, ErrUnsupportedLanguage
	}
	cli, err := m.Acquire(ctx, workspaceRoot, lang)
	if err != nil {
		return nil, err
	}
	pos := OffsetToPosition(content, offset)
	items, err := cli.Completion(ctx, filePath, content, pos, triggerChar)
	if err != nil {
		return nil, err
	}
	return ToEditorCompletions(items), nil
}

// EditorHover 在编辑器指定 UTF-8 字节偏移处请求悬停文档与类型签名。
func (m *Manager) EditorHover(ctx context.Context, workspaceRoot, filePath, content string, offset int) (*EditorHover, error) {
	lang, _, ok := DetectLanguage(filePath)
	if !ok {
		return nil, ErrUnsupportedLanguage
	}
	cli, err := m.Acquire(ctx, workspaceRoot, lang)
	if err != nil {
		return nil, err
	}
	pos := OffsetToPosition(content, offset)
	h, err := cli.Hover(ctx, filePath, content, pos)
	if err != nil {
		return nil, err
	}
	return ToEditorHover(content, h), nil
}

// NotifyDocumentChanged 供编辑器在文本编辑或打开文档时向已就绪语言服务器推送增量同步。
func (m *Manager) NotifyDocumentChanged(ctx context.Context, workspaceRoot, filePath, content string) error {
	lang, _, ok := DetectLanguage(filePath)
	if !ok {
		return nil
	}
	cli := m.GetReadyClient(workspaceRoot, lang)
	if cli == nil {
		return nil
	}
	_, err := cli.SyncDocument(ctx, filePath, content, false)
	return err
}

// NotifyDocumentClosed 供编辑器在关闭标签页时向已就绪语言服务器发送 textDocument/didClose。
func (m *Manager) NotifyDocumentClosed(workspaceRoot, filePath string) error {
	lang, _, ok := DetectLanguage(filePath)
	if !ok {
		return nil
	}
	cli := m.GetReadyClient(workspaceRoot, lang)
	if cli == nil {
		return nil
	}
	return cli.CloseDocument(filePath)
}

// extractMarkupText 从 LSP Hover.Contents 或 CompletionItem.Documentation 原始 JSON 提取可读文本。
func extractMarkupText(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return strings.TrimSpace(plain)
	}
	var obj struct {
		Kind     string `json:"kind"`
		Language string `json:"language"`
		Value    string `json:"value"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Value != "" {
		if obj.Language != "" {
			return fmt.Sprintf("```%s\n%s\n```", obj.Language, strings.TrimSpace(obj.Value))
		}
		return strings.TrimSpace(obj.Value)
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		var parts []string
		for _, item := range arr {
			if s := extractMarkupText(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	return ""
}
