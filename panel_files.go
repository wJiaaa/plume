package main

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/markdown"
)

// panel_files.go 实现右侧面板的「项目文件」文件树与「文件预览」标签页：
// - 文件树：使用 MyGo 原生 ui.TreeBase 键盘导航与 mygo.WatchFiles 实时目录监听，目录读取和搜索全部在后台线程完成。
// - 文件预览：代码/文本直接交给 MyGo editor.View（只读高亮 + 行号 + ⌘F 查找），Markdown 支持渲染/源码切换，
//   图片用 ui.Image 展示，PDF 在 macOS 上用系统 sips 预览首页并提供默认应用直开。

const maxPreviewFileBytes = 4 * 1024 * 1024 // 4 MiB 超过走二进制/大文件提示卡

type fileTreeNode struct {
	name     string
	path     string
	isDir    bool
	open     bool
	loaded   bool
	loading  bool
	loadErr  string
	children []*fileTreeNode
}

type fileSearchHit struct {
	rel  string
	path string
}

type filesPanelState struct {
	rootPath        string
	extraRoots      []string
	roots           []*fileTreeNode
	selectedPath    string
	query           string
	prevQuery       string
	searchHits      []fileSearchHit
	searching       bool
	searchGen       int
	treeListState   ui.ListState
	searchListState ui.ListState
	treeScroll      ui.ScrollState

	creatingFile bool
	newFileDraft string
	newFileInput ui.Handle

	watchCancel context.CancelFunc
	watchGen    int
}

func (st *filesPanelState) stopWatchers() {
	st.watchGen++
	if st.watchCancel != nil {
		st.watchCancel()
		st.watchCancel = nil
	}
}

func (st *filesPanelState) allRoots() []string {
	var out []string
	if st.rootPath != "" {
		out = append(out, filepath.Clean(st.rootPath))
	}
	for _, r := range st.extraRoots {
		c := filepath.Clean(r)
		if c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

type previewMode int

const (
	previewLoading previewMode = iota
	previewCode
	previewMarkdown
	previewImage
	previewPDF
	previewBinary
	previewError
)

type previewPanelState struct {
	path        string
	relPath     string
	mode        previewMode
	showSource  bool // Markdown 预览模式下切换渲染/源码
	wrap        bool
	sizeBytes   int64
	text        string
	ed          *editor.State
	bitmap      *ui.Bitmap
	imgW, imgH  int
	errText     string
	loadGen     int
	targetLine  int
	scrollState ui.ScrollState
}

// openFilesPanel 打开或聚焦当前工作区的「项目文件」标签页。
func (a *app) openFilesPanel(c *ui.Context) {
	cwd := a.currentSessionCWD()
	var extra []string
	if proj := a.currentProject(); proj != nil {
		extra = proj.ExtraFolders()
	}
	a.openFilesPanelFor(c, cwd, extra)
}

func (a *app) openFilesPanelFor(c *ui.Context, cwd string, extra []string) {
	a.closePanelAddMenu()
	a.panelOpen = true
	if existing := a.findPanelTabByKind(panelFiles); existing != nil {
		a.dropActiveStartTab()
		a.activePanelTabID = existing.id
		if existing.files == nil {
			existing.files = &filesPanelState{}
		}
		a.rebindFilesPanel(existing.files, cwd, extra, false)
		a.syncCurrentSessionPanelPersistence()
		if c != nil {
			c.Invalidate()
		}
		return
	}
	a.nextPanelTabID++
	st := &filesPanelState{}
	tab := &panelTab{
		id:    a.nextPanelTabID,
		kind:  panelFiles,
		files: st,
	}
	a.insertPanelTab(tab)
	a.rebindFilesPanel(st, cwd, extra, true)
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) rebindFilesPanel(st *filesPanelState, cwd string, extra []string, force bool) {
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
	same := st.rootPath == cleanCWD && slices.Equal(st.extraRoots, cleanExtra)
	if same && !force && len(st.roots) > 0 {
		return
	}

	// 保留已展开目录的展开态，避免刷新或新增文件后树全部折回。
	openPaths := map[string]bool{}
	var collectOpen func(nodes []*fileTreeNode)
	collectOpen = func(nodes []*fileTreeNode) {
		for _, n := range nodes {
			if n.isDir && n.open {
				openPaths[n.path] = true
			}
			if len(n.children) > 0 {
				collectOpen(n.children)
			}
		}
	}
	collectOpen(st.roots)

	st.rootPath = cleanCWD
	st.extraRoots = cleanExtra
	st.roots = nil
	for _, r := range st.allRoots() {
		node := &fileTreeNode{
			name:  filepath.Base(r),
			path:  r,
			isDir: true,
			open:  true,
		}
		st.roots = append(st.roots, node)
		a.loadFileTreeDir(st, node, openPaths)
	}
	if !same {
		a.startFilesWatchers(st)
	}
	if strings.TrimSpace(st.query) != "" {
		a.runFilesSearch(st)
	}
}

func (a *app) startFilesWatchers(st *filesPanelState) {
	st.stopWatchers()
	roots := st.allRoots()
	if len(roots) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.watchCancel = cancel
	st.watchGen++
	gen := st.watchGen
	update := a.update

	for _, root := range roots {
		rootDir := root
		go func() {
			watcher, err := mygo.WatchFiles(ctx, rootDir, mygo.FileWatchOptions{Recursive: true})
			if err != nil {
				return
			}
			defer watcher.Close()
			var debounce *time.Timer
			trigger := func() {
				if debounce != nil {
					debounce.Stop()
				}
				debounce = time.AfterFunc(250*time.Millisecond, func() {
					update(func() {
						if st.watchGen != gen {
							return
						}
						a.refreshFilesPanel(st)
						if a.gitStatusPath != "" {
							a.refreshGitStatusFor(a.gitStatusPath, true)
						}
					})
				})
			}
			for {
				events, err := watcher.Next(ctx)
				if err != nil {
					if debounce != nil {
						debounce.Stop()
					}
					return
				}
				relevant := false
				for _, ev := range events {
					if !shouldIgnoreWatchPath(ev.Path) {
						relevant = true
						break
					}
				}
				if relevant {
					trigger()
				}
			}
		}()
	}
}

func shouldIgnoreWatchPath(rel string) bool {
	if rel == "" {
		return true
	}
	slash := filepath.ToSlash(rel)
	parts := strings.Split(slash, "/")
	for _, seg := range parts {
		switch seg {
		case ".git", "node_modules", ".DS_Store", "__pycache__":
			return true
		}
	}
	return false
}

func (a *app) refreshFilesPanel(st *filesPanelState) {
	if st == nil {
		return
	}
	openPaths := map[string]bool{}
	var collect func(nodes []*fileTreeNode)
	collect = func(nodes []*fileTreeNode) {
		for _, n := range nodes {
			if n.isDir && n.open {
				openPaths[n.path] = true
			}
			if len(n.children) > 0 {
				collect(n.children)
			}
		}
	}
	collect(st.roots)
	for _, root := range st.roots {
		a.loadFileTreeDir(st, root, openPaths)
	}
	if strings.TrimSpace(st.query) != "" {
		a.runFilesSearch(st)
	}
}

func (a *app) loadFileTreeDir(st *filesPanelState, node *fileTreeNode, openPaths map[string]bool) {
	if node == nil || !node.isDir {
		return
	}
	node.loading = true
	node.loadErr = ""
	dirPath := node.path
	update := a.update
	go func() {
		entries, err := os.ReadDir(dirPath)
		var kids []*fileTreeNode
		if err == nil {
			for _, ent := range entries {
				name := ent.Name()
				if name == ".DS_Store" || name == ".git" {
					continue
				}
				full := filepath.Join(dirPath, name)
				isDir := ent.IsDir()
				if !isDir && ent.Type()&os.ModeSymlink != 0 {
					if info, statErr := os.Stat(full); statErr == nil && info.IsDir() {
						isDir = true
					}
				}
				child := &fileTreeNode{
					name:  name,
					path:  full,
					isDir: isDir,
					open:  openPaths != nil && openPaths[full],
				}
				kids = append(kids, child)
			}
			sort.Slice(kids, func(i, j int) bool {
				if kids[i].isDir != kids[j].isDir {
					return kids[i].isDir
				}
				return strings.ToLower(kids[i].name) < strings.ToLower(kids[j].name)
			})
		}
		update(func() {
			node.loading = false
			node.loaded = true
			if err != nil {
				node.loadErr = err.Error()
				return
			}
			node.children = kids
			if openPaths != nil {
				for _, child := range kids {
					if child.isDir && child.open {
						a.loadFileTreeDir(st, child, openPaths)
					}
				}
			}
		})
	}()
}

func (a *app) runFilesSearch(st *filesPanelState) {
	q := strings.ToLower(strings.TrimSpace(st.query))
	st.searchGen++
	gen := st.searchGen
	if q == "" {
		st.searching = false
		st.searchHits = nil
		return
	}
	roots := st.allRoots()
	if len(roots) == 0 {
		st.searching = false
		st.searchHits = nil
		return
	}
	st.searching = true
	update := a.update
	go func() {
		const maxHits = 200
		var hits []fileSearchHit
		multiRoot := len(roots) > 1
		for _, root := range roots {
			base := filepath.Base(root)
			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if len(hits) >= maxHits {
					return fs.SkipAll
				}
				name := d.Name()
				if d.IsDir() {
					switch name {
					case ".git", "node_modules", "dist", "build", ".next", "__pycache__", ".venv", "vendor":
						if p != root {
							return filepath.SkipDir
						}
					}
					return nil
				}
				if name == ".DS_Store" {
					return nil
				}
				rel, err := filepath.Rel(root, p)
				if err != nil {
					rel = name
				}
				display := filepath.ToSlash(rel)
				if multiRoot {
					display = base + "/" + display
				}
				if strings.Contains(strings.ToLower(display), q) {
					hits = append(hits, fileSearchHit{rel: display, path: p})
				}
				return nil
			})
		}
		update(func() {
			if st.searchGen != gen {
				return
			}
			st.searching = false
			st.searchHits = hits
		})
	}()
}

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
		a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
		return
	}
	if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
		a.pushToast(ui.Toast{Title: locales.FilesCreateDirFailedToast(err.Error()), Type: "error"})
		return
	}
	if _, err := os.Stat(cleanTarget); err == nil {
		a.pushToast(ui.Toast{Title: locales.FilesAlreadyExistsToast()})
		st.creatingFile = false
		st.newFileDraft = ""
		a.openFilePreview(c, cleanTarget)
		return
	}
	if err := os.WriteFile(cleanTarget, nil, 0o644); err != nil {
		a.pushToast(ui.Toast{Title: locales.FilesCreateFailedToast(err.Error()), Type: "error"})
		return
	}
	st.creatingFile = false
	st.newFileDraft = ""
	a.refreshFilesPanel(st)
	a.openFilePreview(c, cleanTarget)
}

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
				row.Background(bg).Transition(motion.HoverColors()).Children(func() {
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
			row.Background(bg).Transition(motion.HoverColors())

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

// openFilePreview 打开或复用指定路径的「文件预览」标签页。
func (a *app) openFilePreview(c *ui.Context, filePath string) {
	a.openFilePreviewAtLine(c, filePath, 0)
}

// openFilePreviewAtLine 打开或复用文件预览标签页，并在 line > 0 时选中并滚动到目标行。
func (a *app) openFilePreviewAtLine(c *ui.Context, filePath string, line int) {
	if strings.TrimSpace(filePath) == "" {
		return
	}
	clean := filepath.Clean(filePath)
	a.closePanelAddMenu()
	a.panelOpen = true
	for _, tab := range a.panelTabs {
		if tab.kind == panelPreview && tab.preview != nil && filepath.Clean(tab.preview.path) == clean {
			a.dropActiveStartTab()
			a.activePanelTabID = tab.id
			tab.preview.targetLine = line
			if line > 0 && tab.preview.mode == previewMarkdown {
				tab.preview.showSource = true
			}
			if tab.preview.ed != nil && line > 0 {
				jumpEditorToLine(tab.preview.ed, tab.preview.text, line)
				tab.preview.targetLine = 0
			} else {
				a.loadFilePreview(tab.preview)
			}
			a.syncCurrentSessionPanelPersistence()
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	rel := shortenHomePath(clean)
	if cwd := a.currentSessionCWD(); cwd != "" {
		if r, err := filepath.Rel(cwd, clean); err == nil && !strings.HasPrefix(r, "..") {
			rel = filepath.ToSlash(r)
		}
	}
	a.nextPanelTabID++
	st := &previewPanelState{
		path:       clean,
		relPath:    rel,
		mode:       previewLoading,
		wrap:       true,
		targetLine: line,
		showSource: line > 0,
	}
	tab := &panelTab{
		id:      a.nextPanelTabID,
		kind:    panelPreview,
		preview: st,
	}
	a.insertPanelTab(tab)
	a.loadFilePreview(st)
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		c.Invalidate()
	}
}

func jumpEditorToLine(ed *editor.State, text string, line int) {
	if ed == nil || line <= 0 {
		return
	}
	cur := 1
	start := 0
	for i := 0; i < len(text) && cur < line; i++ {
		if text[i] == '\n' {
			cur++
			start = i + 1
		}
	}
	end := start
	for end < len(text) && text[end] != '\n' {
		end++
	}
	ed.Select(start, end)
}

// focusPreviewPanel 聚焦最近打开的文件预览标签（⌥⌘P）。
func (a *app) focusPreviewPanel(c *ui.Context) {
	a.closePanelAddMenu()
	for i := len(a.panelTabs) - 1; i >= 0; i-- {
		if a.panelTabs[i].kind == panelPreview {
			target := a.panelTabs[i]
			a.dropActiveStartTab()
			a.panelOpen = true
			a.activePanelTabID = target.id
			if c != nil {
				c.Invalidate()
			}
			return
		}
	}
	a.openFilesPanel(c)
}

func (a *app) loadFilePreview(st *previewPanelState) {
	if st == nil || st.path == "" {
		return
	}
	st.loadGen++
	gen := st.loadGen
	st.mode = previewLoading
	st.errText = ""
	filePath := st.path
	update := a.update

	go func() {
		info, err := os.Stat(filePath)
		if err != nil {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.mode = previewError
				st.errText = err.Error()
			})
			return
		}
		if info.IsDir() {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.mode = previewError
				st.errText = locales.FilesIsDirectoryError()
			})
			return
		}
		size := info.Size()
		ext := strings.ToLower(filepath.Ext(filePath))

		// 图片预览
		if isPreviewImageExt(ext) {
			if size > 16*1024*1024 {
				update(func() {
					if st.loadGen != gen {
						return
					}
					st.sizeBytes = size
					st.mode = previewBinary
				})
				return
			}
			raw, readErr := os.ReadFile(filePath)
			var bmp *ui.Bitmap
			if readErr == nil {
				bmp, readErr = ui.DecodeBitmap(raw)
			}
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				if readErr != nil || bmp == nil {
					st.mode = previewBinary
					return
				}
				st.bitmap = bmp
				st.imgW, st.imgH = bmp.Size()
				st.mode = previewImage
			})
			return
		}

		// PDF 预览：macOS 下用系统 sips 渲染首页位图，失败或非 macOS 回落到 PDF 摘要卡。
		if ext == ".pdf" {
			var bmp *ui.Bitmap
			if runtime.GOOS == "darwin" {
				bmp = rasterizePDFFirstPage(filePath)
			}
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.bitmap = bmp
				if bmp != nil {
					st.imgW, st.imgH = bmp.Size()
				}
				st.mode = previewPDF
			})
			return
		}

		// 大文件直接给出二进制/摘要提示卡，避免撑爆内存。
		if size > maxPreviewFileBytes {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.mode = previewBinary
			})
			return
		}

		raw, readErr := os.ReadFile(filePath)
		if readErr != nil {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.mode = previewError
				st.errText = readErr.Error()
			})
			return
		}

		if bytes.IndexByte(raw[:min(len(raw), 8192)], 0) >= 0 || !utf8.Valid(raw) {
			update(func() {
				if st.loadGen != gen {
					return
				}
				st.sizeBytes = size
				st.mode = previewBinary
			})
			return
		}

		text := string(raw)
		buf := editor.NewBuffer(text)
		if lang := editor.LanguageFor(filepath.Base(filePath)); lang != nil {
			buf.SetLanguage(lang)
		}
		isMD := ext == ".md" || ext == ".markdown" || ext == ".mdx"

		update(func() {
			if st.loadGen != gen {
				return
			}
			st.sizeBytes = size
			st.text = text
			st.ed = &editor.State{
				Buffer:          buf,
				ReadOnly:        true,
				SoftWrap:        st.wrap,
				NoScrollPastEnd: true,
			}
			if st.targetLine > 0 {
				jumpEditorToLine(st.ed, text, st.targetLine)
				st.targetLine = 0
			}
			if isMD {
				st.mode = previewMarkdown
			} else {
				st.mode = previewCode
			}
		})
	}()
}

func rasterizePDFFirstPage(pdfPath string) *ui.Bitmap {
	tmpDir, err := os.MkdirTemp("", "plume-pdf-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmpDir)
	outPNG := filepath.Join(tmpDir, "page1.png")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sips", "-s", "format", "png", "-Z", "1400", pdfPath, "--out", outPNG)
	if err := cmd.Run(); err != nil {
		return nil
	}
	raw, err := os.ReadFile(outPNG)
	if err != nil {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	return bmp
}

// buildPreviewPane 渲染右侧「文件预览」标签页。
func (a *app) buildPreviewPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	st := tab.preview
	if st == nil {
		return
	}
	ui.Column(c.Key(fmt.Sprintf("preview-pane-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		// 预览头部信息条
		ui.Row(c.Key(fmt.Sprintf("preview-hdr-%d", tab.id))).Shrink(0).FillWidth().Height(36).Padding(0, 10).Gap(6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
			ui.Text(c, st.relPath).FontSize(12).TextColor(p.inkMuted).Tooltip(st.path).SingleLine().Grow(1).MinWidth(0)
			if st.sizeBytes > 0 {
				ui.Text(c, formatByteSize(st.sizeBytes)).FontSize(11).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
			}
			if st.mode == previewMarkdown {
				toggleLabel, toggleIcon := m.PreviewMarkdownSource(), iconCode
				if st.showSource {
					toggleLabel, toggleIcon = m.PreviewMarkdownRendered(), iconEye
				}
				a.panelHeaderIconButton(c, fmt.Sprintf("prev-md-mode-%d", tab.id), m.PreviewMarkdownToggleLabel(toggleLabel), m.PreviewMarkdownToggleTooltip(toggleLabel), toggleIcon, p, func() {
					st.showSource = !st.showSource
				})
			}
			if st.mode == previewCode || (st.mode == previewMarkdown && st.showSource) {
				a.panelHeaderIconButton(c, fmt.Sprintf("prev-wrap-%d", tab.id), m.PreviewWrapLabel(), m.PreviewWrapTooltip(), iconWrapText, p, func() {
					st.wrap = !st.wrap
					if st.ed != nil {
						st.ed.SoftWrap = st.wrap
					}
				})
			}
			a.panelHeaderIconButton(c, fmt.Sprintf("prev-open-%d", tab.id), m.PreviewOpenDefault(), m.PreviewOpenDefault(), iconExternalLink, p, func() {
				mygo.Shell.OpenPath(st.path)
			})
			a.panelHeaderIconButton(c, fmt.Sprintf("prev-reload-%d", tab.id), m.PreviewReloadLabel(), m.PreviewReloadTooltip(), iconRefreshCw, p, func() {
				a.loadFilePreview(st)
			})
		})

		// 主体渲染区
		switch st.mode {
		case previewLoading:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
				ui.Text(c, m.PreviewLoading()).FontSize(13).TextColor(p.inkFaint)
			})
		case previewError:
			panelPlaceholder(c, p, placeholderSpec{
				key:       fmt.Sprintf("prev-err-%d", tab.id),
				icon:      iconTriangleAlert,
				iconSize:  24,
				iconColor: p.danger,
				title:     m.PreviewOpenFailedTitle(),
				subtitle:  st.errText,
				actions: func() {
					a.panelActionButton(c, fmt.Sprintf("prev-err-retry-%d", tab.id), m.CommonRetry(), p, func() { a.loadFilePreview(st) })
				},
			})
		case previewCode:
			if st.ed != nil {
				st.ed.Theme = a.plumeEditorTheme(p, p.shell)
				st.ed.Font = ui.Font{Size: a.prefs.codeFontSizeValue()}
				st.ed.SoftWrap = st.wrap
				editor.View(c.Key(fmt.Sprintf("prev-ed-%d-%d", tab.id, st.loadGen)), st.ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
			}
		case previewMarkdown:
			if st.showSource && st.ed != nil {
				st.ed.Theme = a.plumeEditorTheme(p, p.shell)
				st.ed.Font = ui.Font{Size: a.prefs.codeFontSizeValue()}
				st.ed.SoftWrap = st.wrap
				editor.View(c.Key(fmt.Sprintf("prev-md-ed-%d-%d", tab.id, st.loadGen)), st.ed).
					Grow(1).MinHeight(0).FillWidth().Bind(&tab.handle)
			} else {
				a.md.Theme = a.replyMarkdownTheme(p)
				a.md.WrapCode = true
				a.md.ShareSelection = true
				a.md.Reveal = nil
				ui.Scroll(c.Key(fmt.Sprintf("prev-md-scroll-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().
					TrackScroll(&st.scrollState).Children(func() {
					ui.Box(c).FillWidth().Padding(16, 20, 32, 20).Children(func() {
						markdown.View(c.Key(fmt.Sprintf("prev-md-view-%d-%d", tab.id, st.loadGen)), st.text, &a.md)
					})
				})
			}
		case previewImage:
			ui.Column(c).Grow(1).MinHeight(0).FillWidth().Center().Padding(16).Gap(8).Children(func() {
				if st.bitmap != nil {
					ui.Box(c).Grow(1).MinHeight(0).FillWidth().Center().Children(func() {
						ui.Image(c, st.bitmap).MaxWidthPercent(100).MaxHeightPercent(100).Fit(ui.Contain)
					})
					if st.imgW > 0 && st.imgH > 0 {
						ui.Text(c, fmt.Sprintf("%d × %d", st.imgW, st.imgH)).FontSize(11.5).TextColor(p.inkFaint).FontFeatures("tnum")
					}
				}
			})
		case previewPDF:
			ui.Scroll(c.Key(fmt.Sprintf("prev-pdf-scroll-%d", tab.id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16).Gap(12).Children(func() {
					if st.bitmap != nil {
						ui.Box(c).FillWidth().Radius(p.rBtn).Border(1, p.lineSoft).Background(p.card).Padding(8).Center().Children(func() {
							ui.Image(c, st.bitmap).MaxWidthPercent(100).Fit(ui.Contain)
						})
						ui.Text(c, m.PreviewPdfFirstPageNote()).FontSize(12).TextColor(p.inkFaint)
					} else {
						ui.Icon(c, iconFileText).Size(32, 32).TextColor(p.inkFaint)
						ui.Text(c, filepath.Base(st.path)).FontSize(14).FontWeight(500).TextColor(p.ink)
						ui.Text(c, m.PreviewPdfMeta(formatByteSize(st.sizeBytes))).FontSize(12.5).TextColor(p.inkMuted)
					}
					ui.Row(c).Gap(8).Children(func() {
						a.panelActionButton(c, fmt.Sprintf("prev-pdf-open-%d", tab.id), m.PreviewOpenDefault(), p, func() {
							mygo.Shell.OpenPath(st.path)
						})
						a.panelActionButton(c, fmt.Sprintf("prev-pdf-show-%d", tab.id), m.SettingsRevealInFinder(), p, func() {
							mygo.Shell.ShowItemInFolder(st.path)
						})
					})
				})
			})
		default: // previewBinary
			panelPlaceholder(c, p, placeholderSpec{
				key:      fmt.Sprintf("prev-bin-%d", tab.id),
				icon:     iconFile,
				title:    filepath.Base(st.path),
				subtitle: m.PreviewBinarySubtitle(formatByteSize(st.sizeBytes)),
				actions: func() {
					ui.Row(c).Gap(8).Children(func() {
						a.panelActionButton(c, fmt.Sprintf("prev-bin-open-%d", tab.id), m.PreviewOpenDefault(), p, func() {
							mygo.Shell.OpenPath(st.path)
						})
						a.panelActionButton(c, fmt.Sprintf("prev-bin-show-%d", tab.id), m.SettingsRevealInFinder(), p, func() {
							mygo.Shell.ShowItemInFolder(st.path)
						})
					})
				},
			})
		}
	})
}

func isPreviewImageExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	default:
		return false
	}
}

func fileIconForName(name string) *ui.SVG {
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case isPreviewImageExt(ext):
		return iconImage
	case ext == ".md" || ext == ".markdown" || ext == ".txt" || ext == ".pdf":
		return iconFileText
	case editor.LanguageFor(filepath.Base(name)) != nil:
		return iconFileCode
	default:
		return iconFile
	}
}

func formatByteSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
