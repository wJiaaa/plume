// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package main

import "github.com/egoist/mygo/ui"

func (a *app) buildGlobalOverlays(c *ui.Context, p palette, drawerTop float32) {
	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(c, func() {})
	a.buildSidebarDrawer(c, p, drawerTop)
	a.buildSessionMenu(c, p)
	a.buildProjectMenu(c, p)
	a.buildProjectSortMenu(c, p)
	a.buildProjectPickerPopover(c, p)
	a.buildBranchMenuPopover(c, p)
	a.buildPermissionMenu(c, p)
	a.buildNotifyMenu(c, p)
	a.buildContextPopover(c, p)
	a.buildQuotePreviewPopover(c, p)
	a.buildComposerAutocompletePopover(c, p)
	a.buildThinkingMenu(c, p)
	a.buildPanelAddMenu(c, p)
	a.buildModelMenu(c, p)
	a.buildCmdKOverlay(c, p)
	a.buildSettingsOverlay(c, p)
	a.buildSettingsModelsOverlays(c, p)
	a.buildSessionRenameDialog(c, p)
	a.buildSessionDeleteDialog(c, p)
	a.buildProjectFoldersDialog(c, p)
	a.buildProjectRemoveDialog(c, p)
	a.buildProjectCreateDialog(c, p)
	a.buildFullAccessConfirmDialog(c, p)
	a.buildRevertConfirmDialog(c, p)
	a.buildRetryConfirmDialog(c, p)
	a.buildArchivedClearDialog(c, p)
	a.buildStorageAndArchiveConfirmDialogs(c, p)
	a.buildTerminalCloseConfirmDialog(c, p)
	a.buildTerminalRenameDialog(c, p)
	a.buildFilesConfirmDialogs(c, p)
	a.buildFileCandidatesPopover(c, p)
	a.buildModelSwitchConfirmDialog(c, p)
	a.buildSkinStudioDialogs(c, p)
	a.buildImageLightbox(c, p)
	a.buildToastViewport(c, p)
}
