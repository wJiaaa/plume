// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭清理与可见性判定。
package windows

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
)

func (a *view) drainPopoutToasts(ownerKey any, pending *[]ui.Toast) {
	a.DrainPopoutToasts(ownerKey, pending)
}

func (a *view) syncSessionWindowDraftByID(sessionID string) {
	if sessionID == "" || a.Panels.SessionWindows == nil {
		return
	}
	if sw := a.Panels.SessionWindows[sessionID]; sw != nil {
		sw.InputDirty = true
		a.syncSessionWindowDraft(sw)
	}
}

func (a *view) syncSessionWindowDraft(sw *state.SessionPopoutWindow) {
	a.syncSessionWindowDraftWithMedia(sw, false)
}

func (a *view) mainDraftWithText(main *state.ChatPane, sessionID, text string) state.SessionDraft {
	if main != nil {
		composer := main.EnsureComposer()
		return state.SessionDraft{Text: text, Attachments: composer.Attachments, Quotes: composer.Quotes}
	}
	draft := a.SavedSessionDraft(sessionID)
	draft.Text = text
	return draft
}

func (a *view) syncSessionWindowDraftWithMedia(sw *state.SessionPopoutWindow, syncEmptyMedia bool) {
	if sw == nil || sw.Closing || sw.SessionID == "" {
		return
	}
	sw.InputDirty = false
	main := a.MainDraftPane(sw.SessionID)
	source := sw.EnsurePane().EnsureComposer()
	draft := state.SessionDraft{Text: source.Input, Attachments: source.Attachments, Quotes: source.Quotes}
	mediaEdited := len(source.AttachmentChips.Detached) > 0 || len(source.QuoteChips.Detached) > 0
	if !syncEmptyMedia && !mediaEdited && len(source.Attachments) == 0 && len(source.Quotes) == 0 {
		draft = a.mainDraftWithText(main, sw.SessionID, source.Input)
	}
	a.SaveSessionDraft(sw.SessionID, draft)
	if main != nil && draft.SyncToPane(main) {
		a.Signals.Notify(kit.DomainComposer)
		if a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *view) pushDraftToSessionWindow(sessionID, text string) {
	sw := a.Panels.SessionWindows[sessionID]
	if sessionID == "" || sw == nil || sw.Closing {
		return
	}
	sw.SyncDraft(a.mainDraftWithText(a.MainDraftPane(sessionID), sessionID, text))
}

func (a *view) cleanupSessionWindowOverlays(sw *state.SessionPopoutWindow) {
	if sw == nil {
		return
	}
	sw.EnvCard.CloseTransient()
	sw.EnvRuntime.CloseMenus()
	sw.Viewport.SelQuote.Dismiss()
	if sw.Pane == nil {
		return
	}
	id := sw.Pane.ID
	if a.Overlays.Popovers.AnchorPaneID == id {
		if a.SessionList.Menu != nil && a.SessionList.Menu.BelowAnchor {
			a.CloseSessionMenu()
		}
		a.CloseTransientPopovers()
		a.ClearAnchorPane()
	}
	if a.RetryConfirmationInWindow(a.Overlays.Confirms.Retry, id) {
		a.CloseRetryConfirmation()
	}
	if a.Overlays.Confirms.TargetPaneID == id {
		a.Overlays.Confirms.FullAccess = false
		a.Overlays.Confirms.Revert = nil
		a.AgentRuntime.Workflow.RevertModal = nil
		a.AgentRuntime.Workflow.UndoConfirm = nil
		a.SessionList.Rename = nil
		a.SessionList.ConfirmDelete = nil
		a.ClearConfirmTarget()
	}
	if a.Overlays.Popovers.FileCandidates != nil && a.Overlays.Popovers.FileCandidates.PaneID == id {
		a.Overlays.Popovers.FileCandidates = nil
	}
	if a.Overlays.Lightbox.Active != nil && a.Overlays.Lightbox.Active.PaneID == id {
		a.CloseImageLightbox()
	}
	a.Signals.Notify(kit.DomainOverlays)
}

func panelPopoutPaneID(pw *state.PanelPopoutWindow) string {
	if pw == nil {
		return ""
	}
	return fmt.Sprintf("popout:panel:%d", pw.Id)
}

func (a *view) cleanupPanelWindowOverlays(pw *state.PanelPopoutWindow) {
	if id := panelPopoutPaneID(pw); id != "" && a.Overlays.Lightbox.Active != nil && a.Overlays.Lightbox.Active.PaneID == id {
		a.CloseImageLightbox()
	}
}

func (a *view) closeSessionWindow(sessionID string) {
	sw := a.Panels.SessionWindows[sessionID]
	if sw == nil || sw.Closing {
		return
	}
	if sw.InputDirty {
		a.syncSessionWindowDraft(sw)
	}
	sw.Closing = true
	a.drainPopoutToasts(sw, &sw.PendingToasts)
	a.cleanupSessionWindowOverlays(sw)
	a.SetPopoutWindowFocused(sw, false)
	delete(a.Panels.SessionWindows, sessionID)
	if sw.Win != nil {
		sw.Win.Close()
	}
}

func (a *view) sendToSession(sessionID, text string) {
	if sessionID == "" {
		return
	}
	view := a.Views[sessionID]
	if view == nil || view.Disposed {
		return
	}
	a.host.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
}

func (a *view) pushSessionWindowToast(sw *state.SessionPopoutWindow, t ui.Toast) {
	a.EnqueueSessionWindowToast(sw, t)
}

func (a *view) clearSessionWindowInput(sw *state.SessionPopoutWindow, setText func(string)) {
	if sw == nil {
		return
	}
	cp := sw.EnsurePane()
	draft := cp.EnsureComposer()
	draft.Attachments = nil
	draft.AttachmentChips.Reset()
	draft.Quotes = nil
	draft.QuoteChips.Reset()
	draft.QuotePreviewID = ""
	draft.Ac.Open = false
	draft.Ac.Items = nil
	draft.Ac.SlashWasActive = false
	draft.InputHistoryCursor = -1
	draft.InputHistoryBackup = ""
	if setText != nil {
		setText("")
	} else {
		draft.PendingDraft = ""
		draft.PendingDraftSet = true
	}
	draft.Input = ""
	sw.InputDirty = true
	a.syncSessionWindowDraftWithMedia(sw, true)
}

// --- 会话可见性与侧栏高亮 ---

// SetExtraSessionVisibilityCheck 为指定应用实例注册附加会话可见性判定钩子（如双会话分屏插件），传入 nil 解除注册。
func SetExtraSessionVisibilityCheck(a *state.App, check func(sessionID string) bool) {
	if a == nil {
		return
	}
	a.Panels.ExtraVisibilityCheck = check
}

// IsSessionVisibleWith 判断会话是否在主窗当前会话、独立会话窗、已注册双屏检查钩子或给定附加可见集合中可见。
func IsSessionVisibleWith(a *state.App, sessionID string, extraVisible ...string) bool {
	return (&view{App: a}).isSessionVisibleWith(sessionID, extraVisible...)
}

// IsSessionHighlightedInSidebarWith 判断会话在侧栏是否应高亮展示（支持双屏检查钩子与附加可见集合）。
func IsSessionHighlightedInSidebarWith(a *state.App, sessionID string, extraVisible ...string) bool {
	return (&view{App: a}).isSessionVisibleWith(sessionID, extraVisible...)
}

func (a *view) isSessionVisible(sessionID string) bool {
	return a.isSessionVisibleWith(sessionID)
}

func (a *view) isSessionVisibleWith(sessionID string, extraVisible ...string) bool {
	if a == nil || a.App == nil || sessionID == "" {
		return false
	}
	if a.CurrentID == sessionID {
		return true
	}
	if a.Panels.SessionWindows != nil && a.Panels.SessionWindows[sessionID] != nil {
		return true
	}
	for _, id := range extraVisible {
		if id == sessionID {
			return true
		}
	}
	if a.Panels.ExtraVisibilityCheck != nil && a.Panels.ExtraVisibilityCheck(sessionID) {
		return true
	}
	return false
}

func (a *view) isSessionHighlightedInSidebar(sessionID string) bool {
	return a.isSessionVisible(sessionID)
}

func (a *view) onSessionArchivedOrDeleted(sessionID string, deleted bool, wasArchived bool) {
	if sessionID == "" {
		return
	}
	if sw := a.Panels.SessionWindows[sessionID]; sw != nil && (deleted || !wasArchived) {
		if deleted {
			// 删除不保留未发送草稿，关闭及 OnClosed 回调都必须放弃副窗尚未提交的输入。
			sw.InputDirty = false
		}
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		a.cleanupSessionPanels(sessionID)
	}
}
