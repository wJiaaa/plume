// sidebar_session_actions.go 处理会话置顶、未读、归档、重命名、删除与历史前后步进状态操作。
package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/session"
)

func (a *app) replaceSessionSummary(updated session.Summary) {
	for i := range a.sessions {
		if a.sessions[i].ID == updated.ID {
			a.sessions[i] = updated
			return
		}
	}
}

func (a *app) closeSessionMenu() {
	a.sessionList.menu = nil
}

func (a *app) openSessionMenuAtAnchor(sessionID, anchorKey string) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID: sessionID,
		anchorKey: anchorKey,
	}
}

func (a *app) openSessionMenuBelowAnchor(sessionID string) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID:   sessionID,
		belowAnchor: true,
	}
}

func (a *app) openSessionMenuAtPoint(sessionID string, pt ui.Point) {
	a.openSessionMenuAtPointForRow(sessionID, "", pt)
}

func (a *app) openSessionMenuAtPointForRow(sessionID, anchorKey string, pt ui.Point) {
	a.closeTransientPopovers()
	a.sessionList.menu = &sessionMenuState{
		sessionID: sessionID,
		anchorKey: anchorKey,
		fromPoint: true,
		point:     pt,
	}
}

func (a *app) openSessionRename(c *ui.Context, s session.Summary) {
	a.closeSessionMenu()
	state := &sessionRenameState{
		sessionID: s.ID,
		draft:     s.Title,
	}
	a.sessionList.rename = state
	state.input.SelectAll(c)
}

func (a *app) openSessionDeleteConfirm(s session.Summary) {
	a.closeSessionMenu()
	title := s.Title
	if title == "" {
		title = locales.TrayNewSessionFallback()
	}
	count := s.MessageCount
	if view := a.views[s.ID]; view != nil && len(view.messages) > count {
		count = len(view.messages)
	}
	a.sessionList.confirmDelete = &sessionDeleteState{
		sessionID:   s.ID,
		title:       title,
		messages:    count,
		descendants: a.sessionDescendants(s.ID),
	}
}

func (a *app) setSessionPinned(id string, pinned bool) {
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			a.sessions[i].Pinned = pinned
			break
		}
	}
	doneMsg := locales.SessionMenuUnpinnedToast()
	if pinned {
		doneMsg = locales.SessionMenuPinnedToast()
	}
	if a.store == nil {
		a.pushToast(ui.Toast{Title: doneMsg, Type: "success"})
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetPinned(context.Background(), id, pinned)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
			a.pushToast(ui.Toast{Title: doneMsg, Type: "success"})
		})
	}()
}

func (a *app) setSessionUnread(id string, unread bool) {
	a.setSessionUnreadWithToast(id, unread, false)
}

func (a *app) setSessionUnreadWithToast(id string, unread, notifySuccess bool) {
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			a.sessions[i].Unread = unread
			break
		}
	}
	doneMsg := locales.SessionMenuMarkedReadToast()
	if unread {
		doneMsg = locales.SessionMenuMarkedUnreadToast()
	}
	if a.store == nil {
		if notifySuccess {
			a.pushToast(ui.Toast{Title: doneMsg, Type: "success"})
		}
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetUnread(context.Background(), id, unread)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
			if notifySuccess {
				a.pushToast(ui.Toast{Title: doneMsg, Type: "success"})
			}
		})
	}()
}

func (a *app) setSessionArchived(id string, archived bool) {
	wasArchived := false
	projID := ""
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			wasArchived = a.sessions[i].Archived
			projID = a.sessions[i].ProjectID
			a.sessions[i].Archived = archived
			break
		}
	}
	if archived {
		// 归档不取消正在运行的当前轮（允许后台轮次自然收尾落库），仅清除侧栏未查看标记并收起关联菜单。
		a.setSessionActivity(id, activityNone)
		if a.sessionList.menu != nil && a.sessionList.menu.sessionID == id {
			a.closeSessionMenu()
		}
		if a.revertConfirm != nil && a.revertConfirm.sessionID == id {
			a.revertConfirm = nil
		}
		a.onSessionArchivedOrDeleted(id, false, wasArchived)
		if !wasArchived && projID != "" && a.prefs.CollapseProjectOnArchive {
			hasRemaining := false
			for _, s := range a.sessions {
				if s.ProjectID == projID && !s.Archived {
					hasRemaining = true
					break
				}
			}
			if !hasRemaining {
				secKey := projectKeyPrefix + projID
				if !a.isSectionCollapsed(secKey) {
					a.toggleSectionCollapsed(secKey)
				}
			}
		}
		// 刚从未归档变成归档且正停在它上面：切回新对话（对齐旧 Plume sessions.ts）。
		if !wasArchived && a.currentID == id {
			a.currentID = ""
			a.welcomeShown++
			if a.historyIdx >= 0 && a.historyIdx < len(a.history) && a.history[a.historyIdx] == id {
				a.history[a.historyIdx] = ""
			}
			a.restoreDraft("")
			a.restoreSessionPanelState("")
			a.onWorkspaceChanged()
			a.syncSessionModelAndEffortOnSwitch()
		}
	}
	if a.refreshTray != nil {
		a.refreshTray()
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetArchived(context.Background(), id, archived)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) submitSessionRename() {
	st := a.sessionList.rename
	if st == nil || st.saving {
		return
	}
	trimmed := strings.TrimSpace(st.draft)
	if trimmed == "" {
		return
	}
	id := st.sessionID
	if a.store == nil {
		for i := range a.sessions {
			if a.sessions[i].ID == id {
				a.sessions[i].Title = trimmed
				a.sessions[i].TitleEdited = true
				break
			}
		}
		a.sessionList.rename = nil
		return
	}
	st.saving = true
	st.errText = ""
	store, update := a.store, a.update
	go func() {
		updated, err := store.Rename(context.Background(), id, trimmed)
		update(func() {
			if err != nil {
				if a.sessionList.rename == st {
					st.saving = false
					st.errText = err.Error()
				}
				return
			}
			a.replaceSessionSummary(updated)
			if a.refreshTray != nil {
				a.refreshTray()
			}
			if a.sessionList.rename == st {
				a.sessionList.rename = nil
			}
		})
	}()
}

func (a *app) deleteSession(id string) {
	if view := a.views[id]; view != nil {
		if view.cancel != nil {
			view.cancel()
		}
		delete(a.views, id)
	}
	delete(a.drafts, id)
	delete(a.sessionUIStore, id)
	a.removeCollapsedThread(id)
	a.syncKeepAwake()
	a.setSessionActivity(id, activityNone)
	if a.sessionList.menu != nil && a.sessionList.menu.sessionID == id {
		a.closeSessionMenu()
	}
	if a.revertConfirm != nil && a.revertConfirm.sessionID == id {
		a.revertConfirm = nil
	}

	filtered := a.sessions[:0]
	for _, s := range a.sessions {
		if s.ID != id {
			filtered = append(filtered, s)
		}
	}
	a.sessions = filtered

	a.onSessionArchivedOrDeleted(id, true, false)
	a.pruneHistorySession(id)
	if a.currentID == id {
		a.currentID = ""
		a.welcomeShown++
		if len(a.history) == 0 || a.history[a.historyIdx] != "" {
			if a.historyIdx < len(a.history)-1 {
				a.history = a.history[:a.historyIdx+1]
			}
			a.history = append(a.history, "")
			a.historyIdx = len(a.history) - 1
		}
		a.restoreDraft("")
		a.restoreSessionPanelState("")
		a.onWorkspaceChanged()
		a.syncSessionModelAndEffortOnSwitch()
	}
	if a.refreshTray != nil {
		a.refreshTray()
	}

	if a.store == nil {
		a.forgetSessionScratchAsync(id)
		return
	}
	store, update := a.store, a.update
	go func() {
		err := store.Delete(context.Background(), id)
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				a.reloadSessions()
				return
			}
			a.forgetSessionScratchAsync(id)
			a.garbageCollectMediaAsync()
		})
	}()
}

func (a *app) pruneHistorySession(deletedID string) {
	cleaned := make([]string, 0, len(a.history))
	newIdx := 0
	for i, id := range a.history {
		if id == deletedID {
			continue
		}
		if len(cleaned) > 0 && cleaned[len(cleaned)-1] == id {
			if i <= a.historyIdx {
				newIdx = len(cleaned) - 1
			}
			continue
		}
		cleaned = append(cleaned, id)
		if i <= a.historyIdx {
			newIdx = len(cleaned) - 1
		}
	}
	if len(cleaned) == 0 {
		cleaned = []string{""}
		newIdx = 0
	}
	a.history = cleaned
	a.historyIdx = min(max(0, newIdx), len(cleaned)-1)
}

func (a *app) historyStepTarget(delta int) (idx int, ok bool) {
	if delta == 0 {
		return 0, false
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for i := a.historyIdx + step; i >= 0 && i < len(a.history); i += step {
		id := a.history[i]
		if id == "" {
			return i, true
		}
		if _, exists := a.findSession(id); exists {
			return i, true
		}
	}
	return 0, false
}

func (a *app) canStepHistory(delta int) bool {
	_, ok := a.historyStepTarget(delta)
	return ok
}
