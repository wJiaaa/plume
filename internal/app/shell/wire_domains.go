// wire_domains.go 在壳层装配各垂直业务域的局部 Host 结构体，彻底取代全局 state.Bus。
package shell

import (
	"cmp"
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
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
	setappearance "plume/internal/app/settings/appearance"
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
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func (a *app) wireSettingsHosts() {
	s := &a.App
	a.settings.providers = setproviders.Host{
		EffectiveProjectImageModel: func(cwd string) string {
			return sidebarproj.EffectiveProjectConfigFor(s, cwd).Effective.ImageModel
		},
		NotifyPopoutWindows:               bind0(s, deskwin.NotifyPopoutWindows),
		SetGateway:                        a.setGateway,
		SyncSessionModelAndEffortOnSwitch: func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) },
	}
	a.settings.models = setmodels.Host{
		ToggleModelStar: bind1(s, chatmodelmenu.ToggleModelStar),
		Providers:       &a.settings.providers,
	}
	a.settings.appearance = setappearance.Host{
		ActiveSkinOverride: bind0R(s, panelskinstudio.ActiveSkinOverride),
		ActiveStudioSkinInfo: func(m locales.Messages) (string, string, bool) {
			skin, ok := panelskinstudio.ActiveStudioSkin(s)
			if !ok {
				return "", "", false
			}
			return panelskinstudio.SkinStudioDisplayName(m, skin), skin.Base, true
		},
		ApplySkinStudioID:          func(id *string) bool { return panelskinstudio.ApplySkinStudioID(s, &a.panels.skinstudio, id) },
		NotifyPopoutWindows:        bind0(s, deskwin.NotifyPopoutWindows),
		OpenSkinStudio:             func(c *ui.Context) { panelskinstudio.OpenSkinStudio(s, &a.panels.skinstudio, c) },
		ResolvedDarkTarget:         a.resolvedDarkTarget,
		SetFontSmoothingPreference: a.setFontSmoothingPreference,
		SetThemeSource:             a.setThemeSource,
		SetWindowVibrancy:          a.setWindowVibrancy,
	}
	a.settings.storage = setstorage.Host{
		AppVersionString:          bind0R(s, deskupdater.AppVersionString),
		CancelPendingUpdate:       bind0(s, deskupdater.CancelPendingUpdate),
		CheckForUpdates:           bind1(s, deskupdater.CheckForUpdates),
		DisposeSessionView:        a.sessions.DisposeSessionView,
		ExportAllSQLite:           a.sessions.ExportAllSQLite,
		ForgetSessionScratchAsync: bindVar1(s, sessionops.ForgetSessionScratchAsync),
		GarbageCollectMediaAsync:  bind0(s, deskmedia.GarbageCollectMediaAsync),
		InstallPendingUpdate:      bind0(s, deskupdater.InstallPendingUpdate),
		LocalizedUpdateNotes:      deskupdater.SelectLocalizedNotes,
		OnSessionArchivedOrDeleted: func(sid string, deleted, wasArchived bool) {
			if deleted {
				turnhost.OnSessionDeletedUI(s, sid)
				s.RT.OnSessionDeleted(sid)
			} else if !wasArchived {
				turnhost.OnSessionArchivedRuntime(s, sid)
				s.RT.OnSessionArchived(sid)
			}
			deskwin.OnSessionArchivedOrDeleted(s, &a.desktop.windows, sid, deleted, wasArchived)
			shellbuiltin.PublishSessionArchiveOrDelete(s, sid, deleted, wasArchived)
		},
		OnWorkspaceChanged:                func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
		PausePendingUpdate:                bind0(s, deskupdater.PausePendingUpdate),
		PruneHistorySession:               bind1(s, sidebarsess.PruneHistorySession),
		RelaunchForUpdate:                 bind0(s, deskupdater.RelaunchForUpdate),
		ReloadSessions:                    a.sessions.ReloadSessions,
		RemoveCollapsedThread:             bindVar1(s, sidebarsess.RemoveCollapsedThread),
		RestoreDraft:                      a.sessions.RestoreDraft,
		RestoreSessionPanelState:          func(sid string) { deskwin.RestoreSessionPanelState(s, &a.desktop.windows, sid) },
		ResumePendingUpdate:               bind0(s, deskupdater.ResumePendingUpdate),
		SetSessionActivity:                bind2(s, sidebarsess.SetSessionActivity),
		SyncSessionModelAndEffortOnSwitch: func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) },
		UpdateProgressRatio:               bind0R(s, deskupdater.UpdateProgressRatio),
	}
	a.settings.dialog = setdialog.Host{
		Appearance:          &a.settings.appearance,
		Models:              &a.settings.models,
		Providers:           &a.settings.providers,
		Storage:             &a.settings.storage,
		ChangeLocale:        bind1(s, deskbridge.ChangeLocale),
		CurrentChosenLocale: bind0R(s, deskbridge.CurrentChosenLocale),
		HasBlockingNavModal: func(allowS, allowK bool) bool {
			return deskbridge.HasBlockingNavModal(s, &a.desktop.bridge, allowS, allowK)
		},
		HasSkinStudioDialog:          bind0R(s, panelskinstudio.HasSkinStudioDialog),
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		IsOpenAtLogin:                bind0R(s, deskupdater.IsOpenAtLogin),
		NotifyPopoutWindows:          bind0(s, deskwin.NotifyPopoutWindows),
		OpenFilePreviewAtLine: func(c *ui.Context, filePath string, line int) {
			panelpreview.OpenFilePreviewAtLine(s, &a.panels.preview, c, filePath, line)
		},
		OpenHookRunsModal: bind1(s, turnhost.OpenHookRunsModal),
		OpenOnboarding: func() {
			deskonboarding.Open(s, &a.onboarding, time.Now())
			if a.screenHost != nil {
				a.screenHost.SetShortcutsSuspended(true)
			}
		},
		OpenSession:                       a.sessions.OpenSession,
		OpenSessionDeleteConfirm:          func(sum session.Summary) { sidebarsess.OpenSessionDeleteConfirm(s, &a.sidebar.sessions, sum) },
		RefreshPendingHooks:               bind1(s, turnhost.RefreshPendingHooksForWorkspace),
		RequestPermissionModeChange:       func(mode agent.PermissionMode) { chattools.RequestPermissionModeChange(s, &a.chat.tools, mode) },
		SetSessionArchived:                func(id string, archived bool) { sidebarsess.SetSessionArchived(s, &a.sidebar.sessions, id, archived) },
		SetSideChatDefaultModel:           func(modelID string) error { return shellbuiltin.SetSideChatDefaultModel(s, modelID) },
		SideChatDefaultModel:              func() (string, bool) { return shellbuiltin.SideChatDefaultModel(s) },
		SyncSessionModelAndEffortOnSwitch: func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) },
		ToggleCmdK:                        bind1(s, deskoverlays.ToggleCmdK),
		ToggleOpenAtLogin:                 bind1(s, deskupdater.ToggleOpenAtLogin),
	}
}

func (a *app) wirePanelHosts() {
	s := &a.App
	syncPanelPersist := bind0(s, deskwin.SyncCurrentSessionPanelPersistence)
	notifyPopout := bind0(s, deskwin.NotifyPopoutWindows)
	editorTheme := bind2R(s, chatmd.PlumeEditorTheme)
	replyMdTheme := bind1R(s, chatmd.ReplyMarkdownTheme)
	docMdOpts := func(c *ui.Context, opts *markdown.Options, p theme.Palette, docDir, docText string) {
		chatmd.ConfigureDocumentMarkdownOptions(s, &a.chat.markdown, c, opts, p, docDir, docText)
	}

	a.panels.files = panelfiles.Host{
		ClosePanelWindow: func(pw *state.PanelPopoutWindow, cleanup bool) {
			deskwin.ClosePanelWindow(s, &a.desktop.windows, pw, cleanup)
		},
		CurrentScope:                       bind0R(s, sidebarproj.CurrentScope),
		ForceClosePanelTab:                 func(c *ui.Context, id int) { panelframe.ForceClosePanelTab(s, &a.panels.frame, c, id) },
		NotifyPopoutWindows:                notifyPopout,
		OpenFilePreview:                    func(c *ui.Context, path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, c, path) },
		PreviewRelPath:                     bind1R(s, panelpreview.PreviewRelPath),
		PromoteChatWorkspace:               func(sid, dir string) { sidebarproj.PromoteChatWorkspace(s, &a.sidebar.projects, sid, dir) },
		RefreshGitStatusFor:                bind2(s, sidebarproj.RefreshGitStatusFor),
		StartTerminal:                      func(tab *state.PanelTab) { panelterminal.StartTerminal(s, &a.panels.terminal, tab) },
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
	}
	a.panels.preview = panelpreview.Host{
		BuildPreviewFileTree: func(c *ui.Context, keyPrefix string, st *state.FilesPanelState, openPath string, onPick func(string), p theme.Palette) {
			panelfiles.BuildPreviewFileTree(s, &a.panels.files, c, keyPrefix, st, openPath, onPick, p)
		},
		ConfigureDocumentMarkdownOptions: docMdOpts,
		NotifyPopoutWindows:              notifyPopout,
		OpenFilesPanel:                   func(c *ui.Context) { panelfiles.OpenFilesPanel(s, &a.panels.files, c) },
		OpenURL:                          a.openURL,
		PlumeEditorTheme:                 editorTheme,
		PreparePreviewFileTree: func(st *state.FilesPanelState, cwd string, extra []string, openPath string) {
			panelfiles.PreparePreviewFileTree(s, &a.panels.files, st, cwd, extra, openPath)
		},
		ReplyMarkdownTheme: replyMdTheme,
		RequestDeliveryUndo: func(sid, cwd, turnKey, singlePath string, changeIDs []string) {
			turnhost.RequestDeliveryUndo(s, sid, cwd, turnKey, singlePath, changeIDs)
		},
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
	}
	a.panels.git = panelgit.Host{
		CreateAndSwitchGitBranch: func(cwd, target string) { sidebarproj.CreateAndSwitchGitBranch(s, &a.sidebar.projects, cwd, target) },
		CreateTurnModel:          bind1R(s, setproviders.CreateTurnModel),
		LoadBranchesFor:          func(cwd string) { sidebarproj.LoadBranchesFor(s, &a.sidebar.projects, cwd) },
		NotifyPopoutWindows:      notifyPopout,
		OpenFilePreview:          func(c *ui.Context, path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, c, path) },
		PlumeEditorTheme:         editorTheme,
		RefreshGitStatusFor:      bind2(s, sidebarproj.RefreshGitStatusFor),
		ResolveComposerModelPricing: func(m state.ComposerModel) *llm.ModelPricing {
			return sidebarsess.ResolveComposerModelPricing(s, &a.sidebar.sessions, m)
		},
		SendDiffCommentsToAgent: func(sid, prompt string, fromPopout bool) {
			shellbuiltin.SendDiffCommentsToAgent(s, sid, prompt, fromPopout)
		},
		SwitchGitBranch:                    func(cwd, target string) { sidebarproj.SwitchGitBranch(s, &a.sidebar.projects, cwd, target) },
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
	}
	a.panels.plan = panelplan.Host{
		ConfigureDocumentMarkdownOptions:   docMdOpts,
		NotifyPopoutWindows:                notifyPopout,
		PlumeEditorTheme:                   editorTheme,
		ReplyMarkdownTheme:                 replyMdTheme,
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
	}
	a.panels.terminal = panelterminal.Host{
		ClosePanelWindow: func(pw *state.PanelPopoutWindow, cleanup bool) {
			deskwin.ClosePanelWindow(s, &a.desktop.windows, pw, cleanup)
		},
		FocusPreviewPanel:  func(c *ui.Context) { panelpreview.FocusPreviewPanel(s, &a.panels.preview, c) },
		ForceClosePanelTab: func(c *ui.Context, id int) { panelframe.ForceClosePanelTab(s, &a.panels.frame, c, id) },
		HasBlockingNavModal: func(allowS, allowK bool) bool {
			return deskbridge.HasBlockingNavModal(s, &a.desktop.bridge, allowS, allowK)
		},
		NewTerminalTab:      func() *state.PanelTab { return panelframe.NewTerminalTab(s, &a.panels.frame) },
		NotifyPopoutWindows: notifyPopout,
		OpenFilePreviewAtLine: func(c *ui.Context, path string, line int) {
			panelpreview.OpenFilePreviewAtLine(s, &a.panels.preview, c, path, line)
		},
		OpenURL:                            a.openURL,
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
		ToggleSidebarClean:                 bind0(s, deskbridge.ToggleSidebarClean),
	}
	a.panels.skinstudio = panelskinstudio.Host{
		HasModalBackdropOpen: func() bool { return deskbridge.HasModalBackdropOpen(s, &a.desktop.bridge) },
		NotifyPopoutWindows:  notifyPopout,
		ResolvedDarkTarget:   a.resolvedDarkTarget,
		SetThemeSource:       a.setThemeSource,
	}
	a.panels.frame = panelframe.Host{
		Files:    &a.panels.files,
		Git:      &a.panels.git,
		Plan:     &a.panels.plan,
		Preview:  &a.panels.preview,
		Terminal: &a.panels.terminal,
		ClosePanelWindow: func(pw *state.PanelPopoutWindow, cleanup bool) {
			deskwin.ClosePanelWindow(s, &a.desktop.windows, pw, cleanup)
		},
		PopoutPanelTab:                     func(c *ui.Context, id int) { deskwin.PopoutPanelTab(s, &a.desktop.windows, c, id) },
		SessionTitleByID:                   a.sessions.SessionTitleByID,
		StopSession:                        a.turns.StopSession,
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
		OpenBrowserOmnibox:                 func(c *ui.Context, sid, cwd, raw string) { shellbuiltin.OpenBrowserOmnibox(s, c, sid, cwd, raw) },
		OpenURL:                            a.openURL,
		OpenFilePreview:                    func(c *ui.Context, path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, c, path) },
		OpenPlanPanel: func(c *ui.Context, sid, reqID, title, filePath, md string) {
			panelplan.OpenPlanPanel(s, &a.panels.plan, c, sid, reqID, title, filePath, md)
		},
		OpenImagesLightbox: func(c *ui.Context, imgs []llm.Content, idx int) {
			deskoverlays.OpenContentImagesLightbox(s, c, imgs, idx)
		},
		OpenPluginMarket: func(c *ui.Context) {
			s.OpenPluginMarket()
			if c != nil {
				c.Invalidate()
			}
		},
		OpenRailPage: func(c *ui.Context, pageID string) { shellbuiltin.OpenRailPage(s, c, pageID) },
		CollectStartPanePlugins: func(sid, cwd string, m locales.Messages) state.StartPanePluginSnapshot {
			return shellbuiltin.CollectStartPanePlugins(s, sid, cwd, m)
		},
		OpenPullRequest:     func(c *ui.Context, prKey string) { shellbuiltin.OpenPullRequest(s, c, prKey) },
		OpenSubagentTask:    func(c *ui.Context, sid, taskID string) { shellbuiltin.OpenSubagentTask(s, c, sid, taskID) },
		OpenSideChatSession: func(c *ui.Context, pid, sideID string) { shellbuiltin.OpenSideChatSession(s, c, pid, sideID) },
		OpenPreviewArtifact: func(c *ui.Context, sid, snapID string) { shellbuiltin.OpenPreviewArtifact(s, c, sid, snapID) },
	}
}

func (a *app) wireSidebarHosts() {
	s := &a.App
	syncOpenPanels := func(force bool) {
		panelframe.SyncOpenPanelsWorkspace(s, &a.panels.frame, force)
		turnhost.OnWorkspaceOrSessionChanged(s, s.CurrentID, s.CurrentSessionCWD())
	}
	a.sidebar.sessions = sidebarsess.Host{
		AllDisplayProviders:               bind0R(s, setproviders.AllDisplayProviders),
		DisposeSessionView:                a.sessions.DisposeSessionView,
		ExportSessionMarkdown:             a.sessions.ExportSessionMarkdown,
		ExportSessionSQLite:               a.sessions.ExportSessionSQLite,
		ForgetSessionScratchAsync:         bindVar1(s, sessionops.ForgetSessionScratchAsync),
		GarbageCollectMediaAsync:          bind0(s, deskmedia.GarbageCollectMediaAsync),
		HasAnyOverlayOpen:                 a.hasAnyOverlayOpen,
		HasPendingApprovalForSession:      bind1R(s, chattools.HasPendingApprovalForSession),
		MoveSessionToProject:              func(sid, pid string) { sidebarproj.MoveSessionToProject(s, &a.sidebar.projects, sid, pid) },
		OnSessionArchivedOrDeleted:        a.settings.storage.OnSessionArchivedOrDeleted,
		OnWorkspaceChanged:                func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
		OpenSessionWindow:                 func(sid string) { deskwin.OpenSessionWindow(s, &a.desktop.windows, sid) },
		OpenTracePanel:                    func(c *ui.Context, sid string) { panelframe.OpenTracePanel(s, &a.panels.frame, c, sid) },
		ReloadSessions:                    a.sessions.ReloadSessions,
		RestoreDraft:                      a.sessions.RestoreDraft,
		RestoreSessionPanelState:          func(sid string) { deskwin.RestoreSessionPanelState(s, &a.desktop.windows, sid) },
		SessionDescendants:                bind1R(s, chatmodelmenu.SessionDescendants),
		SetAllProjectsCollapsed:           bind1(s, sidebarproj.SetAllProjectsCollapsed),
		SetGlobalProjectSortMode:          bind1(s, sidebarproj.SetGlobalProjectSortMode),
		SyncSessionModelAndEffortOnSwitch: func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) },
		WorktreeDeleteWarning: func(sid string) ([]string, int, string, bool) {
			return shellbuiltin.WorktreeDeleteWarning(s, sid)
		},
	}
	a.sidebar.projects = sidebarproj.Host{
		Sessions: &a.sidebar.sessions,
		BuildSessionTreeNodes: func(c *ui.Context, keyPrefix, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette) {
			sidebarrail.BuildSessionTreeNodes(s, &a.sidebar.rail, c, keyPrefix, projectID, nodes, rootIDs, draggable, now, p)
		},
		BuildWorktreeComposerBar: func(c *ui.Context, p theme.Palette, sid string) {
			shellbuiltin.BuildWorktreeComposerBar(s, c, p, sid)
		},
		SessionHasWorktree: func(sid string) bool {
			return shellbuiltin.SessionHasWorktree(s, sid)
		},
		WorktreePickForProject: func(pid string) bool {
			return shellbuiltin.WorktreePickForProject(s, pid)
		},
		SetWorktreePickForProject: func(pid string, on bool) {
			shellbuiltin.SetWorktreePickForProject(s, pid, on)
		},
		DisposeSessionView:           a.sessions.DisposeSessionView,
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		NotifyPopoutWindows:          bind0(s, deskwin.NotifyPopoutWindows),
		OpenFilesPanelFor: func(c *ui.Context, cwd string, extra []string) {
			panelfiles.OpenFilesPanelFor(s, &a.panels.files, c, cwd, extra)
		},
		OpenGitPanel:                      func(c *ui.Context) { panelgit.OpenGitPanel(s, &a.panels.git, c) },
		OpenGitPanelFor:                   func(c *ui.Context, cwd string) { panelgit.OpenGitPanelFor(s, &a.panels.git, c, cwd) },
		OpenSession:                       a.sessions.OpenSession,
		ReloadSessions:                    a.sessions.ReloadSessions,
		ShowSession:                       a.sessions.ShowSession,
		SyncOpenPanelsWorkspace:           syncOpenPanels,
		SyncSessionModelAndEffortOnSwitch: func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) },
	}
	a.sidebar.rail = sidebarrail.Host{
		Projects:                      &a.sidebar.projects,
		Sessions:                      &a.sidebar.sessions,
		HasModalBackdropOpen:          func() bool { return deskbridge.HasModalBackdropOpen(s, &a.desktop.bridge) },
		HasUpdateIndicator:            bind0R(s, deskupdater.HasUpdateIndicator),
		IsSessionHighlightedInSidebar: bind1R(s, deskwin.IsSessionHighlightedInSidebar),
		OpenPluginSettings:            bind1(s, setdialog.OpenPluginSettings),
		OpenSession:                   a.sessions.OpenSession,
		OpenSkinStudio:                func(c *ui.Context) { panelskinstudio.OpenSkinStudio(s, &a.panels.skinstudio, c) },
		OpenUpdateDialog:              bind0(s, deskupdater.OpenUpdateDialog),
		SessionWorktreeMark: func(sid string) (string, bool, bool, bool) {
			return shellbuiltin.SessionWorktreeMark(s, sid)
		},
		StepHistory:             a.sessions.StepHistory,
		ToggleCmdK:              bind1(s, deskoverlays.ToggleCmdK),
		ToggleSidebarClean:      bind0(s, deskbridge.ToggleSidebarClean),
		UnreadNotificationCount: func() int { return deskoverlays.UnreadNotificationCount(s, &a.desktop.overlays) },
		UpdateProgressRatio:     bind0R(s, deskupdater.UpdateProgressRatio),
	}
	a.sessions.SidebarProj = &a.sidebar.projects
	a.sessions.SidebarSess = &a.sidebar.sessions
	a.turns.SidebarSess = &a.sidebar.sessions
	if s.RT != nil {
		lifeCtx := cmp.Or(s.RT.LifeCtx, context.Background())
		s.RT.OnSessionTruncated = func(sid string) { a.turns.HandleEngineSessionTruncated(lifeCtx, sid) }
		s.RT.OnSessionForked = func(src, dst string) { a.turns.HandleEngineSessionForked(lifeCtx, src, dst) }
	}
}

func bindOverlay2[H any](s *state.App, h *H, fn func(*state.App, *H, *ui.Context, theme.Palette)) func(*ui.Context, theme.Palette) {
	return func(c *ui.Context, p theme.Palette) { fn(s, h, c, p) }
}

func bindOverlay3[H any](s *state.App, h *H, fn func(*state.App, *H, *ui.Context, theme.Palette, float32)) func(*ui.Context, theme.Palette, float32) {
	return func(c *ui.Context, p theme.Palette, v float32) { fn(s, h, c, p, v) }
}

func (a *app) engineSlashCommands(sessionID, providerID, managedBy string) []commands.Entry {
	if a == nil {
		return nil
	}
	if rt := a.pluginRT.Load(); rt != nil {
		return mapEngineSlashCommands(rt.EngineSlashCommandsForCWD(providerID, managedBy, a.App.SessionCWD(cmp.Or(sessionID, a.App.CurrentID))))
	}
	return nil
}

func mapEngineSlashCommands(raw []pluginruntime.EngineSlashCommand) []commands.Entry {
	if len(raw) == 0 {
		return nil
	}
	out := make([]commands.Entry, len(raw))
	for i, c := range raw {
		out[i] = commands.Entry{Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint}
	}
	return out
}
