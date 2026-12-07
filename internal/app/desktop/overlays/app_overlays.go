// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package overlays

import (
	"github.com/egoist/mygo/ui"
	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func callOverlay(fn func(*ui.Context, theme.Palette), c *ui.Context, p theme.Palette) {
	if fn != nil {
		fn(c, p)
	}
}

func callOverlayAt(fn func(*ui.Context, theme.Palette, float32), c *ui.Context, p theme.Palette, top float32) {
	if fn != nil {
		fn(c, p, top)
	}
}

func (a *view) buildGlobalOverlays(c *ui.Context, p theme.Palette, drawerTop float32) {
	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(c, func() {})
	host := a.host.orEmpty()
	b := host.Builders
	if b == nil {
		b = &OverlayBuilders{}
	}
	callOverlayAt(b.BuildSidebarDrawer, c, p, drawerTop)
	// 以下弹层/弹窗在关闭态前置短路，避免进入函数即把 ~1.2KB 的 palette 值拷贝逃逸到堆上。
	anchorInPopout := a.IsPopoutPaneID(a.Overlays.AnchorPaneID)
	targetInPopout := a.IsPopoutPaneID(a.Overlays.TargetPaneID)
	if a.SessionList.Menu != nil && !(a.SessionList.Menu.BelowAnchor && anchorInPopout) {
		callOverlay(b.BuildSessionMenu, c, p)
	}
	if a.Workspace.ProjectMenu != nil {
		callOverlay(b.BuildProjectMenu, c, p)
	}
	if a.SessionList.ProjectSortMenuOpen {
		callOverlay(b.BuildProjectSortMenu, c, p)
	}
	if a.SessionList.Shortcuts.PickerOpen || a.SessionList.Shortcuts.ContextMenu != nil {
		callOverlay(b.BuildSidebarShortcutsPicker, c, p)
	}
	if !anchorInPopout && a.Workspace.ProjectPickerOpen {
		callOverlay(b.BuildProjectPickerPopover, c, p)
	}
	if !anchorInPopout && a.Workspace.BranchMenuOpen {
		callOverlay(b.BuildBranchMenuPopover, c, p)
	}
	if !anchorInPopout && a.Overlays.PermMenuOpen {
		callOverlay(b.BuildPermissionMenu, c, p)
	}
	if a.Overlays.NotifyMenuOpen {
		a.buildNotifyMenu(c, p)
	}
	callOverlay(b.BuildSkinStudioQuickPopover, c, p)
	if !anchorInPopout && a.Overlays.ContextMenuOpen {
		a.buildContextPopover(c, p)
	}
	anchorPane := state.AnchorPane(a.App)
	if !anchorInPopout && (a.Composer.QuotePreviewID != "" || (anchorPane != nil && anchorPane.Composer.QuotePreviewID != "")) {
		a.buildQuotePreviewPopover(c, p)
	}
	if !anchorInPopout && (a.Composer.Ac.Open || (anchorPane != nil && anchorPane.Composer.Ac.Open)) {
		callOverlay(b.BuildComposerAutocompletePopover, c, p)
	}
	if !anchorInPopout && a.Overlays.ThinkingMenuOpen {
		callOverlay(b.BuildThinkingMenu, c, p)
	}
	if a.Panels.PanelAddMenuOpen {
		callOverlay(b.BuildPanelAddMenu, c, p)
	}
	if !anchorInPopout && a.Overlays.ModelMenuOpen {
		callOverlay(b.BuildModelMenu, c, p)
	}
	if a.Overlays.EnvCard.HasOpenOverlay() || a.AgentRuntime.EnvRuntime.ScriptsMenuOpen {
		a.buildEnvironmentOverlays(c, p)
	}
	callOverlay(b.BuildDiagnosticsOverlays, c, p)
	if a.Workspace.EnvCommitState != nil && a.Workspace.EnvCommitState.CommitDialogOpen {
		callOverlay(b.BuildEnvCommitDialogOverlay, c, p)
	}
	a.buildCmdKOverlay(c, p)
	callOverlay(b.BuildSettingsOverlay, c, p)
	callOverlay(b.BuildSkinStudioOverlay, c, p)
	if a.Settings.SettingsOpen {
		callOverlay(b.BuildSettingsModelsOverlays, c, p)
		callOverlay(b.BuildCommandsSettingsOverlays, c, p)
		callOverlay(b.BuildPersonalizationSettingsOverlays, c, p)
		callOverlay(b.BuildScriptsSettingsOverlays, c, p)
		callOverlay(b.BuildSettingsExtOverlays, c, p)
	}
	callOverlay(b.BuildExtensionsOverlays, c, p)
	if b.IsUpdateDialogOpen != nil && b.IsUpdateDialogOpen() {
		callOverlay(b.BuildUpdateDialog, c, p)
	}
	if a.SessionList.Rename != nil && !targetInPopout {
		callOverlay(b.BuildSessionRenameDialog, c, p)
	}
	if a.SessionList.ConfirmDelete != nil && !targetInPopout {
		callOverlay(b.BuildSessionDeleteDialog, c, p)
	}
	if a.Workspace.ProjectFoldersModal != "" {
		callOverlay(b.BuildProjectFoldersDialog, c, p)
	}
	if a.Workspace.ProjectRemoveConfirm != nil {
		callOverlay(b.BuildProjectRemoveDialog, c, p)
	}
	if a.Workspace.ProjectCreate != nil {
		callOverlay(b.BuildProjectCreateDialog, c, p)
	}
	if a.Overlays.FullAccessConfirm && !targetInPopout {
		callOverlay(b.BuildFullAccessConfirmDialog, c, p)
	}
	if a.Overlays.RevertConfirm != nil && !targetInPopout {
		a.buildRevertConfirmDialog(c, p)
	}
	if a.AgentRuntime.Workflow.RevertModal != nil && !targetInPopout {
		a.buildRevertWithFilesDialog(c, p)
	}
	if a.AgentRuntime.Workflow.UndoConfirm != nil && !targetInPopout {
		a.buildDeliveryUndoConfirmDialog(c, p)
	}
	if a.Overlays.RetryConfirm && !targetInPopout {
		a.buildRetryConfirmDialog(c, p)
	}
	if a.Settings.ArchivedClearConfirm {
		a.buildArchivedClearDialog(c, p)
	}
	if a.Overlays.StoragePurgeConfirm != nil || len(a.Overlays.ArchivedBatchDeleteIDs) > 0 {
		callOverlay(b.BuildStorageAndArchiveConfirmDialogs, c, p)
	}
	if a.Overlays.TerminalCloseConfirm != nil {
		callOverlay(b.BuildTerminalCloseConfirmDialog, c, p)
	}
	if a.Overlays.TerminalRename != nil {
		callOverlay(b.BuildTerminalRenameDialog, c, p)
	}
	if (a.Overlays.FileDeleteConfirm != nil && len(a.Overlays.FileDeleteConfirm.Paths) > 0) || a.Overlays.FileConflictConfirm != nil {
		callOverlay(b.BuildFilesConfirmDialogs, c, p)
	}
	if a.Overlays.FileCandidatesMenu != nil && len(a.Overlays.FileCandidatesMenu.Candidates) > 0 && !a.IsPopoutPaneID(a.Overlays.FileCandidatesMenu.PaneID) {
		callOverlay(b.BuildFileCandidatesPopover, c, p)
	}
	if a.Overlays.ModelSwitchConfirm != nil {
		callOverlay(b.BuildModelSwitchConfirmDialog, c, p)
	}
	if a.SkinStudio.SaveDialogOpen || a.SkinStudio.ImportDialogOpen || a.SkinStudio.RemoveConfirm != nil {
		callOverlay(b.BuildSkinStudioDialogs, c, p)
	}
	if a.Overlays.Lightbox != nil && len(a.Overlays.Lightbox.Images) > 0 && !a.IsPopoutPaneID(a.Overlays.Lightbox.PaneID) {
		a.buildImageLightbox(c, p)
	}
	if host.Annotate != nil && deskannotate.HasOpen(host.Annotate) {
		deskannotate.BuildOverlay(a.App, host.Annotate, c, p)
	}
	callOverlayAt(b.BuildSidebarHoverCard, c, p, drawerTop)
	callOverlay(b.BuildSidebarCarriedPill, c, p)
	a.buildToastViewport(c, p)
}

// buildSessionWindowOverlays 在独立会话窗口自身的 ui.Context 中按窗格归属挂载输入框相关弹层与确认框。
func (a *view) buildSessionWindowOverlays(c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	ui.Overlay(c, func() {})
	if cp == nil {
		return
	}
	host := a.host.orEmpty()
	b := host.Builders
	if b == nil {
		b = &OverlayBuilders{}
	}
	if a.Overlays.AnchorPaneID == cp.ID {
		if a.SessionList.Menu != nil && a.SessionList.Menu.BelowAnchor {
			callOverlay(b.BuildSessionMenu, c, p)
		}
		if a.Workspace.ProjectPickerOpen {
			callOverlay(b.BuildProjectPickerPopover, c, p)
		}
		if a.Workspace.BranchMenuOpen {
			callOverlay(b.BuildBranchMenuPopover, c, p)
		}
		if a.Overlays.PermMenuOpen {
			callOverlay(b.BuildPermissionMenu, c, p)
		}
		if a.Overlays.ContextMenuOpen {
			a.buildContextPopover(c, p)
		}
		if cp.Composer.QuotePreviewID != "" {
			a.buildQuotePreviewPopover(c, p)
		}
		if cp.Composer.Ac.Open {
			callOverlay(b.BuildComposerAutocompletePopover, c, p)
		}
		if a.Overlays.ThinkingMenuOpen {
			callOverlay(b.BuildThinkingMenu, c, p)
		}
		if a.Overlays.ModelMenuOpen {
			callOverlay(b.BuildModelMenu, c, p)
		}
	}
	if sw := a.PopoutWindowForPane(cp.ID); sw != nil && (sw.EnvCard.HasOpenOverlay() || sw.EnvRuntime.ScriptsMenuOpen) {
		a.buildEnvironmentOverlaysFor(c, p, cp)
	}
	if a.Overlays.FileCandidatesMenu != nil && len(a.Overlays.FileCandidatesMenu.Candidates) > 0 && a.Overlays.FileCandidatesMenu.PaneID == cp.ID {
		callOverlay(b.BuildFileCandidatesPopover, c, p)
	}
	if a.Overlays.TargetPaneID == cp.ID {
		if a.Overlays.FullAccessConfirm {
			callOverlay(b.BuildFullAccessConfirmDialog, c, p)
		}
		if a.Overlays.RevertConfirm != nil {
			a.buildRevertConfirmDialog(c, p)
		}
		if a.AgentRuntime.Workflow.RevertModal != nil {
			a.buildRevertWithFilesDialog(c, p)
		}
		if a.AgentRuntime.Workflow.UndoConfirm != nil {
			a.buildDeliveryUndoConfirmDialog(c, p)
		}
		if a.Overlays.RetryConfirm {
			a.buildRetryConfirmDialog(c, p)
		}
		if a.SessionList.Rename != nil {
			callOverlay(b.BuildSessionRenameDialog, c, p)
		}
		if a.SessionList.ConfirmDelete != nil {
			callOverlay(b.BuildSessionDeleteDialog, c, p)
		}
	}
	if a.Overlays.Lightbox != nil && len(a.Overlays.Lightbox.Images) > 0 && a.Overlays.Lightbox.PaneID == cp.ID {
		a.buildImageLightbox(c, p)
	}
}
