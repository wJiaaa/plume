// panel_files_popover.go 提供预览顶栏下拉菜单复用的精简嵌入式文件树（无 WatchFiles、无拖拽，自动展开当前文件祖先路径）。
package files

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// preparePreviewFileTree 为预览顶栏下拉文件树初始化工作区根节点并预展开当前文件祖先目录链（不启动后台 WatchFiles）。
func (a *view) preparePreviewFileTree(st *state.FilesPanelState, cwd string, extra []string, openPath string) {
	if st == nil {
		return
	}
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
	st.Query, st.PrevQuery, st.SearchScope = "", "", ""
	st.SearchHits, st.Searching = nil, false
	st.SearchScroll.Y = 0

	openPaths := collectAncestorDirs(cleanCWD, cleanExtra, openPath)
	same := st.RootPath == cleanCWD && slices.Equal(st.ExtraRoots, cleanExtra)
	if same && len(st.Roots) > 0 {
		// 保留已有展开态并同步展开当前文件祖先节点，递增 TreeGen 淘汰旧请求，刷新目录内容而不启动常驻监听器。
		st.TreeGen++
		var syncOpen func(nodes []*state.FileTreeNode)
		syncOpen = func(nodes []*state.FileTreeNode) {
			for _, n := range nodes {
				if n.IsDir {
					if openPaths[n.Path] {
						n.Open = true
					} else if n.Open {
						openPaths[n.Path] = true
					}
				}
				if len(n.Children) > 0 {
					syncOpen(n.Children)
				}
			}
		}
		syncOpen(st.Roots)
		for _, root := range st.Roots {
			a.loadFileTreeDir(st, root, openPaths)
		}
		return
	}

	st.TreeGen++
	st.RootPath = cleanCWD
	st.ExtraRoots = cleanExtra
	st.Roots = nil
	for _, r := range st.AllRoots() {
		node := &state.FileTreeNode{
			Name:  filepath.Base(r),
			Path:  r,
			IsDir: true,
			Open:  true,
		}
		st.Roots = append(st.Roots, node)
		a.loadFileTreeDir(st, node, openPaths)
	}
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

// buildPreviewFileTree 渲染预览顶栏下拉 Popover 内的紧凑文件树（顶部搜索已由 PopoverSpec.Header 承载，此处独占唯一滚动区）。
func (a *view) buildPreviewFileTree(c *ui.Context, keyPrefix string, st *state.FilesPanelState, openPath string, onPick func(path string), p theme.Palette) {
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	if st.Query != st.PrevQuery {
		st.PrevQuery = st.Query
		a.runFilesSearch(st)
	}
	cleanOpen := ""
	openBase := ""
	if strings.TrimSpace(openPath) != "" {
		cleanOpen = filepath.Clean(openPath)
		openBase = filepath.Base(cleanOpen)
	}
	var canonOpen string
	var canonOpenReady bool
	isSameOpenPath := func(candidate string) bool {
		if cleanOpen == "" {
			return false
		}
		cc := filepath.Clean(candidate)
		if cc == cleanOpen {
			return true
		}
		// 文件名不同立即短路，避免在每帧虚拟列表渲染热路径上对无关行调用 EvalSymlinks。
		if filepath.Base(cc) != openBase {
			return false
		}
		if !canonOpenReady {
			canonOpenReady = true
			canonOpen = workspace.Canonical(cleanOpen)
		}
		return canonOpen != "" && workspace.Canonical(cc) == canonOpen
	}

	ui.Column(c.Key(keyPrefix + "-root")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if strings.TrimSpace(st.Query) != "" {
			a.buildEmbeddedFileSearchResults(c, keyPrefix, st, isSameOpenPath, onPick, p)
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
			if multiRoot {
				collect(root, 0, true)
				continue
			}
			// 单工作区根目录时对齐 Electron useFileTree.ts 直接平铺顶层条目，不浪费窄浮层高度与缩进。
			if !root.Loaded && !root.Loading {
				a.loadFileTreeDir(st, root, nil)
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

		reduced := a.ReduceMotion(c)
		st.TreeListState.Key = func(i int) any {
			if i >= 0 && i < len(rows) {
				return rows[i].Key
			}
			return i
		}
		popTreeWrap := ui.Box(c.Key(keyPrefix + "-tree-wrap")).Grow(1).MinHeight(0).FillWidth().Clip()
		popTreeWrap.Children(func() {
			listEl := ui.List(c.Key(keyPrefix+"-list"), &st.TreeListState, len(rows), func(i int) {
				r := rows[i]
				switch r.Kind {
				case flatFileLoading:
					ui.Text(c, r.Text).FontSize(11.5).TextColor(p.InkFaint).Padding(2, 8, 2, 24+14*float32(r.Depth))
					return
				case flatFileErr:
					ui.Text(c, r.Text).FontSize(11.5).TextColor(p.Danger).Padding(2, 8, 2, 24+14*float32(r.Depth))
					return
				}
				n := r.Node
				isCurrent := !n.IsDir && isSameOpenPath(n.Path)
				row := ui.ButtonBase(c.Key(keyPrefix+"-n-"+n.Path)).FillWidth().Height(26).
					Padding(0, 6, 0, 8+14*float32(r.Depth)).Radius(p.RSM).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Role(ui.RoleTreeItem).Label(n.Name)
				if n.IsDir {
					row.Expanded(n.Open)
				}
				bg := ui.Transparent
				if isCurrent {
					bg = p.CardHover
				} else if multiRoot && r.IsRoot {
					bg = p.Card.Alpha(0.75)
				} else if row.Hovered() || row.FocusVisible() {
					bg = p.CardHover.Alpha(0.65)
				}
				p.Hover(row.Background(bg))
				row.Children(func() {
					ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
						if n.IsDir {
							anim.RotatingChevron(c, n.Open, 11, p.InkFaint, 0, reduced)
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
						if isCurrent || (multiRoot && r.IsRoot) {
							nameEl.FontWeight(500)
						}
					})
				})
				row.OnClick(func() {
					if n.IsDir {
						n.Open = !n.Open
						if n.Open && !n.Loaded && !n.Loading {
							a.loadFileTreeDir(st, n, nil)
						}
						return
					}
					if onPick != nil {
						onPick(n.Path)
					}
				})
			}).Fill().Padding(4, 6, 8, 6).Gap(1).TrackScroll(&st.TreeScroll).Scrollbars(false).Role(ui.RoleTree)
			anim.AttachNativeListPhysics(c, p, keyPrefix+"-list", popTreeWrap, listEl, &st.TreeScroll, anim.NativeScrollOptions{
				Reduced:     reduced,
				TopInset:    4,
				BottomInset: 4,
			})
		})
	})
}

func (a *view) buildEmbeddedFileSearchResults(c *ui.Context, keyPrefix string, st *state.FilesPanelState, isSameOpenPath func(string) bool, onPick func(path string), p theme.Palette) {
	m := locales.In(c.Locale())
	if st.Searching {
		ui.Box(c.Key(keyPrefix + "-searching")).Grow(1).MinHeight(0).FillWidth().Padding(8).Children(func() {
			ui.Text(c, m.FilesSearching()).FontSize(12).TextColor(p.InkFaint).Padding(8, 6)
		})
		return
	}
	if len(st.SearchHits) == 0 {
		ui.Box(c.Key(keyPrefix + "-nomatch")).Grow(1).MinHeight(0).FillWidth().Padding(8).Children(func() {
			ui.Text(c, m.FilesNoMatch()).FontSize(12).TextColor(p.InkFaint).Padding(8, 6)
		})
		return
	}
	hits := st.SearchHits
	st.SearchListState.Key = func(i int) any {
		if i >= 0 && i < len(hits) {
			return hits[i].Path
		}
		return i
	}
	popSearchWrap := ui.Box(c.Key(keyPrefix + "-search-wrap")).Grow(1).MinHeight(0).FillWidth().Clip()
	popSearchWrap.Children(func() {
		listEl := ui.List(c.Key(keyPrefix+"-search-list"), &st.SearchListState, len(hits), func(i int) {
			hit := hits[i]
			isCurrent := isSameOpenPath(hit.Path)
			row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-hit-%s", keyPrefix, hit.Path))).FillWidth().Height(26).
				Padding(0, 8).Radius(p.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(hit.Rel)
			bg := ui.Transparent
			if isCurrent {
				bg = p.CardHover
			} else if row.Hovered() {
				bg = p.CardHover.Alpha(0.7)
			}
			p.Hover(row.Background(bg)).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					look := icons.FileLookFor(hit.Rel, false, false)
					ui.Icon(c, look.Icon).Size(13, 13).TextColor(look.Color(p.DarkMix)).Shrink(0)
					ui.Text(c, hit.Rel).FontSize(12.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				})
			})
			row.OnClick(func() {
				if onPick != nil {
					onPick(hit.Path)
				}
			})
		}).Fill().Padding(4, 6, 8, 6).Gap(1).TrackScroll(&st.SearchScroll).Scrollbars(false)
		anim.AttachNativeListPhysics(c, p, keyPrefix+"-search-list", popSearchWrap, listEl, &st.SearchScroll, anim.NativeScrollOptions{
			Reduced:     a.ReduceMotion(c),
			TopInset:    4,
			BottomInset: 4,
		})
	})
}
