// panel_files_view.go 渲染虚拟化文件搜索结果列表、多源分组折叠头、范围筛选与扁平化文件树面板视图。
package files

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildFilesPane 渲染右侧「项目文件」树面板。
func (a *view) buildFilesPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	m := locales.In(c.Locale())
	st := tab.Files
	if st == nil {
		return
	}
	if len(st.Roots) == 0 {
		if st.DragActivePath != "" {
			ResetFilesDragState(st)
		}
		return
	}

	if st.Query != st.PrevQuery {
		st.PrevQuery = st.Query
		a.runFilesSearch(st)
	}

	ui.Column(c.Key(fmt.Sprintf("files-pane-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 顶部搜索与操作条
		ui.Row(c.Key(fmt.Sprintf("files-toolbar-%d", tab.Id))).Shrink(0).FillWidth().Padding(8, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
			kit.SearchInputBox(c, p, kit.SearchInputSpec{
				BoxKey:      fmt.Sprintf("files-search-box-%d", tab.Id),
				InputKey:    fmt.Sprintf("files-search-in-%d", tab.Id),
				ClearKey:    fmt.Sprintf("files-search-clr-%d", tab.Id),
				Query:       &st.Query,
				Label:       m.FilesFilterLabel(),
				Placeholder: m.FilesFilterPlaceholder(),
				ClearLabel:  m.FilesFilterClear(),
			})

			kit.PanelHeaderIconButton(c, fmt.Sprintf("files-new-%d", tab.Id), m.FilesNewFileLabel(), m.FilesNewFileTooltip(), icons.FilePlus, p, func() {
				if st.CreatingFile && !st.CreatingDir {
					st.CreatingFile = false
					return
				}
				a.startFilesCreate(c, st, a.selectedFilesBaseDir(st), false)
			})
			kit.PanelHeaderIconButton(c, fmt.Sprintf("files-newdir-%d", tab.Id), m.FilesNewFolderLabel(), m.FilesNewFolderLabel(), icons.FolderPlus, p, func() {
				if st.CreatingFile && st.CreatingDir {
					st.CreatingFile = false
					st.CreatingDir = false
					return
				}
				a.startFilesCreate(c, st, a.selectedFilesBaseDir(st), true)
			})
			kit.PanelHeaderIconButton(c, fmt.Sprintf("files-refresh-%d", tab.Id), m.FilesRefreshLabel(), m.SettingsStorageRefresh(), icons.RefreshCw, p, func() {
				a.refreshFilesPanel(st)
			})
		})

		// 无项目散聊的临时工作区操作条：提供访达直达与一键转为正式项目入口。
		if a.CurrentProject() == nil && a.IsChatWorkspacePath(st.RootPath) {
			rootDir := st.RootPath
			sid := a.CurrentID
			ui.Row(c.Key(fmt.Sprintf("files-chat-ws-bar-%d", tab.Id))).Shrink(0).FillWidth().Padding(6, 10).Gap(6).
				AlignItems(ui.Center).Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Icon(c, icons.FolderOpen).Size(13, 13).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, "临时工作区").FontSize(11.5).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).
					Tooltip(rootDir).SingleLine().Grow(1).MinWidth(0)
				kit.MiniActionButton(c, fmt.Sprintf("files-chat-ws-reveal-%d", tab.Id), icons.ExternalLink, m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(rootDir)
				})
				if a.host.PromoteChatWorkspace != nil && sid != "" {
					kit.PanelActionButton(c, fmt.Sprintf("files-chat-ws-promote-%d", tab.Id), "转为项目", p, func() {
						a.host.PromoteChatWorkspace(sid, rootDir)
					})
				}
			})
		}

		// 范围搜索胶囊（选定了「在此文件夹中搜索」时显示，可一键清除恢复全工作区搜索）
		if st.SearchScope != "" {
			ui.Row(c.Key(fmt.Sprintf("files-scope-bar-%d", tab.Id))).Shrink(0).FillWidth().Padding(4, 10).Gap(6).
				AlignItems(ui.Center).Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Icon(c, icons.FolderOpen).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, m.FilesSearchScopePrefix(filepath.Base(st.SearchScope))).FontSize(11.5).
					TextColor(p.InkMuted).Tooltip(st.SearchScope).SingleLine().Grow(1).MinWidth(0)
				kit.MiniActionButton(c, fmt.Sprintf("files-scope-clr-%d", tab.Id), icons.Close, m.FilesFilterClear(), p, func() {
					st.SearchScope = ""
					if st.Query != "" {
						a.runFilesSearch(st)
					}
				})
			})
		}

		// 内联新建文件/文件夹输入条
		if st.CreatingFile {
			label, placeholder := m.FilesNewPathLabel(), m.FilesNewPathPlaceholder()
			if st.CreatingDir {
				label, placeholder = m.FilesNewFolderLabel(), m.FilesNewFolderPlaceholder()
			}
			ui.Row(c.Key(fmt.Sprintf("files-create-bar-%d", tab.Id))).Shrink(0).FillWidth().Padding(6, 10).Gap(6).
				AlignItems(ui.Center).Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				box, _ := form.TextField(c, p, form.TextFieldSpec{
					InputKey:    fmt.Sprintf("files-create-in-%d", tab.Id),
					Value:       &st.NewFileDraft,
					Handle:      &st.NewFileInput,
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
							st.CreatingFile = false
							st.CreatingDir = false
							return true
						}
						return false
					},
				})
				box.Grow(1).MinWidth(0)
				kit.PanelActionButton(c, fmt.Sprintf("files-create-ok-%d", tab.Id), m.CommonCreate(), p, func() {
					a.createNewFileInFilesPanel(c, st)
				})
			})
		}

		// 搜索模式或虚拟化文件树视图
		if strings.TrimSpace(st.Query) != "" {
			if st.DragActivePath != "" {
				ResetFilesDragState(st)
			}
			a.buildFilesSearchResults(c, tab, st, p)
			return
		}

		multiRoot := len(st.Roots) > 1
		var rows []FlatFileRow
		var collect func(n *state.FileTreeNode, depth int, isRoot bool)
		collect = func(n *state.FileTreeNode, depth int, isRoot bool) {
			rows = append(rows, FlatFileRow{
				Key:    "node:" + n.Path,
				Kind:   FlatFileNode,
				Depth:  depth,
				IsRoot: isRoot,
				Node:   n,
			})
			if !n.IsDir || !n.Open {
				return
			}
			if !n.Loaded && !n.Loading {
				a.loadFileTreeDir(st, n, nil)
			}
			if n.Loading && len(n.Children) == 0 {
				rows = append(rows, FlatFileRow{
					Key:   "load:" + n.Path,
					Kind:  flatFileLoading,
					Depth: depth,
					Text:  m.CommonLoading(),
				})
				return
			}
			if n.LoadErr != "" {
				rows = append(rows, FlatFileRow{
					Key:   "err:" + n.Path,
					Kind:  flatFileErr,
					Depth: depth,
					Text:  n.LoadErr,
				})
				return
			}
			for _, child := range n.Children {
				collect(child, depth+1, false)
			}
		}
		for _, root := range st.Roots {
			collect(root, 0, true)
		}

		var frameRects map[string]ui.Rect
		if st.DragActivePath != "" || len(st.DragSourcePaths) > 0 {
			frameRects = make(map[string]ui.Rect, min(len(rows), 64))
		}
		var dragSample FileTreeDragSample
		reduced := a.ReduceMotion(c)
		st.TreeListState.Key = func(i int) any {
			if i >= 0 && i < len(rows) {
				return rows[i].Key
			}
			return i
		}
		treeWrap := ui.Box(c.Key(fmt.Sprintf("files-tree-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Clip()
		treeWrap.Children(func() {
			listEl := ui.List(c.Key(fmt.Sprintf("files-tree-list-%d", tab.Id)), &st.TreeListState, len(rows), func(i int) {
				r := rows[i]
				switch r.Kind {
				case flatFileLoading:
					ui.Text(c, r.Text).FontSize(11.5).TextColor(p.InkFaint).
						Padding(2, 8, 2, 26+14*float32(r.Depth))
					return
				case flatFileErr:
					ui.Text(c, r.Text).FontSize(11.5).TextColor(p.Danger).
						Padding(2, 8, 2, 26+14*float32(r.Depth))
					return
				}

				n := r.Node
				if st.RenamingPath == n.Path {
					a.buildFileTreeInlineRenameRow(c, st, r, p)
					return
				}
				a.buildFileTreeNodeRow(c, st, rows, i, r, multiRoot, reduced, frameRects, &dragSample, p)
			}).Fill().Padding(6, 6, 12, 6).Gap(1).
				TrackScroll(&st.TreeScroll).Scrollbars(false).Role(ui.RoleTree)
			anim.AttachNativeListPhysics(c, p, fmt.Sprintf("files-tree-list-%d", tab.Id), treeWrap, listEl, &st.TreeScroll, anim.NativeScrollOptions{
				Reduced:     reduced,
				TopInset:    4,
				BottomInset: 4,
			})
		})
		a.finalizeFileTreeDrag(c, st, rows, frameRects, dragSample)
	})
}

func (a *view) buildFileTreeInlineRenameRow(c *ui.Context, st *state.FilesPanelState, r FlatFileRow, p theme.Palette) {
	if st.RenameFocusPending {
		st.RenameFocusPending = false
		st.RenameInput.Focus(c)
	}
	ui.Row(c.Key("ftree-rename-"+r.Node.Path)).FillWidth().Height(28).
		Padding(0, 6, 0, 8+14*float32(r.Depth)).AlignItems(ui.Center).Children(func() {
		box, _ := form.TextField(c, p, form.TextFieldSpec{
			InputKey: "ftree-rename-in",
			Value:    &st.RenameDraft,
			Handle:   &st.RenameInput,
			Label:    locales.In(c.Locale()).FilesRenameLabel(),
			Height:   24,
			FontSize: 12.5,
			OnTextKey: func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEnter {
					a.commitFilesRename(c, st)
					return true
				}
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					st.RenamingPath = ""
					st.RenameDraft = ""
					return true
				}
				return false
			},
		})
		box.Grow(1).MinWidth(0)
	})
}

func (a *view) buildFileTreeNodeRow(c *ui.Context, st *state.FilesPanelState, rows []FlatFileRow, idx int, r FlatFileRow, multiRoot, reduced bool, frameRects map[string]ui.Rect, dragSample *FileTreeDragSample, p theme.Palette) {
	m := locales.In(c.Locale())
	n := r.Node
	h := float32(26)
	if multiRoot && r.IsRoot {
		h = 28
	}
	row := ui.ButtonBase(c.Key("ftree-"+n.Path)).FillWidth().Height(h).
		Padding(0, 6, 0, 8+14*float32(r.Depth)).Radius(p.RSM).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Role(ui.RoleTreeItem).Label(n.Name)
	if st.PendingFocusPath == n.Path {
		st.PendingFocusPath = ""
		row.Bind(&st.FocusHandle)
		st.FocusHandle.Focus(c)
	}
	if n.IsDir {
		row.Expanded(n.Open)
	}
	selected := st.SelectedPath == n.Path || (st.SelectedPaths != nil && st.SelectedPaths[n.Path])
	dropTarget := len(st.DragSourcePaths) > 0 && st.DragHoverDir == n.Path
	hovered := row.Hovered()
	bg := ui.Transparent
	if dropTarget {
		bg = p.Accent.Alpha(0.14)
	} else if selected {
		bg = p.CardHover
	} else if multiRoot && r.IsRoot {
		bg = p.Card.Alpha(0.75)
	} else if hovered || row.FocusVisible() {
		bg = p.CardHover.Alpha(0.65)
	}
	p.Hover(row.Background(bg))

	if frameRects != nil {
		if b := row.Bounds(); b.H > 0 {
			frameRects[n.Path] = b
		}
	}
	a.handleFileTreeShortcuts(c, st, rows, idx, n, row)
	a.attachFileTreeContextMenu(c, st, n, r.IsRoot, row)
	dragSuppressed := a.captureFileTreeRowDrag(c, st, n, r.IsRoot, row, dragSample)

	row.Children(func() {
		ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
			if n.IsDir {
				anim.RotatingChevron(c, n.Open, 11, anim.ChevronHoverColor(p, row, "ftree-chev-col", hovered, p.InkFaint, p.InkMuted), 0, reduced)
				look := icons.FileLookFor(n.Name, true, n.Open)
				ui.Icon(c, look.Icon).Size(13.5, 13.5).TextColor(look.Color(p.DarkMix)).Shrink(0)
			} else {
				ui.Box(c).Width(11).Shrink(0)
				look := icons.FileLookFor(n.Name, false, false)
				ui.Icon(c, look.Icon).Size(13.5, 13.5).TextColor(look.Color(p.DarkMix)).Shrink(0)
			}
			nameCol := p.Ink
			if strings.HasPrefix(n.Name, ".") {
				nameCol = p.InkMuted
			}
			nameEl := ui.Text(c, n.Name).FontSize(12.5).TextColor(nameCol).SingleLine().Grow(1).MinWidth(0)
			if multiRoot && r.IsRoot {
				nameEl.FontWeight(600)
			}
			if multiRoot && r.IsRoot && !hovered {
				ui.Text(c, kit.ShortenHomePath(n.Path)).FontSize(10.5).TextColor(p.InkFaint).SingleLine().Shrink(1)
			}
			if hovered {
				nodePath := n.Path
				kit.MiniActionButton(c, "ft-cp-"+nodePath, icons.Copy, m.SettingsModelsCopyPath(), p, func() {
					c.WriteClipboard(nodePath)
					a.PushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
				})
				kit.MiniActionButton(c, "ft-rev-"+nodePath, icons.ExternalLink, m.SettingsRevealInFinder(), p, func() {
					mygo.Shell.ShowItemInFolder(nodePath)
				})
			}
		})
	})

	if !dragSuppressed && row.Clicked() {
		mods := row.ClickModifiers()
		a.selectFileTreeNode(st, rows, idx, mods)
		if mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
			if n.IsDir {
				n.Open = !n.Open
				if n.Open && !n.Loaded && !n.Loading {
					a.loadFileTreeDir(st, n, nil)
				}
			} else {
				a.host.OpenFilePreview(c, n.Path)
			}
		}
	}
}
