// wire.go 在壳层装配全部垂直业务域的显式 Host 结构体、OverlayBuilders 与 turnhost.Host。
package shell

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	chattranscript "plume/internal/app/chat/transcript"
	chatcards "plume/internal/app/chat/transcript/cards"
	deskannotate "plume/internal/app/desktop/annotate"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskonboarding "plume/internal/app/desktop/onboarding"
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
	setmodels "plume/internal/app/settings/models"
	setproviders "plume/internal/app/settings/providers"
	setstorage "plume/internal/app/settings/storage"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
)

func bind0(s *state.App, fn func(*state.App)) func()             { return func() { fn(s) } }
func bind0R[R any](s *state.App, fn func(*state.App) R) func() R { return func() R { return fn(s) } }
func bind1[A any](s *state.App, fn func(*state.App, A)) func(A)  { return func(x A) { fn(s, x) } }
func bind1R[A, R any](s *state.App, fn func(*state.App, A) R) func(A) R {
	return func(x A) R { return fn(s, x) }
}
func bind0H[H any](s *state.App, h *H, fn func(*state.App, *H)) func() { return func() { fn(s, h) } }
func bind0HR[H, R any](s *state.App, h *H, fn func(*state.App, *H) R) func() R {
	return func() R { return fn(s, h) }
}
func bind1H[H, A any](s *state.App, h *H, fn func(*state.App, *H, A)) func(A) {
	return func(a A) { fn(s, h, a) }
}
func bind1HR[H, A, R any](s *state.App, h *H, fn func(*state.App, *H, A) R) func(A) R {
	return func(a A) R { return fn(s, h, a) }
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

// wireHosts 按稳定构造顺序一次性装配插件宿主、面板控制器、五大垂直业务域与浮层构建器。
func (a *app) wireHosts() {
	s := &a.App
	a.wirePluginOpsHosts()
	s.Host.PushPanelWindowToast = func(t ui.Toast) bool {
		return deskwin.PushToastToFocusedPanelWindow(s, &a.desktop.windows, t)
	}
	s.Host.IsPanelAddMenuOpen = func() bool { return a.panelCtrl != nil && a.panelCtrl.HasAddMenuOpen() }
	s.Host.ClosePanelAddMenu = func() {
		if a.panelCtrl != nil {
			a.panelCtrl.CloseAddMenu()
		}
	}
	s.Host.IsPluginFooterPopoverOpen = func() bool { return a.extUI.HasFooterPopoverOpen() }
	s.Host.ClosePluginFooterPopover = func() { a.extUI.DismissFooterPopover() }
	a.wireSettingsHosts()
	a.wirePanelHosts()
	a.wireWebRuntime()
	a.bindRailPanelScopeHooks()
	a.wireSidebarHosts()
	a.turns.BindSessionSync()
	s.Host.OnSessionChanged = a.onActiveSessionChanged
	a.wireDesktopHosts()
	a.wireChatHosts()
	a.turnHost = a.buildTurnHost()
	a.wireControllerDeps()
	a.overlayBuilders = deskoverlays.OverlayBuilders{
		BuildSidebarDrawer:                   bind1H(s, &a.sidebar.rail, sidebarrail.BuildSidebarDrawer),
		BuildSidebarShortcutsPicker:          bind0H(s, &a.sidebar.rail, sidebarrail.BuildSidebarShortcutsPicker),
		BuildSessionMenu:                     bind1H(s, &a.sidebar.sessions, sidebarsess.BuildSessionMenuFor),
		BuildGroupMenu:                       bind0H(s, &a.sidebar.sessions, sidebarsess.BuildGroupMenu),
		BuildProjectMenu:                     bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectMenu),
		BuildProjectSortMenu:                 bind0H(s, &a.sidebar.sessions, sidebarsess.BuildProjectSortMenu),
		BuildProjectPickerPopover:            bind1H(s, &a.sidebar.projects, sidebarproj.BuildProjectPickerPopoverFor),
		BuildBranchMenuPopover:               bind1H(s, &a.sidebar.projects, sidebarproj.BuildBranchMenuPopoverFor),
		BuildPermissionMenu:                  bind2H(s, &a.chat.tools, chattools.BuildPermissionMenuFor),
		BuildComposerAutocompletePopover:     bind2H(s, &a.chat.composer, chatcomposer.BuildComposerAutocompletePopoverFor),
		BuildPanelAddMenu:                    func() { panelframe.BuildPanelAddMenu(&a.panels.frame) },
		BuildStartPaneOverlays:               func() { panelframe.BuildStartPaneOverlays(&a.panels.frame) },
		BuildModelMenu:                       bind2H(s, &a.chat.modelmenu, chatmodelmenu.BuildModelMenuFor),
		BuildDiagnosticsOverlays:             func() { panelframe.BuildDiagnosticsOverlays(&a.panels.frame) },
		BuildEnvCommitDialogOverlay:          bind0H(s, &a.panels.git, panelgit.BuildEnvCommitDialogOverlay),
		BuildSettingsOverlay:                 bind0H(s, &a.settings.dialog, setdialog.BuildSettingsOverlay),
		BuildSettingsModelsOverlays:          bind0H(s, &a.settings.models, setmodels.BuildSettingsModelsOverlays),
		BuildCommandsSettingsOverlays:        bind0H(s, &a.settings.dialog, setdialog.BuildCommandsSettingsOverlays),
		BuildPersonalizationSettingsOverlays: bind0H(s, &a.settings.dialog, setdialog.BuildPersonalizationSettingsOverlays),
		BuildScriptsSettingsOverlays:         bind0(s, setdialog.BuildScriptsSettingsOverlays),
		BuildSettingsExtOverlays:             bind0H(s, &a.settings.dialog, setdialog.BuildSettingsExtOverlays),
		BuildExtensionsOverlays:              bind0H(s, &a.turnHost, turnhost.BuildExtensionsOverlays),
		IsUpdateDialogOpen:                   bind0R(s, deskupdater.IsUpdateDialogOpen),
		BuildUpdateDialog:                    bind0H(s, &a.desktop.updater, deskupdater.BuildUpdateDialog),
		IsHeaderUpdatePopoverOpen:            bind0R(s, deskupdater.IsHeaderUpdatePopoverOpen),
		BuildHeaderUpdatePopover:             bind0H(s, &a.desktop.updater, deskupdater.BuildHeaderUpdatePopover),
		BuildSessionRenameDialog:             bind1H(s, &a.sidebar.sessions, sidebarsess.BuildSessionRenameDialogFor),
		BuildSessionDeleteDialog:             bind1H(s, &a.sidebar.sessions, sidebarsess.BuildSessionDeleteDialogFor),
		BuildGroupDialog:                     bind0H(s, &a.sidebar.sessions, sidebarsess.BuildGroupDialog),
		BuildGroupDeleteDialog:               bind0H(s, &a.sidebar.sessions, sidebarsess.BuildGroupDeleteDialog),
		BuildProjectFoldersDialog:            bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectFoldersDialog),
		BuildProjectRemoveDialog:             bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectRemoveDialog),
		BuildProjectCreateDialog:             bind0H(s, &a.sidebar.projects, sidebarproj.BuildProjectCreateDialog),
		BuildFullAccessConfirmDialog:         bind1H(s, &a.chat.tools, chattools.BuildFullAccessConfirmDialogFor),
		BuildStorageAndArchiveConfirmDialogs: bind1H(s, &a.settings.storage, setstorage.BuildStorageAndArchiveConfirmDialogsFor),
		BuildTerminalCloseConfirmDialog:      bind1H(s, &a.panels.terminal, panelterminal.BuildTerminalCloseConfirmDialogFor),
		BuildTerminalRenameDialog:            bind1H(s, &a.panels.terminal, panelterminal.BuildTerminalRenameDialogFor),
		BuildFilesConfirmDialogs:             bind1H(s, &a.panels.files, panelfiles.BuildFilesConfirmDialogsFor),
		BuildFileCandidatesPopover:           bind1H(s, &a.chat.filelink, chatfilelink.BuildFileCandidatesPopoverFor),
		BuildModelSwitchConfirmDialog:        bind1H(s, &a.chat.modelmenu, chatmodelmenu.BuildModelSwitchConfirmDialogFor),
		BuildPluginNativeOverlays:            func() { a.extUI.BuildNativeSlotOverlays() },
		BuildSidebarHoverCard:                bind1H(s, &a.sidebar.sessions, sidebarsess.BuildSidebarHoverCard),
		BuildSidebarCarriedPill:              bind0(s, sidebarproj.BuildSidebarCarriedPill),
	}
}

// wireControllerDeps 在全部业务域 Host、a.stage、a.panelCtrl 与 a.turnHost 构造完成后，
// 对 a.sessions.Deps 与 a.turns.Deps 做单点一次性静态装配（保留构造期 Worktree 与运行期状态不重建实例）。
func (a *app) wireControllerDeps() {
	s := &a.App
	cmds := a.actions.Commands()
	a.sessions.Deps = sessionctl.Deps{
		IsPanelOpen:       func() bool { return a.panelCtrl.IsPanelOpen() },
		PersistPanelScope: func(sid string) { a.panelCtrl.PersistScope(sid) },
		ActivatePanelScope: func(sid string) {
			a.panelCtrl.ActivateScopeQuiet(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid})
		},
		PreserveSplitPanelOpenState: func(p, e bool) { a.panelCtrl.PreserveSplitOpenStateQuiet(p, e) },
		SyncOpenPanels:              func(force bool) { a.panelCtrl.SyncOpenPanelsWorkspace(force) },
		SyncStageGeometry:           a.syncStageGeometryForCurrentSession,
		OnSplitPaneFocusChanged:     a.stage.OnPaneFocusChanged,
		OnSplitSessionOpened:        a.stage.OnSessionOpened,
		OpenHiddenSession:           a.openHiddenStandaloneSession,
		OnWorkspaceMutated: func(cwd string, paths ...string) {
			a.turns.SyncBarrier().OnWorkspaceMutated(cwd, paths...)
		},
		OnSessionDeletedUI:    bind1(s, turnhost.OnSessionDeletedUI),
		ForgetTurnSyncSession: func(sid string) { a.turns.SyncBarrier().ForgetSessionOnUI(sid) },
		ClearSubagentTabs: func(sid string) {
			a.panels.subagentTabs.ClearSessionBindings(sid, func(tabID int) string {
				if ref, ok := a.panelCtrl.TabByID(tabID); ok {
					return ref.Owner.SessionID
				}
				return ""
			}, a.RT.Collab.Tasks())
		},
		OnSessionArchivedRuntime: bind1(s, turnhost.OnSessionArchivedRuntime),
		OnStageSessionDeleted: func(sid string) {
			if a.stage != nil {
				a.stage.OnSessionDeleted(sid)
			}
		},
		OnStageSessionArchived: func(sid string, archived bool) {
			if a.stage != nil {
				a.stage.OnSessionArchived(sid, archived)
			}
		},
		OnSessionPeerInboundChanged: a.collab.RejudgeSessionOnUI,
		PublishLifecycleHook:        a.publishLifecycle,
		PublishSessionDeletedHook:   a.publishSessionDeleted,
		OnSessionDeletedNotify:      a.onWebSessionDeleted,
		RunWorktreeInit:             bind2R2(s, turnhost.RunWorktreeInitForSession),
		AppVersionString:            bind0R(s, deskupdater.AppVersionString),
		PageCopy:                    a.pageCopy,
		PluginCatalogSnapshot: func() []sessionctl.DiagnosticPluginInfo {
			rt := a.pluginRT.Load()
			if rt == nil {
				return nil
			}
			entries := rt.CatalogSnapshot()
			out := make([]sessionctl.DiagnosticPluginInfo, 0, len(entries))
			for _, e := range entries {
				out = append(out, sessionctl.DiagnosticPluginInfo{
					ID:             e.ID,
					Version:        e.Version,
					Origin:         e.Origin,
					DesiredEnabled: e.DesiredEnabled,
					Phase:          e.Phase,
					Status:         e.Status,
					Reason:         e.Reason,
				})
			}
			return out
		},
		SidebarProj:  &a.sidebar.projects,
		SidebarSess:  &a.sidebar.sessions,
		DeskWin:      &a.desktop.windows,
		ChatComposer: &a.chat.composer,
		PanelFiles:   &a.panels.files,
		PanelGit:     &a.panels.git,
		PanelPreview: &a.panels.preview,
	}
	a.turns.Deps = turnctl.Deps{
		SidebarSess:                 &a.sidebar.sessions,
		ChatComposer:                &a.chat.composer,
		TurnHost:                    &a.turnHost,
		Worktree:                    a.sessions.Worktree,
		RunWorktreeInit:             bind2R2(s, turnhost.RunWorktreeInitForSession),
		OnWorktreeCWDChanged:        a.sessions.OnWorktreeCWDChanged,
		HasPluginSlashCommand:       a.hasMergedSlashCommand,
		ExecutePluginSlashCommand:   a.executeMergedSlashCommand,
		HasPluginDollarCommand:      cmds.HasDollarCommand,
		ExecutePluginDollarCommand:  cmds.ExecuteDollarCommand,
		OnSessionOpened:             a.sessions.PublishSessionOpened,
		AdoptDraftPanel:             a.adoptWebDraftPanel,
		SnapshotWorkspacePanelState: a.snapshotWorkspacePanelState,
		SnapshotBrowserPanelContext: a.snapshotBrowserPanelContext,
		ResolveComposerModelPricing: bind1HR(s, &a.settings.providers, setproviders.ResolveComposerModelPricing),
		NotifyPopoutWindows:         a.notifyPopoutWindows,
		OnTurnStarted:               a.publishTurnStarted,
		OnTurnFinished:              a.publishTurnFinished,
	}
}

func (a *app) buildTurnHost() turnhost.Host {
	s := &a.App
	return turnhost.Host{
		SessionOps: turnhost.SessionOps{
			FileLink:                     &a.chat.filelink,
			ApplyCompactionProgress:      chatcards.ApplyCompactionProgressToView,
			InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
			OpenMemoryDocumentPreview: func(sessionID, docID, name string, raw []byte) error {
				return panelpreview.OpenMemoryDocumentPreview(s, &a.panels.preview, sessionID, docID, name, raw)
			},
			OpenPlanPanel:  a.openPlanPanel,
			OpenSession:    a.sessions.OpenSession,
			ReloadSessions: a.sessions.ReloadSessions,
		},
		TurnOps: turnhost.TurnOps{
			CreateTurnModel:               bind1R(s, setproviders.CreateTurnModel),
			RunOneshotText:                a.turns.RunOneshotText,
			ResolveComposerModelPricing:   bind1HR(s, &a.settings.providers, setproviders.ResolveComposerModelPricing),
			SendMessageToViewWithDelivery: a.turns.SendMessageToViewWithDelivery,
			LiveHub:                       a.liveHub,
			CancelApproval:                func(id string) { chattools.CancelApprovalWithHost(s, &a.chat.tools, id) },
			ClaimSteward:                  a.steward.Claim,
			StopSteward:                   a.steward.Stop,
			OnSessionPermissionApplied: func(targetSID string) {
				if targetSID != "" {
					a.turns.ApplySessionPermissionChange(targetSID)
					a.collab.RejudgeSessionOnUI(targetSID)
				}
			},
		},
		WorkspaceOps: turnhost.WorkspaceOps{
			OpenURL:                 a.actions.OpenURL,
			SyncOpenPanelsWorkspace: a.sidebar.projects.SyncOpenPanelsWorkspace,
			SyncPopoutPanelsForCWD:  a.sessions.SyncPopoutPanelsForCWD,
			SetDeliveryReviewUndoing: func(sid, turnKey string, undoing bool) {
				panelpreview.SetDeliveryReviewUndoing(&a.panels.preview, sid, turnKey, undoing)
			},
			SyncDeliveryReviewSummary: func(sid, turnKey string, sum filechanges.Summary, undoing bool) {
				turnhost.SyncDeliveryReviewSummary(s, &a.panels.preview, sid, turnKey, sum, undoing)
			},
			NotifyPopoutWindows: a.notifyPopoutWindows,
			OnWorkspaceMutated:  a.sessions.NotifyWorkspaceMutated,
		},
		ExtensionOps: turnhost.ExtensionOps{
			RefreshPlugins:        a.actions.RefreshPlugins,
			InspectLocalDir:       actions.InspectLocalPluginDir,
			PluginDetailMeta:      a.actions.PluginDetailMeta,
			InstalledPluginMeta:   a.actions.InstalledPluginMetaMap,
			SetPluginEnabled:      a.actions.SetPluginEnabled,
			SetPluginToolsPinned:  a.actions.SetPluginToolsPinned,
			SetExternalMCPGranted: a.actions.SetExternalMCPGranted,
			OnPluginUninstalled:   a.actions.OnPluginUninstalled,
			OpenPluginSettings:    bind1H(s, &a.settings.dialog, setdialog.OpenPluginSettings),
			HasPluginSettings:     func(pluginID string) bool { return a.extUI != nil && a.extUI.HasPluginSettings(pluginID) },
			BuildPluginSettings: func(pluginID string) {
				if a.extUI != nil {
					a.extUI.BuildPluginSettingsBody(pluginID)
				}
			},
			CanOpenPluginEntry: a.actions.CanOpenPluginEntry,
			OpenPluginEntry:    a.actions.OpenPluginEntry,
			CleanupRequestCard: func(id string) {
				if a.extUI != nil {
					a.extUI.CleanupRequestCard(id)
				}
			},
		},
	}
}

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
	a.desktop.overlays = a.buildDesktopOverlaysHost()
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
		AbortIntroOverlay:        a.abortFoxIntro,
		CloseAllSessionTerminals: func() { deskwin.CloseAllSessionTerminals(s, &a.desktop.windows) },
		HasAnnotateModalOpen:     func() bool { return deskannotate.WatchActive(&a.desktop.annotate) != nil },
		HasDiagnosticsModalOpen:  bind0R(s, panelframe.HasDiagnosticsModalOpen),
		HasExtensionsModalOpen:   bind0R(s, turnhost.HasExtensionsModalOpen),
		HasFocusedPopoutWindow:   s.HasFocusedPopoutAtomic,
		HasMainGitDialog: func() bool {
			return panelgit.HasMainGitDialog(&a.panels.git, a.panelCtrl.MainTabIDsByKind(state.PanelGit))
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
		TogglePanelKindShortcut:      func(kind state.PanelTabKind) { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) },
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
			ConfirmRevertMessage:         func() { sessionops.ConfirmRevertMessage(s) },
			ContextManifestForSession:    s.ContextManifestForSession,
			ContextUsageForSession:       bind1HR2(s, &a.chat.composer, chatcomposer.ContextUsageForSession),
			CurrentContextUsage:          func() (state.ContextUsageInfo, bool) { return chatcomposer.CurrentContextUsage(s, &a.chat.composer) },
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
					SpawnEnabled:     func() bool { return a.actions.IsPluginEnabled("plume.spawn-session") },
				}, sid)
			},
			NewChatInProject:    func(pid string) { sidebarproj.NewChatInProject(s, &a.sidebar.projects, pid) },
			OpenSideChatSession: a.collab.OpenSideChatSession,
			OpenSubagentTask:    a.collab.OpenSubagentTask,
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
				return ok && ref.Kind == string(state.PanelTerminal)
			},
			LaunchPanelKind:         func(kind state.PanelTabKind) { panelframe.LaunchPanelKind(&a.panels.frame, kind) },
			OpenFilesPanel:          func() { panelfiles.OpenFilesPanel(s, &a.panels.files) },
			OpenGitPanel:            func() { panelgit.OpenGitPanel(s, &a.panels.git) },
			OpenMemoryFilePreview:   bind2(s, turnhost.OpenMemoryFilePreview),
			OpenPlanPanel:           a.openPlanPanel,
			OpenPluginMarket:        a.panels.frame.OpenPluginMarket,
			OpenRailPage:            a.actions.OpenRailPage,
			OpenTasksPanel:          func(id string) { panelframe.OpenTasksPanel(&a.panels.frame, id) },
			TogglePanelKindShortcut: func(kind state.PanelTabKind) { panelframe.TogglePanelKindShortcut(&a.panels.frame, kind) },
		},
		EnvironmentOpsHost: deskoverlays.EnvironmentOpsHost{
			OpenScriptEditor:           bind2(s, setdialog.OpenScriptEditor),
			OpenScriptsSettings:        bind1(s, setdialog.OpenScriptsSettings),
			PopulateEnvironmentGitHost: bind2H(s, &a.panels.git, panelgit.PopulateEnvironmentGitHost),
			RevealProjectScript:        bind2(s, turnhost.RevealProjectScript),
			RunProjectScript:           bind4H(s, &a.turnHost, turnhost.RunProjectScript),
			StopProjectScript:          bind2(s, turnhost.StopProjectScript),
			TriggerEndpointDiscovery:   bind1(s, panelframe.TriggerEndpointDiscoveryForSession),
		},
		PluginSlotsHost: a.desktopOverlaysPluginSlots(),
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
				var cp *state.ChatPane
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
