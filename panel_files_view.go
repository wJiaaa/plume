// panel_files_view.go 渲染虚拟化文件搜索结果列表与扁平化文件树面板视图。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildFilesPane 渲染右侧「项目文件」树面板。
func (a *app) buildFilesPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	st := tab.files
	if st == nil {
		return
	}
	if len(st.roots) == 0 {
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

			a.panelHeaderIconButton(c, fmt.Sprintf("files-new-%d", tab.id), m.FilesNewFileLabel(), m.FilesNewFileTooltip(), iconPlus, p, func() {
				st.creatingFile = !st.creatingFile
				st.newFileDraft = ""
				if st.creatingFile {
					st.newFileInput.Focus(c)
				}
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("files-refresh-%d", tab.id), m.FilesRefreshLabel(), m.SettingsStorageRefresh(), iconRefreshCw, p, func() {
				a.refreshFilesPanel(st)
			})
		})

		// 内联新建文件输入条
		if st.creatingFile {
			ui.Row(c.Key(fmt.Sprintf("files-create-bar-%d", tab.id))).Shrink(0).FillWidth().Padding(6, 10).Gap(6).
				AlignItems(ui.Center).Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
				in := ui.TextInputBase(c.Key(fmt.Sprintf("files-create-in-%d", tab.id)), &st.newFileDraft).
					Label(m.FilesNewPathLabel()).Placeholder(m.FilesNewPathPlaceholder()).PlaceholderColor(p.inkFaint).
					FontSize(12.5).TextColor(p.ink).Grow(1).MinWidth(0).Bind(&st.newFileInput)
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						a.createNewFileInFilesPanel(c, st)
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.creatingFile = false
						return true
					}
					return false
				})
				a.panelActionButton(c, fmt.Sprintf("files-create-ok-%d", tab.id), m.CommonCreate(), p, func() {
					a.createNewFileInFilesPanel(c, st)
				})
			})
		}

		// 搜索模式或虚拟化文件树视图
		if strings.TrimSpace(st.query) != "" {
			if st.searching {
				ui.Box(c.Key(fmt.Sprintf("files-searching-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Children(func() {
					ui.Text(c, m.FilesSearching()).FontSize(12.5).TextColor(p.inkFaint).Padding(12, 8)
				})
				return
			}
			if len(st.searchHits) == 0 {
				ui.Box(c.Key(fmt.Sprintf("files-nomatch-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Children(func() {
					ui.Text(c, m.FilesNoMatch()).FontSize(12.5).TextColor(p.inkFaint).Padding(12, 8)
				})
				return
			}
			hits := st.searchHits
			st.searchListState.Key = func(i int) any {
				if i >= 0 && i < len(hits) {
					return hits[i].path
				}
				return i
			}
			ui.List(c.Key(fmt.Sprintf("files-search-list-%d", tab.id)), &st.searchListState, len(hits), func(i int) {
				hit := hits[i]
				row := ui.ButtonBase(c.Key(fmt.Sprintf("fhit-%d-%d", tab.id, i))).FillWidth().Height(28).
					Padding(0, 8).Radius(p.rSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(hit.rel)
				bg := ui.Transparent
				if st.selectedPath == hit.path {
					bg = p.cardHover
				} else if row.Hovered() {
					bg = p.cardHover.Alpha(0.7)
				}
				p.hover(row.Background(bg)).Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, fileIconForName(hit.rel)).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
						ui.Text(c, hit.rel).FontSize(12.5).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
					})
				})
				row.OnClick(func() {
					st.selectedPath = hit.path
					a.openFilePreview(c, hit.path)
				})
			}).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Gap(2).TrackScroll(&st.treeScroll)
			return
		}

		type flatFileRowKind uint8
		const (
			flatFileNode flatFileRowKind = iota
			flatFileLoading
			flatFileErr
		)
		type flatFileRow struct {
			key   string
			kind  flatFileRowKind
			depth int
			node  *fileTreeNode
			text  string
		}
		var rows []flatFileRow
		var collect func(n *fileTreeNode, depth int)
		collect = func(n *fileTreeNode, depth int) {
			rows = append(rows, flatFileRow{
				key:   "node:" + n.path,
				kind:  flatFileNode,
				depth: depth,
				node:  n,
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
				collect(child, depth+1)
			}
		}
		for _, root := range st.roots {
			collect(root, 0)
		}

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
			depth := r.depth
			row := ui.ButtonBase(c.Key("ftree-"+n.path)).FillWidth().Height(26).
				Padding(0, 6, 0, 8+14*float32(depth)).Radius(p.rSM).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).
				Role(ui.RoleTreeItem).Label(n.name)
			if n.isDir {
				row.Expanded(n.open)
			}
			selected := st.selectedPath == n.path
			hovered := row.Hovered()
			bg := ui.Transparent
			if selected {
				bg = p.cardHover
			} else if hovered || row.FocusVisible() {
				bg = p.cardHover.Alpha(0.65)
			}
			p.hover(row.Background(bg))

			if n.isDir && row.Focused() {
				if !n.open && row.Shortcut(0, ui.KeyRight) {
					n.open = true
					if !n.loaded && !n.loading {
						a.loadFileTreeDir(st, n, nil)
					}
				} else if n.open && row.Shortcut(0, ui.KeyLeft) {
					n.open = false
				}
			}

			row.OnClick(func() {
				st.selectedPath = n.path
				if n.isDir {
					n.open = !n.open
					if n.open && !n.loaded && !n.loading {
						a.loadFileTreeDir(st, n, nil)
					}
				} else {
					a.openFilePreview(c, n.path)
				}
			})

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
					ui.Text(c, n.name).FontSize(12.5).TextColor(nameCol).SingleLine().Grow(1).MinWidth(0)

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
		}).Grow(1).MinHeight(0).FillWidth().Padding(6, 6, 12, 6).Gap(1).
			TrackScroll(&st.treeScroll).Role(ui.RoleTree)
	})
}
