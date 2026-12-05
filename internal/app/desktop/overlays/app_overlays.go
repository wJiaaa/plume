// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package overlays

import (
	"github.com/egoist/mygo/ui"
	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGlobalOverlays(c *ui.Context, p theme.Palette, drawerTop float32) {
	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(c, func() {})
	a.Bus.BuildSidebarDrawer(c, p, drawerTop)
	// 以下弹层/弹窗在关闭态前置短路，避免进入函数即把 ~1.2KB 的 palette 值拷贝逃逸到堆上。
	anchorInPopout := a.IsPopoutPaneID(a.AnchorPaneID)
	targetInPopout := a.IsPopoutPaneID(a.TargetPaneID)
	if a.SessionList.Menu != nil && !(a.SessionList.Menu.BelowAnchor && anchorInPopout) {
		a.Bus.BuildSessionMenu(c, p)
	}
	if a.ProjectMenu != nil {
		a.Bus.BuildProjectMenu(c, p)
	}
	if a.SessionList.ProjectSortMenuOpen {
		a.Bus.BuildProjectSortMenu(c, p)
	}
	if !anchorInPopout && a.ProjectPickerOpen {
		a.Bus.BuildProjectPickerPopover(c, p)
	}
	if !anchorInPopout && a.BranchMenuOpen {
		a.Bus.BuildBranchMenuPopover(c, p)
	}
	if !anchorInPopout && a.PermMenuOpen {
		a.Bus.BuildPermissionMenu(c, p)
	}
	if a.NotifyMenuOpen {
		a.buildNotifyMenu(c, p)
	}
	if !anchorInPopout && a.ContextMenuOpen {
		a.buildContextPopover(c, p)
	}
	anchorPane := state.AnchorPane(a.App)
	if !anchorInPopout && (a.QuotePreviewID != "" || (anchorPane != nil && anchorPane.Composer.QuotePreviewID != "")) {
		a.buildQuotePreviewPopover(c, p)
	}
	if !anchorInPopout && (a.Ac.Open || (anchorPane != nil && anchorPane.Composer.Ac.Open)) {
		a.Bus.BuildComposerAutocompletePopover(c, p)
	}
	if !anchorInPopout && a.ThinkingMenuOpen {
		a.Bus.BuildThinkingMenu(c, p)
	}
	if a.PanelAddMenuOpen {
		a.Bus.BuildPanelAddMenu(c, p)
	}
	if !anchorInPopout && a.ModelMenuOpen {
		a.Bus.BuildModelMenu(c, p)
	}
	if a.EnvCard.HasOpenOverlay() || a.AgentRuntime.EnvRuntime.ScriptsMenuOpen {
		a.buildEnvironmentOverlays(c, p)
	}
	if a.Bus.BuildDiagnosticsOverlays != nil {
		a.Bus.BuildDiagnosticsOverlays(c, p)
	}
	if a.EnvCommitState != nil && a.EnvCommitState.CommitDialogOpen {
		a.Bus.BuildEnvCommitDialogOverlay(c, p)
	}
	a.buildCmdKOverlay(c, p)
	a.Bus.BuildSettingsOverlay(c, p)
	if a.SettingsOpen {
		a.Bus.BuildSettingsModelsOverlays(c, p)
		a.Bus.BuildCommandsSettingsOverlays(c, p)
		a.Bus.BuildPersonalizationSettingsOverlays(c, p)
		if a.Bus.BuildScriptsSettingsOverlays != nil {
			a.Bus.BuildScriptsSettingsOverlays(c, p)
		}
		if a.Bus.BuildSettingsExtOverlays != nil {
			a.Bus.BuildSettingsExtOverlays(c, p)
		}
	}
	if a.Bus.BuildExtensionsOverlays != nil {
		a.Bus.BuildExtensionsOverlays(c, p)
	}
	if a.Bus.IsUpdateDialogOpen != nil && a.Bus.IsUpdateDialogOpen() && a.Bus.BuildUpdateDialog != nil {
		a.Bus.BuildUpdateDialog(c, p)
	}
	if a.SessionList.Rename != nil && !targetInPopout {
		a.Bus.BuildSessionRenameDialog(c, p)
	}
	if a.SessionList.ConfirmDelete != nil && !targetInPopout {
		a.Bus.BuildSessionDeleteDialog(c, p)
	}
	if a.ProjectFoldersModal != "" {
		a.Bus.BuildProjectFoldersDialog(c, p)
	}
	if a.ProjectRemoveConfirm != nil {
		a.Bus.BuildProjectRemoveDialog(c, p)
	}
	if a.ProjectCreate != nil {
		a.Bus.BuildProjectCreateDialog(c, p)
	}
	if a.FullAccessConfirm && !targetInPopout {
		a.Bus.BuildFullAccessConfirmDialog(c, p)
	}
	if a.RevertConfirm != nil && !targetInPopout {
		a.buildRevertConfirmDialog(c, p)
	}
	if a.AgentRuntime.Workflow.RevertModal != nil && !targetInPopout {
		a.buildRevertWithFilesDialog(c, p)
	}
	if a.AgentRuntime.Workflow.UndoConfirm != nil && !targetInPopout {
		a.buildDeliveryUndoConfirmDialog(c, p)
	}
	if a.RetryConfirm && !targetInPopout {
		a.buildRetryConfirmDialog(c, p)
	}
	if a.ArchivedClearConfirm {
		a.buildArchivedClearDialog(c, p)
	}
	if a.StoragePurgeConfirm != nil || len(a.ArchivedBatchDeleteIDs) > 0 {
		a.Bus.BuildStorageAndArchiveConfirmDialogs(c, p)
	}
	if a.TerminalCloseConfirm != nil {
		a.Bus.BuildTerminalCloseConfirmDialog(c, p)
	}
	if a.TerminalRename != nil {
		a.Bus.BuildTerminalRenameDialog(c, p)
	}
	if (a.FileDeleteConfirm != nil && len(a.FileDeleteConfirm.Paths) > 0) || a.FileConflictConfirm != nil {
		a.Bus.BuildFilesConfirmDialogs(c, p)
	}
	if a.FileCandidatesMenu != nil && len(a.FileCandidatesMenu.Candidates) > 0 && !a.IsPopoutPaneID(a.FileCandidatesMenu.PaneID) {
		a.Bus.BuildFileCandidatesPopover(c, p)
	}
	if a.ModelSwitchConfirm != nil {
		a.Bus.BuildModelSwitchConfirmDialog(c, p)
	}
	if a.SkinStudio.SaveDialogOpen || a.SkinStudio.ImportDialogOpen || a.SkinStudio.RemoveConfirm != nil {
		a.Bus.BuildSkinStudioDialogs(c, p)
	}
	if a.Lightbox != nil && len(a.Lightbox.Images) > 0 && !a.IsPopoutPaneID(a.Lightbox.PaneID) {
		a.buildImageLightbox(c, p)
	}
	if deskannotate.HasOpen(a.App) {
		deskannotate.BuildOverlay(a.App, c, p)
	}
	a.Bus.BuildSidebarHoverCard(c, p, drawerTop)
	a.Bus.BuildSidebarCarriedPill(c, p)
	a.buildToastViewport(c, p)
}

// buildSessionWindowOverlays 在独立会话窗口自身的 ui.Context 中按窗格归属挂载输入框相关弹层与确认框。
func (a *view) buildSessionWindowOverlays(c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	ui.Overlay(c, func() {})
	if cp == nil {
		return
	}
	if a.AnchorPaneID == cp.ID {
		if a.SessionList.Menu != nil && a.SessionList.Menu.BelowAnchor && a.Bus.BuildSessionMenu != nil {
			a.Bus.BuildSessionMenu(c, p)
		}
		if a.ProjectPickerOpen && a.Bus.BuildProjectPickerPopover != nil {
			a.Bus.BuildProjectPickerPopover(c, p)
		}
		if a.BranchMenuOpen && a.Bus.BuildBranchMenuPopover != nil {
			a.Bus.BuildBranchMenuPopover(c, p)
		}
		if a.PermMenuOpen && a.Bus.BuildPermissionMenu != nil {
			a.Bus.BuildPermissionMenu(c, p)
		}
		if a.ContextMenuOpen {
			a.buildContextPopover(c, p)
		}
		if cp.Composer.QuotePreviewID != "" {
			a.buildQuotePreviewPopover(c, p)
		}
		if cp.Composer.Ac.Open && a.Bus.BuildComposerAutocompletePopover != nil {
			a.Bus.BuildComposerAutocompletePopover(c, p)
		}
		if a.ThinkingMenuOpen && a.Bus.BuildThinkingMenu != nil {
			a.Bus.BuildThinkingMenu(c, p)
		}
		if a.ModelMenuOpen && a.Bus.BuildModelMenu != nil {
			a.Bus.BuildModelMenu(c, p)
		}
	}
	if sw := a.PopoutWindowForPane(cp.ID); sw != nil && (sw.EnvCard.HasOpenOverlay() || sw.EnvRuntime.ScriptsMenuOpen) {
		a.buildEnvironmentOverlaysFor(c, p, cp)
	}
	if a.FileCandidatesMenu != nil && len(a.FileCandidatesMenu.Candidates) > 0 && a.FileCandidatesMenu.PaneID == cp.ID && a.Bus.BuildFileCandidatesPopover != nil {
		a.Bus.BuildFileCandidatesPopover(c, p)
	}
	if a.TargetPaneID == cp.ID {
		if a.FullAccessConfirm && a.Bus.BuildFullAccessConfirmDialog != nil {
			a.Bus.BuildFullAccessConfirmDialog(c, p)
		}
		if a.RevertConfirm != nil {
			a.buildRevertConfirmDialog(c, p)
		}
		if a.AgentRuntime.Workflow.RevertModal != nil {
			a.buildRevertWithFilesDialog(c, p)
		}
		if a.AgentRuntime.Workflow.UndoConfirm != nil {
			a.buildDeliveryUndoConfirmDialog(c, p)
		}
		if a.RetryConfirm {
			a.buildRetryConfirmDialog(c, p)
		}
		if a.SessionList.Rename != nil && a.Bus.BuildSessionRenameDialog != nil {
			a.Bus.BuildSessionRenameDialog(c, p)
		}
		if a.SessionList.ConfirmDelete != nil && a.Bus.BuildSessionDeleteDialog != nil {
			a.Bus.BuildSessionDeleteDialog(c, p)
		}
	}
	if a.Lightbox != nil && len(a.Lightbox.Images) > 0 && a.Lightbox.PaneID == cp.ID {
		a.buildImageLightbox(c, p)
	}
}
