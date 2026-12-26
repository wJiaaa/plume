// panel_files_tree_state.go 封装文件树 TabState 的展开集合、多选集合与键盘游标单源读写方法（主线程独占，零镜像）。
package files

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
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

func (st *TabState) renameNodePath(oldPath, newPath string) {
	if st == nil || oldPath == "" || newPath == "" || oldPath == newPath {
		return
	}
	oldKey, newKey := treeNodeKey(oldPath), treeNodeKey(newPath)
	if st.cursorKey != nil && st.cursorKey.Peek() == oldKey {
		st.cursorKey.Set(newKey)
	}
	if st.selectedKeys != nil && st.selectedKeys.PeekHas(oldKey) {
		st.selectedKeys.Delete(oldKey)
		st.selectedKeys.Add(newKey)
	}
	if st.anchorPath == oldPath {
		st.anchorPath = newPath
	}
	if st.expandedKeys == nil {
		return
	}
	prefix := oldPath + string(filepath.Separator)
	keys := st.expandedKeys.PeekKeys()
	changed := false
	next := make([]string, 0, len(keys))
	for _, k := range keys {
		p, ok := treePathFromKey(k)
		if !ok {
			continue
		}
		switch {
		case p == oldPath:
			next = append(next, newKey)
			changed = true
		case strings.HasPrefix(p, prefix):
			next = append(next, treeNodeKey(newPath+p[len(oldPath):]))
			changed = true
		default:
			next = append(next, k)
		}
	}
	if changed {
		st.expandedKeys.Replace(next...)
	}
}
