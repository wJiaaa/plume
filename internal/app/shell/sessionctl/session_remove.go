// session_remove.go 在主线程统一收尾侧栏删除和存储清理，数据库写入时机由各入口决定。
package sessionctl

import (
	"strings"

	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext"
)

type deletedSessionMeta struct {
	owner string
	cwd   string
}

func (s *Controller) stashDeletedSnapshots(snaps []capext.DeletedSessionSnapshot) {
	if s == nil || len(snaps) == 0 {
		return
	}
	if s.pendingDeletedSnapshots == nil {
		s.pendingDeletedSnapshots = make(map[string]deletedSessionMeta, len(snaps))
	}
	for _, snap := range snaps {
		sid := strings.TrimSpace(snap.SessionID)
		if sid == "" {
			continue
		}
		cur := s.pendingDeletedSnapshots[sid]
		if owner := strings.TrimSpace(snap.Owner); owner != "" {
			cur.owner = owner
		}
		if cwd := strings.TrimSpace(snap.CWD); cwd != "" {
			cur.cwd = cwd
		}
		s.pendingDeletedSnapshots[sid] = cur
	}
}

func (s *Controller) capturePreDeleteMeta(ids []string) {
	if s == nil || s.App == nil || len(ids) == 0 {
		return
	}
	if s.pendingDeletedSnapshots == nil {
		s.pendingDeletedSnapshots = make(map[string]deletedSessionMeta, len(ids))
	}
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if id == "" || s.deletedSessionIDs[id] {
			continue
		}
		cur := s.pendingDeletedSnapshots[id]
		if sum, ok := s.App.FindSession(id); ok {
			if cur.owner == "" {
				cur.owner = strings.TrimSpace(sum.Owner)
			}
			if cur.cwd == "" {
				cur.cwd = strings.TrimSpace(sum.CWD)
			}
		}
		if cur.cwd == "" {
			cur.cwd = strings.TrimSpace(s.App.SessionCWD(id))
		}
		s.pendingDeletedSnapshots[id] = cur
	}
}

func (s *Controller) takeDeletedSnapshot(sessionID string) deletedSessionMeta {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" {
		return deletedSessionMeta{}
	}
	var snap deletedSessionMeta
	if s.pendingDeletedSnapshots != nil {
		snap = s.pendingDeletedSnapshots[sid]
		delete(s.pendingDeletedSnapshots, sid)
	}
	if s.App != nil {
		if sum, ok := s.App.FindSession(sid); ok {
			if snap.owner == "" {
				snap.owner = strings.TrimSpace(sum.Owner)
			}
			if snap.cwd == "" {
				snap.cwd = strings.TrimSpace(sum.CWD)
			}
		}
		if snap.cwd == "" {
			snap.cwd = strings.TrimSpace(s.App.SessionCWD(sid))
		}
	}
	return snap
}

// CleanupDeletedSessions 仅在删库成功后释放资源。settled 标记已结清协作运行态的磁盘子会话。
func (s *Controller) CleanupDeletedSessions(ids []string, settled map[string]bool) {
	if s == nil || s.App == nil {
		return
	}
	app := s.App
	if s.deletedSessionIDs == nil {
		s.deletedSessionIDs = make(map[string]bool)
	}
	// 在销毁视图与移除内存会话摘要前捕获删前可信归属与工作目录快照，避免异步消费时回查已删记录。
	s.capturePreDeleteMeta(ids)
	keepForkPermissionLocks(app, ids)
	removed := make(map[string]bool, len(ids))
	deduped := make([]string, 0, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" || s.deletedSessionIDs[id] {
			continue
		}
		s.deletedSessionIDs[id] = true
		removed[id] = true
		deduped = append(deduped, id)
		if view := app.Views[id]; view != nil {
			s.DisposeSessionView(view)
			app.DetachSessionView(id, view)
		} else {
			app.DismissApprovalsForSession(id)
			app.AgentRuntime.Workflow.CleanupSession(id, "")
		}
		if s.selectionWrites != nil {
			delete(s.selectionWrites, selectionKey{id: id, kind: selectionKindModel})
			delete(s.selectionWrites, selectionKey{id: id, kind: selectionKindEffort})
			delete(s.selectionWrites, selectionKey{id: id, kind: selectionKindServiceTier})
		}
		if !settled[id] && app.RT != nil {
			app.RT.OnSessionDeleted(id)
		}
		app.ClearNativeUIDiagnostics(id)
		app.HandleSplitSessionRemovalQuiet(id, false)
		app.ForgetSessionSignal(id)
		sidebarsess.ClearLocalSessionUI(app, s.SidebarSess, id)
		s.OnSessionArchivedOrDeleted(id, true, false)
		if s.pendingDeletedSnapshots != nil {
			delete(s.pendingDeletedSnapshots, strings.TrimSpace(id))
		}
	}
	if len(removed) == 0 {
		return
	}
	sidebarproj.ClearMutationGens(s.SidebarProj, deduped)
	for id := range removed {
		app.DiscardSessionDraft(id)
		if _, hadHint := app.AgentRuntime.MemoryPreview.SessionHint(id); hadHint {
			app.AgentRuntime.MemoryPreview.DismissSessionHint(id)
		}
	}
	sidebarsess.RemoveDeletedSessions(app, s.SidebarSess, deduped, removed)
	if removed[app.CurrentID] {
		app.PushHistory("")
		s.ResetActiveSession()
	} else {
		app.SyncStageNav()
	}
	app.SyncKeepAwake()
	app.SyncAnyRunning()
	sb := app.SidebarSignals()
	sb.BumpSessions()
	sb.BumpMenus()
}

func keepForkPermissionLocks(app *state.App, ids []string) {
	doomed := make(map[string]bool, len(ids))
	for _, id := range ids {
		doomed[id] = true
	}
	sessionops.KeepPermissionLocksOnDelete(app, doomed)
}

// ApplyPluginSessionWrite 在主线程结清插件已提交的生命周期操作，再重读以淘汰在途旧列表。
func (s *Controller) ApplyPluginSessionWrite(change capext.SessionWrite) {
	if change.Created != nil && !s.deletedSessionIDs[change.Created.ID] {
		s.App.InsertSessionSummary(*change.Created, 0)
	}
	if u := change.Updated; u != nil && !s.deletedSessionIDs[u.ID] {
		s.App.PatchSessionSummary(u.ID, func(cur *session.Summary) {
			cur.Title = u.Title
			cur.PeerInbound = u.PeerInbound
		})
		if s.OnSessionPeerInboundChanged != nil {
			s.OnSessionPeerInboundChanged(u.ID)
		}
	}
	if change.Archive != nil && !s.deletedSessionIDs[change.Archive.ID] {
		sidebarsess.ApplyCommittedArchive(s.App, s.SidebarSess, *change.Archive)
	}
	if ids := change.DeletedIDs; len(ids) > 0 {
		s.stashDeletedSnapshots(change.DeletedSnapshots)
		s.CleanupDeletedSessions(ids, nil)
		if h := s.SidebarSess; h != nil {
			if h.ForgetSessionScratchAsync != nil {
				h.ForgetSessionScratchAsync(ids...)
			}
			if h.GarbageCollectMediaAsync != nil {
				h.GarbageCollectMediaAsync()
			}
		}
	}
	s.ReloadSessions()
}

// ResetActiveSession 将已归档或删除的当前会话切回新对话，不再保存刚离开的窗格草稿。
func (s *Controller) ResetActiveSession() {
	app := s.App
	// 阶段 1：静默清空激活窗格会话、提交空白会话并切换面板作用域。
	prevID := app.CurrentID
	active := app.Composer.Panes.Active()
	bumpEpoch := false
	if active != nil && (active.SessionID == prevID || (prevID != "" && active.SessionID == "")) {
		active.SessionID = ""
		bumpEpoch = true
	}
	app.CommitActiveSession("")
	if s.ActivatePanelScope != nil {
		s.ActivatePanelScope("")
	}
	// 阶段 2：单次原子提交 StageNavSnapshot。
	app.SyncStageNav()
	// 阶段 3：后置会话轮次、几何同步、面板帧与草稿/工作区恢复。
	if bumpEpoch {
		active.BumpSessionEpoch()
	}
	if s.SyncStageGeometry != nil {
		s.SyncStageGeometry()
	}
	app.PanelSignals().BumpFrame()
	app.Composer.WelcomeShown++
	s.RestoreDraft()
	sidebarproj.OnWorkspaceChanged(app, s.SidebarProj)
	app.SyncSessionModelAndEffortOnSwitch()
}
