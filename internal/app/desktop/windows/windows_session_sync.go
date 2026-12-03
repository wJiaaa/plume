// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭、消息投递与可见性判定。
package windows

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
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

func (a *view) syncSessionWindowDraft(sw *state.SessionPopoutWindow) {
	if sw == nil || sw.SessionID == "" {
		return
	}
	sw.InputDirty = false
	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	cur := a.Drafts[sw.SessionID]
	if a.CurrentID == sw.SessionID {
		atts := make([]state.PendingAttachment, len(a.Attachments))
		copy(atts, a.Attachments)
		qs := make([]state.DraftQuote, len(a.Quotes))
		copy(qs, a.Quotes)
		cur.Attachments = atts
		cur.Quotes = qs
	}
	cur.Text = sw.Input
	if cur.Text == "" && len(cur.Attachments) == 0 && len(cur.Quotes) == 0 {
		delete(a.Drafts, sw.SessionID)
		if entry := a.SessionUIStore[sw.SessionID]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
	} else {
		a.Drafts[sw.SessionID] = cur
		a.SessionUIEntryFor(sw.SessionID).Draft = cur
	}
	if a.CurrentID == sw.SessionID && a.Input != sw.Input {
		a.Input = sw.Input
		a.PendingDraft = sw.Input
		a.PendingDraftSet = true
		a.PendingDraftFromPopout = true
		if a.Update != nil {
			a.Update(func() {})
		}
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *view) pushDraftToSessionWindow(sessionID, text string) {
	if sessionID == "" || a.SessionWindows == nil {
		return
	}
	sw := a.SessionWindows[sessionID]
	if sw == nil || sw.Closing || sw.Input == text {
		return
	}
	sw.Input = text
	sw.PendingDraft = text
	sw.PendingDraftSet = true
	sw.PendingDraftFromMain = true
	sw.InputDirty = false
	if sw.Win != nil {
		sw.Win.Update(func() {})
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
	a.drainPopoutToasts(&sw.PendingToasts)
	sw.Closing = true
	delete(a.SessionWindows, sessionID)
	if sw.Win != nil {
		sw.Win.Close()
	}
}

func (a *view) sendToSession(sessionID, text string) {
	model, ok := a.Bus.ModelForSession(sessionID)
	if !ok || a.Agent == nil || sessionID == "" {
		return
	}
	view := a.Views[sessionID]
	if view == nil || view.Disposed || view.Loading || view.Truncating {
		return
	}
	if view.Cancel != nil {
		a.Bus.EnqueueToView(view, text, nil)
		return
	}
	a.Bus.StartTurn(view, text, nil, false, model)
}

// --- 会话可见性与侧栏高亮 ---

func (a *view) isSessionVisible(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if a.CurrentID == sessionID {
		return true
	}
	if a.SessionWindows != nil && a.SessionWindows[sessionID] != nil {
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
