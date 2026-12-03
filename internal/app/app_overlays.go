// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package app

import "github.com/egoist/mygo/ui"

func (a *app) buildGlobalOverlays(c *ui.Context, p palette, drawerTop float32) {
	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(c, func() {})
	a.buildSidebarDrawer(c, p, drawerTop)
	// 以下弹层/弹窗在关闭态前置短路，避免进入函数即把 ~1.2KB 的 palette 值拷贝逃逸到堆上。
	if a.sessionList.menu != nil {
		a.buildSessionMenu(c, p)
	}
	if a.projectMenu != nil {
		a.buildProjectMenu(c, p)
	}
	if a.sessionList.projectSortMenuOpen {
		a.buildProjectSortMenu(c, p)
	}
	if a.projectPickerOpen {
		a.buildProjectPickerPopover(c, p)
	}
	if a.branchMenuOpen {
		a.buildBranchMenuPopover(c, p)
	}
	if a.permMenuOpen {
		a.buildPermissionMenu(c, p)
	}
	if a.notifyMenuOpen {
		a.buildNotifyMenu(c, p)
	}
	if a.contextMenuOpen {
		a.buildContextPopover(c, p)
	}
	if a.quotePreviewID != "" {
		a.buildQuotePreviewPopover(c, p)
	}
	if a.ac.open {
		a.buildComposerAutocompletePopover(c, p)
	}
	if a.thinkingMenuOpen {
		a.buildThinkingMenu(c, p)
	}
	if a.panelAddMenuOpen {
		a.buildPanelAddMenu(c, p)
	}
	if a.modelMenuOpen {
		a.buildModelMenu(c, p)
	}
	if a.envCard.HasOpenOverlay() {
		a.buildEnvironmentOverlays(c, p)
	}
	if a.envCommitState != nil && a.envCommitState.commitDialogOpen {
		a.buildEnvCommitDialogOverlay(c, p)
	}
	a.buildCmdKOverlay(c, p)
	a.buildSettingsOverlay(c, p)
	if a.settingsOpen {
		a.buildSettingsModelsOverlays(c, p)
		a.buildCommandsSettingsOverlays(c, p)
	}
	if a.sessionList.rename != nil {
		a.buildSessionRenameDialog(c, p)
	}
	if a.sessionList.confirmDelete != nil {
		a.buildSessionDeleteDialog(c, p)
	}
	if a.projectFoldersModal != "" {
		a.buildProjectFoldersDialog(c, p)
	}
	if a.projectRemoveConfirm != nil {
		a.buildProjectRemoveDialog(c, p)
	}
	if a.projectCreate != nil {
		a.buildProjectCreateDialog(c, p)
	}
	if a.fullAccessConfirm {
		a.buildFullAccessConfirmDialog(c, p)
	}
	if a.revertConfirm != nil {
		a.buildRevertConfirmDialog(c, p)
	}
	if a.retryConfirm {
		a.buildRetryConfirmDialog(c, p)
	}
	if a.archivedClearConfirm {
		a.buildArchivedClearDialog(c, p)
	}
	if a.storagePurgeConfirm != nil || len(a.archivedBatchDeleteIDs) > 0 {
		a.buildStorageAndArchiveConfirmDialogs(c, p)
	}
	if a.terminalCloseConfirm != nil {
		a.buildTerminalCloseConfirmDialog(c, p)
	}
	if a.terminalRename != nil {
		a.buildTerminalRenameDialog(c, p)
	}
	if (a.fileDeleteConfirm != nil && len(a.fileDeleteConfirm.paths) > 0) || a.fileConflictConfirm != nil {
		a.buildFilesConfirmDialogs(c, p)
	}
	if a.fileCandidatesMenu != nil && len(a.fileCandidatesMenu.candidates) > 0 {
		a.buildFileCandidatesPopover(c, p)
	}
	if a.modelSwitchConfirm != nil {
		a.buildModelSwitchConfirmDialog(c, p)
	}
	if a.skinStudio.saveDialogOpen || a.skinStudio.importDialogOpen || a.skinStudio.removeConfirm != nil {
		a.buildSkinStudioDialogs(c, p)
	}
	if a.lightbox != nil && len(a.lightbox.images) > 0 {
		a.buildImageLightbox(c, p)
	}
	a.buildSidebarHoverCard(c, p, drawerTop)
	a.buildSidebarCarriedPill(c, p)
	a.buildToastViewport(c, p)
}
