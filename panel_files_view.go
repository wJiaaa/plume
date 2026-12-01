// 右侧「项目文件」面板原生树视图渲染与新建文件交互。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *app) createNewFileInFilesPanel(c *ui.Context, st *filesPanelState) {
	if st == nil || st.rootPath == "" {
		return
	}
	rel := strings.TrimSpace(st.newFileDraft)
	if rel == "" {
		st.creatingFile = false
		return
	}
	target := rel
	if !filepath.IsAbs(target) {
		target = filepath.Join(st.rootPath, filepath.FromSlash(rel))
	}
	cleanTarget := filepath.Clean(target)
	if !strings.HasPrefix(cleanTarget, filepath.Clean(st.rootPath)+string(filepath.Separator)) && cleanTarget != filepath.Clean(st.rootPath) {
		a.pushToast(ui.Toast{Title: "只能把新文件建在项目目录内", Type: "error"})
		return
	}
	if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
		a.pushToast(ui.Toast{Title: "创建目录失败：" + err.Error(), Type: "error"})
		return
	}
	if _, err := os.Stat(cleanTarget); err == nil {
		a.pushToast(ui.Toast{Title: "文件已存在，直接打开预览"})
		st.creatingFile = false
		st.newFileDraft = ""
		a.openFilePreview(c, cleanTarget)
		return
	}
	if err := os.WriteFile(cleanTarget, nil, 0o644); err != nil {
		a.pushToast(ui.Toast{Title: "创建文件失败：" + err.Error(), Type: "error"})
		return
	}
	st.creatingFile = false
	st.newFileDraft = ""
	a.refreshFilesPanel(st)
	a.openFilePreview(c, cleanTarget)
}

// buildFilesPane 渲染右侧「项目文件」树面板。
func (a *app) buildFilesPane(c *ui.Context, tab *panelTab, p palette) {
	st := tab.files
	if st == nil {
		return
	}
	if len(st.roots) == 0 {
		panelPlaceholder(c, p, placeholderSpec{
			key:       fmt.Sprintf("files-empty-%d", tab.id),
			icon:      iconFolderOpen,
			title:     "先选择一个项目目录",
			subtitle:  "添加项目后可在这里浏览代码树、实时监听文件变动并预览文件。",
			padBottom: 20,
			actions: func() {
				a.panelActionButton(c, "files-add-project", "添加项目…", p, a.addProjectFromDialog)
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
				label:       "筛选项目文件",
				placeholder: "筛选文件名或路径…",
				clearLabel:  "清空筛选",
			})

			a.panelHeaderIconButton(c, fmt.Sprintf("files-new-%d", tab.id), "新建文件", "在项目根目录新建文件", iconPlus, p, func() {
				st.creatingFile = !st.creatingFile
				st.newFileDraft = ""
				if st.creatingFile {
					st.newFileInput.Focus(c)
				}
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("files-refresh-%d", tab.id), "刷新文件树", "刷新", iconRefreshCw, p, func() {
				a.refreshFilesPanel(st)
			})
		})

		// 内联新建文件输入条
		if st.creatingFile {
			ui.Row(c.Key(fmt.Sprintf("files-create-bar-%d", tab.id))).Shrink(0).FillWidth().Padding(6, 10).Gap(6).
				AlignItems(ui.Center).Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
				in := ui.TextInputBase(c.Key(fmt.Sprintf("files-create-in-%d", tab.id)), &st.newFileDraft).
					Label("新文件路径").Placeholder("例如 src/utils.go").PlaceholderColor(p.inkFaint).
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
				a.panelActionButton(c, fmt.Sprintf("files-create-ok-%d", tab.id), "创建", p, func() {
					a.createNewFileInFilesPanel(c, st)
				})
			})
		}

		// 搜索模式或完整树视图
		ui.Scroll(c.Key(fmt.Sprintf("files-scroll-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().TrackScroll(&st.treeScroll).Children(func() {
			ui.Column(c).FillWidth().Padding(6, 6, 12, 6).Children(func() {
				if strings.TrimSpace(st.query) != "" {
					if st.searching {
						ui.Text(c, "正在搜索…").FontSize(12.5).TextColor(p.inkFaint).Padding(12, 8)
						return
					}
					if len(st.searchHits) == 0 {
						ui.Text(c, "没有匹配的文件。").FontSize(12.5).TextColor(p.inkFaint).Padding(12, 8)
						return
					}
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for i, item := range st.searchHits {
							hit := item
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
						}
					})
					return
				}

				tree := ui.TreeBase(c.Key(fmt.Sprintf("files-tree-%d", tab.id)))
				tree.Root.FillWidth().Gap(1).Children(func() {
					var renderNode func(n *fileTreeNode)
					renderNode = func(n *fileTreeNode) {
						c.Key("ftree-" + n.path)
						var openPtr *bool
						if n.isDir {
							openPtr = &n.open
						}
						item := tree.Item(openPtr)
						depth := item.Depth()
						row := item.Row
						selected := st.selectedPath == n.path
						hovered := row.Hovered()
						bg := ui.Transparent
						if selected {
							bg = p.cardHover
						} else if hovered || row.FocusVisible() {
							bg = p.cardHover.Alpha(0.65)
						}
						row.FillWidth().Height(26).Padding(0, 6, 0, 8+14*float32(depth)).Radius(p.rSM).
							Gap(5).AlignItems(ui.Center).Cursor(ui.CursorPointer).Background(bg).
							Label(n.name)
						p.hover(row)

						if row.Clicked() {
							st.selectedPath = n.path
							if n.isDir {
								n.open = !n.open
								if n.open && !n.loaded && !n.loading {
									a.loadFileTreeDir(st, n, nil)
								}
							} else {
								a.openFilePreview(c, n.path)
							}
						}
						// 键盘右箭头展开未加载目录时同步触发加载。
						if n.isDir && n.open && !n.loaded && !n.loading {
							a.loadFileTreeDir(st, n, nil)
						}

						row.Children(func() {
							if n.isDir {
								rotatingChevron(c, n.open, 11, p.inkFaint, 0, a.reduceMotion(c))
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
								a.miniActionButton(c, "ft-cp-"+nodePath, iconCopy, "复制路径", p, func() {
									c.WriteClipboard(nodePath)
									a.pushToast(ui.Toast{Title: "已复制路径", Type: "success"})
								})
								a.miniActionButton(c, "ft-rev-"+nodePath, iconExternalLink, "在访达中显示", p, func() {
									mygo.Shell.ShowItemInFolder(nodePath)
								})
							}
						})

						if n.isDir {
							item.Group(func() {
								if n.loading && len(n.children) == 0 {
									ui.Text(c, "加载中…").FontSize(11.5).TextColor(p.inkFaint).
										Padding(2, 8, 2, 26+14*float32(depth))
									return
								}
								if n.loadErr != "" {
									ui.Text(c, n.loadErr).FontSize(11.5).TextColor(p.danger).
										Padding(2, 8, 2, 26+14*float32(depth))
									return
								}
								for _, child := range n.children {
									renderNode(child)
								}
							})
						}
					}
					for _, root := range st.roots {
						renderNode(root)
					}
				})
			})
		})
	})
}
