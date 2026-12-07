// wire.go 在壳层装配全部垂直业务域的显式 Host 结构体、OverlayBuilders、turnhost.Host 与 builtin.Host。
package shell

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskannotate "plume/internal/app/desktop/annotate"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskonboarding "plume/internal/app/desktop/onboarding"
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
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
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
func bind1R2[A, R1, R2 any](s *state.App, fn func(*state.App, A) (R1, R2)) func(A) (R1, R2) {
	return func(x A) (R1, R2) { return fn(s, x) }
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
	a.sessions.OnSessionChanged = a.onActiveSessionChanged
	a.wireDesktopHosts()
	a.wireChatHosts()
	a.wireRuntimeHosts()
	a.buildBackdropLayer = func(c *ui.Context, p theme.Palette, scope string) {
		panelskinstudio.BuildBackdropLayer(s, &a.panels.skinstudio, c, p, scope)
	}
	a.overlayBuilders = deskoverlays.OverlayBuilders{
		BuildSidebarDrawer:                   bindOverlay3(s, &a.sidebar.rail, sidebarrail.BuildSidebarDrawer),
		BuildSidebarShortcutsPicker:          bindOverlay2(s, &a.sidebar.rail, sidebarrail.BuildSidebarShortcutsPicker),
		BuildSessionMenu:                     bindOverlay2(s, &a.sidebar.sessions, sidebarsess.BuildSessionMenu),
		BuildProjectMenu:                     bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildProjectMenu),
		BuildProjectSortMenu:                 bindOverlay2(s, &a.sidebar.sessions, sidebarsess.BuildProjectSortMenu),
		BuildProjectPickerPopover:            bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildProjectPickerPopover),
		BuildBranchMenuPopover:               bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildBranchMenuPopover),
		BuildPermissionMenu:                  bindOverlay2(s, &a.chat.tools, chattools.BuildPermissionMenu),
		BuildComposerAutocompletePopover:     bindOverlay2(s, &a.chat.composer, chatcomposer.BuildComposerAutocompletePopover),
		BuildThinkingMenu:                    bindOverlay2(s, &a.chat.running, chatrun.BuildThinkingMenu),
		BuildPanelAddMenu:                    bindOverlay2(s, &a.panels.frame, panelframe.BuildPanelAddMenu),
		BuildStartPaneOverlays:               bindOverlay2(s, &a.panels.frame, panelframe.BuildStartPaneOverlays),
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
		BuildUpdateDialog:                    bindOverlay2(s, &a.desktop.updater, deskupdater.BuildUpdateDialog),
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
		BuildSkinStudioQuickPopover:          bindOverlay2(s, &a.panels.skinstudio, panelskinstudio.BuildSkinStudioQuickPopover),
		BuildRailMeterPopover:                bindOverlay2(s, &a.sidebar.rail, sidebarrail.BuildRailMeterPopover),
		BuildSkinStudioOverlay:               bindOverlay2(s, &a.panels.skinstudio, panelskinstudio.BuildSkinStudioOverlay),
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
		OpenMemoryDocumentPreview: func(c *ui.Context, sessionID, docID, name string, raw []byte) error {
			return panelpreview.OpenMemoryDocumentPreview(s, &a.panels.preview, c, sessionID, docID, name, raw)
		},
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
		ApproveLocalTrust:             a.approveLocalTrust,
		RevokeLocalTrust:              a.revokeLocalTrust,
		RefreshPlugins:                a.refreshPlugins,
		InspectLocalDir:               a.inspectLocalPluginDir,
		PluginDetailMeta:              a.pluginDetailMeta,
		InstalledPluginMeta:           a.installedPluginMetaMap,
		OnPluginUninstalled:           a.onPluginUninstalled,
		OnAssistantDelta:              a.onAssistantDelta,
		ClaimSteward:                  func(pluginID string) error { return a.claimStewardFn(pluginID) },
		StopSteward:                   func() { a.stopStewardFn() },
		OpenPluginSettings:            bind1(s, setdialog.OpenPluginSettings),
	}
	a.builtinHost = shellbuiltin.Host{
		AllDisplayProviders:          bind0R(s, setproviders.AllDisplayProviders),
		ApplyComposerDraft:           a.applyComposerDraft,
		AttachFilePaths:              a.sessions.AttachFilePaths,
		ChildChat:                    &a.chat.transcript,
		ContinueSession:              func(sid string) { sessionops.ContinueSession(s, &a.chat.modelmenu, sid, a.turns.StartTurn) },
		CopyImageToClipboard:         bind2R(s, deskmedia.CopyMediaImageToClipboard),
		HasAnyWindowFocused:          a.hasAnyWindowFocused,
		HasAnnotateOpen:              func() bool { return deskannotate.HasOpen(&a.desktop.annotate) },
		HasPendingApprovalForSession: bind1R(s, chattools.HasPendingApprovalForSession),
		MainWindow:                   func() *mygo.Window { return a.mainWin.Load() },
		MediaBitmapState:             bind1R2(s, deskmedia.MediaBitmapState),
		MediaThumbBitmapState:        bind2R2(s, deskmedia.MediaThumbBitmapState),
		ModelForSession: func(sid string) (state.ComposerModel, bool) {
			return chatmodelmenu.ModelForSession(s, &a.chat.modelmenu, sid)
		},
		NewChatInProject:    func(pid string) { sidebarproj.NewChatInProject(s, &a.sidebar.projects, pid) },
		NotifyPopoutWindows: bind0(s, deskwin.NotifyPopoutWindows),
		OnWorkspaceChanged:  func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
		OpenAnnotateWithCallback: func(srcPath, sessionID string, onAttach func(rawPNG []byte)) {
			deskannotate.OpenWithCallback(s, &a.desktop.annotate, srcPath, sessionID, onAttach)
		},
		OpenExternal:                       a.defaultOpenExternalURL,
		OpenFilePreview:                    func(c *ui.Context, path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, c, path) },
		OpenSession:                        a.sessions.OpenSession,
		OpenSessionWindow:                  func(sid string) { deskwin.OpenSessionWindow(s, &a.desktop.windows, sid) },
		OpenURL:                            a.openURL,
		PlumeEditorTheme:                   bind2R(s, chatmd.PlumeEditorTheme),
		PumpIdleQueueHead:                  a.turns.PumpIdleQueueHead,
		PushDraftToSessionWindow:           bind2(s, deskwin.PushDraftToSessionWindow),
		RefreshGitStatusFor:                bind2(s, sidebarproj.RefreshGitStatusFor),
		RemoveQueueItem:                    a.turns.RemoveQueueItem,
		ReplaceSessionSummary:              bind1(s, sidebarsess.ReplaceSessionSummary),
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
	a.turns.PrepareSessionWorktreeBeforeSend = func(sid, pid, cwd string) (string, error) {
		return shellbuiltin.PrepareSessionWorktreeBeforeSend(s, sid, pid, cwd)
	}
	a.turns.RestoreSessionWorktreeIfNeeded = func(sid string) (string, error) {
		return shellbuiltin.RestoreSessionWorktreeIfNeeded(s, sid)
	}
}

func (a *app) wireDesktopHosts() {
	s := &a.App
	a.desktop.annotate = deskannotate.Host{
		ApplyComposerDraft: a.applyComposerDraft,
	}
	a.desktop.onboarding = deskonboarding.Host{
		SetGlobalShortcutsSuspended: func(suspended bool) {
			if a.screenHost != nil {
				a.screenHost.SetShortcutsSuspended(suspended)
			}
		},
		BuildWindowsCaptionButtons: func(c *ui.Context, p theme.Palette, h float32) {
			deskbridge.BuildWindowsCaptionButtons(s, &a.desktop.bridge, c, p, h)
		},
	}
	a.desktop.updater = deskupdater.Host{
		ResolvedThemePalette: func(c *ui.Context) theme.Palette {
			return panelskinstudio.ResolvedThemePalette(s, &a.panels.skinstudio, c)
		},
	}
	a.desktop.bridge = deskbridge.Host{
		AttachFilePaths:          a.sessions.AttachFilePaths,
		AttachFilePathsFor:       a.sessions.AttachFilePathsFor,
		CloseAllSessionTerminals: func() { deskwin.CloseAllSessionTerminals(s, &a.desktop.windows) },
		HandleFilesDropCopy: func(st *state.FilesPanelState, paths []string) bool {
			return panelfiles.HandleFilesDropCopy(s, &a.panels.files, st, paths)
		},
		HasDiagnosticsModalOpen:    bind0R(s, panelframe.HasDiagnosticsModalOpen),
		HasExtensionsModalOpen:     bind0R(s, turnhost.HasExtensionsModalOpen),
		HasFocusedPopoutWindow:     bind0R(s, deskwin.HasFocusedPopoutWindow),
		HasMainGitDialog:           bind0R(s, panelgit.HasMainGitDialog),
		HasSettingsChildOverlay:    func() bool { return setdialog.HasSettingsChildOverlay(s, &a.settings.dialog) },
		HasSettingsCommandsOverlay: bind0R(s, setdialog.HasSettingsCommandsOverlay),
		HasSkinStudioDialog:        bind0R(s, panelskinstudio.HasSkinStudioDialog),
		IsOpenAtLogin:              bind0R(s, deskupdater.IsOpenAtLogin),
		NotifyPopoutWindows:        bind0(s, deskwin.NotifyPopoutWindows),
		OnMainWindowFocused:        a.onMainWindowFocused,
		OpenAboutAndCheckUpdates:   bind0(s, deskupdater.OpenAboutAndCheckUpdates),
		OpenSession:                a.sessions.OpenSession,
		QuoteTerminalPaths: func(tab *state.PanelTab, paths []string) string {
			return panelterminal.QuotePathsForShellKind(paths, panelterminal.DetectTabShellKind(tab))
		},
		SaveCurrentSessionPanelState: bind0(s, deskwin.SaveCurrentSessionPanelState),
		StartAutoUpdateLoop:          bind1(s, deskupdater.StartAutoUpdateLoop),
		ToggleOpenAtLogin:            bind1(s, deskupdater.ToggleOpenAtLogin),
		TogglePanelKindShortcut: func(c *ui.Context, kind state.PanelTabKind) {
			panelframe.TogglePanelKindShortcut(s, &a.panels.frame, c, kind)
		},
	}
	a.desktop.overlays = deskoverlays.Host{
		Annotate:                    &a.desktop.annotate,
		Builders:                    &a.overlayBuilders,
		AddProjectFromDialog:        func() { sidebarproj.AddProjectFromDialog(s, &a.sidebar.projects) },
		ChooseSkinStudioSystemTheme: func(src mygo.ThemeSource) { panelskinstudio.ChooseSkinStudioSystemTheme(s, &a.panels.skinstudio, src) },
		ConfirmRevertMessage:        func(c *ui.Context) { sessionops.ConfirmRevertMessage(s, c) },
		ContextUsageForSession: func(sid string) (state.ContextUsageInfo, bool) {
			return chatcomposer.ContextUsageForSession(s, &a.chat.composer, sid)
		},
		CurrentContextUsage:       func() (state.ContextUsageInfo, bool) { return chatcomposer.CurrentContextUsage(s, &a.chat.composer) },
		DeleteAllArchivedSessions: func() { setstorage.DeleteAllArchivedSessions(s, &a.settings.storage) },
		ExecuteDeliveryUndo:       func(c *ui.Context) { turnhost.ExecuteDeliveryUndo(s, &a.turnHost, c) },
		ExecuteRevertWithFiles: func(c *ui.Context, undoFiles bool) {
			turnhost.ExecuteRevertWithFiles(s, &a.turnHost, c, undoFiles, a.turns.StartTurn)
		},
		HasActiveStudioSkin:          func() bool { _, ok := panelskinstudio.ActiveStudioSkin(s); return ok },
		HasPendingApprovalForSession: bind1R(s, chattools.HasPendingApprovalForSession),
		IsSessionVisible:             bind1R(s, deskwin.IsSessionVisible),
		NewChatInProject:             func(pid string) { sidebarproj.NewChatInProject(s, &a.sidebar.projects, pid) },
		NotifyPopoutWindows:          bind0(s, deskwin.NotifyPopoutWindows),
		OpenFilePreview:              func(c *ui.Context, p string) { panelpreview.OpenFilePreview(s, &a.panels.preview, c, p) },
		OpenFilesPanel:               func(c *ui.Context) { panelfiles.OpenFilesPanel(s, &a.panels.files, c) },
		OpenGitPanel:                 func(c *ui.Context) { panelgit.OpenGitPanel(s, &a.panels.git, c) },
		OpenLightboxAnnotate: func(srcPath string, fromBubble bool, sessionID string) {
			deskannotate.Open(s, &a.desktop.annotate, srcPath, fromBubble, sessionID)
		},
		OpenMemoryFilePreview: bind2(s, turnhost.OpenMemoryFilePreview),
		OpenPlanPanel: func(c *ui.Context, sid, reqID, title, filePath, md string) {
			panelplan.OpenPlanPanel(s, &a.panels.plan, c, sid, reqID, title, filePath, md)
		},
		OpenScriptEditor:           bind2(s, setdialog.OpenScriptEditor),
		OpenScriptsSettings:        bind1(s, setdialog.OpenScriptsSettings),
		OpenSession:                a.sessions.OpenSession,
		OpenSkinStudio:             func(c *ui.Context) { panelskinstudio.OpenSkinStudio(s, &a.panels.skinstudio, c) },
		OpenTasksPanel:             func(c *ui.Context, id string) { panelframe.OpenTasksPanel(s, &a.panels.frame, c, id) },
		OpenTracePanel:             func(c *ui.Context, sid string) { panelframe.OpenTracePanel(s, &a.panels.frame, c, sid) },
		OpenURL:                    a.openURL,
		PopulateEnvironmentGitHost: bind2H(s, &a.panels.git, panelgit.PopulateEnvironmentGitHost),
		ProjectNameForSession:      bind1R(s, sidebarsess.ProjectNameForSession),
		RetryLastTurn:              func() { sessionops.RetryLastTurnFor(s, &a.chat.modelmenu, s.CurrentID, a.turns.TruncateAndRunTurn) },
		RetryLastTurnFor:           func(sid string) { sessionops.RetryLastTurnFor(s, &a.chat.modelmenu, sid, a.turns.TruncateAndRunTurn) },
		RevealProjectScript:        bind2(s, turnhost.RevealProjectScript),
		RunProjectScript: func(c *ui.Context, sid, projectID, cwd, scriptID string) {
			turnhost.RunProjectScript(s, c, sid, projectID, cwd, scriptID)
		},
		SetSessionArchived: func(id string, archived bool) { sidebarsess.SetSessionArchived(s, &a.sidebar.sessions, id, archived) },
		SetSessionPinned:   func(id string, pinned bool) { sidebarsess.SetSessionPinned(s, &a.sidebar.sessions, id, pinned) },
		StopProjectScript:  bind2(s, turnhost.StopProjectScript),
		TogglePanelKindShortcut: func(c *ui.Context, kind state.PanelTabKind) {
			panelframe.TogglePanelKindShortcut(s, &a.panels.frame, c, kind)
		},
		TriggerEndpointDiscovery: bind1(s, panelframe.TriggerEndpointDiscoveryForSession),
	}
	a.desktop.windows = deskwin.Host{
		Bridge:                      &a.desktop.bridge,
		Overlays:                    &a.desktop.overlays,
		ActiveSkinOverride:          bind0R(s, panelskinstudio.ActiveSkinOverride),
		ApplySessionProjectForClear: bind1(s, chatcomposer.ApplySessionProjectForClear),
		BuildBackdropLayer:          a.renderBackdropLayer,
		BuildChatPaneFor: func(c *ui.Context, p theme.Palette, cp *pane.ChatPane) {
			chattranscript.BuildChatPaneFor(s, &a.chat.transcript, c, p, cp)
		},
		BuildChatTitleControlFor: a.sessions.BuildChatTitleControlForPane,
		BuildComposerFor: func(c *ui.Context, p theme.Palette, cp *pane.ChatPane) {
			chatcomposer.BuildComposerFor(s, &a.chat.composer, c, p, cp)
		},
		BuildSinglePanelTabContent: func(c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenW float32) {
			panelframe.BuildSinglePanelTabContent(s, &a.panels.frame, c, tab, p, frozenW)
		},
		CleanupPanelTab:          bind1(s, panelframe.CleanupPanelTab),
		ClearComposerDraft:       func(fn func(string)) { chatcomposer.ClearComposerDraft(s, &a.chat.composer, fn) },
		DisposeSessionView:       a.sessions.DisposeSessionView,
		EffectiveDarkTarget:      func(c *ui.Context) bool { return panelskinstudio.EffectiveDarkTarget(s, &a.panels.skinstudio, c) },
		ExecuteCompactForSession: a.turns.ExecuteCompactForSession,
		ExpandComposerForSessionAsync: func(sid, raw string, onDone func(string, commands.Delivery, string)) (string, commands.Delivery, string, bool) {
			return chatcomposer.ExpandComposerForSessionAsync(s, sid, raw, onDone)
		},
		LoadFilePreview: func(st *state.PreviewPanelState) { panelpreview.LoadFilePreview(s, &a.panels.preview, st) },
		ModelForSession: func(sid string) (state.ComposerModel, bool) {
			return chatmodelmenu.ModelForSession(s, &a.chat.modelmenu, sid)
		},
		ObserveSelectionQuotePopoutInput: bind2(s, chattranscript.ObserveSelectionQuotePopoutInput),
		OnWorkspaceChanged:               func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
		OpenCommandsSettings:             bind0(s, setdialog.OpenCommandsSettings),
		OpenSession:                      a.sessions.OpenSession,
		PanelTabHasGitDialog:             panelgit.PanelTabHasGitDialog,
		PanelTabIcon:                     panelframe.PanelTabIcon,
		PanelTabLabel:                    panelframe.PanelTabLabel,
		PanelTabLabelFor:                 panelframe.PanelTabLabelFor,
		PanelTabNeedsCloseConfirm:        bind1R(s, panelterminal.PanelTabNeedsCloseConfirm),
		PreviewRelPath:                   bind1R(s, panelpreview.PreviewRelPath),
		RebindFilesPanel: func(st *state.FilesPanelState, cwd string, extra []string, force bool) {
			panelfiles.RebindFilesPanel(s, &a.panels.files, st, cwd, extra, force)
		},
		RefreshGitPanel:           func(st *state.GitPanelState) { panelgit.RefreshGitPanel(s, &a.panels.git, st) },
		RefreshPreviewIfChanged:   func(st *state.PreviewPanelState) { panelpreview.RefreshPreviewIfChanged(s, &a.panels.preview, st) },
		ResetPanelHeaderTransient: bind0(s, panelframe.ResetPanelHeaderTransient),
		ResolvedDarkTarget:        a.resolvedDarkTarget,
		ResolvedThemePalette: func(c *ui.Context) theme.Palette {
			return panelskinstudio.ResolvedThemePalette(s, &a.panels.skinstudio, c)
		},
		SaveCurrentDraft:              a.sessions.SaveCurrentDraft,
		SendMessageToViewWithDelivery: a.turns.SendMessageToViewWithDelivery,
		SessionTitleByID:              a.sessions.SessionTitleByID,
		ShowSession:                   a.sessions.ShowSession,
		StartTerminal:                 func(tab *state.PanelTab) { panelterminal.StartTerminal(s, &a.panels.terminal, tab) },
		TogglePlanModeFor:             bind2(s, turnhost.TogglePlanModeFor),
	}
	a.sessions.DeskWin = &a.desktop.windows
}
