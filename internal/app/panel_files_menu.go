// panel_files_menu.go 负责文件树的多选、完整上下左右键盘导航、右键上下文菜单与树内拖拽移动/复制。
package app

import (
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/workspace"
)

type flatFileRowKind uint8

const (
	flatFileNode flatFileRowKind = iota
	flatFileLoading
	flatFileErr
)

type flatFileRow struct {
	key    string
	kind   flatFileRowKind
	depth  int
	isRoot bool
	node   *fileTreeNode
	text   string
}

func (a *app) selectFileTreeNode(st *filesPanelState, rows []flatFileRow, idx int, mods ui.Modifiers) {
	if st == nil || idx < 0 || idx >= len(rows) || rows[idx].node == nil {
		return
	}
	target := rows[idx].node.path
	if st.selectedPaths == nil {
		st.selectedPaths = map[string]bool{}
	}
	switch {
	case mods&ui.Shift != 0 && st.anchorPath != "":
		anchorIdx := -1
		for i, r := range rows {
			if r.node != nil && r.node.path == st.anchorPath {
				anchorIdx = i
				break
			}
		}
		if anchorIdx >= 0 {
			lo, hi := min(anchorIdx, idx), max(anchorIdx, idx)
			clear(st.selectedPaths)
			for i := lo; i <= hi; i++ {
				if rows[i].node != nil {
					st.selectedPaths[rows[i].node.path] = true
				}
			}
			st.selectedPath = target
			return
		}
	case mods&(ui.Cmd|ui.Ctrl) != 0:
		if st.selectedPaths[target] {
			delete(st.selectedPaths, target)
			if st.selectedPath == target {
				st.selectedPath = ""
				for p := range st.selectedPaths {
					st.selectedPath = p
					break
				}
			}
		} else {
			st.selectedPaths[target] = true
			st.selectedPath = target
			st.anchorPath = target
		}
		return
	}
	clear(st.selectedPaths)
	st.selectedPaths[target] = true
	st.selectedPath = target
	st.anchorPath = target
}

func (a *app) handleFileTreeShortcuts(c *ui.Context, st *filesPanelState, rows []flatFileRow, idx int, n *fileTreeNode, row ui.Element) {
	if !row.Focused() || st.renamingPath != "" {
		return
	}
	moveSelection := func(step int) {
		for next := idx + step; next >= 0 && next < len(rows); next += step {
			if rows[next].node != nil {
				a.selectFileTreeNode(st, rows, next, 0)
				st.pendingFocusPath = rows[next].node.path
				st.treeListState.ScrollTo(next, ui.Center)
				return
			}
		}
	}
	if row.Shortcut(0, ui.KeyDown) {
		moveSelection(1)
	} else if row.Shortcut(0, ui.KeyUp) {
		moveSelection(-1)
	} else if row.Shortcut(0, ui.KeyRight) {
		if n.isDir {
			if !n.open {
				n.open = true
				if !n.loaded && !n.loading {
					a.loadFileTreeDir(st, n, nil)
				}
			} else if idx+1 < len(rows) && rows[idx+1].node != nil && rows[idx+1].depth == rows[idx].depth+1 {
				a.selectFileTreeNode(st, rows, idx+1, 0)
				st.pendingFocusPath = rows[idx+1].node.path
			}
		}
	} else if row.Shortcut(0, ui.KeyLeft) {
		if n.isDir && n.open {
			n.open = false
		} else if rows[idx].depth > 0 {
			for prev := idx - 1; prev >= 0; prev-- {
				if rows[prev].node != nil && rows[prev].depth < rows[idx].depth {
					a.selectFileTreeNode(st, rows, prev, 0)
					st.pendingFocusPath = rows[prev].node.path
					break
				}
			}
		}
	} else if row.Shortcut(0, ui.KeyEnter) {
		if n.isDir {
			n.open = !n.open
			if n.open && !n.loaded && !n.loading {
				a.loadFileTreeDir(st, n, nil)
			}
		} else {
			a.openFilePreview(c, n.path)
		}
	} else if row.Shortcut(0, ui.KeyF2) {
		a.startFilesRename(c, st, n.path)
	} else if row.Shortcut(ui.Cmd, ui.KeyC) {
		a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, n.path), false)
	} else if row.Shortcut(ui.Cmd, ui.KeyX) {
		a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, n.path), true)
	} else if row.Shortcut(ui.Cmd, ui.KeyV) && len(st.clipboard.paths) > 0 {
		dstDir := n.path
		if !n.isDir {
			dstDir = filepath.Dir(n.path)
		}
		a.moveOrCopyFilePaths(c, st, st.clipboard.paths, dstDir, st.clipboard.cut, false)
	} else if row.Shortcut(ui.Cmd, ui.KeyBackspace) || row.Shortcut(0, ui.KeyDelete) {
		a.trashFilePaths(c, st, a.filesEffectiveSelection(st, n.path))
	}
}

func (a *app) attachFileTreeContextMenu(c *ui.Context, st *filesPanelState, n *fileTreeNode, rowIsRoot bool, row ui.Element) {
	m := locales.In(c.Locale())
	targetDir := n.path
	if !n.isDir {
		targetDir = filepath.Dir(n.path)
	}
	nodePath := n.path
	nodeIsDir := n.isDir

	// 将 workspace.IsProtectedRoot（内含 EvalSymlinks 磁盘系统调用）延后到实际右键展开菜单时执行，
	// 避免渲染帧对每个可见行发起同步磁盘 IO。
	row.ContextMenu(func(menu *ui.Menu) {
		isRoot := rowIsRoot || workspace.IsProtectedRoot(st.allRoots(), nodePath)
		if menu.Item(m.FilesNewFileLabel()).Chosen() {
			a.startFilesCreate(c, st, targetDir, false)
		}
		if menu.Item(m.FilesNewFolderLabel()).Chosen() {
			a.startFilesCreate(c, st, targetDir, true)
		}
		if nodeIsDir {
			if menu.Item(m.FilesSearchInFolder()).Chosen() {
				st.searchScope = nodePath
				if st.query != "" {
					a.runFilesSearch(st)
				}
			}
		}
		menu.Separator()
		if !isRoot {
			if menu.Item(m.FilesRenameLabel()).Chosen() {
				a.startFilesRename(c, st, nodePath)
			}
			if menu.Item(m.FilesCutLabel()).Chosen() {
				a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, nodePath), true)
			}
		}
		if menu.Item(m.FilesCopyLabel()).Chosen() {
			a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, nodePath), false)
		}
		if len(st.clipboard.paths) > 0 {
			if menu.Item(m.FilesPasteLabel()).Chosen() {
				a.moveOrCopyFilePaths(c, st, st.clipboard.paths, targetDir, st.clipboard.cut, false)
			}
		}
		if !isRoot {
			if menu.Item(m.FilesDuplicateLabel()).Chosen() {
				a.duplicateFilePaths(c, st, a.filesEffectiveSelection(st, nodePath))
			}
		}
		menu.Separator()
		if !isRoot {
			if menu.Item(m.FilesTrashLabel()).Chosen() {
				a.trashFilePaths(c, st, a.filesEffectiveSelection(st, nodePath))
			}
			if menu.Item(m.FilesDeletePermanentLabel()).Chosen() {
				a.requestPermanentDeleteFiles(st, a.filesEffectiveSelection(st, nodePath))
			}
			menu.Separator()
		}
		if menu.Item(m.PreviewOpenDefault()).Chosen() {
			if err := mygo.Shell.OpenPath(nodePath); err != nil {
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		}
		if menu.Item(m.SettingsRevealInFinder()).Chosen() {
			mygo.Shell.ShowItemInFolder(nodePath)
		}
		if menu.Item(m.FilesOpenInTerminal()).Chosen() {
			a.openDirInTerminalTab(c, targetDir)
		}
		if menu.Item(m.SettingsModelsCopyPath()).Chosen() {
			c.WriteClipboard(nodePath)
			a.pushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
		}
	})
}

func resetFilesDragState(st *filesPanelState) {
	st.dragActivePath = ""
	st.dragDeltaX = 0
	st.dragDeltaY = 0
	st.dragSourcePaths = nil
	st.dragHoverDir = ""
	st.dragHoverSince = time.Time{}
}

type fileTreeDragSample struct {
	activeRendered bool
	held           bool
	ended          bool
	canceled       bool
	ptrX, ptrY     float32
	mods           ui.Modifiers
}

// captureFileTreeRowDrag 在单行渲染时捕获拖拽事件与松手状态，不在此处查 dragRowRects（避免漏掉下方尚未渲染的行）。
// 若本帧确认拖拽松手提交，同步返回 dragSuppressed=true 以短路同帧 row.Clicked()。
func (a *app) captureFileTreeRowDrag(c *ui.Context, st *filesPanelState, n *fileTreeNode, rowIsRoot bool, row ui.Element, sample *fileTreeDragSample) bool {
	dragSuppressed := false
	dx, dy, held := row.Dragged()
	if held {
		if st.dragActivePath == "" && !rowIsRoot && !workspace.IsProtectedRoot(st.allRoots(), n.path) {
			st.dragActivePath = n.path
			st.dragDeltaX = 0
			st.dragDeltaY = 0
		}
		if st.dragActivePath == n.path {
			st.dragDeltaX += dx
			st.dragDeltaY += dy
			if len(st.dragSourcePaths) == 0 && (st.dragDeltaX*st.dragDeltaX+st.dragDeltaY*st.dragDeltaY >= 36) {
				st.dragSourcePaths = a.filesEffectiveSelection(st, n.path)
			}
			px, py, _ := row.PointerPosition()
			rb := row.Bounds()
			sample.activeRendered = true
			sample.held = true
			sample.ptrX = rb.X + px
			sample.ptrY = rb.Y + py
		}
	} else if st.dragActivePath == n.path {
		sample.activeRendered = true
		sample.held = false
		sample.mods = c.Modifiers()
		if _, _, ended := row.DragEnded(); ended && len(st.dragSourcePaths) > 0 {
			sample.ended = true
			dragSuppressed = true
		}
	}
	if row.PressCanceled() && st.dragActivePath == n.path {
		sample.activeRendered = true
		sample.canceled = true
	}
	return dragSuppressed
}

// finalizeFileTreeDrag 在整棵虚拟列表渲染完成并收集全量 frameRects 后统一判定上下任意方向落点目录、悬停展开与松手移动。
func (a *app) finalizeFileTreeDrag(c *ui.Context, st *filesPanelState, rows []flatFileRow, frameRects map[string]ui.Rect, sample fileTreeDragSample) {
	st.dragRowRects = frameRects
	if st.dragActivePath == "" {
		return
	}
	if !sample.activeRendered || sample.canceled {
		resetFilesDragState(st)
		return
	}
	if sample.held {
		if len(st.dragSourcePaths) == 0 {
			return
		}
		var hitNode *fileTreeNode
		for _, r := range rows {
			if r.node == nil {
				continue
			}
			if b, ok := frameRects[r.node.path]; ok && b.W > 0 && b.H > 0 &&
				sample.ptrX >= b.X && sample.ptrX <= b.X+b.W && sample.ptrY >= b.Y && sample.ptrY <= b.Y+b.H {
				hitNode = r.node
				break
			}
		}
		if hitNode != nil {
			dstDir := hitNode.path
			if !hitNode.isDir {
				dstDir = filepath.Dir(hitNode.path)
			}
			if st.dragHoverDir != dstDir {
				st.dragHoverDir = dstDir
				if c != nil {
					st.dragHoverSince = c.Now()
					c.Invalidate()
				}
			} else if hitNode.isDir && !hitNode.open && c != nil && !st.dragHoverSince.IsZero() && c.Now().Sub(st.dragHoverSince) >= 600*time.Millisecond {
				hitNode.open = true
				if !hitNode.loaded && !hitNode.loading {
					a.loadFileTreeDir(st, hitNode, nil)
				}
			} else if hitNode.isDir && !hitNode.open && c != nil {
				c.After(150 * time.Millisecond)
			}
		} else {
			st.dragHoverDir = ""
			st.dragHoverSince = time.Time{}
		}
		return
	}
	srcs := append([]string(nil), st.dragSourcePaths...)
	dstDir := st.dragHoverDir
	cut := sample.mods&ui.Alt == 0
	resetFilesDragState(st)
	if sample.ended && len(srcs) > 0 && dstDir != "" {
		a.moveOrCopyFilePaths(c, st, srcs, dstDir, cut, false)
	}
}
