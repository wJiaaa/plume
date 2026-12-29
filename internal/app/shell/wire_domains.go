// wire_domains.go 集中装配设置、右侧面板与侧栏三大垂直业务域的局部 Host 结构体及计划面板回调。
package shell

import (
	"github.com/egoist/mygo/plugins/terminal"

	chatcomposer "plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskupdater "plume/internal/app/desktop/updater"
	deskwin "plume/internal/app/desktop/windows"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelplan "plume/internal/app/panel/plan"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	setappearance "plume/internal/app/settings/appearance"
	setdialog "plume/internal/app/settings/dialog"
	setsessioncards "plume/internal/app/settings/dialog/sessioncards"
	sessionsset "plume/internal/app/settings/dialog/sessions"
	setmodels "plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	setstorage "plume/internal/app/settings/storage"
	appearancehost "plume/internal/app/shell/hosts/appearance"
	collabbridge "plume/internal/app/shell/hosts/collab"
	webbridge "plume/internal/app/shell/hosts/web"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/sidebar/rail/sessioncards"
	sidebarsess "plume/internal/app/sidebar/sessions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// wireNativeHostBridges 在 pluginops 构造前创建 webbridge 与 collabbridge 两个零互斥锁运行期宿主桥。
func (a *app) wireNativeHostBridges() {
	s := &a.App
	a.nativeWeb = webbridge.New(webbridge.Deps{
		App:                s,
		PanelCtrl:          func() *panelframe.Controller { return a.panelCtrl },
		Sessions:           a.sessions,
		Turns:              a.turns,
		ChatTools:          &a.chat.tools,
		LifeCtx:            a.lifecycleCtx,
		MainWindow:         a.mainWin.Load,
		Closing:            a.closing.Load,
		HasWindowFocused:   a.hasAnyWindowFocused,
		WatchModalBackdrop: a.watchModalBackdropOpen,
		PopoutPanelTab:     func(tabID int) { deskwin.PopoutPanelTab(s, &a.desktop.windows, tabID) },
		OpenExternalURL: func(rawURL, sessionID string, forceExternal bool) error {
			return a.actions.DefaultOpenExternalURL(rawURL, sessionID, forceExternal)
		},
	})
	a.nativeCollab = collabbridge.New(collabbridge.Deps{
		App:             s,
		Sessions:        a.sessions,
		Turns:           a.turns,
		SubagentTabs:    a.panels.subagentTabs,
		WorktreeCoord:   a.worktreeCoord,
		PluginRuntime:   a.pluginRT.Load,
		PanelCtrl:       func() *panelframe.Controller { return a.panelCtrl },
		FrameHost:       &a.panels.frame,
		SideChatHost:    &a.panels.sidechat,
		SubagentsHost:   &a.panels.subagents,
		TranscriptHost:  &a.chat.transcript,
		SidebarSessions: &a.sidebar.sessions,
		OpenSplitSession: func(sid string) bool {
			if a.stage != nil && a.stage.OpenSplit(sid) {
				a.sessionCards.RecordViewed(sid)
				return true
			}
			return false
		},
		LifeCtx: a.lifecycleCtx,
		ExternalMentions: func(req stateplugins.MentionQuery, m locales.Messages) []stateplugins.MentionItem {
			if a.actions == nil || a.actions.Commands() == nil {
				return nil
			}
			return a.actions.Commands().MentionItems(req, m)
		},
	})
}

func (a *app) wireSettingsHosts() {
	s := &a.App
	prevProv := a.settings.providers
	prevApp := a.settings.appearance
	prevStor := a.settings.storage
	prevDlg := a.settings.dialog
	a.settings.providers = setproviders.Host{
		EffectiveProjectImageModel: func(cwd string) string { return sidebarproj.EffectiveProjectConfigFor(s, cwd).Effective.ImageModel },
		NotifyPopoutWindows:        a.notifyPopoutWindows,
		ExternalEngines: &setproviders.ExternalEngineSource{
			CatalogVersion: func() uint64 { return 0 },
			RegistryGen:    func() uint64 { return 0 },
			Snapshot:       func() ([]setproviders.ExternalEngineModel, bool) { return nil, false },
			WarmupAll:      func() {},
		},
	}
	a.settings.providers.PreserveRuntimeStateFrom(&prevProv)
	a.settings.models = setmodels.Host{
		ToggleModelStar: bind1(s, chatmodelmenu.ToggleModelStar),
		Providers:       &a.settings.providers,
	}
	a.appearanceHost = appearancehost.Host{
		NotifyPopoutWindows: a.notifyPopoutWindows,
		ResolvedDarkTarget:  bind0R(s, appearancehost.ResolvedDarkTarget),
		SetThemeSource:      bind1H(s, &a.appearanceHost, appearancehost.SetThemeSource),
	}
	a.settings.appearance = setappearance.Host{
		ActiveSkinOverride:   bind0R(s, appearancehost.ActiveSkinOverride),
		ActiveStudioSkinInfo: func() (string, string, bool) { return appearancehost.ActiveSkinDisplayInfo(s) },
		ApplySkinStudioID: func(id *string) bool {
			return appearancehost.ApplyOrClearSkinID(s, &a.appearanceHost, id)
		},
		NotifyPopoutWindows:        a.notifyPopoutWindows,
		ResolvedDarkTarget:         bind0R(s, appearancehost.ResolvedDarkTarget),
		SetFontSmoothingPreference: bind2(s, appearancehost.SetFontSmoothingPreference),
		SetThemeSource:             bind1H(s, &a.appearanceHost, appearancehost.SetThemeSource),
		SetWindowVibrancy:          bind1(s, appearancehost.SetWindowVibrancy),
	}
	a.settings.appearance.PreserveRuntimeStateFrom(&prevApp)
	a.settings.storage = setstorage.Host{
		AppVersionString:          bind0R(s, deskupdater.AppVersionString),
		CancelPendingUpdate:       bind0(s, deskupdater.CancelPendingUpdate),
		CheckForUpdates:           bind1(s, deskupdater.CheckForUpdates),
		CleanupDeletedSessions:    func(ids []string) { a.sessions.CleanupDeletedSessions(ids, nil) },
		ExportAllSQLite:           a.sessions.ExportAllSQLite,
		ForgetSessionScratchAsync: bindVar1(s, sessionops.ForgetSessionScratchAsync),
		GarbageCollectMediaAsync:  bind0(s, deskmedia.GarbageCollectMediaAsync),
		InstallPendingUpdate:      bind0(s, deskupdater.InstallPendingUpdate),
		LocalizedUpdateNotes:      deskupdater.SelectLocalizedNotes,
		OpenURL:                   a.actions.OpenURL,
		PausePendingUpdate:        bind0(s, deskupdater.PausePendingUpdate),
		RelaunchForUpdate:         bind0(s, deskupdater.RelaunchForUpdate),
		ReloadSessions:            a.sessions.ReloadSessions,
		ResumePendingUpdate:       bind0(s, deskupdater.ResumePendingUpdate),
		SetUpdateChannel:          bind1(s, deskupdater.SetUpdateChannel),
		UpdateProgressRatio:       bind0R(s, deskupdater.UpdateProgressRatio),
	}
	a.settings.storage.PreserveRuntimeStateFrom(&prevStor)
	a.settings.dialog = setdialog.Host{
		Appearance:      &a.settings.appearance,
		Models:          &a.settings.models,
		Providers:       &a.settings.providers,
		Storage:         &a.settings.storage,
		Plugins:         a.settingsDialogPluginSlots(),
		Worktree:        a.worktreeCoord,
		BrowserSettings: a.nativeWeb.BuildBrowserSettingsHost(),
		SessionsSettings: sessionsset.Host{
			Stats: a.nativeCollab.PeerStats,
		},
		SpawnSettings:                a.nativeCollab.BuildSpawnSettingsHost(),
		SubagentsSettings:            a.nativeCollab.BuildSubagentSettingsHost(),
		ActiveWorktreeSessionIDs:     a.sessions.ActiveWorktreeSessionIDs,
		ChangeLocale:                 bind1(s, deskbridge.ChangeLocale),
		CurrentChosenLocale:          bind0R(s, deskbridge.CurrentChosenLocale),
		HasBlockingNavModal:          bind2HR(s, &a.desktop.bridge, deskbridge.HasBlockingNavModal),
		HasPluginModalOpen:           a.hasPluginOrCollabModalOpen,
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		IsOpenAtLogin:                bind0R(s, deskupdater.IsOpenAtLogin),
		IsWorktreeSessionRunning:     a.sessions.IsWorktreeSessionRunning,
		MemorySummarizeDisabledReason: func() string {
			turnhost.ResolveMemorySummarizeCapability(s, &a.turnHost, "")
			return s.AgentRuntime.MemoryPreview.SummarizeDisabledReason()
		},
		NotifyPopoutWindows:      a.notifyPopoutWindows,
		OnWorktreeMutated:        a.sessions.OnWorktreeMutated,
		OpenOnboarding:           a.replayFoxIntro,
		OpenSession:              a.sessions.OpenSession,
		OpenSessionDeleteConfirm: func(sum session.Summary) { sidebarsess.OpenSessionDeleteConfirm(s, &a.sidebar.sessions, sum) },
		RevealWorktreeRoot:       func(sid string) error { return a.sessions.RevealWorktreePath(sid, true) },
		SetDefaultPermission:     a.setDefaultPermission,
		SetSessionArchived:       func(id string, archived bool) { sidebarsess.SetSessionArchived(s, &a.sidebar.sessions, id, archived) },
		SetSplitViewEnabled: func(on bool) {
			if a.stage != nil {
				a.stage.SetEnabled(on)
			}
		},
		ToggleCmdK:        bind0(s, deskoverlays.ToggleCmdK),
		ToggleOpenAtLogin: bind1(s, deskupdater.ToggleOpenAtLogin),
	}
	a.settings.dialog.PreserveRuntimeStateFrom(&prevDlg)
}

func (a *app) wirePanelHosts() {
	s := &a.App
	s.Host.HasActiveTerminals = func() bool { return panelterminal.HasAnyLiveTerminal(&a.panels.terminal) }
	editorTheme, replyMdTheme := bind2R(s, chatmd.PlumeEditorTheme), bind1R(s, chatmd.PreviewMarkdownTheme)
	docMdTheme := bind1R(s, chatmd.DocumentMarkdownTheme)
	docMdOpts := bind4H(s, &a.chat.markdown, chatmd.ConfigureDocumentMarkdownOptions)

	a.panels.files = panelfiles.Host{
		CurrentScope:         bind0R(s, sidebarproj.CurrentScope),
		OpenFilePreview:      a.openFilePreview,
		PromoteChatWorkspace: func(sid, dir string) { sidebarproj.PromoteChatWorkspace(s, &a.sidebar.projects, sid, dir) },
		RefreshGitStatusFor:  bind2(s, sidebarproj.RefreshGitStatusFor),
		NotifyPopoutWindows:  a.notifyPopoutWindows,
	}
	a.panels.preview = panelpreview.Host{
		AddFileQuote:                     a.sessions.AddFileQuote,
		ConfigureDocumentMarkdownOptions: docMdOpts,
		HasAnyOverlayOpen:                a.watchAnyOverlayOpen,
		HasModalBackdropOpen:             a.watchModalBackdropOpen,
		OpenURL:                          a.actions.OpenURL,
		PlumeEditorTheme:                 editorTheme,
		ReplyMarkdownTheme:               replyMdTheme,
		RequestDeliveryUndo:              func(sid, cwd, tk, sp string, ids []string) { turnhost.RequestDeliveryUndo(s, sid, cwd, tk, sp, ids) },
		NotifyPopoutWindows:              a.notifyPopoutWindows,
		MatchDocumentViewer: func(req stateplugins.DocumentViewerReq) bool {
			return a.extUI != nil && a.extUI.MatchDocumentViewer(req)
		},
		BuildDocumentViewer: func(req stateplugins.DocumentViewerReq) bool {
			return a.extUI != nil && a.extUI.BuildDocumentViewer(req)
		},
		CleanupDocumentViewer: func(viewerID string) {
			if a.extUI != nil {
				a.extUI.CleanupDocumentViewer(viewerID)
			}
		},
	}
	a.panels.git = panelgit.Host{
		AppendComposerPrompt:        a.sessions.AppendComposerPrompt,
		CreateAndSwitchGitBranch:    func(cwd, target string) { sidebarproj.CreateAndSwitchGitBranch(s, &a.sidebar.projects, cwd, target) },
		CreateTurnModel:             bind1R(s, setproviders.CreateTurnModel),
		LoadBranchesFor:             func(cwd string) { sidebarproj.LoadBranchesFor(s, &a.sidebar.projects, cwd) },
		OpenFilePreview:             a.openFilePreview,
		PlumeEditorTheme:            editorTheme,
		RefreshGitStatusFor:         bind2(s, sidebarproj.RefreshGitStatusFor),
		ResolveComposerModelPricing: bind1HR(s, &a.settings.providers, setproviders.ResolveComposerModelPricing),
		RunOneshotText:              a.turns.RunOneshotText,
		SendDiffCommentsToAgent: func(sessionID, prompt string, fromPopout bool) {
			if fromPopout && s.Host.FocusMainWindow != nil {
				s.Host.FocusMainWindow()
			}
			_ = a.turns.SendDiffCommentsToSession(sessionID, prompt)
		},
		SwitchGitBranch:     func(cwd, target string) { sidebarproj.SwitchGitBranch(s, &a.sidebar.projects, cwd, target) },
		NotifyPopoutWindows: a.notifyPopoutWindows,
	}
	a.panels.plan = panelplan.Host{
		ConfigureDocumentMarkdownOptions: docMdOpts,
		DocumentMarkdownTheme:            docMdTheme,
		PlumeEditorTheme:                 editorTheme,
		ReplyMarkdownTheme:               replyMdTheme,
		NotifyPopoutWindows:              a.notifyPopoutWindows,
	}
	a.wirePlanPanelCallbacks(&a.panels.plan, a.openFilePreview)
	a.panels.terminal = panelterminal.Host{
		NewTerminal:           terminal.New,
		FocusPreviewPanel:     func() { panelpreview.FocusPreviewPanel(s, &a.panels.preview) },
		HasBlockingNavModal:   bind2HR(s, &a.desktop.bridge, deskbridge.HasBlockingNavModal),
		OpenFilePreviewAtLine: a.openFilePreviewAtLine,
		OpenURL:               a.actions.OpenURL,
		ToggleSidebarClean:    bind0(s, deskbridge.ToggleSidebarClean),
		NotifyPopoutWindows:   a.notifyPopoutWindows,
		RunInTerminal: func(req stateplugins.TerminalRunReq, onFallback func(), onError func(error)) bool {
			if a.extUI == nil {
				return false
			}
			return a.extUI.RunInTerminal(req, onFallback, onError)
		},
	}
	a.panels.frame = panelframe.Host{
		Browser: &a.panels.browser, Files: &a.panels.files, Git: &a.panels.git, Plan: &a.panels.plan,
		Preview: &a.panels.preview, SideChat: &a.panels.sidechat, Subagents: &a.panels.subagents,
		Terminal: &a.panels.terminal, WebPreview: &a.panels.webpreview,
		PluginSlotsHost: a.panelFramePluginSlots(),
		ClosePopoutWindowByTabID: func(tabID int, disposeTab bool) {
			deskwin.ClosePanelWindowByTabID(s, &a.desktop.windows, tabID, disposeTab)
		},
		FocusPopoutWindowByTabID: func(tabID int) bool { return deskwin.FocusPanelWindowByTabID(&a.desktop.windows, tabID) },
		PopoutPanelTab:           func(id int) { deskwin.PopoutPanelTab(s, &a.desktop.windows, id) },
		OnPopoutSessionAdopted:   func(oldSID, newSID string) { deskwin.UpdatePopoutSessionOwner(&a.desktop.windows, oldSID, newSID) },
		SyncStageGeometry:        a.syncStageGeometryForCurrentSession,
		OnPanelTabMountSeq:       a.onPanelTabMountSeq,
		SessionActions:           a.sessions, StopSession: a.turns.StopSession,
		OpenURL: a.actions.OpenURL, OpenFilePreview: a.openFilePreview,
		OpenPlanPanel:      a.openPlanPanel,
		OpenImagesLightbox: func(imgs []llm.Content, idx int) { deskoverlays.OpenContentImagesLightbox(s, imgs, idx) },
		OpenPluginMarket: func() {
			s.LeavePluginRailPage()
			s.OpenPluginMarket()
			s.SidebarSignals().BumpShortcuts()
		},
		OpenRailPage:            a.actions.OpenRailPage,
		CollectStartPanePlugins: a.actions.CollectStartPanePlugins,
		OpenSubagentTask:        a.nativeCollab.OpenSubagentTask,
		OpenSideChatSession:     a.nativeCollab.OpenSideChatSession,
		OpenPluginSlot:          a.actions.OpenPluginSlot,
		HasModalBackdropOpen:    a.hasModalBackdropOpen,
		AttachFilePaths:         a.sessions.AttachFilePathsFor,
	}
	a.panelCtrl = panelframe.NewController(s, &a.panels.frame)
	a.nativeCollab.WirePanelHosts()
}

func (a *app) wirePlanPanelCallbacks(h *panelplan.Host, openPreview func(string)) {
	s, carryOn := &a.App, func(sid, p string) {
		if a.turns != nil {
			a.turns.CarryOnSession(sid, p)
		}
	}
	h.OnOpenFile = func(path string) { openPreview(panelplan.ResolveFilePath(s, h, path)) }
	h.OnRetryStep = func(id string) {
		turnhost.TriggerPlanStepAction(s, panelplan.ResolveSessionID(s, h), id, false, carryOn)
	}
	h.OnSkipStep = func(id string) {
		turnhost.TriggerPlanStepAction(s, panelplan.ResolveSessionID(s, h), id, true, carryOn)
	}
	h.OnKeepPlanning = func() { turnhost.TriggerPlanDecision(s, &a.turnHost, panelplan.ResolveSessionID(s, h), false) }
	h.OnApprovePlan = func() { turnhost.TriggerPlanDecision(s, &a.turnHost, panelplan.ResolveSessionID(s, h), true) }
	h.OnOpenTask = a.nativeCollab.OpenSubagentTask
}

func (a *app) wireSidebarHosts() {
	s := &a.App
	prevSess := a.sidebar.sessions
	prevProj := a.sidebar.projects
	prevRail := a.sidebar.rail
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
			a.sessionCards.RecordViewed(sid)
			deskwin.OpenSessionWindow(s, &a.desktop.windows, sid)
		},
		OpenSplitSession: func(sid string) {
			if a.stage != nil && a.stage.OpenSplit(sid) {
				a.sessionCards.RecordViewed(sid)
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
	a.sidebar.sessions.PreserveRuntimeStateFrom(&prevSess)
	a.sidebar.projects.PreserveRuntimeStateFrom(&prevProj)
	a.sidebar.rail.PreserveRuntimeStateFrom(&prevRail)
}
