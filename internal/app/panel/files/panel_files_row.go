// panel_files_row.go 基于 MyGo 原生 ui.TreeBase 渲染虚拟化文件树列表、共享树模型适配器、Git 状态派生着色、
// .gitignore 零 IO 置灰、内联重命名输入行与轻量化单行节点。
package files

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// fileTreeItem 是无指针的文件树值项：仅携带稳定路径键、忽略态与展示元信息，
// 配合 ui.TreeBase 按值比对，防止后台目录刷新替换 *FileTreeNode 指针时触发行重建销毁活跃重命名输入框或拖拽状态。
type fileTreeItem struct {
	Key     string
	Kind    flatFileRowKind
	IsRoot  bool
	Path    string
	Name    string
	IsDir   bool
	Ignored bool
	Text    string
}

type fileTreeModel struct {
	roots    func() []fileTreeItem
	children func(fileTreeItem) []fileTreeItem
	expanded *ui.Set[string]
}

type fileGitStatus uint8

const (
	fileGitClean fileGitStatus = iota
	fileGitAdded
	fileGitModified
	fileGitDeleted
	fileGitConflict
)

type fileGitDecorations struct {
	byPath map[string]fileGitStatus
}

func (d fileGitDecorations) statusFor(path string) fileGitStatus {
	if len(d.byPath) == 0 || path == "" {
		return fileGitClean
	}
	return d.byPath[filepath.Clean(path)]
}

func equalFileGitDecorations(a, b fileGitDecorations) bool {
	return maps.Equal(a.byPath, b.byPath)
}

func classifyGitFileChange(ch gitutil.FileChange) fileGitStatus {
	if ch.Index == 'U' || ch.WorkTree == 'U' ||
		(ch.Index == 'A' && ch.WorkTree == 'A') ||
		(ch.Index == 'D' && ch.WorkTree == 'D') {
		return fileGitConflict
	}
	if ch.Index == 'D' || ch.WorkTree == 'D' {
		return fileGitDeleted
	}
	if ch.Index == 'M' || ch.WorkTree == 'M' || ch.Index == 'R' || ch.WorkTree == 'R' {
		return fileGitModified
	}
	if ch.Untracked || ch.Index == 'A' || ch.WorkTree == '?' {
		return fileGitAdded
	}
	return fileGitClean
}

func mergeGitStatusPriority(prev, next fileGitStatus) fileGitStatus {
	if next > prev {
		return next
	}
	return prev
}

func (a *view) collectGitDecorations(roots []string) fileGitDecorations {
	if a.app == nil || len(roots) == 0 {
		return fileGitDecorations{}
	}
	var byPath map[string]fileGitStatus
	for _, root := range roots {
		cleanRoot := filepath.Clean(strings.TrimSpace(root))
		if cleanRoot == "" || cleanRoot == "." {
			continue
		}
		_ = a.app.GitStatusRevFor(cleanRoot)
		gst, ok := a.app.GitStatusFor(cleanRoot)
		if !ok || !gst.IsRepo || len(gst.Changes) == 0 {
			continue
		}
		baseRoot := cleanRoot
		if trimmed := strings.TrimSpace(gst.Root); trimmed != "" {
			cleanRepo := filepath.Clean(trimmed)
			if !workspace.SameFilePath(workspace.Canonical(cleanRepo), workspace.Canonical(cleanRoot)) {
				baseRoot = cleanRepo
			}
		}
		if byPath == nil {
			byPath = make(map[string]fileGitStatus, len(gst.Changes)*2)
		}
		for _, ch := range gst.Changes {
			status := classifyGitFileChange(ch)
			if status == fileGitClean {
				continue
			}
			absFile := filepath.Clean(filepath.Join(baseRoot, filepath.FromSlash(ch.Path)))
			byPath[absFile] = mergeGitStatusPriority(byPath[absFile], status)
			// 向上传播祖先目录脏状态至工作区根（目录最高标到 Modified/Conflict/Added，不把单文件删除染红整条目录链）。
			dirStatus := status
			if dirStatus == fileGitDeleted {
				dirStatus = fileGitModified
			}
			cur := filepath.Dir(absFile)
			for cur != "" {
				byPath[cur] = mergeGitStatusPriority(byPath[cur], dirStatus)
				if cur == cleanRoot || cur == baseRoot {
					break
				}
				parent := filepath.Dir(cur)
				if parent == cur {
					break
				}
				cur = parent
			}
		}
	}
	return fileGitDecorations{byPath: byPath}
}

func fileGitStatusBadge(st fileGitStatus) string {
	switch st {
	case fileGitConflict:
		return "!"
	case fileGitDeleted:
		return "D"
	case fileGitModified:
		return "M"
	case fileGitAdded:
		return "U"
	default:
		return ""
	}
}

func fileGitStatusColor(cur theme.Palette, st fileGitStatus) (s.Color, bool) {
	switch st {
	case fileGitConflict, fileGitDeleted:
		return cur.Danger, true
	case fileGitModified:
		return cur.Warning, true
	case fileGitAdded:
		return cur.Ok, true
	default:
		return s.Color{}, false
	}
}

func fileTreeNodeToItem(n *FileTreeNode, isRoot bool) fileTreeItem {
	return fileTreeItem{
		Key:     treeNodeKey(n.Path),
		Kind:    FlatFileNode,
		IsRoot:  isRoot,
		Path:    n.Path,
		Name:    n.Name,
		IsDir:   n.IsDir,
		Ignored: n.Ignored,
	}
}

// bindFileTreeModel 将 TabState.Roots 与单源展开集合直接适配给 ui.TreeBase，不维护任何双向 Watch 镜像。
func (a *view) bindFileTreeModel(
	c *ui.Context,
	st *TabState,
	panelRev *ui.Signal[uint64],
	flattenSingleRoot bool,
) fileTreeModel {
	expanded := st.expandedSet()

	scheduleLoad := func(dir *FileTreeNode, force bool) {
		c.Post(func() {
			if (force || st.isDirExpanded(dir.Path)) && !dir.Loaded && !dir.Loading {
				if a.loadFileTreeDir(st, dir, nil) {
					a.notifyForState(st)
				}
			}
		})
	}

	rootsFn := func() []fileTreeItem {
		_ = panelRev.Get()
		if len(st.Roots) == 0 {
			return nil
		}
		if flattenSingleRoot && len(st.Roots) == 1 {
			root := st.Roots[0]
			st.registerNode(root)
			if !root.Loaded && !root.Loading {
				scheduleLoad(root, true)
			}
			if root.Loading && len(root.Children) == 0 {
				return []fileTreeItem{{Key: "load:" + root.Path, Kind: flatFileLoading}}
			}
			if root.LoadErr != "" {
				return []fileTreeItem{{Key: "err:" + root.Path, Kind: flatFileErr, Text: root.LoadErr}}
			}
			out := make([]fileTreeItem, 0, len(root.Children))
			for _, ch := range root.Children {
				st.registerNode(ch)
				out = append(out, fileTreeNodeToItem(ch, false))
			}
			return out
		}
		out := make([]fileTreeItem, 0, len(st.Roots))
		for _, root := range st.Roots {
			st.registerNode(root)
			out = append(out, fileTreeNodeToItem(root, true))
		}
		return out
	}

	childrenFn := func(it fileTreeItem) []fileTreeItem {
		if it.Kind != FlatFileNode || !it.IsDir {
			return nil
		}
		n := st.nodeForPath(it.Path)
		if n == nil {
			return []fileTreeItem{}
		}
		if expanded.PeekHas(it.Key) {
			if !n.Loaded && !n.Loading {
				scheduleLoad(n, false)
			}
			if n.Loading && len(n.Children) == 0 {
				return []fileTreeItem{{Key: "load:" + n.Path, Kind: flatFileLoading}}
			}
			if n.LoadErr != "" {
				return []fileTreeItem{{Key: "err:" + n.Path, Kind: flatFileErr, Text: n.LoadErr}}
			}
		} else if !n.Loaded {
			// 未展开且未加载的目录返回非 nil 空切片，保持 TreeBase 可展开语义且不触发多余磁盘读取。
			return []fileTreeItem{}
		}
		out := make([]fileTreeItem, 0, len(n.Children))
		for _, ch := range n.Children {
			st.registerNode(ch)
			out = append(out, fileTreeNodeToItem(ch, false))
		}
		return out
	}

	return fileTreeModel{
		roots:    rootsFn,
		children: childrenFn,
		expanded: expanded,
	}
}

func (a *view) buildFilesTreeList(tabID int, st *TabState, panelRev *ui.Signal[uint64]) {
	c := ui.Current()
	pal := theme.Reader()
	rowEls := map[string]ui.Element{}
	ctxMenu := overlay.NewPointMenuController[fileTreeCtxPayload]()
	model := a.bindFileTreeModel(c, st, panelRev, false)
	cursorSig := st.cursorSig()
	selectedSet := st.selectedSet()
	dragHoverSig := st.dragHoverDirSig()

	// 视图局部 Memo（严禁挂在 TabState 上）：仅当工作区根或对应目录 GitStatusRevFor 变更时重算文件与祖先目录脏态着色。
	rootsMemo := ui.NewMemoFunc(func() []string {
		_ = panelRev.Get()
		return st.AllRoots()
	}, slices.Equal)
	gitDecorMemo := ui.NewMemoFunc(func() fileGitDecorations {
		return a.collectGitDecorations(rootsMemo.Get())
	}, equalFileGitDecorations)

	rowsLive := func() []FlatFileRow {
		rows, _ := collectFlatTreeRows(st, locales.In(""), false)
		return rows
	}

	scrollSt := kit.EnsureScroll(&st.TreeScroll)
	treeWrap := ui.Box().Key(fmt.Sprintf("files-tree-wrap-%d", tabID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
	)
	a.bindFileTreeShortcuts(st, treeWrap)

	var treeEl *ui.TreeElement[fileTreeItem, string]
	treeWrap.Children(func() {
		treeEl = ui.TreeBase(
			model.roots,
			func(it fileTreeItem) string { return it.Key },
			model.children,
			func(it fileTreeItem, r ui.TreeRow) {
				depth := r.Depth()
				switch it.Kind {
				case flatFileLoading:
					ui.Text(locales.CommonLoading).Style(
						s.FontSize(11.5), s.Padding(2, 8, 2, 26+14*float32(depth)),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
					return
				case flatFileErr:
					ui.Text(it.Text).Style(
						s.FontSize(11.5), s.Padding(2, 8, 2, 26+14*float32(depth)),
						s.TextColor(s.Palette.Danger),
					)
					return
				}
				nodePath := it.Path
				ui.DynamicOn(func() bool {
					_ = panelRev.Get()
					return st.RenamingPath == nodePath
				}, func(renaming bool) {
					if renaming {
						a.buildFileTreeInlineRenameRow(st, it, depth)
						return
					}
					focusTree := func() {
						if treeEl != nil && treeEl.Valid() {
							treeEl.Focus()
						}
					}
					a.buildFileTreeNodeRow(st, rowsLive, rowEls, it, r, focusTree, dragHoverSig, gitDecorMemo, pal, ctxMenu)
				})
			},
		)
		treeEl.Expanded(model.expanded).
			Select(cursorSig).
			SelectMany(selectedSet).
			RowLabel(func(it fileTreeItem) string { return it.Name }).
			OnActivate(func(it fileTreeItem) {
				if st.RenamingPath != "" || it.Kind != FlatFileNode {
					return
				}
				if it.IsDir {
					if curNode := st.nodeForPath(it.Path); curNode != nil {
						a.setFileTreeDirOpen(st, curNode, !st.isDirExpanded(curNode.Path))
					}
					return
				}
				if a.host.OpenFilePreview != nil {
					a.host.OpenFilePreview(it.Path)
				}
			})
		treeEl.SelectionColor(s.Transparent)
		treeEl.Key(fmt.Sprintf("files-tree-list-%d", tabID))
		treeEl.Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(6, 6, 12, 6), s.Gap(1))
		treeEl.TrackScroll(scrollSt).Scrollbars(false)
		ui.OnCleanup(func() {
			cancelDragHoverTimer(st)
		})
		layout.AttachNativeListPhysics(fmt.Sprintf("files-tree-list-%d", tabID), treeWrap, treeEl.Element, scrollSt, layout.NativeScrollOptions{
			TopInset:    4,
			BottomInset: func() float32 { return 4 },
		})
		a.mountFileTreeContextMenu(fmt.Sprintf("files-tree-ctx-%d", tabID), st, ctxMenu)
	})
}

func (a *view) buildFileTreeInlineRenameRow(st *TabState, it fileTreeItem, depth int) {
	draftSig := ui.NewSignal(st.RenameDraft)
	ui.Row().Key("ftree-rename-"+it.Path).Style(
		s.Width(s.Fill), s.Height(28), s.Padding(0, 6, 0, 8+14*float32(depth)), s.Align(s.Center),
	).Children(func() {
		box, _ := form.TextField(form.TextFieldSpec{
			InputKey:  "ftree-rename-in",
			Value:     draftSig,
			Ref:       &st.RenameInput,
			Label:     locales.FilesRenameLabel,
			Height:    24,
			FontSize:  12.5,
			AutoFocus: true,
			OnChange:  func(v string) { st.RenameDraft = v },
			OnTextKey: func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEnter {
					st.RenameDraft = k.Text()
					a.commitFilesRename(st)
					return true
				}
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					st.RenamingPath = ""
					st.RenameDraft = ""
					a.notifyPanel()
					return true
				}
				// 重命名编辑期间吸收上下方向键，避免冒泡到 TreeBase 误切选中行。
				if k.Mods == 0 && (k.Key == ui.KeyUp || k.Key == ui.KeyDown) {
					return true
				}
				return false
			},
		})
		box.Style(s.Grow(1), s.MinWidth(0))
	})
}

func (a *view) buildFileTreeNodeRow(
	st *TabState,
	rowsFn func() []FlatFileRow,
	rowEls map[string]ui.Element,
	it fileTreeItem,
	tr ui.TreeRow,
	focusTree func(),
	dragHoverSig *ui.Signal[string],
	gitDecor ui.Reader[fileGitDecorations],
	pal ui.Reader[theme.Palette],
	ctxMenu *overlay.PointMenuController[fileTreeCtxPayload],
) {
	c := ui.Current()
	nodePath := it.Path
	depth := tr.Depth()
	multiRoot := len(st.Roots) > 1
	h := float32(26)
	if multiRoot && it.IsRoot {
		h = 28
	}
	hoveredSig := ui.NewSignal(false)
	var dragSuppressed bool

	row := action.RowSurface(primitive.ClickableBoxSpec{
		Key:     "ftree-" + nodePath,
		Label:   func() string { return it.Name },
		Tone:    primitive.ToneBare,
		Height:  h,
		Padding: s.Padding(0, 6, 0, 8+14*float32(depth)),
		OnHover: hoveredSig.Set,
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				cur := pal.Get()
				hov := hoveredSig.Get()
				selected := tr.Selected()
				dropTarget := dragHoverSig.Get() == nodePath
				bg := s.Transparent
				if dropTarget {
					bg = cur.Accent.Alpha(0.14)
				} else if selected {
					bg = cur.CardHover
				} else if multiRoot && it.IsRoot {
					bg = cur.Card.Alpha(0.75)
				} else if hov {
					bg = cur.CardHover.Alpha(0.65)
				}
				return s.Of(
					s.Radius(cur.RSM),
					s.Background(bg),
					s.FocusVisible(s.Background(cur.CardHover.Alpha(0.65))),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		OnClick: func() {
			if dragSuppressed {
				dragSuppressed = false
				return
			}
			rows := rowsFn()
			idx := findFlatRowIndex(rows, nodePath)
			if idx < 0 {
				return
			}
			mods := c.Modifiers()
			a.selectFileTreeNode(st, rows, idx, mods)
			if mods&(ui.Cmd|ui.Ctrl|ui.Shift) == 0 {
				curNode := st.nodeForPath(nodePath)
				if it.IsDir && curNode != nil {
					a.setFileTreeDirOpen(st, curNode, !st.isDirExpanded(curNode.Path))
				} else if !it.IsDir && a.host.OpenFilePreview != nil {
					a.host.OpenFilePreview(nodePath)
				}
			}
			// 点击行后将键盘焦点归位到单停点 TreeBase，避免随后方向键换项按 Enter 误触发旧行按钮。
			if focusTree != nil {
				focusTree()
			}
		},
		Children: func(primitive.InteractiveState) {
			a.buildFileTreeNodeRowContent(c, it, tr, nodePath, multiRoot, hoveredSig, gitDecor, pal)
		},
	})

	row.TabStop(false)
	rowEls[nodePath] = row
	ui.OnCleanup(func() {
		if cur, ok := rowEls[nodePath]; ok && cur == row {
			delete(rowEls, nodePath)
		}
	})

	a.attachFileTreeContextMenu(ctxMenu, st, nodePath, it.IsDir, it.IsRoot, row)
	a.bindFileTreeRowDrag(st, rowEls, nodePath, it.IsRoot, row, &dragSuppressed)
}

func (a *view) buildFileTreeNodeRowContent(
	c *ui.Context,
	it fileTreeItem,
	tr ui.TreeRow,
	nodePath string,
	multiRoot bool,
	hoveredSig *ui.Signal[bool],
	gitDecor ui.Reader[fileGitDecorations],
	pal ui.Reader[theme.Palette],
) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Align(s.Center)).Children(func() {
		if it.IsDir {
			anim.RotatingChevron(tr.Expanded, 11, theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint }), 0, false).Style(
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.GroupHover(s.TextColor(cur.InkMuted)), theme.HoverAttr(cur.Animating))
				}),
			)
			ui.Icon(func() *ui.SVG {
				return icons.FileLookFor(it.Name, true, tr.Expanded()).Icon
			}).Style(
				s.Width(13.5), s.Height(13.5), s.NoShrink(true),
				s.TextColor(func() s.Color {
					cur := pal.Get()
					col := icons.FileLookFor(it.Name, true, tr.Expanded()).Color(cur.DarkMix)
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
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					col := look.Color(cur.DarkMix)
					if it.Ignored {
						return col.Alpha(0.5)
					}
					return col
				})),
			)
		}
		isDot := strings.HasPrefix(it.Name, ".")
		nameAttrs := []s.Attr{
			s.FontSize(12.5), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			s.TextColor(func() s.Color {
				cur := pal.Get()
				if it.Ignored {
					return cur.InkFaint
				}
				if col, ok := fileGitStatusColor(cur, gitDecor.Get().statusFor(nodePath)); ok {
					return col
				}
				if isDot {
					return cur.InkMuted
				}
				return cur.Ink
			}),
		}
		if multiRoot && it.IsRoot {
			nameAttrs = append(nameAttrs, s.FontWeight(theme.WeightSemibold))
		}
		ui.Text(it.Name).Style(nameAttrs...)

		if multiRoot && it.IsRoot {
			ui.Show(func() bool { return !hoveredSig.Get() }, func() {
				ui.Text(display.ShortPath(nodePath, 0)).Style(
					s.FontSize(10.5), s.SingleLine(true), s.Shrink(1),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
		} else if !it.Ignored {
			ui.Show(func() bool {
				return !hoveredSig.Get() && gitDecor.Get().statusFor(nodePath) != fileGitClean
			}, func() {
				if it.IsDir {
					ui.Box().Style(
						s.Width(5), s.Height(5), s.NoShrink(true), s.Radius(999),
						s.Background(func() s.Color {
							cur := pal.Get()
							if col, ok := fileGitStatusColor(cur, gitDecor.Get().statusFor(nodePath)); ok {
								return col
							}
							return cur.InkFaint
						}),
					)
					return
				}
				ui.Text(func() string {
					return fileGitStatusBadge(gitDecor.Get().statusFor(nodePath))
				}).Style(
					s.FontSize(10.5), s.FontWeight(theme.WeightSemibold), s.NoShrink(true),
					s.TextColor(func() s.Color {
						cur := pal.Get()
						if col, ok := fileGitStatusColor(cur, gitDecor.Get().statusFor(nodePath)); ok {
							return col
						}
						return cur.InkMuted
					}),
				)
			})
		}
		ui.Show(hoveredSig, func() {
			kit.MiniActionButton("ft-cp-"+nodePath, icons.Copy, locales.SettingsModelsCopyPath, func() {
				c.WriteClipboard(nodePath)
				a.app.PushToast(ui.Toast{Title: locales.SettingsModelsCopiedPathToast(), Type: "success"})
			})
			kit.MiniActionButton("ft-rev-"+nodePath, icons.ExternalLink, locales.SettingsRevealInFinder, func() {
				mygo.Shell.ShowItemInFolder(nodePath)
			})
		})
	})
}
