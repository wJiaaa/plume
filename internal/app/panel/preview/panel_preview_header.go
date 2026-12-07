// panel_preview_header.go 渲染对齐 Electron FileHeader 的预览顶栏：彩色类型图标、路径面包屑、下拉文件树浮层、外部打开与访达定位。
package preview

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// previewHeaderCrumb 将文件路径拆分为「父目录面包屑 + 文件名」，对齐 Electron FileHeader.tsx：
// 工作区内展示相对父目录（根目录顶层文件展示根目录名）；工作区外仅展示所在上一级目录名。
func previewHeaderCrumb(filePath string, roots []string) (parent, base string) {
	raw := strings.TrimSpace(filePath)
	if raw == "" {
		return "", ""
	}
	clean := filepath.Clean(raw)
	if clean == "" || clean == "." {
		return "", ""
	}
	base = filepath.Base(clean)
	if base == string(filepath.Separator) {
		return "", base
	}
	formatMatch := func(r, rel string) (string, string) {
		if rel == "." {
			return "", base
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		if dir == "." || dir == "" {
			rootBase := filepath.Base(filepath.Clean(r))
			if rootBase == string(filepath.Separator) || rootBase == "." {
				return "", base
			}
			return rootBase, base
		}
		return strings.ReplaceAll(dir, "/", " / "), base
	}
	// 先做零 syscall 的词法匹配，未命中时再回退 Canonical 解析软链。
	for _, r := range roots {
		if rel, ok := previewRelToRootLex(r, clean); ok {
			return formatMatch(r, rel)
		}
	}
	if len(roots) > 0 {
		canonClean := workspace.Canonical(clean)
		for _, r := range roots {
			if rel, ok := previewRelToRoot(r, clean, canonClean); ok {
				return formatMatch(r, rel)
			}
		}
	}
	dir := filepath.Dir(clean)
	if dir != "" && dir != "." && dir != clean {
		pBase := filepath.Base(dir)
		if pBase != string(filepath.Separator) && pBase != "." {
			return pBase, base
		}
	}
	return "", base
}

func previewShouldUseCodeEditor(mode state.PreviewMode) bool {
	return mode == state.PreviewCode || mode == state.PreviewMarkdown
}

func (a *view) buildPreviewHeader(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	_, _, roots := a.workspaceForTab(tab)
	parentCrumb, baseName := previewHeaderCrumb(st.Path, roots)
	if baseName == "" {
		baseName = st.RelPath
	}
	look := icons.FileLookFor(baseName, false, false)
	canPickTree := len(roots) > 0 && a.host.BuildPreviewFileTree != nil && a.host.PreparePreviewFileTree != nil
	if st.TreePopoverOpen && (!canPickTree || st.TreeState == nil) {
		st.TreePopoverOpen = false
		if st.TreeState != nil {
			st.TreeState.TreeGen++
			st.TreeState.StopSearch()
		}
	}

	ui.Row(c.Key(fmt.Sprintf("preview-hdr-%d", tab.Id))).Shrink(0).FillWidth().Height(36).Padding(0, 8, 0, 12).Gap(4).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Icon(c, look.Icon).Size(14, 14).TextColor(look.Color(p.DarkMix)).Shrink(0)

		// 面包屑路径与快捷文件树下拉触发器（父目录优先收缩，保住文件名可读性）
		ui.Row(c.Key(fmt.Sprintf("prev-crumb-%d", tab.Id))).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
			if parentCrumb != "" {
				ui.Text(c, parentCrumb).FontSize(12.5).TextColor(p.InkMuted).Tooltip(st.Path).SingleLine().Shrink(2).MinWidth(0)
				ui.Icon(c, icons.Chevron).Size(11, 11).TextColor(p.InkFaint).Shrink(0)
			}
			ui.Text(c, baseName).FontSize(12.5).TextColor(p.Ink).Tooltip(st.Path).SingleLine().Shrink(1).MinWidth(0)
			if canPickTree {
				kit.IconButton(c, p, kit.IconButtonSpec{
					Key:         fmt.Sprintf("prev-tree-btn-%d", tab.Id),
					Icon:        icons.ChevronDown,
					Label:       m.MenuProjectFiles(),
					Tooltip:     m.MenuProjectFiles(),
					NoTooltip:   st.TreePopoverOpen,
					Size:        20,
					IconSize:    11,
					Radius:      p.RSM,
					Active:      st.TreePopoverOpen,
					HasExpanded: true,
					Expanded:    st.TreePopoverOpen,
					ShrinkZero:  true,
					Handle:      &st.TreeAnchorHandle,
					OnClick: func() {
						a.togglePreviewFileTree(tab, st)
					},
				})
			}
			ui.Spacer(c)
		})

		if st.Mode != state.PreviewImage && st.SizeBytes > 0 {
			ui.Text(c, kit.FormatByteSize(st.SizeBytes)).FontSize(11).TextColor(p.InkFaint).FontFeatures("tnum").Shrink(0)
		}

		if st.Mode == state.PreviewMarkdown || (st.Mode != state.PreviewLoading && st.Mode != state.PreviewError && a.hasPluginDocumentViewer(st)) {
			toggleLabel, toggleIcon := m.PreviewMarkdownSource(), icons.Code
			if st.ShowSource {
				toggleLabel, toggleIcon = m.PreviewMarkdownRendered(), icons.Eye
			}
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("prev-md-mode-%d", tab.Id),
				Icon:       toggleIcon,
				Label:      m.PreviewMarkdownToggleLabel(toggleLabel),
				Tooltip:    m.PreviewMarkdownToggleTooltip(toggleLabel),
				Size:       20,
				IconSize:   12,
				Radius:     p.RSM,
				Active:     st.ShowSource,
				ShrinkZero: true,
				OnClick: func() {
					st.ShowSource = !st.ShowSource
					if st.ShowSource {
						a.cleanupPluginDocumentViewer(tab, st)
					}
					a.host.SyncCurrentSessionPanelPersistence()
				},
			})
		}

		if st.Mode == state.PreviewCode || (st.Mode == state.PreviewMarkdown && st.ShowSource) {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("prev-wrap-%d", tab.Id),
				Icon:       icons.WrapText,
				Label:      m.PreviewWrapLabel(),
				Tooltip:    m.PreviewWrapTooltip(),
				Size:       20,
				IconSize:   12,
				Radius:     p.RSM,
				Active:     st.Wrap,
				ShrinkZero: true,
				OnClick: func() {
					st.Wrap = !st.Wrap
					if st.Ed != nil {
						st.Ed.SoftWrap = st.Wrap
					}
					a.host.SyncCurrentSessionPanelPersistence()
				},
			})
		}

		if st.Path != "" {
			openTip := a.previewExternalOpenTooltip(m, st.Mode)
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key: fmt.Sprintf("prev-open-%d", tab.Id), Icon: icons.ExternalLink, Label: openTip, Tooltip: openTip,
				Size: 20, IconSize: 12, Radius: p.RSM, ShrinkZero: true,
				OnClick: func() { a.openPreviewExternally(st) },
			})
			revealLabel := kit.PreferredEditorRevealLabel(m)
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key: fmt.Sprintf("prev-reveal-%d", tab.Id), Icon: icons.FolderOpen, Label: revealLabel, Tooltip: revealLabel,
				Size: 20, IconSize: 12, Radius: p.RSM, ShrinkZero: true,
				OnClick: func() { mygo.Shell.ShowItemInFolder(st.Path) },
			})
		}

		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        fmt.Sprintf("prev-reload-%d", tab.Id),
			Icon:       icons.RefreshCw,
			Label:      m.PreviewReloadLabel(),
			Tooltip:    m.PreviewReloadTooltip(),
			Size:       20,
			IconSize:   12,
			Radius:     p.RSM,
			ShrinkZero: true,
			OnClick: func() {
				keep := st.Mode != state.PreviewLoading && st.Mode != state.PreviewError
				if keep {
					capturePreviewScroll(st)
				}
				a.loadFilePreviewWithOptions(st, previewLoadOpts{keepTextSlice: true, keepContent: keep})
			},
		})
	})

	if st.TreePopoverOpen && canPickTree && st.TreeState != nil {
		a.buildPreviewFileTreePopover(c, tab, st, p)
	}
}

func (a *view) previewExternalOpenTooltip(m locales.Messages, mode state.PreviewMode) string {
	if previewShouldUseCodeEditor(mode) {
		pref := strings.TrimSpace(a.Prefs.PreferredEditor)
		if pref != kit.PreferredEditorReveal {
			if ed, ok := kit.PreferredEditorCachedFor(pref); ok {
				return m.MdContextOpenInEditor(ed.Name)
			}
		}
	}
	return m.PreviewOpenDefault()
}

func (a *view) openPreviewExternally(st *state.PreviewPanelState) {
	if st == nil || st.Path == "" {
		return
	}
	if previewShouldUseCodeEditor(st.Mode) {
		pref := strings.TrimSpace(a.Prefs.PreferredEditor)
		if pref != kit.PreferredEditorReveal {
			if ed, ok := kit.PreferredEditorFor(pref); ok {
				if err := kit.OpenPathInEditor(ed, st.Path, 0); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				}
				return
			}
		}
	}
	var err error
	if a.Host.OpenPathFn != nil {
		err = a.Host.OpenPathFn(st.Path)
	} else {
		err = mygo.Shell.OpenPath(st.Path)
	}
	if err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) togglePreviewFileTree(tab *state.PanelTab, st *state.PreviewPanelState) {
	if st == nil {
		return
	}
	if st.TreePopoverOpen {
		st.TreePopoverOpen = false
		if st.TreeState != nil {
			st.TreeState.TreeGen++
			st.TreeState.StopSearch()
		}
		return
	}
	a.CloseTransientPopovers()
	cwd, extra, roots := a.workspaceForTab(tab)
	if len(roots) == 0 {
		return
	}
	if st.TreeState == nil {
		st.TreeState = &state.FilesPanelState{}
	}
	if a.host.PreparePreviewFileTree != nil {
		a.host.PreparePreviewFileTree(st.TreeState, cwd, extra, st.Path)
	}
	st.TreePopoverOpen = true
}

func (a *view) buildPreviewFileTreePopover(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	m := locales.In(c.Locale())
	treeSt := st.TreeState
	closeTree := func() {
		st.TreePopoverOpen = false
		if treeSt != nil {
			treeSt.TreeGen++
			treeSt.StopSearch()
		}
	}
	kit.Popover(c, p, kit.PopoverSpec{
		Key:          fmt.Sprintf("prev-tree-pop-%d", tab.Id),
		AnchorHandle: st.TreeAnchorHandle,
		Placement:    kit.PopoverBottom,
		Align:        kit.PopoverAlignStart,
		Width:        320,
		Height:       340,
		Surface:      kit.PopoverSurfacePanel,
		NoScroll:     true,
		Role:         ui.RoleGroup,
		Label:        m.MenuProjectFiles(),
		HandleEscape: true,
		OnClose:      closeTree,
		OnCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if treeSt.Query != "" {
					treeSt.Query = ""
					treeSt.SearchScroll.Y = 0
				} else {
					closeTree()
				}
			}
		},
		Header: func() {
			kit.BuildPopoverSearchBarEx(c, p, kit.PopoverSearchBarSpec{
				BarKey:      fmt.Sprintf("prev-tree-sbar-%d", tab.Id),
				InputKey:    fmt.Sprintf("prev-tree-sin-%d", tab.Id),
				ClearKey:    fmt.Sprintf("prev-tree-sclr-%d", tab.Id),
				Query:       &treeSt.Query,
				Handle:      &treeSt.SearchInputHandle,
				Placeholder: m.FilesFilterPlaceholder(),
				ClearLabel:  m.FilesFilterClear(),
				FontSize:    12.5,
				AutoFocus:   true,
				OnEscape:    closeTree,
				OnClear: func() {
					treeSt.SearchScroll.Y = 0
				},
			})
		},
		Body: func(_ ui.Element) {
			a.host.BuildPreviewFileTree(c, fmt.Sprintf("prev-tree-%d", tab.Id), treeSt, st.Path, func(picked string) {
				closeTree()
				a.pickPreviewFileFromTree(c, tab, st, picked)
			}, p)
		},
	})
}

func (a *view) pickPreviewFileFromTree(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, filePath string) {
	clean := filepath.Clean(strings.TrimSpace(filePath))
	if clean == "" || clean == "." {
		return
	}
	// 独立弹出窗口内点击下拉树文件时原地切换当前窗口预览，避免把文件切去主窗口。
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && pw.Tab == tab {
			if filepath.Clean(st.Path) == clean && st.Mode != state.PreviewError {
				if st.Mode == state.PreviewLoading && !st.Loading {
					a.loadFilePreview(st)
				} else if st.Mode != state.PreviewLoading {
					a.refreshPreviewIfChanged(st)
				}
				if c != nil {
					c.Invalidate()
				}
				return
			}
			_, _, roots := a.workspaceForTab(tab)
			st.Path = clean
			st.RelPath = previewRelPathInRoots(clean, roots)
			st.TargetLine = 0
			st.RevealLine = 0
			st.RevealAt = time.Time{}
			st.ModTime = time.Time{}
			st.PendingScrollY = 0
			st.ScrollState = ui.ScrollState{}
			st.ShowSource = false
			a.loadFilePreview(st)
			if setter, ok := pw.Win.(interface{ SetTitle(string) }); ok {
				setter.SetTitle(filepath.Base(clean) + " — Plume")
			}
			if a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.openFilePreview(c, clean)
}
