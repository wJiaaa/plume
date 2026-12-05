// dispatch.go 提供面向全部 14 类 Contributor 扩展槽的确定性 (Priority, ID) 派发与聚合查询方法。
package plugins

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// collectContributors 按注册表内既定的 (Priority, Manifest.ID) 顺序提取所有已启用且实现 T 的插件快照。
func collectContributors[T any](r *Registry) []T {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []T
	for _, e := range r.sorted {
		if !e.enabled {
			continue
		}
		if c, ok := e.plugin.(T); ok {
			out = append(out, c)
		}
	}
	return out
}

// AgentContributors 返回所有已启用的 AgentContributor。
func (r *Registry) AgentContributors() []AgentContributor {
	return collectContributors[AgentContributor](r)
}

// SessionToolFilter 组合全部已启用 AgentContributor 的会话级过滤规则，任一贡献者拒绝即隐藏该工具。
func (r *Registry) SessionToolFilter() agent.SessionToolFilter {
	return func(sessionID string, t agent.Tool) bool {
		if r == nil || t == nil {
			return true
		}
		name := t.Definition().Name
		for _, ac := range r.AgentContributors() {
			if !ac.AllowToolForSession(sessionID, name) {
				return false
			}
		}
		return true
	}
}

// StageLayoutContributors 返回所有已启用的 StageLayoutContributor。
func (r *Registry) StageLayoutContributors() []StageLayoutContributor {
	return collectContributors[StageLayoutContributor](r)
}

// ActiveStageLayout 返回首个处于激活状态（IsStageActive 为真）的舞台布局贡献者。
func (r *Registry) ActiveStageLayout() StageLayoutContributor {
	for _, sl := range r.StageLayoutContributors() {
		if sl.IsStageActive() {
			return sl
		}
	}
	return nil
}

// ActiveStageSessionID 返回当前激活舞台布局贡献者解析出的焦点会话 ID；无激活贡献者时返回空串。
func (r *Registry) ActiveStageSessionID() string {
	if sl := r.ActiveStageLayout(); sl != nil {
		return sl.ActiveSessionID()
	}
	return ""
}

// VisibleStageSessionIDs 返回当前激活舞台布局贡献者报告的所有屏上可见会话 ID；无激活贡献者时返回 nil。
func (r *Registry) VisibleStageSessionIDs() []string {
	if sl := r.ActiveStageLayout(); sl != nil {
		return sl.VisibleSessionIDs()
	}
	return nil
}

// SidebarContributors 返回所有已启用的 SidebarContributor。
func (r *Registry) SidebarContributors() []SidebarContributor {
	return collectContributors[SidebarContributor](r)
}

// SidebarBadges 按确定性顺序聚合全部侧栏贡献者为目标会话提供的角标。
func (r *Registry) SidebarBadges(req SidebarSessionReq, p theme.Palette, m locales.Messages) []SidebarBadge {
	var out []SidebarBadge
	for _, sc := range r.SidebarContributors() {
		out = append(out, sc.SessionBadges(req, p, m)...)
	}
	return out
}

// SidebarMenuItems 按确定性顺序聚合全部侧栏贡献者为目标会话提供的上下文菜单项。
func (r *Registry) SidebarMenuItems(req SidebarSessionReq, m locales.Messages) []SidebarMenuItem {
	var out []SidebarMenuItem
	for _, sc := range r.SidebarContributors() {
		out = append(out, sc.SessionMenuItems(req, m)...)
	}
	return out
}

// InterceptSidebarClick 依次询问侧栏贡献者是否接管本次会话行点击，首个返回 true 即短路。
func (r *Registry) InterceptSidebarClick(c *ui.Context, sessionID string, mods ui.Modifiers) bool {
	for _, sc := range r.SidebarContributors() {
		if sc.InterceptSessionClick(c, sessionID, mods) {
			return true
		}
	}
	return false
}

// ChatCardContributors 返回所有已启用的 ChatCardContributor。
func (r *Registry) ChatCardContributors() []ChatCardContributor {
	return collectContributors[ChatCardContributor](r)
}

// FindToolCardContributor 返回首个声明接管目标工具调用卡片渲染的贡献者。
func (r *Registry) FindToolCardContributor(req ToolCardReq) ChatCardContributor {
	for _, cc := range r.ChatCardContributors() {
		if cc.MatchToolCard(req) {
			return cc
		}
	}
	return nil
}

// FindDeliveryRowContributor 返回首个声明接管目标后台投递行渲染的贡献者。
func (r *Registry) FindDeliveryRowContributor(req DeliveryRowReq) ChatCardContributor {
	for _, cc := range r.ChatCardContributors() {
		if cc.MatchDeliveryRow(req) {
			return cc
		}
	}
	return nil
}

// PanelTabContributors 返回所有已启用的 PanelTabContributor。
func (r *Registry) PanelTabContributors() []PanelTabContributor {
	return collectContributors[PanelTabContributor](r)
}

// PanelSpecs 聚合全部插件面板声明并按 (Order, Kind) 稳定排序。
func (r *Registry) PanelSpecs(m locales.Messages) []PluginPanelSpec {
	var out []PluginPanelSpec
	for _, pc := range r.PanelTabContributors() {
		out = append(out, pc.PanelSpecs(m)...)
	}
	slices.SortStableFunc(out, func(a, b PluginPanelSpec) int {
		if c := cmp.Compare(a.Order, b.Order); c != 0 {
			return c
		}
		return cmp.Compare(a.Kind, b.Kind)
	})
	return out
}

// PanelTabContributorFor 返回声明了指定面板类型 kind 的首个已启用贡献者。
func (r *Registry) PanelTabContributorFor(kind string, m locales.Messages) PanelTabContributor {
	if kind == "" {
		return nil
	}
	for _, pc := range r.PanelTabContributors() {
		for _, spec := range pc.PanelSpecs(m) {
			if spec.Kind == kind {
				return pc
			}
		}
	}
	return nil
}

// CleanupPanelTab 通知声明了目标面板类型的贡献者回收对应标签页运行态资源。
func (r *Registry) CleanupPanelTab(tabID int, kind string) {
	if pc := r.PanelTabContributorFor(kind, locales.Messages{}); pc != nil {
		pc.CleanupPanelTab(tabID, kind)
	}
}

// PanelConsumesEscape 询问目标面板类型的贡献者当前 Escape 是否应被面板内部消费。
func (r *Registry) PanelConsumesEscape(c *ui.Context, tabID int, kind string) bool {
	if pc := r.PanelTabContributorFor(kind, locales.Messages{}); pc != nil {
		return pc.PanelConsumesEscape(c, tabID, kind)
	}
	return false
}

// CommandContributors 返回所有已启用的 CommandContributor。
func (r *Registry) CommandContributors() []CommandContributor {
	return collectContributors[CommandContributor](r)
}

// CmdKEntries 聚合全部已启用插件贡献的 Cmd+K 动作条目。
func (r *Registry) CmdKEntries(sessionID string, m locales.Messages) []PluginCmdKEntry {
	var out []PluginCmdKEntry
	for _, cc := range r.CommandContributors() {
		out = append(out, cc.CmdKEntries(sessionID, m)...)
	}
	return out
}

// SlashCommands 聚合全部已启用插件贡献的斜杠命令菜单条目。
func (r *Registry) SlashCommands(m locales.Messages) []commands.Entry {
	var out []commands.Entry
	for _, cc := range r.CommandContributors() {
		out = append(out, cc.SlashCommands(m)...)
	}
	return out
}

// HandleGlobalShortcut 按确定性顺序派发全局快捷键，首个返回 true 的贡献者消费该快捷键。
func (r *Registry) HandleGlobalShortcut(c *ui.Context, activeSessionID string) bool {
	for _, cc := range r.CommandContributors() {
		if cc.HandleGlobalShortcut(c, activeSessionID) {
			return true
		}
	}
	return false
}

// HasSlashCommand 报告任意已启用插件是否声明了指定名称的斜杠命令（忽略大小写与前导 /）。
func (r *Registry) HasSlashCommand(name string) bool {
	target := strings.TrimPrefix(strings.TrimSpace(name), "/")
	if target == "" {
		return false
	}
	for _, entry := range r.SlashCommands(locales.Messages{}) {
		if strings.EqualFold(strings.TrimSpace(entry.Name), target) {
			return true
		}
	}
	return false
}

// ExecuteSlashCommand 按确定性顺序询问实现了 SlashCommandExecutor 的已启用插件执行斜杠命令。
func (r *Registry) ExecuteSlashCommand(sessionID, name, args string) bool {
	for _, ex := range collectContributors[SlashCommandExecutor](r) {
		if ex.ExecuteSlashCommand(sessionID, name, args) {
			return true
		}
	}
	return false
}

// MentionContributors 返回所有已启用的 MentionContributor。
func (r *Registry) MentionContributors() []MentionContributor {
	return collectContributors[MentionContributor](r)
}

// MentionItems 聚合全部 @ 提及候选项并按 (Priority, ID) 稳定排序。
func (r *Registry) MentionItems(req MentionQuery, m locales.Messages) []MentionItem {
	var out []MentionItem
	for _, mc := range r.MentionContributors() {
		out = append(out, mc.MentionItems(req, m)...)
	}
	slices.SortStableFunc(out, func(a, b MentionItem) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// SelectionActionContributors 返回所有已启用的 SelectionActionContributor。
func (r *Registry) SelectionActionContributors() []SelectionActionContributor {
	return collectContributors[SelectionActionContributor](r)
}

// SelectionActions 聚合划选文本悬浮工具栏中的全部插件动作按钮。
func (r *Registry) SelectionActions(req SelectionActionReq, m locales.Messages) []SelectionActionItem {
	var out []SelectionActionItem
	for _, sc := range r.SelectionActionContributors() {
		out = append(out, sc.SelectionActions(req, m)...)
	}
	return out
}

// QueueActionContributors 返回所有已启用的 QueueActionContributor。
func (r *Registry) QueueActionContributors() []QueueActionContributor {
	return collectContributors[QueueActionContributor](r)
}

// QueueActions 聚合排队消息条「更多」菜单中的全部插件扩展动作。
func (r *Registry) QueueActions(req QueueActionReq, m locales.Messages) []QueueActionItem {
	var out []QueueActionItem
	for _, qc := range r.QueueActionContributors() {
		out = append(out, qc.QueueActions(req, m)...)
	}
	return out
}

// ComposerAboveContributors 返回所有已启用的 ComposerAboveContributor。
func (r *Registry) ComposerAboveContributors() []ComposerAboveContributor {
	return collectContributors[ComposerAboveContributor](r)
}

// BuildComposerAbove 按确定性顺序渲染聊天输入框上方的全部插件扩展条。
func (r *Registry) BuildComposerAbove(c *ui.Context, p theme.Palette, m locales.Messages, req ComposerAboveReq) {
	for _, cc := range r.ComposerAboveContributors() {
		cc.BuildComposerAbove(c, p, m, req)
	}
}

// EnvironmentSectionContributors 返回所有已启用的 EnvironmentSectionContributor。
func (r *Registry) EnvironmentSectionContributors() []EnvironmentSectionContributor {
	return collectContributors[EnvironmentSectionContributor](r)
}

// EnvironmentSections 聚合全部插件向会话环境卡片贡献的扩展分区快照。
func (r *Registry) EnvironmentSections(req EnvironmentSectionReq, m locales.Messages) []environment.SectionSnapshot {
	var out []environment.SectionSnapshot
	for _, ec := range r.EnvironmentSectionContributors() {
		out = append(out, ec.EnvironmentSections(req, m)...)
	}
	return out
}

// RailPageContributors 返回所有已启用的 RailPageContributor。
func (r *Registry) RailPageContributors() []RailPageContributor {
	return collectContributors[RailPageContributor](r)
}

// RailPages 聚合全部插件注册的活动栏顶层页面并按 (Order, ID) 稳定排序。
func (r *Registry) RailPages(m locales.Messages) []RailPageSpec {
	var out []RailPageSpec
	for _, rc := range r.RailPageContributors() {
		out = append(out, rc.RailPages(m)...)
	}
	slices.SortStableFunc(out, func(a, b RailPageSpec) int {
		if c := cmp.Compare(a.Order, b.Order); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// RailPageContributorFor 返回声明了指定活动栏页面 pageID 的首个已启用贡献者。
func (r *Registry) RailPageContributorFor(pageID string, m locales.Messages) RailPageContributor {
	if pageID == "" {
		return nil
	}
	for _, rc := range r.RailPageContributors() {
		for _, spec := range rc.RailPages(m) {
			if spec.ID == pageID {
				return rc
			}
		}
	}
	return nil
}

// NotificationContributors 返回所有已启用的 NotificationContributor。
func (r *Registry) NotificationContributors() []NotificationContributor {
	return collectContributors[NotificationContributor](r)
}

// NotificationItems 聚合全部插件通知条目并按 (Priority, ID) 稳定排序。
func (r *Registry) NotificationItems(p theme.Palette, m locales.Messages) []NotificationItem {
	var out []NotificationItem
	for _, nc := range r.NotificationContributors() {
		out = append(out, nc.NotificationItems(p, m)...)
	}
	slices.SortStableFunc(out, func(a, b NotificationItem) int {
		if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// SettingsContributorFor 返回指定插件的设置表单贡献者（仅在插件存在且实现 SettingsContributor 时非空）。
func (r *Registry) SettingsContributorFor(pluginID string) SettingsContributor {
	p, ok := r.Plugin(pluginID)
	if !ok {
		return nil
	}
	sc, _ := p.(SettingsContributor)
	return sc
}
