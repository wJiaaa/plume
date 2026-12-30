// window_overlays.go 统一收口跨窗模态判断、浮层互斥关闭、确认框与灯箱弹层目标解析的单源响应式入口（主线程独占）。
package state

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
)

// IsOnboardingOpen 非追踪报告本窗口是否正在展示首次欢迎引导页（零信号订阅）。
func (w *WindowScope) IsOnboardingOpen() bool {
	return w != nil && w.onboardingOpen
}

// WatchOnboardingOpen 响应式订阅并报告本窗口是否正在展示首次欢迎引导页。
func (w *WindowScope) WatchOnboardingOpen() bool {
	if w == nil {
		return false
	}
	return kit.WatchLazySignal(&w.onboardingOpenSig, w.onboardingOpen)
}

// SetOnboardingOpen 在主线程更新引导页打开态并同步原生信号。
func (w *WindowScope) SetOnboardingOpen(open bool) {
	if w != nil {
		kit.SetLazySignal(&w.onboardingOpen, &w.onboardingOpenSig, open)
	}
}

// IsNotifyOpen 非追踪报告本窗口活动栏通知菜单是否处于打开态。
func (w *WindowScope) IsNotifyOpen() bool {
	return w != nil && w.notifyOpen
}

// WatchNotifyOpen 响应式订阅本窗口活动栏通知菜单打开态。
func (w *WindowScope) WatchNotifyOpen() bool {
	if w == nil {
		return false
	}
	return kit.WatchLazySignal(&w.notifyOpenSig, w.notifyOpen)
}

// SetNotifyOpen 在主线程更新本窗口活动栏通知菜单打开态并同步原生信号。
func (w *WindowScope) SetNotifyOpen(open bool) {
	if w != nil {
		kit.SetLazySignal(&w.notifyOpen, &w.notifyOpenSig, open)
	}
}

// WatchMaximized 响应式订阅本窗口最大化态（供自绘窗口控制按钮使用）。
func (w *WindowScope) WatchMaximized() bool {
	if w == nil {
		return false
	}
	return kit.WatchLazySignal(&w.maximizedSig, w.Maximized)
}

// SetMaximized 在主线程更新本窗口最大化态并同步原生信号。
func (w *WindowScope) SetMaximized(maximized bool) {
	if w != nil {
		kit.SetLazySignal(&w.Maximized, &w.maximizedSig, maximized)
	}
}

// PeekFileCandidates 非追踪读取本窗口同名模糊文件签候选路径菜单状态指针。
func (w *WindowScope) PeekFileCandidates() *pane.FileCandidatesMenuState {
	if w == nil {
		return nil
	}
	return w.fileCandidates
}

// WatchFileCandidates 响应式订阅本窗口同名模糊文件签的候选路径菜单状态指针。
func (w *WindowScope) WatchFileCandidates() *pane.FileCandidatesMenuState {
	if w == nil {
		return nil
	}
	return kit.WatchLazySignal(&w.fileCandidatesSig, w.fileCandidates)
}

// SetFileCandidates 在主线程更新本窗口同名模糊文件签的候选路径菜单状态并同步原生信号。
func (w *WindowScope) SetFileCandidates(st *pane.FileCandidatesMenuState) {
	if w != nil {
		kit.SetLazySignal(&w.fileCandidates, &w.fileCandidatesSig, st)
	}
}

// WatchAnyPanePopoverOpen 响应式订阅本窗口内是否存在任一窗格打开瞬态弹层的聚合状态。
func (w *WindowScope) WatchAnyPanePopoverOpen() bool {
	if w == nil {
		return false
	}
	if w.anyPanePopoverSig == nil {
		w.anyPanePopoverSig = ui.NewSignal(w.HasAnyPanePopoverOpen())
	}
	return w.anyPanePopoverSig.Get()
}

// RefreshPanePopoverState 差量同步本窗口的窗格弹层聚合信号与活跃浮层窗格修订号。
func (w *WindowScope) RefreshPanePopoverState() {
	if w == nil {
		return
	}
	open := w.HasAnyPanePopoverOpen()
	if w.anyPanePopoverSig != nil && w.anyPanePopoverSig.Peek() != open {
		w.anyPanePopoverSig.Set(open)
	}
	kit.BumpExistingRev(w.activePanesRev)
}

// WatchActiveOverlayPaneIDs 响应式订阅本窗口应挂载窗格级浮层的持久窗格 ID 列表。
func (w *WindowScope) WatchActiveOverlayPaneIDs() []string {
	if w == nil {
		return nil
	}
	_ = kit.EnsureRevSignal(&w.activePanesRev).Get()
	if w.app != nil {
		_ = w.app.WatchStageNav()
	}
	return w.ActiveOverlayPaneIDs()
}

// WatchHasPanePopoverOrAnchor 响应式订阅本窗口是否存在任一窗格弹层或锚定浮层来源窗格。
func (w *WindowScope) WatchHasPanePopoverOrAnchor() bool {
	if w == nil {
		return false
	}
	if w.WatchAnyPanePopoverOpen() {
		return true
	}
	_ = kit.EnsureRevSignal(&w.activePanesRev).Get()
	return w.AnchorPaneID != ""
}

// WatchSessionDialog 响应式订阅本窗口是否存在归属自身的会话重命名或删除确认弹窗。
func (w *WindowScope) WatchSessionDialog() bool {
	if w == nil || w.app == nil {
		return false
	}
	_ = w.app.SidebarSignals().WatchMenus()
	return w.HasSessionDialog()
}

// OpenImageLightbox 在本窗口内打开全屏图片灯箱并关闭本窗口内的临时弹层，不影响其他窗口。
func (w *WindowScope) OpenImageLightbox(paneID string, images []stateoverlay.LightboxImage, index int) {
	if w == nil || len(images) == 0 {
		return
	}
	if index < 0 || index >= len(images) {
		index = 0
	}
	w.CloseTransientPopovers()
	cp := make([]stateoverlay.LightboxImage, len(images))
	copy(cp, images)
	w.Lightbox.SetActive(&stateoverlay.ImageLightboxState{
		PaneID: paneID,
		Images: cp,
		Index:  index,
		Scale:  1,
	})
}

// CloseImageLightbox 仅关闭本窗口的图片灯箱，不影响其他窗口已打开的灯箱。
func (w *WindowScope) CloseImageLightbox() {
	if w == nil {
		return
	}
	w.Lightbox.SetActive(nil)
}

// OpenVideoLightbox 在本窗口内打开全屏视频灯箱并关闭本窗口内的临时弹层，不影响其他窗口。
func (w *WindowScope) OpenVideoLightbox(paneID string, v stateoverlay.VideoLightboxState) {
	if w == nil || strings.TrimSpace(v.Path) == "" {
		return
	}
	w.CloseTransientPopovers()
	cp := v
	cp.PaneID = paneID
	w.Lightbox.SetVideo(&cp)
}

// CloseVideoLightbox 仅关闭本窗口的视频灯箱。
func (w *WindowScope) CloseVideoLightbox() {
	if w == nil {
		return
	}
	w.Lightbox.SetVideo(nil)
}

// OpenImageLightbox 在主窗口中打开全屏图片灯箱并关闭主窗口临时弹层。
func (a *App) OpenImageLightbox(images []stateoverlay.LightboxImage, index int) {
	a.OpenImageLightboxFor("", images, index)
}

// CloseImageLightbox 关闭主窗口当前图片灯箱。
func (a *App) CloseImageLightbox() {
	if a != nil {
		a.MainWindow().CloseImageLightbox()
	}
}

// OpenImageLightboxFor 在指定窗格所属窗口的 WindowScope 中打开全屏图片灯箱并关闭该窗口内的临时弹层。
func (a *App) OpenImageLightboxFor(paneID string, images []stateoverlay.LightboxImage, index int) {
	if a == nil {
		return
	}
	a.WindowForPaneID(paneID).OpenImageLightbox(paneID, images, index)
}

// OpenVideoLightboxFor 在指定窗格所属窗口的 WindowScope 中打开全屏视频灯箱并关闭临时弹层。
func (a *App) OpenVideoLightboxFor(paneID string, v stateoverlay.VideoLightboxState) {
	if a == nil {
		return
	}
	a.WindowForPaneID(paneID).OpenVideoLightbox(paneID, v)
}

// CloseVideoLightboxFor 关闭指定窗格所属窗口的视频灯箱。
func (a *App) CloseVideoLightboxFor(paneID string) {
	if a == nil {
		return
	}
	a.WindowForPaneID(paneID).CloseVideoLightbox()
}

// OpenSessionBypassConfirm 在当前窗口打开绑定至具体窗格与会话的单对话「开启完全访问？」确认框，返回带单调代际的不可变快照。
func (w *WindowScope) OpenSessionBypassConfirm(paneID, sessionID string) *stateoverlay.BypassConfirmState {
	if w == nil {
		return nil
	}
	st := &stateoverlay.BypassConfirmState{
		IsGlobal:        false,
		WindowID:        w.WindowID,
		PaneID:          paneID,
		TargetSessionID: sessionID,
		Generation:      w.Confirms.NextBypassConfirmGen(),
	}
	w.Confirms.SetBypass(st)
	return st
}

// OpenGlobalBypassConfirm 在当前窗口打开全局默认「开启完全访问？」确认框，返回带单调代际的不可变快照。
func (w *WindowScope) OpenGlobalBypassConfirm() *stateoverlay.BypassConfirmState {
	if w == nil {
		return nil
	}
	st := &stateoverlay.BypassConfirmState{
		IsGlobal:   true,
		WindowID:   w.WindowID,
		Generation: w.Confirms.NextBypassConfirmGen(),
	}
	w.Confirms.SetBypass(st)
	return st
}

// CloseBypassConfirm 关闭当前窗口的「开启完全访问？」确认框并同步细粒度信号。
func (w *WindowScope) CloseBypassConfirm() {
	if w == nil || w.Confirms.PeekBypass() == nil {
		return
	}
	w.Confirms.SetBypass(nil)
}

// TakeBypassConfirm 按预期代际（0 表示不限）一次性认领并关闭当前窗口的完全访问确认态，防止过期或重复确认串台。
func (w *WindowScope) TakeBypassConfirm(expectedGen uint64) (*stateoverlay.BypassConfirmState, bool) {
	if w == nil {
		return nil, false
	}
	cur := w.Confirms.PeekBypass()
	if cur == nil {
		return nil, false
	}
	if expectedGen != 0 && cur.Generation != expectedGen {
		return nil, false
	}
	w.Confirms.SetBypass(nil)
	return cur, true
}

// RequestRetryConfirmation 一次提交目标窗格与会话到对应 WindowScope，后续导航不改变确认请求的目标。
func (a *App) RequestRetryConfirmation(paneID, sessionID string) {
	if a == nil {
		return
	}
	if sessionID == "" {
		sessionID = a.ActiveSessionID()
	}
	win := a.WindowForPaneID(paneID)
	win.Confirms.SetRetry(&stateoverlay.RetryConfirmState{PaneID: paneID, SessionID: sessionID})
}

// CloseRetryConfirmation 关闭指定窗口的重试确认请求（win 为 nil 时回退主窗）并同步该窗口细粒度信号。
func (a *App) CloseRetryConfirmation(win *WindowScope) {
	if a == nil {
		return
	}
	if win == nil {
		win = a.MainWindow()
	}
	win.Confirms.SetRetry(nil)
}

// RetryConfirmationInWindow 统一主窗和独立会话窗对重试请求的归属判断。
func (a *App) RetryConfirmationInWindow(request *stateoverlay.RetryConfirmState, paneID string) bool {
	if request == nil {
		return false
	}
	if paneID != "" {
		return request.PaneID == paneID
	}
	return !a.IsPopoutPaneID(request.PaneID)
}

// CloseAllModelMenus 关闭本窗口全部窗格的模型选择菜单并同步窗口聚合遮挡信号。
func (w *WindowScope) CloseAllModelMenus() {
	if w == nil {
		return
	}
	for _, ps := range w.panes {
		if ps != nil && ps.ModelMenu.IsOpen() {
			ps.ModelMenu.SetOpen(false)
		}
	}
	w.RefreshPanePopoverState()
}

// HasAnyPaneModelMenuOpen 报告本窗口内是否存在任一窗格打开了模型选择菜单。
func (w *WindowScope) HasAnyPaneModelMenuOpen() bool {
	if w == nil {
		return false
	}
	for _, ps := range w.panes {
		if ps != nil && ps.ModelMenu.IsOpen() {
			return true
		}
	}
	return false
}

// HasAnyPanePopoverOpen 报告本窗口内是否存在任一窗格打开了模型/思考/权限/上下文/补全/引用弹层。
func (w *WindowScope) HasAnyPanePopoverOpen() bool {
	if w == nil {
		return false
	}
	for _, ps := range w.panes {
		if ps != nil && ps.HasTransientPopoverOpen() {
			return true
		}
	}
	return false
}

func dismissComposerPopovers(c *pane.ComposerUIState) {
	if c == nil {
		return
	}
	if c.QuotePreviewID != "" {
		c.QuotePreviewID = ""
		c.ComposerSignals().BumpDraft()
	}
	if c.Ac.Open {
		c.Ac.Open = false
		c.ComposerSignals().BumpAutocomplete()
	}
}

func (w *WindowScope) closeMainTransientPopovers(a *App) (hadSidebarMenu, hadShortcuts bool) {
	ownsMain := func(winID string) bool { return winID == "" || winID == MainWindowID }
	menuOwned := a.SessionList.Menu != nil && ownsMain(a.SessionList.Menu.WindowID)
	pickerOwned := a.Workspace.ProjectPickerOpen && ownsMain(a.Workspace.ProjectPickerWindowID)
	branchOwned := a.Workspace.BranchMenuOpen && ownsMain(a.Workspace.BranchMenuWindowID)
	hadSidebarMenu = a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen || a.SessionList.Groups.Menu != nil
	hadShortcuts = a.SessionList.Shortcuts.HasOverlay()
	a.DismissSidebarHoverCard()
	if menuOwned {
		a.CloseSessionMenu()
	}
	a.Workspace.ProjectMenu, a.SessionList.ProjectSortMenuOpen = nil, false
	a.SessionList.Groups.Menu = nil
	if pickerOwned {
		a.Workspace.ProjectPickerOpen, a.Workspace.ProjectPickerWindowID = false, ""
		a.Workspace.BumpProjectPicker()
	}
	if branchOwned {
		a.Workspace.BranchMenuOpen, a.Workspace.BranchMenuWindowID = false, ""
		a.Workspace.BumpBranchMenu()
	}
	a.SessionList.Shortcuts.CloseTransient()
	if a.HostRuntime.Upd.HeaderPopoverOpen {
		a.HostRuntime.Upd.HeaderPopoverOpen, a.HostRuntime.Upd.HeaderPopoverClosedAt = false, time.Now()
		a.BumpUpd()
	}
	if a.Host.ClosePanelAddMenu != nil {
		a.Host.ClosePanelAddMenu()
	}
	if a.Host.ClosePluginFooterPopover != nil {
		a.Host.ClosePluginFooterPopover()
	}
	dismissComposerPopovers(&a.Composer.ComposerUIState)
	a.AgentRuntime.Workflow.ClosePopovers()
	for _, cp := range a.VisiblePanes() {
		if cp == nil {
			continue
		}
		dismissComposerPopovers(cp.Composer)
		if v := a.ViewForPane(cp); v != nil {
			v.SelQuote.Dismiss()
		}
	}
	if v := a.CurrentView(); v != nil {
		v.SelQuote.Dismiss()
	}
	return hadSidebarMenu, hadShortcuts
}

func (w *WindowScope) closePopoutTransientPopovers(a *App) {
	if a.SessionList.Menu != nil && (a.SessionList.Menu.WindowID == w.WindowID ||
		(a.SessionList.Menu.WindowID == "" && a.SessionList.Menu.BelowAnchor && w.ownsPaneID(w.AnchorPaneID))) {
		a.CloseSessionMenu()
	}
	if a.Workspace.ProjectPickerOpen && (a.Workspace.ProjectPickerWindowID == w.WindowID ||
		(a.Workspace.ProjectPickerWindowID == "" && w.ownsPaneID(w.AnchorPaneID))) {
		a.Workspace.ProjectPickerOpen = false
		a.Workspace.ProjectPickerWindowID = ""
		a.Workspace.BumpProjectPicker()
	}
	if a.Workspace.BranchMenuOpen && (a.Workspace.BranchMenuWindowID == w.WindowID ||
		(a.Workspace.BranchMenuWindowID == "" && w.ownsPaneID(w.AnchorPaneID))) {
		a.Workspace.BranchMenuOpen = false
		a.Workspace.BranchMenuWindowID = ""
		a.Workspace.BumpBranchMenu()
	}
	if sw := a.PopoutWindowForPane(w.WindowID); sw != nil {
		sw.Viewport.SelQuote.Dismiss()
		if sw.Pane != nil {
			dismissComposerPopovers(sw.Pane.Composer)
		}
	}
}

// CloseTransientPopovers 仅关闭本窗口及其下属窗格的全部临时浮层、菜单与划选浮条，绝不跨窗误关其他窗口状态。
func (w *WindowScope) CloseTransientPopovers() {
	if w == nil {
		return
	}
	a := w.app
	hadNotify := w.notifyOpen
	hadSidebarMenu := false
	hadShortcuts := false
	if !w.Popout && a != nil {
		hadSidebarMenu, hadShortcuts = w.closeMainTransientPopovers(a)
	} else if a != nil {
		w.closePopoutTransientPopovers(a)
	}

	w.dismissSelectionQuoteObservers()
	w.SetNotifyOpen(false)
	w.SetFileCandidates(nil)
	w.EnvCard.CloseTransient()
	w.EnvRuntime.CloseMenus()
	for _, ps := range w.panes {
		if ps != nil {
			ps.CloseTransientPopovers()
		}
	}
	w.ClearAnchorPane()
	w.RefreshPanePopoverState()
	if a != nil {
		if hadSidebarMenu || hadNotify {
			a.SidebarSignals().BumpMenus()
		}
		if hadShortcuts {
			a.SidebarSignals().BumpShortcuts()
		}
	}
}

func (w *WindowScope) ownsPaneID(id string) bool {
	if w == nil || id == "" {
		return false
	}
	if w.WindowID == id {
		return true
	}
	_, ok := w.panes[id]
	return ok
}

// WatchSharedWorkflowConfirmInWindow 响应式订阅并判断共享工作流撤回/撤销确认弹窗是否归属指定窗口。
func (a *App) WatchSharedWorkflowConfirmInWindow(win *WindowScope) bool {
	if a == nil || win == nil {
		return false
	}
	wf := &a.AgentRuntime.Workflow
	if _ = wf.WatchRevertModalRev(); wf.RevertModal != nil && win.OwnsSharedConfirm(wf.RevertModal.WindowID) {
		return true
	}
	if _ = wf.WatchUndoConfirmRev(); wf.UndoConfirm != nil && win.OwnsSharedConfirm(wf.UndoConfirm.WindowID) {
		return true
	}
	return false
}

// WatchProjectDialog 响应式订阅并判断是否存在打开中的项目创建/编辑/删除对话框。
func (a *App) WatchProjectDialog() bool {
	if a == nil {
		return false
	}
	_ = a.SidebarSignals().WatchProjects()
	return a.HasProjectDialog()
}

// WatchGroupDialog 响应式订阅并判断是否存在打开中的逻辑分组新建/重命名/删除确认框。
func (a *App) WatchGroupDialog() bool {
	if a == nil {
		return false
	}
	_ = a.SidebarSignals().WatchGroups()
	return a.HasGroupDialog()
}

// WatchUpdateModalOpen 响应式订阅并判断主窗口自动更新详情或重启确认模态是否打开。
func (a *App) WatchUpdateModalOpen() bool {
	if a == nil {
		return false
	}
	_ = a.UpdRev()
	return a.HostRuntime.Upd.DialogOpen || a.HostRuntime.Upd.RelaunchConfirmOpen
}

// WatchEnvCardDefaultConfirm 响应式订阅并判断本窗口环境卡片的默认分支推送二次确认弹窗是否打开。
func (w *WindowScope) WatchEnvCardDefaultConfirm() bool {
	if w == nil {
		return false
	}
	_ = w.EnvCard.Version()
	return w.EnvCard.GitWork.ConfirmDefault != nil
}

// WatchPopoutModalOpen 响应式订阅并判断指定独立副窗当前是否存在模态确认框、Cmd+K、候选菜单或图片灯箱。
// 判断清单与订阅清单合一：MyGo 每次重跑重新收集依赖，|| 短路不会漏订阅。
func (a *App) WatchPopoutModalOpen(paneID string) bool {
	if a == nil || paneID == "" {
		return false
	}
	win := a.Window(paneID)
	if win == nil {
		return false
	}
	return win.Lightbox.WatchOpen() ||
		win.CmdK.WatchOpen() ||
		win.WatchFileCandidates() != nil ||
		a.RetryConfirmationInWindow(win.Confirms.WatchRetry(), paneID) ||
		win.Confirms.WatchBypass() != nil ||
		win.Confirms.WatchRevert() != nil ||
		win.Confirms.WatchModelSwitch() != nil ||
		win.Confirms.WatchTerminalClose() != nil ||
		win.Confirms.WatchTerminalRename() != nil ||
		win.Confirms.WatchFilesConfirmOpen() ||
		win.WatchSessionDialog() ||
		win.WatchEnvCardDefaultConfirm() ||
		a.WatchSharedWorkflowConfirmInWindow(win)
}

// HasPopoutModalOpen 非追踪判断指定独立副窗当前是否存在模态遮罩（复用 WatchPopoutModalOpen 单一事实源）。
func (a *App) HasPopoutModalOpen(paneID string) bool {
	return ui.Untrack(func() bool { return a.WatchPopoutModalOpen(paneID) })
}
