// wire.go 在壳层装配全部垂直业务域的显式 Host 结构体、OverlayBuilders、turnhost.Host 与 builtin.Host。
package shell

import (
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskupdater "plume/internal/app/desktop/updater"
	deskwin "plume/internal/app/desktop/windows"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	panelskinstudio "plume/internal/app/panel/skinstudio"
	panelterminal "plume/internal/app/panel/terminal"
	setdialog "plume/internal/app/settings/dialog"
	setmodels "plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	setstorage "plume/internal/app/settings/storage"
	shellbuiltin "plume/internal/app/shell/builtin"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func bind0(s *state.App, fn func(*state.App)) func()             { return func() { fn(s) } }
func bind0R[R any](s *state.App, fn func(*state.App) R) func() R { return func() R { return fn(s) } }
func bind0R3[R1, R2, R3 any](s *state.App, fn func(*state.App) (R1, R2, R3)) func() (R1, R2, R3) {
	return func() (R1, R2, R3) { return fn(s) }
}
func bind1[A any](s *state.App, fn func(*state.App, A)) func(A) { return func(x A) { fn(s, x) } }
func bind1R[A, R any](s *state.App, fn func(*state.App, A) R) func(A) R {
	return func(x A) R { return fn(s, x) }
}
func bind2H[H, A, B any](s *state.App, h *H, fn func(*state.App, *H, A, B)) func(A, B) {
	return func(a A, b B) { fn(s, h, a, b) }
}
func bind2[A, B any](s *state.App, fn func(*state.App, A, B)) func(A, B) {
	return func(x A, y B) { fn(s, x, y) }
}
func bind2R[A, B, R any](s *state.App, fn func(*state.App, A, B) R) func(A, B) R {
	return func(x A, y B) R { return fn(s, x, y) }
}
func bind2R2[A, B, R1, R2 any](s *state.App, fn func(*state.App, A, B) (R1, R2)) func(A, B) (R1, R2) {
	return func(x A, y B) (R1, R2) { return fn(s, x, y) }
}
func bind3[A, B, C any](s *state.App, fn func(*state.App, A, B, C)) func(A, B, C) {
	return func(x A, y B, z C) { fn(s, x, y, z) }
}
func bind4[A, B, C, D any](s *state.App, fn func(*state.App, A, B, C, D)) func(A, B, C, D) {
	return func(x A, y B, z C, w D) { fn(s, x, y, z, w) }
}
func bindVar1[A any](s *state.App, fn func(*state.App, ...A)) func(...A) {
	return func(xs ...A) { fn(s, xs...) }
}

// wireHosts 按固定顺序一次性装配全部垂直域 Host、浮层构建器与运行时宿主回调。
func (a *app) wireHosts() {
	s := &a.App
	a.wireSettingsHosts()
	a.wirePanelHosts()
	a.wireSidebarHosts()
	a.sessions.SyncOpenPanels = func(force bool) { panelframe.SyncOpenPanelsWorkspace(s, &a.panels.frame, force) }
	a.wireDesktopHosts()
	a.wireChatHosts()
	a.wireRuntimeHosts()
	a.overlayBuilders = deskoverlays.OverlayBuilders{
		BuildSidebarDrawer:                   bindOverlay3(s, &a.sidebar.rail, sidebarrail.BuildSidebarDrawer),
		BuildSessionMenu:                     bindOverlay2(s, &a.sidebar.sessions, sidebarsess.BuildSessionMenu),
		BuildProjectMenu:                     bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildProjectMenu),
		BuildProjectSortMenu:                 bindOverlay2(s, &a.sidebar.sessions, sidebarsess.BuildProjectSortMenu),
		BuildProjectPickerPopover:            bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildProjectPickerPopover),
		BuildBranchMenuPopover:               bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildBranchMenuPopover),
		BuildPermissionMenu:                  bindOverlay2(s, &a.chat.tools, chattools.BuildPermissionMenu),
		BuildComposerAutocompletePopover:     bindOverlay2(s, &a.chat.composer, chatcomposer.BuildComposerAutocompletePopover),
		BuildThinkingMenu:                    bindOverlay2(s, &a.chat.running, chatrun.BuildThinkingMenu),
		BuildPanelAddMenu:                    bindOverlay2(s, &a.panels.frame, panelframe.BuildPanelAddMenu),
		BuildModelMenu:                       bindOverlay2(s, &a.chat.modelmenu, chatmodelmenu.BuildModelMenu),
		BuildDiagnosticsOverlays:             bindOverlay2(s, &a.panels.frame, panelframe.BuildDiagnosticsOverlays),
		BuildEnvCommitDialogOverlay:          bindOverlay2(s, &a.panels.git, panelgit.BuildEnvCommitDialogOverlay),
		BuildSettingsOverlay:                 bindOverlay2(s, &a.settings.dialog, setdialog.BuildSettingsOverlay),
		BuildSettingsModelsOverlays:          bindOverlay2(s, &a.settings.models, setmodels.BuildSettingsModelsOverlays),
		BuildCommandsSettingsOverlays:        bindOverlay2(s, &a.settings.dialog, setdialog.BuildCommandsSettingsOverlays),
		BuildPersonalizationSettingsOverlays: bind2(s, setdialog.BuildPersonalizationSettingsOverlays),
		BuildScriptsSettingsOverlays:         bind2(s, setdialog.BuildScriptsSettingsOverlays),
		BuildSettingsExtOverlays:             bindOverlay2(s, &a.settings.dialog, setdialog.BuildSettingsExtOverlays),
		BuildExtensionsOverlays:              bindOverlay2(s, &a.turnHost, turnhost.BuildExtensionsOverlays),
		IsUpdateDialogOpen:                   bind0R(s, deskupdater.IsUpdateDialogOpen),
		BuildUpdateDialog:                    func(c *ui.Context, p theme.Palette) { deskupdater.BuildUpdateDialog(s, c, p) },
		BuildSessionRenameDialog:             bind2(s, sidebarsess.BuildSessionRenameDialog),
		BuildSessionDeleteDialog:             bindOverlay2(s, &a.sidebar.sessions, sidebarsess.BuildSessionDeleteDialog),
		BuildProjectFoldersDialog:            bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildProjectFoldersDialog),
		BuildProjectRemoveDialog:             bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildProjectRemoveDialog),
		BuildProjectCreateDialog:             bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildProjectCreateDialog),
		BuildFullAccessConfirmDialog:         bindOverlay2(s, &a.chat.tools, chattools.BuildFullAccessConfirmDialog),
		BuildStorageAndArchiveConfirmDialogs: bindOverlay2(s, &a.settings.storage, setstorage.BuildStorageAndArchiveConfirmDialogs),
		BuildTerminalCloseConfirmDialog:      bindOverlay2(s, &a.panels.terminal, panelterminal.BuildTerminalCloseConfirmDialog),
		BuildTerminalRenameDialog:            bindOverlay2(s, &a.panels.terminal, panelterminal.BuildTerminalRenameDialog),
		BuildFilesConfirmDialogs:             bindOverlay2(s, &a.panels.files, panelfiles.BuildFilesConfirmDialogs),
		BuildFileCandidatesPopover:           bindOverlay2(s, &a.chat.filelink, chatfilelink.BuildFileCandidatesPopover),
		BuildModelSwitchConfirmDialog:        bindOverlay2(s, &a.chat.modelmenu, chatmodelmenu.BuildModelSwitchConfirmDialog),
		BuildSkinStudioDialogs:               bindOverlay2(s, &a.panels.skinstudio, panelskinstudio.BuildSkinStudioDialogs),
		BuildSidebarHoverCard:                bindOverlay3(s, &a.sidebar.sessions, sidebarsess.BuildSidebarHoverCard),
		BuildSidebarCarriedPill:              bind2(s, sidebarproj.BuildSidebarCarriedPill),
	}
}

func (a *app) wireRuntimeHosts() {
	s := &a.App
	a.turnHost = turnhost.Host{
		FileLink:                     &a.chat.filelink,
		ModelMenu:                    &a.chat.modelmenu,
		ApplyCompactionProgress:      chattranscript.ApplyCompactionProgressToView,
		CreateTurnModel:              bind1R(s, setproviders.CreateTurnModel),
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		OpenPlanPanel: func(c *ui.Context, sid, reqID, title, filePath, md string) {
			panelplan.OpenPlanPanel(s, &a.panels.plan, c, sid, reqID, title, filePath, md)
		},
		OpenSession: a.sessions.OpenSession,
		RebindFilesPanel: func(st *state.FilesPanelState, cwd string, extra []string, force bool) {
			panelfiles.RebindFilesPanel(s, &a.panels.files, st, cwd, extra, force)
		},
		RefreshGitPanel:               func(st *state.GitPanelState) { panelgit.RefreshGitPanel(s, &a.panels.git, st) },
		RefreshPreviewIfChanged:       func(st *state.PreviewPanelState) { panelpreview.RefreshPreviewIfChanged(s, &a.panels.preview, st) },
		SendMessageToViewWithDelivery: a.turns.SendMessageToViewWithDelivery,
		SyncOpenPanelsWorkspace:       a.sidebar.projects.SyncOpenPanelsWorkspace,
	}
	a.builtinHost = shellbuiltin.Host{
		ChildChat:                    &a.chat.transcript,
		ContinueSession:              func(sid string) { sessionops.ContinueSession(s, &a.chat.modelmenu, sid, a.turns.StartTurn) },
		HasPendingApprovalForSession: bind1R(s, chattools.HasPendingApprovalForSession),
		ModelForSession: func(sid string) (state.ComposerModel, bool) {
			return chatmodelmenu.ModelForSession(s, &a.chat.modelmenu, sid)
		},
		OnWorkspaceChanged:                 func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
		OpenFilePreview:                    func(c *ui.Context, path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, c, path) },
		OpenSession:                        a.sessions.OpenSession,
		OpenSessionWindow:                  func(sid string) { deskwin.OpenSessionWindow(s, &a.desktop.windows, sid) },
		PushDraftToSessionWindow:           bind2(s, deskwin.PushDraftToSessionWindow),
		RemoveQueueItem:                    a.turns.RemoveQueueItem,
		RestoreDraft:                       a.sessions.RestoreDraft,
		RestoreSessionPanelState:           func(sid string) { deskwin.RestoreSessionPanelState(s, &a.desktop.windows, sid) },
		RunWorktreeInit:                    bind2R2(s, turnhost.RunWorktreeInitForSession),
		SendMessageToViewWithDelivery:      a.turns.SendMessageToViewWithDelivery,
		SendQueueItemNow:                   a.turns.SendQueueItemNow,
		SessionTitleByID:                   a.sessions.SessionTitleByID,
		SetSessionActivity:                 bind2(s, sidebarsess.SetSessionActivity),
		SetSessionArchived:                 func(id string, archived bool) { sidebarsess.SetSessionArchived(s, &a.sidebar.sessions, id, archived) },
		ShowSession:                        a.sessions.ShowSession,
		StartTurn:                          a.turns.StartTurn,
		StopSession:                        a.turns.StopSession,
		SubmitComposer:                     a.turns.SubmitComposer,
		SyncCurrentSessionPanelPersistence: bind0(s, deskwin.SyncCurrentSessionPanelPersistence),
		SyncOpenPanelsWorkspace:            a.sidebar.projects.SyncOpenPanelsWorkspace,
		SyncSessionModelAndEffortOnSwitch:  func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) },
		TogglePanelKindShortcut: func(c *ui.Context, kind state.PanelTabKind) {
			panelframe.TogglePanelKindShortcut(s, &a.panels.frame, c, kind)
		},
	}
}
