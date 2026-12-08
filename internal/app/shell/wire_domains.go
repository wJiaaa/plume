// wire_domains.go 在壳层装配各垂直业务域的局部 Host 结构体，彻底取代全局 state.Bus。
package shell

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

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
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/enginecaps"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/ui/tokens/theme"
)

func (a *app) wireSettingsHosts() {
	s := &a.App
	syncModelEffort := func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) }
	a.settings.providers = setproviders.Host{
		EffectiveProjectImageModel:        func(cwd string) string { return sidebarproj.EffectiveProjectConfigFor(s, cwd).Effective.ImageModel },
		NotifyPopoutWindows:               bind0(s, deskwin.NotifyPopoutWindows),
		SetGateway:                        a.setGateway,
		SyncSessionModelAndEffortOnSwitch: syncModelEffort,
		ExternalEngines: &setproviders.ExternalEngineSource{
			CatalogVersion: func() uint64 { return 0 },
			RegistryGen:    func() uint64 { return 0 },
			Snapshot:       func() ([]setproviders.ExternalEngineModel, bool) { return nil, false },
			WarmupAll:      func() {},
		},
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
		OpenSkinStudio:             func() { panelskinstudio.OpenSkinStudio(s, &a.panels.skinstudio) },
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
				a.turns.SyncBarrier().ForgetSessionOnUI(sid)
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
		SyncSessionModelAndEffortOnSwitch: syncModelEffort,
		UpdateProgressRatio:               bind0R(s, deskupdater.UpdateProgressRatio),
	}
	a.settings.dialog = setdialog.Host{
		Appearance:                   &a.settings.appearance,
		Models:                       &a.settings.models,
		Providers:                    &a.settings.providers,
		Storage:                      &a.settings.storage,
		ChangeLocale:                 bind1(s, deskbridge.ChangeLocale),
		CurrentChosenLocale:          bind0R(s, deskbridge.CurrentChosenLocale),
		HasBlockingNavModal:          bind2HR(s, &a.desktop.bridge, deskbridge.HasBlockingNavModal),
		HasSkinStudioDialog:          bind0R(s, panelskinstudio.HasSkinStudioDialog),
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		IsOpenAtLogin:                bind0R(s, deskupdater.IsOpenAtLogin),
		MemorySummarizeDisabledReason: func() string {
			turnhost.ResolveMemorySummarizeCapability(s, &a.turnHost, "")
			return s.AgentRuntime.MemoryPreview.SummarizeDisabledReason()
		},
		NotifyPopoutWindows:   bind0(s, deskwin.NotifyPopoutWindows),
		OpenFilePreviewAtLine: func(p string, line int) { panelpreview.OpenFilePreviewAtLine(s, &a.panels.preview, p, line) },
		OpenHookRunsModal:     bind1(s, turnhost.OpenHookRunsModal),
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
		SyncSessionModelAndEffortOnSwitch: syncModelEffort,
		ToggleCmdK:                        bind0(s, deskoverlays.ToggleCmdK),
		ToggleOpenAtLogin:                 bind1(s, deskupdater.ToggleOpenAtLogin),
	}
}

func (a *app) wirePanelHosts() {
	s := &a.App
	syncPanelPersist, notifyPopout := bind0(s, deskwin.SyncCurrentSessionPanelPersistence), bind0(s, deskwin.NotifyPopoutWindows)
	editorTheme, replyMdTheme := bind2R(s, chatmd.PlumeEditorTheme), bind1R(s, chatmd.ReplyMarkdownTheme)
	closePanelWin := bind2H(s, &a.desktop.windows, deskwin.ClosePanelWindow)
	forceCloseTab := func(id int) { panelframe.ForceClosePanelTab(s, &a.panels.frame, id) }
	openPreview := func(path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, path) }
	openPreviewLine := func(path string, line int) { panelpreview.OpenFilePreviewAtLine(s, &a.panels.preview, path, line) }
	docMdOpts := bind4H(s, &a.chat.markdown, chatmd.ConfigureDocumentMarkdownOptions)

	a.panels.files = panelfiles.Host{
		ClosePanelWindow:                   closePanelWin,
		CurrentScope:                       bind0R(s, sidebarproj.CurrentScope),
		ForceClosePanelTab:                 forceCloseTab,
		NotifyPopoutWindows:                notifyPopout,
		OpenFilePreview:                    openPreview,
		PreviewRelPath:                     bind1R(s, panelpreview.PreviewRelPath),
		PromoteChatWorkspace:               func(sid, dir string) { sidebarproj.PromoteChatWorkspace(s, &a.sidebar.projects, sid, dir) },
		RefreshGitStatusFor:                bind2(s, sidebarproj.RefreshGitStatusFor),
		StartTerminal:                      func(tab *state.PanelTab) { panelterminal.StartTerminal(s, &a.panels.terminal, tab) },
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
	}
	a.panels.preview = panelpreview.Host{
		BuildPreviewFileTree: func(kp string, st *state.FilesPanelState, openPath string, onPick func(string), p theme.Palette) {
			panelfiles.BuildPreviewFileTree(s, &a.panels.files, kp, st, openPath, onPick, p)
		},
		ConfigureDocumentMarkdownOptions:   docMdOpts,
		NotifyPopoutWindows:                notifyPopout,
		OpenFilesPanel:                     func() { panelfiles.OpenFilesPanel(s, &a.panels.files) },
		OpenURL:                            a.openURL,
		PlumeEditorTheme:                   editorTheme,
		PreparePreviewFileTree:             bind4H(s, &a.panels.files, panelfiles.PreparePreviewFileTree),
		ReplyMarkdownTheme:                 replyMdTheme,
		RequestDeliveryUndo:                func(sid, cwd, tk, sp string, ids []string) { turnhost.RequestDeliveryUndo(s, sid, cwd, tk, sp, ids) },
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
	}
	a.panels.git = panelgit.Host{
		CreateAndSwitchGitBranch: func(cwd, target string) {
			sidebarproj.CreateAndSwitchGitBranch(s, &a.sidebar.projects, cwd, target)
		},
		CreateTurnModel:             bind1R(s, setproviders.CreateTurnModel),
		LoadBranchesFor:             func(cwd string) { sidebarproj.LoadBranchesFor(s, &a.sidebar.projects, cwd) },
		NotifyPopoutWindows:         notifyPopout,
		OpenFilePreview:             openPreview,
		PlumeEditorTheme:            editorTheme,
		RefreshGitStatusFor:         bind2(s, sidebarproj.RefreshGitStatusFor),
		ResolveComposerModelPricing: a.resolveComposerModelPricing,
		RunOneshotText:              a.runOneshotText,
		SendDiffCommentsToAgent:     bind3(s, shellbuiltin.SendDiffCommentsToAgent),
		SwitchGitBranch: func(cwd, target string) {
			sidebarproj.SwitchGitBranch(s, &a.sidebar.projects, cwd, target)
		},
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
		ClosePanelWindow:                   closePanelWin,
		FocusPreviewPanel:                  func() { panelpreview.FocusPreviewPanel(s, &a.panels.preview) },
		ForceClosePanelTab:                 forceCloseTab,
		HasBlockingNavModal:                bind2HR(s, &a.desktop.bridge, deskbridge.HasBlockingNavModal),
		NewTerminalTab:                     func() *state.PanelTab { return panelframe.NewTerminalTab(s, &a.panels.frame) },
		NotifyPopoutWindows:                notifyPopout,
		OpenFilePreviewAtLine:              openPreviewLine,
		OpenURL:                            a.openURL,
		SyncCurrentSessionPanelPersistence: syncPanelPersist,
		ToggleSidebarClean:                 bind0(s, deskbridge.ToggleSidebarClean),
		ToggleTerminalPanel:                func() { panelframe.TogglePanelKindShortcut(s, &a.panels.frame, state.PanelTerminal) },
	}
	a.panels.skinstudio = panelskinstudio.Host{
		HasModalBackdropOpen: func() bool { return deskbridge.HasModalBackdropOpen(s, &a.desktop.bridge) },
		NotifyPopoutWindows:  notifyPopout,
		ResolvedDarkTarget:   a.resolvedDarkTarget,
		SetThemeSource:       a.setThemeSource,
	}
	a.panels.frame = panelframe.Host{
		Files: &a.panels.files, Git: &a.panels.git, Plan: &a.panels.plan, Preview: &a.panels.preview, Terminal: &a.panels.terminal,
		ClosePanelWindow: closePanelWin, PopoutPanelTab: func(id int) { deskwin.PopoutPanelTab(s, &a.desktop.windows, id) },
		SessionTitleByID: a.sessions.SessionTitleByID, StopSession: a.turns.StopSession, SyncCurrentSessionPanelPersistence: syncPanelPersist,
		OpenBrowserOmnibox:      func(sid, cwd, raw string) { shellbuiltin.OpenBrowserOmnibox(s, sid, cwd, raw) },
		OpenURL:                 a.openURL,
		OpenFilePreview:         openPreview,
		OpenPlanPanel:           a.openPlanPanel,
		OpenImagesLightbox:      func(imgs []llm.Content, idx int) { deskoverlays.OpenContentImagesLightbox(s, imgs, idx) },
		OpenPluginMarket:        func() { s.OpenPluginMarket(); s.Signals.Notify(kit.DomainLayout, kit.DomainSidebar) },
		OpenRailPage:            func(pageID string) { shellbuiltin.OpenRailPage(s, pageID) },
		CollectStartPanePlugins: bind3R(s, shellbuiltin.CollectStartPanePlugins),
		OpenPullRequest:         func(prKey string) { shellbuiltin.OpenPullRequest(s, prKey) },
		OpenSubagentTask:        func(sid, taskID string) { shellbuiltin.OpenSubagentTask(s, sid, taskID) },
		OpenSideChatSession:     func(pid, sideID string) { shellbuiltin.OpenSideChatSession(s, pid, sideID) },
		OpenPreviewArtifact:     func(sid, snapID string) { shellbuiltin.OpenPreviewArtifact(s, sid, snapID) },
	}
}

func (a *app) wireSidebarHosts() {
	s := &a.App
	syncOpenPanels := a.makeSyncOpenPanelsWithBarrier()
	syncModelEffort := func() { chatmodelmenu.SyncSessionModelAndEffortOnSwitch(s, &a.chat.modelmenu) }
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
		OpenTracePanel:                    func(sid string) { panelframe.OpenTracePanel(s, &a.panels.frame, sid) },
		ReloadSessions:                    a.sessions.ReloadSessions,
		RestoreDraft:                      a.sessions.RestoreDraft,
		RestoreSessionPanelState:          func(sid string) { deskwin.RestoreSessionPanelState(s, &a.desktop.windows, sid) },
		SessionDescendants:                bind1R(s, chatmodelmenu.SessionDescendants),
		SetAllProjectsCollapsed:           bind1(s, sidebarproj.SetAllProjectsCollapsed),
		SetGlobalProjectSortMode:          bind1(s, sidebarproj.SetGlobalProjectSortMode),
		SyncSessionModelAndEffortOnSwitch: syncModelEffort,
		WorktreeDeleteWarning:             func(sid string) ([]string, int, string, bool) { return shellbuiltin.WorktreeDeleteWarning(s, sid) },
	}
	a.sidebar.projects = sidebarproj.Host{
		Sessions: &a.sidebar.sessions,
		BuildSessionTreeNodes: func(kp, pid string, nodes []state.SessionTreeNode, roots []string, drag bool, now time.Time, p theme.Palette) {
			sidebarrail.BuildSessionTreeNodes(s, &a.sidebar.rail, kp, pid, nodes, roots, drag, now, p)
		},
		BuildWorktreeComposerBar:          func(p theme.Palette, sid string) { shellbuiltin.BuildWorktreeComposerBar(s, p, sid) },
		SessionHasWorktree:                func(sid string) bool { return shellbuiltin.SessionHasWorktree(s, sid) },
		WorktreePickForProject:            func(pid string) bool { return shellbuiltin.WorktreePickForProject(s, pid) },
		SetWorktreePickForProject:         func(pid string, on bool) { shellbuiltin.SetWorktreePickForProject(s, pid, on) },
		DisposeSessionView:                a.sessions.DisposeSessionView,
		InvalidateAutocompleteCaches:      bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		NotifyPopoutWindows:               bind0(s, deskwin.NotifyPopoutWindows),
		OpenFilesPanelFor:                 func(cwd string, extra []string) { panelfiles.OpenFilesPanelFor(s, &a.panels.files, cwd, extra) },
		OpenGitPanel:                      func() { panelgit.OpenGitPanel(s, &a.panels.git) },
		OpenGitPanelFor:                   func(cwd string) { panelgit.OpenGitPanelFor(s, &a.panels.git, cwd) },
		OpenSession:                       a.sessions.OpenSession,
		ReloadSessions:                    a.sessions.ReloadSessions,
		ShowSession:                       a.sessions.ShowSession,
		SyncOpenPanelsWorkspace:           syncOpenPanels,
		SyncSessionModelAndEffortOnSwitch: syncModelEffort,
		OnWorkspaceMutated:                func(cwd string, paths ...string) { a.notifyWorkspaceMutated(cwd, paths...) },
	}
	a.sidebar.rail = sidebarrail.Host{
		Projects:                      &a.sidebar.projects,
		Sessions:                      &a.sidebar.sessions,
		HasModalBackdropOpen:          func() bool { return deskbridge.HasModalBackdropOpen(s, &a.desktop.bridge) },
		HasUpdateIndicator:            bind0R(s, deskupdater.HasUpdateIndicator),
		IsSessionHighlightedInSidebar: bind1R(s, deskwin.IsSessionHighlightedInSidebar),
		OpenPluginSettings:            bind1(s, setdialog.OpenPluginSettings),
		OpenSession:                   a.sessions.OpenSession,
		OpenSkinStudio:                func() { panelskinstudio.OpenSkinStudio(s, &a.panels.skinstudio) },
		OpenUpdateDialog:              bind0(s, deskupdater.OpenUpdateDialog),
		SessionWorktreeMark:           func(sid string) (string, bool, bool, bool) { return shellbuiltin.SessionWorktreeMark(s, sid) },
		StepHistory:                   a.sessions.StepHistory,
		ToggleCmdK:                    bind0(s, deskoverlays.ToggleCmdK),
		ToggleSidebarClean:            bind0(s, deskbridge.ToggleSidebarClean),
		UnreadNotificationCount:       func() int { return deskoverlays.UnreadNotificationCount(s, &a.desktop.overlays) },
		UpdateProgressRatio:           bind0R(s, deskupdater.UpdateProgressRatio),
	}
	a.sessions.SidebarProj, a.sessions.SidebarSess, a.turns.SidebarSess = &a.sidebar.projects, &a.sidebar.sessions, &a.sidebar.sessions
	a.wireSessionSyncBarrier()
}

func (a *app) runOneshotText(ctx context.Context, model state.ComposerModel, sessionID, cwd, systemPrompt, userPrompt string) (string, pluginapi.EngineTurnUsage, error) {
	if a == nil || a.turns == nil {
		return "", pluginapi.EngineTurnUsage{}, errors.New("turn controller unavailable")
	}
	ctx = cmp.Or(ctx, context.Background())
	var store *session.Store
	var turnAgent *agent.Kernel
	if a.RT != nil {
		store, turnAgent = a.RT.Store, a.RT.Agent
	}
	var turnModel agent.Model
	var pricing *llm.ModelPricing
	if !enginecaps.IsExternalEngine(model) {
		if !a.RT.CallUI(ctx, func() {
			turnModel = setproviders.CreateTurnModel(&a.App, model)
			pricing = a.resolveComposerModelPricing(model)
		}) {
			return "", pluginapi.EngineTurnUsage{}, cmp.Or(ctx.Err(), errors.New("ui thread unavailable"))
		}
	}
	eng := a.turns.TurnEngineFor(model, store, turnAgent, turnModel, pricing, nil)
	return eng.RunOneshotText(ctx, sessionID, cwd, model.ModelID, systemPrompt, userPrompt)
}

func (a *app) engineSlashCommands(agentID, cwd string) []commands.Entry {
	if a == nil {
		return nil
	}
	if rt := a.pluginRT.Load(); rt != nil {
		return mapEngineSlashCommands(rt.EngineSlashCommandsForCWD(agentID, cwd))
	}
	return nil
}

func (a *app) bindExternalEngineModels(pluginRT *pluginruntime.Runtime) {
	if pluginRT != nil {
		a.bindAgentRegistryModels(pluginRT.AgentRegistry(), pluginRT.CatalogVersion)
	}
}

func (a *app) bindAgentRegistryModels(reg *extproviders.AgentRegistry, catalogVersion func() uint64) {
	rt := a.RT
	if reg == nil {
		return
	}
	a.settings.providers.ExternalEngines = &setproviders.ExternalEngineSource{
		CatalogVersion: catalogVersion,
		RegistryGen:    reg.Generation,
		WarmupAll:      func() { _ = reg.AllEngineModels() },
		Snapshot: func() (out []setproviders.ExternalEngineModel, unloaded bool) {
			for _, ag := range reg.ListAgents() {
				if ag.Builtin || ag.ModelMode == pluginapi.EngineModelModeHostModels {
					continue
				}
				cached := reg.CachedModelsForAgent(ag.ID)
				unloaded = unloaded || (len(cached) == 0 && ag.Status == extproviders.AgentStatusIdle)
				for _, em := range cached {
					out = append(out, setproviders.ExternalEngineModel{
						AgentID: em.AgentID, PluginID: em.PluginID, EngineID: em.EngineID, AgentName: em.AgentName, Icon: em.Icon,
						ModelMode: em.ModelMode, Capabilities: em.Capabilities, NativeTools: em.NativeTools, Model: em.Model,
					})
				}
			}
			return out, unloaded
		},
	}
	reg.OnChanged(func(_ string) {
		rt.Dispatch(func() { setproviders.OnExternalEnginesChanged(&a.App, &a.settings.providers) })
	})
}
