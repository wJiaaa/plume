// store_general.go 提供 prefs.Store 通用、模型、侧栏、面板、环境卡、插件与工作树偏好的读写及派生访问器。
package prefs

import (
	"maps"
	"strings"

	envview "plume/internal/app/state/environment"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

func (s *Store) loadGeneral(p Preferences) {
	s.model.set(p.Model)
	s.imageModel.set(p.ImageModel)
	s.starredModels.set(p.StarredModels)
	s.thinkingEffort.set(p.ThinkingEffort)
	s.showThinking.set(p.ShowThinking)
	s.autoTitle.setPtr(p.AutoTitle)
	s.titleModel.set(p.TitleModel)
	s.personalization.setPtr(p.Personalization)
	s.retryPolicy.set(optMapIn(p.RetryPolicy, retryToVal))
	s.systemNotifications.setPtr(p.SystemNotifications)
	s.keepAwakePolicy.set(p.KeepAwakePolicy)
	s.sidebarWidth.set(p.SidebarWidth)
	s.sidebarTopNav.setPtr(p.SidebarTopNav)
	s.sidebarShortcuts.setPtr(p.SidebarShortcuts)
	s.panelWidth.set(p.PanelWidth)
	s.collapsedSections.set(p.CollapsedSections)
	s.collapsedThreads.set(p.CollapsedThreads)
	s.permissionMode.set(p.PermissionMode)
	s.selectedProjectID.set(p.SelectedProjectID)
	s.chatWorkspaceRoot.set(p.ChatWorkspaceRoot)
	s.diffSplit.set(p.DiffSplit)
	s.diffWrap.setPtr(p.DiffWrap)
	s.diffTreeView.set(p.DiffTreeView)
	s.projectSortMode.set(p.ProjectSortMode)
	s.panelSessions.set(p.PanelSessions)
	s.updateCheckHours.setPtr(p.UpdateCheckHours)
	s.updateChannel.set(p.UpdateChannel)
	s.preferredEditor.set(p.PreferredEditor)
	s.collapseProjectOnArchive.set(p.CollapseProjectOnArchive)
	s.sessionGroupsEnabled.setPtr(p.SessionGroupsEnabled)
	s.sessionCardsShowTimer.set(p.SessionCardsShowTimer)
	s.sessionCardsClearDoneOnView.set(p.SessionCardsClearDoneOnView)
	s.environmentCard.setPtr(p.EnvironmentCard)
	s.startPane.setPtr(p.StartPane)
	s.SetPlugins(p.Plugins)
	s.marketAutoUpdate.setPtr(p.MarketAutoUpdate)
	s.chatSplitRatio.set(p.ChatSplitRatio)
	s.splitViewEnabled.setPtr(p.SplitViewEnabled)
	s.nativeUIEnabled.setPtr(p.NativeUIEnabled)
	s.worktreeByProject.set(p.WorktreeByProject)
	s.onboardingCompleted.set(p.OnboardingCompleted)
	s.foxIntroCompleted.set(p.FoxIntroCompleted)
	s.spawnOffersEnabled.setPtr(p.SpawnOffersEnabled)
	s.spawnDismissedProposalIDs.set(NormalizeSpawnDismissedProposalIDs(p.SpawnDismissedProposalIDs))
	s.sideChatDefaultModel.set(strings.TrimSpace(p.SideChatDefaultModel))
	s.sideChatConfirmCloseTab.setPtr(p.SideChatConfirmCloseTab)
	s.terminalShell.set(strings.TrimSpace(p.TerminalShell))
	s.terminalOptionAsAlt.set(p.TerminalOptionAsAlt)
	s.terminalCursorStyle.set(strings.TrimSpace(p.TerminalCursorStyle))
	s.terminalCursorBlink.setPtr(p.TerminalCursorBlink)
	s.terminalCopyOnSelect.set(p.TerminalCopyOnSelect)
}

func (s *Store) snapshotGeneral(p *Preferences) {
	p.Model = s.model.peek()
	p.ImageModel = s.imageModel.peek()
	p.StarredModels = s.starredModels.peekClone()
	p.ThinkingEffort = s.thinkingEffort.peek()
	p.ShowThinking = s.showThinking.peek()
	p.AutoTitle = s.autoTitle.peekPtr()
	p.TitleModel = s.titleModel.peek()
	p.Personalization = s.personalization.peekPtr()
	p.RetryPolicy = optMapOut(s.retryPolicy.peek(), retryFromVal)
	p.SystemNotifications = s.systemNotifications.peekPtr()
	p.KeepAwakePolicy = s.keepAwakePolicy.peek()
	p.SidebarWidth = s.sidebarWidth.peek()
	p.PanelWidth = s.panelWidth.peek()
	p.SidebarTopNav = s.sidebarTopNav.peekPtr()
	p.SidebarShortcuts = s.sidebarShortcuts.peekPtr()
	p.CollapsedSections = s.collapsedSections.peekClone()
	p.CollapsedThreads = s.collapsedThreads.peekClone()
	p.PermissionMode = s.permissionMode.peek()
	p.ProjectSortMode = s.projectSortMode.peek()
	p.SelectedProjectID = s.selectedProjectID.peek()
	p.ChatWorkspaceRoot = s.chatWorkspaceRoot.peek()
	p.DiffSplit = s.diffSplit.peek()
	p.DiffWrap = s.diffWrap.peekPtr()
	p.DiffTreeView = s.diffTreeView.peek()
	p.CollapseProjectOnArchive = s.collapseProjectOnArchive.peek()
	p.PanelSessions = s.panelSessions.peekClone()
	p.UpdateCheckHours = s.updateCheckHours.peekPtr()
	p.UpdateChannel = s.updateChannel.peek()
	p.PreferredEditor = s.preferredEditor.peek()
	p.ChatSplitRatio = s.chatSplitRatio.peek()
	p.SessionGroupsEnabled = s.sessionGroupsEnabled.peekPtr()
	p.SessionCardsShowTimer = s.sessionCardsShowTimer.peek()
	p.SessionCardsClearDoneOnView = s.sessionCardsClearDoneOnView.peek()
	p.MarketAutoUpdate = s.marketAutoUpdate.peekPtr()
	p.EnvironmentCard = s.environmentCard.peekPtr()
	p.StartPane = s.startPane.peekPtr()
	p.Plugins = cloneMap(s.plugins.peek(), clonePluginPref)
	p.SplitViewEnabled = s.splitViewEnabled.peekPtr()
	p.NativeUIEnabled = s.nativeUIEnabled.peekPtr()
	p.WorktreeByProject = s.worktreeByProject.peekClone()
	p.OnboardingCompleted = s.onboardingCompleted.peek()
	p.FoxIntroCompleted = s.foxIntroCompleted.peek()
	p.SpawnOffersEnabled = s.spawnOffersEnabled.peekPtr()
	p.SpawnDismissedProposalIDs = s.spawnDismissedProposalIDs.peekClone()
	p.SideChatDefaultModel = s.sideChatDefaultModel.peek()
	p.SideChatConfirmCloseTab = s.sideChatConfirmCloseTab.peekPtr()
	p.TerminalShell = s.terminalShell.peek()
	p.TerminalOptionAsAlt = s.terminalOptionAsAlt.peek()
	p.TerminalCursorStyle = s.terminalCursorStyle.peek()
	p.TerminalCursorBlink = s.terminalCursorBlink.peekPtr()
	p.TerminalCopyOnSelect = s.terminalCopyOnSelect.peek()
}

// 原始通用、模型、侧栏、面板与功能开关字段响应式读写器（全部返回深拷贝，不暴露内部引用）。

func (s *Store) Model() string                                 { return s.model.get() }
func (s *Store) SetModel(v string)                             { s.model.set(v) }
func (s *Store) ImageModel() string                            { return s.imageModel.get() }
func (s *Store) SetImageModel(v string)                        { s.imageModel.set(v) }
func (s *Store) StarredModels() []string                       { return s.starredModels.get() }
func (s *Store) SetStarredModels(v []string)                   { s.starredModels.set(v) }
func (s *Store) ThinkingEffort() string                        { return s.thinkingEffort.get() }
func (s *Store) SetThinkingEffort(v string)                    { s.thinkingEffort.set(v) }
func (s *Store) ShowThinking() bool                            { return s.showThinking.get() }
func (s *Store) SetShowThinking(v bool)                        { s.showThinking.set(v) }
func (s *Store) AutoTitle() *bool                              { return s.autoTitle.ptr() }
func (s *Store) SetAutoTitle(v *bool)                          { s.autoTitle.setPtr(v) }
func (s *Store) TitleModel() string                            { return s.titleModel.get() }
func (s *Store) SetTitleModel(v string)                        { s.titleModel.set(v) }
func (s *Store) Personalization() *PersonalizationPrefs        { return s.personalization.ptr() }
func (s *Store) SetPersonalization(v *PersonalizationPrefs)    { s.personalization.setPtr(v) }
func (s *Store) RetryPolicy() *llm.RetryPolicy                 { return optMapOut(s.retryPolicy.get(), retryFromVal) }
func (s *Store) SetRetryPolicy(v *llm.RetryPolicy)             { s.retryPolicy.set(optMapIn(v, retryToVal)) }
func (s *Store) SystemNotifications() *bool                    { return s.systemNotifications.ptr() }
func (s *Store) SetSystemNotifications(v *bool)                { s.systemNotifications.setPtr(v) }
func (s *Store) KeepAwakePolicy() string                       { return s.keepAwakePolicy.get() }
func (s *Store) SetKeepAwakePolicy(v string)                   { s.keepAwakePolicy.set(v) }
func (s *Store) SidebarWidth() float32                         { return s.sidebarWidth.get() }
func (s *Store) SetSidebarWidth(v float32)                     { s.sidebarWidth.set(v) }
func (s *Store) SidebarTopNav() *[]string                      { return s.sidebarTopNav.ptr() }
func (s *Store) SidebarShortcuts() *[]string                   { return s.sidebarShortcuts.ptr() }
func (s *Store) PanelWidth() float32                           { return s.panelWidth.get() }
func (s *Store) SetPanelWidth(v float32)                       { s.panelWidth.set(v) }
func (s *Store) CollapsedSections() []string                   { return s.collapsedSections.get() }
func (s *Store) SetCollapsedSections(v []string)               { s.collapsedSections.set(v) }
func (s *Store) CollapsedThreads() []string                    { return s.collapsedThreads.get() }
func (s *Store) SetCollapsedThreads(v []string)                { s.collapsedThreads.set(v) }
func (s *Store) PermissionMode() string                        { return s.permissionMode.get() }
func (s *Store) SetPermissionMode(v string)                    { s.permissionMode.set(v) }
func (s *Store) SelectedProjectID() string                     { return s.selectedProjectID.get() }
func (s *Store) SetSelectedProjectID(v string)                 { s.selectedProjectID.set(v) }
func (s *Store) ChatWorkspaceRoot() string                     { return s.chatWorkspaceRoot.get() }
func (s *Store) SetChatWorkspaceRoot(v string)                 { s.chatWorkspaceRoot.set(v) }
func (s *Store) DiffSplit() bool                               { return s.diffSplit.get() }
func (s *Store) SetDiffSplit(v bool)                           { s.diffSplit.set(v) }
func (s *Store) DiffWrap() *bool                               { return s.diffWrap.ptr() }
func (s *Store) SetDiffWrap(v *bool)                           { s.diffWrap.setPtr(v) }
func (s *Store) DiffTreeView() bool                            { return s.diffTreeView.get() }
func (s *Store) SetDiffTreeView(v bool)                        { s.diffTreeView.set(v) }
func (s *Store) ProjectSortMode() string                       { return s.projectSortMode.get() }
func (s *Store) SetProjectSortMode(v string)                   { s.projectSortMode.set(v) }
func (s *Store) PanelSessions() map[string]SavedPanelState     { return s.panelSessions.get() }
func (s *Store) SetPanelSessions(v map[string]SavedPanelState) { s.panelSessions.set(v) }
func (s *Store) UpdateCheckHours() *int                        { return s.updateCheckHours.ptr() }
func (s *Store) SetUpdateCheckHours(v *int)                    { s.updateCheckHours.setPtr(v) }
func (s *Store) UpdateChannel() string                         { return s.updateChannel.get() }
func (s *Store) SetUpdateChannel(v string)                     { s.updateChannel.set(v) }
func (s *Store) PreferredEditor() string                       { return s.preferredEditor.get() }
func (s *Store) SetPreferredEditor(v string)                   { s.preferredEditor.set(v) }
func (s *Store) CollapseProjectOnArchive() bool                { return s.collapseProjectOnArchive.get() }
func (s *Store) SetCollapseProjectOnArchive(v bool)            { s.collapseProjectOnArchive.set(v) }
func (s *Store) SessionGroupsEnabled() *bool                   { return s.sessionGroupsEnabled.ptr() }
func (s *Store) EnvironmentCard() *envview.Prefs               { return s.environmentCard.ptr() }
func (s *Store) SetEnvironmentCard(v *envview.Prefs)           { s.environmentCard.setPtr(v) }
func (s *Store) StartPane() *StartPanePrefs                    { return s.startPane.ptr() }
func (s *Store) SetStartPane(v *StartPanePrefs)                { s.startPane.setPtr(v) }
func (s *Store) Plugins() map[string]PluginPref {
	return cloneMap(s.plugins.get(pluginsEqual), clonePluginPref)
}
func (s *Store) MarketAutoUpdate() *bool                { return s.marketAutoUpdate.ptr() }
func (s *Store) SetMarketAutoUpdate(v *bool)            { s.marketAutoUpdate.setPtr(v) }
func (s *Store) ChatSplitRatio() float32                { return s.chatSplitRatio.get() }
func (s *Store) SetChatSplitRatio(v float32)            { s.chatSplitRatio.set(v) }
func (s *Store) SplitViewEnabled() *bool                { return s.splitViewEnabled.ptr() }
func (s *Store) NativeUIEnabled() *bool                 { return s.nativeUIEnabled.ptr() }
func (s *Store) WorktreeByProject() map[string]bool     { return s.worktreeByProject.get() }
func (s *Store) SetWorktreeByProject(v map[string]bool) { s.worktreeByProject.set(v) }
func (s *Store) OnboardingCompleted() bool              { return s.onboardingCompleted.get() }
func (s *Store) SetOnboardingCompleted(v bool)          { s.onboardingCompleted.set(v) }
func (s *Store) FoxIntroCompleted() bool                { return s.foxIntroCompleted.get() }
func (s *Store) SetFoxIntroCompleted(v bool)            { s.foxIntroCompleted.set(v) }

// SessionCardsShowTimer 订阅待审批和完成卡片的耗时显示偏好。
func (s *Store) SessionCardsShowTimer() bool { return s.sessionCardsShowTimer.get() }

// SetSessionCardsShowTimer 设置是否显示卡片耗时。
func (s *Store) SetSessionCardsShowTimer(on bool) { s.sessionCardsShowTimer.set(on) }

// SessionCardsClearDoneOnView 订阅查看会话后清除完成提示的偏好。
func (s *Store) SessionCardsClearDoneOnView() bool { return s.sessionCardsClearDoneOnView.get() }

// SetSessionCardsClearDoneOnView 设置查看后是否清除完成提示。
func (s *Store) SetSessionCardsClearDoneOnView(on bool) { s.sessionCardsClearDoneOnView.set(on) }

// SpawnOffersEnabled 返回是否启用「另开会话前先问我」（缺省开启）。
func (s *Store) SpawnOffersEnabled() bool { return s.spawnOffersEnabled.or(true) }

// SetSpawnOffersEnabled 更新「另开会话前先问我」偏好开关。
func (s *Store) SetSpawnOffersEnabled(on bool) { s.spawnOffersEnabled.setVal(on) }

// SpawnDismissedProposalIDs 返回持久化已忽略建议卡 ID 列表的深拷贝（FIFO 上限 200）。
func (s *Store) SpawnDismissedProposalIDs() []string { return s.spawnDismissedProposalIDs.get() }

// SetSpawnDismissedProposalIDs 清洗并按 FIFO 200 上限写入已忽略建议卡 ID 列表。
func (s *Store) SetSpawnDismissedProposalIDs(ids []string) {
	s.spawnDismissedProposalIDs.set(NormalizeSpawnDismissedProposalIDs(ids))
}

// SideChatDefaultModel 返回侧边聊天默认模型 ID（空串表示跟随当前主会话）。
func (s *Store) SideChatDefaultModel() string { return s.sideChatDefaultModel.get() }

// SetSideChatDefaultModel 更新侧边聊天默认模型 ID（空串表示跟随当前主会话）。
func (s *Store) SetSideChatDefaultModel(modelID string) {
	s.sideChatDefaultModel.set(strings.TrimSpace(modelID))
}

// SideChatConfirmCloseTab 返回关闭非空侧边聊天标签前是否二次确认（缺省开启）。
func (s *Store) SideChatConfirmCloseTab() bool { return s.sideChatConfirmCloseTab.or(true) }

// SetSideChatConfirmCloseTab 更新关闭非空侧边聊天标签前的确认开关。
func (s *Store) SetSideChatConfirmCloseTab(on bool) { s.sideChatConfirmCloseTab.setVal(on) }

// TerminalShell 返回内置终端首选 Shell 路径或名称（空串表示跟随系统默认）。
func (s *Store) TerminalShell() string { return s.terminalShell.get() }

// SetTerminalShell 更新内置终端首选 Shell（空串表示恢复自动）。
func (s *Store) SetTerminalShell(v string) { s.terminalShell.set(strings.TrimSpace(v)) }

// TerminalOptionAsAlt 返回 macOS 终端内是否将 Option 键映射为 Alt (Meta)。
func (s *Store) TerminalOptionAsAlt() bool { return s.terminalOptionAsAlt.get() }

// SetTerminalOptionAsAlt 更新 macOS 终端 Option 作为 Alt (Meta) 开关。
func (s *Store) SetTerminalOptionAsAlt(on bool) { s.terminalOptionAsAlt.set(on) }

// TerminalCursorStyle 返回内置终端原始光标形状偏好值。
func (s *Store) TerminalCursorStyle() string { return s.terminalCursorStyle.get() }

// SetTerminalCursorStyle 更新内置终端光标形状偏好。
func (s *Store) SetTerminalCursorStyle(v string) { s.terminalCursorStyle.set(strings.TrimSpace(v)) }

// ResolvedTerminalCursorStyle 返回归一化后的内置终端光标形状（缺省 block）。
func (s *Store) ResolvedTerminalCursorStyle() string {
	return Preferences{TerminalCursorStyle: s.terminalCursorStyle.get()}.ResolvedTerminalCursorStyle()
}

// TerminalCursorBlink 返回内置终端光标闪烁原始三态指针。
func (s *Store) TerminalCursorBlink() *bool { return s.terminalCursorBlink.ptr() }

// SetTerminalCursorBlink 更新内置终端光标闪烁偏好。
func (s *Store) SetTerminalCursorBlink(v *bool) { s.terminalCursorBlink.setPtr(v) }

// TerminalCursorBlinkEnabled 返回新建内置终端是否开启光标闪烁（缺省开启）。
func (s *Store) TerminalCursorBlinkEnabled() bool { return s.terminalCursorBlink.or(true) }

// TerminalCopyOnSelect 返回内置终端是否开启选中即复制。
func (s *Store) TerminalCopyOnSelect() bool { return s.terminalCopyOnSelect.get() }

// SetTerminalCopyOnSelect 更新内置终端选中即复制偏好（运行中终端立即热更新）。
func (s *Store) SetTerminalCopyOnSelect(on bool) { s.terminalCopyOnSelect.set(on) }

// 兼容 Preferences 全部既有通用、功能开关与策略派生方法。

func (s *Store) AutoTitleEnabled() bool     { return s.autoTitle.or(true) }
func (s *Store) NotificationsEnabled() bool { return s.systemNotifications.or(true) }
func (s *Store) KeepAwakeEnabled() bool     { return s.ResolvedKeepAwakePolicy() != KeepAwakePolicyOff }
func (s *Store) KeepAwakeDisplayEnabled() bool {
	return s.ResolvedKeepAwakePolicy() == KeepAwakePolicyDisplay
}
func (s *Store) DiffWrapEnabled() bool               { return s.diffWrap.or(false) }
func (s *Store) MarketAutoUpdateEnabled() bool       { return s.marketAutoUpdate.or(true) }
func (s *Store) IsSessionGroupsEnabled() bool        { return s.sessionGroupsEnabled.or(true) }
func (s *Store) SetSessionGroupsEnabled(on bool)     { s.sessionGroupsEnabled.setVal(on) }
func (s *Store) IsSplitViewEnabled() bool            { return s.splitViewEnabled.or(true) }
func (s *Store) SetSplitViewEnabled(on bool)         { s.splitViewEnabled.setVal(on) }
func (s *Store) IsNativeUIEnabled() bool             { return s.nativeUIEnabled.or(true) }
func (s *Store) SetNativeUIEnabled(on bool)          { s.nativeUIEnabled.setVal(on) }
func (s *Store) IsSpawnOffersEnabled() bool          { return s.spawnOffersEnabled.or(true) }
func (s *Store) IsSideChatConfirmCloseTab() bool     { return s.sideChatConfirmCloseTab.or(true) }
func (s *Store) EnvironmentCardPrefs() envview.Prefs { return s.environmentCard.norm() }
func (s *Store) StartPanePrefs() StartPanePrefs {
	return s.startPane.get(startPaneEqual).val.Normalized()
}
func (s *Store) ResolvedThinkingEffort() llm.ThinkingEffort {
	return Preferences{ThinkingEffort: s.thinkingEffort.get()}.ResolvedThinkingEffort()
}
func (s *Store) ResolvedRetryPolicy() llm.RetryPolicy {
	return Preferences{RetryPolicy: s.RetryPolicy()}.ResolvedRetryPolicy()
}
func (s *Store) ResolvedKeepAwakePolicy() string {
	return Preferences{KeepAwakePolicy: s.keepAwakePolicy.get()}.ResolvedKeepAwakePolicy()
}
func (s *Store) ResolvedPermissionMode() agent.PermissionMode {
	return Preferences{PermissionMode: s.permissionMode.get()}.ResolvedPermissionMode()
}
func (s *Store) ResolvedProjectSortMode() string {
	return Preferences{ProjectSortMode: s.projectSortMode.get()}.ResolvedProjectSortMode()
}
func (s *Store) ResolvedUpdateCheckHours() int {
	return Preferences{UpdateCheckHours: s.updateCheckHours.ptr()}.ResolvedUpdateCheckHours()
}
func (s *Store) ResolvedUpdateChannel() string {
	return Preferences{UpdateChannel: s.updateChannel.get()}.ResolvedUpdateChannel()
}
func (s *Store) ResolvedPersonalization() (string, string) {
	return Preferences{Personalization: s.personalization.ptr()}.ResolvedPersonalization()
}
func (s *Store) ResolvedChatSplitRatio() float32 {
	return Preferences{ChatSplitRatio: s.chatSplitRatio.get()}.ResolvedChatSplitRatio()
}

// 侧栏双自定义导航入口（顶部胶囊栏与下方快捷列表）响应式读写与拖拽落位方法。

func (s *Store) sidebarTopNavPrefs() Preferences {
	return Preferences{SidebarTopNav: s.sidebarTopNav.ptr()}
}
func (s *Store) sidebarShortcutsPrefs() Preferences {
	return Preferences{SidebarShortcuts: s.sidebarShortcuts.ptr()}
}
func (s *Store) sidebarNavPrefs() Preferences {
	return Preferences{
		SidebarTopNav:    s.sidebarTopNav.ptr(),
		SidebarShortcuts: s.sidebarShortcuts.ptr(),
	}
}
func (s *Store) updateSidebarNav(fn func(*Preferences) bool) bool {
	if s == nil {
		return false
	}
	p := Preferences{
		SidebarTopNav:    s.sidebarTopNav.peekPtr(),
		SidebarShortcuts: s.sidebarShortcuts.peekPtr(),
	}
	ok := fn(&p)
	s.sidebarTopNav.setPtr(p.SidebarTopNav)
	s.sidebarShortcuts.setPtr(p.SidebarShortcuts)
	return ok
}
func (s *Store) mutateSidebarNav(fn func(*Preferences)) {
	s.updateSidebarNav(func(p *Preferences) bool {
		fn(p)
		return true
	})
}
func (s *Store) toggleSidebarNavItem(id string, fn func(*Preferences, string) bool) bool {
	return s.updateSidebarNav(func(p *Preferences) bool { return fn(p, id) })
}

func (s *Store) ResolvedSidebarTopNav() []string {
	return s.sidebarTopNavPrefs().ResolvedSidebarTopNav()
}
func (s *Store) ResolvedSidebarShortcuts() []string {
	return s.sidebarNavPrefs().ResolvedSidebarShortcuts()
}
func (s *Store) HasCustomSidebarTopNav() bool {
	return s.sidebarTopNavPrefs().HasCustomSidebarTopNav()
}
func (s *Store) HasCustomSidebarShortcuts() bool {
	return s.sidebarShortcutsPrefs().HasCustomSidebarShortcuts()
}
func (s *Store) HasCustomSidebarNav() bool {
	return s.sidebarNavPrefs().HasCustomSidebarNav()
}
func (s *Store) IsSidebarTopNavPinned(id string) bool {
	return s.sidebarTopNavPrefs().IsSidebarTopNavPinned(id)
}
func (s *Store) IsSidebarShortcutPinned(id string) bool {
	return s.sidebarNavPrefs().IsSidebarShortcutPinned(id)
}
func (s *Store) ResetAllSidebarNav() {
	s.mutateSidebarNav((*Preferences).ResetAllSidebarNav)
}
func (s *Store) SetSidebarTopNav(ids []string) {
	s.mutateSidebarNav(func(p *Preferences) { p.SetSidebarTopNav(ids) })
}
func (s *Store) SetSidebarShortcuts(ids []string) {
	s.mutateSidebarNav(func(p *Preferences) { p.SetSidebarShortcuts(ids) })
}
func (s *Store) ToggleSidebarTopNav(id string) bool {
	return s.toggleSidebarNavItem(id, (*Preferences).ToggleSidebarTopNav)
}
func (s *Store) ToggleSidebarShortcut(id string) bool {
	return s.toggleSidebarNavItem(id, (*Preferences).ToggleSidebarShortcut)
}
func (s *Store) MoveSidebarTopNav(ids []string, from, to int) bool {
	return s.updateSidebarNav(func(p *Preferences) bool { return p.MoveSidebarTopNav(ids, from, to) })
}
func (s *Store) MoveSidebarShortcut(ids []string, from, to int) bool {
	return s.updateSidebarNav(func(p *Preferences) bool { return p.MoveSidebarShortcut(ids, from, to) })
}
func (s *Store) PlaceSidebarTopNavAt(ids []string, id string, idx int) bool {
	return s.updateSidebarNav(func(p *Preferences) bool { return p.PlaceSidebarTopNavAt(ids, id, idx) })
}
func (s *Store) PlaceSidebarShortcutAt(ids []string, id string, idx int) bool {
	return s.updateSidebarNav(func(p *Preferences) bool { return p.PlaceSidebarShortcutAt(ids, id, idx) })
}

// PanelSession / SetPanelSession / DeletePanelSession 提供按会话隔离的面板恢复状态深拷贝读写。
func (s *Store) PanelSession(sid string) (SavedPanelState, bool) {
	if st, ok := s.panelSessions.fnCell.get(panelEqual)[sid]; ok {
		return clonePanel(st), true
	}
	return SavedPanelState{}, false
}
func (s *Store) SetPanelSession(sid string, st SavedPanelState) {
	if s != nil {
		next := s.panelSessions.peekClone()
		if next == nil {
			next = map[string]SavedPanelState{}
		}
		next[sid] = clonePanel(st)
		s.panelSessions.fnCell.set(next, panelEqual)
	}
}
func (s *Store) DeletePanelSession(sid string) {
	if s == nil {
		return
	}
	cur := s.panelSessions.peek()
	if _, ok := cur[sid]; ok {
		next := cloneMap(cur, clonePanel)
		delete(next, sid)
		s.panelSessions.fnCell.set(next, panelEqual)
	}
}

// SetPlugins 按值判等差量写入插件偏好映射（深拷贝隔离外部引用）。
func (s *Store) SetPlugins(v map[string]PluginPref) {
	if s == nil {
		return
	}
	s.plugins.set(cloneMap(v, clonePluginPref), pluginsEqual)
}
func (s *Store) mutatePlugins(fn func(*Preferences)) {
	if s != nil {
		p := Preferences{Plugins: cloneMap(s.plugins.peek(), clonePluginPref)}
		fn(&p)
		s.SetPlugins(p.Plugins)
	}
}
func (s *Store) pluginsPrefs() Preferences {
	return Preferences{Plugins: s.plugins.get(pluginsEqual)}
}
func (s *Store) PluginEnabled(id string, def bool) bool {
	return s.pluginsPrefs().PluginEnabled(id, def)
}
func (s *Store) SetPluginEnabled(id string, on bool) {
	s.mutatePlugins(func(p *Preferences) { p.SetPluginEnabled(id, on) })
}
func (s *Store) PluginExternalMCPGranted(id string) bool {
	return s.pluginsPrefs().PluginExternalMCPGranted(id)
}
func (s *Store) SetPluginExternalMCPGranted(id string, granted bool) {
	s.mutatePlugins(func(p *Preferences) { p.SetPluginExternalMCPGranted(id, granted) })
}

// PluginToolsPinned / SetPluginToolsPinned 响应式读写外部插件工具常驻直曝偏好。
func (s *Store) PluginToolsPinned(id string) bool {
	return s.pluginsPrefs().PluginToolsPinned(id)
}
func (s *Store) SetPluginToolsPinned(id string, pinned bool) {
	s.mutatePlugins(func(p *Preferences) { p.SetPluginToolsPinned(id, pinned) })
}

// WorktreeEnabledForProject / SetWorktreeForProject 响应式读写项目级默认工作树偏好。
func (s *Store) WorktreeEnabledForProject(projectID string) bool {
	if key := strings.TrimSpace(projectID); key != "" {
		return s.worktreeByProject.fnCell.get(worktreeEqual)[key]
	}
	return false
}
func (s *Store) SetWorktreeForProject(projectID string, enabled bool) {
	key := strings.TrimSpace(projectID)
	if s == nil || key == "" {
		return
	}
	next := maps.Clone(s.worktreeByProject.peek())
	if enabled && next == nil {
		next = map[string]bool{}
	}
	if enabled {
		next[key] = true
	} else {
		delete(next, key)
		if len(next) == 0 {
			next = nil
		}
	}
	s.worktreeByProject.fnCell.set(next, worktreeEqual)
}
