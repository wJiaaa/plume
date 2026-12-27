// overlays_state.go 统一收口窗口/窗格级浮层、灯箱、设置子弹层与独立副窗模态单源响应式读写入口（主线程独占，零 FNV 聚合器）。
package state

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

// PeekActive 非追踪读取本窗口全屏图片灯箱状态指针（未打开返回 nil）。
func (l *LightboxUIState) PeekActive() *ImageLightboxState {
	if l == nil {
		return nil
	}
	return l.active
}

// IsOpen 非追踪报告本窗口全屏图片或视频灯箱是否处于打开态（零信号订阅）。
func (l *LightboxUIState) IsOpen() bool {
	return l != nil && (l.active != nil || l.video != nil)
}

// WatchActive 响应式订阅并返回本窗口当前图片灯箱状态（未打开时返回 nil）。
func (l *LightboxUIState) WatchActive() *ImageLightboxState {
	if l == nil {
		return nil
	}
	return watchLazySignal(&l.activeSig, l.active)
}

// PeekVideo 非追踪读取本窗口全屏视频灯箱状态指针（未打开返回 nil）。
func (l *LightboxUIState) PeekVideo() *VideoLightboxState {
	if l == nil {
		return nil
	}
	return l.video
}

// WatchVideo 响应式订阅并返回本窗口当前视频灯箱状态（未打开时返回 nil）。
func (l *LightboxUIState) WatchVideo() *VideoLightboxState {
	if l == nil {
		return nil
	}
	return watchLazySignal(&l.videoSig, l.video)
}

// WatchOpen 响应式订阅并报告本窗口图片或视频灯箱是否处于打开态。
func (l *LightboxUIState) WatchOpen() bool {
	return l.WatchActive() != nil || l.WatchVideo() != nil
}

// SetActive 在主线程更新本窗口图片灯箱状态并同步原生信号，打开图片灯箱时自动关闭互斥的视频灯箱。
func (l *LightboxUIState) SetActive(lb *ImageLightboxState) {
	if l == nil {
		return
	}
	if lb != nil && l.video != nil {
		setLazySignal(&l.video, &l.videoSig, nil)
	}
	setLazySignal(&l.active, &l.activeSig, lb)
}

// SetVideo 在主线程更新本窗口视频灯箱状态并同步原生信号，打开视频灯箱时自动关闭互斥的图片灯箱。
func (l *LightboxUIState) SetVideo(vlb *VideoLightboxState) {
	if l == nil {
		return
	}
	if vlb != nil && l.active != nil {
		setLazySignal(&l.active, &l.activeSig, nil)
	}
	setLazySignal(&l.video, &l.videoSig, vlb)
}

// Reset 原地清空本窗口图片与视频灯箱状态，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (l *LightboxUIState) Reset() {
	l.SetActive(nil)
	l.SetVideo(nil)
}

// IsOnboardingOpen 非追踪报告本窗口是否正在展示首次欢迎引导页（零信号订阅）。
func (w *WindowScope) IsOnboardingOpen() bool {
	return w != nil && w.onboardingOpen
}

// WatchOnboardingOpen 响应式订阅并报告本窗口是否正在展示首次欢迎引导页。
func (w *WindowScope) WatchOnboardingOpen() bool {
	if w == nil {
		return false
	}
	return watchLazySignal(&w.onboardingOpenSig, w.onboardingOpen)
}

// SetOnboardingOpen 在主线程更新引导页打开态并同步原生信号。
func (w *WindowScope) SetOnboardingOpen(open bool) {
	if w != nil {
		setLazySignal(&w.onboardingOpen, &w.onboardingOpenSig, open)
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
	return watchLazySignal(&w.notifyOpenSig, w.notifyOpen)
}

// SetNotifyOpen 在主线程更新本窗口活动栏通知菜单打开态并同步原生信号。
func (w *WindowScope) SetNotifyOpen(open bool) {
	if w != nil {
		setLazySignal(&w.notifyOpen, &w.notifyOpenSig, open)
	}
}

// WatchMaximized 响应式订阅本窗口最大化态（供自绘窗口控制按钮使用）。
func (w *WindowScope) WatchMaximized() bool {
	if w == nil {
		return false
	}
	return watchLazySignal(&w.maximizedSig, w.Maximized)
}

// SetMaximized 在主线程更新本窗口最大化态并同步原生信号。
func (w *WindowScope) SetMaximized(maximized bool) {
	if w != nil {
		setLazySignal(&w.Maximized, &w.maximizedSig, maximized)
	}
}

// PeekFileCandidates 非追踪读取本窗口同名模糊文件签候选路径菜单状态指针。
func (w *WindowScope) PeekFileCandidates() *FileCandidatesMenuState {
	if w == nil {
		return nil
	}
	return w.fileCandidates
}

// WatchFileCandidates 响应式订阅本窗口同名模糊文件签的候选路径菜单状态指针。
func (w *WindowScope) WatchFileCandidates() *FileCandidatesMenuState {
	if w == nil {
		return nil
	}
	return watchLazySignal(&w.fileCandidatesSig, w.fileCandidates)
}

// SetFileCandidates 在主线程更新本窗口同名模糊文件签的候选路径菜单状态并同步原生信号。
func (w *WindowScope) SetFileCandidates(st *FileCandidatesMenuState) {
	if w != nil {
		setLazySignal(&w.fileCandidates, &w.fileCandidatesSig, st)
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
	bumpExistingRev(w.activePanesRev)
}

// WatchActiveOverlayPaneIDs 响应式订阅本窗口应挂载窗格级浮层的持久窗格 ID 列表。
func (w *WindowScope) WatchActiveOverlayPaneIDs() []string {
	if w == nil {
		return nil
	}
	_ = ensureRevSignal(&w.activePanesRev).Get()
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
	_ = ensureRevSignal(&w.activePanesRev).Get()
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

// WatchContextOpen 响应式订阅本窗格上下文用量弹层开关状态。
func (ps *PaneScope) WatchContextOpen() bool {
	if ps == nil {
		return false
	}
	return watchLazySignal(&ps.contextOpenSig, ps.ContextOpen)
}

// SetContextOpen 在主线程更新本窗格上下文用量弹层开关并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SetContextOpen(open bool) {
	if ps == nil {
		return
	}
	setLazySignal(&ps.ContextOpen, &ps.contextOpenSig, open)
	if ps.win != nil {
		ps.win.RefreshPanePopoverState()
	}
}

// WatchPermOpen 响应式订阅本窗格权限菜单开关状态。
func (ps *PaneScope) WatchPermOpen() bool {
	if ps == nil {
		return false
	}
	return watchLazySignal(&ps.permOpenSig, ps.PermOpen)
}

// SetPermOpen 在主线程更新本窗格权限菜单开关并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SetPermOpen(open bool) {
	if ps == nil {
		return
	}
	setLazySignal(&ps.PermOpen, &ps.permOpenSig, open)
	if ps.win != nil {
		ps.win.RefreshPanePopoverState()
	}
}

func (ps *PaneScope) hasTransientComposerPopover() bool {
	return ps != nil && ps.Pane != nil && ps.Pane.Composer != nil &&
		(ps.Pane.Composer.Ac.Open || ps.Pane.Composer.QuotePreviewID != "")
}

// WatchTransientComposerPopoverOpen 响应式订阅本窗格自动补全与引文预览瞬态浮层的开关态。
func (ps *PaneScope) WatchTransientComposerPopoverOpen() bool {
	if ps == nil {
		return false
	}
	return watchLazySignal(&ps.transientPopoverSig, ps.hasTransientComposerPopover())
}

// SyncTransientComposerPopovers 同步本窗格自动补全/引文预览开关信号并联动所属窗口聚合遮挡信号。
func (ps *PaneScope) SyncTransientComposerPopovers() {
	if ps == nil {
		return
	}
	open := ps.hasTransientComposerPopover()
	if ps.transientPopoverSig != nil && ps.transientPopoverSig.Peek() != open {
		ps.transientPopoverSig.Set(open)
	}
	if ps.win != nil {
		ps.win.RefreshPanePopoverState()
	}
}

// IsArchivedClearConfirm 非追踪报告「清空全部已归档」确认弹窗是否处于打开态。
func (s *SettingsUIState) IsArchivedClearConfirm() bool {
	return s != nil && s.archivedClearConfirm
}

// WatchArchivedClearConfirm 响应式订阅「清空全部已归档」确认弹窗打开态。
func (s *SettingsUIState) WatchArchivedClearConfirm() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.archivedClearConfirmSig, s.archivedClearConfirm)
}

// SetArchivedClearConfirm 在主线程切换「清空全部已归档」确认弹窗打开态并同步原生信号。
func (s *SettingsUIState) SetArchivedClearConfirm(open bool) {
	if s != nil {
		setLazySignal(&s.archivedClearConfirm, &s.archivedClearConfirmSig, open)
	}
}

// IsStorageDatePickerOpen 非追踪报告存储页日期区间日历弹层是否处于打开态。
func (s *SettingsUIState) IsStorageDatePickerOpen() bool {
	return s != nil && s.storageDatePickerOpen
}

// WatchStorageDatePickerOpen 响应式订阅存储页日期区间日历弹层打开态。
func (s *SettingsUIState) WatchStorageDatePickerOpen() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.storageDatePickerOpenSig, s.storageDatePickerOpen)
}

// SetStorageDatePickerOpen 在主线程更新存储页日历弹层打开态并同步原生信号。
func (s *SettingsUIState) SetStorageDatePickerOpen(open bool) {
	if s != nil {
		setLazySignal(&s.storageDatePickerOpen, &s.storageDatePickerOpenSig, open)
	}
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

// WelcomeFoxPaneState 保存窗格里首页像素狐狸的持久实例、真实座位快照与问候语避让引用，切走会话再切回保持原态。
type WelcomeFoxPaneState struct {
	WelcomeFox          any
	WelcomeFoxSeatX     float64
	WelcomeFoxSeatY     float64
	WelcomeFoxCellSize  float64
	WelcomeFoxSeatValid bool
	WelcomeLogoEl       ui.Element
	WelcomeGreetingEl   ui.Element
	WelcomeSublineEl    ui.Element
}

// WelcomeFoxWindowState 保存首页像素狐狸需要的窗口级状态：首次启动开场的交接与全窗口指针位置广播。
type WelcomeFoxWindowState struct {
	Intro FoxIntroUIState
	pointerMoveHub
}

type pointerMoveObserver struct {
	fn func(x, y float32)
}

// pointerMoveHub 把窗口里的指针移动转发给已登记的组件，例如首页狐狸的眼神跟随。
type pointerMoveHub struct {
	observers []*pointerMoveObserver
	x, y      float32
	seen      bool
}

// RegisterPointerMoveObserver 登记一个指针移动回调，返回可重复调用的注销函数。
func (h *pointerMoveHub) RegisterPointerMoveObserver(fn func(x, y float32)) func() {
	if fn == nil {
		return func() {}
	}
	obs := &pointerMoveObserver{fn: fn}
	h.observers = append(h.observers, obs)
	return func() {
		// 回调里可能正好注销自己，换一份新切片，不动正在遍历的那份。
		h.observers = slices.DeleteFunc(slices.Clone(h.observers), func(cur *pointerMoveObserver) bool { return cur == obs })
	}
}

// NotifyPointerMove 把窗口坐标里的指针位置转发给所有回调，位置几乎没变时跳过。
func (h *pointerMoveHub) NotifyPointerMove(x, y float32) {
	if h.seen && max(h.x-x, x-h.x) < 0.25 && max(h.y-y, y-h.y) < 0.25 {
		return
	}
	h.x, h.y, h.seen = x, y, true
	for _, obs := range h.observers {
		obs.fn(x, y)
	}
}

// FoxIntroUIState 保存首次启动开场与首页交接的窗口级状态及其响应式信号。
type FoxIntroUIState struct {
	foxSuppressed    bool
	foxSuppressedSig *ui.Signal[bool]
	outerOpaque      bool
	outerOpaqueSig   *ui.Signal[bool]
	logoPainted      bool
	logoPaintedSig   *ui.Signal[bool]
	landingRev       *ui.Signal[uint64]
	fadeDoneRev      *ui.Signal[uint64]

	// OnHomeFoxPainted 在首页狐狸画出第一帧后回调，供开场透明层开始淡出。
	OnHomeFoxPainted func()
}

// FoxSuppressed 非追踪读取开场期间是否藏起首页狐狸。
func (s *FoxIntroUIState) FoxSuppressed() bool { return s != nil && s.foxSuppressed }

// WatchFoxSuppressed 响应式订阅开场期间是否藏起首页狐狸。
func (s *FoxIntroUIState) WatchFoxSuppressed() bool {
	return s != nil && watchLazySignal(&s.foxSuppressedSig, s.foxSuppressed)
}

// SetFoxSuppressed 在主线程更新开场期间是否藏起首页狐狸。
func (s *FoxIntroUIState) SetFoxSuppressed(on bool) {
	if s != nil {
		setLazySignal(&s.foxSuppressed, &s.foxSuppressedSig, on)
	}
}

// OuterOpaque 非追踪读取开场期间窗口外圈是否锁成不透明底色。
func (s *FoxIntroUIState) OuterOpaque() bool { return s != nil && s.outerOpaque }

// WatchOuterOpaque 响应式订阅开场期间窗口外圈是否锁成不透明底色。
func (s *FoxIntroUIState) WatchOuterOpaque() bool {
	return s != nil && watchLazySignal(&s.outerOpaqueSig, s.outerOpaque)
}

// SetOuterOpaque 在主线程更新开场期间窗口外圈是否锁成不透明底色。
func (s *FoxIntroUIState) SetOuterOpaque(on bool) {
	if s != nil {
		setLazySignal(&s.outerOpaque, &s.outerOpaqueSig, on)
	}
}

// WatchLogoPainted 响应式订阅羽毛标志是否已被狐狸染回颜色；染色后本次运行首页沿用彩色羽毛。
func (s *FoxIntroUIState) WatchLogoPainted() bool {
	return s != nil && watchLazySignal(&s.logoPaintedSig, s.logoPainted)
}

// SetLogoPainted 在主线程更新羽毛标志是否已被染回颜色。
func (s *FoxIntroUIState) SetLogoPainted(on bool) {
	if s != nil {
		setLazySignal(&s.logoPainted, &s.logoPaintedSig, on)
	}
}

// WatchLanding 响应式订阅开场狐狸落到输入框上的次数。
func (s *FoxIntroUIState) WatchLanding() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.landingRev).Get()
}

// BumpLanding 在开场狐狸落座时通知首页狐狸接手。
func (s *FoxIntroUIState) BumpLanding() {
	if s != nil {
		bumpRevSignal(&s.landingRev)
	}
}

// WatchFadeDone 响应式订阅开场透明层淡出完成的次数。
func (s *FoxIntroUIState) WatchFadeDone() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.fadeDoneRev).Get()
}

// BumpFadeDone 在开场透明层完全淡出后通知首页狐狸恢复活动。
func (s *FoxIntroUIState) BumpFadeDone() {
	if s != nil {
		bumpRevSignal(&s.fadeDoneRev)
	}
}
