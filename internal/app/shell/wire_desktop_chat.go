// wire_desktop_chat.go 在壳层装配 desktop 与 chat 垂直业务域的局部 Host 结构体，分担主装配文件规模。
package shell

import (
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmd "plume/internal/app/chat/markdown"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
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
	panelskinstudio "plume/internal/app/panel/skinstudio"
	panelterminal "plume/internal/app/panel/terminal"
	setdialog "plume/internal/app/settings/dialog"
	setproviders "plume/internal/app/settings/providers"
	setstorage "plume/internal/app/settings/storage"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *app) wireDesktopHosts() {
	s := &a.App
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
		OpenMemoryFilePreview:        bind2(s, turnhost.OpenMemoryFilePreview),
		OpenPlanPanel: func(c *ui.Context, sid, reqID, title, filePath, md string) {
			panelplan.OpenPlanPanel(s, &a.panels.plan, c, sid, reqID, title, filePath, md)
		},
		OpenScriptEditor:           bind2(s, setdialog.OpenScriptEditor),
		OpenScriptsSettings:        bind1(s, setdialog.OpenScriptsSettings),
		OpenSession:                a.sessions.OpenSession,
		OpenSkinStudioPanel:        func(c *ui.Context) { panelskinstudio.OpenSkinStudioPanel(s, &a.panels.skinstudio, c) },
		OpenTasksPanel:             func(c *ui.Context, id string) { panelframe.OpenTasksPanel(s, &a.panels.frame, c, id) },
		OpenTracePanel:             func(c *ui.Context, sid string) { panelframe.OpenTracePanel(s, &a.panels.frame, c, sid) },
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

func (a *app) wireChatHosts() {
	s := &a.App
	notifyPopout := bind0(s, deskwin.NotifyPopoutWindows)
	openFilePreview := func(c *ui.Context, path string) { panelpreview.OpenFilePreview(s, &a.panels.preview, c, path) }
	openFilePreviewAtLine := func(c *ui.Context, filePath string, line int) {
		panelpreview.OpenFilePreviewAtLine(s, &a.panels.preview, c, filePath, line)
	}
	mediaThumb := bind2R2(s, deskmedia.MediaThumbBitmapState)
	hasModalBackdrop := func() bool { return deskbridge.HasModalBackdropOpen(s, &a.desktop.bridge) }
	continueCurrent := func() { sessionops.ContinueSession(s, &a.chat.modelmenu, s.CurrentID, a.turns.StartTurn) }
	continueSession := func(sid string) { sessionops.ContinueSession(s, &a.chat.modelmenu, sid, a.turns.StartTurn) }
	reqEditResend := func(app *state.App, sid string, msg *state.ChatMessage, edited string, fb sessionops.TruncateAndRunFn) {
		turnhost.RequestEditResendWithFilesFor(app, &a.turnHost, sid, msg, edited, fb)
	}
	simpleRevertFor := func(c *ui.Context, sid string, msg *state.ChatMessage, isLastUser bool) {
		sessionops.RequestRevertMessageSimpleFor(s, c, sid, msg, isLastUser, func(c *ui.Context) { sessionops.ConfirmRevertMessage(s, c) })
	}
	reqRevertFor := func(c *ui.Context, sid string, msg *state.ChatMessage, isLastUser bool) {
		turnhost.RequestRevertWithFilesFor(s, c, sid, msg, isLastUser, simpleRevertFor)
	}

	a.chat.filelink = chatfilelink.Host{
		NotifyPopoutWindows:   notifyPopout,
		OpenFilePreviewAtLine: openFilePreviewAtLine,
		PreviewRelPath:        bind1R(s, panelpreview.PreviewRelPath),
	}
	a.chat.modelmenu = chatmodelmenu.Host{
		NotifyPopoutWindows: notifyPopout,
		ProjectModelOverrideFor: func(cwd string) chatmodelmenu.ProjectModelOverride {
			cfg := sidebarproj.EffectiveProjectConfigFor(s, cwd)
			return chatmodelmenu.ProjectModelOverride{
				DefaultModel:      cfg.Effective.DefaultModel,
				Thinking:          cfg.Effective.Thinking,
				FavoriteModels:    cfg.Effective.FavoriteModels,
				HasFavoriteModels: cfg.Effective.HasFavoriteModels,
			}
		},
		ReloadSessions:        a.sessions.ReloadSessions,
		ReplaceSessionSummary: bind1(s, sidebarsess.ReplaceSessionSummary),
		StartTurn:             a.turns.StartTurn,
	}
	a.chat.markdown = chatmd.Host{
		FileLink:              &a.chat.filelink,
		DismissChoiceCard:     func(sid, cardKey string) { turnhost.DismissChoiceCard(s, sid, cardKey) },
		OpenFilePreviewAtLine: openFilePreviewAtLine,
		OpenMarkdownImageLightbox: func(sid, paneID, cwd string, msgID int, clickedDest, clickedAlt string) {
			deskmedia.OpenMarkdownImageLightbox(s, sid, paneID, cwd, msgID, clickedDest, clickedAlt)
		},
		OpenSingleMarkdownImageLightbox: bind4(s, deskoverlays.OpenSingleMarkdownImageLightbox),
		RunCommandInTerminal:            func(c *ui.Context, raw string) { panelterminal.RunCommandInTerminal(s, &a.panels.terminal, c, raw) },
		SendChoiceCardMessage: func(c *ui.Context, cardKey, text string) {
			turnhost.SendChoiceCardMessageFor(s, &a.turnHost, c, s.CurrentID, cardKey, text)
		},
		SendChoiceCardMessageFor: func(c *ui.Context, sid, cardKey, text string) {
			turnhost.SendChoiceCardMessageFor(s, &a.turnHost, c, sid, cardKey, text)
		},
	}
	a.chat.cards = chattranscript.CardsHost{
		ContinueCurrent:       continueCurrent,
		ContinueSession:       continueSession,
		MediaThumbBitmapState: mediaThumb,
		OpenFilePreview:       openFilePreview,
		OpenReviewPanel: func(c *ui.Context, sid, cwd, turnKey, title, singleFile string, sum filechanges.Summary) {
			panelpreview.OpenReviewPanel(s, &a.panels.preview, c, sid, cwd, turnKey, title, singleFile, sum)
		},
		OpenSession:      a.sessions.OpenSession,
		PlumeEditorTheme: bind2R(s, chatmd.PlumeEditorTheme),
		RequestDeliveryUndo: func(sid, cwd, turnKey, singlePath string, changeIDs []string) {
			turnhost.RequestDeliveryUndo(s, sid, cwd, turnKey, singlePath, changeIDs)
		},
		RetryTurnFromTodo: func(_ *ui.Context) { a.Overlays.RetryConfirm = true },
		StopCurrent:       a.turns.StopCurrent,
		StopSession:       a.turns.StopSession,
	}
	a.chat.tools = chattools.Host{
		Markdown: &a.chat.markdown,
		BuildThinkingBlock: func(c *ui.Context, sv *state.SessionView, m *state.ChatMessage, live bool, p theme.Palette) {
			chattranscript.BuildThinkingBlock(s, &a.chat.transcript, c, sv, m, live, p)
		},
		EffectivePermission:    bind0R3(s, sidebarproj.EffectivePermission),
		EffectivePermissionFor: a.turns.EffectivePermissionFor,
		HasAnyOverlayOpen:      a.hasAnyOverlayOpen,
		HasModalBackdropOpen:   hasModalBackdrop,
		OpenFilePreview:        openFilePreview,
		OpenPlanPanel: func(c *ui.Context, sid, reqID, title, filePath, md string) {
			panelplan.OpenPlanPanel(s, &a.panels.plan, c, sid, reqID, title, filePath, md)
		},
		OpenSession:             a.sessions.OpenSession,
		OpenTasksPanel:          func(c *ui.Context, id string) { panelframe.OpenTasksPanel(s, &a.panels.frame, c, id) },
		PanelFocusWithin:        func(c *ui.Context) bool { return panelframe.PanelFocusWithin(s, c) },
		RefreshProjectConfigFor: func(cwd string) { sidebarproj.RefreshProjectConfigFor(s, &a.sidebar.projects, cwd) },
		ResolveAskUser:          func(id string, reply statewf.AskUserReply) { turnhost.ResolveAskUser(s, id, reply) },
		ResolvePlanApproval:     func(id string, reply statewf.PlanReply) { turnhost.ResolvePlanApproval(s, id, reply) },
		SessionTitleByID:        a.sessions.SessionTitleByID,
	}
	a.chat.running = chatrun.Host{
		ModelMenu: &a.chat.modelmenu,
		BuildComposer: func(c *ui.Context, p theme.Palette, centered bool) {
			chatcomposer.BuildComposer(s, &a.chat.composer, c, p, centered)
		},
	}
	a.chat.composer = chatcomposer.Host{
		ModelMenu:                 &a.chat.modelmenu,
		Running:                   &a.chat.running,
		Tools:                     &a.chat.tools,
		Cards:                     &a.chat.cards,
		BuildSetupStatusBar:       bind2(s, setdialog.BuildSetupStatusBar),
		BuildComposerExtWidgets:   func(c *ui.Context, p theme.Palette) { turnhost.BuildComposerExtWidgets(s, &a.turnHost, c, p) },
		BuildComposerWorkspaceBar: bindOverlay2(s, &a.sidebar.projects, sidebarproj.BuildComposerWorkspaceBar),
		EffectivePermissionLabelFor: func(m locales.Messages, cwd string) string {
			eff, _, _ := a.turns.EffectivePermissionFor(cwd)
			return chattools.PermissionModeLabelFor(m, eff)
		},
		AddAttachmentsFromDialogFor: a.sessions.AddAttachmentsFromDialogFor,
		AddAttachmentsFromDialog:    a.sessions.AddAttachmentsFromDialog,
		TryPasteClipboardImageFor:   a.sessions.TryPasteClipboardImageFor,
		TryPasteClipboardImage:      a.sessions.TryPasteClipboardImage,
		RemoveQuote:                 a.sessions.RemoveQuote,
		MediaThumbBitmapState:       mediaThumb,
		OpenFilePreview:             openFilePreview,
		CopyImageToClipboard:        bind2R(s, deskmedia.CopyMediaImageToClipboard),
		CurrentScopeRoots: func() []string {
			scope := sidebarproj.CurrentScope(s)
			var roots []string
			if scope.CWD != "" {
				roots = append(roots, scope.CWD)
			}
			for _, extra := range scope.ExtraRoots {
				if extra != "" && !slices.Contains(roots, extra) {
					roots = append(roots, extra)
				}
			}
			return roots
		},
		OpenSkinStudioPanel:      func(c *ui.Context) { panelskinstudio.OpenSkinStudioPanel(s, &a.panels.skinstudio, c) },
		SelectSettingsProvider:   bind1(s, setproviders.SelectSettingsProvider),
		OpenCommandsSettings:     bind0(s, setdialog.OpenCommandsSettings),
		DisposeSessionView:       a.sessions.DisposeSessionView,
		ShowSession:              a.sessions.ShowSession,
		OpenSession:              a.sessions.OpenSession,
		SyncSessionWindowDraft:   bind1(s, deskwin.SyncSessionWindowDraftByID),
		PushDraftToSessionWindow: bind2(s, deskwin.PushDraftToSessionWindow),
		NotifyPopoutWindows:      notifyPopout,
		SubmitComposer:           a.turns.SubmitComposer,
		SubmitPopoutComposer: func(sid, raw string, later bool, setText func(string)) {
			deskwin.SubmitPopoutComposer(s, &a.desktop.windows, sid, raw, later, setText)
		},
		SendMessageToViewWithDelivery: a.turns.SendMessageToViewWithDelivery,
		StopSession:                   a.turns.StopSession,
		StopCurrent:                   a.turns.StopCurrent,
		TogglePlanModeFor:             bind2(s, turnhost.TogglePlanModeFor),
		TogglePlanMode:                func(c *ui.Context) { turnhost.TogglePlanModeFor(s, c, s.CurrentID) },
		MoveQueueItem:                 a.turns.MoveQueueItem,
		PromoteQueueItemToSteer:       a.turns.PromoteQueueItemToSteer,
		SendQueueItemNow:              a.turns.SendQueueItemNow,
		RemoveQueueItem:               a.turns.RemoveQueueItem,
		EditQueueItem:                 a.turns.EditQueueItem,
	}
	a.chat.transcript = chattranscript.Host{
		Composer:               &a.chat.composer,
		Markdown:               &a.chat.markdown,
		Running:                &a.chat.running,
		Tools:                  &a.chat.tools,
		Cards:                  &a.chat.cards,
		AddQuote:               a.sessions.AddQuote,
		SyncSessionWindowDraft: bind1(s, deskwin.SyncSessionWindowDraftByID),
		HasModalBackdropOpen:   hasModalBackdrop,
		HasAnyOverlayOpen:      a.hasAnyOverlayOpen,
		AttachFilePathsFor:     a.sessions.AttachFilePathsFor,
		AttachFilePaths:        a.sessions.AttachFilePaths,
		BuildEnvironmentCard: func(c *ui.Context, sv *state.SessionView, width float32, p theme.Palette) {
			deskoverlays.BuildEnvironmentCard(s, &a.desktop.overlays, c, sv, width, p)
		},
		OpenSession:             a.sessions.OpenSession,
		ContinueSession:         continueSession,
		ContinueCurrent:         continueCurrent,
		RequestRevertMessageFor: reqRevertFor,
		RequestRevertMessage:    func(c *ui.Context, msg *state.ChatMessage, isLastUser bool) { reqRevertFor(c, "", msg, isLastUser) },
		BeginInlineEditFor:      func(c *ui.Context, sid string, msg *state.ChatMessage) { sessionops.BeginInlineEditFor(s, c, sid, msg) },
		BeginInlineEdit:         func(c *ui.Context, msg *state.ChatMessage) { sessionops.BeginInlineEditFor(s, c, "", msg) },
		ForkAtMessageFor: func(sid string, msg *state.ChatMessage) {
			sessionops.ForkAtMessageFor(s, sid, msg, a.sessions.OpenSession)
		},
		ForkAtMessage:         func(msg *state.ChatMessage) { sessionops.ForkAtMessageFor(s, "", msg, a.sessions.OpenSession) },
		OpenHookRunsModal:     bind1(s, turnhost.OpenHookRunsModal),
		MediaThumbBitmapState: mediaThumb,
		SubmitInlineEditFor: func(sid string, msg *state.ChatMessage) {
			sessionops.SubmitInlineEditFor(s, &a.chat.modelmenu, sid, msg, reqEditResend, a.turns.TruncateAndRunTurn)
		},
		SubmitInlineEdit: func(msg *state.ChatMessage) {
			sessionops.SubmitInlineEditFor(s, &a.chat.modelmenu, "", msg, reqEditResend, a.turns.TruncateAndRunTurn)
		},
		CancelInlineEdit: sessionops.CancelInlineEdit,
	}
	a.sessions.ChatComposer = &a.chat.composer
	a.sessions.ChatModelMenu = &a.chat.modelmenu
	a.turns.ChatComposer = &a.chat.composer
	a.turns.ChatModelMenu = &a.chat.modelmenu
	a.turns.TurnHost = &a.turnHost
}
