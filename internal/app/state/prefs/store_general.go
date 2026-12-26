// store_general.go 提供 prefs.Store 全部 39 项通用、模型、侧栏、面板、环境卡、插件与工作树偏好的读写及派生访问器。
package prefs

import (
	"maps"
	"strings"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

func (s *Store) loadGeneral(p Preferences) {
	s.model.set(p.Model)
	s.imageModel.set(p.ImageModel)
	s.starred.set(p.StarredModels)
	s.thinkEff.set(p.ThinkingEffort)
	s.showThinking.set(p.ShowThinking)
	s.autoTitle.setPtr(p.AutoTitle)
	s.titleModel.set(p.TitleModel)
	s.personalization.setPtr(p.Personalization)
	s.retry.set(optMapIn(p.RetryPolicy, retryToVal))
	s.sysNotifs.setPtr(p.SystemNotifications)
	s.awakePol.set(p.KeepAwakePolicy)
	s.sidebarW.set(p.SidebarWidth)
	s.top.setPtr(p.SidebarTopNav)
	s.sh.setPtr(p.SidebarShortcuts)
	s.panelW.set(p.PanelWidth)
	s.collSec.set(p.CollapsedSections)
	s.collThr.set(p.CollapsedThreads)
	s.permMode.set(p.PermissionMode)
	s.selProjID.set(p.SelectedProjectID)
	s.chatWSRoot.set(p.ChatWorkspaceRoot)
	s.diffSplit.set(p.DiffSplit)
	s.diffWrap.setPtr(p.DiffWrap)
	s.diffTree.set(p.DiffTreeView)
	s.projSort.set(p.ProjectSortMode)
	s.panelSessions.set(p.PanelSessions)
	s.updHrs.setPtr(p.UpdateCheckHours)
	s.updChan.set(p.UpdateChannel)
	s.prefEditor.set(p.PreferredEditor)
	s.collapseArch.set(p.CollapseProjectOnArchive)
	s.sessGroups.setPtr(p.SessionGroupsEnabled)
	s.envCard.setPtr(p.EnvironmentCard)
	s.startPane.setPtr(p.StartPane)
	s.SetPlugins(p.Plugins)
	s.marketAuto.setPtr(p.MarketAutoUpdate)
	s.splitR.set(p.ChatSplitRatio)
	s.splitView.setPtr(p.SplitViewEnabled)
	s.nativeUI.setPtr(p.NativeUIEnabled)
	s.worktree.set(p.WorktreeByProject)
	s.onboardingDone.set(p.OnboardingCompleted)
}

func (s *Store) snapshotGeneral(p *Preferences) {
	p.Model, p.ImageModel = s.model.peek(), s.imageModel.peek()
	p.StarredModels = s.starred.peekClone()
	p.ThinkingEffort, p.ShowThinking = s.thinkEff.peek(), s.showThinking.peek()
	p.AutoTitle, p.TitleModel = s.autoTitle.peekPtr(), s.titleModel.peek()
	p.Personalization = s.personalization.peekPtr()
	p.RetryPolicy = optMapOut(s.retry.peek(), retryFromVal)
	p.SystemNotifications, p.KeepAwakePolicy = s.sysNotifs.peekPtr(), s.awakePol.peek()
	p.SidebarWidth, p.PanelWidth = s.sidebarW.peek(), s.panelW.peek()
	p.SidebarTopNav, p.SidebarShortcuts = s.top.peekPtr(), s.sh.peekPtr()
	p.CollapsedSections, p.CollapsedThreads = s.collSec.peekClone(), s.collThr.peekClone()
	p.PermissionMode, p.ProjectSortMode = s.permMode.peek(), s.projSort.peek()
	p.SelectedProjectID, p.ChatWorkspaceRoot = s.selProjID.peek(), s.chatWSRoot.peek()
	p.DiffSplit, p.DiffWrap = s.diffSplit.peek(), s.diffWrap.peekPtr()
	p.DiffTreeView, p.CollapseProjectOnArchive = s.diffTree.peek(), s.collapseArch.peek()
	p.PanelSessions = s.panelSessions.peekClone()
	p.UpdateCheckHours, p.UpdateChannel = s.updHrs.peekPtr(), s.updChan.peek()
	p.PreferredEditor, p.ChatSplitRatio = s.prefEditor.peek(), s.splitR.peek()
	p.SessionGroupsEnabled, p.MarketAutoUpdate = s.sessGroups.peekPtr(), s.marketAuto.peekPtr()
	p.EnvironmentCard, p.StartPane = s.envCard.peekPtr(), s.startPane.peekPtr()
	p.Plugins = cloneMap(s.plugs.peek(), clonePlug)
	p.SplitViewEnabled, p.NativeUIEnabled = s.splitView.peekPtr(), s.nativeUI.peekPtr()
	p.WorktreeByProject, p.OnboardingCompleted = s.worktree.peekClone(), s.onboardingDone.peek()
}

// 原始通用、模型、侧栏、面板与功能开关字段响应式读写器（全部返回深拷贝，不暴露内部引用）。

func (s *Store) Model() string                                 { return s.model.get() }
func (s *Store) SetModel(v string)                             { s.model.set(v) }
func (s *Store) ImageModel() string                            { return s.imageModel.get() }
func (s *Store) SetImageModel(v string)                        { s.imageModel.set(v) }
func (s *Store) StarredModels() []string                       { return s.starred.get() }
func (s *Store) SetStarredModels(v []string)                   { s.starred.set(v) }
func (s *Store) ThinkingEffort() string                        { return s.thinkEff.get() }
func (s *Store) SetThinkingEffort(v string)                    { s.thinkEff.set(v) }
func (s *Store) ShowThinking() bool                            { return s.showThinking.get() }
func (s *Store) SetShowThinking(v bool)                        { s.showThinking.set(v) }
func (s *Store) AutoTitle() *bool                              { return s.autoTitle.ptr() }
func (s *Store) SetAutoTitle(v *bool)                          { s.autoTitle.setPtr(v) }
func (s *Store) TitleModel() string                            { return s.titleModel.get() }
func (s *Store) SetTitleModel(v string)                        { s.titleModel.set(v) }
func (s *Store) Personalization() *PersonalizationPrefs        { return s.personalization.ptr() }
func (s *Store) SetPersonalization(v *PersonalizationPrefs)    { s.personalization.setPtr(v) }
func (s *Store) RetryPolicy() *llm.RetryPolicy                 { return optMapOut(s.retry.get(), retryFromVal) }
func (s *Store) SetRetryPolicy(v *llm.RetryPolicy)             { s.retry.set(optMapIn(v, retryToVal)) }
func (s *Store) SystemNotifications() *bool                    { return s.sysNotifs.ptr() }
func (s *Store) SetSystemNotifications(v *bool)                { s.sysNotifs.setPtr(v) }
func (s *Store) KeepAwakePolicy() string                       { return s.awakePol.get() }
func (s *Store) SetKeepAwakePolicy(v string)                   { s.awakePol.set(v) }
func (s *Store) SidebarWidth() float32                         { return s.sidebarW.get() }
func (s *Store) SetSidebarWidth(v float32)                     { s.sidebarW.set(v) }
func (s *Store) SidebarTopNav() *[]string                      { return s.top.ptr() }
func (s *Store) SidebarShortcuts() *[]string                   { return s.sh.ptr() }
func (s *Store) PanelWidth() float32                           { return s.panelW.get() }
func (s *Store) SetPanelWidth(v float32)                       { s.panelW.set(v) }
func (s *Store) CollapsedSections() []string                   { return s.collSec.get() }
func (s *Store) SetCollapsedSections(v []string)               { s.collSec.set(v) }
func (s *Store) CollapsedThreads() []string                    { return s.collThr.get() }
func (s *Store) SetCollapsedThreads(v []string)                { s.collThr.set(v) }
func (s *Store) PermissionMode() string                        { return s.permMode.get() }
func (s *Store) SetPermissionMode(v string)                    { s.permMode.set(v) }
func (s *Store) SelectedProjectID() string                     { return s.selProjID.get() }
func (s *Store) SetSelectedProjectID(v string)                 { s.selProjID.set(v) }
func (s *Store) ChatWorkspaceRoot() string                     { return s.chatWSRoot.get() }
func (s *Store) SetChatWorkspaceRoot(v string)                 { s.chatWSRoot.set(v) }
func (s *Store) DiffSplit() bool                               { return s.diffSplit.get() }
func (s *Store) SetDiffSplit(v bool)                           { s.diffSplit.set(v) }
func (s *Store) DiffWrap() *bool                               { return s.diffWrap.ptr() }
func (s *Store) SetDiffWrap(v *bool)                           { s.diffWrap.setPtr(v) }
func (s *Store) DiffTreeView() bool                            { return s.diffTree.get() }
func (s *Store) SetDiffTreeView(v bool)                        { s.diffTree.set(v) }
func (s *Store) ProjectSortMode() string                       { return s.projSort.get() }
func (s *Store) SetProjectSortMode(v string)                   { s.projSort.set(v) }
func (s *Store) PanelSessions() map[string]SavedPanelState     { return s.panelSessions.get() }
func (s *Store) SetPanelSessions(v map[string]SavedPanelState) { s.panelSessions.set(v) }
func (s *Store) UpdateCheckHours() *int                        { return s.updHrs.ptr() }
func (s *Store) SetUpdateCheckHours(v *int)                    { s.updHrs.setPtr(v) }
func (s *Store) UpdateChannel() string                         { return s.updChan.get() }
func (s *Store) SetUpdateChannel(v string)                     { s.updChan.set(v) }
func (s *Store) PreferredEditor() string                       { return s.prefEditor.get() }
func (s *Store) SetPreferredEditor(v string)                   { s.prefEditor.set(v) }
func (s *Store) CollapseProjectOnArchive() bool                { return s.collapseArch.get() }
func (s *Store) SetCollapseProjectOnArchive(v bool)            { s.collapseArch.set(v) }
func (s *Store) SessionGroupsEnabled() *bool                   { return s.sessGroups.ptr() }
func (s *Store) EnvironmentCard() *envview.Prefs               { return s.envCard.ptr() }
func (s *Store) SetEnvironmentCard(v *envview.Prefs)           { s.envCard.setPtr(v) }
func (s *Store) StartPane() *StartPanePrefs                    { return s.startPane.ptr() }
func (s *Store) SetStartPane(v *StartPanePrefs)                { s.startPane.setPtr(v) }
func (s *Store) Plugins() map[string]PluginPref                { return cloneMap(s.plugs.get(pluginsEq), clonePlug) }
func (s *Store) MarketAutoUpdate() *bool                       { return s.marketAuto.ptr() }
func (s *Store) SetMarketAutoUpdate(v *bool)                   { s.marketAuto.setPtr(v) }
func (s *Store) ChatSplitRatio() float32                       { return s.splitR.get() }
func (s *Store) SetChatSplitRatio(v float32)                   { s.splitR.set(v) }
func (s *Store) SplitViewEnabled() *bool                       { return s.splitView.ptr() }
func (s *Store) NativeUIEnabled() *bool                        { return s.nativeUI.ptr() }
func (s *Store) WorktreeByProject() map[string]bool            { return s.worktree.get() }
func (s *Store) SetWorktreeByProject(v map[string]bool)        { s.worktree.set(v) }
func (s *Store) OnboardingCompleted() bool                     { return s.onboardingDone.get() }
func (s *Store) SetOnboardingCompleted(v bool)                 { s.onboardingDone.set(v) }

// 兼容 Preferences 全部既有通用、功能开关与策略派生方法。

func (s *Store) AutoTitleEnabled() bool     { return s.autoTitle.or(true) }
func (s *Store) NotificationsEnabled() bool { return s.sysNotifs.or(true) }
func (s *Store) KeepAwakeEnabled() bool     { return s.ResolvedKeepAwakePolicy() != KeepAwakePolicyOff }
func (s *Store) KeepAwakeDisplayEnabled() bool {
	return s.ResolvedKeepAwakePolicy() == KeepAwakePolicyDisplay
}
func (s *Store) DiffWrapEnabled() bool               { return s.diffWrap.or(false) }
func (s *Store) MarketAutoUpdateEnabled() bool       { return s.marketAuto.or(true) }
func (s *Store) IsSessionGroupsEnabled() bool        { return s.sessGroups.or(true) }
func (s *Store) SetSessionGroupsEnabled(on bool)     { s.sessGroups.setVal(on) }
func (s *Store) IsSplitViewEnabled() bool            { return s.splitView.or(true) }
func (s *Store) SetSplitViewEnabled(on bool)         { s.splitView.setVal(on) }
func (s *Store) IsNativeUIEnabled() bool             { return s.nativeUI.or(true) }
func (s *Store) SetNativeUIEnabled(on bool)          { s.nativeUI.setVal(on) }
func (s *Store) EnvironmentCardPrefs() envview.Prefs { return s.envCard.norm() }
func (s *Store) StartPanePrefs() StartPanePrefs      { return s.startPane.get(startEq).val.Normalized() }
func (s *Store) ResolvedThinkingEffort() llm.ThinkingEffort {
	return dto{ThinkingEffort: s.thinkEff.get()}.ResolvedThinkingEffort()
}
func (s *Store) ResolvedRetryPolicy() llm.RetryPolicy {
	return dto{RetryPolicy: s.RetryPolicy()}.ResolvedRetryPolicy()
}
func (s *Store) ResolvedKeepAwakePolicy() string {
	return dto{KeepAwakePolicy: s.awakePol.get()}.ResolvedKeepAwakePolicy()
}
func (s *Store) ResolvedPermissionMode() agent.PermissionMode {
	return dto{PermissionMode: s.permMode.get()}.ResolvedPermissionMode()
}
func (s *Store) ResolvedProjectSortMode() string {
	return dto{ProjectSortMode: s.projSort.get()}.ResolvedProjectSortMode()
}
func (s *Store) ResolvedUpdateCheckHours() int {
	return dto{UpdateCheckHours: s.updHrs.ptr()}.ResolvedUpdateCheckHours()
}
func (s *Store) ResolvedUpdateChannel() string {
	return dto{UpdateChannel: s.updChan.get()}.ResolvedUpdateChannel()
}
func (s *Store) ResolvedPersonalization() (string, string) {
	return dto{Personalization: s.personalization.ptr()}.ResolvedPersonalization()
}
func (s *Store) ResolvedChatSplitRatio() float32 {
	return dto{ChatSplitRatio: s.splitR.get()}.ResolvedChatSplitRatio()
}

// 侧栏双自定义导航入口（顶部胶囊栏与下方快捷列表）响应式读写与拖拽落位方法。

func (s *Store) topNavP() dto { return dto{SidebarTopNav: s.top.ptr()} }
func (s *Store) shortP() dto  { return dto{SidebarShortcuts: s.sh.ptr()} }
func (s *Store) navP() dto    { return dto{SidebarTopNav: s.top.ptr(), SidebarShortcuts: s.sh.ptr()} }
func (s *Store) nav(fn func(*dto) bool) bool {
	if s == nil {
		return false
	}
	p := dto{SidebarTopNav: s.top.peekPtr(), SidebarShortcuts: s.sh.peekPtr()}
	ok := fn(&p)
	s.top.setPtr(p.SidebarTopNav)
	s.sh.setPtr(p.SidebarShortcuts)
	return ok
}
func (s *Store) nDo(fn func(*dto)) {
	s.nav(func(p *dto) bool {
		fn(p)
		return true
	})
}
func (s *Store) nID(id string, fn func(*dto, string) bool) bool {
	return s.nav(func(p *dto) bool { return fn(p, id) })
}

func (s *Store) ResolvedSidebarTopNav() []string        { return s.topNavP().ResolvedSidebarTopNav() }
func (s *Store) ResolvedSidebarShortcuts() []string     { return s.navP().ResolvedSidebarShortcuts() }
func (s *Store) HasCustomSidebarTopNav() bool           { return s.topNavP().HasCustomSidebarTopNav() }
func (s *Store) HasCustomSidebarShortcuts() bool        { return s.shortP().HasCustomSidebarShortcuts() }
func (s *Store) HasCustomSidebarNav() bool              { return s.navP().HasCustomSidebarNav() }
func (s *Store) IsSidebarTopNavPinned(id string) bool   { return s.topNavP().IsSidebarTopNavPinned(id) }
func (s *Store) IsSidebarShortcutPinned(id string) bool { return s.navP().IsSidebarShortcutPinned(id) }
func (s *Store) ResetAllSidebarNav()                    { s.nDo((*dto).ResetAllSidebarNav) }
func (s *Store) SetSidebarTopNav(ids []string)          { s.nDo(func(p *dto) { p.SetSidebarTopNav(ids) }) }
func (s *Store) SetSidebarShortcuts(ids []string)       { s.nDo(func(p *dto) { p.SetSidebarShortcuts(ids) }) }
func (s *Store) ToggleSidebarTopNav(id string) bool     { return s.nID(id, (*dto).ToggleSidebarTopNav) }
func (s *Store) ToggleSidebarShortcut(id string) bool   { return s.nID(id, (*dto).ToggleSidebarShortcut) }
func (s *Store) MoveSidebarTopNav(ids []string, from, to int) bool {
	return s.nav(func(p *dto) bool { return p.MoveSidebarTopNav(ids, from, to) })
}
func (s *Store) MoveSidebarShortcut(ids []string, from, to int) bool {
	return s.nav(func(p *dto) bool { return p.MoveSidebarShortcut(ids, from, to) })
}
func (s *Store) PlaceSidebarTopNavAt(ids []string, id string, idx int) bool {
	return s.nav(func(p *dto) bool { return p.PlaceSidebarTopNavAt(ids, id, idx) })
}
func (s *Store) PlaceSidebarShortcutAt(ids []string, id string, idx int) bool {
	return s.nav(func(p *dto) bool { return p.PlaceSidebarShortcutAt(ids, id, idx) })
}

// PanelSession / SetPanelSession / DeletePanelSession 提供按会话隔离的面板恢复状态深拷贝读写。
func (s *Store) PanelSession(sid string) (SavedPanelState, bool) {
	if st, ok := s.panelSessions.fnCell.get(panelEq)[sid]; ok {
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
		s.panelSessions.fnCell.set(next, panelEq)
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
		s.panelSessions.fnCell.set(next, panelEq)
	}
}

func (s *Store) ensurePluginsRev() *ui.Signal[uint64] {
	if s == nil {
		return ui.NewSignal(uint64(0))
	}
	if s.pluginsRev == nil {
		s.pluginsRev = ui.NewSignal(uint64(0))
	}
	return s.pluginsRev
}

// PluginsRev 返回插件偏好变更修订只读信号（零值惰性安全），BumpPlugins 在主线程递增修订号。
func (s *Store) PluginsRev() ui.Reader[uint64] { return s.ensurePluginsRev() }
func (s *Store) BumpPlugins() {
	if s != nil {
		sig := s.ensurePluginsRev()
		sig.Set(sig.Peek() + 1)
	}
}
func (s *Store) SetPlugins(v map[string]PluginPref) {
	if s == nil {
		return
	}
	if next := cloneMap(v, clonePlug); !pluginsEq(s.plugs.peek(), next) {
		s.plugs.set(next, pluginsEq)
		s.BumpPlugins()
	}
}
func (s *Store) pDo(fn func(*dto)) {
	if s != nil {
		p := dto{Plugins: cloneMap(s.plugs.peek(), clonePlug)}
		fn(&p)
		s.SetPlugins(p.Plugins)
	}
}
func (s *Store) pP() dto                                { return dto{Plugins: s.plugs.get(pluginsEq)} }
func (s *Store) PluginEnabled(id string, def bool) bool { return s.pP().PluginEnabled(id, def) }
func (s *Store) SetPluginEnabled(id string, on bool) {
	s.pDo(func(p *dto) { p.SetPluginEnabled(id, on) })
}
func (s *Store) PluginExternalMCPGranted(id string) bool { return s.pP().PluginExternalMCPGranted(id) }
func (s *Store) SetPluginExternalMCPGranted(id string, granted bool) {
	s.pDo(func(p *dto) { p.SetPluginExternalMCPGranted(id, granted) })
}

// WorktreeEnabledForProject / SetWorktreeForProject 响应式读写项目级默认工作树偏好。
func (s *Store) WorktreeEnabledForProject(projectID string) bool {
	if key := strings.TrimSpace(projectID); key != "" {
		return s.worktree.fnCell.get(wtEq)[key]
	}
	return false
}
func (s *Store) SetWorktreeForProject(projectID string, enabled bool) {
	key := strings.TrimSpace(projectID)
	if s == nil || key == "" {
		return
	}
	next := maps.Clone(s.worktree.peek())
	if enabled && next == nil {
		next = map[string]bool{}
	}
	if enabled {
		next[key] = true
	} else if delete(next, key); len(next) == 0 {
		next = nil
	}
	s.worktree.fnCell.set(next, wtEq)
}
