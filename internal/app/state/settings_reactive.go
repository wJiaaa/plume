// settings_reactive.go 管理设置弹窗、外观、窗口减动效绑定（P25 唯一 SetMotion 写口）与模型设置页的细粒度主线程响应式信号。
package state

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/appearance"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

// WatchOpen 响应式订阅设置浮层打开态。
func (s *SettingsUIState) WatchOpen() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.openSig, s.SettingsOpen)
}

// SetOpen 在主线程更新设置浮层打开态并同步原生信号。
func (s *SettingsUIState) SetOpen(open bool) {
	if s != nil {
		setLazySignal(&s.SettingsOpen, &s.openSig, open)
	}
}

// WatchSection 响应式订阅设置弹窗当前激活分组。
func (s *SettingsUIState) WatchSection() SettingsSectionID {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.sectionSig, s.SettingsSection)
}

// SetSection 在主线程更新设置弹窗当前激活分组并同步原生信号。
func (s *SettingsUIState) SetSection(sec SettingsSectionID) {
	if s != nil {
		setLazySignal(&s.SettingsSection, &s.sectionSig, sec)
	}
}

// WatchColorPickerKey 响应式订阅当前打开的取色器锚点键（空串表示关闭）。
func (s *SettingsUIState) WatchColorPickerKey() string {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.colorPickerKeySig, s.ColorPickerKey)
}

// SetColorPickerKey 在主线程更新取色器锚点键并同步原生信号。
func (s *SettingsUIState) SetColorPickerKey(key string) {
	if s != nil {
		setLazySignal(&s.ColorPickerKey, &s.colorPickerKeySig, key)
	}
}

// WatchRetryOpenKind 响应式订阅自动重试策略手风琴当前展开的失败分类。
func (s *SettingsUIState) WatchRetryOpenKind() llm.FailureKind {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.retryOpenKindSig, s.RetryOpenKind)
}

// SetRetryOpenKind 在主线程更新自动重试手风琴展开项并同步原生信号。
func (s *SettingsUIState) SetRetryOpenKind(kind llm.FailureKind) {
	if s != nil {
		setLazySignal(&s.RetryOpenKind, &s.retryOpenKindSig, kind)
	}
}

// WatchPluginDetailRev 响应式订阅插件设置二级详情面包屑修订号。
func (s *SettingsUIState) WatchPluginDetailRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.pluginDetailRev).Get()
}

// BumpPluginDetailRev 在主线程递增插件设置二级详情面包屑修订号。
func (s *SettingsUIState) BumpPluginDetailRev() {
	if s != nil {
		bumpRevSignal(&s.pluginDetailRev)
	}
}

// WatchOpenAtLogin 响应式订阅开机自启开关的原生运行时状态。
func (s *SettingsUIState) WatchOpenAtLogin() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.openAtLoginSig, s.OpenAtLoginState)
}

// SetOpenAtLogin 在主线程更新开机自启运行时状态并同步原生信号。
func (s *SettingsUIState) SetOpenAtLogin(on bool) {
	if s != nil {
		setLazySignal(&s.OpenAtLoginState, &s.openAtLoginSig, on)
	}
}

// WatchMotionDraft 响应式订阅交互动效滑块拖动期间的实时草稿。
func (s *SettingsUIState) WatchMotionDraft() prefs.MotionDraftSnap {
	if s == nil {
		return prefs.MotionDraftSnap{}
	}
	return watchLazySignal(&s.motionDraftSig, s.motionDraft)
}

// SetMotionDraft 在主线程更新交互动效实时草稿并同步原生信号。
func (s *SettingsUIState) SetMotionDraft(draft prefs.MotionDraftSnap) {
	if s != nil {
		setLazySignal(&s.motionDraft, &s.motionDraftSig, draft)
	}
}

// WatchMarkdownStyleDraft 响应式订阅阅读排版滑块拖动期间的实时草稿。
func (s *SettingsUIState) WatchMarkdownStyleDraft() prefs.MarkdownStyleDraftSnap {
	if s == nil {
		return prefs.MarkdownStyleDraftSnap{}
	}
	return watchLazySignal(&s.markdownStyleDraftSig, s.markdownStyleDraft)
}

// SetMarkdownStyleDraft 在主线程更新阅读排版实时草稿并同步原生信号。
func (s *SettingsUIState) SetMarkdownStyleDraft(draft prefs.MarkdownStyleDraftSnap) {
	if s != nil {
		setLazySignal(&s.markdownStyleDraft, &s.markdownStyleDraftSig, draft)
	}
}

// WatchAlwaysAllowRev 响应式订阅始终允许授权列表变更修订号。
func (s *SettingsUIState) WatchAlwaysAllowRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.alwaysAllowRev).Get()
}

// BumpAlwaysAllowRev 在主线程递增始终允许授权列表变更修订号。
func (s *SettingsUIState) BumpAlwaysAllowRev() {
	if s != nil {
		bumpRevSignal(&s.alwaysAllowRev)
	}
}

// WatchSideChatModel 响应式订阅侧边聊天默认模型设置。
func (s *SettingsUIState) WatchSideChatModel() string {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.sideChatModelSig, s.sideChatModel)
}

// SideChatEnabled 非追踪读取侧边聊天插件启用态（未显式同步前默认开启）。
func (s *SettingsUIState) SideChatEnabled() bool {
	if s == nil || !s.sideChatEnabledSet {
		return true
	}
	return s.sideChatEnabled
}

// WatchSideChatEnabled 响应式订阅侧边聊天插件启用态。
func (s *SettingsUIState) WatchSideChatEnabled() bool {
	if s == nil {
		return true
	}
	return watchLazySignal(&s.sideChatEnabledSig, s.SideChatEnabled())
}

// SetSideChatSettings 在主线程差量更新侧边聊天默认模型与启用态原生信号。
func (s *SettingsUIState) SetSideChatSettings(modelID string, enabled bool) {
	if s == nil {
		return
	}
	s.sideChatEnabledSet = true
	setLazySignal(&s.sideChatModel, &s.sideChatModelSig, strings.TrimSpace(modelID))
	setLazySignal(&s.sideChatEnabled, &s.sideChatEnabledSig, enabled)
}

// WatchMemoryModel 响应式订阅长期记忆整理默认模型设置。
func (s *SettingsUIState) WatchMemoryModel() string {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.memoryModelSig, s.memoryModel)
}

// WatchMemoryAutoEnabled 响应式订阅长期记忆自动整理开关态。
func (s *SettingsUIState) WatchMemoryAutoEnabled() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.memoryAutoEnabledSig, s.memoryAutoEnabled)
}

// SetMemorySettings 在主线程差量更新长期记忆整理模型与自动整理开关原生信号。
func (s *SettingsUIState) SetMemorySettings(modelID string, autoEnabled bool) {
	if s == nil {
		return
	}
	setLazySignal(&s.memoryModel, &s.memoryModelSig, strings.TrimSpace(modelID))
	setLazySignal(&s.memoryAutoEnabled, &s.memoryAutoEnabledSig, autoEnabled)
}

// MotionSettingFor 将三态「减少动态效果」偏好（"system"/"on"/"off"）映射为 MyGo 原生窗口动效策略。
func MotionSettingFor(mode string) ui.MotionSetting {
	switch mode {
	case "on":
		return ui.MotionReduced
	case "off":
		return ui.MotionFull
	default:
		return ui.MotionSystem
	}
}

// BindWindowMotion 将应用三态 ReduceMotion 偏好唯一接入当前窗口的 c.SetMotion，
// 使 c.Preferences().ReduceMotion 成为窗口动画、滚动物理与原生过渡的唯一减动效事实源。
func (a *App) BindWindowMotion(c *ui.Context) {
	if a == nil || c == nil {
		return
	}
	ui.Watch(func() ui.MotionSetting {
		return MotionSettingFor(a.Prefs.ReduceMotionMode())
	}, func(setting, _ ui.MotionSetting) {
		c.SetMotion(setting)
	})
}

// BindWindowAppearance 为主窗口一次性挂载色板、字体、交互动效、阅读排版与指针光标 ThemeKey（响应拖动草稿实时预览）。
func (a *App) BindWindowAppearance(palette ui.Reader[theme.Palette]) {
	a.bindWindowAppearanceInternal(palette, true)
}

// BindPopoutWindowAppearance 为独立会话/面板副窗一次性挂载色板、字体、交互动效、阅读排版与指针光标 ThemeKey（仅响应已提交配置，拖动期零跨窗扰动）。
func (a *App) BindPopoutWindowAppearance(palette ui.Reader[theme.Palette]) {
	a.bindWindowAppearanceInternal(palette, false)
}

func (a *App) bindWindowAppearanceInternal(palette ui.Reader[theme.Palette], acceptDraft bool) {
	if a == nil {
		theme.Bind(palette)
		return
	}
	// 为减少动态效果建立独立布尔 Memo，彻底隔离主题 DarkMix 逐帧渐变信号（直接订阅 c.Preferences().ReduceMotion 唯一真源）。
	reducedMemo := ui.NewMemo(func() bool {
		return a.WatchReduceMotion()
	})
	var readDraft func() prefs.MotionDraftSnap
	var readMDDraft func() prefs.MarkdownStyleDraftSnap
	if acceptDraft {
		readDraft = a.Settings.WatchMotionDraft
		readMDDraft = a.Settings.WatchMarkdownStyleDraft
	}
	readAppearanceView := func() appearance.View {
		_ = a.Appearance.SkinRev()
		_ = a.PluginsSignals().WatchCatalog()
		return a.Appearance.View
	}
	pointerMemo := ui.NewMemo(func() bool {
		return a.Prefs.UsePointerCursorEnabled()
	})
	theme.Bind(
		palette,
		prefs.MotionThemeDecorator(a.Prefs.MotionSnapshot, readDraft, readAppearanceView, reducedMemo.Get),
		prefs.MarkdownStyleThemeDecorator(a.Prefs.MarkdownStyleSnapshot, readMDDraft, readAppearanceView),
		theme.AttachPointerCursor(pointerMemo),
	)
}

// ReconcileSkinMotionOwner 在外部插件完成皮肤热同步或卸载后对账，若当前绑定的插件动效已失效则平滑回退本地方案并持久化。
func (a *App) ReconcileSkinMotionOwner(owner string) {
	if a == nil {
		return
	}
	view := a.Appearance.View
	if a.Appearance.Service != nil {
		latest := a.Appearance.Service.View()
		view = latest
		a.Appearance.View = latest
		a.Appearance.BumpSkin()
	}
	motionChanged := a.Prefs.ReconcileMotionPluginOwner(owner, view)
	mdChanged := a.Prefs.ReconcileMarkdownPluginOwner(owner, view)
	if motionChanged || mdChanged {
		a.SavePreferences()
	}
}

func (s *SettingsModelsState) bumpOverlay() {
	bumpRevSignal(&s.overlayRev)
}

func (s *SettingsModelsState) setOverlayBool(dst *bool, sig **ui.Signal[bool], next bool) {
	if s != nil && setLazySignal(dst, sig, next) {
		s.bumpOverlay()
	}
}

// WatchPageRev 响应式订阅模型设置页主界面（供应商列表、编辑器、测速、拉取与选择态）的修订号。
func (s *SettingsModelsState) WatchPageRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.pageRev).Get()
}

// BumpPageRev 在主线程递增模型设置页主界面修订号。
func (s *SettingsModelsState) BumpPageRev() {
	if s != nil {
		bumpRevSignal(&s.pageRev)
	}
}

// WatchCatalogRev 响应式订阅内置模型目录同步状态行的修订号。
func (s *SettingsModelsState) WatchCatalogRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.catalogRev).Get()
}

// BumpCatalogRev 在主线程递增模型目录同步状态修订号。
func (s *SettingsModelsState) BumpCatalogRev() {
	if s != nil {
		bumpRevSignal(&s.catalogRev)
	}
}

// WatchSelectedID 响应式订阅当前选中的供应商 ID。
func (s *SettingsModelsState) WatchSelectedID() string {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.selectedSig, s.SelectedID)
}

// SetSelectedID 在主线程更新当前选中的供应商 ID 并同步原生信号。
func (s *SettingsModelsState) SetSelectedID(id string) {
	if s != nil {
		setLazySignal(&s.SelectedID, &s.selectedSig, id)
	}
}

// WatchOverlayRev 响应式订阅模型设置页全部子菜单与子弹窗的聚合变更修订号。
func (s *SettingsModelsState) WatchOverlayRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.overlayRev).Get()
}

// WatchTransferMenuOpen 响应式订阅顶栏导入导出菜单展开态。
func (s *SettingsModelsState) WatchTransferMenuOpen() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.transferMenuOpenSig, s.TransferMenuOpen)
}

// SetTransferMenuOpen 在主线程切换顶栏导入导出菜单展开态并同步子浮层信号。
func (s *SettingsModelsState) SetTransferMenuOpen(open bool) {
	s.setOverlayBool(&s.TransferMenuOpen, &s.transferMenuOpenSig, open)
}

func (s *SettingsModelsState) rowMenuKey() string {
	if s == nil || s.RowMenuProviderID == "" || s.RowMenuModelID == "" {
		return ""
	}
	return s.RowMenuProviderID + "/" + s.RowMenuModelID
}

// WatchRowMenuKey 响应式订阅模型行更多菜单当前打开的 "<providerID>/<modelID>" 键（空串表示关闭）。
func (s *SettingsModelsState) WatchRowMenuKey() string {
	if s == nil {
		return ""
	}
	return watchLazySignal(&s.rowMenuKeySig, s.rowMenuKey())
}

// SetRowMenu 在主线程打开或关闭单模型行更多菜单，仅通知行菜单与子浮层信号，绝不惊动页面列表与编辑器。
func (s *SettingsModelsState) SetRowMenu(providerID, modelID string) {
	if s == nil {
		return
	}
	prev := s.rowMenuKey()
	s.RowMenuProviderID, s.RowMenuModelID = providerID, modelID
	next := s.rowMenuKey()
	if s.rowMenuKeySig != nil && s.rowMenuKeySig.Peek() != next {
		s.rowMenuKeySig.Set(next)
	}
	if prev != next {
		s.bumpOverlay()
	}
}

// WatchAddModal 响应式订阅添加供应商弹窗状态指针。
func (s *SettingsModelsState) WatchAddModal() *ProviderAddModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.addModalSig, s.AddModal)
}

// SetAddModal 在主线程设置或关闭添加供应商弹窗并同步原生信号。
func (s *SettingsModelsState) SetAddModal(d *ProviderAddModalState) {
	if s != nil && setLazySignal(&s.AddModal, &s.addModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchModelModal 响应式订阅新建/编辑模型弹窗状态指针。
func (s *SettingsModelsState) WatchModelModal() *ModelEditorModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.modelModalSig, s.ModelModal)
}

// SetModelModal 在主线程设置或关闭新建/编辑模型弹窗并同步原生信号。
func (s *SettingsModelsState) SetModelModal(d *ModelEditorModalState) {
	if s != nil && setLazySignal(&s.ModelModal, &s.modelModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchFetchModal 响应式订阅拉取远端模型弹窗状态指针。
func (s *SettingsModelsState) WatchFetchModal() *FetchModelsModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.fetchModalSig, s.FetchModal)
}

// SetFetchModal 在主线程设置或关闭拉取远端模型弹窗并同步原生信号。
func (s *SettingsModelsState) SetFetchModal(d *FetchModelsModalState) {
	if s != nil && setLazySignal(&s.FetchModal, &s.fetchModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchImportModal 响应式订阅供应商导入预览弹窗状态指针。
func (s *SettingsModelsState) WatchImportModal() *ProviderImportModalState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.importModalSig, s.ImportModal)
}

// SetImportModal 在主线程设置或关闭供应商导入预览弹窗并同步原生信号。
func (s *SettingsModelsState) SetImportModal(d *ProviderImportModalState) {
	if s != nil && setLazySignal(&s.ImportModal, &s.importModalSig, d) {
		s.bumpOverlay()
	}
}

// WatchDeleteProviderConf 响应式订阅删除供应商确认弹窗状态指针。
func (s *SettingsModelsState) WatchDeleteProviderConf() *ProviderDeleteConfirmState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.deleteProviderConfSig, s.DeleteProviderConf)
}

// SetDeleteProviderConf 在主线程设置或关闭删除供应商确认弹窗并同步原生信号。
func (s *SettingsModelsState) SetDeleteProviderConf(conf *ProviderDeleteConfirmState) {
	if s != nil && setLazySignal(&s.DeleteProviderConf, &s.deleteProviderConfSig, conf) {
		s.bumpOverlay()
	}
}

// WatchDeleteModelsConf 响应式订阅删除模型确认弹窗状态指针。
func (s *SettingsModelsState) WatchDeleteModelsConf() *ModelDeleteConfirmState {
	if s == nil {
		return nil
	}
	return watchLazySignal(&s.deleteModelsConfSig, s.DeleteModelsConf)
}

// SetDeleteModelsConf 在主线程设置或关闭删除模型确认弹窗并同步原生信号。
func (s *SettingsModelsState) SetDeleteModelsConf(conf *ModelDeleteConfirmState) {
	if s != nil && setLazySignal(&s.DeleteModelsConf, &s.deleteModelsConfSig, conf) {
		s.bumpOverlay()
	}
}

// WatchExportConfirm 响应式订阅导出供应商确认弹窗打开态。
func (s *SettingsModelsState) WatchExportConfirm() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.exportConfirmSig, s.ExportConfirm)
}

// SetExportConfirm 在主线程切换导出供应商确认弹窗打开态并同步原生信号。
func (s *SettingsModelsState) SetExportConfirm(open bool) {
	s.setOverlayBool(&s.ExportConfirm, &s.exportConfirmSig, open)
}

// WatchTerminalClose 响应式订阅本窗口运行中终端关闭二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchTerminalClose() *TerminalCloseConfirmState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.terminalCloseSig, c.TerminalClose)
}

// SetTerminalClose 在主线程更新本窗口运行中终端关闭二次确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetTerminalClose(st *TerminalCloseConfirmState) {
	if c != nil {
		setLazySignal(&c.TerminalClose, &c.terminalCloseSig, st)
	}
}

// PeekTerminalRename 非追踪读取本窗口终端标签重命名弹窗状态指针（零信号订阅）。
func (c *ConfirmDialogsUIState) PeekTerminalRename() *TerminalRenameState {
	if c == nil {
		return nil
	}
	return c.terminalRename
}

// WatchTerminalRename 响应式订阅本窗口终端标签重命名弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchTerminalRename() *TerminalRenameState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.terminalRenameSig, c.terminalRename)
}

// SetTerminalRename 在主线程更新本窗口终端标签重命名弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetTerminalRename(st *TerminalRenameState) {
	if c != nil {
		setLazySignal(&c.terminalRename, &c.terminalRenameSig, st)
	}
}

// WatchFileDelete 响应式订阅本窗口文件永久删除确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchFileDelete() *FileDeleteConfirmState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.fileDeleteSig, c.FileDelete)
}

// SetFileDelete 在主线程更新本窗口文件永久删除确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetFileDelete(st *FileDeleteConfirmState) {
	if c != nil {
		setLazySignal(&c.FileDelete, &c.fileDeleteSig, st)
	}
}

// WatchFileConflict 响应式订阅本窗口文件同名冲突替换确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchFileConflict() *FileConflictConfirmState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.fileConflictSig, c.FileConflict)
}

// SetFileConflict 在主线程更新本窗口文件同名冲突替换确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetFileConflict(st *FileConflictConfirmState) {
	if c != nil {
		setLazySignal(&c.FileConflict, &c.fileConflictSig, st)
	}
}

// HasFilesConfirmOpen 非追踪报告本窗口是否存在文件永久删除或同名冲突替换确认弹窗（零信号订阅）。
func (c *ConfirmDialogsUIState) HasFilesConfirmOpen() bool {
	return c != nil && ((c.FileDelete != nil && len(c.FileDelete.Paths) > 0) || c.FileConflict != nil)
}

// WatchFilesConfirmOpen 无短路订阅文件永久删除与同名冲突替换原生信号并报告是否打开。
func (c *ConfirmDialogsUIState) WatchFilesConfirmOpen() bool {
	if c == nil {
		return false
	}
	dc := c.WatchFileDelete()
	fc := c.WatchFileConflict()
	return (dc != nil && len(dc.Paths) > 0) || fc != nil
}

// WatchModelSwitch 响应式订阅本窗口模型切换确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchModelSwitch() *ModelSwitchConfirmState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.modelSwitchSig, c.ModelSwitch)
}

// SetModelSwitch 在主线程更新本窗口模型切换确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetModelSwitch(st *ModelSwitchConfirmState) {
	if c != nil {
		setLazySignal(&c.ModelSwitch, &c.modelSwitchSig, st)
	}
}

// WatchWindowOverlayVersion 无短路订阅本窗口全部模态、确认弹窗与瞬态浮层信号，供划词浮条与副窗遮挡检查使用。
func (w *WindowScope) WatchWindowOverlayVersion() uint64 {
	if w == nil {
		return 0
	}
	h := uint64(14695981039346656037)
	h = kit.FnvMixBool(h, w.CmdK.WatchOpen())
	h = kit.FnvMixBool(h, w.Lightbox.WatchOpen())
	h = kit.FnvMixBool(h, w.WatchNotifyOpen())
	h = kit.FnvMixBool(h, w.WatchFileCandidates() != nil)
	h = kit.FnvMixBool(h, w.WatchAnyPanePopoverOpen())
	h = kit.FnvMixBool(h, w.Confirms.WatchBypass() != nil)
	h = kit.FnvMixBool(h, w.Confirms.WatchRevert() != nil)
	h = kit.FnvMixBool(h, w.Confirms.WatchRetry() != nil)
	h = kit.FnvMixBool(h, w.Confirms.WatchTerminalClose() != nil)
	h = kit.FnvMixBool(h, w.Confirms.WatchTerminalRename() != nil)
	h = kit.FnvMixBool(h, w.Confirms.WatchFilesConfirmOpen())
	h = kit.FnvMixBool(h, w.Confirms.WatchModelSwitch() != nil)
	h = kit.FnvMixUint64(h, w.EnvCard.Version())
	h = kit.FnvMixUint64(h, w.EnvRuntime.Version())
	if w.app != nil {
		h = kit.FnvMixUint64(h, w.app.AgentRuntime.Workflow.WatchRevertModalRev())
		h = kit.FnvMixUint64(h, w.app.AgentRuntime.Workflow.WatchUndoConfirmRev())
		h = kit.FnvMixUint64(h, w.app.SidebarSignals().WatchMenus())
	}
	return h
}
