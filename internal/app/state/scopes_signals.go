// scopes_signals.go 承载 WindowScope 与 PaneScope 的窗口/窗格级瞬态关闭、细粒度响应式信号与域桥接逻辑。
package state

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
)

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
	w.SyncAnyPanePopoverSignal()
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

// CloseTransientPopovers 仅关闭本窗口及其下属窗格的全部临时浮层、菜单与划选浮条，绝不跨窗误关其他窗口状态。
func (w *WindowScope) CloseTransientPopovers() {
	if w == nil {
		return
	}
	a := w.app
	hadNotify := w.NotifyOpen
	hadSidebarMenu := false
	hadShortcuts := false
	hadOther := hadNotify || w.FileCandidates != nil || w.EnvCard.HasOpenOverlay() || w.EnvRuntime.HasOpenMenu()
	if !w.Popout && a != nil {
		ownsMain := func(winID string) bool { return winID == "" || winID == MainWindowID }
		menuOwned := a.SessionList.Menu != nil && ownsMain(a.SessionList.Menu.WindowID)
		pickerOwned := a.Workspace.ProjectPickerOpen && ownsMain(a.Workspace.ProjectPickerWindowID)
		branchOwned := a.Workspace.BranchMenuOpen && ownsMain(a.Workspace.BranchMenuWindowID)
		hadSidebarMenu = a.Workspace.ProjectMenu != nil || a.SessionList.ProjectSortMenuOpen || a.SessionList.Groups.Menu != nil
		hadShortcuts = a.SessionList.Shortcuts.HasOverlay()
		hadOther = hadOther ||
			menuOwned || hadSidebarMenu || pickerOwned || branchOwned ||
			hadShortcuts || a.HostRuntime.Upd.HeaderPopoverOpen ||
			(a.Host.IsPluginFooterPopoverOpen != nil && a.Host.IsPluginFooterPopoverOpen()) ||
			(a.Host.IsPanelAddMenuOpen != nil && a.Host.IsPanelAddMenuOpen()) || a.Composer.QuotePreviewID != "" || a.Composer.Ac.Open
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
		a.Composer.QuotePreviewID = ""
		a.Composer.Ac.Open = false
		a.AgentRuntime.Workflow.ClosePopovers()
		for _, cp := range a.VisiblePanes() {
			if cp == nil {
				continue
			}
			if cp.Composer != nil {
				cp.Composer.QuotePreviewID = ""
				cp.Composer.Ac.Open = false
			}
			if v := a.ViewForPane(cp); v != nil {
				v.SelQuote.Dismiss()
			}
		}
		if v := a.CurrentView(); v != nil {
			v.SelQuote.Dismiss()
		}
	} else if a != nil {
		if a.SessionList.Menu != nil && (a.SessionList.Menu.WindowID == w.WindowID ||
			(a.SessionList.Menu.WindowID == "" && a.SessionList.Menu.BelowAnchor && w.ownsPaneID(w.AnchorPaneID))) {
			a.CloseSessionMenu()
			hadOther = true
		}
		if a.Workspace.ProjectPickerOpen && (a.Workspace.ProjectPickerWindowID == w.WindowID ||
			(a.Workspace.ProjectPickerWindowID == "" && w.ownsPaneID(w.AnchorPaneID))) {
			a.Workspace.ProjectPickerOpen = false
			a.Workspace.ProjectPickerWindowID = ""
			a.Workspace.BumpProjectPicker()
			hadOther = true
		}
		if a.Workspace.BranchMenuOpen && (a.Workspace.BranchMenuWindowID == w.WindowID ||
			(a.Workspace.BranchMenuWindowID == "" && w.ownsPaneID(w.AnchorPaneID))) {
			a.Workspace.BranchMenuOpen = false
			a.Workspace.BranchMenuWindowID = ""
			a.Workspace.BumpBranchMenu()
			hadOther = true
		}
		if sw := a.PopoutWindowForPane(w.WindowID); sw != nil {
			sw.Viewport.SelQuote.Dismiss()
			if sw.Pane != nil && sw.Pane.Composer != nil {
				if sw.Pane.Composer.Ac.Open || sw.Pane.Composer.QuotePreviewID != "" {
					hadOther = true
				}
				sw.Pane.Composer.Ac.Open = false
				sw.Pane.Composer.QuotePreviewID = ""
			}
		}
	}

	w.dismissSelectionQuoteObservers()
	w.NotifyOpen = false
	w.SetFileCandidates(nil)
	w.EnvCard.CloseTransient()
	w.EnvRuntime.CloseMenus()
	for _, ps := range w.panes {
		if ps == nil {
			continue
		}
		if ps.HasTransientPopoverOpen() {
			hadOther = true
		}
		ps.CloseTransientPopovers()
	}
	w.ClearAnchorPane()
	w.SyncOverlaySignals()
	if a != nil {
		if hadSidebarMenu || hadNotify {
			a.SidebarSignals().BumpMenus()
		}
		if hadShortcuts {
			a.SidebarSignals().BumpShortcuts()
		}
		if hadOther || w.Reactive == nil {
			a.Signals.Notify(kit.DomainOverlays)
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

// Window 返回本窗格所属的 WindowScope。
func (ps *PaneScope) Window() *WindowScope {
	if ps == nil {
		return nil
	}
	return ps.win
}

// ScopedOverlayKey 为窗格级浮层生成唯一键：主窗默认主槽沿用原基准键名以兼容测试，副分屏/副窗/子窗格自动加窗格前缀。
func (ps *PaneScope) ScopedOverlayKey(base string) string {
	if ps == nil || ps.PaneID == "" || ps.PaneID == pane.PrimaryID {
		return base
	}
	if ps.Pane != nil {
		return ps.Pane.ScopedKey(base)
	}
	return "pane:" + ps.PaneID + ":" + base
}

// PaneHandle 返回本窗格列容器元素，未绑定时在主窗平滑回退至 App.ChatPaneHandle。
func (ps *PaneScope) PaneHandle() ui.Element {
	if ps == nil {
		return ui.Element{}
	}
	if ps.Pane != nil && ps.Pane.PaneHandle != (ui.Element{}) {
		return ps.Pane.PaneHandle
	}
	if ps.win != nil && !ps.win.Popout && ps.win.app != nil {
		return ps.win.app.ChatPaneHandle
	}
	return ui.Element{}
}

// AnchorButtonHandle 返回本窗格触发按钮句柄（唯一真实所有者为持久 ChatPane）；
// 主窗内未渲染独立触发器的合成子窗格兜底回落至主窗格同类按钮句柄，独立副窗绝不跨窗回落。
func (ps *PaneScope) AnchorButtonHandle(pick func(*ChatPane) ui.Element) ui.Element {
	if ps != nil && ps.Pane != nil && pick != nil {
		if h := pick(ps.Pane); h.Valid() {
			return h
		}
	}
	if ps != nil && ps.win != nil && !ps.win.Popout && ps.win.app != nil && pick != nil {
		if primary := ps.win.app.PrimaryPane(); primary != nil && primary != ps.Pane {
			if h := pick(primary); h.Valid() {
				return h
			}
		}
	}
	return ui.Element{}
}

// HasTransientPopoverOpen 报告本窗格是否有任意窗格级瞬态弹层处于打开状态。
func (ps *PaneScope) HasTransientPopoverOpen() bool {
	if ps == nil {
		return false
	}
	if ps.ModelMenu.IsOpen() || ps.PermOpen || ps.ContextOpen {
		return true
	}
	if ps.Pane != nil && ps.Pane.Composer != nil {
		return ps.Pane.Composer.Ac.Open || ps.Pane.Composer.QuotePreviewID != ""
	}
	return false
}

// CloseTransientPopovers 仅关闭本窗格自身的全部窗格级瞬态弹层与补全，不干扰同窗兄弟分屏或其他窗口。
func (ps *PaneScope) CloseTransientPopovers() {
	if ps == nil {
		return
	}
	ps.ModelMenu.SetOpen(false)
	ps.SetPermOpen(false)
	ps.SetContextOpen(false)
	if ps.Pane != nil && ps.Pane.Composer != nil {
		hadAc := ps.Pane.Composer.Ac.Open
		hadQuote := ps.Pane.Composer.QuotePreviewID != ""
		ps.Pane.Composer.Ac.Open = false
		ps.Pane.Composer.QuotePreviewID = ""
		if hadAc {
			ps.Pane.Composer.ComposerSignals().BumpAutocomplete()
		}
		if hadQuote {
			ps.Pane.Composer.ComposerSignals().BumpDraft()
		}
	}
	if ps.win != nil && ps.win.app != nil && ps.Pane != nil {
		if ps.Pane.IsPopout() {
			if sw := ps.win.app.PopoutWindowForPane(ps.Pane.ID); sw != nil {
				sw.Viewport.SelQuote.Dismiss()
			}
		} else if v := ps.win.app.ViewForPane(ps.Pane); v != nil {
			v.SelQuote.Dismiss()
		}
	}
	if ps.win != nil && ps.win.AnchorPaneID == ps.PaneID {
		ps.win.ClearAnchorPane()
	}
	ps.SyncTransientComposerPopovers()
}

// WatchFileCandidates 响应式订阅本窗口同名模糊文件签的候选路径菜单状态指针。
func (w *WindowScope) WatchFileCandidates() *FileCandidatesMenuState {
	if w == nil {
		return nil
	}
	return watchLazySignal(&w.fileCandidatesSig, w.FileCandidates)
}

// SetFileCandidates 在主线程更新本窗口同名模糊文件签的候选路径菜单状态并同步原生信号。
func (w *WindowScope) SetFileCandidates(st *FileCandidatesMenuState) {
	if w != nil {
		setLazySignal(&w.FileCandidates, &w.fileCandidatesSig, st)
	}
}

// OverlaySignals 惰性创建并返回本窗口专属的窗口级细粒度响应式信号集合（构建期零 Set 写入）。
func (w *WindowScope) OverlaySignals() *OverlayReactiveSignals {
	if w == nil {
		return nil
	}
	if w.Reactive != nil {
		return w.Reactive
	}
	ck := &w.CmdK
	s := &OverlayReactiveSignals{
		CmdKOpen:           ui.NewSignal(ck.Open),
		CmdKQuery:          ui.NewSignal(ck.Query),
		CmdKActive:         ui.NewSignal(ck.Active),
		AnyPanePopoverOpen: ui.NewSignal(w.HasAnyPanePopoverOpen()),
	}
	w.Reactive = s
	return s
}

// SyncAnyPanePopoverSignal 差量更新本窗口的窗格弹层汇总信号，驱动插件遮挡与主窗状态同步而不惊动无关浮层。
func (w *WindowScope) SyncAnyPanePopoverSignal() {
	if w == nil || w.Reactive == nil {
		return
	}
	syncOverlaySignal(w.Reactive.AnyPanePopoverOpen, w.HasAnyPanePopoverOpen())
}

// SyncOverlaySignals 差量同步本窗口的全部窗口级信号与本窗口下属窗格信号，绝不惊动其他窗口。
func (w *WindowScope) SyncOverlaySignals() {
	if w == nil {
		return
	}
	if w.Reactive != nil {
		w.SyncCmdKSignals()
		w.SyncAnyPanePopoverSignal()
	}
	for _, ps := range w.panes {
		if ps != nil {
			ps.SyncTransientComposerPopovers()
		}
	}
}

// SyncCmdKSignals 仅差量同步本窗口的 Cmd+K 快速命令面板细粒度信号。
func (w *WindowScope) SyncCmdKSignals() {
	if w == nil || w.Reactive == nil {
		return
	}
	s, ck := w.Reactive, &w.CmdK
	if !ck.Open {
		syncOverlaySignal(s.CmdKOpen, false)
	}
	syncOverlaySignal(s.CmdKQuery, ck.Query)
	syncOverlaySignal(s.CmdKActive, ck.Active)
	if ck.Open {
		syncOverlaySignal(s.CmdKOpen, true)
	}
}

// BindOverlaysDomainBridge 在本窗口常驻根作用域绑定专属粗→细差量桥接，并在卸载时自动释放。
func (w *WindowScope) BindOverlaysDomainBridge() {
	if w == nil || w.app == nil {
		return
	}
	c := ui.Current()
	w.BindContext(c)
	if w.domainBridgeOwner == c {
		return
	}
	w.domainBridgeOwner = c
	ui.OnCleanup(func() {
		if w.domainBridgeOwner == c {
			w.domainBridgeOwner = nil
		}
	})
	w.watchOverlaysDomainBridge()
}

// WatchOverlaysDomainBridge 在独立挂载测试/子视图未走窗口根桥接时，为本窗口建立随组件释放的差量桥。
func (w *WindowScope) WatchOverlaysDomainBridge() {
	if w == nil || w.app == nil {
		return
	}
	if w.domainBridgeOwner != ui.Current() {
		w.watchOverlaysDomainBridge()
	}
}

func (w *WindowScope) watchOverlaysDomainBridge() {
	_ = w.OverlaySignals()
	a := w.app
	firstSync := true
	ui.Watch(func() uint64 {
		return a.Signals.Watch(kit.DomainOverlays)
	}, func(_, _ uint64) {
		// 因为 ui.Watch 挂载时同步执行 apply，初值已由 OverlaySignals 创建，所以跳过首帧写入。
		if firstSync {
			firstSync = false
			return
		}
		w.SyncOverlaySignals()
	})
}

// SessionReactiveSignals 透传 state/workflow 单会话细粒度响应式信号类型。
type SessionReactiveSignals = statewf.SessionReactiveSignals

// Signals 惰性创建并返回本 SessionView 专属的细粒度响应式信号集合（主线程独占）。
func (v *SessionView) Signals() *SessionReactiveSignals {
	if v == nil {
		return nil
	}
	if v.signals == nil {
		v.signals = statewf.NewSessionReactiveSignals()
	}
	return v.signals
}

// SessionSignal 返回指定正式会话 ID 专属的细粒度响应式信号集合（主线程独占）。
// 空串或纯空白 ID 直接返回 nil 且绝不向 sessionSignals 表写入空键；若视图已存在则合流同一指针。
func (a *App) SessionSignal(sid string) *SessionReactiveSignals {
	sid = strings.TrimSpace(sid)
	if a == nil || sid == "" {
		return nil
	}
	if a.AgentRuntime.sessionSignals == nil {
		a.AgentRuntime.sessionSignals = map[string]*statewf.SessionReactiveSignals{}
	}
	if sig := a.AgentRuntime.sessionSignals[sid]; sig != nil {
		if v := a.Views[sid]; v != nil && v.signals == nil {
			v.signals = sig
		}
		return sig
	}
	var sig *statewf.SessionReactiveSignals
	if v := a.Views[sid]; v != nil {
		sig = v.Signals()
	} else {
		sig = statewf.NewSessionReactiveSignals()
	}
	a.AgentRuntime.sessionSignals[sid] = sig
	return sig
}

// ViewSignal 按目标会话 ID 与视图返回合流后的细粒度响应式信号：优先按非空 sid 绑定 App 槽位，草稿回退 view.Signals()。
func (a *App) ViewSignal(sid string, view *SessionView) *SessionReactiveSignals {
	if sid == "" && view != nil {
		sid = view.Id
	}
	if a != nil && strings.TrimSpace(sid) != "" {
		sig := a.SessionSignal(sid)
		if view != nil && view.signals == nil {
			view.signals = sig
		}
		return sig
	}
	if view != nil {
		return view.Signals()
	}
	return nil
}

// ForgetSessionSignal 在会话删除清理前先唤醒所有仍在订阅该槽位的组件，再从 sessionSignals 表内删除防泄漏。
func (a *App) ForgetSessionSignal(sid string) {
	sid = strings.TrimSpace(sid)
	if a == nil || sid == "" || a.AgentRuntime.sessionSignals == nil {
		return
	}
	if sig, ok := a.AgentRuntime.sessionSignals[sid]; ok {
		if sig != nil {
			sig.BumpLifecycle()
		}
		delete(a.AgentRuntime.sessionSignals, sid)
	}
}

// WatchApprovalsRev 响应式订阅待审批/提问/计划/表单请求队列变更修订号。
func (a *App) WatchApprovalsRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.AgentRuntime.approvalsRev).Get()
}

// BumpApprovals 递增待审批/提问/计划/表单请求队列变更修订号。
func (a *App) BumpApprovals() {
	if a != nil {
		bumpRevSignal(&a.AgentRuntime.approvalsRev)
	}
}

// WatchErrorText 响应式订阅应用顶部错误横幅文本。
func (a *App) WatchErrorText() string {
	if a == nil {
		return ""
	}
	return watchLazySignal(&a.AgentRuntime.errorTextSig, a.ErrorText)
}

// SetErrorText 在主线程更新应用顶部错误横幅文本并同步原生信号。
func (a *App) SetErrorText(text string) {
	if a != nil {
		setLazySignal(&a.ErrorText, &a.AgentRuntime.errorTextSig, text)
	}
}

// WatchAnyRunning 响应式订阅全应用是否存在任意运行中的对话轮次。
func (a *App) WatchAnyRunning() bool {
	if a == nil {
		return false
	}
	if a.AgentRuntime.anyRunningSig == nil {
		a.AgentRuntime.anyRunningSig = ui.NewSignal(a.AnyRunning())
	}
	return a.AgentRuntime.anyRunningSig.Get()
}

// SyncAnyRunning 在主线程同步全应用运行态布尔信号（仅 false<->true 翻转时通知订阅者）。
func (a *App) SyncAnyRunning() {
	if a == nil || a.AgentRuntime.anyRunningSig == nil {
		return
	}
	next := a.AnyRunning()
	if a.AgentRuntime.anyRunningSig.Peek() != next {
		a.AgentRuntime.anyRunningSig.Set(next)
	}
}

// WatchChatBannerRev 响应式订阅对话页顶部横幅（错误提示/插件提醒等）修订号。
func (a *App) WatchChatBannerRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.AgentRuntime.chatBannerRev).Get()
}

// BumpChatBanner 递增对话页顶部横幅修订号。
func (a *App) BumpChatBanner() {
	if a != nil {
		bumpRevSignal(&a.AgentRuntime.chatBannerRev)
	}
}

// WatchViewsRev 响应式订阅正式与草稿会话视图集合的增删登记修订号。
func (a *App) WatchViewsRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.AgentRuntime.viewsRev).Get()
}

// BumpViewsRev 递增会话视图集合登记修订号。
func (a *App) BumpViewsRev() {
	if a != nil {
		bumpRevSignal(&a.AgentRuntime.viewsRev)
	}
}

// WatchBypass 响应式订阅本窗口「开启完全访问？」二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchBypass() *BypassConfirmState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.bypassSig, c.Bypass)
}

// SetBypass 在主线程更新本窗口「开启完全访问？」确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetBypass(st *BypassConfirmState) {
	if c != nil {
		setLazySignal(&c.Bypass, &c.bypassSig, st)
	}
}

// WatchRevert 响应式订阅本窗口消息撤回二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchRevert() *RevertConfirmState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.revertSig, c.Revert)
}

// SetRevert 在主线程更新本窗口消息撤回确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetRevert(st *RevertConfirmState) {
	if c != nil {
		setLazySignal(&c.Revert, &c.revertSig, st)
	}
}

// WatchRetry 响应式订阅本窗口重试回复二次确认弹窗状态指针。
func (c *ConfirmDialogsUIState) WatchRetry() *RetryConfirmState {
	if c == nil {
		return nil
	}
	return watchLazySignal(&c.retrySig, c.Retry)
}

// SetRetry 在主线程更新本窗口重试回复确认弹窗状态并同步原生信号。
func (c *ConfirmDialogsUIState) SetRetry(st *RetryConfirmState) {
	if c != nil {
		setLazySignal(&c.Retry, &c.retrySig, st)
	}
}

// DraftView 返回当前尚未落库的首轮草稿会话视图（只读访问器，变更统一走 CreateDraftView/DetachDraftView/DiscardDraftView）。
func (a *App) DraftView() *SessionView {
	if a == nil {
		return nil
	}
	return a.draft
}

// HistorySnapshot 返回当前导航历史栈的深拷贝快照与游标下标（只读访问器，变更统一走 PushHistory/StepHistory/ReplaceCurrentHistory/RemoveHistorySessions）。
func (a *App) HistorySnapshot() ([]string, int) {
	if a == nil {
		return nil, 0
	}
	return slices.Clone(a.history), a.historyIdx
}
