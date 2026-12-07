// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package overlays

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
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
	if a.SessionList.Shortcuts.HasOverlay() {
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
	callOverlay(b.BuildRailMeterPopover, c, p)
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
	if a.Panels.StartPane.HasOpenMenu() {
		callOverlay(b.BuildStartPaneOverlays, c, p)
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

func (v *ctxPopoverView) renderMemoryFilesSegment(c *ui.Context, segTokens int) {
	row := v.renderMetricRowEl(c, "ctx-seg-memoryFiles", v.st.handleFor(false, "memoryFiles"),
		ctxSwatchSquare, kit.ContextSegmentColor("memoryFiles", v.p),
		popoverSegmentLabel(v.m, "memoryFiles"), segTokens, v.info.WindowTotal, v.activeMain, "memoryFiles", true)
	if row.Clicked() {
		v.st.memoryFilesOpen = !v.st.memoryFilesOpen
		c.Invalidate()
	}
	if !v.st.memoryFilesOpen {
		return
	}
	ui.Column(c.Key("ctx-mem-files")).FillWidth().Padding(2, 2, 4, 22).Gap(2).Children(func() {
		for idx, mf := range v.info.MemoryFiles {
			f := mf
			label := kit.ShortenHomePath(f.Path)
			fRow := ui.Row(c.Key(fmt.Sprintf("ctx-mf-%d", idx))).FillWidth().Padding(3, 6).Radius(v.p.RSM).
				AlignItems(ui.Center).Gap(theme.Space6).Cursor(ui.CursorPointer).Tooltip(f.Path)
			if fRow.Hovered() {
				fRow.Background(v.p.CardHover)
			}
			v.p.Hover(fRow)
			if fRow.Clicked() && v.onOpenFile != nil {
				v.onOpenFile(f.Path, filepath.Base(f.Path))
			}
			fRow.Children(func() {
				ui.Text(c, label).FontSize(theme.FontMicro).TextColor(v.p.InkMuted).Grow(1).MinWidth(0).SingleLine().TruncateStart()
				ui.Text(c, kit.FormatTokens(f.Tokens)).FontSize(theme.FontMicro).TextColor(v.p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
			})
		}
	})
}

func buildContextSwatch(c *ui.Context, p theme.Palette, kind ctxSwatchKind, col ui.Color) {
	switch kind {
	case ctxSwatchFreeSquare:
		ui.Box(c).Size(ctxSwatchSlotSize, ctxSwatchSlotSize).Radius(3).
			Background(p.Ink.Alpha(0.10)).Border(1, p.Ink.Alpha(0.24)).Shrink(0)
	case ctxSwatchCircle:
		ui.Box(c).Size(ctxSwatchSlotSize, ctxSwatchSlotSize).Center().Shrink(0).Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Background(col)
		})
	default:
		ui.Box(c).Size(ctxSwatchSlotSize, ctxSwatchSlotSize).Radius(3).Background(col).Shrink(0)
	}
}

func pointInRect(x, y float32, r ui.Rect) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

func formatContextPercent(part, total int) string {
	if total <= 0 || part <= 0 {
		return "0.0%"
	}
	pct := min(100.0, (float64(part)/float64(total))*100)
	if pct < 0.05 {
		return "<0.1%"
	}
	return fmt.Sprintf("%.1f%%", pct)
}

func popoverSegmentLabel(m locales.Messages, key string) string {
	switch key {
	case "systemPrompt":
		return m.ContextSegSystem()
	case "memoryFiles":
		return m.ContextSegMemoryFiles()
	case "tools":
		return m.ContextSegTools()
	case "subagents":
		return m.ContextSegSubagents()
	case "plugins":
		return m.ContextSegPlugins()
	case "mcpTools":
		return m.ContextSegMCPTools()
	case "skills":
		return m.ContextSegSkills()
	case "messages":
		return m.ContextSegMessages()
	default:
		return m.ContextSegFree()
	}
}
