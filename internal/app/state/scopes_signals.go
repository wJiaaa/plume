// scopes_signals.go 承载 WindowScope 与 PaneScope 的窗口/窗格级瞬态关闭与原生响应式信号逻辑。
package state

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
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
		if a.Composer.QuotePreviewID != "" {
			a.Composer.QuotePreviewID = ""
			a.Composer.ComposerSignals().BumpDraft()
		}
		if a.Composer.Ac.Open {
			a.Composer.Ac.Open = false
			a.Composer.ComposerSignals().BumpAutocomplete()
		}
		a.AgentRuntime.Workflow.ClosePopovers()
		for _, cp := range a.VisiblePanes() {
			if cp == nil {
				continue
			}
			if cp.Composer != nil {
				if cp.Composer.QuotePreviewID != "" {
					cp.Composer.QuotePreviewID = ""
					cp.Composer.ComposerSignals().BumpDraft()
				}
				if cp.Composer.Ac.Open {
					cp.Composer.Ac.Open = false
					cp.Composer.ComposerSignals().BumpAutocomplete()
				}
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
			if sw.Pane != nil && sw.Pane.Composer != nil {
				if sw.Pane.Composer.Ac.Open {
					sw.Pane.Composer.Ac.Open = false
					sw.Pane.Composer.ComposerSignals().BumpAutocomplete()
				}
				if sw.Pane.Composer.QuotePreviewID != "" {
					sw.Pane.Composer.QuotePreviewID = ""
					sw.Pane.Composer.ComposerSignals().BumpDraft()
				}
			}
		}
	}

	w.dismissSelectionQuoteObservers()
	w.SetNotifyOpen(false)
	w.SetFileCandidates(nil)
	w.EnvCard.CloseTransient()
	w.EnvRuntime.CloseMenus()
	for _, ps := range w.panes {
		if ps == nil {
			continue
		}
		ps.CloseTransientPopovers()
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

// IsSidebarResizerDragging 响应式返回侧栏边缘分隔条是否正处于拖拽调宽态。
func (a *App) IsSidebarResizerDragging() bool {
	if l := a.LayoutSignals(); l != nil {
		return l.IsSidebarResizerDragging()
	}
	return false
}

// SetSidebarResizerDragging 更新侧栏边缘分隔条拖拽态信号（仅由侧栏所有者调用）。
func (a *App) SetSidebarResizerDragging(dragging bool) {
	if l := a.LayoutSignals(); l != nil {
		l.SetSidebarResizerDragging(dragging)
	}
}
