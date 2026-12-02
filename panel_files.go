// panel_files.go 管理文件面板树节点状态、文件系统监听与异步目录加载。
package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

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
	searchCancel    context.CancelFunc
	searchTimer     *time.Timer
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
	st.stopSearch()
}

func (st *filesPanelState) stopSearch() {
	if st.searchTimer != nil {
		st.searchTimer.Stop()
		st.searchTimer = nil
	}
	if st.searchCancel != nil {
		st.searchCancel()
		st.searchCancel = nil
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
	loadCancel  context.CancelFunc
	targetLine  int
	scrollState ui.ScrollState
	// md 按预览标签页持久保留 Markdown 选项与图片缓存，避免每帧新建触发重复读盘重绘死循环。
	md markdown.Options
}

func (st *previewPanelState) stopLoad() {
	if st != nil && st.loadCancel != nil {
		st.loadCancel()
		st.loadCancel = nil
	}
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
			a.notifyPopoutWindows()
		})
	}()
}
