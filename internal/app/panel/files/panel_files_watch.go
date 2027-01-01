// panel_files_watch.go 管理文件面板 HintsOnly 文件系统监听、.gitignore 热重建、ErrWatchLimit 降级提示与受影响已展开目录定向重读。
package files

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
)

const (
	watchDebounceWindow = 150 * time.Millisecond
	watchMaxDelayWindow = 600 * time.Millisecond
)

type ignoreFileStamp struct {
	exists bool
	size   int64
	modNS  int64
}

func statIgnoreFileStamp(path string) ignoreFileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return ignoreFileStamp{}
	}
	return ignoreFileStamp{
		exists: true,
		size:   info.Size(),
		modNS:  info.ModTime().UnixNano(),
	}
}

func checkIgnoreFilesChanged(rootDir string, hintDirs []string, stamps map[string]ignoreFileStamp) bool {
	changed := false
	check := func(p string) {
		cur := statIgnoreFileStamp(p)
		prev, seen := stamps[p]
		if !seen {
			stamps[p] = cur
			if cur.exists {
				changed = true
			}
			return
		}
		if cur != prev {
			stamps[p] = cur
			changed = true
		}
	}
	for _, dir := range hintDirs {
		check(filepath.Join(dir, ".gitignore"))
		if dir == rootDir {
			check(filepath.Join(rootDir, ".git", "info", "exclude"))
		}
	}
	return changed
}

func (a *view) startFilesWatchers(st *TabState) {
	st.StopWatchers()
	st.WatchLimitHit = false
	roots := st.AllRoots()
	if len(roots) == 0 || a.app.RT == nil {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	ctx, cancel := context.WithCancel(kit.EnsureLifeCtx(&st.lifeCtx, &st.lifeCancel, a.app.RT.LifeContext()))
	st.watchCtx = ctx
	st.WatchCancel = cancel
	st.WatchGen++
	gen := st.WatchGen

	for _, root := range roots {
		rootDir := root
		go a.runRootFileWatcher(ctx, st, gen, rootDir, update)
	}
}

func (a *view) runRootFileWatcher(ctx context.Context, st *TabState, gen int, rootDir string, update func(func())) {
	// 在后台协程内加载嵌套 .gitignore，避免主线程同步读盘阻塞渲染；原子指针使热重建对 Ignore 回调即时生效。
	var matcherPtr atomic.Pointer[workspace.IgnoreMatcher]
	matcherPtr.Store(workspace.NewIgnoreMatcher(rootDir))
	ignoreStamps := map[string]ignoreFileStamp{
		filepath.Join(rootDir, ".gitignore"):              statIgnoreFileStamp(filepath.Join(rootDir, ".gitignore")),
		filepath.Join(rootDir, ".git", "info", "exclude"): statIgnoreFileStamp(filepath.Join(rootDir, ".git", "info", "exclude")),
	}
	watcher, err := mygo.WatchFiles(ctx, rootDir, mygo.FileWatchOptions{
		Recursive: true,
		HintsOnly: true,
		Debounce:  watchDebounceWindow,
		MaxDelay:  watchMaxDelayWindow,
		Ignore: func(relPath string, isDir bool) bool {
			return matcherPtr.Load().ShouldIgnore(relPath, isDir)
		},
	})
	if err != nil {
		a.handleWatchError(st, gen, rootDir, err, update)
		return
	}
	defer watcher.Close()

	for {
		events, err := watcher.Next(ctx)
		if err != nil {
			a.handleWatchError(st, gen, rootDir, err, update)
			return
		}
		hintDirs, fullRefresh, explicitIgnore := classifyWatchEvents(rootDir, events, matcherPtr.Load())
		if !fullRefresh && len(hintDirs) == 0 && !explicitIgnore {
			continue
		}
		var rebuiltGitMatcher *workspace.IgnoreMatcher
		if explicitIgnore || checkIgnoreFilesChanged(rootDir, hintDirs, ignoreStamps) {
			matcherPtr.Store(workspace.NewIgnoreMatcher(rootDir))
			rebuiltGitMatcher = workspace.NewGitIgnoreMatcher(rootDir)
			fullRefresh = true
		}
		dirs := hintDirs
		refreshAll := fullRefresh
		gm := rebuiltGitMatcher
		update(func() {
			a.onWatchedDirEvents(st, gen, rootDir, dirs, refreshAll, gm)
		})
	}
}

func (a *view) handleWatchError(st *TabState, gen int, rootDir string, err error, update func(func())) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) {
		return
	}
	if errors.Is(err, mygo.ErrWatchLimit) {
		log.Printf("panel/files: watch %s reached entry limit (%v); degrading to manual refresh", rootDir, err)
		update(func() {
			if st == nil || st.WatchGen != gen {
				return
			}
			st.WatchLimitHit = true
			a.notifyPanel()
		})
		return
	}
	log.Printf("panel/files: watch %s unavailable: %v", rootDir, err)
}

func classifyWatchEvents(rootDir string, events []mygo.FileEvent, matcher *workspace.IgnoreMatcher) (hintDirs []string, fullRefresh bool, explicitIgnore bool) {
	seen := map[string]bool{}
	for _, ev := range events {
		rel := filepath.ToSlash(strings.TrimSpace(ev.Path))
		if filepath.Base(rel) == ".gitignore" || strings.HasSuffix(rel, "/.git/info/exclude") {
			explicitIgnore = true
			fullRefresh = true
			continue
		}
		if rel == "" || rel == "." {
			fullRefresh = true
			if !seen[rootDir] {
				seen[rootDir] = true
				hintDirs = append(hintDirs, rootDir)
			}
			continue
		}
		abs := filepath.Join(rootDir, filepath.FromSlash(rel))
		isDir := ev.IsDir
		if !isDir {
			if info, err := os.Stat(abs); err == nil {
				isDir = info.IsDir()
			}
		}
		if matcher != nil && matcher.ShouldIgnore(rel, isDir) {
			continue
		}
		if !isDir {
			abs = filepath.Dir(abs)
		}
		clean := filepath.Clean(abs)
		if !seen[clean] {
			seen[clean] = true
			hintDirs = append(hintDirs, clean)
		}
	}
	return hintDirs, fullRefresh, explicitIgnore
}

func (a *view) onWatchedDirChanged(st *TabState, gen int, rootDir string) {
	a.onWatchedDirEvents(st, gen, rootDir, nil, true, nil)
}

func (a *view) onWatchedDirEvents(
	st *TabState,
	gen int,
	rootDir string,
	hintDirs []string,
	fullRefresh bool,
	rebuiltGitMatcher *workspace.IgnoreMatcher,
) {
	if st == nil || st.WatchGen != gen {
		return
	}
	if rebuiltGitMatcher != nil && strings.TrimSpace(rootDir) != "" {
		st.setGitIgnoreMatcher(rootDir, rebuiltGitMatcher)
	}
	if fullRefresh || len(hintDirs) == 0 {
		a.refreshFilesRoot(st, rootDir)
	} else {
		a.refreshExpandedHintDirs(st, hintDirs)
	}
	if a.host.RefreshGitStatusFor == nil {
		return
	}
	// 因为文件面板可能独立于当前激活会话绑定其他项目目录，所以只刷新被监听目录而非 CurrentSessionCWD。
	targetDir := strings.TrimSpace(rootDir)
	if targetDir == "" {
		targetDir = strings.TrimSpace(st.RootPath)
	}
	if targetDir != "" {
		a.host.RefreshGitStatusFor(targetDir, true)
	}
}

func (a *view) refreshFilesRoot(st *TabState, rootDir string) {
	if st == nil {
		return
	}
	trimmed := strings.TrimSpace(rootDir)
	if trimmed == "" {
		a.refreshFilesPanel(st)
		return
	}
	cleanRoot := filepath.Clean(trimmed)
	targetRoot := st.nodeForPath(cleanRoot)
	if targetRoot == nil {
		a.refreshFilesPanel(st)
		return
	}
	st.TreeGen++
	openPaths := st.expandedPathMap()
	for _, root := range st.Roots {
		clearStaleLoading(root, st.TreeGen)
	}
	a.loadFileTreeDir(st, targetRoot, openPaths)
	if strings.TrimSpace(st.Query) != "" {
		a.runFilesSearch(st)
	}
	a.notifyPanel()
}

func (a *view) refreshExpandedHintDirs(st *TabState, hintDirs []string) {
	if st == nil {
		return
	}
	openPaths := st.expandedPathMap()
	reloaded := map[string]bool{}
	anyLoaded := false
	for _, dir := range hintDirs {
		node := st.findNearestTrackedDir(dir)
		if node == nil || !node.IsDir {
			continue
		}
		if !openPaths[node.Path] && !isTreeRootNode(st, node) {
			continue
		}
		if reloaded[node.Path] {
			continue
		}
		reloaded[node.Path] = true
		if a.loadFileTreeDir(st, node, openPaths) {
			anyLoaded = true
		}
	}
	if strings.TrimSpace(st.Query) != "" {
		a.runFilesSearch(st)
	}
	if anyLoaded {
		a.notifyPanel()
	}
}

func (st *TabState) findNearestTrackedDir(dir string) *FileTreeNode {
	cur := filepath.Clean(dir)
	for cur != "" {
		if n := st.nodeForPath(cur); n != nil && n.IsDir {
			return n
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
	return nil
}

func isTreeRootNode(st *TabState, node *FileTreeNode) bool {
	for _, r := range st.Roots {
		if r == node {
			return true
		}
	}
	return false
}
