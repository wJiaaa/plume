// wire.go 在壳层装配全部垂直业务域的显式 Host 结构体、OverlayBuilders、turnhost.Host 与 builtin.Host。
package shell

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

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
	"plume/internal/core/commands"
	"plume/internal/core/llm"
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
func bind0H[H any](s *state.App, h *H, fn func(*state.App, *H)) func() { return func() { fn(s, h) } }
func bind0HR[H, R any](s *state.App, h *H, fn func(*state.App, *H) R) func() R {
	return func() R { return fn(s, h) }
}
func bind1H[H, A any](s *state.App, h *H, fn func(*state.App, *H, A)) func(A) {
	return func(a A) { fn(s, h, a) }
}
func bind1HR2[H, A, R1, R2 any](s *state.App, h *H, fn func(*state.App, *H, A) (R1, R2)) func(A) (R1, R2) {
	return func(a A) (R1, R2) { return fn(s, h, a) }
}
func bind2H[H, A, B any](s *state.App, h *H, fn func(*state.App, *H, A, B)) func(A, B) {
	return func(a A, b B) { fn(s, h, a, b) }
}
func bind2HR[H, A, B, R any](s *state.App, h *H, fn func(*state.App, *H, A, B) R) func(A, B) R {
	return func(a A, b B) R { return fn(s, h, a, b) }
}
func bind3H[H, A, B, C any](s *state.App, h *H, fn func(*state.App, *H, A, B, C)) func(A, B, C) {
	return func(a A, b B, c C) { fn(s, h, a, b, c) }
}
func bind3R[A, B, C, R any](s *state.App, fn func(*state.App, A, B, C) R) func(A, B, C) R {
	return func(x A, y B, z C) R { return fn(s, x, y, z) }
}
func bind4H[H, A, B, C, D any](s *state.App, h *H, fn func(*state.App, *H, A, B, C, D)) func(A, B, C, D) {
	return func(a A, b B, c C, d D) { fn(s, h, a, b, c, d) }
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
	a.buildBackdropLayer = bind1H(s, &a.panels.skinstudio, panelskinstudio.BuildBackdropLayer)
	a.overlayBuilders = deskoverlays.OverlayBuilders{
		BuildSidebarDrawer:                   bind1H(s, &a.sidebar.rail, sidebarrail.BuildSidebarDrawer),
		BuildSidebarShortcutsPicker:          bind0H(s, &a.sidebar.rail, sidebarrail.BuildSidebarShortcutsPicker),
		BuildSessionMenu:                     bind0H(s, &a.sidebar.sessions, sidebarsess.BuildSessionMenu),
		BuildProjectMenu:                     bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectMenu),
		BuildProjectSortMenu:                 bind0H(s, &a.sidebar.sessions, sidebarsess.BuildProjectSortMenu),
		BuildProjectPickerPopover:            bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectPickerPopover),
		BuildBranchMenuPopover:               bind0H(s, &a.sidebar.projects, sidebarproj.BuildBranchMenuPopover),
		BuildPermissionMenu:                  bind0H(s, &a.chat.tools, chattools.BuildPermissionMenu),
		BuildComposerAutocompletePopover:     bind0H(s, &a.chat.composer, chatcomposer.BuildComposerAutocompletePopover),
		BuildThinkingMenu:                    bind0H(s, &a.chat.running, chatrun.BuildThinkingMenu),
		BuildPanelAddMenu:                    bind0H(s, &a.panels.frame, panelframe.BuildPanelAddMenu),
		BuildStartPaneOverlays:               bind0H(s, &a.panels.frame, panelframe.BuildStartPaneOverlays),
		BuildModelMenu:                       bind0H(s, &a.chat.modelmenu, chatmodelmenu.BuildModelMenu),
		BuildDiagnosticsOverlays:             bind0H(s, &a.panels.frame, panelframe.BuildDiagnosticsOverlays),
		BuildEnvCommitDialogOverlay:          bind0H(s, &a.panels.git, panelgit.BuildEnvCommitDialogOverlay),
		BuildSettingsOverlay:                 bind0H(s, &a.settings.dialog, setdialog.BuildSettingsOverlay),
		BuildSettingsModelsOverlays:          bind0H(s, &a.settings.models, setmodels.BuildSettingsModelsOverlays),
		BuildCommandsSettingsOverlays:        bind0H(s, &a.settings.dialog, setdialog.BuildCommandsSettingsOverlays),
		BuildPersonalizationSettingsOverlays: bind0(s, setdialog.BuildPersonalizationSettingsOverlays),
		BuildScriptsSettingsOverlays:         bind0(s, setdialog.BuildScriptsSettingsOverlays),
		BuildSettingsExtOverlays:             bind0H(s, &a.settings.dialog, setdialog.BuildSettingsExtOverlays),
		BuildExtensionsOverlays:              bind0H(s, &a.turnHost, turnhost.BuildExtensionsOverlays),
		IsUpdateDialogOpen:                   bind0R(s, deskupdater.IsUpdateDialogOpen),
		BuildUpdateDialog:                    bind0H(s, &a.desktop.updater, deskupdater.BuildUpdateDialog),
		BuildSessionRenameDialog:             bind0(s, sidebarsess.BuildSessionRenameDialog),
		BuildSessionDeleteDialog:             bind0H(s, &a.sidebar.sessions, sidebarsess.BuildSessionDeleteDialog),
		BuildProjectFoldersDialog:            bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectFoldersDialog),
		BuildProjectRemoveDialog:             bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectRemoveDialog),
		BuildProjectCreateDialog:             bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectCreateDialog),
		BuildFullAccessConfirmDialog:         bind0H(s, &a.chat.tools, chattools.BuildFullAccessConfirmDialog),
		BuildStorageAndArchiveConfirmDialogs: bind0H(s, &a.settings.storage, setstorage.BuildStorageAndArchiveConfirmDialogs),
		BuildTerminalCloseConfirmDialog:      bind0H(s, &a.panels.terminal, panelterminal.BuildTerminalCloseConfirmDialog),
		BuildTerminalRenameDialog:            bind0H(s, &a.panels.terminal, panelterminal.BuildTerminalRenameDialog),
		BuildFilesConfirmDialogs:             bind0H(s, &a.panels.files, panelfiles.BuildFilesConfirmDialogs),
		BuildFileCandidatesPopover:           bind0H(s, &a.chat.filelink, chatfilelink.BuildFileCandidatesPopover),
		BuildModelSwitchConfirmDialog:        bind0H(s, &a.chat.modelmenu, chatmodelmenu.BuildModelSwitchConfirmDialog),
		BuildRailMeterPopover:                bind0H(s, &a.sidebar.rail, sidebarrail.BuildRailMeterPopover),
		BuildSkinStudioOverlay:               bind0H(s, &a.panels.skinstudio, panelskinstudio.BuildSkinStudioOverlay),
		BuildSkinStudioDialogs:               bind0H(s, &a.panels.skinstudio, panelskinstudio.BuildSkinStudioDialogs),
		BuildSidebarHoverCard:                bind1H(s, &a.sidebar.sessions, sidebarsess.BuildSidebarHoverCard),
		BuildSidebarCarriedPill:              bind0(s, sidebarproj.BuildSidebarCarriedPill),
	}
}

func (a *app) openPlanPanel(sid, reqID, title, filePath, md string) {
	panelplan.OpenPlanPanel(&a.App, &a.panels.plan, sid, reqID, title, filePath, md)
}

func (a *app) resolveComposerModelPricing(m state.ComposerModel) *llm.ModelPricing {
	return sidebarsess.ResolveComposerModelPricing(&a.App, &a.sidebar.sessions, m)
}

func mapEngineSlashCommands(raw []pluginapi.EngineSlashCommand) []commands.Entry {
	if len(raw) == 0 {
		return nil
	}
	out := make([]commands.Entry, len(raw))
	for i, c := range raw {
		out[i] = commands.Entry{Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint}
	}
	return out
}

func (a *app) copyMediaImageToClipboard(relPath string) error {
	c := currentUIContext()
	if c == nil {
		return errors.New("clipboard unavailable")
	}
	return deskmedia.CopyMediaImageToClipboard(&a.App, c.Clipboard(), relPath)
}

func (a *app) wireRuntimeHosts() {
	s := &a.App
	a.turnHost = turnhost.Host{
		FileLink:                     &a.chat.filelink,
		ModelMenu:                    &a.chat.modelmenu,
		ApplyCompactionProgress:      chattranscript.ApplyCompactionProgressToView,
		CreateTurnModel:              bind1R(s, setproviders.CreateTurnModel),
		RunOneshotText:               a.runOneshotText,
		ResolveComposerModelPricing:  a.resolveComposerModelPricing,
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		OpenMemoryDocumentPreview: func(sessionID, docID, name string, raw []byte) error {
			return panelpreview.OpenMemoryDocumentPreview(s, &a.panels.preview, sessionID, docID, name, raw)
		},
		OpenPlanPanel:                 a.openPlanPanel,
		OpenSession:                   a.sessions.OpenSession,
		RebindFilesPanel:              bind4H(s, &a.panels.files, panelfiles.RebindFilesPanel),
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
		OnWorkspaceMutated:            func(cwd string, paths ...string) { a.notifyWorkspaceMutated(cwd, paths...) },
	}
	a.builtinHost = shellbuiltin.Host{
		AllDisplayProviders:                bind0R(s, setproviders.AllDisplayProviders),
		ApplyComposerDraft:                 a.applyComposerDraft,
		AttachFilePaths:                    a.sessions.AttachFilePaths,
		ChildChat:                          &a.chat.transcript,
		ContinueSession:                    func(sid string) { sessionops.ContinueSession(s, &a.chat.modelmenu, sid, a.turns.StartTurn) },
		CopyImageToClipboard:               a.copyMediaImageToClipboard,
		HasAnyWindowFocused:                a.hasAnyWindowFocused,
		HasAnnotateOpen:                    func() bool { return deskannotate.HasOpen(&a.desktop.annotate) },
		HasPendingApprovalForSession:       bind1R(s, chattools.HasPendingApprovalForSession),
		MainWindow:                         func() *mygo.Window { return a.mainWin.Load() },
		MediaBitmapState:                   bind1R2(s, deskmedia.MediaBitmapState),
		MediaThumbBitmapState:              bind2R2(s, deskmedia.MediaThumbBitmapState),
		ModelForSession:                    bind1HR2(s, &a.chat.modelmenu, chatmodelmenu.ModelForSession),
		NewChatInProject:                   func(pid string) { sidebarproj.NewChatInProject(s, &a.sidebar.projects, pid) },
		OnWorkspaceChanged:                 func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
		OpenAnnotateWithCallback:           bind3H(s, &a.desktop.annotate, deskannotate.OpenWithCallback),
		OpenExternal:                       a.defaultOpenExternalURL,
		OpenFilePreview:                    func(path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, path) },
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
		RevealPath:                         mygo.Shell.ShowItemInFolder,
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
		TogglePanelKindShortcut:            bind1H(s, &a.panels.frame, panelframe.TogglePanelKindShortcut),
	}
	a.turns.PrepareSessionWorktreeBeforeSend = func(sid, pid, cwd string) (string, error) {
		return shellbuiltin.PrepareSessionWorktreeBeforeSend(s, sid, pid, cwd)
	}
	a.turns.RestoreSessionWorktreeIfNeeded = bind1R2(s, shellbuiltin.RestoreSessionWorktreeIfNeeded)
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
		BuildWindowsCaptionButtons: bind1H(s, &a.desktop.bridge, deskbridge.BuildWindowsCaptionButtons),
	}
	a.desktop.updater = deskupdater.Host{
		ResolvedThemePalette: bind0HR(s, &a.panels.skinstudio, panelskinstudio.ResolvedThemePalette),
	}
	a.desktop.bridge = deskbridge.Host{
		AttachFilePaths:            a.sessions.AttachFilePaths,
		AttachFilePathsFor:         a.sessions.AttachFilePathsFor,
		CloseAllSessionTerminals:   func() { deskwin.CloseAllSessionTerminals(s, &a.desktop.windows) },
		HandleFilesDropCopy:        bind2HR(s, &a.panels.files, panelfiles.HandleFilesDropCopy),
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
		TogglePanelKindShortcut:      bind1H(s, &a.panels.frame, panelframe.TogglePanelKindShortcut),
	}
	a.desktop.overlays = deskoverlays.Host{
		Annotate:                    &a.desktop.annotate,
		Builders:                    &a.overlayBuilders,
		AddProjectFromDialog:        func() { sidebarproj.AddProjectFromDialog(s, &a.sidebar.projects) },
		ChooseSkinStudioSystemTheme: func(src mygo.ThemeSource) { panelskinstudio.ChooseSkinStudioSystemTheme(s, &a.panels.skinstudio, src) },
		ConfirmRevertMessage:        func() { sessionops.ConfirmRevertMessage(s) },
		ContextUsageForSession:      bind1HR2(s, &a.chat.composer, chatcomposer.ContextUsageForSession),
		CurrentContextUsage:         func() (state.ContextUsageInfo, bool) { return chatcomposer.CurrentContextUsage(s, &a.chat.composer) },
		DeleteAllArchivedSessions:   func() { setstorage.DeleteAllArchivedSessions(s, &a.settings.storage) },
		ExecuteDeliveryUndo:         a.executeDeliveryUndoWithBarrier,
		ExecuteRevertWithFiles:      a.executeRevertWithFilesWithBarrier,
		HasActiveStudioSkin: func() bool {
			_, ok := panelskinstudio.ActiveStudioSkin(s)
			return ok
		},
		HasPendingApprovalForSession: bind1R(s, chattools.HasPendingApprovalForSession),
		IsSessionVisible:             bind1R(s, deskwin.IsSessionVisible),
		NewChatInProject:             func(pid string) { sidebarproj.NewChatInProject(s, &a.sidebar.projects, pid) },
		NotifyPopoutWindows:          bind0(s, deskwin.NotifyPopoutWindows),
		OpenFilePreview:              func(p string) { panelpreview.OpenFilePreview(s, &a.panels.preview, p) },
		OpenFilesPanel:               func() { panelfiles.OpenFilesPanel(s, &a.panels.files) },
		OpenGitPanel:                 func() { panelgit.OpenGitPanel(s, &a.panels.git) },
		OpenLightboxAnnotate:         bind3H(s, &a.desktop.annotate, deskannotate.Open),
		OpenMemoryFilePreview:        bind2(s, turnhost.OpenMemoryFilePreview),
		OpenPlanPanel:                a.openPlanPanel,
		OpenPluginMarket:             a.panels.frame.OpenPluginMarket,
		OpenRailPage:                 func(pageID string) { shellbuiltin.OpenRailPage(s, pageID) },
		OpenScriptEditor:             bind2(s, setdialog.OpenScriptEditor),
		OpenScriptsSettings:          bind1(s, setdialog.OpenScriptsSettings),
		OpenSession:                  a.sessions.OpenSession,
		OpenSideChatSession:          func(pid, sideID string) { shellbuiltin.OpenSideChatSession(s, pid, sideID) },
		OpenSkinStudio:               func() { panelskinstudio.OpenSkinStudio(s, &a.panels.skinstudio) },
		OpenSubagentTask:             func(sid, taskID string) { shellbuiltin.OpenSubagentTask(s, sid, taskID) },
		OpenTasksPanel:               func(id string) { panelframe.OpenTasksPanel(s, &a.panels.frame, id) },
		OpenTracePanel:               func(sid string) { panelframe.OpenTracePanel(s, &a.panels.frame, sid) },
		OpenURL:                      a.openURL,
		CollectStartPanePlugins:      bind3R(s, shellbuiltin.CollectStartPanePlugins),
		LaunchPanelKind:              func(kind state.PanelTabKind) { panelframe.LaunchPanelKind(s, &a.panels.frame, kind) },
		PopulateEnvironmentGitHost:   bind2H(s, &a.panels.git, panelgit.PopulateEnvironmentGitHost),
		ProjectNameForSession:        bind1R(s, sidebarsess.ProjectNameForSession),
		RetryLastTurn:                func() { sessionops.RetryLastTurnFor(s, &a.chat.modelmenu, s.CurrentID, a.turns.TruncateAndRunTurn) },
		RetryLastTurnFor:             func(sid string) { sessionops.RetryLastTurnFor(s, &a.chat.modelmenu, sid, a.turns.TruncateAndRunTurn) },
		RevealProjectScript:          bind2(s, turnhost.RevealProjectScript),
		RunProjectScript:             bind4(s, turnhost.RunProjectScript),
		SetSessionArchived:           func(id string, archived bool) { sidebarsess.SetSessionArchived(s, &a.sidebar.sessions, id, archived) },
		SetSessionPinned:             func(id string, pinned bool) { sidebarsess.SetSessionPinned(s, &a.sidebar.sessions, id, pinned) },
		StopProjectScript:            bind2(s, turnhost.StopProjectScript),
		TogglePanelKindShortcut:      bind1H(s, &a.panels.frame, panelframe.TogglePanelKindShortcut),
		TriggerEndpointDiscovery:     bind1(s, panelframe.TriggerEndpointDiscoveryForSession),
	}
	a.desktop.windows = deskwin.Host{
		Bridge:                      &a.desktop.bridge,
		Overlays:                    &a.desktop.overlays,
		ActiveSkinOverride:          bind0R(s, panelskinstudio.ActiveSkinOverride),
		ApplySessionProjectForClear: bind1(s, chatcomposer.ApplySessionProjectForClear),
		BuildBackdropLayer:          a.renderBackdropLayer,
		BuildChatPaneFor:            bind1H(s, &a.chat.transcript, chattranscript.BuildChatPaneFor),
		BuildChatTitleControlFor:    a.sessions.BuildChatTitleControlForPane,
		BuildComposerFor:            bind1H(s, &a.chat.composer, chatcomposer.BuildComposerFor),
		BuildSinglePanelTabContent:  bind2H(s, &a.panels.frame, panelframe.BuildSinglePanelTabContent),
		CleanupPanelTab:             bind1(s, panelframe.CleanupPanelTab),
		ClearComposerDraft:          func(fn func(string)) { chatcomposer.ClearComposerDraft(s, &a.chat.composer, fn) },
		DisposeSessionView:          a.sessions.DisposeSessionView,
		EffectiveDarkTarget:         func() bool { return panelskinstudio.EffectiveDarkTarget(s, &a.panels.skinstudio) },
		ExecuteCompactForSession:    a.turns.ExecuteCompactForSession,
		ExpandComposerForSessionAsync: func(sid, raw string, onDone func(string, commands.Delivery, string)) (string, commands.Delivery, string, bool) {
			return chatcomposer.ExpandComposerForSessionAsync(s, sid, raw, onDone)
		},
		LoadFilePreview:                  func(st *state.PreviewPanelState) { panelpreview.LoadFilePreview(s, &a.panels.preview, st) },
		ModelForSession:                  bind1HR2(s, &a.chat.modelmenu, chatmodelmenu.ModelForSession),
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
		RebindFilesPanel:                 bind4H(s, &a.panels.files, panelfiles.RebindFilesPanel),
		RefreshGitPanel:                  func(st *state.GitPanelState) { panelgit.RefreshGitPanel(s, &a.panels.git, st) },
		RefreshPreviewIfChanged:          func(st *state.PreviewPanelState) { panelpreview.RefreshPreviewIfChanged(s, &a.panels.preview, st) },
		ResetPanelHeaderTransient:        bind0(s, panelframe.ResetPanelHeaderTransient),
		ResolvedDarkTarget:               a.resolvedDarkTarget,
		ResolvedThemePalette:             bind0HR(s, &a.panels.skinstudio, panelskinstudio.ResolvedThemePalette),
		SaveCurrentDraft:                 a.sessions.SaveCurrentDraft,
		SendMessageToViewWithDelivery:    a.turns.SendMessageToViewWithDelivery,
		SessionTitleByID:                 a.sessions.SessionTitleByID,
		ShowSession:                      a.sessions.ShowSession,
		StartTerminal:                    func(tab *state.PanelTab) { panelterminal.StartTerminal(s, &a.panels.terminal, tab) },
		TogglePlanModeFor:                bind1(s, turnhost.TogglePlanModeFor),
	}
	a.sessions.DeskWin = &a.desktop.windows
}
