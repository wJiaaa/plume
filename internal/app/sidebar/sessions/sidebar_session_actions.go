// sidebar_session_actions.go 处理会话置顶、未读、归档、重命名、删除与历史前后步进状态操作。
package sessions

import (
	"context"
	"plume/internal/app/state"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func (a *view) replaceSessionSummary(updated session.Summary) {
	for i := range a.Sessions {
		if a.Sessions[i].ID == updated.ID {
			a.Sessions[i] = updated
			return
		}
	}
}

func (a *view) openSessionMenuAtAnchor(sessionID, anchorKey string) {
	a.CloseTransientPopovers()
	a.SessionList.Menu = &state.SessionMenuState{
		SessionID: sessionID,
		AnchorKey: anchorKey,
	}
}

func (a *view) openSessionMenuBelowAnchor(sessionID string) {
	a.CloseTransientPopovers()
	a.SessionList.Menu = &state.SessionMenuState{
		SessionID:   sessionID,
		BelowAnchor: true,
	}
}

func (a *view) openSessionMenuAtPoint(sessionID string, pt ui.Point) {
	a.openSessionMenuAtPointForRow(sessionID, "", pt)
}

func (a *view) openSessionMenuAtPointForRow(sessionID, anchorKey string, pt ui.Point) {
	a.CloseTransientPopovers()
	a.SessionList.Menu = &state.SessionMenuState{
		SessionID: sessionID,
		AnchorKey: anchorKey,
		FromPoint: true,
		Point:     pt,
	}
}

func (a *view) openSessionRename(c *ui.Context, s session.Summary) {
	a.openSessionRenameFor(c, s, "")
}

func (a *view) openSessionRenameFor(c *ui.Context, s session.Summary, popoutPaneID string) {
	a.CloseSessionMenu()
	if popoutPaneID != "" {
		a.SetConfirmTarget(popoutPaneID, s.ID)
	} else {
		a.ClearConfirmTarget()
	}
	state := &state.SessionRenameState{
		SessionID: s.ID,
		Draft:     s.Title,
	}
	a.SessionList.Rename = state
	state.Input.SelectAll(c)
}

func (a *view) openSessionDeleteConfirm(s session.Summary) {
	a.openSessionDeleteConfirmFor(s, "")
}

func (a *view) openSessionDeleteConfirmFor(s session.Summary, popoutPaneID string) {
	a.CloseSessionMenu()
	if popoutPaneID != "" {
		a.SetConfirmTarget(popoutPaneID, s.ID)
	} else {
		a.ClearConfirmTarget()
	}
	title := s.Title
	if title == "" {
		title = locales.TrayNewSessionFallback()
	}
	count := s.MessageCount
	if view := a.Views[s.ID]; view != nil && len(view.Messages) > count {
		count = len(view.Messages)
	}
	delState := &state.SessionDeleteState{
		SessionID:   s.ID,
		Title:       title,
		Messages:    count,
		Descendants: a.host.SessionDescendants(s.ID),
	}
	if a.host.WorktreeDeleteWarning != nil {
		if files, unmerged, branch, ok := a.host.WorktreeDeleteWarning(s.ID); ok {
			delState.HasWorktree = true
			delState.WorktreeBranch = branch
			delState.WorktreeUncommitted = append([]string(nil), files...)
			delState.WorktreeUnmerged = unmerged
		}
	}
	if s.ProjectID == "" && a.IsChatWorkspacePath(s.CWD) {
		if info := a.InspectChatWorkspace(s.CWD); info.Exists && info.FileCount > 0 {
			delState.HasChatWorkspace = true
			delState.ChatWorkspacePath = s.CWD
			delState.ChatWorkspaceFileCount = info.FileCount
		}
	}
	a.SessionList.ConfirmDelete = delState
}

func (a *view) setSessionPinned(id string, pinned bool) {
	for i := range a.Sessions {
		if a.Sessions[i].ID == id {
			a.Sessions[i].Pinned = pinned
			break
		}
	}
	doneMsg := locales.SessionMenuUnpinnedToast()
	if pinned {
		doneMsg = locales.SessionMenuPinnedToast()
	}
	if a.RT == nil || a.RT.Store == nil {
		a.PushToast(ui.Toast{Title: doneMsg, Type: "success"})
		return
	}
	store, update := a.RT.Store, a.RT.Dispatch
	go func() {
		updated, err := store.SetPinned(context.Background(), id, pinned)
		update(func() {
			if err != nil {
				a.ErrorText = err.Error()
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.host.ReloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
			a.PushToast(ui.Toast{Title: doneMsg, Type: "success"})
		})
	}()
}

func (a *view) setSessionUnread(id string, unread bool) {
	a.setSessionUnreadWithToast(id, unread, false)
}

func (a *view) setSessionUnreadWithToast(id string, unread, notifySuccess bool) {
	for i := range a.Sessions {
		if a.Sessions[i].ID == id {
			a.Sessions[i].Unread = unread
			break
		}
	}
	doneMsg := locales.SessionMenuMarkedReadToast()
	if unread {
		doneMsg = locales.SessionMenuMarkedUnreadToast()
	}
	if a.RT == nil || a.RT.Store == nil {
		if notifySuccess {
			a.PushToast(ui.Toast{Title: doneMsg, Type: "success"})
		}
		return
	}
	store, update := a.RT.Store, a.RT.Dispatch
	go func() {
		updated, err := store.SetUnread(context.Background(), id, unread)
		update(func() {
			if err != nil {
				a.ErrorText = err.Error()
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.host.ReloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
			if notifySuccess {
				a.PushToast(ui.Toast{Title: doneMsg, Type: "success"})
			}
		})
	}()
}

func (a *view) setSessionArchived(id string, archived bool) {
	wasArchived := false
	projID := ""
	for i := range a.Sessions {
		if a.Sessions[i].ID == id {
			wasArchived = a.Sessions[i].Archived
			projID = a.Sessions[i].ProjectID
			a.Sessions[i].Archived = archived
			break
		}
	}
	var archivedNotified map[string]bool
	if archived {
		// 归档不取消正在运行的当前轮（允许后台轮次自然收尾落库），仅对父会话及直接子会话结清未读来信与广播归档事件。
		archivedNotified = a.applyArchivedLocalForIDs(a.collectDirectTreeIDs(id), wasArchived)
		if !wasArchived && projID != "" && a.Prefs.CollapseProjectOnArchive {
			hasRemaining := false
			for _, s := range a.Sessions {
				if s.ProjectID == projID && !s.Archived {
					hasRemaining = true
					break
				}
			}
			if !hasRemaining {
				secKey := state.ProjectKeyPrefix + projID
				if !a.isSectionCollapsed(secKey) {
					a.toggleSectionCollapsed(secKey)
				}
			}
		}
		// 刚从未归档变成归档且正停在它上面：切回新对话（对齐旧 Plume sessions.ts）。
		if !wasArchived && a.CurrentID == id {
			a.CurrentID = ""
			a.clearActivePaneIfMatch(id)
			a.Composer.WelcomeShown++
			if a.HistoryIdx >= 0 && a.HistoryIdx < len(a.History) && a.History[a.HistoryIdx] == id {
				a.History[a.HistoryIdx] = ""
			}
			a.host.RestoreDraft("")
			a.host.RestoreSessionPanelState("")
			a.host.OnWorkspaceChanged()
			a.host.SyncSessionModelAndEffortOnSwitch()
		}
	} else if wasArchived {
		a.notifySessionUnarchivedIfUnwired(id)
	}
	if a.Host.RefreshTray != nil {
		a.Host.RefreshTray()
	}
	if a.RT == nil || a.RT.Store == nil {
		return
	}
	a.persistArchiveWithChildrenAsync(id, archived, wasArchived, archivedNotified)
}

func (a *view) submitSessionRename() {
	st := a.SessionList.Rename
	if st == nil || st.Saving {
		return
	}
	trimmed := strings.TrimSpace(st.Draft)
	if trimmed == "" {
		return
	}
	id := st.SessionID
	if a.RT == nil || a.RT.Store == nil {
		for i := range a.Sessions {
			if a.Sessions[i].ID == id {
				a.Sessions[i].Title = trimmed
				a.Sessions[i].TitleEdited = true
				break
			}
		}
		a.SessionList.Rename = nil
		return
	}
	st.Saving = true
	st.ErrText = ""
	store, update := a.RT.Store, a.RT.Dispatch
	go func() {
		updated, err := store.Rename(context.Background(), id, trimmed)
		update(func() {
			if err != nil {
				if a.SessionList.Rename == st {
					st.Saving = false
					st.ErrText = err.Error()
				}
				return
			}
			a.replaceSessionSummary(updated)
			if a.Host.RefreshTray != nil {
				a.Host.RefreshTray()
			}
			if a.SessionList.Rename == st {
				a.SessionList.Rename = nil
			}
		})
	}()
}

func (a *view) deleteSession(id string) {
	a.deleteSessionWithOptions(id, false)
}

func (a *view) deleteSessionWithOptions(id string, removeChatWorkspace bool) {
	ids := a.collectDirectTreeIDs(id)
	var chatDirs []string
	seenDirs := map[string]bool{}
	for _, cid := range ids {
		if s, ok := a.FindSession(cid); ok && s.ProjectID == "" && a.IsChatWorkspacePath(s.CWD) && !seenDirs[s.CWD] {
			seenDirs[s.CWD] = true
			chatDirs = append(chatDirs, s.CWD)
		}
	}
	chatRootSnap, dataDirSnap := a.Prefs.ChatWorkspaceRoot, a.DataDir
	cleaned := make(map[string]bool, len(ids))
	for _, cid := range ids {
		cleaned[cid] = true
		a.cleanupDeletedSessionLocal(cid)
	}
	if len(chatDirs) > 0 {
		go state.CleanupChatWorkspaces(chatRootSnap, dataDirSnap, chatDirs, removeChatWorkspace)
	}
	a.removeSessionsFromSlice(cleaned)
	a.SyncKeepAwake()
	if cleaned[a.CurrentID] {
		curID := a.CurrentID
		a.CurrentID = ""
		a.clearActivePaneIfMatch(curID)
		a.Composer.WelcomeShown++
		a.Overlays.EnvCard.ResetForSession("", "")
		if len(a.History) == 0 || a.History[a.HistoryIdx] != "" {
			if a.HistoryIdx < len(a.History)-1 {
				a.History = a.History[:a.HistoryIdx+1]
			}
			a.History = append(a.History, "")
			a.HistoryIdx = len(a.History) - 1
		}
		if a.host.RestoreDraft != nil {
			a.host.RestoreDraft("")
		}
		if a.host.RestoreSessionPanelState != nil {
			a.host.RestoreSessionPanelState("")
		}
		if a.host.OnWorkspaceChanged != nil {
			a.host.OnWorkspaceChanged()
		}
		if a.host.SyncSessionModelAndEffortOnSwitch != nil {
			a.host.SyncSessionModelAndEffortOnSwitch()
		}
	}
	if a.Host.RefreshTray != nil {
		a.Host.RefreshTray()
	}

	if a.RT == nil || a.RT.Store == nil {
		if a.host.ForgetSessionScratchAsync != nil {
			a.host.ForgetSessionScratchAsync(ids...)
		}
		return
	}
	a.deleteSessionTreeAsync(id, ids, cleaned)
}

func (a *view) pruneHistorySession(deletedID string) {
	cleaned := make([]string, 0, len(a.History))
	newIdx := 0
	for i, id := range a.History {
		if id == deletedID {
			continue
		}
		if len(cleaned) > 0 && cleaned[len(cleaned)-1] == id {
			if i <= a.HistoryIdx {
				newIdx = len(cleaned) - 1
			}
			continue
		}
		cleaned = append(cleaned, id)
		if i <= a.HistoryIdx {
			newIdx = len(cleaned) - 1
		}
	}
	if len(cleaned) == 0 {
		cleaned = []string{""}
		newIdx = 0
	}
	a.History = cleaned
	a.HistoryIdx = min(max(0, newIdx), len(cleaned)-1)
}

func (a *view) historyStepTarget(delta int) (idx int, ok bool) {
	if delta == 0 {
		return 0, false
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for i := a.HistoryIdx + step; i >= 0 && i < len(a.History); i += step {
		id := a.History[i]
		if id == "" {
			return i, true
		}
		if _, exists := a.FindSession(id); exists {
			return i, true
		}
	}
	return 0, false
}

func (a *view) canStepHistory(delta int) bool {
	_, ok := a.historyStepTarget(delta)
	return ok
}
