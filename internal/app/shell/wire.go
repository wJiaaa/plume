// wire.go 在壳层装配全部垂直业务域的显式 Host 结构体、OverlayBuilders 与 turnhost.Host。
package shell

import (
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatfilelink "plume/internal/app/chat/filelink"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	chatcards "plume/internal/app/chat/transcript/cards"
	deskoverlays "plume/internal/app/desktop/overlays"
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
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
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
	a.nativeWeb.WireRuntime()
	a.nativeWeb.WirePanelHosts(&a.panels.browser, &a.panels.webpreview, &a.panels.frame)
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
		BuildScriptsSettingsOverlays:         bind0H(s, &a.settings.dialog, setdialog.BuildScriptsSettingsOverlays),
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
		OnSessionPeerInboundChanged: a.nativeCollab.RejudgeSessionOnUI,
		PublishLifecycleHook:        a.publishLifecycle,
		PublishSessionDeletedHook:   a.publishSessionDeleted,
		OnSessionDeletedNotify:      a.nativeWeb.OnSessionDeleted,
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
		AdoptDraftPanel:             a.nativeWeb.AdoptDraftPanel,
		SnapshotWorkspacePanelState: a.snapshotWorkspacePanelState,
		SnapshotBrowserPanelContext: a.nativeWeb.SnapshotBrowserPanelContext,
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
					a.nativeCollab.RejudgeSessionOnUI(targetSID)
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
