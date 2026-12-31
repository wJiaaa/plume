// panel_files_tree_state.go 封装文件树 TabState 的展开集合、多选集合、键盘游标、拖拽悬停信号、
// O(1) 路径节点索引以及重命名/移动/删除后的全量悬空状态清理（主线程独占，零镜像）。
package files

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace"
)

func treeNodeKey(path string) string {
	if path == "" {
		return ""
	}
	return "node:" + path
}

func treePathFromKey(key string) (string, bool) {
	p, ok := strings.CutPrefix(key, "node:")
	if !ok || p == "" {
		return "", false
	}
	return p, true
}

func (st *TabState) expandedSet() *ui.Set[string] {
	if st.expandedKeys == nil {
		st.expandedKeys = ui.NewSet[string]()
	}
	return st.expandedKeys
}

func (st *TabState) selectedSet() *ui.Set[string] {
	if st.selectedKeys == nil {
		st.selectedKeys = ui.NewSet[string]()
	}
	return st.selectedKeys
}

func (st *TabState) cursorSig() *ui.Signal[string] {
	if st.cursorKey == nil {
		st.cursorKey = ui.NewSignal("")
	}
	return st.cursorKey
}

func (st *TabState) dragHoverDirSig() *ui.Signal[string] {
	if st.dragHoverDir == nil {
		st.dragHoverDir = ui.NewSignal(st.DragHoverDir)
	}
	return st.dragHoverDir
}

func (st *TabState) setDragHoverDir(dir string) {
	if st == nil {
		return
	}
	st.DragHoverDir = dir
	if st.dragHoverDir != nil {
		st.dragHoverDir.Set(dir)
	}
}

func (st *TabState) previewOpenPathSig(initial string) *ui.Signal[string] {
	if st.previewOpenPath == nil {
		st.previewOpenPath = ui.NewSignal(cleanOptionalPath(initial))
	}
	return st.previewOpenPath
}

func (st *TabState) setPreviewOpenPath(path string) {
	if st == nil {
		return
	}
	clean := cleanOptionalPath(path)
	if st.previewOpenPath == nil {
		st.previewOpenPath = ui.NewSignal(clean)
		return
	}
	if st.previewOpenPath.Peek() != clean {
		st.previewOpenPath.Set(clean)
	}
}

func (st *TabState) searchActiveIdxSig() *ui.Signal[int] {
	if st.searchActiveIdx == nil {
		st.searchActiveIdx = ui.NewSignal(0)
	}
	return st.searchActiveIdx
}

func (st *TabState) setSearchActiveIdx(idx int) {
	if st == nil {
		return
	}
	if st.searchActiveIdx == nil {
		st.searchActiveIdx = ui.NewSignal(idx)
		return
	}
	if st.searchActiveIdx.Peek() != idx {
		st.searchActiveIdx.Set(idx)
	}
}

func cleanOptionalPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

func (st *TabState) ensureNodeIndex() {
	if st == nil {
		return
	}
	if st.nodeByPath == nil {
		st.nodeByPath = make(map[string]*FileTreeNode, len(st.Roots)*8)
		for _, root := range st.Roots {
			st.indexSubtree(root)
		}
	}
}

func (st *TabState) resetNodeIndex() {
	if st == nil {
		return
	}
	st.nodeByPath = make(map[string]*FileTreeNode, len(st.Roots)*8)
	for _, root := range st.Roots {
		st.indexSubtree(root)
	}
}

func (st *TabState) registerNode(n *FileTreeNode) {
	if st == nil || n == nil || n.Path == "" {
		return
	}
	if st.nodeByPath == nil {
		st.nodeByPath = map[string]*FileTreeNode{}
	}
	st.nodeByPath[n.Path] = n
}

func (st *TabState) indexSubtree(n *FileTreeNode) {
	if st == nil || n == nil {
		return
	}
	st.registerNode(n)
	for _, child := range n.Children {
		st.indexSubtree(child)
	}
}

func (st *TabState) unindexSubtree(n *FileTreeNode) {
	if st == nil || n == nil || st.nodeByPath == nil {
		return
	}
	if cur, ok := st.nodeByPath[n.Path]; ok && cur == n {
		delete(st.nodeByPath, n.Path)
	}
	for _, child := range n.Children {
		st.unindexSubtree(child)
	}
}

// nodeForPath 在 O(1) 时间内按完整路径查找文件树节点（仅在主线程调用）。
func (st *TabState) nodeForPath(path string) *FileTreeNode {
	if st == nil || path == "" {
		return nil
	}
	st.ensureNodeIndex()
	return st.nodeByPath[path]
}

func (st *TabState) gitIgnoreMatcherFor(root string) *workspace.IgnoreMatcher {
	if st == nil || root == "" || st.gitIgnoreMatchers == nil {
		return nil
	}
	return st.gitIgnoreMatchers[filepath.Clean(root)]
}

func (st *TabState) setGitIgnoreMatcher(root string, m *workspace.IgnoreMatcher) {
	if st == nil || root == "" || m == nil {
		return
	}
	if st.gitIgnoreMatchers == nil {
		st.gitIgnoreMatchers = map[string]*workspace.IgnoreMatcher{}
	}
	st.gitIgnoreMatchers[filepath.Clean(root)] = m
}

func (st *TabState) setGitIgnoreMatcherIfAbsent(root string, m *workspace.IgnoreMatcher) {
	if st == nil || root == "" || m == nil {
		return
	}
	clean := filepath.Clean(root)
	if st.gitIgnoreMatchers == nil {
		st.gitIgnoreMatchers = map[string]*workspace.IgnoreMatcher{}
	}
	if st.gitIgnoreMatchers[clean] == nil {
		st.gitIgnoreMatchers[clean] = m
	}
}

func (st *TabState) isDirExpanded(path string) bool {
	if st == nil || path == "" || st.expandedKeys == nil {
		return false
	}
	return st.expandedKeys.PeekHas(treeNodeKey(path))
}

func (st *TabState) setDirExpanded(path string, open bool) {
	if st == nil || path == "" {
		return
	}
	st.expandedSet().Set(treeNodeKey(path), open)
}

func (st *TabState) expandedPathMap() map[string]bool {
	out := map[string]bool{}
	if st == nil || st.expandedKeys == nil {
		return out
	}
	for _, k := range st.expandedKeys.PeekKeys() {
		if p, ok := treePathFromKey(k); ok {
			out[p] = true
		}
	}
	return out
}

func (st *TabState) selectedPath() string {
	if st == nil || st.cursorKey == nil {
		return ""
	}
	p, _ := treePathFromKey(st.cursorKey.Peek())
	return p
}

func (st *TabState) selectedPaths() []string {
	if st == nil || st.selectedKeys == nil {
		return nil
	}
	keys := st.selectedKeys.PeekKeys()
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if p, ok := treePathFromKey(k); ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// SetSelectedPath 将文件树的单源选择集合、键盘游标与范围选择锚点更新为指定路径（空串清空选择）。
func (st *TabState) SetSelectedPath(path string) {
	if st == nil {
		return
	}
	st.anchorPath = path
	key := treeNodeKey(path)
	if key == "" {
		if st.selectedKeys != nil {
			st.selectedKeys.Clear()
		}
		if st.cursorKey != nil {
			st.cursorKey.Set("")
		}
		return
	}
	st.selectedSet().Replace(key)
	st.cursorSig().Set(key)
}

func pathMatchesOrUnder(candidate, prefixPath string) bool {
	if candidate == "" || prefixPath == "" {
		return false
	}
	c := filepath.Clean(candidate)
	p := filepath.Clean(prefixPath)
	if c == p {
		return true
	}
	return strings.HasPrefix(c, p+string(filepath.Separator))
}

// rewriteRenamedPath 在路径命中 oldPath 本身或其目录子孙时改写为 newPath 对应路径。
func rewriteRenamedPath(path, oldPath, newPath string) (string, bool) {
	if path == "" || oldPath == "" || newPath == "" {
		return path, false
	}
	if path == oldPath {
		return newPath, true
	}
	prefix := oldPath + string(filepath.Separator)
	if strings.HasPrefix(path, prefix) {
		return newPath + path[len(oldPath):], true
	}
	return path, false
}

func rewriteRenamedTreeSet(set *ui.Set[string], oldPath, newPath string) {
	if set == nil {
		return
	}
	keys := set.PeekKeys()
	changed := false
	next := make([]string, 0, len(keys))
	for _, k := range keys {
		p, ok := treePathFromKey(k)
		if !ok {
			next = append(next, k)
			continue
		}
		if updated, hit := rewriteRenamedPath(p, oldPath, newPath); hit {
			next = append(next, treeNodeKey(updated))
			changed = true
		} else {
			next = append(next, k)
		}
	}
	if changed {
		set.Replace(next...)
	}
}

func (st *TabState) renameNodePath(oldPath, newPath string) {
	if st == nil || oldPath == "" || newPath == "" {
		return
	}
	oldPath = filepath.Clean(oldPath)
	newPath = filepath.Clean(newPath)
	if oldPath == newPath {
		return
	}
	if st.cursorKey != nil {
		if p, ok := treePathFromKey(st.cursorKey.Peek()); ok {
			if updated, hit := rewriteRenamedPath(p, oldPath, newPath); hit {
				st.cursorKey.Set(treeNodeKey(updated))
			}
		}
	}
	if updated, hit := rewriteRenamedPath(st.anchorPath, oldPath, newPath); hit {
		st.anchorPath = updated
	}
	rewriteRenamedTreeSet(st.selectedKeys, oldPath, newPath)
	rewriteRenamedTreeSet(st.expandedKeys, oldPath, newPath)
	for i, cp := range st.Clipboard.Paths {
		if updated, hit := rewriteRenamedPath(filepath.Clean(cp), oldPath, newPath); hit {
			st.Clipboard.Paths[i] = updated
		}
	}
	if updated, hit := rewriteRenamedPath(filepath.Clean(st.RenamingPath), oldPath, newPath); st.RenamingPath != "" && hit {
		st.RenamingPath = updated
	}
	if updated, hit := rewriteRenamedPath(filepath.Clean(st.SearchScope), oldPath, newPath); st.SearchScope != "" && hit {
		st.SearchScope = updated
	}
	if updated, hit := rewriteRenamedPath(filepath.Clean(st.CreateBaseDir), oldPath, newPath); st.CreateBaseDir != "" && hit {
		st.CreateBaseDir = updated
	}
	if st.nodeByPath != nil {
		for k, node := range st.nodeByPath {
			if updated, hit := rewriteRenamedPath(k, oldPath, newPath); hit {
				delete(st.nodeByPath, k)
				if node != nil {
					node.Path = updated
					if k == oldPath {
						node.Name = filepath.Base(updated)
					}
					st.nodeByPath[updated] = node
				}
			}
		}
	}
}

func pruneTreeSetUnder(set *ui.Set[string], removed []string) bool {
	if set == nil || len(removed) == 0 {
		return false
	}
	keys := set.PeekKeys()
	changed := false
	next := make([]string, 0, len(keys))
	for _, k := range keys {
		p, ok := treePathFromKey(k)
		if !ok || anyPathPrefixMatch(p, removed) {
			if ok {
				changed = true
			}
			continue
		}
		next = append(next, k)
	}
	if changed {
		set.Replace(next...)
	}
	return changed
}

func anyPathPrefixMatch(candidate string, removed []string) bool {
	for _, r := range removed {
		if pathMatchesOrUnder(candidate, r) {
			return true
		}
	}
	return false
}

// pruneRemovedPaths 在文件或目录被移入废纸篓/永久删除后同步清理所有悬空选择、游标、展开态、剪贴板、重命名、新建与范围搜索态。
func (st *TabState) pruneRemovedPaths(removed []string) {
	if st == nil || len(removed) == 0 {
		return
	}
	cleanRemoved := make([]string, 0, len(removed))
	for _, r := range removed {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			cleanRemoved = append(cleanRemoved, filepath.Clean(trimmed))
		}
	}
	if len(cleanRemoved) == 0 {
		return
	}

	pruneTreeSetUnder(st.selectedKeys, cleanRemoved)
	pruneTreeSetUnder(st.expandedKeys, cleanRemoved)
	if st.cursorKey != nil {
		if cur, ok := treePathFromKey(st.cursorKey.Peek()); ok && anyPathPrefixMatch(cur, cleanRemoved) {
			nextKey := ""
			if rem := st.selectedPaths(); len(rem) > 0 {
				nextKey = treeNodeKey(rem[0])
			}
			st.cursorKey.Set(nextKey)
		}
	}
	if st.anchorPath != "" && anyPathPrefixMatch(st.anchorPath, cleanRemoved) {
		st.anchorPath = ""
	}
	if len(st.Clipboard.Paths) > 0 {
		kept := st.Clipboard.Paths[:0]
		for _, cp := range st.Clipboard.Paths {
			if !anyPathPrefixMatch(cp, cleanRemoved) {
				kept = append(kept, cp)
			}
		}
		if len(kept) == 0 {
			st.Clipboard = FileClipboard{}
		} else {
			st.Clipboard.Paths = kept
		}
	}
	if st.RenamingPath != "" && anyPathPrefixMatch(st.RenamingPath, cleanRemoved) {
		st.RenamingPath = ""
		st.RenameDraft = ""
	}
	if st.SearchScope != "" && anyPathPrefixMatch(st.SearchScope, cleanRemoved) {
		st.SearchScope = ""
	}
	if st.CreateBaseDir != "" && anyPathPrefixMatch(st.CreateBaseDir, cleanRemoved) {
		st.CreatingFile = false
		st.CreatingDir = false
		st.CreateBaseDir = ""
		st.NewFileDraft = ""
	}
	if st.nodeByPath != nil {
		for k := range st.nodeByPath {
			if anyPathPrefixMatch(k, cleanRemoved) {
				delete(st.nodeByPath, k)
			}
		}
	}
}
