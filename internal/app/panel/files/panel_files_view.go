// panel_files_view.go 渲染文件树面板顶部工具栏（含双模式搜索与键盘导航）、临时工作区条、监听降级提示条、范围筛选条、新建输入条及树/搜索模式切换。
package files

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func collectFlatTreeRows(st *TabState, m locales.Messages, flattenSingleRoot bool) (rows []FlatFileRow, needLoad []*FileTreeNode) {
	if st == nil {
		return nil, nil
	}
	multiRoot := len(st.Roots) > 1
	var collect func(n *FileTreeNode, depth int, isRoot bool)
	collect = func(n *FileTreeNode, depth int, isRoot bool) {
		rows = append(rows, FlatFileRow{
			Key:    "node:" + n.Path,
			Kind:   FlatFileNode,
			Depth:  depth,
			IsRoot: isRoot,
			Node:   n,
		})
		if !n.IsDir || !st.isDirExpanded(n.Path) {
			return
		}
		if !n.Loaded && !n.Loading {
			needLoad = append(needLoad, n)
		}
		if n.Loading && len(n.Children) == 0 {
			rows = append(rows, FlatFileRow{Key: "load:" + n.Path, Kind: flatFileLoading, Depth: depth, Text: m.CommonLoading()})
			return
		}
		if n.LoadErr != "" {
			rows = append(rows, FlatFileRow{Key: "err:" + n.Path, Kind: flatFileErr, Depth: depth, Text: n.LoadErr})
			return
		}
		for _, child := range n.Children {
			collect(child, depth+1, false)
		}
	}
	for _, root := range st.Roots {
		if !flattenSingleRoot || multiRoot {
			collect(root, 0, true)
			continue
		}
		if !root.Loaded && !root.Loading {
			needLoad = append(needLoad, root)
		}
		if root.Loading && len(root.Children) == 0 {
			rows = append(rows, FlatFileRow{Key: "load:" + root.Path, Kind: flatFileLoading, Depth: 0, Text: m.CommonLoading()})
			continue
		}
		if root.LoadErr != "" {
			rows = append(rows, FlatFileRow{Key: "err:" + root.Path, Kind: flatFileErr, Depth: 0, Text: root.LoadErr})
			continue
		}
		for _, child := range root.Children {
			collect(child, 0, false)
		}
	}
	return rows, needLoad
}

// buildFilesPane 渲染右侧「项目文件」树面板。
func (a *view) buildFilesPane(ref statewf.PanelTabRef) {
	st := a.host.tab(ref.ID)
	if st == nil {
		return
	}
	tabID := ref.ID
	c := ui.Current()
	panelRev := a.app.PanelSignals().FilesRev
	querySig := ui.NewSignal(st.Query)

	if st.Query != st.PrevQuery {
		c.Post(func() {
			if st.Query != st.PrevQuery {
				st.PrevQuery = st.Query
				a.runFilesSearch(st)
			}
		})
	}
	watchFirst := true
	ui.Watch(panelRev.Get, func(_, _ uint64) {
		if watchFirst {
			watchFirst = false
			return
		}
		if st.Query != querySig.Peek() {
			querySig.Set(st.Query)
		}
		if st.Query != st.PrevQuery {
			st.PrevQuery = st.Query
			a.runFilesSearch(st)
		}
		if (len(st.Roots) == 0 || strings.TrimSpace(st.Query) != "") && st.DragActivePath != "" {
			ResetFilesDragState(st)
		}
	})

	// 拍档群这类页面借用面板时选了「全部项目」：没有目录可看，提示去顶部选一个。切回全部项目时面板不会重绑目录，
	// 所以提示要盖过上一个项目留下的文件树，免得顶部写着全部项目、下面还是某个项目。
	allProjects := func() bool {
		_ = a.app.PanelSignals().WatchFrame()
		return a.app.PanelScopeAllProjects(a.ownerSessionID(st))
	}
	ui.Show(func() bool {
		_ = panelRev.Get()
		return len(st.Roots) > 0 && !allProjects()
	}, func() {
		ui.Column().Key(fmt.Sprintf("files-pane-%d", tabID)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).OnFileDrop(func(files []string) {
			if len(files) == 0 {
				return
			}
			a.handleFilesDropCopy(st, files)
		}).Children(func() {
			a.buildFilesToolbar(tabID, st, querySig, panelRev)
			a.buildFilesSubBars(tabID, st, querySig, panelRev)

			ui.DynamicOn(func() bool {
				_ = panelRev.Get()
				return strings.TrimSpace(querySig.Get()) != ""
			}, func(inSearch bool) {
				if inSearch {
					a.buildFilesSearchResults(tabID, st, panelRev)
					return
				}
				a.buildFilesTreeList(tabID, st, panelRev)
			})
		})
	}, func() {
		ui.Show(func() bool {
			_ = panelRev.Get()
			return allProjects()
		}, func() {
			feedback.EmptyState(feedback.EmptySpec{Key: fmt.Sprintf("files-pick-project-%d", tabID), Subtitle: locales.PanelScopePickProjectFiles})
		})
	})
}

func (a *view) buildFilesToolbar(tabID int, st *TabState, querySig *ui.Signal[string], panelRev *ui.Signal[uint64]) {
	pal := theme.Reader()
	ui.Row().Key(fmt.Sprintf("files-toolbar-%d", tabID)).Style(
		s.NoShrink(true), s.Width(s.Fill), s.Padding(8, 10), s.Gap(6),
		s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		box, _ := form.TextField(form.TextFieldSpec{
			BoxKey:     fmt.Sprintf("files-search-box-%d", tabID),
			InputKey:   fmt.Sprintf("files-search-in-%d", tabID),
			ClearKey:   fmt.Sprintf("files-search-clr-%d", tabID),
			Value:      querySig,
			Ref:        &st.SearchInputHandle,
			PrefixIcon: icons.Search,
			Clearable:  true,
			Height:     theme.HeightMD,
			FontSize:   theme.FontSmall,
			Label:      locales.FilesFilterLabel,
			Placeholder: func() string {
				_ = panelRev.Get()
				if st.SearchMode == FileSearchModeContent {
					return locales.FilesContentSearchPlaceholder()
				}
				return locales.FilesFilterPlaceholder()
			},
			ClearLabel: locales.FilesFilterClear,
			OnChange: func(v string) {
				st.Query = v
				st.PrevQuery = v
				a.runFilesSearch(st)
				a.notifyPanel()
			},
			OnTextKey: func(k ui.TextKey) bool {
				if k.Mods != 0 || strings.TrimSpace(st.Query) == "" {
					return false
				}
				switch k.Key {
				case ui.KeyDown:
					a.stepFilesSearchSelection(st, 1)
					return true
				case ui.KeyUp:
					a.stepFilesSearchSelection(st, -1)
					return true
				case ui.KeyEnter:
					a.activateFilesSearchSelection(st)
					return true
				case ui.KeyEscape:
					st.Query = ""
					st.PrevQuery = ""
					querySig.Set("")
					st.StopSearch()
					st.SearchHits = nil
					st.ContentGroups = nil
					st.SearchTruncated = false
					a.notifyPanel()
					return true
				}
				return false
			},
		})
		box.Style(s.Grow(1), s.MinWidth(0))
		a.buildSearchModeToggleButton(tabID, st, panelRev, pal)
		kit.PanelHeaderIconButton(fmt.Sprintf("files-new-%d", tabID), locales.FilesNewFileLabel, locales.FilesNewFileTooltip, icons.FilePlus, func() {
			if st.CreatingFile && !st.CreatingDir {
				st.CreatingFile = false
				a.notifyPanel()
				return
			}
			a.startFilesCreate(st, a.selectedFilesBaseDir(st), false)
		})
		kit.PanelHeaderIconButton(fmt.Sprintf("files-newdir-%d", tabID), locales.FilesNewFolderLabel, locales.FilesNewFolderLabel, icons.FolderPlus, func() {
			if st.CreatingFile && st.CreatingDir {
				st.CreatingFile = false
				st.CreatingDir = false
				a.notifyPanel()
				return
			}
			a.startFilesCreate(st, a.selectedFilesBaseDir(st), true)
		})
		kit.PanelHeaderIconButton(fmt.Sprintf("files-refresh-%d", tabID), locales.FilesRefreshLabel, locales.SettingsStorageRefresh, icons.RefreshCw, func() {
			a.refreshFilesPanel(st)
		})
	})
}

func (a *view) buildSearchModeToggleButton(tabID int, st *TabState, panelRev *ui.Signal[uint64], pal ui.Reader[theme.Palette]) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:   fmt.Sprintf("files-search-mode-%d", tabID),
		Label: locales.FilesSearchModeContent,
		Tooltip: func() string {
			_ = panelRev.Get()
			if st.SearchMode == FileSearchModeContent {
				return locales.FilesSearchModeNameTooltip()
			}
			return locales.FilesSearchModeContentTooltip()
		},
		Width:   26,
		Height:  26,
		Align:   s.Center,
		Justify: s.Center,
		ExtraStyle: []s.Attr{
			s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				_ = panelRev.Get()
				cur := pal.Get()
				if st.SearchMode == FileSearchModeContent {
					return s.Of(
						s.Radius(cur.RSM),
						s.Background(cur.AccentDim),
						s.Hover(s.Background(cur.Accent.Alpha(0.22))),
						theme.HoverAttr(cur.Animating),
					)
				}
				return s.Of(
					s.Radius(cur.RSM),
					s.Background(s.Transparent),
					s.Hover(s.Background(cur.CardHover)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		OnClick: func() {
			if st.SearchMode == FileSearchModeContent {
				a.setFilesSearchMode(st, FileSearchModeName)
			} else {
				a.setFilesSearchMode(st, FileSearchModeContent)
			}
		},
		Children: func(primitive.InteractiveState) {
			ui.Icon(icons.FileText).Style(
				s.Width(13.5), s.Height(13.5),
				s.TextColor(func() s.Color {
					_ = panelRev.Get()
					cur := pal.Get()
					if st.SearchMode == FileSearchModeContent {
						return cur.Accent
					}
					return cur.Icon
				}),
			)
		},
	})
}

type createBarKey struct {
	active  bool
	isDir   bool
	baseDir string
}

func (a *view) buildFilesSubBars(tabID int, st *TabState, querySig *ui.Signal[string], panelRev *ui.Signal[uint64]) {
	pal := theme.Reader()
	a.buildScratchWorkspaceBar(tabID, st, panelRev, pal)
	a.buildWatchLimitBar(tabID, st, panelRev, pal)
	a.buildSearchModeBar(tabID, st, querySig, panelRev, pal)
	a.buildSearchScopeBar(tabID, st, panelRev, pal)
	a.buildInlineCreateBar(tabID, st, panelRev, pal)
}

func (a *view) buildScratchWorkspaceBar(tabID int, st *TabState, panelRev *ui.Signal[uint64], pal ui.Reader[theme.Palette]) {
	// 无项目散聊的临时工作区操作条：所有回调与提示均实时读取 st.RootPath 与 ownerSessionID(st)，避免两散聊切换后误操旧会话。
	ui.Show(func() bool {
		_ = panelRev.Get()
		sid := a.ownerSessionID(st)
		return a.app.ProjectForSession(sid) == nil && a.app.IsChatWorkspacePath(st.RootPath)
	}, func() {
		ui.Row().Key(fmt.Sprintf("files-chat-ws-bar-%d", tabID)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10), s.Gap(6),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			s.Background(s.Palette.Surface),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Icon(icons.FolderOpen).Style(
				s.Width(13), s.Height(13), s.NoShrink(true),
				s.TextColor(s.Palette.TextMuted),
			)
			ui.Text(locales.FilesScratchWorkspace).Tooltip(func() string {
				_ = panelRev.Get()
				return st.RootPath
			}).Style(
				s.FontSize(11.5), s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			kit.MiniActionButton(fmt.Sprintf("files-chat-ws-reveal-%d", tabID), icons.ExternalLink, locales.SettingsRevealInFinder, func() {
				if dir := strings.TrimSpace(st.RootPath); dir != "" {
					mygo.Shell.ShowItemInFolder(dir)
				}
			})
			ui.Show(func() bool {
				_ = panelRev.Get()
				return a.host.PromoteChatWorkspace != nil && strings.TrimSpace(a.ownerSessionID(st)) != ""
			}, func() {
				kit.PanelActionButton(fmt.Sprintf("files-chat-ws-promote-%d", tabID), locales.FilesPromoteToProject, func() {
					sid := strings.TrimSpace(a.ownerSessionID(st))
					dir := strings.TrimSpace(st.RootPath)
					if a.host.PromoteChatWorkspace != nil && sid != "" && dir != "" {
						a.host.PromoteChatWorkspace(sid, dir)
					}
				})
			})
		})
	})
}

func (a *view) buildWatchLimitBar(tabID int, st *TabState, panelRev *ui.Signal[uint64], pal ui.Reader[theme.Palette]) {
	ui.Show(func() bool {
		_ = panelRev.Get()
		return st.WatchLimitHit
	}, func() {
		ui.Row().Key(fmt.Sprintf("files-watch-limit-bar-%d", tabID)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(5, 10), s.Gap(6),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			s.Background(s.Palette.Surface),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Text(locales.FilesWatchLimitBanner).Style(
				s.FontSize(11), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Warning })),
			)
			kit.MiniActionButton(fmt.Sprintf("files-watch-limit-refresh-%d", tabID), icons.RefreshCw, locales.FilesRefreshLabel, func() {
				a.refreshFilesPanel(st)
			})
			kit.MiniActionButton(fmt.Sprintf("files-watch-limit-dismiss-%d", tabID), icons.Close, locales.FilesFilterClear, func() {
				st.WatchLimitHit = false
				a.notifyPanel()
			})
		})
	})
}

func (a *view) buildSearchModeBar(tabID int, st *TabState, querySig *ui.Signal[string], panelRev *ui.Signal[uint64], pal ui.Reader[theme.Palette]) {
	ui.Show(func() bool {
		_ = panelRev.Get()
		return strings.TrimSpace(querySig.Get()) != ""
	}, func() {
		ui.Row().Key(fmt.Sprintf("files-search-mode-bar-%d", tabID)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 10), s.Gap(6),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			s.Background(s.Palette.Surface),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			a.buildSearchModePill(fmt.Sprintf("files-mode-name-%d", tabID), locales.FilesSearchModeName, FileSearchModeName, st, panelRev, pal)
			a.buildSearchModePill(fmt.Sprintf("files-mode-content-%d", tabID), locales.FilesSearchModeContent, FileSearchModeContent, st, panelRev, pal)
		})
	})
}

func (a *view) buildSearchModePill(
	key string,
	label func() string,
	mode FileSearchMode,
	st *TabState,
	panelRev *ui.Signal[uint64],
	pal ui.Reader[theme.Palette],
) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:     key,
		Label:   label,
		Height:  22,
		Padding: s.Padding(0, 8),
		Align:   s.Center,
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				_ = panelRev.Get()
				cur := pal.Get()
				if st.SearchMode == mode {
					return s.Of(
						s.Radius(cur.RPill),
						s.Background(cur.AccentDim),
						theme.HoverAttr(cur.Animating),
					)
				}
				return s.Of(
					s.Radius(cur.RPill),
					s.Background(s.Transparent),
					s.Hover(s.Background(cur.CardHover)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		OnClick: func() {
			a.setFilesSearchMode(st, mode)
		},
		Children: func(primitive.InteractiveState) {
			ui.Text(label).Style(
				s.FontSize(11.5), s.FontWeight(theme.WeightMedium),
				s.TextColor(func() s.Color {
					_ = panelRev.Get()
					cur := pal.Get()
					if st.SearchMode == mode {
						return cur.Accent
					}
					return cur.InkMuted
				}),
			)
		},
	})
}

func (a *view) buildSearchScopeBar(tabID int, st *TabState, panelRev *ui.Signal[uint64], pal ui.Reader[theme.Palette]) {
	ui.Show(func() bool {
		_ = panelRev.Get()
		return st.SearchScope != ""
	}, func() {
		ui.Row().Key(fmt.Sprintf("files-scope-bar-%d", tabID)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(4, 10), s.Gap(6),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			s.Background(s.Palette.Surface),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			ui.Icon(icons.FolderOpen).Style(
				s.Width(12), s.Height(12), s.NoShrink(true),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
			ui.Text(func() string {
				_ = panelRev.Get()
				return locales.FilesSearchScopePrefix(filepath.Base(st.SearchScope))
			}).Tooltip(func() string {
				_ = panelRev.Get()
				return st.SearchScope
			}).Style(
				s.FontSize(11.5), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				s.TextColor(s.Palette.TextMuted),
			)
			kit.MiniActionButton(fmt.Sprintf("files-scope-clr-%d", tabID), icons.Close, locales.FilesFilterClear, func() {
				st.SearchScope = ""
				if st.Query != "" {
					a.runFilesSearch(st)
				}
				a.notifyPanel()
			})
		})
	})
}

func (a *view) buildInlineCreateBar(tabID int, st *TabState, panelRev *ui.Signal[uint64], pal ui.Reader[theme.Palette]) {
	// 以 (active, isDir, baseDir) 为键，切目录新建时重建草稿信号防止串目录污染，并直传 locales 函数引用实现零重建切语言。
	ui.DynamicOn(func() createBarKey {
		_ = panelRev.Get()
		if !st.CreatingFile {
			return createBarKey{}
		}
		return createBarKey{
			active:  true,
			isDir:   st.CreatingDir,
			baseDir: st.CreateBaseDir,
		}
	}, func(ck createBarKey) {
		if !ck.active {
			return
		}
		labelFn := locales.FilesNewPathLabel
		placeholderFn := locales.FilesNewPathPlaceholder
		if ck.isDir {
			labelFn = locales.FilesNewFolderLabel
			placeholderFn = locales.FilesNewFolderPlaceholder
		}
		draftSig := ui.NewSignal(st.NewFileDraft)
		ui.Row().Key(fmt.Sprintf("files-create-bar-%d", tabID)).Style(
			s.NoShrink(true), s.Width(s.Fill), s.Padding(6, 10), s.Gap(6),
			s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
			s.Background(s.Palette.Surface),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			box, _ := form.TextField(form.TextFieldSpec{
				InputKey:    fmt.Sprintf("files-create-in-%d", tabID),
				Value:       draftSig,
				Ref:         &st.NewFileInput,
				Label:       labelFn,
				Placeholder: placeholderFn,
				Height:      26,
				FontSize:    12.5,
				AutoFocus:   true,
				OnChange:    func(v string) { st.NewFileDraft = v },
				OnTextKey: func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						st.NewFileDraft = k.Text()
						a.createNewFileInFilesPanel(st)
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.CreatingFile = false
						st.CreatingDir = false
						st.CreateBaseDir = ""
						st.NewFileDraft = ""
						a.notifyPanel()
						return true
					}
					return false
				},
			})
			box.Style(s.Grow(1), s.MinWidth(0))
			kit.PanelActionButton(fmt.Sprintf("files-create-ok-%d", tabID), locales.CommonCreate, func() {
				a.createNewFileInFilesPanel(st)
			})
		})
	})
}
