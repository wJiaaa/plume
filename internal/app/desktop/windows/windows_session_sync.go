// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭清理与可见性判定。
package windows

import (
	"fmt"
	"slices"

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

func (a *view) syncSessionWindowDraftWithMedia(sw *state.SessionPopoutWindow, syncEmptyMedia bool) {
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
	syncMedia := syncEmptyMedia || len(swDraft.Attachments) > 0 || len(swDraft.Quotes) > 0 || len(swDraft.AttachmentChips.Detached) > 0 || len(swDraft.QuoteChips.Detached) > 0
	if syncMedia {
		cur.Attachments = append([]state.PendingAttachment(nil), swDraft.Attachments...)
		cur.Quotes = append([]state.DraftQuote(nil), swDraft.Quotes...)
	} else if mgr := a.EnsurePanes(); mgr != nil {
		if vp := mgr.PaneForSession(sw.SessionID); vp != nil {
			comp := vp.EnsureComposer()
			cur.Attachments = append([]state.PendingAttachment(nil), comp.Attachments...)
			cur.Quotes = append([]state.DraftQuote(nil), comp.Quotes...)
		}
	}
	cur.Text = swDraft.Input
	if cur.Text == "" && len(cur.Attachments) == 0 && len(cur.Quotes) == 0 {
		delete(a.Drafts, sw.SessionID)
		if entry := a.Composer.SessionUIStore[sw.SessionID]; entry != nil {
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
		dst := &vp.EnsureComposer().ComposerDraftState
		if syncMedia && (!slices.Equal(dst.Attachments, swDraft.Attachments) || !state.DraftQuotesEqual(dst.Quotes, swDraft.Quotes)) {
			dst.Attachments = append([]state.PendingAttachment(nil), swDraft.Attachments...)
			dst.Quotes = append([]state.DraftQuote(nil), swDraft.Quotes...)
			if len(dst.Attachments) == 0 {
				dst.AttachmentChips.Reset()
			} else {
				dst.AttachmentChips.Version++
			}
			if len(dst.Quotes) == 0 {
				dst.QuotePreviewID = ""
				dst.QuoteChips.Reset()
			} else {
				dst.QuoteChips.Version++
			}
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
	if !updatedMain && !a.Composer.Panes.IsSplit() && a.CurrentID == sw.SessionID {
		if syncMedia && (!slices.Equal(a.Composer.Attachments, swDraft.Attachments) || !state.DraftQuotesEqual(a.Composer.Quotes, swDraft.Quotes)) {
			a.Composer.Attachments = append([]state.PendingAttachment(nil), swDraft.Attachments...)
			a.Composer.Quotes = append([]state.DraftQuote(nil), swDraft.Quotes...)
			if len(a.Composer.Attachments) == 0 {
				a.Composer.AttachmentChips.Reset()
			} else {
				a.Composer.AttachmentChips.Version++
			}
			if len(a.Composer.Quotes) == 0 {
				a.Composer.QuotePreviewID = ""
				a.Composer.QuoteChips.Reset()
			} else {
				a.Composer.QuoteChips.Version++
			}
			updatedMain = true
		}
		if a.Composer.Input != swDraft.Input {
			a.Composer.Input = swDraft.Input
			a.Composer.PendingDraft = swDraft.Input
			a.Composer.PendingDraftSet = true
			a.Composer.PendingDraftFromPopout = true
			updatedMain = true
		}
	}
	if updatedMain {
		a.Signals.Notify(kit.DomainComposer)
		if a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *view) pushDraftToSessionWindow(sessionID, text string) {
	if sessionID == "" || a.Panels.SessionWindows == nil {
		return
	}
	sw := a.Panels.SessionWindows[sessionID]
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
	var srcAtts []state.PendingAttachment
	var srcQuotes []state.DraftQuote
	hasSrcMedia := false
	for _, vp := range a.VisiblePanes() {
		if vp == nil || vp.SessionID != sessionID {
			continue
		}
		src := &vp.EnsureComposer().ComposerDraftState
		srcAtts, srcQuotes, hasSrcMedia = src.Attachments, src.Quotes, true
		break
	}
	if !hasSrcMedia && !a.Composer.Panes.IsSplit() && a.CurrentID == sessionID {
		srcAtts, srcQuotes, hasSrcMedia = a.Composer.Attachments, a.Composer.Quotes, true
	}
	if !hasSrcMedia && a.Drafts != nil {
		if d, ok := a.Drafts[sessionID]; ok {
			srcAtts, srcQuotes, hasSrcMedia = d.Attachments, d.Quotes, true
		}
	}
	if hasSrcMedia && (!slices.Equal(srcAtts, dst.Attachments) || !state.DraftQuotesEqual(srcQuotes, dst.Quotes)) {
		dst.Attachments = append([]state.PendingAttachment(nil), srcAtts...)
		dst.Quotes = append([]state.DraftQuote(nil), srcQuotes...)
		if len(dst.Attachments) == 0 {
			dst.AttachmentChips.Reset()
		} else {
			dst.AttachmentChips.Version++
		}
		if len(dst.Quotes) == 0 {
			dst.QuotePreviewID = ""
			dst.QuoteChips.Reset()
		} else {
			dst.QuoteChips.Version++
		}
		changed = true
	}
	if !changed {
		return
	}
	sw.InputDirty = false
	// 所有生产调用方均在提交事务边界统一合发 DomainComposer；此处仅唤醒独立窗帧，
	// 避免在主窗同步回调中提前重入独立窗 ui.Watch 消费 PendingDraftSet 或同帧重复通知。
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
	if a.Overlays.Popovers.AnchorPaneID == id {
		if a.SessionList.Menu != nil && a.SessionList.Menu.BelowAnchor {
			a.CloseSessionMenu()
		}
		a.CloseTransientPopovers()
		a.ClearAnchorPane()
	}
	if a.Overlays.Confirms.TargetPaneID == id {
		a.Overlays.Confirms.FullAccess = false
		a.Overlays.Confirms.Retry = false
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
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		a.cleanupSessionPanels(sessionID)
	}
}
