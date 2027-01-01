// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭清理与可见性判定。
package windows

import (
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
)

func (a *view) sessionWindows() map[string]*state.SessionPopoutWindow {
	if a == nil {
		return nil
	}
	return a.app.SessionWindows
}

func (a *view) ensureSessionWindows() map[string]*state.SessionPopoutWindow {
	if a == nil {
		return nil
	}
	if a.app.SessionWindows == nil {
		a.app.SessionWindows = map[string]*state.SessionPopoutWindow{}
	}
	return a.app.SessionWindows
}

func (a *view) syncSessionWindowDraftByID(sessionID string) {
	sessWins := a.sessionWindows()
	if sessionID == "" || sessWins == nil {
		return
	}
	if sw := sessWins[sessionID]; sw != nil {
		sw.InputDirty = true
		a.syncSessionWindowDraft(sw)
	}
}

func (a *view) syncSessionWindowDraftMediaByID(sessionID string) {
	sessWins := a.sessionWindows()
	if sessionID == "" || sessWins == nil {
		return
	}
	if sw := sessWins[sessionID]; sw != nil {
		sw.InputDirty = true
		a.syncSessionWindowDraftWithMedia(sw, true)
	}
}

func (a *view) syncSessionWindowDraft(sw *state.SessionPopoutWindow) {
	a.syncSessionWindowDraftWithMedia(sw, false)
}

func (a *view) mainDraftWithText(main *pane.ChatPane, sessionID, text string) state.SessionDraft {
	if main != nil {
		composer := main.EnsureComposer()
		return state.SessionDraft{Text: text, Attachments: composer.Attachments, Quotes: composer.Quotes}
	}
	draft := a.app.SavedSessionDraft(sessionID)
	draft.Text = text
	return draft
}

func (a *view) syncSessionWindowDraftWithMedia(sw *state.SessionPopoutWindow, syncEmptyMedia bool) {
	if sw == nil || sw.Closing || sw.SessionID == "" {
		return
	}
	sw.InputDirty = false
	main := a.app.MainDraftPane(sw.SessionID)
	source := sw.EnsurePane().EnsureComposer()
	draft := state.SessionDraft{Text: source.Input, Attachments: source.Attachments, Quotes: source.Quotes}
	mediaEdited := len(source.AttachmentChips.Detached) > 0 || len(source.QuoteChips.Detached) > 0
	if !syncEmptyMedia && !mediaEdited && len(source.Attachments) == 0 && len(source.Quotes) == 0 {
		draft = a.mainDraftWithText(main, sw.SessionID, source.Input)
	}
	a.app.SaveSessionDraft(sw.SessionID, draft)
	if main != nil && draft.SyncToPane(main) {
		if ps := a.app.PaneScopeFor(main); ps != nil {
			ps.SyncTransientComposerPopovers()
		}
		if dispatch := a.app.RT.DispatchFn(); dispatch != nil {
			dispatch(func() {})
		}
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *view) pushDraftToSessionWindow(sessionID, text string) {
	sw := a.sessionWindows()[sessionID]
	if sessionID == "" || sw == nil || sw.Closing {
		return
	}
	sw.SyncDraft(a.mainDraftWithText(a.app.MainDraftPane(sessionID), sessionID, text))
}

func (a *view) cleanupSessionWindowOverlays(sw *state.SessionPopoutWindow) {
	if sw == nil {
		return
	}
	sw.Viewport.SelQuote.Dismiss()
	// 优先直接操作本窗口持有的 sw.Scope，避免旧窗延迟清理时按固定 sessionID 反查误伤重开的新窗作用域。
	swScope := sw.Scope
	if swScope == nil && a.sessionWindows()[sw.SessionID] == sw {
		swScope = a.app.Window(state.SessionWindowID(sw.SessionID))
	}
	if swScope != nil {
		swScope.CloseTransientPopovers()
		swScope.CloseImageLightbox()
		if rm := a.app.AgentRuntime.Workflow.RevertModal; rm != nil && swScope.OwnsSharedConfirm(rm.WindowID) {
			a.app.AgentRuntime.Workflow.RevertModal = nil
			a.app.AgentRuntime.Workflow.BumpRevertModal()
		}
		if uc := a.app.AgentRuntime.Workflow.UndoConfirm; uc != nil && swScope.OwnsSharedConfirm(uc.WindowID) {
			a.app.AgentRuntime.Workflow.UndoConfirm = nil
			a.app.AgentRuntime.Workflow.BumpUndoConfirm()
		}
		a.app.SessionList.CloseDialogsForWindow(swScope)
		swScope.Confirms.Reset()
		swScope.SetFileCandidates(nil)
	}
}

func panelPopoutPaneID(pw *PanelPopoutWindow) string {
	if pw == nil {
		return ""
	}
	return pw.windowID()
}

func (a *view) cleanupPanelWindowOverlays(pw *PanelPopoutWindow) {
	if pw == nil {
		return
	}
	pwScope := a.app.Window(pw.windowID())
	if pwScope == nil {
		pwScope = pw.Scope
	}
	if pwScope != nil {
		pwScope.Confirms.Reset()
		pwScope.CloseImageLightbox()
		pwScope.CloseTransientPopovers()
	}
}

func (a *view) closeSessionWindow(sessionID string) {
	sessWins := a.sessionWindows()
	sw := sessWins[sessionID]
	if sw == nil || sw.Closing {
		return
	}
	if sw.InputDirty {
		a.syncSessionWindowDraft(sw)
	}
	sw.Closing = true
	a.app.DrainPopoutToasts(sw, &sw.PendingToasts)
	a.cleanupSessionWindowOverlays(sw)
	a.app.SetPopoutWindowFocused(sw, false)
	delete(sessWins, sessionID)
	a.app.DisposeWindowIf(state.SessionWindowID(sessionID), sw.Scope)
	if sw.Win != nil {
		sw.Win.Close()
	}
}

func (a *view) sendToSession(sessionID, text string) {
	if sessionID == "" {
		return
	}
	view := a.app.Views[sessionID]
	if view == nil || view.Disposed {
		return
	}
	a.host.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
}

func (a *view) clearSessionWindowInput(sw *state.SessionPopoutWindow, setText func(string)) {
	if sw == nil {
		return
	}
	sw.EnsurePane().EnsureComposer().ClearMedia()
	a.clearSessionWindowText(sw, setText)
}

func (a *view) clearSessionWindowText(sw *state.SessionPopoutWindow, setText func(string)) {
	cp := sw.EnsurePane()
	cp.EnsureComposer().ClearText(setText)
	sw.InputDirty = true
	a.syncSessionWindowDraftWithMedia(sw, true)
	if ps := a.app.PaneScopeFor(cp); ps != nil {
		ps.SyncTransientComposerPopovers()
	}
}

// --- 会话可见性与侧栏高亮 ---

// SetExtraSessionVisibilityCheck 为指定应用实例注册附加会话可见性判定钩子（如双会话分屏插件），传入 nil 解除注册。
func SetExtraSessionVisibilityCheck(a *state.App, check func(sessionID string) bool) {
	if a != nil {
		a.Host.ExtraSessionVisible = check
	}
}

// IsSessionVisibleWith 判断会话是否在主窗当前会话、独立会话窗、已注册双屏检查钩子或给定附加可见集合中可见。
func IsSessionVisibleWith(a *state.App, sessionID string, extraVisible ...string) bool {
	return newView(a, nil).isSessionVisibleWith(sessionID, extraVisible...)
}

// IsSessionHighlightedInSidebarWith 判断会话在侧栏是否应高亮展示（支持双屏检查钩子与附加可见集合）。
func IsSessionHighlightedInSidebarWith(a *state.App, sessionID string, extraVisible ...string) bool {
	return newView(a, nil).isSessionVisibleWith(sessionID, extraVisible...)
}

func (a *view) isSessionVisible(sessionID string) bool {
	return a.isSessionVisibleWith(sessionID)
}

func (a *view) isSessionVisibleWith(sessionID string, extraVisible ...string) bool {
	if a == nil || sessionID == "" {
		return false
	}
	if a.app.CurrentID == sessionID {
		return true
	}
	if sessWins := a.sessionWindows(); sessWins != nil && sessWins[sessionID] != nil {
		return true
	}
	for _, id := range extraVisible {
		if id == sessionID {
			return true
		}
	}
	if check := a.app.Host.ExtraSessionVisible; check != nil && check(sessionID) {
		return true
	}
	return false
}

func (a *view) isSessionHighlightedInSidebar(sessionID string) bool {
	return a.isSessionVisible(sessionID)
}

func (a *view) onSessionArchivedOrDeleted(sessionID string, deleted bool, wasArchived bool) {
	if a == nil || sessionID == "" {
		return
	}
	if sw := a.sessionWindows()[sessionID]; sw != nil && (deleted || !wasArchived) {
		if deleted {
			// 删除不保留未发送草稿，关闭及 OnClosed 回调都必须放弃副窗尚未提交的输入。
			sw.InputDirty = false
		}
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		// 先拍快照再关闭，避免 closePanelWindow 原地删除 h.panelWindows 元素导致跳过相邻窗口。
		var owned []*PanelPopoutWindow
		for _, pw := range a.host.panelWindows {
			if pw != nil && pw.TabRef.Owner.SessionID == sessionID {
				owned = append(owned, pw)
			}
		}
		disposeViaCloseTab := a.host.DeleteSessionPanels == nil
		for _, pw := range owned {
			a.closePanelWindow(pw, disposeViaCloseTab)
		}
		if a.host.DeleteSessionPanels != nil {
			a.host.DeleteSessionPanels(sessionID)
		}
		return
	}
	if !wasArchived {
		// 首次归档时关闭归属已归档会话的独立计划弹出窗，避免孤立副窗继续操作已归档会话计划。
		var ownedPlanWins []*PanelPopoutWindow
		for _, pw := range a.host.panelWindows {
			if pw != nil && pw.TabRef.Owner.SessionID == sessionID && pw.TabRef.Kind == string(statewf.PanelPlan) {
				ownedPlanWins = append(ownedPlanWins, pw)
			}
		}
		for _, pw := range ownedPlanWins {
			a.closePanelWindow(pw, true)
		}
		// 清理归属已归档会话且挂起未结算的 PlanReviews，防止滞留无效草稿或弹层状态。
		cleanedReviews := false
		for reqID, rev := range a.app.AgentRuntime.Workflow.PlanReviews {
			if rev != nil && rev.SessionID == sessionID {
				delete(a.app.AgentRuntime.Workflow.PlanReviews, reqID)
				cleanedReviews = true
			}
		}
		if cleanedReviews {
			a.app.AgentRuntime.Workflow.BumpPlanModeRev()
		}
	}
}
