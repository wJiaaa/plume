// extensions_server_editor.go 定义添加/编辑 MCP 服务器模态弹窗的表单草稿、机密变量保护与校验状态。
package extensions

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
)

// ServerVarRow 描述 MCP 服务器编辑表单中的一行环境变量或 HTTP 请求头。
// Secret=true 且 Filled=true 且 Changed=false 时表示沿用已保存机密值，提交时 VarDraft.Value 为 nil。
type ServerVarRow struct {
	Name        string
	Value       string
	Secret      bool
	Filled      bool
	Changed     bool
	NameHandle  ui.Element
	ValueHandle ui.Element
}

// ServerEditorState 维护添加/编辑 MCP 服务器模态弹窗的全部表单字段、开关与 FocusBind 状态。
type ServerEditorState struct {
	Open          bool
	EditingID     string
	Scope         store.ConfigScope
	Name          string
	Transport     mcp.TransportKind
	Command       string
	ArgsText      string
	URL           string
	Vars          []ServerVarRow
	TrustReadOnly bool
	Pinned        bool
	PerSession    bool
	Saving        bool
	Error         string

	FocusField    string
	NameHandle    ui.Element
	CommandHandle ui.Element
	ArgsHandle    ui.Element
	URLHandle     ui.Element
}

// OpenNew 打开新建 MCP 服务器表单弹窗，默认 stdio 传输与用户作用域。
func (e *ServerEditorState) OpenNew(scope store.ConfigScope) {
	if e == nil {
		return
	}
	if scope != store.ScopeProject {
		scope = store.ScopeUser
	}
	*e = ServerEditorState{
		Open:       true,
		Scope:      scope,
		Transport:  mcp.TransportStdio,
		FocusField: "name",
	}
}

// OpenEdit 以现有服务器配置与安全变量视图回填编辑弹窗（机密变量不暴露明文）。
func (e *ServerEditorState) OpenEdit(cfg mcp.ServerConfig, varViews []mcp.VarView) {
	if e == nil {
		return
	}
	scope := cfg.Scope
	if scope != store.ScopeProject {
		scope = store.ScopeUser
	}
	transport := cfg.Transport
	if transport == "" {
		transport = mcp.TransportStdio
	}
	rows := buildVarRows(cfg, varViews)
	*e = ServerEditorState{
		Open:          true,
		EditingID:     cfg.ID,
		Scope:         scope,
		Name:          cfg.Name,
		Transport:     transport,
		Command:       cfg.Command,
		ArgsText:      strings.Join(cfg.Args, "\n"),
		URL:           cfg.URL,
		Vars:          rows,
		TrustReadOnly: cfg.TrustReadOnly,
		Pinned:        cfg.Pinned,
		PerSession:    cfg.PerSession,
		FocusField:    "name",
	}
}

// Close 关闭服务器编辑弹窗并复位状态。
func (e *ServerEditorState) Close() {
	if e == nil {
		return
	}
	*e = ServerEditorState{}
}

// AddVarRow 在变量/请求头列表末尾追加一行空白条目。
func (e *ServerEditorState) AddVarRow() {
	if e == nil {
		return
	}
	e.Vars = append(e.Vars, ServerVarRow{})
	e.Error = ""
}

// RemoveVarRow 删除指定索引的变量/请求头行。
func (e *ServerEditorState) RemoveVarRow(index int) {
	if e == nil || index < 0 || index >= len(e.Vars) {
		return
	}
	e.Vars = append(e.Vars[:index], e.Vars[index+1:]...)
	e.Error = ""
}

// MarkVarNameChanged 更新变量名并实时重新判定是否疑似机密字段。
func (e *ServerEditorState) MarkVarNameChanged(index int, name string) {
	if e == nil || index < 0 || index >= len(e.Vars) {
		return
	}
	e.Vars[index].Name = name
	e.Vars[index].Secret = store.LooksSecret(name)
	e.Error = ""
}

// MarkVarValueChanged 记录用户对变量值的手动编辑（解除沿用旧机密态）。
func (e *ServerEditorState) MarkVarValueChanged(index int, val string) {
	if e == nil || index < 0 || index >= len(e.Vars) {
		return
	}
	e.Vars[index].Value = val
	e.Vars[index].Changed = true
	e.Vars[index].Filled = val != ""
	e.Error = ""
}

// BuildDraft 将当前表单草稿转换为 store.ServerDraft 供校验与落盘。
func (e *ServerEditorState) BuildDraft() mcp.ServerDraft {
	if e == nil {
		return mcp.ServerDraft{}
	}
	vars := make([]mcp.VarDraft, 0, len(e.Vars))
	for _, row := range e.Vars {
		name := strings.TrimSpace(row.Name)
		if name == "" && strings.TrimSpace(row.Value) == "" {
			continue
		}
		if row.Secret && row.Filled && !row.Changed {
			// 未修改的已保存机密项传 nil，由 store.ApplyDraft 无损沿用旧密文值。
			vars = append(vars, mcp.VarDraft{Name: name, Value: nil})
			continue
		}
		v := row.Value
		vars = append(vars, mcp.VarDraft{Name: name, Value: &v})
	}
	return mcp.ServerDraft{
		Name:          strings.TrimSpace(e.Name),
		Transport:     e.Transport,
		Command:       strings.TrimSpace(e.Command),
		Args:          parseArgsText(e.ArgsText),
		URL:           strings.TrimSpace(e.URL),
		Vars:          vars,
		TrustReadOnly: e.TrustReadOnly,
		Pinned:        e.Pinned,
		PerSession:    e.PerSession,
	}
}

// ValidateCode 复用 store.ValidateDraft 返回标准错误码（空串表示合法）。
func (e *ServerEditorState) ValidateCode() string {
	return store.ValidateDraft(e.BuildDraft())
}

func buildVarRows(cfg mcp.ServerConfig, varViews []mcp.VarView) []ServerVarRow {
	if len(varViews) > 0 {
		out := make([]ServerVarRow, 0, len(varViews))
		for _, v := range varViews {
			out = append(out, ServerVarRow{
				Name:   v.Name,
				Value:  v.Value,
				Secret: v.Secret,
				Filled: v.Filled,
			})
		}
		return out
	}
	src := cfg.Env
	if cfg.Transport != mcp.TransportStdio {
		src = cfg.Headers
	}
	if len(src) == 0 {
		return nil
	}
	out := make([]ServerVarRow, 0, len(src))
	for k, v := range src {
		view := store.BuildVarView(k, v, false)
		out = append(out, ServerVarRow{
			Name:   view.Name,
			Value:  view.Value,
			Secret: view.Secret,
			Filled: view.Filled,
		})
	}
	return out
}

func parseArgsText(raw string) []string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
