// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package overlays

import (
	"fmt"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func callOverlay(fn func(theme.Palette), p theme.Palette) {
	if fn != nil {
		fn(p)
	}
}

func callOverlayAt(fn func(theme.Palette, float32), p theme.Palette, top float32) {
	if fn != nil {
		fn(p, top)
	}
}

func (a *view) showPopoverOverlay(fn func(theme.Palette), p theme.Palette, cond func() bool, domains ...kit.UIDomain) {
	if fn == nil {
		return
	}
	kit.PopoverHost(p, func() bool {
		if len(domains) == 0 {
			a.Signals.Watch(kit.DomainOverlays)
		} else {
			for _, d := range domains {
				a.Signals.Watch(d)
			}
		}
		return cond()
	}, kit.PopoverHostOptions{ReducedFunc: a.ReduceMotion}, func() { fn(p) })
}

func (a *view) showOverlay(fn func(theme.Palette), p theme.Palette, cond func() bool, domains ...kit.UIDomain) {
	if fn == nil {
		return
	}
	ui.Show(func() bool {
		if len(domains) == 0 {
			a.Signals.Watch(kit.DomainOverlays)
		} else {
			for _, d := range domains {
				a.Signals.Watch(d)
			}
		}
		return cond()
	}, func() {
		fn(p)
	})
}

func (a *view) buildGlobalOverlays(p theme.Palette, drawerTop float32) {
	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(func() {})
	host := a.host.orEmpty()
	b := host.Builders
	if b == nil {
		b = &OverlayBuilders{}
	}
	anchorInPopout := func() bool { return a.IsPopoutPaneID(a.Overlays.AnchorPaneID) }
	targetInPopout := func() bool { return a.IsPopoutPaneID(a.Overlays.TargetPaneID) }

	callOverlayAt(b.BuildSidebarDrawer, p, drawerTop)
	a.showPopoverOverlay(b.BuildSessionMenu, p, func() bool {
		return a.SessionList.Menu != nil && !(a.SessionList.Menu.BelowAnchor && anchorInPopout())
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectMenu, p, func() bool {
		return a.Workspace.ProjectMenu != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectSortMenu, p, func() bool {
		return a.SessionList.ProjectSortMenuOpen
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildSidebarShortcutsPicker, p, func() bool {
		return a.SessionList.Shortcuts.HasOverlay()
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectPickerPopover, p, func() bool {
		return !anchorInPopout() && a.Workspace.ProjectPickerOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildBranchMenuPopover, p, func() bool {
		return !anchorInPopout() && a.Workspace.BranchMenuOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildPermissionMenu, p, func() bool {
		return !anchorInPopout() && a.Overlays.PermMenuOpen
	}, kit.DomainOverlays)
	a.buildNotifyMenu(p)
	callOverlay(b.BuildSkinStudioQuickPopover, p)
	callOverlay(b.BuildRailMeterPopover, p)
	a.showPopoverOverlay(a.buildContextPopover, p, func() bool {
		return !anchorInPopout() && a.Overlays.ContextMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildQuotePreviewPopover, p, func() bool {
		if anchorInPopout() {
			return false
		}
		anchorPane := state.AnchorPane(a.App)
		return a.Composer.QuotePreviewID != "" || (anchorPane != nil && anchorPane.Composer.QuotePreviewID != "")
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildComposerAutocompletePopover, p, func() bool {
		if anchorInPopout() {
			return false
		}
		anchorPane := state.AnchorPane(a.App)
		return a.Composer.Ac.Open || (anchorPane != nil && anchorPane.Composer.Ac.Open)
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildThinkingMenu, p, func() bool {
		return !anchorInPopout() && a.Overlays.ThinkingMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(b.BuildPanelAddMenu, p, func() bool {
		return a.Panels.PanelAddMenuOpen
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showPopoverOverlay(b.BuildStartPaneOverlays, p, func() bool {
		return a.Panels.StartPane.HasOpenMenu()
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showPopoverOverlay(b.BuildModelMenu, p, func() bool {
		return !anchorInPopout() && a.Overlays.ModelMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildEnvironmentOverlays, p, func() bool {
		_ = a.Overlays.EnvCard.Version()
		_ = a.AgentRuntime.EnvRuntime.Version()
		return a.Overlays.EnvCard.HasOpenOverlay() || a.AgentRuntime.EnvRuntime.ScriptsMenuOpen
	}, kit.DomainOverlays)
	callOverlay(b.BuildDiagnosticsOverlays, p)
	a.showOverlay(b.BuildEnvCommitDialogOverlay, p, func() bool {
		return a.Workspace.EnvCommitState != nil && a.Workspace.EnvCommitState.CommitDialogOpen
	}, kit.DomainOverlays)
	a.buildCmdKOverlay(p)
	callOverlay(b.BuildSettingsOverlay, p)
	callOverlay(b.BuildSkinStudioOverlay, p)
	ui.Show(func() bool {
		a.Signals.Watch(kit.DomainSettings)
		a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsOpen
	}, func() {
		callOverlay(b.BuildSettingsModelsOverlays, p)
		callOverlay(b.BuildCommandsSettingsOverlays, p)
		callOverlay(b.BuildPersonalizationSettingsOverlays, p)
		callOverlay(b.BuildScriptsSettingsOverlays, p)
		callOverlay(b.BuildSettingsExtOverlays, p)
	})
	callOverlay(b.BuildExtensionsOverlays, p)
	a.showOverlay(b.BuildUpdateDialog, p, func() bool {
		return b.IsUpdateDialogOpen != nil && b.IsUpdateDialogOpen()
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildSessionRenameDialog, p, func() bool {
		return a.SessionList.Rename != nil && !targetInPopout()
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildSessionDeleteDialog, p, func() bool {
		return a.SessionList.ConfirmDelete != nil && !targetInPopout()
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectFoldersDialog, p, func() bool {
		return a.Workspace.ProjectFoldersModal != ""
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectRemoveDialog, p, func() bool {
		return a.Workspace.ProjectRemoveConfirm != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectCreateDialog, p, func() bool {
		return a.Workspace.ProjectCreate != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildFullAccessConfirmDialog, p, func() bool {
		return a.Overlays.FullAccessConfirm && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertConfirmDialog, p, func() bool {
		return a.Overlays.RevertConfirm != nil && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertWithFilesDialog, p, func() bool {
		return a.AgentRuntime.Workflow.RevertModal != nil && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildDeliveryUndoConfirmDialog, p, func() bool {
		return a.AgentRuntime.Workflow.UndoConfirm != nil && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRetryConfirmDialog, p, func() bool {
		return a.Overlays.RetryConfirm && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildArchivedClearDialog, p, func() bool {
		return a.Settings.ArchivedClearConfirm
	}, kit.DomainOverlays, kit.DomainSettings)
	a.showOverlay(b.BuildStorageAndArchiveConfirmDialogs, p, func() bool {
		return a.Overlays.StoragePurgeConfirm != nil || len(a.Overlays.ArchivedBatchDeleteIDs) > 0
	}, kit.DomainOverlays, kit.DomainSettings)
	a.showOverlay(b.BuildTerminalCloseConfirmDialog, p, func() bool {
		return a.Overlays.TerminalCloseConfirm != nil
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showOverlay(b.BuildTerminalRenameDialog, p, func() bool {
		return a.Overlays.TerminalRename != nil
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showOverlay(b.BuildFilesConfirmDialogs, p, func() bool {
		return (a.Overlays.FileDeleteConfirm != nil && len(a.Overlays.FileDeleteConfirm.Paths) > 0) || a.Overlays.FileConflictConfirm != nil
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showOverlay(b.BuildFileCandidatesPopover, p, func() bool {
		return a.Overlays.FileCandidatesMenu != nil && len(a.Overlays.FileCandidatesMenu.Candidates) > 0 && !a.IsPopoutPaneID(a.Overlays.FileCandidatesMenu.PaneID)
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildModelSwitchConfirmDialog, p, func() bool {
		return a.Overlays.ModelSwitchConfirm != nil
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildSkinStudioDialogs, p, func() bool {
		return a.SkinStudio.SaveDialogOpen || a.SkinStudio.ImportDialogOpen || a.SkinStudio.RemoveConfirm != nil
	}, kit.DomainOverlays)
	a.buildImageLightboxFor(p, func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && !a.IsPopoutPaneID(lb.PaneID)
	})
	if host.Annotate != nil {
		deskannotate.BuildOverlay(a.App, host.Annotate, p)
	}
	callOverlayAt(b.BuildSidebarHoverCard, p, drawerTop)
	callOverlay(b.BuildSidebarCarriedPill, p)
	a.buildToastViewport(p)
}

// buildSessionWindowOverlays 在独立会话窗口自身的 ui.Context 中按窗格归属挂载输入框相关弹层与确认框。
func (a *view) buildSessionWindowOverlays(p theme.Palette, cp *state.ChatPane) {
	ui.Overlay(func() {})
	if cp == nil {
		return
	}
	host := a.host.orEmpty()
	b := host.Builders
	if b == nil {
		b = &OverlayBuilders{}
	}
	isAnchor := func() bool { return a.Overlays.AnchorPaneID == cp.ID }
	isTarget := func() bool { return a.Overlays.TargetPaneID == cp.ID }

	a.showPopoverOverlay(b.BuildSessionMenu, p, func() bool {
		return isAnchor() && a.SessionList.Menu != nil && a.SessionList.Menu.BelowAnchor
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectPickerPopover, p, func() bool {
		return isAnchor() && a.Workspace.ProjectPickerOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildBranchMenuPopover, p, func() bool {
		return isAnchor() && a.Workspace.BranchMenuOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildPermissionMenu, p, func() bool {
		return isAnchor() && a.Overlays.PermMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildContextPopover, p, func() bool {
		return isAnchor() && a.Overlays.ContextMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildQuotePreviewPopover, p, func() bool {
		return isAnchor() && cp.Composer.QuotePreviewID != ""
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildComposerAutocompletePopover, p, func() bool {
		return isAnchor() && cp.Composer.Ac.Open
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildThinkingMenu, p, func() bool {
		return isAnchor() && a.Overlays.ThinkingMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(b.BuildModelMenu, p, func() bool {
		return isAnchor() && a.Overlays.ModelMenuOpen
	}, kit.DomainOverlays)
	kit.PopoverHost(p, func() bool {
		a.Signals.Watch(kit.DomainOverlays)
		sw := a.PopoutWindowForPane(cp.ID)
		if sw == nil {
			return false
		}
		_ = sw.EnvCard.Version()
		_ = sw.EnvRuntime.Version()
		return sw.EnvCard.HasOpenOverlay() || sw.EnvRuntime.ScriptsMenuOpen
	}, kit.PopoverHostOptions{}, func() {
		a.buildEnvironmentOverlaysFor(p, cp)
	})
	a.showPopoverOverlay(b.BuildFileCandidatesPopover, p, func() bool {
		return a.Overlays.FileCandidatesMenu != nil && len(a.Overlays.FileCandidatesMenu.Candidates) > 0 && a.Overlays.FileCandidatesMenu.PaneID == cp.ID
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildFullAccessConfirmDialog, p, func() bool {
		return isTarget() && a.Overlays.FullAccessConfirm
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertConfirmDialog, p, func() bool {
		return isTarget() && a.Overlays.RevertConfirm != nil
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertWithFilesDialog, p, func() bool {
		return isTarget() && a.AgentRuntime.Workflow.RevertModal != nil
	}, kit.DomainOverlays)
	a.showOverlay(a.buildDeliveryUndoConfirmDialog, p, func() bool {
		return isTarget() && a.AgentRuntime.Workflow.UndoConfirm != nil
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRetryConfirmDialog, p, func() bool {
		return isTarget() && a.Overlays.RetryConfirm
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildSessionRenameDialog, p, func() bool {
		return isTarget() && a.SessionList.Rename != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildSessionDeleteDialog, p, func() bool {
		return isTarget() && a.SessionList.ConfirmDelete != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.buildImageLightboxFor(p, func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && lb.PaneID == cp.ID
	})
}

func (v *ctxPopoverView) renderMemoryFilesSegment(segTokens int) {
	row := v.renderMetricRowEl("ctx-seg-memoryFiles",
		ctxSwatchSquare, kit.ContextSegmentColor("memoryFiles", v.p),
		popoverSegmentLabel(v.m, "memoryFiles"), segTokens, v.info.WindowTotal, v.activeMain, "memoryFiles", true)
	row.OnClick(func() {
		v.memoryFilesOpen.Set(!v.memoryFilesOpen.Peek())
	})
	ui.Show(v.memoryFilesOpen.Get, func() {
		ui.Column().Key("ctx-mem-files").Style(
			s.Width(s.Fill), s.Padding(2, 2, 4, 22), s.Gap(2),
		).Children(func() {
			for idx, mf := range v.info.MemoryFiles {
				f := mf
				label := kit.ShortenHomePath(f.Path)
				fRow := ui.Row().Key(fmt.Sprintf("ctx-mf-%d", idx)).Style(
					s.Width(s.Fill), s.Padding(3, 6), s.Radius(v.p.RSM),
					s.Align(s.Center), s.Gap(theme.Space6), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(v.p.CardHover)),
				)
				v.p.Hover(fRow)
				theme.AttachTooltip(fRow, f.Path, theme.TooltipTop)
				fRow.OnClick(func() {
					if v.onOpenFile != nil {
						v.onOpenFile(f.Path, filepath.Base(f.Path))
					}
				})
				fRow.Children(func() {
					ui.Text(label).Style(
						s.FontSize(theme.FontMicro), s.TextColor(v.p.InkMuted),
						s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					).TruncateStart()
					ui.Text(kit.FormatTokens(f.Tokens)).Style(
						s.FontSize(theme.FontMicro), s.TextColor(v.p.InkFaint),
						s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
					)
				})
			}
		})
	})
}

func buildContextSwatch(p theme.Palette, kind ctxSwatchKind, col s.Color) {
	switch kind {
	case ctxSwatchFreeSquare:
		ui.Box().Style(
			s.Width(ctxSwatchSlotSize), s.Height(ctxSwatchSlotSize), s.Radius(3),
			s.Background(p.Ink.Alpha(0.10)), s.BorderWidth(1), s.BorderColor(p.Ink.Alpha(0.24)),
			s.NoShrink(true),
		)
	case ctxSwatchCircle:
		ui.Box().Style(
			s.Width(ctxSwatchSlotSize), s.Height(ctxSwatchSlotSize),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(col))
		})
	default:
		ui.Box().Style(
			s.Width(ctxSwatchSlotSize), s.Height(ctxSwatchSlotSize), s.Radius(3),
			s.Background(col), s.NoShrink(true),
		)
	}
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
