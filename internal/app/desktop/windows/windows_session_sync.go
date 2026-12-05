// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭清理与可见性判定。
package windows

import (
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/commands"
)

func (a *view) drainPopoutToasts(pending *[]ui.Toast) {
	if pending == nil || len(*pending) == 0 {
		return
	}
	toasts := append([]ui.Toast(nil), (*pending)...)
	*pending = (*pending)[:0]
	for _, t := range toasts {
		a.EnqueueToast(t)
	}
}

func (a *view) syncSessionWindowDraftByID(sessionID string) {
	if sessionID == "" || a.SessionWindows == nil {
		return
	}
	if sw := a.SessionWindows[sessionID]; sw != nil {
		sw.InputDirty = true
		a.syncSessionWindowDraft(sw)
	}
}

func (a *view) syncSessionWindowDraft(sw *state.SessionPopoutWindow) {
	if sw == nil || sw.SessionID == "" {
		return
	}
	sw.InputDirty = false
	cp := sw.EnsurePane()
	swDraft := &cp.Composer.ComposerDraftState
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	cur := a.Drafts[sw.SessionID]
	hasPopoutMedia := len(swDraft.Attachments) > 0 || len(swDraft.Quotes) > 0 || len(swDraft.AttachmentChips.Detached) > 0
	if hasPopoutMedia {
		cur.Attachments = append([]state.PendingAttachment(nil), swDraft.Attachments...)
		cur.Quotes = append([]state.DraftQuote(nil), swDraft.Quotes...)
	} else if a.CurrentID == sw.SessionID {
		cur.Attachments = append([]state.PendingAttachment(nil), a.Attachments...)
		cur.Quotes = append([]state.DraftQuote(nil), a.Quotes...)
	}
	cur.Text = swDraft.Input
	if cur.Text == "" && len(cur.Attachments) == 0 && len(cur.Quotes) == 0 {
		delete(a.Drafts, sw.SessionID)
		if entry := a.SessionUIStore[sw.SessionID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
	} else {
		a.Drafts[sw.SessionID] = cur
		a.SessionUIEntryFor(sw.SessionID).Draft = cur
	}
	updatedMain := false
	for _, vp := range a.VisiblePanes() {
		if vp == nil || vp.SessionID != sw.SessionID {
			continue
		}
		dst := &vp.Composer.ComposerDraftState
		if a.IsLegacyPrimaryPane(vp) {
			dst = &a.ComposerDraftState
		}
		if hasPopoutMedia {
			dst.Attachments = append([]state.PendingAttachment(nil), swDraft.Attachments...)
			dst.Quotes = append([]state.DraftQuote(nil), swDraft.Quotes...)
			dst.AttachmentChips.Version++
			updatedMain = true
		}
		if dst.Input != swDraft.Input {
			dst.Input = swDraft.Input
			dst.PendingDraft = swDraft.Input
			dst.PendingDraftSet = true
			dst.PendingDraftFromPopout = true
			updatedMain = true
		}
	}
	if !updatedMain && a.CurrentID == sw.SessionID && a.Input != swDraft.Input {
		a.Input = swDraft.Input
		a.PendingDraft = swDraft.Input
		a.PendingDraftSet = true
		a.PendingDraftFromPopout = true
		updatedMain = true
	}
	if updatedMain && a.Update != nil {
		a.Update(func() {})
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *view) pushDraftToSessionWindow(sessionID, text string) {
	if sessionID == "" || a.SessionWindows == nil {
		return
	}
	sw := a.SessionWindows[sessionID]
	if sw == nil || sw.Closing {
		return
	}
	cp := sw.EnsurePane()
	dst := &cp.Composer.ComposerDraftState
	changed := dst.Input != text
	if changed {
		dst.Input = text
		dst.PendingDraft = text
		dst.PendingDraftSet = true
		dst.PendingDraftFromMain = true
	}
	if a.CurrentID == sessionID {
		if len(a.Attachments) != len(dst.Attachments) || len(a.Quotes) != len(dst.Quotes) {
			dst.Attachments = append([]state.PendingAttachment(nil), a.Attachments...)
			dst.Quotes = append([]state.DraftQuote(nil), a.Quotes...)
			dst.AttachmentChips.Version++
			changed = true
		}
	}
	if !changed {
		return
	}
	sw.InputDirty = false
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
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
	if a.AnchorPaneID == id {
		if a.SessionList.Menu != nil && a.SessionList.Menu.BelowAnchor {
			a.CloseSessionMenu()
		}
		a.CloseTransientPopovers()
		a.ClearAnchorPane()
	}
	if a.TargetPaneID == id {
		a.FullAccessConfirm = false
		a.RetryConfirm = false
		a.RevertConfirm = nil
		a.AgentRuntime.Workflow.RevertModal = nil
		a.AgentRuntime.Workflow.UndoConfirm = nil
		a.SessionList.Rename = nil
		a.SessionList.ConfirmDelete = nil
		a.ClearConfirmTarget()
	}
	if a.FileCandidatesMenu != nil && a.FileCandidatesMenu.PaneID == id {
		a.FileCandidatesMenu = nil
	}
	if a.Lightbox != nil && a.Lightbox.PaneID == id {
		a.CloseImageLightbox()
	}
}

func (a *view) closeSessionWindow(sessionID string) {
	sw := a.SessionWindows[sessionID]
	if sw == nil || sw.Closing {
		return
	}
	if sw.InputDirty {
		a.syncSessionWindowDraft(sw)
	}
	a.cleanupSessionWindowOverlays(sw)
	a.drainPopoutToasts(&sw.PendingToasts)
	a.SetPopoutWindowFocused(sw, false)
	sw.Closing = true
	delete(a.SessionWindows, sessionID)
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
	a.Bus.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
}

func (a *view) pushSessionWindowToast(sw *state.SessionPopoutWindow, t ui.Toast) {
	if sw == nil {
		return
	}
	sw.PendingToasts = append(sw.PendingToasts, t)
	if sw.Win != nil {
		sw.Win.Update(func() {})
	}
}

func (a *view) clearSessionWindowInput(sw *state.SessionPopoutWindow, setText func(string)) {
	if sw == nil {
		return
	}
	cp := sw.EnsurePane()
	draft := &cp.Composer
	draft.Attachments = nil
	draft.AttachmentChips.Reset()
	draft.Quotes = nil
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
	a.syncSessionWindowDraft(sw)
}

// --- 会话可见性与侧栏高亮 ---

var (
	extraVisibilityMu     sync.RWMutex
	extraVisibilityChecks = map[*state.App]func(string) bool{}
)

// SetExtraSessionVisibilityCheck 为指定应用实例注册附加会话可见性判定钩子（如双会话分屏插件），传入 nil 解除注册。
func SetExtraSessionVisibilityCheck(a *state.App, check func(sessionID string) bool) {
	if a == nil {
		return
	}
	extraVisibilityMu.Lock()
	if check == nil {
		delete(extraVisibilityChecks, a)
	} else {
		extraVisibilityChecks[a] = check
	}
	extraVisibilityMu.Unlock()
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
	if a.SessionWindows != nil && a.SessionWindows[sessionID] != nil {
		return true
	}
	for _, id := range extraVisible {
		if id == sessionID {
			return true
		}
	}
	extraVisibilityMu.RLock()
	check := extraVisibilityChecks[a.App]
	extraVisibilityMu.RUnlock()
	if check != nil && check(sessionID) {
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
	if sw := a.SessionWindows[sessionID]; sw != nil && (deleted || !wasArchived) {
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		a.cleanupSessionPanels(sessionID)
	}
}
