// wire_desktop.go 在壳层装配 desktop 垂直业务域（annotate/onboarding/updater/bridge/overlays/windows/stage）与根级拖放处理。
package shell

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	deskannotate "plume/internal/app/desktop/annotate"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskonboarding "plume/internal/app/desktop/onboarding"
	introhost "plume/internal/app/desktop/onboarding/foxintro"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskstage "plume/internal/app/desktop/stage"
	deskupdater "plume/internal/app/desktop/updater"
	deskwin "plume/internal/app/desktop/windows"
	panelfiles "plume/internal/app/panel/files"
	panelframe "plume/internal/app/panel/frame"
	panelgit "plume/internal/app/panel/git"
	panelpreview "plume/internal/app/panel/preview"
	panelterminal "plume/internal/app/panel/terminal"
	setdialog "plume/internal/app/settings/dialog"
	setstorage "plume/internal/app/settings/storage"
	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
)

func (a *app) wireDesktopHosts() {
	s := &a.App
	// 预先捕获不可变的 RT 与默认保存框句柄，确保 annotate 后台协程不直接读取主线程独占字段。
	rt := s.RT
	saveDlg := s.Host.SaveFileDialog
	if saveDlg == nil {
		saveDlg = mygo.Dialog.Save
	}
	a.desktop.annotate = deskannotate.Host{
		ApplyComposerDraft: a.sessions.ApplyComposerDraft,
		AttachFallbackPNG: func(sessionID, outName string, raw []byte) error {
			att, err := deskmedia.SaveImageAttachment(s, outName, raw, "image/png")
			if err != nil {
				return err
			}
			sid := strings.TrimSpace(sessionID)
			if sid == "" {
				sid = s.ActiveSessionID()
			}
			draft := s.SnapshotSessionDraft(sid)
			draft.Attachments = append(draft.Attachments, att)
			s.UpdateSessionDraft(sid, draft)
			return nil
		},
		PushToast: s.PushToast,
		CloseLightbox: func() bool {
			if !s.MainWindow().Lightbox.IsOpen() {
				return false
			}
			s.CloseImageLightbox()
			return true
		},
		MediaDir:       func() string { return deskmedia.MediaDir(s) },
		SaveFileDialog: saveDlg,
		PostUI: func(fn func()) {
			if rt != nil {
				rt.PostUI(fn)
			}
		},
	}
	a.desktop.onboarding = deskonboarding.Host{
		SetGlobalShortcutsSuspended: func(suspended bool) {
			if a.screenHost != nil {
				a.screenHost.SetShortcutsSuspended(suspended)
			}
		},
		BuildWindowsCaptionButtons: bind1H(s, &a.desktop.bridge, deskbridge.BuildWindowsCaptionButtons),
		WatchReduceMotion:          s.WatchReduceMotion,
		IsOpen:                     func() bool { return s.MainWindow().IsOnboardingOpen() },
		WatchOpen:                  func() bool { return s.MainWindow().WatchOnboardingOpen() },
		SetOpen:                    func(open bool) { s.MainWindow().SetOnboardingOpen(open) },
		PrepareOpen: func() {
			mainWin := s.MainWindow()
			mainWin.CloseTransientPopovers()
			s.CloseSettings()
			mainWin.CmdK.Close()
		},
		CompleteOnboarding: func() {
			if !s.Prefs.OnboardingCompleted() {
				s.Prefs.SetOnboardingCompleted(true)
				s.SavePreferences()
			}
		},
	}
	a.desktop.updater = deskupdater.Host{
		OpenURL:              a.actions.OpenURL,
		ResolvedThemePalette: bind0HR(s, &a.appearanceHost, appearancehost.ResolvedThemePalette),
	}
	a.desktop.bridge = a.buildDesktopBridgeHost()
	prevOverlays := a.desktop.overlays
	a.desktop.overlays = a.buildDesktopOverlaysHost()
	a.desktop.overlays.PreserveRuntimeStateFrom(&prevOverlays)
	a.desktop.windows = a.buildDesktopWindowsHost()
	a.desktop.stage = deskstage.Host{
		IsPanelOpen:                 func() bool { return a.panelCtrl.IsPanelOpen() },
		OnPaneFocusChanged:          a.sessions.PublishPaneFocusChanged,
		OnWorkspaceChanged:          func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
		PreserveSplitPanelOpenState: func(prevOpen, enteredSplit bool) { a.panelCtrl.PreserveSplitOpenStateQuiet(prevOpen, enteredSplit) },
		RestoreSessionPanelState: func(sid string) {
			a.panelCtrl.ActivateScopeQuiet(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid})
		},
		SaveCurrentSessionPanelState: func() { a.panelCtrl.PersistScope(s.CurrentID) },
		SessionActions:               a.sessions,
		SetSessionActivity:           bind2(s, sidebarsess.SetSessionActivity),
		SyncOpenPanelsWorkspace:      a.sidebar.projects.SyncOpenPanelsWorkspace,
		SyncStageGeometry:            a.syncStageGeometryForCurrentSession,
	}
	a.stage = deskstage.New(s, &a.desktop.stage)
	a.stage.Mount()
}

func (a *app) handleRootFileDrop(files []string) {
	if len(files) == 0 || a.hasModalBackdropOpen() {
		return
	}
	target := a.ActivePane()
	if target != nil && !target.IsChild() && !target.IsPopout() {
		a.MainWindow().SetConfirmTarget(target.ID, target.SessionID)
		a.sessions.FocusPane(target)
		target.EnsureComposer().ComposerSignals().BumpDraft()
	}
	a.sessions.AttachFilePathsFor(target, files)
}

func (a *app) buildDesktopBridgeHost() deskbridge.Host {
	s := &a.App
	return deskbridge.Host{
		AbortIntroOverlay:        func(reason string) { introhost.Abort(a.foxIntro, reason) },
		CloseAllSessionTerminals: func() { deskwin.CloseAllSessionTerminals(s, &a.desktop.windows) },
		HasAnnotateModalOpen:     func() bool { return deskannotate.WatchActive(&a.desktop.annotate) != nil },
		HasDiagnosticsModalOpen:  bind0R(s, panelframe.HasDiagnosticsModalOpen),
		HasExtensionsModalOpen:   bind0R(s, turnhost.HasExtensionsModalOpen),
		HasFocusedPopoutWindow:   s.HasFocusedPopoutAtomic,
		HasMainGitDialog: func() bool {
			return panelgit.HasMainGitDialog(&a.panels.git, a.panelCtrl.MainTabIDsByKind(statewf.PanelGit))
		},
		HasPluginModalOpen:           a.hasPluginOrCollabModalOpen,
		HasSettingsChildOverlay:      func() bool { return setdialog.HasSettingsChildOverlay(s, &a.settings.dialog) },
		HasSettingsModalOverlay:      func() bool { return setdialog.HasSettingsModalOverlay(s, &a.settings.dialog) },
		IsFoxIntroActive:             func() bool { return a.foxIntro != nil && a.foxIntro.IsActive() },
		IsOpenAtLogin:                bind0R(s, deskupdater.IsOpenAtLogin),
		NotifyPopoutWindows:          a.notifyPopoutWindows,
		OnMainWindowFocused:          a.onMainWindowFocused,
		OpenAboutAndCheckUpdates:     bind0(s, deskupdater.OpenAboutAndCheckUpdates),
		OpenLooseNewChat:             a.sessions.OpenLooseNewChat,
		OpenSession:                  a.sessions.OpenSession,
		RefreshPopoutTitles:          func(locale string) { deskwin.RefreshPopoutWindowTitles(s, &a.desktop.windows, locale) },
		SaveCurrentSessionPanelState: func() { a.panelCtrl.PersistScope(s.CurrentID) },
		StartAutoUpdateLoop:          bind1(s, deskupdater.StartAutoUpdateLoop),
		ToggleOpenAtLogin:            bind1(s, deskupdater.ToggleOpenAtLogin),
		TogglePanelKindShortcut:      func(kind statewf.PanelTabKind) { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) },
		WatchArchivedClearConfirm:    a.settings.storage.WatchArchivedClearConfirm,
		WatchKnowledgeDialog: func() bool {
			return deskoverlays.WatchKnowledgeDialog(&a.desktop.overlays, s.MainWindow().WindowID)
		},
	}
}

func (a *app) buildDesktopOverlaysHost() deskoverlays.Host {
	s := &a.App
	return deskoverlays.Host{
		OverlayCoreHost: deskoverlays.OverlayCoreHost{
			Builders:                    &a.overlayBuilders,
			Annotate:                    &a.desktop.annotate,
			ChooseSkinStudioSystemTheme: func(src mygo.ThemeSource) { _ = appearancehost.SwitchSystemTheme(s, &a.appearanceHost, src) },
			HasActiveStudioSkin:         bind0R(s, appearancehost.HasActiveSkin),
			NotifyPopoutWindows:         a.notifyPopoutWindows,
			OpenFilePreview:             a.openFilePreview,
			OpenFilePreviewAtTime:       a.openChatVideoPreviewAt,
			OpenLightboxAnnotate: func(src string, fromBubble bool, sid string) {
				deskannotate.Open(&a.desktop.annotate, src, fromBubble, sid)
			},
			OpenURL: a.actions.OpenURL,
		},
		SessionActionsHost: deskoverlays.SessionActionsHost{
			ConfirmRevertMessage:      func() { sessionops.ConfirmRevertMessage(s) },
			ContextManifestForSession: s.ContextManifestForSession,
			ContextUsageForSession:    bind1HR2(s, &a.chat.composer, chatcomposer.ContextUsageForSession),
			CurrentContextUsage: func() (statediag.ContextUsageInfo, bool) {
				return chatcomposer.CurrentContextUsage(s, &a.chat.composer)
			},
			DeleteAllArchivedSessions:    func() { setstorage.DeleteAllArchivedSessions(s, &a.settings.storage) },
			ExecuteDeliveryUndo:          bind0H(s, &a.turnHost, turnhost.ExecuteDeliveryUndo),
			ExecuteRevertWithFiles:       func(undoFiles bool) { turnhost.ExecuteRevertWithFiles(s, &a.turnHost, undoFiles, a.turns.StartTurn) },
			HasPendingApprovalForSession: bind1R(s, chattools.HasPendingApprovalForSession),
			IsSessionVisible:             bind1R(s, deskwin.IsSessionVisible),
			OpenSession:                  a.sessions.OpenSession,
			ProjectNameForSession:        bind1R(s, sidebarsess.ProjectNameForSession),
			RetryLastTurn: func(sid string) {
				if sid == "" {
					sid = s.ActiveSessionID()
				}
				sessionops.RetryLastTurnFor(s, sid, a.turns.TruncateAndRunTurn)
			},
		},
		SessionMetaHost: deskoverlays.SessionMetaHost{
			AddProjectFromDialog: func() { sidebarproj.AddProjectFromDialog(s, &a.sidebar.projects) },
			HandoffToNewSession: func(sid string) {
				turnhost.HandoffContextToNewSession(turnhost.ContextHandoffDeps{
					App:              s,
					SendToSession:    a.turns.SendToSession,
					NewChatInProject: func(pid string) { sidebarproj.NewChatInProject(s, &a.sidebar.projects, pid) },
				}, sid)
			},
			NewChatInProject:    func(pid string) { sidebarproj.NewChatInProject(s, &a.sidebar.projects, pid) },
			OpenSideChatSession: a.nativeCollab.OpenSideChatSession,
			OpenSubagentTask:    a.nativeCollab.OpenSubagentTask,
			SetSessionArchived:  func(id string, archived bool) { sidebarsess.SetSessionArchived(s, &a.sidebar.sessions, id, archived) },
			SetSessionPinned:    func(id string, pinned bool) { sidebarsess.SetSessionPinned(s, &a.sidebar.sessions, id, pinned) },
		},
		PanelNavigationHost: deskoverlays.PanelNavigationHost{
			CollectStartPanePlugins: a.actions.CollectStartPanePlugins,
			HasEnvCommitDialog:      func() bool { return panelgit.HasEnvCommitDialog(&a.panels.git) },
			HasStartPaneMenuOpen:    func() bool { return a.panelCtrl.HasStartPaneMenuOpen() },
			IsPanelAddMenuOpen:      func() bool { return a.panelCtrl.HasAddMenuOpen() },
			IsTerminalPanelActive: func() bool {
				if !a.panelCtrl.IsPanelOpen() {
					return false
				}
				ref, ok := a.panelCtrl.ActiveTab()
				return ok && ref.Kind == string(statewf.PanelTerminal)
			},
			LaunchPanelKind:         func(kind statewf.PanelTabKind) { panelframe.LaunchPanelKind(&a.panels.frame, kind) },
			OpenFilesPanel:          func() { panelfiles.OpenFilesPanel(s, &a.panels.files) },
			OpenGitPanel:            func() { panelgit.OpenGitPanel(s, &a.panels.git) },
			OpenMemoryFilePreview:   bind2(s, turnhost.OpenMemoryFilePreview),
			OpenPlanPanel:           a.openPlanPanel,
			OpenPluginMarket:        a.panels.frame.OpenPluginMarket,
			OpenRailPage:            a.actions.OpenRailPage,
			OpenTasksPanel:          func(id string) { panelframe.OpenTasksPanel(&a.panels.frame, id) },
			TogglePanelKindShortcut: func(kind statewf.PanelTabKind) { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) },
		},
		EnvironmentOpsHost: deskoverlays.EnvironmentOpsHost{
			OpenMemorySettings:          bind0H(s, &a.settings.dialog, setdialog.OpenMemorySettings),
			OpenPersonalizationSettings: bind0H(s, &a.settings.dialog, setdialog.OpenPersonalizationSettings),
			OpenScriptEditor:            bind2H(s, &a.settings.dialog, setdialog.OpenScriptEditor),
			OpenScriptsSettings:         bind1H(s, &a.settings.dialog, setdialog.OpenScriptsSettings),
			PopulateEnvironmentGitHost:  bind2H(s, &a.panels.git, panelgit.PopulateEnvironmentGitHost),
			RevealProjectScript:         bind2(s, turnhost.RevealProjectScript),
			RunProjectScript:            bind4H(s, &a.turnHost, turnhost.RunProjectScript),
			SaveGlobalInstructions:      bind1H(s, &a.settings.dialog, setdialog.SaveGlobalInstructions),
			StopProjectScript:           bind2(s, turnhost.StopProjectScript),
			TriggerEndpointDiscovery:    bind1(s, panelframe.TriggerEndpointDiscoveryForSession),
		},
		PluginSlotsHost:           a.desktopOverlaysPluginSlots(),
		WatchArchivedClearConfirm: a.settings.storage.WatchArchivedClearConfirm,
	}
}

func (a *app) buildDesktopWindowsHost() deskwin.Host {
	s := &a.App
	return deskwin.Host{
		WindowChromeHost: deskwin.WindowChromeHost{
			Bridge:               &a.desktop.bridge,
			Overlays:             &a.desktop.overlays,
			ActiveSkinOverride:   bind0R(s, appearancehost.ActiveSkinOverride),
			BuildBackdropLayer:   bind1H(s, &a.appearanceHost, appearancehost.BuildBackdropLayer),
			EffectiveDarkTarget:  func() bool { return appearancehost.EffectiveDarkTarget(s, &a.appearanceHost) },
			ResolvedDarkTarget:   bind0R(s, appearancehost.ResolvedDarkTarget),
			ResolvedThemePalette: bind0HR(s, &a.appearanceHost, appearancehost.ResolvedThemePalette),
			OnWorkspaceChanged:   func() { sidebarproj.OnWorkspaceChanged(s, &a.sidebar.projects) },
			SyncStageGeometry:    a.syncStageGeometryForCurrentSession,
		},
		SessionPopoutHost: deskwin.SessionPopoutHost{
			BuildChatPaneFor: func(_ *state.WindowScope, ps *state.PaneScope) {
				if ps != nil {
					chattranscript.BuildChatPaneFor(s, &a.chat.transcript, ps.Pane)
				}
			},
			BuildChatTitleControlFor: func(_ *state.WindowScope, sessionID string, ps *state.PaneScope) {
				var cp *pane.ChatPane
				if ps != nil {
					cp = ps.Pane
				}
				a.sessions.BuildChatTitleControlForPane(sessionID, cp)
			},
			BuildComposerFor: func(_ *state.WindowScope, ps *state.PaneScope) {
				if ps != nil {
					chatcomposer.BuildComposerFor(s, &a.chat.composer, ps.Pane)
				}
			},
			OpenCommandsSettings: bind0H(s, &a.settings.dialog, setdialog.OpenCommandsSettings),
			SessionActions:       a.sessions,
		},
		SessionTurnHost: deskwin.SessionTurnHost{
			ApplySessionProjectForClear: bind1(s, chatcomposer.ApplySessionProjectForClear),
			ExecuteCompactForSession:    a.turns.ExecuteCompactForSession,
			ExpandComposerForSessionAsync: func(sid, raw string, onDone func(string, commands.Delivery, string)) (string, commands.Delivery, string, bool) {
				return chatcomposer.ExpandComposerForSessionAsync(s, sid, raw, onDone)
			},
			ModelForSession:                  s.ModelForSession,
			SendMessageToViewWithDelivery:    a.turns.SendMessageToViewWithDelivery,
			ExecuteSlashPlanFor:              bind4(s, turnhost.ExecuteSlashPlanFor),
			OnHumanComposerAccepted:          a.turns.GrantPeerSessionsFromRaw,
			TryAnswerPendingQuestionFromChat: bind2HR(s, &a.turnHost, turnhost.TryAnswerPendingQuestionFromChat),
		},
		PanelPopoutMetaHost: deskwin.PanelPopoutMetaHost{
			DetachPanelTab:      func(id int, winID string) (statewf.PanelTabRef, bool) { return a.panelCtrl.Detach(id, winID) },
			DockPanelTab:        func(id int, sc statewf.PanelOwnerKey) (statewf.PanelTabRef, bool) { return a.panelCtrl.Dock(id, sc) },
			ClosePanelTab:       func(tabID int, force bool) { a.panelCtrl.Close(tabID, force) },
			DeleteSessionPanels: func(sessionID string) { a.panelCtrl.DeleteSession(sessionID) },
			CloseAllPanels:      func() { a.panelCtrl.CloseAll() },
			BindPopoutWebViewFactory: func(tabID int, newWV func(mygo.WebViewOptions) (*mygo.WebView, error)) {
				a.panelCtrl.BindPopoutWebViewFactory(tabID, newWV)
			},
			RefreshPreviewTab: func(tabID int) { panelpreview.RefreshTabIfChanged(s, &a.panels.preview, tabID) },
			BuildSinglePanelTabContent: func(_ *state.WindowScope, ref statewf.PanelTabRef, frozenTermW float32) {
				panelframe.BuildSinglePanelTabContent(&a.panels.frame, ref, frozenTermW)
			},
			PanelTabLabel:             func(ref statewf.PanelTabRef, m locales.Messages) string { return a.panelCtrl.TabLabelFor(ref, m) },
			PanelTabIcon:              func(ref statewf.PanelTabRef) *ui.SVG { return a.panelCtrl.TabIconFor(ref) },
			PanelTabMeta:              a.panelTabMeta,
			PanelTabNeedsCloseConfirm: func(tabID int) bool { return panelterminal.NeedsCloseConfirm(s, &a.panels.terminal, tabID) },
			PanelTabHasGitDialog:      func(tabID int) bool { return panelgit.TabHasDialog(&a.panels.git, tabID) },
		},
		PluginSlotsHost: a.desktopWindowsPluginSlots(),
	}
}
