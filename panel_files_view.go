// panel_files_view.go 渲染虚拟化文件搜索结果列表、多源分组折叠头、范围筛选与扁平化文件树面板视图。
package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
)

// buildFilesPane 渲染右侧「项目文件」树面板。
func (a *app) buildFilesPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	st := tab.files
	if st == nil {
		return
	}
	if len(st.roots) == 0 {
		if st.dragActivePath != "" {
			resetFilesDragState(st)
		}
		panelPlaceholder(c, p, placeholderSpec{
			key:       fmt.Sprintf("files-empty-%d", tab.id),
			icon:      iconFolderOpen,
			title:     m.FilesEmptyTitle(),
			subtitle:  m.FilesEmptySubtitle(),
			padBottom: 20,
			actions: func() {
				a.panelActionButton(c, "files-add-project", m.CmdKAddProject(), p, a.addProjectFromDialog)
			},
		})
		return
	}

	if st.query != st.prevQuery {
		st.prevQuery = st.query
		a.runFilesSearch(st)
	}

	ui.Column(c.Key(fmt.Sprintf("files-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 顶部搜索与操作条
		ui.Row(c.Key(fmt.Sprintf("files-toolbar-%d", tab.id))).Shrink(0).FillWidth().Padding(8, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			searchInputBox(c, p, searchInputSpec{
				boxKey:      fmt.Sprintf("files-search-box-%d", tab.id),
				inputKey:    fmt.Sprintf("files-search-in-%d", tab.id),
				clearKey:    fmt.Sprintf("files-search-clr-%d", tab.id),
				query:       &st.query,
				label:       m.FilesFilterLabel(),
				placeholder: m.FilesFilterPlaceholder(),
				clearLabel:  m.FilesFilterClear(),
			})

			a.panelHeaderIconButton(c, fmt.Sprintf("files-new-%d", tab.id), m.FilesNewFileLabel(), m.FilesNewFileTooltip(), iconFilePlus, p, func() {
				if st.creatingFile && !st.creatingDir {
					st.creatingFile = false
					return
				}
				a.startFilesCreate(c, st, a.selectedFilesBaseDir(st), false)
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("files-newdir-%d", tab.id), m.FilesNewFolderLabel(), m.FilesNewFolderLabel(), iconFolderPlus, p, func() {
				if st.creatingFile && st.creatingDir {
					st.creatingFile = false
					st.creatingDir = false
					return
				}
				a.startFilesCreate(c, st, a.selectedFilesBaseDir(st), true)
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("files-refresh-%d", tab.id), m.FilesRefreshLabel(), m.SettingsStorageRefresh(), iconRefreshCw, p, func() {
				a.refreshFilesPanel(st)
			})
		})

		// 范围搜索胶囊（选定了「在此文件夹中搜索」时显示，可一键清除恢复全工作区搜索）
		if st.searchScope != "" {
			ui.Row(c.Key(fmt.Sprintf("files-scope-bar-%d", tab.id))).Shrink(0).FillWidth().Padding(4, 10).Gap(6).
				AlignItems(ui.Center).Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
				ui.Icon(c, iconFolderOpen).Size(12, 12).TextColor(p.inkFaint).Shrink(0)
				ui.Text(c, m.FilesSearchScopePrefix(filepath.Base(st.searchScope))).FontSize(11.5).
					TextColor(p.inkMuted).Tooltip(st.searchScope).SingleLine().Grow(1).MinWidth(0)
				a.miniActionButton(c, fmt.Sprintf("files-scope-clr-%d", tab.id), iconClose, m.FilesFilterClear(), p, func() {
					st.searchScope = ""
					if st.query != "" {
						a.runFilesSearch(st)
					}
				})
			})
		}

		// 内联新建文件/文件夹输入条
		if st.creatingFile {
			label, placeholder := m.FilesNewPathLabel(), m.FilesNewPathPlaceholder()
			if st.creatingDir {
				label, placeholder = m.FilesNewFolderLabel(), m.FilesNewFolderPlaceholder()
			}
			ui.Row(c.Key(fmt.Sprintf("files-create-bar-%d", tab.id))).Shrink(0).FillWidth().Padding(6, 10).Gap(6).
				AlignItems(ui.Center).Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
				box, _ := form.TextField(c, p.core, form.TextFieldSpec{
					InputKey:    fmt.Sprintf("files-create-in-%d", tab.id),
					Value:       &st.newFileDraft,
					Handle:      &st.newFileInput,
					Label:       label,
					Placeholder: placeholder,
					Height:      26,
					FontSize:    12.5,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							a.createNewFileInFilesPanel(c, st)
							return true
						}
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							st.creatingFile = false
							st.creatingDir = false
							return true
						}
						return false
					},
				})
				box.Grow(1).MinWidth(0)
				a.panelActionButton(c, fmt.Sprintf("files-create-ok-%d", tab.id), m.CommonCreate(), p, func() {
					a.createNewFileInFilesPanel(c, st)
				})
			})
		}

		// 搜索模式或虚拟化文件树视图
		if strings.TrimSpace(st.query) != "" {
			if st.dragActivePath != "" {
				resetFilesDragState(st)
			}
			a.buildFilesSearchResults(c, tab, st, p)
			return
		}

		multiRoot := len(st.roots) > 1
		var rows []flatFileRow
		var collect func(n *fileTreeNode, depth int, isRoot bool)
		collect = func(n *fileTreeNode, depth int, isRoot bool) {
			rows = append(rows, flatFileRow{
				key:    "node:" + n.path,
				kind:   flatFileNode,
				depth:  depth,
				isRoot: isRoot,
				node:   n,
			})
			if !n.isDir || !n.open {
				return
			}
			if !n.loaded && !n.loading {
				a.loadFileTreeDir(st, n, nil)
			}
			if n.loading && len(n.children) == 0 {
				rows = append(rows, flatFileRow{
					key:   "load:" + n.path,
					kind:  flatFileLoading,
					depth: depth,
					text:  m.CommonLoading(),
				})
				return
			}
			if n.loadErr != "" {
				rows = append(rows, flatFileRow{
					key:   "err:" + n.path,
					kind:  flatFileErr,
					depth: depth,
					text:  n.loadErr,
				})
				return
			}
			for _, child := range n.children {
				collect(child, depth+1, false)
			}
		}
		for _, root := range st.roots {
			collect(root, 0, true)
		}

		var frameRects map[string]ui.Rect
		if st.dragActivePath != "" || len(st.dragSourcePaths) > 0 {
			frameRects = make(map[string]ui.Rect, min(len(rows), 64))
		}
		var dragSample fileTreeDragSample
		reduced := a.reduceMotion(c)
		st.treeListState.Key = func(i int) any {
			if i >= 0 && i < len(rows) {
				return rows[i].key
			}
			return i
		}
		ui.List(c.Key(fmt.Sprintf("files-tree-list-%d", tab.id)), &st.treeListState, len(rows), func(i int) {
			r := rows[i]
			switch r.kind {
			case flatFileLoading:
				ui.Text(c, r.text).FontSize(11.5).TextColor(p.inkFaint).
					Padding(2, 8, 2, 26+14*float32(r.depth))
				return
			case flatFileErr:
				ui.Text(c, r.text).FontSize(11.5).TextColor(p.danger).
					Padding(2, 8, 2, 26+14*float32(r.depth))
				return
			}

			n := r.node
			if st.renamingPath == n.path {
				a.buildFileTreeInlineRenameRow(c, st, r, p)
				return
			}
			a.buildFileTreeNodeRow(c, st, rows, i, r, multiRoot, reduced, frameRects, &dragSample, p)
		}).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Gap(1).
			TrackScroll(&st.treeScroll).Role(ui.RoleTree)
		a.finalizeFileTreeDrag(c, st, rows, frameRects, dragSample)
	})
}

func (a *app) buildFileTreeInlineRenameRow(c *ui.Context, st *filesPanelState, r flatFileRow, p palette) {
	if st.renameFocusPending {
		st.renameFocusPending = false
		st.renameInput.Focus(c)
	}
	ui.Row(c.Key("ftree-rename-"+r.node.path)).FillWidth().Height(28).
		Padding(0, 6, 0, 8+14*float32(r.depth)).AlignItems(ui.Center).Children(func() {
		box, _ := form.TextField(c, p.core, form.TextFieldSpec{
			InputKey: "ftree-rename-in",
			Value:    &st.renameDraft,
			Handle:   &st.renameInput,
			Label:    locales.In(c.Locale()).FilesRenameLabel(),
			Height:   24,
			FontSize: 12.5,
			OnTextKey: func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEnter {
					a.commitFilesRename(c, st)
					return true
				}
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					st.renamingPath = ""
					st.renameDraft = ""
					return true
				}
				return false
			},
		})
		box.Grow(1).MinWidth(0)
	})
}

func (a *app) buildFileTreeNodeRow(c *ui.Context, st *filesPanelState, rows []flatFileRow, idx int, r flatFileRow, multiRoot, reduced bool, frameRects map[string]ui.Rect, dragSample *fileTreeDragSample, p palette) {
	m := locales.In(c.Locale())
	n := r.node
	h := float32(26)
	if multiRoot && r.isRoot {
		h = 28
	}
	row := ui.ButtonBase(c.Key("ftree-"+n.path)).FillWidth().Height(h).
		Padding(0, 6, 0, 8+14*float32(r.depth)).Radius(p.rSM).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Role(ui.RoleTreeItem).Label(n.name)
	if st.pendingFocusPath == n.path {
		st.pendingFocusPath = ""
		row.Bind(&st.focusHandle)
		st.focusHandle.Focus(c)
	}
	if n.isDir {
		row.Expanded(n.open)
	}
	selected := st.selectedPath == n.path || (st.selectedPaths != nil && st.selectedPaths[n.path])
	dropTarget := len(st.dragSourcePaths) > 0 && st.dragHoverDir == n.path
	hovered := row.Hovered()
	bg := ui.Transparent
	if dropTarget {
		bg = p.accent.Alpha(0.14)
	} else if selected {
		bg = p.cardHover
	} else if multiRoot && r.isRoot {
		bg = p.card.Alpha(0.75)
	} else if hovered || row.FocusVisible() {
		bg = p.cardHover.Alpha(0.65)
	}
	p.hover(row.Background(bg))

	if frameRects != nil {
		if b := row.Bounds(); b.H > 0 {
			frameRects[n.path] = b
		}
	}
	a.handleFileTreeShortcuts(c, st, rows, idx, n, row)
	a.attachFileTreeContextMenu(c, st, n, r.isRoot, row)
	dragSuppressed := a.captureFileTreeRowDrag(c, st, n, r.isRoot, row, dragSample)

	row.Children(func() {
		ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
			if n.isDir {
				rotatingChevron(c, n.open, 11, p.inkFaint, 0, reduced)
				folderIc := iconFolder
				if n.open {
					folderIc = iconFolderOpen
				}
				ui.Icon(c, folderIc).Size(13.5, 13.5).TextColor(p.inkMuted).Shrink(0)
			} else {
				ui.Box(c).Width(11).Shrink(0)
				ui.Icon(c, fileIconForName(n.name)).Size(13.5, 13.5).TextColor(p.inkMuted).Shrink(0)
			}
			nameCol := p.ink
			if strings.HasPrefix(n.name, ".") {
				nameCol = p.inkMuted
			}
			nameEl := ui.Text(c, n.name).FontSize(12.5).TextColor(nameCol).SingleLine().Grow(1).MinWidth(0)
			if multiRoot && r.isRoot {
				nameEl.FontWeight(600)
			}
			if multiRoot && r.isRoot && !hovered {
				ui.Text(c, shortenHomePath(n.path)).FontSize(10.5).TextColor(p.inkFaint).SingleLine().Shrink(1)
			}
			if hovered {
				nodePath := n.path
				a.miniActionButton(c, "ft-cp-"+nodePath, iconCopy, m.SettingsModelsCopyPath(), p, func() {
					c.WriteClipboard(nodePath)
					a.pushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
				})
				a.miniActionButton(c, "ft-rev-"+nodePath, iconExternalLink, m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(nodePath)
				})
			}
		})
	})

	if !dragSuppressed && row.Clicked() {
		mods := row.ClickModifiers()
		a.selectFileTreeNode(st, rows, idx, mods)
		if mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
			if n.isDir {
				n.open = !n.open
				if n.open && !n.loaded && !n.loading {
					a.loadFileTreeDir(st, n, nil)
				}
			} else {
				a.openFilePreview(c, n.path)
			}
		}
	}
}
