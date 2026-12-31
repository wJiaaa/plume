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

// ServerFormFields 封装 MCP 服务器模态编辑器与卡片内就地编辑共用的配置表单字段、变量行编辑与草稿构建逻辑。
type ServerFormFields struct {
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
}

func serverFormFieldsFromConfig(cfg mcp.ServerConfig, varViews []mcp.VarView) ServerFormFields {
	scope := cfg.Scope
	if scope != store.ScopeProject {
		scope = store.ScopeUser
	}
	transport := cfg.Transport
	if transport == "" {
		transport = mcp.TransportStdio
	}
	return ServerFormFields{
		Scope:         scope,
		Name:          cfg.Name,
		Transport:     transport,
		Command:       cfg.Command,
		ArgsText:      strings.Join(cfg.Args, "\n"),
		URL:           cfg.URL,
		Vars:          buildVarRows(cfg, varViews),
		TrustReadOnly: cfg.TrustReadOnly,
		Pinned:        cfg.Pinned,
		PerSession:    cfg.PerSession,
	}
}

// AddVarRow 在变量/请求头列表末尾追加一行空白条目。
func (f *ServerFormFields) AddVarRow() {
	if f == nil {
		return
	}
	f.Vars = append(f.Vars, ServerVarRow{})
}

// RemoveVarRow 删除指定索引的变量/请求头行。
func (f *ServerFormFields) RemoveVarRow(index int) {
	if f == nil || index < 0 || index >= len(f.Vars) {
		return
	}
	f.Vars = append(f.Vars[:index], f.Vars[index+1:]...)
}

// MarkVarNameChanged 更新变量名并实时重新判定是否疑似机密字段。
func (f *ServerFormFields) MarkVarNameChanged(index int, name string) {
	if f == nil || index < 0 || index >= len(f.Vars) {
		return
	}
	f.Vars[index].Name = name
	f.Vars[index].Secret = store.LooksSecret(name)
}

// MarkVarValueChanged 记录用户对变量值的手动编辑（解除沿用旧机密态）。
func (f *ServerFormFields) MarkVarValueChanged(index int, val string) {
	if f == nil || index < 0 || index >= len(f.Vars) {
		return
	}
	f.Vars[index].Value = val
	f.Vars[index].Changed = true
	f.Vars[index].Filled = val != ""
}

// BuildDraft 将当前表单字段转换为 mcp.ServerDraft 供校验与落盘。
func (f *ServerFormFields) BuildDraft() mcp.ServerDraft {
	if f == nil {
		return mcp.ServerDraft{}
	}
	vars := make([]mcp.VarDraft, 0, len(f.Vars))
	for _, row := range f.Vars {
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
		Name:          strings.TrimSpace(f.Name),
		Transport:     f.Transport,
		Command:       strings.TrimSpace(f.Command),
		Args:          parseArgsText(f.ArgsText),
		URL:           strings.TrimSpace(f.URL),
		Vars:          vars,
		TrustReadOnly: f.TrustReadOnly,
		Pinned:        f.Pinned,
		PerSession:    f.PerSession,
	}
}

// ValidateCode 复用 store.ValidateDraft 返回标准错误码（空串表示合法）。
func (f *ServerFormFields) ValidateCode() string {
	return store.ValidateDraft(f.BuildDraft())
}

// ServerEditorState 维护添加/编辑 MCP 服务器模态弹窗的全部表单字段、开关与 FocusBind 状态。
type ServerEditorState struct {
	ServerFormFields
	Open      bool
	EditingID string
	Saving    bool
	Error     string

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
		ServerFormFields: ServerFormFields{
			Scope:     scope,
			Transport: mcp.TransportStdio,
		},
		Open:       true,
		FocusField: "name",
	}
}

// OpenEdit 以现有服务器配置与安全变量视图回填编辑弹窗（机密变量不暴露明文）。
func (e *ServerEditorState) OpenEdit(cfg mcp.ServerConfig, varViews []mcp.VarView) {
	if e == nil {
		return
	}
	*e = ServerEditorState{
		ServerFormFields: serverFormFieldsFromConfig(cfg, varViews),
		Open:             true,
		EditingID:        cfg.ID,
		FocusField:       "name",
	}
}

// Close 关闭服务器编辑弹窗并复位状态。
func (e *ServerEditorState) Close() {
	if e == nil {
		return
	}
	*e = ServerEditorState{}
}

// AddVarRow 在变量/请求头列表末尾追加一行空白条目并清空旧校验错误。
func (e *ServerEditorState) AddVarRow() {
	if e == nil {
		return
	}
	e.ServerFormFields.AddVarRow()
	e.Error = ""
}

// RemoveVarRow 删除指定索引的变量/请求头行并清空旧校验错误。
func (e *ServerEditorState) RemoveVarRow(index int) {
	if e == nil || index < 0 || index >= len(e.Vars) {
		return
	}
	e.ServerFormFields.RemoveVarRow(index)
	e.Error = ""
}

// MarkVarNameChanged 更新变量名、实时重新判定是否疑似机密字段并清空旧校验错误。
func (e *ServerEditorState) MarkVarNameChanged(index int, name string) {
	if e == nil || index < 0 || index >= len(e.Vars) {
		return
	}
	e.ServerFormFields.MarkVarNameChanged(index, name)
	e.Error = ""
}

// MarkVarValueChanged 记录用户对变量值的手动编辑（解除沿用旧机密态）并清空旧校验错误。
func (e *ServerEditorState) MarkVarValueChanged(index int, val string) {
	if e == nil || index < 0 || index >= len(e.Vars) {
		return
	}
	e.ServerFormFields.MarkVarValueChanged(index, val)
	e.Error = ""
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
