// panel_files.go 管理文件面板打开、目录树工作区绑定、异步目录加载（含 .gitignore 标记）与按需同脉 scratch 边界解析。
package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
)

const scratchLineageDBTimeout = 2 * time.Second

func (a *view) openFilesPanel() {
	cwd := a.app.PanelSessionCWD()
	var extra []string
	if proj := a.app.PanelProject(); proj != nil {
		extra = proj.ExtraFolders()
	}
	a.openFilesPanelFor(cwd, extra)
}

func (a *view) openFilesPanelFor(cwd string, extra []string) {
	a.closePanelAddMenu()
	if a.host.OpenFilesTab == nil {
		return
	}
	if _, ok := a.host.OpenFilesTab(func(ref statewf.PanelTabRef, _ bool) error {
		st, created := a.host.ensureTab(ref)
		if owner := ref.Owner.Normalized(); owner != (statewf.PanelOwnerKey{}) {
			st.Owner = owner
		}
		st.Visible = true
		st.WatchPaused = false
		a.rebindFilesPanel(st, cwd, extra, created)
		return nil
	}); !ok {
		a.notifyPanel()
		return
	}
	a.notifyPanel()
}

func (a *view) rebindFilesPanel(st *TabState, cwd string, extra []string, force bool) {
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
	same := st.RootPath == cleanCWD && slices.Equal(st.ExtraRoots, cleanExtra)
	if same && !force && len(st.Roots) > 0 {
		return
	}

	// 同工作区刷新保留已展开目录的展开态；切换工作区时仅保留新根节点展开并彻底清理旧项目交互状态。
	var openPaths map[string]bool
	if same {
		openPaths = st.expandedPathMap()
	} else {
		openPaths = map[string]bool{}
		st.SetSelectedPath("")
		st.SearchScope = ""
		st.CreatingFile = false
		st.CreatingDir = false
		st.CreateBaseDir = ""
		st.NewFileDraft = ""
		st.RenamingPath = ""
		st.RenameDraft = ""
		st.WatchLimitHit = false
		st.gitIgnoreMatchers = nil
		ResetFilesDragState(st)
	}

	st.TreeGen++
	st.RootPath = cleanCWD
	st.ExtraRoots = cleanExtra
	st.Roots = nil
	allRoots := st.AllRoots()
	if !same {
		rootKeys := make([]string, 0, len(allRoots))
		for _, r := range allRoots {
			rootKeys = append(rootKeys, treeNodeKey(r))
			openPaths[r] = true
		}
		st.expandedSet().Replace(rootKeys...)
	}
	st.nodeByPath = make(map[string]*FileTreeNode, len(allRoots)*8)
	for _, r := range allRoots {
		if same {
			st.setDirExpanded(r, true)
			openPaths[r] = true
		}
		node := &FileTreeNode{
			Name:  filepath.Base(r),
			Path:  r,
			IsDir: true,
		}
		st.Roots = append(st.Roots, node)
		st.registerNode(node)
		a.loadFileTreeDir(st, node, openPaths)
	}
	if !same {
		if st.WatchPaused {
			// 面板处于隐藏暂停态时仅停旧监听，等待 SetVisible(true) 恢复。
			st.StopWatchers()
		} else {
			a.startFilesWatchers(st)
		}
	}
	if strings.TrimSpace(st.Query) != "" {
		a.runFilesSearch(st)
	}
	if !same && a.app != nil {
		a.app.PanelSignals().BumpTabMeta()
	}
	a.notifyPanel()
}

func (a *view) refreshFilesPanel(st *TabState) {
	if st == nil {
		return
	}
	st.TreeGen++
	openPaths := st.expandedPathMap()
	for _, root := range st.Roots {
		// 因为递增 TreeGen 会淘汰所有旧代次在途目录加载回调，所以先清除整棵树上的旧代次滞留 Loading。
		clearStaleLoading(root, st.TreeGen)
		a.loadFileTreeDir(st, root, openPaths)
	}
	if strings.TrimSpace(st.Query) != "" {
		a.runFilesSearch(st)
	}
	a.notifyPanel()
}

func (a *view) setFileTreeDirOpen(st *TabState, node *FileTreeNode, open bool) {
	if st == nil || node == nil || !node.IsDir {
		return
	}
	st.setDirExpanded(node.Path, open)
	if open && !node.Loaded && !node.Loading {
		if a.loadFileTreeDir(st, node, nil) {
			a.notifyForState(st)
		}
	}
}

// clearStaleLoading 递归清理归属非当前有效代次的滞留 Loading 标记，避免旧任务早退后复用节点永久卡死。
func clearStaleLoading(node *FileTreeNode, activeGen int) {
	if node == nil {
		return
	}
	if node.Loading && node.loadingGen != activeGen {
		node.Loading = false
		node.loadingGen = 0
	}
	for _, child := range node.Children {
		clearStaleLoading(child, activeGen)
	}
}

func (a *view) loadFileTreeDir(st *TabState, node *FileTreeNode, openPaths map[string]bool) bool {
	if st == nil || node == nil || !node.IsDir || a.app.RT == nil {
		return false
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return false
	}
	gen := st.TreeGen
	// 同一 TreeGen 内节点已有在途加载时直接拒收重复请求，避免并发重拉同一目录并交叉覆盖状态。
	if node.Loading && node.loadingGen == gen {
		return false
	}
	node.Loading = true
	node.loadingGen = gen
	node.loadSeq++
	loadSeq := node.loadSeq
	node.LoadErr = ""
	dirPath := node.Path
	parentIgnored := node.Ignored
	owningRoot := resolveOwningWorkspaceRoot(st.AllRoots(), dirPath)
	gitMatcher := st.gitIgnoreMatcherFor(owningRoot)

	tabCtx := kit.EnsureLifeCtx(&st.lifeCtx, &st.lifeCancel, a.app.RT.LifeContext())
	go func() {
		if tabCtx.Err() != nil {
			return
		}
		gm := gitMatcher
		if gm == nil && owningRoot != "" {
			gm = workspace.NewGitIgnoreMatcher(owningRoot)
		}
		kids, err := readFileTreeDirEntries(dirPath, parentIgnored, gm)
		if tabCtx.Err() != nil {
			return
		}
		update(func() {
			a.applyLoadedFileTreeDir(st, node, gen, loadSeq, owningRoot, gm, kids, err, openPaths)
		})
	}()
	return true
}

func readFileTreeDirEntries(dirPath string, parentIgnored bool, gm *workspace.IgnoreMatcher) ([]*FileTreeNode, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return nil, err
	}
	kids := make([]*FileTreeNode, 0, len(entries))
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
		ignored := parentIgnored
		if !ignored && gm != nil {
			ignored = gm.ShouldIgnoreAbs(full, isDir)
		}
		kids = append(kids, &FileTreeNode{
			Name:    name,
			Path:    full,
			IsDir:   isDir,
			Ignored: ignored,
		})
	}
	sort.Slice(kids, func(i, j int) bool {
		if kids[i].IsDir != kids[j].IsDir {
			return kids[i].IsDir
		}
		return strings.ToLower(kids[i].Name) < strings.ToLower(kids[j].Name)
	})
	return kids, nil
}

func (a *view) applyLoadedFileTreeDir(
	st *TabState,
	node *FileTreeNode,
	gen int,
	loadSeq uint64,
	owningRoot string,
	gm *workspace.IgnoreMatcher,
	kids []*FileTreeNode,
	err error,
	openPaths map[string]bool,
) {
	if node.loadSeq != loadSeq {
		// 已被同节点更新一次加载接管时直接丢弃过期响应，绝不误清 Loading 或覆盖较新的 Children。
		return
	}
	if st.TreeGen != gen {
		// 因为旧代次早退不会再写回目录内容，所以仅当节点当前 Loading 仍归属本次加载时清除，
		// 既防止折叠节点永久卡死，也不误清已接管的新代次在途加载。
		if node.Loading && node.loadingGen == gen {
			node.Loading = false
			node.loadingGen = 0
		}
		return
	}
	node.Loading = false
	node.loadingGen = 0
	node.Loaded = true
	if gm != nil && owningRoot != "" {
		st.setGitIgnoreMatcherIfAbsent(owningRoot, gm)
	}
	if err != nil {
		node.LoadErr = err.Error()
		a.notifyForState(st)
		return
	}
	// 按路径复用已有节点指针并保留目录折叠/已加载态，防止后台刷新重建正在重命名或拖拽的列表行。
	reused := map[*FileTreeNode]bool{}
	if len(node.Children) > 0 {
		prevByPath := make(map[string]*FileTreeNode, len(node.Children))
		for _, prev := range node.Children {
			if prev != nil {
				prevByPath[prev.Path] = prev
			}
		}
		for i, child := range kids {
			if old, ok := prevByPath[child.Path]; ok && old.IsDir == child.IsDir {
				old.Name = child.Name
				old.Ignored = child.Ignored
				// 外部递增 TreeGen 后复用折叠节点或子树时，递归清除归属旧代次的滞留 Loading。
				clearStaleLoading(old, gen)
				kids[i] = old
				reused[old] = true
			}
		}
		for _, prev := range node.Children {
			if prev != nil && !reused[prev] {
				st.unindexSubtree(prev)
			}
		}
	}
	node.Children = kids
	for _, child := range kids {
		st.registerNode(child)
	}
	if openPaths != nil {
		for _, child := range kids {
			if child.IsDir && openPaths[child.Path] {
				a.loadFileTreeDir(st, child, openPaths)
			}
		}
	}
	a.notifyForState(st)
	a.notifyPopoutWindows()
}

func snapshotSessionLinks(sessions []session.Summary, ensureSID string) []scratch.SessionLink {
	links := make([]scratch.SessionLink, 0, len(sessions)+1)
	seen := make(map[string]bool, len(sessions)+1)
	for _, s := range sessions {
		id := strings.TrimSpace(s.ID)
		if id == "" {
			continue
		}
		seen[id] = true
		links = append(links, scratch.SessionLink{
			ID:              id,
			ParentSessionID: s.ParentSessionID,
			ParentID:        s.ParentID(),
			ForkedFrom:      s.ForkedFrom,
			SpawnedFrom:     s.SpawnOriginID(),
		})
	}
	if sid := strings.TrimSpace(ensureSID); sid != "" && !seen[sid] {
		links = append(links, scratch.SessionLink{ID: sid})
	}
	return links
}

func mergeSessionLinks(dbSessions []session.Summary, memLinks []scratch.SessionLink) []scratch.SessionLink {
	if len(dbSessions) == 0 {
		return memLinks
	}
	out := make([]scratch.SessionLink, 0, len(dbSessions)+len(memLinks))
	seen := make(map[string]bool, len(dbSessions)+len(memLinks))
	for _, s := range dbSessions {
		id := strings.TrimSpace(s.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, scratch.SessionLink{
			ID:              id,
			ParentSessionID: s.ParentSessionID,
			ParentID:        s.ParentID(),
			ForkedFrom:      s.ForkedFrom,
			SpawnedFrom:     s.SpawnOriginID(),
		})
	}
	for _, m := range memLinks {
		if m.ID != "" && !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	return out
}

func (a *view) needsScratchLineageCheck(st *TabState, targetPaths []string) bool {
	if a.app == nil || a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.ScratchMgr == nil {
		return false
	}
	dataDir := strings.TrimSpace(a.app.DataDir)
	scratchRoot := strings.TrimSpace(a.app.RT.Data.ScratchMgr.Root())
	if dataDir == "" && scratchRoot == "" {
		return false
	}
	hitsDataOrScratch := func(p string) bool {
		if strings.TrimSpace(p) == "" {
			return false
		}
		if dataDir != "" && workspace.IsDataDirPath(dataDir, p) {
			return true
		}
		return scratchRoot != "" && workspace.WithinOrIs(scratchRoot, p)
	}
	if st != nil && hitsDataOrScratch(st.RootPath) {
		return true
	}
	for _, p := range targetPaths {
		if hitsDataOrScratch(p) {
			return true
		}
	}
	return false
}

// buildBackgroundRootsResolver 按需构造同脉 scratch 目录解析闭包：
// 仅当工作区根或目标路径落入 DataDir/ScratchRoot 时才在后台协程内走带超时的 scratch.LineageDirs 校验，放过 99% 普通项目操作。
func (a *view) buildBackgroundRootsResolver(st *TabState, targetPaths []string) func(context.Context) []string {
	if !a.needsScratchLineageCheck(st, targetPaths) {
		return nil
	}
	mgr := a.app.RT.Data.ScratchMgr
	store := a.app.RT.Data.Store
	sid := strings.TrimSpace(a.ownerSessionID(st))
	if sid == "" {
		return nil
	}
	// 在主线程拷贝纯值会话关系快照，确保后台协程绝不读取 *state.App。
	memLinks := snapshotSessionLinks(a.app.Sessions, sid)
	return func(ctx context.Context) []string {
		links := memLinks
		if store != nil {
			qctx, cancel := context.WithTimeout(ctx, scratchLineageDBTimeout)
			defer cancel()
			if listed, err := store.List(qctx); err == nil && len(listed) > 0 {
				links = mergeSessionLinks(listed, memLinks)
			}
		}
		dirs, err := scratch.LineageDirs(mgr, links, sid)
		if err != nil {
			return nil
		}
		return dirs
	}
}

// uiCheckProtectedRoot 在主线程仅对落入 DataDir/ScratchRoot 的路径按内存快照补齐同脉 scratch 根保护，零 SQLite 扫描。
func (a *view) uiCheckProtectedRoot(st *TabState, target string) bool {
	roots := st.AllRoots()
	if workspace.IsProtectedRoot(roots, target) {
		return true
	}
	if !a.needsScratchLineageCheck(st, []string{target}) {
		return false
	}
	sid := strings.TrimSpace(a.ownerSessionID(st))
	if sid == "" {
		return false
	}
	dirs, err := scratch.LineageDirs(a.app.RT.Data.ScratchMgr, snapshotSessionLinks(a.app.Sessions, sid), sid)
	if err != nil {
		return false
	}
	return workspace.IsProtectedRoot(dirs, target)
}
