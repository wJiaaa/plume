// panel_files_ops.go 封装文件树增删改名、剪贴复制粘贴、创建副本、外部拖入拷贝与废纸篓/永久删除动作。
package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/workspace"
)

type fileClipboard struct {
	paths []string
	cut   bool
}

type fileDeleteConfirmState struct {
	st    *filesPanelState
	paths []string
}

type fileConflictConfirmState struct {
	st     *filesPanelState
	srcs   []string
	dstDir string
	cut    bool
	name   string
}

func (a *app) filesEffectiveSelection(st *filesPanelState, fallback string) []string {
	if st == nil {
		return nil
	}
	if fallback != "" && (len(st.selectedPaths) == 0 || !st.selectedPaths[fallback]) {
		return []string{fallback}
	}
	out := make([]string, 0, len(st.selectedPaths))
	for p := range st.selectedPaths {
		if p != "" {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	if len(out) == 0 && st.selectedPath != "" {
		return []string{st.selectedPath}
	}
	return out
}

func (a *app) startFilesCreate(c *ui.Context, st *filesPanelState, baseDir string, isDir bool) {
	if st == nil {
		return
	}
	if baseDir == "" {
		baseDir = st.rootPath
	}
	st.creatingFile = true
	st.creatingDir = isDir
	st.createBaseDir = baseDir
	st.newFileDraft = ""
	if c != nil {
		st.newFileInput.Focus(c)
	}
}

func (a *app) startFilesRename(c *ui.Context, st *filesPanelState, target string) {
	if st == nil || target == "" {
		return
	}
	if workspace.IsProtectedRoot(st.allRoots(), target) {
		a.pushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
		return
	}
	st.renamingPath = target
	st.renameDraft = filepath.Base(target)
	st.renameFocusPending = true
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) commitFilesRename(c *ui.Context, st *filesPanelState) {
	if st == nil || st.renamingPath == "" {
		return
	}
	oldPath := st.renamingPath
	newName := strings.TrimSpace(st.renameDraft)
	st.renamingPath = ""
	st.renameDraft = ""
	if newName == "" || newName == "." || newName == ".." || newName == filepath.Base(oldPath) || strings.ContainsAny(newName, `/\`) {
		return
	}
	roots := st.allRoots()
	if workspace.IsProtectedRoot(roots, oldPath) {
		a.pushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
		return
	}
	newPath := filepath.Join(filepath.Dir(oldPath), newName)
	if !workspace.IsWithinRoots(roots, newPath) {
		a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
		return
	}
	// 仅当目标名称与原名仅大小写不同且底层 inode 相同（不区分大小写卷的纯大小写改名）时放行，
	// 既防止大小写敏感卷覆写已有同名异大小写文件，也防止不同名硬链接触发 POSIX rename 静默 no-op。
	oldInfo, errOld := os.Lstat(oldPath)
	if newInfo, errNew := os.Lstat(newPath); errNew == nil {
		isCaseOnlySame := strings.EqualFold(filepath.Base(oldPath), newName) && errOld == nil && os.SameFile(oldInfo, newInfo)
		if !isCaseOnlySame {
			a.pushToast(ui.Toast{Title: locales.FilesAlreadyExistsToast(), Type: "error"})
			return
		}
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		a.pushToast(ui.Toast{Title: locales.FilesRenameFailedToast(err.Error()), Type: "error"})
		return
	}
	if st.selectedPath == oldPath {
		st.selectedPath = newPath
	}
	if st.selectedPaths != nil && st.selectedPaths[oldPath] {
		delete(st.selectedPaths, oldPath)
		st.selectedPaths[newPath] = true
	}
	a.repathPreviewTabs(oldPath, newPath)
	a.refreshFilesPanel(st)
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) copyFilesToClipboard(st *filesPanelState, paths []string, cut bool) {
	if st == nil || len(paths) == 0 {
		return
	}
	roots := st.allRoots()
	filtered := make([]string, 0, len(paths))
	for _, p := range paths {
		if cut && workspace.IsProtectedRoot(roots, p) {
			a.pushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			return
		}
		filtered = append(filtered, filepath.Clean(p))
	}
	st.clipboard = fileClipboard{paths: filtered, cut: cut}
	if cut {
		a.pushToast(ui.Toast{Title: locales.FilesCutCountToast(len(filtered))})
	} else {
		a.pushToast(ui.Toast{Title: locales.FilesCopyCountToast(len(filtered))})
	}
}

func (a *app) duplicateFilePaths(c *ui.Context, st *filesPanelState, paths []string) {
	if st == nil || len(paths) == 0 {
		return
	}
	roots := st.allRoots()
	for _, src := range paths {
		if workspace.IsProtectedRoot(roots, src) {
			a.pushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			continue
		}
		dst := workspace.UniqueSiblingPath(filepath.Dir(src), filepath.Base(src))
		if !workspace.IsWithinRoots(roots, dst) {
			a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
			continue
		}
		if err := workspace.CopyPathRecursive(src, dst); err != nil {
			a.pushToast(ui.Toast{Title: locales.FilesOpFailedToast(err.Error()), Type: "error"})
			continue
		}
		st.selectedPath = dst
	}
	a.refreshFilesPanel(st)
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) moveOrCopyFilePaths(c *ui.Context, st *filesPanelState, srcs []string, dstDir string, cut, overwrite bool) bool {
	if st == nil || len(srcs) == 0 || dstDir == "" {
		return false
	}
	roots := st.allRoots()
	if !workspace.IsWithinRoots(roots, dstDir) {
		a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
		return false
	}
	for _, src := range srcs {
		if cut && !workspace.IsWithinRoots(roots, src) {
			a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
			return false
		}
		if cut && workspace.IsProtectedRoot(roots, src) {
			a.pushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			return false
		}
		if workspace.IsSelfOrDescendant(src, dstDir) {
			a.pushToast(ui.Toast{Title: locales.FilesSelfOrChildMoveToast(), Type: "error"})
			return false
		}
		dst := filepath.Join(dstDir, filepath.Base(src))
		if filepath.Clean(src) == filepath.Clean(dst) {
			continue
		}
		if !overwrite {
			if _, err := os.Lstat(dst); err == nil {
				a.fileConflictConfirm = &fileConflictConfirmState{
					st:     st,
					srcs:   append([]string(nil), srcs...),
					dstDir: dstDir,
					cut:    cut,
					name:   filepath.Base(dst),
				}
				if a.update != nil {
					a.update(func() {})
				}
				if a.focusMainWindow != nil {
					a.focusMainWindow()
				}
				return true
			}
		}
	}
	done := 0
	for _, src := range srcs {
		dst := filepath.Join(dstDir, filepath.Base(src))
		if filepath.Clean(src) == filepath.Clean(dst) {
			if !cut {
				dst = workspace.UniqueSiblingPath(dstDir, filepath.Base(src))
			} else {
				continue
			}
		}
		if err := workspace.TransferWithAtomicBackup(src, dst, cut, overwrite); err != nil {
			a.pushToast(ui.Toast{Title: locales.FilesOpFailedToast(err.Error()), Type: "error"})
			continue
		}
		if cut {
			a.repathPreviewTabs(src, dst)
		}
		done++
	}
	if cut && done > 0 {
		st.clipboard = fileClipboard{}
		a.pushToast(ui.Toast{Title: locales.FilesMovedCountToast(done), Type: "success"})
	} else if done > 0 {
		a.pushToast(ui.Toast{Title: locales.FilesCopyCountToast(done), Type: "success"})
	}
	a.refreshFilesPanel(st)
	if c != nil {
		c.Invalidate()
	}
	return done > 0
}

func (a *app) handleFilesDropCopy(st *filesPanelState, paths []string) bool {
	if st == nil || len(paths) == 0 || st.rootPath == "" {
		return false
	}
	dstDir := st.rootPath
	if st.selectedPath != "" {
		if info, err := os.Stat(st.selectedPath); err == nil {
			if info.IsDir() {
				dstDir = st.selectedPath
			} else {
				dstDir = filepath.Dir(st.selectedPath)
			}
		}
	}
	return a.moveOrCopyFilePaths(nil, st, paths, dstDir, false, false)
}

func (a *app) trashFilePaths(c *ui.Context, st *filesPanelState, paths []string) {
	if st == nil || len(paths) == 0 {
		return
	}
	roots := st.allRoots()
	valid := make([]string, 0, len(paths))
	for _, p := range paths {
		if workspace.IsProtectedRoot(roots, p) {
			a.pushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			continue
		}
		if !workspace.IsWithinRoots(roots, p) {
			a.pushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
			continue
		}
		valid = append(valid, p)
	}
	if len(valid) == 0 {
		return
	}
	// 先关闭受影响的预览标签并释放音视频句柄，避免 Windows 下文件被自身句柄占锁导致移入废纸篓失败。
	a.closePreviewTabsUnder(c, valid)
	removed := make([]string, 0, len(valid))
	for _, p := range valid {
		if err := mygo.Shell.TrashItem(p); err != nil {
			a.pushToast(ui.Toast{Title: locales.FilesOpFailedToast(err.Error()), Type: "error"})
			continue
		}
		removed = append(removed, p)
	}
	if len(removed) > 0 {
		a.pushToast(ui.Toast{Title: locales.FilesTrashedCountToast(len(removed)), Type: "success"})
		a.refreshFilesPanel(st)
	}
}

func (a *app) requestPermanentDeleteFiles(st *filesPanelState, paths []string) {
	if st == nil || len(paths) == 0 {
		return
	}
	roots := st.allRoots()
	valid := make([]string, 0, len(paths))
	for _, p := range paths {
		if workspace.IsProtectedRoot(roots, p) {
			a.pushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			continue
		}
		if workspace.IsWithinRoots(roots, p) {
			valid = append(valid, p)
		}
	}
	if len(valid) == 0 {
		return
	}
	a.fileDeleteConfirm = &fileDeleteConfirmState{st: st, paths: valid}
	if a.update != nil {
		a.update(func() {})
	}
	if a.focusMainWindow != nil {
		a.focusMainWindow()
	}
}

func (a *app) confirmPermanentDeleteFiles(c *ui.Context) {
	dc := a.fileDeleteConfirm
	if dc == nil {
		return
	}
	a.fileDeleteConfirm = nil
	var roots []string
	if dc.st != nil {
		roots = dc.st.allRoots()
	}
	valid := make([]string, 0, len(dc.paths))
	for _, p := range dc.paths {
		if workspace.IsProtectedRoot(roots, p) || !workspace.IsWithinRoots(roots, p) {
			continue
		}
		valid = append(valid, p)
	}
	if len(valid) == 0 {
		return
	}
	// 先关闭受影响的预览标签并释放媒体文件句柄，避免 Windows 占锁报错。
	a.closePreviewTabsUnder(c, valid)
	removed := make([]string, 0, len(valid))
	for _, p := range valid {
		if err := os.RemoveAll(p); err != nil {
			a.pushToast(ui.Toast{Title: locales.FilesOpFailedToast(err.Error()), Type: "error"})
			continue
		}
		removed = append(removed, p)
	}
	if len(removed) > 0 {
		a.pushToast(ui.Toast{Title: locales.FilesDeletedCountToast(len(removed)), Type: "success"})
		a.refreshFilesPanel(dc.st)
	}
}
