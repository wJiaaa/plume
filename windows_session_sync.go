// windows_session_sync.go 管理独立会话窗草稿双向同步、Toast 迁回、关闭、消息投递与可见性判定。
package main

import "github.com/egoist/mygo/ui"

func (a *app) drainPopoutToasts(pending *[]ui.Toast) {
	if pending == nil || len(*pending) == 0 {
		return
	}
	toasts := append([]ui.Toast(nil), (*pending)...)
	*pending = (*pending)[:0]
	for _, t := range toasts {
		a.enqueueToast(t)
	}
}

func (a *app) syncSessionWindowDraft(sw *sessionPopoutWindow) {
	if sw == nil || sw.sessionID == "" {
		return
	}
	sw.inputDirty = false
	if a.drafts == nil {
		a.drafts = map[string]sessionDraft{}
	}
	cur := a.drafts[sw.sessionID]
	if a.currentID == sw.sessionID {
		atts := make([]pendingAttachment, len(a.attachments))
		copy(atts, a.attachments)
		qs := make([]draftQuote, len(a.quotes))
		copy(qs, a.quotes)
		cur.attachments = atts
		cur.quotes = qs
	}
	cur.text = sw.input
	if cur.text == "" && len(cur.attachments) == 0 && len(cur.quotes) == 0 {
		delete(a.drafts, sw.sessionID)
		if entry := a.sessionUIStore[sw.sessionID]; entry != nil {
			entry.draft = sessionDraft{}
		}
	} else {
		a.drafts[sw.sessionID] = cur
		a.sessionUIEntryFor(sw.sessionID).draft = cur
	}
	if a.currentID == sw.sessionID && a.input != sw.input {
		a.input = sw.input
		a.pendingDraft = sw.input
		a.pendingDraftSet = true
		a.pendingDraftFromPopout = true
		if a.update != nil {
			a.update(func() {})
		}
	}
}

// pushDraftToSessionWindow 将主窗口对当前会话草稿的编辑或清空实时同步到打开中的独立会话窗。
func (a *app) pushDraftToSessionWindow(sessionID, text string) {
	if sessionID == "" || a.sessionWindows == nil {
		return
	}
	sw := a.sessionWindows[sessionID]
	if sw == nil || sw.closing || sw.input == text {
		return
	}
	sw.input = text
	sw.pendingDraft = text
	sw.pendingDraftSet = true
	sw.pendingDraftFromMain = true
	sw.inputDirty = false
	if sw.win != nil {
		sw.win.Update(func() {})
	}
}

func (a *app) closeSessionWindow(sessionID string) {
	sw := a.sessionWindows[sessionID]
	if sw == nil || sw.closing {
		return
	}
	if sw.inputDirty {
		a.syncSessionWindowDraft(sw)
	}
	a.drainPopoutToasts(&sw.pendingToasts)
	sw.closing = true
	delete(a.sessionWindows, sessionID)
	if sw.win != nil {
		sw.win.Close()
	}
}

func (a *app) sendToSession(sessionID, text string) {
	model, ok := a.modelForSession(sessionID)
	if !ok || a.agent == nil || sessionID == "" {
		return
	}
	view := a.views[sessionID]
	if view == nil || view.disposed || view.loading || view.truncating {
		return
	}
	if view.cancel != nil {
		a.enqueueToView(view, text, nil)
		return
	}
	a.startTurn(view, text, nil, false, model)
}

// --- 会话可见性与侧栏高亮 ---

func (a *app) isSessionVisible(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if a.currentID == sessionID {
		return true
	}
	if a.sessionWindows != nil && a.sessionWindows[sessionID] != nil {
		return true
	}
	return false
}

func (a *app) isSessionHighlightedInSidebar(sessionID string) bool {
	return a.isSessionVisible(sessionID)
}

func (a *app) onSessionArchivedOrDeleted(sessionID string, deleted bool, wasArchived bool) {
	if sessionID == "" {
		return
	}
	if sw := a.sessionWindows[sessionID]; sw != nil && (deleted || !wasArchived) {
		a.closeSessionWindow(sessionID)
	}
	if deleted {
		a.cleanupSessionPanels(sessionID)
	}
}
