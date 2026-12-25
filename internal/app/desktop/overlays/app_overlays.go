// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package overlays

import (
	"slices"

	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/molecules/overlay"
)

// BuildGlobalOverlaysLive 挂载主窗口常驻浮层，支持动态顶栏内边距读取函数（供 shell/view.go 选用）。
func BuildGlobalOverlaysLive(a *state.App, h *Host, drawerTopFn func() float32) {
	newView(a, h).buildGlobalOverlaysWithTop(0, drawerTopFn)
}

func callOverlay(fn func()) {
	if fn != nil {
		fn()
	}
}

func callOverlayAtLive(fn func(float32), fixed float32, liveFn func() float32) {
	if fn == nil {
		return
	}
	if liveFn == nil {
		fn(fixed)
		return
	}
	ui.DynamicOn(liveFn, func(top float32) {
		fn(top)
	})
}

func (a *view) showPopoverOverlay(fn func(), cond func() bool, domains ...kit.UIDomain) {
	if fn == nil {
		return
	}
	overlay.PopoverHost(func() bool {
		if len(domains) == 0 {
			a.app.Signals.Watch(kit.DomainOverlays)
		} else {
			for _, d := range domains {
				a.app.Signals.Watch(d)
			}
		}
		return cond()
	}, fn)
}

func (a *view) showOverlay(fn func(), cond func() bool, domains ...kit.UIDomain) {
	if fn == nil {
		return
	}
	ui.Show(func() bool {
		if len(domains) == 0 {
			a.app.Signals.Watch(kit.DomainOverlays)
		} else {
			for _, d := range domains {
				a.app.Signals.Watch(d)
			}
		}
		return cond()
	}, fn)
}

func (a *view) showPopoverByCond(fn func(), cond func() bool) {
	if fn == nil {
		return
	}
	overlay.PopoverHost(cond, fn)
}

func (a *view) showByCond(fn func(), cond func() bool) {
	if fn == nil {
		return
	}
	ui.Show(cond, fn)
}

func (a *view) buildGlobalOverlays(drawerTop float32) {
	a.buildGlobalOverlaysWithTop(drawerTop, nil)
}

func (a *view) buildPaneOverlays(win *state.WindowScope, ps *state.PaneScope, b *OverlayBuilders) {
	if win == nil || ps == nil {
		return
	}
	paneSig := ps.PaneSignals()
	if b.BuildPermissionMenu != nil {
		a.showPopoverOverlay(func() { b.BuildPermissionMenu(win, ps) }, func() bool {
			_ = paneSig.PermOpen.Get()
			return ps.PermOpen
		}, kit.DomainOverlays)
	}
	a.showPopoverByCond(func() { a.buildContextPopoverFor(win, ps) }, paneSig.ContextMenuOpen.Get)
	a.showPopoverOverlay(func() { a.buildQuotePreviewPopoverFor(win, ps) }, func() bool {
		return ps.Pane != nil && ps.Pane.EnsureComposer().QuotePreviewID != ""
	}, kit.DomainOverlays, kit.DomainComposer)
	if b.BuildComposerAutocompletePopover != nil {
		a.showPopoverOverlay(func() { b.BuildComposerAutocompletePopover(win, ps) }, func() bool {
			return ps.Pane != nil && ps.Pane.EnsureComposer().Ac.Open
		}, kit.DomainOverlays, kit.DomainComposer)
	}
	if b.BuildModelMenu != nil {
		a.showPopoverByCond(func() { b.BuildModelMenu(win, ps) }, ps.ModelMenu.WatchOpen)
	}
}

func (a *view) buildGlobalOverlaysWithTop(drawerTop float32, drawerTopFn func() float32) {
	// 挂载主窗专属粗→细差量桥接，避免旧路径漏同步。
	win := a.app.MainWindow()
	ovSig := win.OverlaySignals()
	win.BindOverlaysDomainBridge()
	host := a.host.orEmpty()
	b := host.Builders
	if b == nil {
		b = &OverlayBuilders{}
	}
	anchorInPopout := func() bool { return a.app.IsPopoutPaneID(win.AnchorPaneID) }
	winOwnsShared := func(ownerWinID string) bool { return ownerWinID == "" || ownerWinID == win.WindowID }

	callOverlayAtLive(b.BuildSidebarDrawer, drawerTop, drawerTopFn)
	if b.BuildSessionMenu != nil {
		a.showPopoverOverlay(func() { b.BuildSessionMenu(win) }, func() bool {
			return a.app.SessionList.Menu != nil && winOwnsShared(a.app.SessionList.Menu.WindowID) && !(a.app.SessionList.Menu.BelowAnchor && anchorInPopout())
		}, kit.DomainOverlays, kit.DomainSidebar)
	}
	a.showPopoverOverlay(b.BuildGroupMenu, func() bool {
		return a.app.IsSessionGroupsEnabled() && a.app.SessionList.Groups.Menu != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectMenu, func() bool {
		return a.app.Workspace.ProjectMenu != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectSortMenu, func() bool {
		return a.app.SessionList.ProjectSortMenuOpen
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildSidebarShortcutsPicker, func() bool {
		return a.app.SessionList.Shortcuts.HasOverlay()
	}, kit.DomainOverlays, kit.DomainSidebar)
	if b.BuildProjectPickerPopover != nil {
		a.showPopoverOverlay(func() { b.BuildProjectPickerPopover(win) }, func() bool {
			return !anchorInPopout() && a.app.Workspace.ProjectPickerOpen && winOwnsShared(a.app.Workspace.ProjectPickerWindowID)
		}, kit.DomainOverlays, kit.DomainComposer)
	}
	if b.BuildBranchMenuPopover != nil {
		a.showPopoverOverlay(func() { b.BuildBranchMenuPopover(win) }, func() bool {
			return !anchorInPopout() && a.app.Workspace.BranchMenuOpen && winOwnsShared(a.app.Workspace.BranchMenuWindowID)
		}, kit.DomainOverlays, kit.DomainComposer)
	}
	a.buildNotifyMenu(win)

	// 按持久 PaneScope 分别挂载主/副分屏与可见子窗格的独立弹层宿主，彻底隔离左右分屏菜单与补全锚点。
	panesMemo := ui.NewMemoFunc(func() []string {
		a.app.Signals.Watch(kit.DomainLayout)
		a.app.Signals.Watch(kit.DomainOverlays)
		a.app.Signals.Watch(kit.DomainChat)
		return win.ActiveOverlayPaneIDs()
	}, slices.Equal)
	ui.For(panesMemo, func(id string) string { return id }, func(paneID string) {
		a.buildPaneOverlays(win, win.Pane(paneID), b)
	})

	a.showPopoverOverlay(b.BuildPanelAddMenu, func() bool {
		return a.host.IsPanelAddMenuOpen != nil && a.host.IsPanelAddMenuOpen()
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showPopoverOverlay(b.BuildStartPaneOverlays, func() bool {
		return a.host.HasStartPaneMenuOpen != nil && a.host.HasStartPaneMenuOpen()
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showPopoverByCond(func() { a.buildEnvironmentOverlays(win) }, func() bool {
		_ = win.EnvCard.Version()
		_ = win.EnvRuntime.Version()
		return win.EnvCard.HasOpenOverlay() || win.EnvRuntime.HasOpenMenu()
	})
	callOverlay(b.BuildDiagnosticsOverlays)
	a.showOverlay(b.BuildEnvCommitDialogOverlay, func() bool {
		return a.host.HasEnvCommitDialog != nil && a.host.HasEnvCommitDialog()
	}, kit.DomainOverlays)
	a.buildCmdKOverlay(win)
	callOverlay(b.BuildSettingsOverlay)
	callOverlay(b.BuildPluginNativeOverlays)
	ui.Show(func() bool {
		a.app.Signals.Watch(kit.DomainSettings)
		a.app.Signals.Watch(kit.DomainOverlays)
		return a.app.Settings.SettingsOpen
	}, func() {
		callOverlay(b.BuildSettingsModelsOverlays)
		callOverlay(b.BuildCommandsSettingsOverlays)
		callOverlay(b.BuildPersonalizationSettingsOverlays)
		callOverlay(b.BuildScriptsSettingsOverlays)
		callOverlay(b.BuildSettingsExtOverlays)
	})
	callOverlay(b.BuildExtensionsOverlays)
	a.showByCond(b.BuildUpdateDialog, func() bool {
		_ = a.app.UpdRev()
		return b.IsUpdateDialogOpen != nil && b.IsUpdateDialogOpen()
	})
	a.showPopoverByCond(b.BuildHeaderUpdatePopover, func() bool {
		_ = a.app.UpdRev()
		return b.IsHeaderUpdatePopoverOpen != nil && b.IsHeaderUpdatePopoverOpen()
	})
	if b.BuildSessionRenameDialog != nil {
		a.showOverlay(func() { b.BuildSessionRenameDialog(win) }, func() bool {
			return a.app.SessionList.Rename != nil && win.OwnsSharedConfirm(a.app.SessionList.Rename.WindowID)
		}, kit.DomainOverlays, kit.DomainSidebar)
	}
	if b.BuildSessionDeleteDialog != nil {
		a.showOverlay(func() { b.BuildSessionDeleteDialog(win) }, func() bool {
			return a.app.SessionList.ConfirmDelete != nil && win.OwnsSharedConfirm(a.app.SessionList.ConfirmDelete.WindowID)
		}, kit.DomainOverlays, kit.DomainSidebar)
	}
	a.showOverlay(b.BuildGroupDialog, func() bool {
		return a.app.IsSessionGroupsEnabled() && a.app.SessionList.Groups.Dialog != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildGroupDeleteDialog, func() bool {
		return a.app.IsSessionGroupsEnabled() && a.app.SessionList.Groups.DeleteConfirm != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectFoldersDialog, func() bool {
		return a.app.Workspace.ProjectFoldersModal != ""
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectRemoveDialog, func() bool {
		return a.app.Workspace.ProjectRemoveConfirm != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectCreateDialog, func() bool {
		return a.app.Workspace.ProjectCreate != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	if b.BuildFullAccessConfirmDialog != nil {
		a.showByCond(func() { b.BuildFullAccessConfirmDialog(win) }, func() bool {
			return ovSig.BypassConfirm.Get() != nil
		})
	}
	a.showByCond(func() { a.buildRevertConfirmDialog(win) }, func() bool {
		return ovSig.RevertConfirm.Get() != nil
	})
	a.showByCond(func() { a.buildRevertWithFilesDialog(win) }, ovSig.WorkflowRevertOpen.Get)
	a.showByCond(func() { a.buildDeliveryUndoConfirmDialog(win) }, ovSig.WorkflowUndoOpen.Get)
	a.showByCond(func() { a.buildRetryConfirmDialog(win) }, func() bool {
		return a.app.RetryConfirmationInWindow(ovSig.RetryConfirm.Get(), "")
	})
	a.showOverlay(a.buildArchivedClearDialog, func() bool {
		return a.app.Settings.ArchivedClearConfirm
	}, kit.DomainOverlays, kit.DomainSettings)
	if b.BuildStorageAndArchiveConfirmDialogs != nil {
		a.showByCond(func() { b.BuildStorageAndArchiveConfirmDialogs(win) }, func() bool {
			return ovSig.StorageConfirmOpen.Get()
		})
	}
	if b.BuildTerminalCloseConfirmDialog != nil {
		a.showByCond(func() { b.BuildTerminalCloseConfirmDialog(win) }, func() bool {
			return ovSig.TerminalCloseConfirm.Get() != nil
		})
	}
	if b.BuildTerminalRenameDialog != nil {
		a.showByCond(func() { b.BuildTerminalRenameDialog(win) }, func() bool {
			return ovSig.TerminalRename.Get() != nil
		})
	}
	if b.BuildFilesConfirmDialogs != nil {
		a.showByCond(func() { b.BuildFilesConfirmDialogs(win) }, func() bool {
			return ovSig.FilesConfirmOpen.Get()
		})
	}
	if b.BuildFileCandidatesPopover != nil {
		a.showOverlay(func() { b.BuildFileCandidatesPopover(win) }, func() bool {
			return win.FileCandidates != nil && len(win.FileCandidates.Candidates) > 0 && !a.app.IsPopoutPaneID(win.FileCandidates.PaneID)
		}, kit.DomainOverlays)
	}
	if b.BuildModelSwitchConfirmDialog != nil {
		a.showByCond(func() { b.BuildModelSwitchConfirmDialog(win) }, func() bool {
			return ovSig.ModelSwitchConfirm.Get() != nil
		})
	}
	a.buildImageLightboxFor(win, func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && !a.app.IsPopoutPaneID(lb.PaneID)
	})
	if host.Annotate != nil {
		deskannotate.BuildOverlay(host.Annotate)
	}
	callOverlayAtLive(b.BuildSidebarHoverCard, drawerTop, drawerTopFn)
	callOverlay(b.BuildSidebarCarriedPill)
	a.buildToastViewport()
}

// buildSessionWindowOverlays 在独立会话窗口自身的 WindowScope/PaneScope 上挂载该窗独占弹层、确认框、Cmd+K 与灯箱。
func (a *view) buildSessionWindowOverlays(win *state.WindowScope, ps *state.PaneScope) {
	if win == nil || ps == nil || ps.Pane == nil {
		return
	}
	cp := ps.Pane
	ovSig := win.OverlaySignals()
	win.BindOverlaysDomainBridge()
	host := a.host.orEmpty()
	b := host.Builders
	if b == nil {
		b = &OverlayBuilders{}
	}
	isAnchor := func() bool { return win.AnchorPaneID == cp.ID }

	if b.BuildSessionMenu != nil {
		a.showPopoverOverlay(func() { b.BuildSessionMenu(win) }, func() bool {
			m := a.app.SessionList.Menu
			return m != nil && m.BelowAnchor && (m.WindowID == win.WindowID || (m.WindowID == "" && isAnchor()))
		}, kit.DomainOverlays, kit.DomainSidebar)
	}
	if b.BuildProjectPickerPopover != nil {
		a.showPopoverOverlay(func() { b.BuildProjectPickerPopover(win) }, func() bool {
			return a.app.Workspace.ProjectPickerOpen && (a.app.Workspace.ProjectPickerWindowID == win.WindowID || (a.app.Workspace.ProjectPickerWindowID == "" && isAnchor()))
		}, kit.DomainOverlays, kit.DomainComposer)
	}
	if b.BuildBranchMenuPopover != nil {
		a.showPopoverOverlay(func() { b.BuildBranchMenuPopover(win) }, func() bool {
			return a.app.Workspace.BranchMenuOpen && (a.app.Workspace.BranchMenuWindowID == win.WindowID || (a.app.Workspace.BranchMenuWindowID == "" && isAnchor()))
		}, kit.DomainOverlays, kit.DomainComposer)
	}
	a.buildPaneOverlays(win, ps, b)
	overlay.PopoverHost(func() bool {
		_ = win.EnvCard.Version()
		_ = win.EnvRuntime.Version()
		return win.EnvCard.HasOpenOverlay() || win.EnvRuntime.HasOpenMenu()
	}, func() {
		a.buildEnvironmentOverlaysFor(cp)
	})
	if b.BuildFileCandidatesPopover != nil {
		a.showPopoverOverlay(func() { b.BuildFileCandidatesPopover(win) }, func() bool {
			return win.FileCandidates != nil && len(win.FileCandidates.Candidates) > 0 && win.FileCandidates.PaneID == cp.ID
		}, kit.DomainOverlays)
	}
	a.buildCmdKOverlay(win)
	if b.BuildFullAccessConfirmDialog != nil {
		a.showByCond(func() { b.BuildFullAccessConfirmDialog(win) }, func() bool {
			return ovSig.BypassConfirm.Get() != nil
		})
	}
	a.showByCond(func() { a.buildRevertConfirmDialog(win) }, func() bool {
		return ovSig.RevertConfirm.Get() != nil
	})
	a.showByCond(func() { a.buildRevertWithFilesDialog(win) }, ovSig.WorkflowRevertOpen.Get)
	a.showByCond(func() { a.buildDeliveryUndoConfirmDialog(win) }, ovSig.WorkflowUndoOpen.Get)
	a.showByCond(func() { a.buildRetryConfirmDialog(win) }, func() bool {
		return a.app.RetryConfirmationInWindow(ovSig.RetryConfirm.Get(), cp.ID)
	})
	if b.BuildModelSwitchConfirmDialog != nil {
		a.showByCond(func() { b.BuildModelSwitchConfirmDialog(win) }, func() bool {
			return ovSig.ModelSwitchConfirm.Get() != nil
		})
	}
	if b.BuildSessionRenameDialog != nil {
		a.showOverlay(func() { b.BuildSessionRenameDialog(win) }, func() bool {
			return a.app.SessionList.Rename != nil && win.OwnsSharedConfirm(a.app.SessionList.Rename.WindowID)
		}, kit.DomainOverlays, kit.DomainSidebar)
	}
	if b.BuildSessionDeleteDialog != nil {
		a.showOverlay(func() { b.BuildSessionDeleteDialog(win) }, func() bool {
			return a.app.SessionList.ConfirmDelete != nil && win.OwnsSharedConfirm(a.app.SessionList.ConfirmDelete.WindowID)
		}, kit.DomainOverlays, kit.DomainSidebar)
	}
	a.buildImageLightboxFor(win, func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && lb.PaneID == cp.ID
	})
}
