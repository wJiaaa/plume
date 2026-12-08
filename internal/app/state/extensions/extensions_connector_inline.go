// extensions_connector_inline.go 定义连接器卡片内就地编辑草稿、插件 .mcp.json 变量槽位编辑状态
// 以及连接器失败 stderr 尾部行数截取与脱敏辅助函数（纯状态与纯函数，零 UI 渲染依赖）。
package extensions

import (
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
)

const (
	// DefaultStderrTailLines 限制连接器失败卡片展示的最近 stderr 行数。
	DefaultStderrTailLines = 5
	stderrSecretMask       = "[secret]"
)

var (
	stderrPEMRe        = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	stderrAuthHeaderRe = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*(?:bearer|basic|token|digest)\s+|bearer\s+|basic\s+)([A-Za-z0-9._~+/=-]{8,})`)
	stderrAPIHeaderRe  = regexp.MustCompile(`(?i)\b(x-api-key|api-key|x-auth-token|x-access-token|x-subscription-token|private-token)\s*[:=]\s*["']?([A-Za-z0-9._~+/=-]{8,})["']?`)
	stderrURLCredRe    = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@"'` + "`" + `]+:)([^/\s@"'` + "`" + `]+)(@)`)
	stderrKnownKeyRe   = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{18,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[baprs]-[A-Za-z0-9-]{14,}|AKIA[0-9A-Z]{16}|ASIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|hf_[A-Za-z0-9]{20,}|npm_[A-Za-z0-9]{20,}|(?:rk|pk|sk)_(?:live|test)_[0-9A-Za-z]{16,})\b`)
	stderrJWTRe        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	stderrKVSecretRe   = regexp.MustCompile(`(?i)((?:"(?:[A-Z0-9_.-]*(?:token|secret|api[_-]?key|password|passwd|credential))"\s*[:=]|(?:^|[\s,;&?({\[])(?:[A-Z0-9_.-]*(?:token|secret|api[_-]?key|password|passwd|credential))\s*[:=])\s*["']?)([^\s"',;}{&)\]` + "`" + `]{6,})(["']?)`)
)

// FormatRedactedStderrTail 提取最近 maxLines 行非空 stderr 并执行密钥脱敏，防止凭据外泄到连接器错误面板。
func FormatRedactedStderrTail(raw string, maxLines int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if maxLines <= 0 {
		maxLines = DefaultStderrTailLines
	}
	redacted := redactStderrText(trimmed)
	rawLines := strings.Split(strings.ReplaceAll(redacted, "\r\n", "\n"), "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

func redactStderrText(s string) string {
	out := stderrPEMRe.ReplaceAllString(s, stderrSecretMask)
	out = stderrAuthHeaderRe.ReplaceAllString(out, "${1}"+stderrSecretMask)
	out = stderrAPIHeaderRe.ReplaceAllString(out, "${1}: "+stderrSecretMask)
	out = stderrURLCredRe.ReplaceAllString(out, "${1}"+stderrSecretMask+"${3}")
	out = stderrKnownKeyRe.ReplaceAllString(out, stderrSecretMask)
	out = stderrJWTRe.ReplaceAllString(out, stderrSecretMask)
	out = stderrKVSecretRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := stderrKVSecretRe.FindStringSubmatch(m)
		if len(sub) < 4 {
			return m
		}
		val := strings.TrimSpace(sub[2])
		low := strings.ToLower(val)
		if low == stderrSecretMask || low == "true" || low == "false" || low == "null" || low == "none" || strings.HasPrefix(val, "$") {
			return m
		}
		return sub[1] + stderrSecretMask + sub[3]
	})
	return out
}

// InlineConnectorDraft 维护自定义连接器卡片内就地编辑核心字段（名称、命令/URL、环境变量）的草稿状态。
type InlineConnectorDraft struct {
	ServerID      string
	Scope         store.ConfigScope
	Transport     mcp.TransportKind
	Name          string
	Command       string
	ArgsText      string
	URL           string
	Vars          []ServerVarRow
	TrustReadOnly bool
	Pinned        bool
	PerSession    bool
	Dirty         bool
	WasFocused    bool
	Error         string

	FocusField    string
	NameHandle    ui.Element
	CommandHandle ui.Element
	URLHandle     ui.Element
}

// OpenInlineEdit 在卡片内展开并初始化指定自定义连接器的就地编辑草稿。
func (s *HubState) OpenInlineEdit(item ConnectorItem) *InlineConnectorDraft {
	if s == nil || !item.CanEditConfig() {
		return nil
	}
	s.EnsureInit()
	cfg := item.Config
	scope := cfg.Scope
	if scope != store.ScopeProject {
		scope = store.ScopeUser
	}
	transport := cfg.Transport
	if transport == "" {
		transport = mcp.TransportStdio
	}
	draft := &InlineConnectorDraft{
		ServerID:      cfg.ID,
		Scope:         scope,
		Transport:     transport,
		Name:          cfg.Name,
		Command:       cfg.Command,
		ArgsText:      strings.Join(cfg.Args, "\n"),
		URL:           cfg.URL,
		Vars:          buildVarRows(cfg, item.Vars),
		TrustReadOnly: cfg.TrustReadOnly,
		Pinned:        cfg.Pinned,
		PerSession:    cfg.PerSession,
		FocusField:    "name",
	}
	s.InlineEdits[cfg.ID] = draft
	return draft
}

// InlineEditFor 返回指定连接器当前打开的卡片内就地编辑草稿（未展开返回 nil）。
func (s *HubState) InlineEditFor(serverID string) *InlineConnectorDraft {
	if s == nil || len(s.InlineEdits) == 0 {
		return nil
	}
	return s.InlineEdits[serverID]
}

// CloseInlineEdit 收起并清理指定连接器的卡片内就地编辑草稿。
func (s *HubState) CloseInlineEdit(serverID string) {
	if s == nil || len(s.InlineEdits) == 0 {
		return
	}
	delete(s.InlineEdits, serverID)
}

// AddVarRow 在就地编辑变量列表末尾追加一行。
func (d *InlineConnectorDraft) AddVarRow() {
	if d == nil {
		return
	}
	d.Vars = append(d.Vars, ServerVarRow{})
	d.Dirty = true
	d.Error = ""
}

// RemoveVarRow 删除就地编辑中的指定变量行。
func (d *InlineConnectorDraft) RemoveVarRow(index int) {
	if d == nil || index < 0 || index >= len(d.Vars) {
		return
	}
	d.Vars = append(d.Vars[:index], d.Vars[index+1:]...)
	d.Dirty = true
	d.Error = ""
}

// MarkVarNameChanged 更新变量键名并同步敏感字段判定。
func (d *InlineConnectorDraft) MarkVarNameChanged(index int, name string) {
	if d == nil || index < 0 || index >= len(d.Vars) {
		return
	}
	d.Vars[index].Name = name
	d.Vars[index].Secret = store.LooksSecret(name)
	d.Dirty = true
	d.Error = ""
}

// MarkVarValueChanged 更新变量值并解除旧机密沿用态。
func (d *InlineConnectorDraft) MarkVarValueChanged(index int, val string) {
	if d == nil || index < 0 || index >= len(d.Vars) {
		return
	}
	d.Vars[index].Value = val
	d.Vars[index].Changed = true
	d.Vars[index].Filled = val != ""
	d.Dirty = true
	d.Error = ""
}

// BuildDraft 将卡片内就地编辑草稿转换为 mcp.ServerDraft 供落盘。
func (d *InlineConnectorDraft) BuildDraft() mcp.ServerDraft {
	if d == nil {
		return mcp.ServerDraft{}
	}
	ed := ServerEditorState{
		Scope:         d.Scope,
		Name:          d.Name,
		Transport:     d.Transport,
		Command:       d.Command,
		ArgsText:      d.ArgsText,
		URL:           d.URL,
		Vars:          d.Vars,
		TrustReadOnly: d.TrustReadOnly,
		Pinned:        d.Pinned,
		PerSession:    d.PerSession,
	}
	return ed.BuildDraft()
}

// ValidateCode 复用 store.ValidateDraft 校验就地编辑草稿合法性。
func (d *InlineConnectorDraft) ValidateCode() string {
	return store.ValidateDraft(d.BuildDraft())
}

// PluginVarSlot 描述插件 .mcp.json 连接器中一个可填写、替换或清除的 ${NAME} 变量槽位。
type PluginVarSlot struct {
	Name        string
	Value       string
	Secret      bool
	Filled      bool
	Optional    bool
	Missing     bool
	Changed     bool
	ValueHandle ui.Element
}

// PluginVarsDraft 维护插件 .mcp.json 连接器卡片内 ${NAME} 变量编辑态。
type PluginVarsDraft struct {
	ServerID   string
	Slots      []PluginVarSlot
	Error      string
	FocusField string
}

// OpenPluginVars 为插件 .mcp.json 连接器展开 ${NAME} 变量填写/替换/清除面板。
func (s *HubState) OpenPluginVars(item ConnectorItem) *PluginVarsDraft {
	if s == nil || !item.CanFillVars() {
		return nil
	}
	s.EnsureInit()
	draft := &PluginVarsDraft{
		ServerID: item.Config.ID,
		Slots:    buildPluginVarSlots(item),
	}
	s.PluginVarEditors[item.Config.ID] = draft
	return draft
}

// PluginVarsFor 返回指定插件连接器当前展开的变量编辑态。
func (s *HubState) PluginVarsFor(serverID string) *PluginVarsDraft {
	if s == nil || len(s.PluginVarEditors) == 0 {
		return nil
	}
	return s.PluginVarEditors[serverID]
}

// ClosePluginVars 关闭指定插件连接器的变量编辑面板。
func (s *HubState) ClosePluginVars(serverID string) {
	if s == nil || len(s.PluginVarEditors) == 0 {
		return
	}
	delete(s.PluginVarEditors, serverID)
}

// SetSlotValue 更新槽位值（填写或替换）。
func (d *PluginVarsDraft) SetSlotValue(index int, val string) {
	if d == nil || index < 0 || index >= len(d.Slots) {
		return
	}
	d.Slots[index].Value = val
	d.Slots[index].Changed = true
	d.Slots[index].Filled = strings.TrimSpace(val) != ""
	if d.Slots[index].Filled {
		d.Slots[index].Missing = false
	}
	d.Error = ""
}

// ClearSlot 清除指定槽位已填写的值（保存时写入空值以移除已保存覆写）。
func (d *PluginVarsDraft) ClearSlot(index int) {
	if d == nil || index < 0 || index >= len(d.Slots) {
		return
	}
	d.Slots[index].Value = ""
	d.Slots[index].Changed = true
	d.Slots[index].Filled = false
	d.Error = ""
}

// BuildVarDrafts 生成待写回 plugins 配置段的变量变更列表（未改动的机密值传 nil 保持原密文）。
func (d *PluginVarsDraft) BuildVarDrafts() []mcp.VarDraft {
	if d == nil {
		return nil
	}
	out := make([]mcp.VarDraft, 0, len(d.Slots))
	for _, sl := range d.Slots {
		name := strings.TrimSpace(sl.Name)
		if name == "" {
			continue
		}
		if sl.Secret && sl.Filled && !sl.Changed {
			out = append(out, mcp.VarDraft{Name: name, Value: nil})
			continue
		}
		v := sl.Value
		out = append(out, mcp.VarDraft{Name: name, Value: &v})
	}
	return out
}

func buildPluginVarSlots(item ConnectorItem) []PluginVarSlot {
	missingSet := make(map[string]bool, len(item.Status.Missing))
	for _, name := range item.Status.Missing {
		missingSet[name] = true
	}
	seen := map[string]int{}
	var out []PluginVarSlot
	appendView := func(v mcp.VarView) {
		name := strings.TrimSpace(v.Name)
		if name == "" {
			return
		}
		if idx, exists := seen[name]; exists {
			if v.Filled {
				out[idx].Filled = true
				if !v.Secret && v.Value != "" {
					out[idx].Value = v.Value
				}
			}
			if missingSet[name] {
				out[idx].Missing = true
			}
			return
		}
		seen[name] = len(out)
		out = append(out, PluginVarSlot{
			Name:     name,
			Value:    v.Value,
			Secret:   v.Secret,
			Filled:   v.Filled,
			Optional: v.Optional,
			Missing:  missingSet[name],
		})
	}
	for _, v := range store.SlotsView(item.Config) {
		appendView(v)
	}
	for _, v := range item.Vars {
		appendView(v)
	}
	for _, name := range item.Status.Missing {
		appendView(store.BuildVarView(name, "", false))
	}
	return out
}
