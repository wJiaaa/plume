// panel_files_menu.go 负责文件树的多选、完整上下左右键盘导航、右键上下文菜单与树内拖拽移动/复制。
package files

import (
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

type flatFileRowKind uint8

const (
	FlatFileNode flatFileRowKind = iota
	flatFileLoading
	flatFileErr
)

type FlatFileRow struct {
	Key    string
	Kind   flatFileRowKind
	Depth  int
	IsRoot bool
	Node   *state.FileTreeNode
	Text   string
}

func (a *view) selectFileTreeNode(st *state.FilesPanelState, rows []FlatFileRow, idx int, mods ui.Modifiers) {
	if st == nil || idx < 0 || idx >= len(rows) || rows[idx].Node == nil {
		return
	}
	target := rows[idx].Node.Path
	if st.SelectedPaths == nil {
		st.SelectedPaths = map[string]bool{}
	}
	switch {
	case mods&ui.Shift != 0 && st.AnchorPath != "":
		anchorIdx := -1
		for i, r := range rows {
			if r.Node != nil && r.Node.Path == st.AnchorPath {
				anchorIdx = i
				break
			}
		}
		if anchorIdx >= 0 {
			lo, hi := min(anchorIdx, idx), max(anchorIdx, idx)
			clear(st.SelectedPaths)
			for i := lo; i <= hi; i++ {
				if rows[i].Node != nil {
					st.SelectedPaths[rows[i].Node.Path] = true
				}
			}
			st.SelectedPath = target
			return
		}
	case mods&(ui.Cmd|ui.Ctrl) != 0:
		if st.SelectedPaths[target] {
			delete(st.SelectedPaths, target)
			if st.SelectedPath == target {
				st.SelectedPath = ""
				for p := range st.SelectedPaths {
					st.SelectedPath = p
					break
				}
			}
		} else {
			st.SelectedPaths[target] = true
			st.SelectedPath = target
			st.AnchorPath = target
		}
		return
	}
	clear(st.SelectedPaths)
	st.SelectedPaths[target] = true
	st.SelectedPath = target
	st.AnchorPath = target
}

func (a *view) handleFileTreeShortcuts(c *ui.Context, st *state.FilesPanelState, rows []FlatFileRow, idx int, n *state.FileTreeNode, row ui.Element) {
	if !row.Focused() || st.RenamingPath != "" {
		return
	}
	moveSelection := func(step int) {
		for next := idx + step; next >= 0 && next < len(rows); next += step {
			if rows[next].Node != nil {
				a.selectFileTreeNode(st, rows, next, 0)
				st.PendingFocusPath = rows[next].Node.Path
				st.TreeListState.ScrollTo(next, ui.Center)
				return
			}
		}
	}
	if row.Shortcut(0, ui.KeyDown) {
		moveSelection(1)
	} else if row.Shortcut(0, ui.KeyUp) {
		moveSelection(-1)
	} else if row.Shortcut(0, ui.KeyRight) {
		if n.IsDir {
			if !n.Open {
				n.Open = true
				if !n.Loaded && !n.Loading {
					a.loadFileTreeDir(st, n, nil)
				}
			} else if idx+1 < len(rows) && rows[idx+1].Node != nil && rows[idx+1].Depth == rows[idx].Depth+1 {
				a.selectFileTreeNode(st, rows, idx+1, 0)
				st.PendingFocusPath = rows[idx+1].Node.Path
			}
		}
	} else if row.Shortcut(0, ui.KeyLeft) {
		if n.IsDir && n.Open {
			n.Open = false
		} else if rows[idx].Depth > 0 {
			for prev := idx - 1; prev >= 0; prev-- {
				if rows[prev].Node != nil && rows[prev].Depth < rows[idx].Depth {
					a.selectFileTreeNode(st, rows, prev, 0)
					st.PendingFocusPath = rows[prev].Node.Path
					break
				}
			}
		}
	} else if row.Shortcut(0, ui.KeyEnter) {
		if n.IsDir {
			n.Open = !n.Open
			if n.Open && !n.Loaded && !n.Loading {
				a.loadFileTreeDir(st, n, nil)
			}
		} else {
			a.host.OpenFilePreview(c, n.Path)
		}
	} else if row.Shortcut(0, ui.KeyF2) {
		a.startFilesRename(c, st, n.Path)
	} else if row.Shortcut(ui.Cmd, ui.KeyC) {
		a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, n.Path), false)
	} else if row.Shortcut(ui.Cmd, ui.KeyX) {
		a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, n.Path), true)
	} else if row.Shortcut(ui.Cmd, ui.KeyV) && len(st.Clipboard.Paths) > 0 {
		dstDir := n.Path
		if !n.IsDir {
			dstDir = filepath.Dir(n.Path)
		}
		a.moveOrCopyFilePaths(c, st, st.Clipboard.Paths, dstDir, st.Clipboard.Cut, false)
	} else if row.Shortcut(ui.Cmd, ui.KeyBackspace) || row.Shortcut(0, ui.KeyDelete) {
		a.trashFilePaths(c, st, a.filesEffectiveSelection(st, n.Path))
	}
}

func (a *view) attachFileTreeContextMenu(c *ui.Context, st *state.FilesPanelState, n *state.FileTreeNode, rowIsRoot bool, row ui.Element) {
	m := locales.In(c.Locale())
	targetDir := n.Path
	if !n.IsDir {
		targetDir = filepath.Dir(n.Path)
	}
	nodePath := n.Path
	nodeIsDir := n.IsDir

	// 将 workspace.IsProtectedRoot（内含 EvalSymlinks 磁盘系统调用）延后到实际右键展开菜单时执行，
	// 避免渲染帧对每个可见行发起同步磁盘 IO。
	row.ContextMenu(func(menu *ui.Menu) {
		isRoot := rowIsRoot || workspace.IsProtectedRoot(a.allowedFilesRoots(st), nodePath)
		if menu.Item(m.FilesNewFileLabel()).Chosen() {
			a.startFilesCreate(c, st, targetDir, false)
		}
		if menu.Item(m.FilesNewFolderLabel()).Chosen() {
			a.startFilesCreate(c, st, targetDir, true)
		}
		if nodeIsDir {
			if menu.Item(m.FilesSearchInFolder()).Chosen() {
				st.SearchScope = nodePath
				if st.Query != "" {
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
		if len(st.Clipboard.Paths) > 0 {
			if menu.Item(m.FilesPasteLabel()).Chosen() {
				a.moveOrCopyFilePaths(c, st, st.Clipboard.Paths, targetDir, st.Clipboard.Cut, false)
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
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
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
			a.PushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
		}
	})
}

func ResetFilesDragState(st *state.FilesPanelState) {
	st.DragActivePath = ""
	st.DragDeltaX = 0
	st.DragDeltaY = 0
	st.DragSourcePaths = nil
	st.DragHoverDir = ""
	st.DragHoverSince = time.Time{}
}

type FileTreeDragSample struct {
	ActiveRendered bool
	Held           bool
	Ended          bool
	Canceled       bool
	PtrX, PtrY     float32
	Mods           ui.Modifiers
}

// captureFileTreeRowDrag 在单行渲染时捕获拖拽事件与松手状态，不在此处查 dragRowRects（避免漏掉下方尚未渲染的行）。
// 若本帧确认拖拽松手提交，同步返回 dragSuppressed=true 以短路同帧 row.Clicked()。
func (a *view) captureFileTreeRowDrag(c *ui.Context, st *state.FilesPanelState, n *state.FileTreeNode, rowIsRoot bool, row ui.Element, sample *FileTreeDragSample) bool {
	dragSuppressed := false
	dx, dy, held := row.Dragged()
	if held {
		if st.DragActivePath == "" && !rowIsRoot && !workspace.IsProtectedRoot(st.AllRoots(), n.Path) {
			st.DragActivePath = n.Path
			st.DragDeltaX = 0
			st.DragDeltaY = 0
		}
		if st.DragActivePath == n.Path {
			st.DragDeltaX += dx
			st.DragDeltaY += dy
			if len(st.DragSourcePaths) == 0 && (st.DragDeltaX*st.DragDeltaX+st.DragDeltaY*st.DragDeltaY >= 36) {
				st.DragSourcePaths = a.filesEffectiveSelection(st, n.Path)
			}
			px, py, _ := row.PointerPosition()
			rb := row.Bounds()
			sample.ActiveRendered = true
			sample.Held = true
			sample.PtrX = rb.X + px
			sample.PtrY = rb.Y + py
		}
	} else if st.DragActivePath == n.Path {
		sample.ActiveRendered = true
		sample.Held = false
		sample.Mods = c.Modifiers()
		if _, _, ended := row.DragEnded(); ended && len(st.DragSourcePaths) > 0 {
			sample.Ended = true
			dragSuppressed = true
		}
	}
	if row.PressCanceled() && st.DragActivePath == n.Path {
		sample.ActiveRendered = true
		sample.Canceled = true
	}
	return dragSuppressed
}

// finalizeFileTreeDrag 在整棵虚拟列表渲染完成并收集全量 frameRects 后统一判定上下任意方向落点目录、悬停展开与松手移动。
func (a *view) finalizeFileTreeDrag(c *ui.Context, st *state.FilesPanelState, rows []FlatFileRow, frameRects map[string]ui.Rect, sample FileTreeDragSample) {
	st.DragRowRects = frameRects
	if st.DragActivePath == "" {
		return
	}
	if !sample.ActiveRendered || sample.Canceled {
		ResetFilesDragState(st)
		return
	}
	if sample.Held {
		if len(st.DragSourcePaths) == 0 {
			return
		}
		var hitNode *state.FileTreeNode
		for _, r := range rows {
			if r.Node == nil {
				continue
			}
			if b, ok := frameRects[r.Node.Path]; ok && b.W > 0 && b.H > 0 &&
				sample.PtrX >= b.X && sample.PtrX <= b.X+b.W && sample.PtrY >= b.Y && sample.PtrY <= b.Y+b.H {
				hitNode = r.Node
				break
			}
		}
		if hitNode != nil {
			dstDir := hitNode.Path
			if !hitNode.IsDir {
				dstDir = filepath.Dir(hitNode.Path)
			}
			if st.DragHoverDir != dstDir {
				st.DragHoverDir = dstDir
				if c != nil {
					st.DragHoverSince = c.Now()
					c.Invalidate()
				}
			} else if hitNode.IsDir && !hitNode.Open && c != nil && !st.DragHoverSince.IsZero() && c.Now().Sub(st.DragHoverSince) >= 600*time.Millisecond {
				hitNode.Open = true
				if !hitNode.Loaded && !hitNode.Loading {
					a.loadFileTreeDir(st, hitNode, nil)
				}
			} else if hitNode.IsDir && !hitNode.Open && c != nil {
				c.After(150 * time.Millisecond)
			}
		} else {
			st.DragHoverDir = ""
			st.DragHoverSince = time.Time{}
		}
		return
	}
	srcs := append([]string(nil), st.DragSourcePaths...)
	dstDir := st.DragHoverDir
	cut := sample.Mods&ui.Alt == 0
	ResetFilesDragState(st)
	if sample.Ended && len(srcs) > 0 && dstDir != "" {
		a.moveOrCopyFilePaths(c, st, srcs, dstDir, cut, false)
	}
}
