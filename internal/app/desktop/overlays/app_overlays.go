// app_overlays.go 统一挂载主窗口常驻浮层、弹出菜单、确认弹窗、灯箱与顶部提示条，保证退场动画完整播完。
package overlays

import (
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

// BuildGlobalOverlaysLive 挂载主窗口常驻浮层，支持动态顶栏内边距读取函数（供 shell/view.go 选用）。
func BuildGlobalOverlaysLive(a *state.App, h *Host, drawerTopFn func() float32) {
	(&view{App: a, host: h.orEmpty()}).buildGlobalOverlaysWithTop(0, drawerTopFn)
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
	kit.PopoverHost(func() bool {
		if len(domains) == 0 {
			a.Signals.Watch(kit.DomainOverlays)
		} else {
			for _, d := range domains {
				a.Signals.Watch(d)
			}
		}
		return cond()
	}, kit.PopoverHostOptions{}, fn)
}

func (a *view) showOverlay(fn func(), cond func() bool, domains ...kit.UIDomain) {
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
	}, fn)
}

func (a *view) buildGlobalOverlays(drawerTop float32) {
	a.buildGlobalOverlaysWithTop(drawerTop, nil)
}

func (a *view) buildGlobalOverlaysWithTop(drawerTop float32, drawerTopFn func() float32) {
	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(func() {})
	host := a.host.orEmpty()
	b := host.Builders
	if b == nil {
		b = &OverlayBuilders{}
	}
	anchorInPopout := func() bool { return a.IsPopoutPaneID(a.Overlays.AnchorPaneID) }
	targetInPopout := func() bool { return a.IsPopoutPaneID(a.Overlays.TargetPaneID) }

	callOverlayAtLive(b.BuildSidebarDrawer, drawerTop, drawerTopFn)
	a.showPopoverOverlay(b.BuildSessionMenu, func() bool {
		return a.SessionList.Menu != nil && !(a.SessionList.Menu.BelowAnchor && anchorInPopout())
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectMenu, func() bool {
		return a.Workspace.ProjectMenu != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectSortMenu, func() bool {
		return a.SessionList.ProjectSortMenuOpen
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildSidebarShortcutsPicker, func() bool {
		return a.SessionList.Shortcuts.HasOverlay()
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectPickerPopover, func() bool {
		return !anchorInPopout() && a.Workspace.ProjectPickerOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildBranchMenuPopover, func() bool {
		return !anchorInPopout() && a.Workspace.BranchMenuOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildPermissionMenu, func() bool {
		return !anchorInPopout() && a.Overlays.PermMenuOpen
	}, kit.DomainOverlays)
	a.buildNotifyMenu()
	callOverlay(b.BuildRailMeterPopover)
	a.showPopoverOverlay(a.buildContextPopover, func() bool {
		return !anchorInPopout() && a.Overlays.ContextMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildQuotePreviewPopover, func() bool {
		if anchorInPopout() {
			return false
		}
		anchorPane := state.AnchorPane(a.App)
		return a.Composer.QuotePreviewID != "" || (anchorPane != nil && anchorPane.Composer.QuotePreviewID != "")
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildComposerAutocompletePopover, func() bool {
		if anchorInPopout() {
			return false
		}
		anchorPane := state.AnchorPane(a.App)
		return a.Composer.Ac.Open || (anchorPane != nil && anchorPane.Composer.Ac.Open)
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildThinkingMenu, func() bool {
		return !anchorInPopout() && a.Overlays.ThinkingMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(b.BuildPanelAddMenu, func() bool {
		return a.Panels.PanelAddMenuOpen
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showPopoverOverlay(b.BuildStartPaneOverlays, func() bool {
		return a.Panels.StartPane.HasOpenMenu()
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showPopoverOverlay(b.BuildModelMenu, func() bool {
		return !anchorInPopout() && a.Overlays.ModelMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildEnvironmentOverlays, func() bool {
		_ = a.Overlays.EnvCard.Version()
		_ = a.AgentRuntime.EnvRuntime.Version()
		return a.Overlays.EnvCard.HasOpenOverlay() || a.AgentRuntime.EnvRuntime.ScriptsMenuOpen
	}, kit.DomainOverlays)
	callOverlay(b.BuildDiagnosticsOverlays)
	a.showOverlay(b.BuildEnvCommitDialogOverlay, func() bool {
		return a.Workspace.EnvCommitState != nil && a.Workspace.EnvCommitState.CommitDialogOpen
	}, kit.DomainOverlays)
	a.buildCmdKOverlay()
	callOverlay(b.BuildSettingsOverlay)
	callOverlay(b.BuildSkinStudioOverlay)
	ui.Show(func() bool {
		a.Signals.Watch(kit.DomainSettings)
		a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsOpen
	}, func() {
		callOverlay(b.BuildSettingsModelsOverlays)
		callOverlay(b.BuildCommandsSettingsOverlays)
		callOverlay(b.BuildPersonalizationSettingsOverlays)
		callOverlay(b.BuildScriptsSettingsOverlays)
		callOverlay(b.BuildSettingsExtOverlays)
	})
	callOverlay(b.BuildExtensionsOverlays)
	a.showOverlay(b.BuildUpdateDialog, func() bool {
		return b.IsUpdateDialogOpen != nil && b.IsUpdateDialogOpen()
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildSessionRenameDialog, func() bool {
		return a.SessionList.Rename != nil && !targetInPopout()
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildSessionDeleteDialog, func() bool {
		return a.SessionList.ConfirmDelete != nil && !targetInPopout()
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectFoldersDialog, func() bool {
		return a.Workspace.ProjectFoldersModal != ""
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectRemoveDialog, func() bool {
		return a.Workspace.ProjectRemoveConfirm != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildProjectCreateDialog, func() bool {
		return a.Workspace.ProjectCreate != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildFullAccessConfirmDialog, func() bool {
		return a.Overlays.FullAccessConfirm && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertConfirmDialog, func() bool {
		return a.Overlays.RevertConfirm != nil && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertWithFilesDialog, func() bool {
		return a.AgentRuntime.Workflow.RevertModal != nil && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildDeliveryUndoConfirmDialog, func() bool {
		return a.AgentRuntime.Workflow.UndoConfirm != nil && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRetryConfirmDialog, func() bool {
		return a.Overlays.RetryConfirm && !targetInPopout()
	}, kit.DomainOverlays)
	a.showOverlay(a.buildArchivedClearDialog, func() bool {
		return a.Settings.ArchivedClearConfirm
	}, kit.DomainOverlays, kit.DomainSettings)
	a.showOverlay(b.BuildStorageAndArchiveConfirmDialogs, func() bool {
		return a.Overlays.StoragePurgeConfirm != nil || len(a.Overlays.ArchivedBatchDeleteIDs) > 0
	}, kit.DomainOverlays, kit.DomainSettings)
	a.showOverlay(b.BuildTerminalCloseConfirmDialog, func() bool {
		return a.Overlays.TerminalCloseConfirm != nil
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showOverlay(b.BuildTerminalRenameDialog, func() bool {
		return a.Overlays.TerminalRename != nil
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showOverlay(b.BuildFilesConfirmDialogs, func() bool {
		return (a.Overlays.FileDeleteConfirm != nil && len(a.Overlays.FileDeleteConfirm.Paths) > 0) || a.Overlays.FileConflictConfirm != nil
	}, kit.DomainOverlays, kit.DomainPanel)
	a.showOverlay(b.BuildFileCandidatesPopover, func() bool {
		return a.Overlays.FileCandidatesMenu != nil && len(a.Overlays.FileCandidatesMenu.Candidates) > 0 && !a.IsPopoutPaneID(a.Overlays.FileCandidatesMenu.PaneID)
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildModelSwitchConfirmDialog, func() bool {
		return a.Overlays.ModelSwitchConfirm != nil
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildSkinStudioDialogs, func() bool {
		return a.SkinStudio.SaveDialogOpen || a.SkinStudio.ImportDialogOpen || a.SkinStudio.RemoveConfirm != nil
	}, kit.DomainOverlays)
	a.buildImageLightboxFor(func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && !a.IsPopoutPaneID(lb.PaneID)
	})
	if host.Annotate != nil {
		deskannotate.BuildOverlay(a.App, host.Annotate)
	}
	callOverlayAtLive(b.BuildSidebarHoverCard, drawerTop, drawerTopFn)
	callOverlay(b.BuildSidebarCarriedPill)
	a.buildToastViewport()
}

// buildSessionWindowOverlays 在独立会话窗口自身的 ui.Context 中按窗格归属挂载输入框相关弹层与确认框。
func (a *view) buildSessionWindowOverlays(cp *state.ChatPane) {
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

	a.showPopoverOverlay(b.BuildSessionMenu, func() bool {
		return isAnchor() && a.SessionList.Menu != nil && a.SessionList.Menu.BelowAnchor
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showPopoverOverlay(b.BuildProjectPickerPopover, func() bool {
		return isAnchor() && a.Workspace.ProjectPickerOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildBranchMenuPopover, func() bool {
		return isAnchor() && a.Workspace.BranchMenuOpen
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildPermissionMenu, func() bool {
		return isAnchor() && a.Overlays.PermMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildContextPopover, func() bool {
		return isAnchor() && a.Overlays.ContextMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(a.buildQuotePreviewPopover, func() bool {
		return isAnchor() && cp.Composer.QuotePreviewID != ""
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildComposerAutocompletePopover, func() bool {
		return isAnchor() && cp.Composer.Ac.Open
	}, kit.DomainOverlays, kit.DomainComposer)
	a.showPopoverOverlay(b.BuildThinkingMenu, func() bool {
		return isAnchor() && a.Overlays.ThinkingMenuOpen
	}, kit.DomainOverlays)
	a.showPopoverOverlay(b.BuildModelMenu, func() bool {
		return isAnchor() && a.Overlays.ModelMenuOpen
	}, kit.DomainOverlays)
	kit.PopoverHost(func() bool {
		a.Signals.Watch(kit.DomainOverlays)
		sw := a.PopoutWindowForPane(cp.ID)
		if sw == nil {
			return false
		}
		_ = sw.EnvCard.Version()
		_ = sw.EnvRuntime.Version()
		return sw.EnvCard.HasOpenOverlay() || sw.EnvRuntime.ScriptsMenuOpen
	}, kit.PopoverHostOptions{}, func() {
		a.buildEnvironmentOverlaysFor(cp)
	})
	a.showPopoverOverlay(b.BuildFileCandidatesPopover, func() bool {
		return a.Overlays.FileCandidatesMenu != nil && len(a.Overlays.FileCandidatesMenu.Candidates) > 0 && a.Overlays.FileCandidatesMenu.PaneID == cp.ID
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildFullAccessConfirmDialog, func() bool {
		return isTarget() && a.Overlays.FullAccessConfirm
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertConfirmDialog, func() bool {
		return isTarget() && a.Overlays.RevertConfirm != nil
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRevertWithFilesDialog, func() bool {
		return isTarget() && a.AgentRuntime.Workflow.RevertModal != nil
	}, kit.DomainOverlays)
	a.showOverlay(a.buildDeliveryUndoConfirmDialog, func() bool {
		return isTarget() && a.AgentRuntime.Workflow.UndoConfirm != nil
	}, kit.DomainOverlays)
	a.showOverlay(a.buildRetryConfirmDialog, func() bool {
		return isTarget() && a.Overlays.RetryConfirm
	}, kit.DomainOverlays)
	a.showOverlay(b.BuildSessionRenameDialog, func() bool {
		return isTarget() && a.SessionList.Rename != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.showOverlay(b.BuildSessionDeleteDialog, func() bool {
		return isTarget() && a.SessionList.ConfirmDelete != nil
	}, kit.DomainOverlays, kit.DomainSidebar)
	a.buildImageLightboxFor(func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0 && lb.PaneID == cp.ID
	})
}

func (v *ctxPopoverView) renderMemoryFilesSegment(tokensFn, totalFn func() int) {
	hasFiles := func() bool { return len(v.usage.Get().info.MemoryFiles) > 0 }
	row := v.renderMetricRowEl("ctx-seg-memoryFiles", ctxSwatchSquare,
		func(cur theme.Palette) s.Color { return kit.ContextSegmentColor("memoryFiles", cur) },
		func(m locales.Messages) string { return popoverSegmentLabel(m, "memoryFiles") },
		tokensFn, totalFn, v.activeMain, "memoryFiles", hasFiles)
	row.OnClick(func() {
		if len(v.usage.Peek().info.MemoryFiles) > 0 {
			v.memoryFilesOpen.Set(!v.memoryFilesOpen.Peek())
		}
	})
	pathsMemo := ui.NewMemoFunc(func() []string {
		files := v.usage.Get().info.MemoryFiles
		out := make([]string, len(files))
		for i, f := range files {
			out[i] = f.Path
		}
		return out
	}, slices.Equal)
	inkMutedCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaintCol := theme.ColorOf(v.r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Show(func() bool { return v.memoryFilesOpen.Get() && hasFiles() }, func() {
		ui.Column().Key("ctx-mem-files").Style(s.Width(s.Fill), s.Padding(2, 2, 4, 22), s.Gap(2)).Children(func() {
			ui.For(pathsMemo, func(p string) string { return p }, func(filePath string) {
				fRow := ui.Row().Key("ctx-mf-"+filePath).Style(
					s.Width(s.Fill), s.Padding(3, 6), s.Align(s.Center), s.Gap(theme.Space6), s.Cursor(s.CursorPointer),
					theme.StyleOf(v.r, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
					}),
				)
				theme.AttachTooltip(fRow, filePath, theme.TooltipTop)
				fRow.OnClick(func() {
					if v.onOpenFile != nil {
						v.onOpenFile(filePath, filepath.Base(filePath))
					}
				})
				fRow.Children(func() {
					ui.Text(kit.ShortenHomePath(filePath)).Style(
						s.FontSize(theme.FontMicro), s.TextColor(inkMutedCol),
						s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					).TruncateStart()
					ui.Text(func() string {
						for _, f := range v.usage.Get().info.MemoryFiles {
							if f.Path == filePath {
								return kit.FormatTokens(f.Tokens)
							}
						}
						return "0"
					}).Style(s.FontSize(theme.FontMicro), s.TextColor(inkFaintCol), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
				})
			})
		})
	})
}

func (v *ctxPopoverView) buildReactiveSegmentedBar(
	key string, h, gap float32, totalFn func() float32,
	segsFn func(theme.Palette) []display.BarSegment,
	trackColorFn func(theme.Palette, string) s.Color, activeSig *ui.Signal[string],
) {
	bar := ui.Box().Key(key).Style(
		s.Width(s.Fill), s.Height(h), s.Radius(h/2), s.Overflow(s.Clip),
		s.Background(func() s.Color { return trackColorFn(v.r.Get(), activeSig.Get()) }),
	)
	bar.Draw(func(painter *ui.Painter, rect ui.Rect) {
		cur := v.r.Peek()
		segs := dimBarSegments(segsFn(cur), activeSig.Peek())
		paintSegmentedBarRects(painter, rect, gap, totalFn(), segs, cur.Accent)
	})
	theme.RepaintOn(bar, v.r)
	ui.Watch(activeSig.Get, func(_, _ string) {
		if bar.Valid() {
			bar.Repaint()
		}
	})
	ui.Effect(func() {
		_ = v.usage.Get()
		if bar.Valid() {
			bar.Repaint()
		}
	})
}
