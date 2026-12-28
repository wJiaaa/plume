// wire_sidebar.go 在壳层装配侧栏垂直业务域（sessions/projects/rail）的局部 Host 结构体。
package shell

import (
	chatcomposer "plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelfiles "plume/internal/app/panel/files"
	panelgit "plume/internal/app/panel/git"
	setdialog "plume/internal/app/settings/dialog"
	setsessioncards "plume/internal/app/settings/dialog/sessioncards"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/sidebar/rail/sessioncards"
	sidebarsess "plume/internal/app/sidebar/sessions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
)

func (a *app) wireSidebarHosts() {
	s := &a.App
	syncOpenPanels := a.turns.MakeSyncOpenPanelsWithBarrier(a.panelCtrl.SyncOpenPanelsWorkspace, a.sessions.NotifyBranchWorkspaceMutated)
	a.sidebar.sessions = sidebarsess.Host{
		AllDisplayProviders:          bind0R(s, setproviders.AllDisplayProviders),
		CleanupDeletedSessions:       a.sessions.CleanupDeletedSessions,
		ExportSessionDiagnostic:      a.sessions.ExportSessionDiagnostic,
		ExportSessionMarkdown:        a.sessions.ExportSessionMarkdown,
		ExportSessionSQLite:          a.sessions.ExportSessionSQLite,
		ForgetSessionScratchAsync:    bindVar1(s, sessionops.ForgetSessionScratchAsync),
		GarbageCollectMediaAsync:     bind0(s, deskmedia.GarbageCollectMediaAsync),
		HasAnyOverlayOpen:            a.watchAnyOverlayOpen,
		HasPendingApprovalForSession: bind1R(s, chattools.HasPendingApprovalForSession),
		MoveSessionToProject:         func(sid, pid string) { sidebarproj.MoveSessionToProject(s, &a.sidebar.projects, sid, pid) },
		OnSessionArchivedOrDeleted:   a.sessions.OnSessionArchivedOrDeleted,
		PublishSessionLifecycle:      a.sessions.PublishSidebarSessionLifecycle,
		SidebarMenuItems: func(req stateplugins.SidebarSessionReq, m locales.Messages) []stateplugins.SidebarMenuItem {
			return a.extUI.SessionMenuItems(req, m)
		},
		OpenSessionWindow: func(sid string) {
			a.recordSessionCardViewed(sid)
			deskwin.OpenSessionWindow(s, &a.desktop.windows, sid)
		},
		OpenSplitSession: func(sid string) {
			if a.stage != nil && a.stage.OpenSplit(sid) {
				a.recordSessionCardViewed(sid)
			}
		},
		ReloadSessions:           a.sessions.ReloadSessions,
		ResetActiveSession:       a.sessions.ResetActiveSession,
		SetAllProjectsCollapsed:  bind1(s, sidebarproj.SetAllProjectsCollapsed),
		SetGlobalProjectSortMode: bind1(s, sidebarproj.SetGlobalProjectSortMode),
		Worktree:                 a.worktreeCoord,
	}
	a.sidebar.projects = sidebarproj.Host{
		Sessions:       &a.sidebar.sessions,
		SessionActions: a.sessions,
		Worktree:       a.worktreeCoord,
		BuildWorktreeComposerBar: func(sid, paneID, windowID string) {
			if a.extUI != nil {
				a.extUI.BuildComposerChips(sid, paneID, windowID)
			}
		},
		ApplyWorktreeDiffComments:    a.turns.ApplyWorktreeDiffComments,
		IsWorktreeSessionRunning:     a.sessions.IsWorktreeSessionRunning,
		OnWorktreeMutated:            a.sessions.OnWorktreeMutated,
		RevealWorktree:               func(sid string) error { return a.sessions.RevealWorktreePath(sid, false) },
		SessionHasWorktree:           a.worktreeCoord.HasActiveWorktree,
		WorktreePickForProject:       a.worktreeCoord.PickForProject,
		SetWorktreePickForProject:    a.worktreeCoord.SetPickForProject,
		IsPluginEnabled:              a.actions.IsPluginEnabled,
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		NotifyPopoutWindows:          a.notifyPopoutWindows,
		OpenFilesPanelFor:            func(cwd string, extra []string) { panelfiles.OpenFilesPanelFor(s, &a.panels.files, cwd, extra) },
		OpenGitPanel: func(cwd string) {
			if cwd != "" {
				panelgit.OpenGitPanelFor(s, &a.panels.git, cwd)
				return
			}
			panelgit.OpenGitPanel(s, &a.panels.git)
		},
		SyncOpenPanelsWorkspace:     syncOpenPanels,
		OnWorkspaceMutated:          a.sessions.NotifyWorkspaceMutated,
		OnSessionWorkspaceCommitted: a.sessions.PublishSessionWorkspaceChanged,
	}
	a.sidebar.rail = sidebarrail.Host{
		Projects:                      &a.sidebar.projects,
		Sessions:                      &a.sidebar.sessions,
		PluginSlotsHost:               a.sidebarRailPluginSlots(),
		HasModalBackdropOpen:          a.watchModalBackdropOpen,
		IsSessionHighlightedInSidebar: bind1R(s, deskwin.IsSessionHighlightedInSidebar),
		OpenPluginSettings:            bind1H(s, &a.settings.dialog, setdialog.OpenPluginSettings),
		OpenSession:                   a.sessions.OpenSession,
		SessionCardDecoration: func(sessionID string, showTimer, clearDoneOnView bool) sessioncards.Decoration {
			if !a.Prefs.PluginEnabled(setsessioncards.PluginID, true) {
				return sessioncards.Decoration{}
			}
			return a.sessionCards.DecorationFor(sessionID, showTimer, clearDoneOnView)
		},
		Worktree:                a.worktreeCoord,
		SessionWorktreeMark:     a.worktreeCoord.SessionMark,
		StepHistory:             a.sessions.StepHistory,
		ToggleCmdK:              bind0(s, deskoverlays.ToggleCmdK),
		ToggleSidebarClean:      bind0(s, deskbridge.ToggleSidebarClean),
		UnreadNotificationCount: func() int { return deskoverlays.UnreadNotificationCount(s, &a.desktop.overlays) },
	}
}
