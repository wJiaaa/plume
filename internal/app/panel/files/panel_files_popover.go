// panel_files_popover.go 提供预览顶栏下拉菜单复用的精简嵌入式文件树（无 WatchFiles、无拖拽，实时高亮当前打开文件并自动展开祖先路径）。
package files

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// preparePreviewFileTree 为预览顶栏下拉文件树初始化工作区根节点并预展开当前文件祖先目录链（不启动后台 WatchFiles）。
func (a *view) preparePreviewFileTree(st *TabState, cwd string, extra []string, openPath string) {
	if st == nil {
		return
	}
	st.isPreviewTree = true
	st.setPreviewOpenPath(openPath)
	cleanCWD := ""
	if cwd != "" {
		cleanCWD = filepath.Clean(cwd)
	}
	cleanExtra := make([]string, 0, len(extra))
	for _, e := range extra {
		if e != "" {
			cleanExtra = append(cleanExtra, filepath.Clean(e))
		}
	}
	// 每次展开下拉文件树先停止并清空上次搜索态，防止防抖中途关闭后重开卡死在「搜索中...」或残留过期查询。
	st.StopSearch()
	st.Query = ""
	st.PrevQuery = ""
	st.SearchScope = ""
	st.SearchHits = nil
	st.ContentGroups = nil
	st.SearchTruncated = false
	st.Searching = false
	kit.EnsureScroll(&st.SearchScroll).ScrollTo(0, 0)

	openPaths := collectAncestorDirs(cleanCWD, cleanExtra, openPath)
	same := st.RootPath == cleanCWD && slices.Equal(st.ExtraRoots, cleanExtra)
	if same && len(st.Roots) > 0 {
		// 保留已有展开态并同步展开当前文件祖先节点，递增 TreeGen 淘汰旧请求，刷新目录内容而不启动常驻监听器。
		st.TreeGen++
		for p := range openPaths {
			st.setDirExpanded(p, true)
		}
		allOpen := st.expandedPathMap()
		for _, root := range st.Roots {
			clearStaleLoading(root, st.TreeGen)
			a.loadFileTreeDir(st, root, allOpen)
		}
		a.notifyPanelModal()
		return
	}

	st.TreeGen++
	st.RootPath = cleanCWD
	st.ExtraRoots = cleanExtra
	st.Roots = nil
	st.gitIgnoreMatchers = nil
	allRoots := st.AllRoots()
	initKeys := make([]string, 0, len(allRoots)+len(openPaths))
	for _, r := range allRoots {
		openPaths[r] = true
	}
	for p := range openPaths {
		initKeys = append(initKeys, treeNodeKey(p))
	}
	st.expandedSet().Replace(initKeys...)
	st.nodeByPath = make(map[string]*FileTreeNode, len(allRoots)*8)
	for _, r := range allRoots {
		node := &FileTreeNode{
			Name:  filepath.Base(r),
			Path:  r,
			IsDir: true,
		}
		st.Roots = append(st.Roots, node)
		st.registerNode(node)
		a.loadFileTreeDir(st, node, openPaths)
	}
	a.notifyPanelModal()
}

func collectAncestorDirs(cwd string, extra []string, openPath string) map[string]bool {
	out := map[string]bool{}
	cleanOpen := filepath.Clean(strings.TrimSpace(openPath))
	if cleanOpen == "" || cleanOpen == "." {
		return out
	}
	canonOpen := workspace.Canonical(cleanOpen)
	var roots []string
	if cwd != "" {
		roots = append(roots, cwd)
	}
	roots = append(roots, extra...)
	for _, root := range roots {
		rel, ok := relInsideRoot(root, cleanOpen, canonOpen)
		if !ok || rel == "." {
			continue
		}
		out[root] = true
		cur := root
		parts := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
		for _, seg := range parts {
			if seg == "" || seg == "." {
				continue
			}
			cur = filepath.Join(cur, seg)
			out[cur] = true
		}
	}
	return out
}

func relInsideRoot(root, cleanPath, canonPath string) (string, bool) {
	if rel, err := filepath.Rel(root, cleanPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return rel, true
	}
	canonRoot := workspace.Canonical(root)
	if canonRoot != "" && canonPath != "" {
		if rel, err := filepath.Rel(canonRoot, canonPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return rel, true
		}
	}
	return "", false
}

func isSamePreviewOpenPath(cleanOpen, candidate string) bool {
	if cleanOpen == "" || candidate == "" {
		return false
	}
	cc := filepath.Clean(candidate)
	if cc == cleanOpen {
		return true
	}
	// 文件名不同立即短路，避免在虚拟列表渲染热路径上对无关行调用 EvalSymlinks。
	if filepath.Base(cc) != filepath.Base(cleanOpen) {
		return false
	}
	canonOpen := workspace.Canonical(cleanOpen)
	return canonOpen != "" && workspace.Canonical(cc) == canonOpen
}

// buildPreviewFileTree 渲染预览顶栏下拉 Popover 内的紧凑文件树（顶部搜索已由 PopoverSpec.Header 承载，此处独占唯一滚动区）。
func (a *view) buildPreviewFileTree(keyPrefix string, st *TabState, openPath string, onPick func(path string)) {
	if st == nil {
		return
	}
	c := ui.Current()
	pal := theme.Reader()
	panelRev := a.app.PanelSignals().PanelModalRev
	openPathSig := st.previewOpenPathSig(openPath)
	cleanOpen := cleanOptionalPath(openPath)
	if cleanOpen != "" && openPathSig.Peek() != cleanOpen {
		// 避免在视图构建体内直接触发 OwnedWrites，通过 c.Post 同步最新预览文件路径到响应式信号。
		c.Post(func() {
			st.setPreviewOpenPath(cleanOpen)
		})
	}

	syncSearchQuery := func() {
		if st.Query != st.PrevQuery {
			st.PrevQuery = st.Query
			a.runFilesSearch(st)
		}
	}
	if st.Query != st.PrevQuery {
		c.Post(syncSearchQuery)
	}
	firstWatch := true
	ui.Watch(panelRev.Get, func(_, _ uint64) {
		if firstWatch {
			firstWatch = false
			return
		}
		syncSearchQuery()
	})

	ui.Column().Key(keyPrefix+"-root").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(func() bool {
			_ = panelRev.Get()
			return strings.TrimSpace(st.Query) != ""
		}, func(inSearch bool) {
			if inSearch {
				a.buildEmbeddedFileSearchResults(keyPrefix, st, panelRev, openPathSig, onPick)
				return
			}

			model := a.bindFileTreeModel(c, st, panelRev, true)

			scrollSt := kit.EnsureScroll(&st.TreeScroll)
			popTreeWrap := ui.Box().Key(keyPrefix+"-tree-wrap").Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
			)
			popTreeWrap.Children(func() {
				cursorSig := st.cursorSig()
				var treeEl *ui.TreeElement[fileTreeItem, string]
				treeEl = ui.TreeBase(
					model.roots,
					func(it fileTreeItem) string { return it.Key },
					model.children,
					func(it fileTreeItem, r ui.TreeRow) {
						depth := r.Depth()
						switch it.Kind {
						case flatFileLoading:
							ui.Text(locales.CommonLoading).Style(
								s.FontSize(11.5),
								s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
								s.Padding(2, 8, 2, 24+14*float32(depth)),
							)
							return
						case flatFileErr:
							ui.Text(it.Text).Style(
								s.FontSize(11.5),
								s.TextColor(s.Palette.Danger),
								s.Padding(2, 8, 2, 24+14*float32(depth)),
							)
							return
						}
						nodePath := it.Path
						multiRoot := len(st.Roots) > 1
						isCurrentFn := func() bool {
							return !it.IsDir && isSamePreviewOpenPath(openPathSig.Get(), nodePath)
						}
						row := action.RowSurface(primitive.ClickableBoxSpec{
							Key:     keyPrefix + "-n-" + nodePath,
							Label:   func() string { return it.Name },
							Tone:    primitive.ToneBare,
							Height:  26,
							Padding: s.Padding(0, 6, 0, 8+14*float32(depth)),
							ExtraStyle: []s.Attr{
								s.Dynamic(func() s.Attr {
									cur := pal.Get()
									baseBg := s.Transparent
									if isCurrentFn() || cursorSig.Get() == it.Key {
										baseBg = cur.CardHover
									} else if multiRoot && it.IsRoot {
										baseBg = cur.Card.Alpha(0.75)
									}
									return s.Of(
										s.Radius(cur.RSM),
										s.Background(baseBg),
										s.Hover(s.Background(cur.CardHover.Alpha(0.65))),
										s.FocusVisible(s.Background(cur.CardHover.Alpha(0.65))),
										theme.HoverAttr(cur.Animating),
									)
								}),
							},
							OnClick: func() {
								cursorSig.Set(it.Key)
								if it.IsDir {
									if curNode := st.nodeForPath(nodePath); curNode != nil {
										a.setFileTreeDirOpen(st, curNode, !st.isDirExpanded(curNode.Path))
									}
									if treeEl != nil && treeEl.Valid() {
										treeEl.Focus()
									}
									return
								}
								if onPick != nil {
									onPick(nodePath)
								}
							},
							Children: func(primitive.InteractiveState) {
								ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
									if it.IsDir {
										anim.RotatingChevron(r.Expanded, 11, theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint }), 0, false)
										ui.Icon(func() *ui.SVG {
											return icons.FileLookFor(it.Name, true, r.Expanded()).Icon
										}).Style(
											s.Width(13.5), s.Height(13.5), s.NoShrink(true),
											s.TextColor(func() s.Color {
												col := icons.FileLookFor(it.Name, true, r.Expanded()).Color(pal.Get().DarkMix)
												if it.Ignored {
													return col.Alpha(0.5)
												}
												return col
											}),
										)
									} else {
										ui.Box().Style(s.Width(11), s.NoShrink(true))
										look := icons.FileLookFor(it.Name, false, false)
										ui.Icon(look.Icon).Style(
											s.Width(13.5), s.Height(13.5), s.NoShrink(true),
											s.TextColor(func() s.Color {
												col := look.Color(pal.Get().DarkMix)
												if it.Ignored {
													return col.Alpha(0.5)
												}
												return col
											}),
										)
									}
									isDot := strings.HasPrefix(it.Name, ".")
									ui.Text(it.Name).Style(
										s.FontSize(12.5), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
										s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
											if it.Ignored {
												return cur.InkFaint
											}
											if isDot {
												return cur.InkMuted
											}
											return cur.Ink
										})),
										s.Dynamic(func() s.Attr {
											if isCurrentFn() || (multiRoot && it.IsRoot) {
												return s.FontWeight(theme.WeightMedium)
											}
											return s.FontWeight(theme.WeightRegular)
										}),
									)
								})
							},
						})
						row.TabStop(false)
					},
				)
				treeEl.Expanded(model.expanded).
					Select(cursorSig).
					RowLabel(func(it fileTreeItem) string { return it.Name }).
					OnActivate(func(it fileTreeItem) {
						if it.Kind != FlatFileNode {
							return
						}
						if it.IsDir {
							if curNode := st.nodeForPath(it.Path); curNode != nil {
								a.setFileTreeDirOpen(st, curNode, !st.isDirExpanded(curNode.Path))
							}
							return
						}
						if onPick != nil {
							onPick(it.Path)
						}
					})
				treeEl.SelectionColor(s.Transparent)
				treeEl.Key(keyPrefix + "-list")
				treeEl.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4, 6, 8, 6), s.Gap(1))
				treeEl.TrackScroll(scrollSt).Scrollbars(false)
				layout.AttachNativeListPhysics(keyPrefix+"-list", popTreeWrap, treeEl.Element, scrollSt, layout.NativeScrollOptions{
					TopInset:    4,
					BottomInset: func() float32 { return 4 },
				})
			})
		})
	})
}

func (a *view) buildEmbeddedFileSearchResults(
	keyPrefix string,
	st *TabState,
	panelRev *ui.Signal[uint64],
	openPathSig *ui.Signal[string],
	onPick func(path string),
) {
	pal := theme.Reader()
	modeFn := func() searchViewMode {
		_ = panelRev.Get()
		if st.Searching {
			return searchModeSearching
		}
		if len(st.SearchHits) == 0 {
			return searchModeEmpty
		}
		return searchModeNameHits
	}

	ui.DynamicOn(modeFn, func(mode searchViewMode) {
		switch mode {
		case searchModeSearching:
			ui.Box().Key(keyPrefix+"-searching").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(8)).Children(func() {
				ui.Text(locales.FilesSearching).Style(s.FontSize(12), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.Padding(8, 6))
			})
		case searchModeEmpty:
			ui.Box().Key(keyPrefix+"-nomatch").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(8)).Children(func() {
				ui.Text(locales.FilesNoMatch).Style(s.FontSize(12), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.Padding(8, 6))
			})
		case searchModeNameHits:
			hitsMemo := ui.NewMemoFunc(func() []FileSearchHit {
				_ = panelRev.Get()
				return st.SearchHits
			}, slices.Equal)
			scrollSt := kit.EnsureScroll(&st.SearchScroll)
			popSearchWrap := ui.Box().Key(keyPrefix+"-search-wrap").Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
			)
			popSearchWrap.Children(func() {
				listEl := ui.List(hitsMemo, func(hit FileSearchHit) string { return hit.Path }, func(hit FileSearchHit, _ ui.ListRow) {
					hitPath := hit.Path
					action.RowSurface(primitive.ClickableBoxSpec{
						Key:     fmt.Sprintf("%s-hit-%s", keyPrefix, hitPath),
						Label:   func() string { return hit.Rel },
						Tone:    primitive.ToneBare,
						Height:  26,
						Padding: s.Padding(0, 8),
						ExtraStyle: []s.Attr{
							s.Dynamic(func() s.Attr {
								cur := pal.Get()
								baseBg := s.Transparent
								if isSamePreviewOpenPath(openPathSig.Get(), hitPath) {
									baseBg = cur.CardHover
								}
								return s.Of(
									s.Radius(cur.RSM),
									s.Background(baseBg),
									s.Hover(s.Background(cur.CardHover.Alpha(0.7))),
									theme.HoverAttr(cur.Animating),
								)
							}),
						},
						OnClick: func() {
							if onPick != nil {
								onPick(hitPath)
							}
						},
						Children: func(primitive.InteractiveState) {
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
								look := icons.FileLookFor(hit.Rel, false, false)
								ui.Icon(look.Icon).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(func() s.Color { return look.Color(pal.Get().DarkMix) }))
								ui.Text(hit.Rel).Style(
									s.FontSize(12.5),
									s.TextColor(s.Palette.Text),
									s.SingleLine(true), s.Grow(1), s.MinWidth(0),
								)
							})
						},
					})
				})
				listEl.Key(keyPrefix + "-search-list")
				listEl.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(4, 6, 8, 6), s.Gap(1))
				listEl.TrackScroll(scrollSt).Scrollbars(false)
				layout.AttachNativeListPhysics(keyPrefix+"-search-list", popSearchWrap, listEl.Element, scrollSt, layout.NativeScrollOptions{
					TopInset:    4,
					BottomInset: func() float32 { return 4 },
				})
			})
		}
	})
}
