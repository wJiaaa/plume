// panel_files_menu.go 负责文件树的多选、完整上下左右键盘导航与右键上下文菜单。
package files

import (
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
)

type flatFileRowKind uint8

const (
	// FlatFileNode 表示文件树展开列表中的常规文件或目录节点行。
	FlatFileNode flatFileRowKind = iota
	flatFileLoading
	flatFileErr
)

// FlatFileRow 表示将树状目录展平后的单行视图项，供虚拟列表与拖拽命中判定使用。
type FlatFileRow struct {
	Key    string
	Kind   flatFileRowKind
	Depth  int
	IsRoot bool
	Node   *FileTreeNode
	Text   string
}

func currentUIContext() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

func (a *view) focusElementDeferred(ref *ui.Element) {
	if ref == nil {
		return
	}
	focus := func() {
		if ref.Valid() {
			ref.Focus()
		}
	}
	if c := currentUIContext(); c != nil {
		c.Post(focus)
		return
	}
	if a.app.RT != nil && a.app.RT.HasDispatch() {
		a.app.RT.Dispatch(focus)
		return
	}
	focus()
}

func findFlatRowIndex(rows []FlatFileRow, path string) int {
	for i, r := range rows {
		if r.Node != nil && r.Node.Path == path {
			return i
		}
	}
	return -1
}

func (a *view) selectFileTreeNode(st *TabState, rows []FlatFileRow, idx int, mods ui.Modifiers) {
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

// bindFileTreeShortcuts 在文件树容器级挂载文件业务快捷键（重命名/复制/剪切/粘贴/删至废纸篓）；
// 上下左右/Home/End/首字母跳转与回车激活统一交由底层 ui.TreeBase 原生承接。
func (a *view) bindFileTreeShortcuts(st *TabState, container ui.Element) {
	selectedNode := func() (*FileTreeNode, string) {
		if st == nil || st.RenamingPath != "" || st.SelectedPath == "" {
			return nil, ""
		}
		return findFileTreeNode(st.Roots, st.SelectedPath), st.SelectedPath
	}

	container.OnShortcut(0, ui.KeyF2, func() {
		if _, p := selectedNode(); p != "" {
			a.startFilesRename(st, p)
		}
	})
	container.OnShortcut(ui.Cmd, ui.KeyC, func() {
		if _, p := selectedNode(); p != "" {
			a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, p), false)
		}
	})
	container.OnShortcut(ui.Cmd, ui.KeyX, func() {
		if _, p := selectedNode(); p != "" {
			a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, p), true)
		}
	})
	container.OnShortcut(ui.Cmd, ui.KeyV, func() {
		if st == nil || st.RenamingPath != "" || len(st.Clipboard.Paths) == 0 {
			return
		}
		n, p := selectedNode()
		if p == "" {
			return
		}
		dstDir := p
		if n == nil || !n.IsDir {
			dstDir = filepath.Dir(p)
		}
		a.moveOrCopyFilePaths(st, st.Clipboard.Paths, dstDir, st.Clipboard.Cut, false)
	})
	trashFn := func() {
		if _, p := selectedNode(); p != "" {
			a.trashFilePaths(st, a.filesEffectiveSelection(st, p))
		}
	}
	container.OnShortcut(ui.Cmd, ui.KeyBackspace, trashFn)
	container.OnShortcut(0, ui.KeyDelete, trashFn)
}

type fileTreeCtxPayload struct {
	nodePath  string
	targetDir string
	nodeIsDir bool
	isRoot    bool
}

func (a *view) attachFileTreeContextMenu(ctxMenu *overlay.PointMenuController[fileTreeCtxPayload], st *TabState, nodePath string, nodeIsDir, rowIsRoot bool, row ui.Element) {
	if ctxMenu == nil {
		return
	}
	targetDir := nodePath
	if !nodeIsDir {
		targetDir = filepath.Dir(nodePath)
	}
	// 将 workspace.IsProtectedRoot（内含 EvalSymlinks 磁盘系统调用）延后到实际右键展开菜单时执行，
	// 避免渲染帧对每个可见行发起同步磁盘 IO。
	overlay.BindRightClick(row, func(pt ui.Point) {
		isRoot := rowIsRoot || workspace.IsProtectedRoot(a.allowedFilesRoots(st), nodePath)
		ctxMenu.Open(pt, filepath.Base(nodePath), fileTreeCtxPayload{
			nodePath:  nodePath,
			targetDir: targetDir,
			nodeIsDir: nodeIsDir,
			isRoot:    isRoot,
		})
	})
}

func (a *view) mountFileTreeContextMenu(key string, st *TabState, ctxMenu *overlay.PointMenuController[fileTreeCtxPayload]) {
	c := ui.Current()
	ctxMenu.Host(key, overlay.PopoverWidthDefault, func(p fileTreeCtxPayload, closeMenu func()) {
		add := func(id, title string, danger bool, run func()) {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:    id,
				Title:  title,
				Danger: danger,
				OnClick: func() {
					closeMenu()
					run()
				},
			})
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			add("new-file", locales.FilesNewFileLabel(), false, func() { a.startFilesCreate(st, p.targetDir, false) })
			add("new-folder", locales.FilesNewFolderLabel(), false, func() { a.startFilesCreate(st, p.targetDir, true) })
			if p.nodeIsDir {
				add("search-dir", locales.FilesSearchInFolder(), false, func() {
					st.SearchScope = p.nodePath
					if st.Query != "" {
						a.runFilesSearch(st)
					}
					a.notifyPanel()
				})
			}
			overlay.MenuSeparator()
			if !p.isRoot {
				add("rename", locales.FilesRenameLabel(), false, func() { a.startFilesRename(st, p.nodePath) })
				add("cut", locales.FilesCutLabel(), false, func() {
					a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, p.nodePath), true)
				})
			}
			add("copy", locales.FilesCopyLabel(), false, func() {
				a.copyFilesToClipboard(st, a.filesEffectiveSelection(st, p.nodePath), false)
			})
			if len(st.Clipboard.Paths) > 0 {
				add("paste", locales.FilesPasteLabel(), false, func() {
					a.moveOrCopyFilePaths(st, st.Clipboard.Paths, p.targetDir, st.Clipboard.Cut, false)
				})
			}
			if !p.isRoot {
				add("dup", locales.FilesDuplicateLabel(), false, func() {
					a.duplicateFilePaths(st, a.filesEffectiveSelection(st, p.nodePath))
				})
			}
			overlay.MenuSeparator()
			if !p.isRoot {
				add("trash", locales.FilesTrashLabel(), true, func() {
					a.trashFilePaths(st, a.filesEffectiveSelection(st, p.nodePath))
				})
				add("del-perm", locales.FilesDeletePermanentLabel(), true, func() {
					a.requestPermanentDeleteFiles(st, a.filesEffectiveSelection(st, p.nodePath))
				})
				overlay.MenuSeparator()
			}
			add("open-default", locales.PreviewOpenDefault(), false, func() {
				a.app.OpenLocalPath(p.nodePath)
			})
			add("reveal", locales.SettingsRevealInFinder(), false, func() { mygo.Shell.ShowItemInFolder(p.nodePath) })
			add("open-term", locales.FilesOpenInTerminal(), false, func() { a.openDirInTerminalTab(p.targetDir) })
			add("copy-path", locales.SettingsModelsCopyPath(), false, func() {
				c.WriteClipboard(p.nodePath)
				a.app.PushToast(ui.Toast{Title: locales.SettingsModelsCopiedPathToast(), Type: "success"})
			})
		})
	})
}
