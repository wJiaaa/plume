// panel_files_ops.go 封装文件树增删改名、新建、剪贴复制粘贴、创建副本、外部拖入拷贝与废纸篓/永久删除异步执行动作。
package files

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/locales"
)

func (a *view) filesEffectiveSelection(st *TabState, fallback string) []string {
	if st == nil {
		return nil
	}
	selected := st.selectedPaths()
	if fallback != "" && !slices.Contains(selected, fallback) {
		return []string{fallback}
	}
	if len(selected) == 0 {
		if cur := st.selectedPath(); cur != "" {
			return []string{cur}
		}
	}
	return selected
}

func (a *view) startFilesCreate(st *TabState, baseDir string, isDir bool) {
	if st == nil {
		return
	}
	if baseDir == "" {
		if roots := st.AllRoots(); len(roots) > 0 {
			baseDir = roots[0]
		}
	}
	st.CreatingFile = true
	st.CreatingDir = isDir
	st.CreateBaseDir = baseDir
	st.NewFileDraft = ""
	a.notifyPanel()
	a.focusElementDeferred(&st.NewFileInput)
}

func (a *view) startFilesRename(st *TabState, target string) {
	if st == nil || target == "" {
		return
	}
	if a.uiCheckProtectedRoot(st, target) {
		a.app.PushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
		return
	}
	st.RenamingPath = target
	st.RenameDraft = filepath.Base(target)
	a.notifyPanel()
}

func (a *view) dispatchFileOp(st *TabState, work func(ctx context.Context) func()) {
	var update func(func())
	if a.app != nil && a.app.RT != nil {
		update = a.app.RT.DispatchFn()
	}
	if update == nil {
		if apply := work(context.Background()); apply != nil {
			apply()
		}
		return
	}
	opID, ctx := st.beginOp()
	go func() {
		apply := work(ctx)
		update(func() {
			st.finishOp(opID)
			if apply != nil {
				apply()
			}
		})
	}()
}

func (a *view) pushOpViolationToast(v workspace.FileOpViolationKind, err error) {
	switch v {
	case workspace.FileOpViolationOutsideRoot:
		a.app.PushToast(ui.Toast{Title: locales.FilesOutsideProjectToast(), Type: "error"})
	case workspace.FileOpViolationProtectedRoot:
		a.app.PushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
	case workspace.FileOpViolationSelfOrChild:
		a.app.PushToast(ui.Toast{Title: locales.FilesSelfOrChildMoveToast(), Type: "error"})
	case workspace.FileOpViolationAlreadyExists:
		a.app.PushToast(ui.Toast{Title: locales.FilesAlreadyExistsToast(), Type: "error"})
	case workspace.FileOpViolationIsDirectory:
		a.app.PushToast(ui.Toast{Title: locales.FilesIsDirectoryError(), Type: "error"})
	default:
		if err != nil {
			a.app.PushToast(ui.Toast{Title: locales.FilesOpFailedToast(err.Error()), Type: "error"})
		}
	}
}

func (a *view) createNewFileInFilesPanel(st *TabState) {
	if st == nil {
		return
	}
	allRoots := st.AllRoots()
	if len(allRoots) == 0 && st.CreateBaseDir == "" {
		return
	}
	rel := strings.TrimSpace(st.NewFileDraft)
	if rel == "" {
		st.CreatingFile = false
		st.CreatingDir = false
		a.notifyPanel()
		return
	}
	baseDir := st.CreateBaseDir
	if baseDir == "" && len(allRoots) > 0 {
		baseDir = allRoots[0]
	}
	target := rel
	if !filepath.IsAbs(target) {
		target = filepath.Join(baseDir, filepath.FromSlash(rel))
	}
	isDir := st.CreatingDir
	exec := a.host.fileOpExec()
	resolveRoots := a.buildBackgroundRootsResolver(st, []string{target})

	a.dispatchFileOp(st, func(ctx context.Context) func() {
		res := exec.CreateFile(ctx, workspace.CreateFileRequest{
			Target:       target,
			IsDir:        isDir,
			Roots:        allRoots,
			ResolveRoots: resolveRoots,
		})
		return func() {
			if res.Canceled {
				return
			}
			if res.Violation != workspace.FileOpViolationNone {
				a.pushOpViolationToast(res.Violation, nil)
				return
			}
			if res.Err != nil {
				if isDir {
					a.app.PushToast(ui.Toast{Title: locales.FilesCreateDirFailedToast(res.Err.Error()), Type: "error"})
				} else {
					a.app.PushToast(ui.Toast{Title: locales.FilesCreateFailedToast(res.Err.Error()), Type: "error"})
				}
				return
			}
			st.CreatingFile = false
			st.CreatingDir = false
			st.CreateBaseDir = ""
			st.NewFileDraft = ""
			if res.Existed {
				a.app.PushToast(ui.Toast{Title: locales.FilesAlreadyExistsToast()})
				a.notifyPanel()
				if a.host.OpenFilePreview != nil {
					a.host.OpenFilePreview(res.Target)
				}
				return
			}
			st.SetSelectedPath(res.Target)
			a.refreshFilesPanel(st)
			if !isDir && a.host.OpenFilePreview != nil {
				a.host.OpenFilePreview(res.Target)
			}
		}
	})
}

func (a *view) commitFilesRename(st *TabState) {
	if st == nil || st.RenamingPath == "" {
		return
	}
	oldPath := st.RenamingPath
	newName := strings.TrimSpace(st.RenameDraft)
	st.RenamingPath = ""
	st.RenameDraft = ""
	if newName == "" || newName == "." || newName == ".." || newName == filepath.Base(oldPath) || strings.ContainsAny(newName, `/\`) {
		a.notifyPanel()
		return
	}
	a.notifyPanel()

	allRoots := st.AllRoots()
	newPath := filepath.Join(filepath.Dir(oldPath), newName)
	exec := a.host.fileOpExec()
	resolveRoots := a.buildBackgroundRootsResolver(st, []string{oldPath, newPath})

	a.dispatchFileOp(st, func(ctx context.Context) func() {
		res := exec.RenameFile(ctx, workspace.RenameFileRequest{
			OldPath:      oldPath,
			NewName:      newName,
			Roots:        allRoots,
			ResolveRoots: resolveRoots,
		})
		return func() {
			if res.Canceled {
				return
			}
			if res.Violation != workspace.FileOpViolationNone {
				a.pushOpViolationToast(res.Violation, nil)
				return
			}
			if res.Err != nil {
				a.app.PushToast(ui.Toast{Title: locales.FilesRenameFailedToast(res.Err.Error()), Type: "error"})
				return
			}
			st.renameNodePath(res.OldPath, res.NewPath)
			a.repathPreviewTabs(res.OldPath, res.NewPath)
			a.refreshFilesPanel(st)
		}
	})
}

func (a *view) copyFilesToClipboard(st *TabState, paths []string, cut bool) {
	if st == nil || len(paths) == 0 {
		return
	}
	filtered := make([]string, 0, len(paths))
	for _, p := range paths {
		if cut && a.uiCheckProtectedRoot(st, p) {
			a.app.PushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			return
		}
		filtered = append(filtered, filepath.Clean(p))
	}
	st.Clipboard = FileClipboard{Paths: filtered, Cut: cut}
	if cut {
		a.app.PushToast(ui.Toast{Title: locales.FilesCutCountToast(len(filtered))})
	} else {
		a.app.PushToast(ui.Toast{Title: locales.FilesCopyCountToast(len(filtered))})
	}
	a.notifyPanel()
}

func (a *view) duplicateFilePaths(st *TabState, paths []string) {
	if st == nil || len(paths) == 0 {
		return
	}
	allRoots := st.AllRoots()
	srcs := append([]string(nil), paths...)
	exec := a.host.fileOpExec()
	resolveRoots := a.buildBackgroundRootsResolver(st, srcs)

	a.dispatchFileOp(st, func(ctx context.Context) func() {
		res := exec.DuplicateBatch(ctx, workspace.BatchDuplicateRequest{
			Srcs:         srcs,
			Roots:        allRoots,
			ResolveRoots: resolveRoots,
		})
		return func() {
			for _, itemErr := range res.Errors {
				a.pushOpViolationToast(itemErr.Violation, itemErr.Err)
			}
			if len(res.Pairs) > 0 {
				st.SetSelectedPath(res.Pairs[len(res.Pairs)-1].Dst)
				a.refreshFilesPanel(st)
			}
		}
	})
}

func (a *view) moveOrCopyFilePaths(st *TabState, srcs []string, dstDir string, cut, overwrite bool) bool {
	if st == nil || len(srcs) == 0 || dstDir == "" {
		return false
	}
	allRoots := st.AllRoots()
	cleanSrcs := append([]string(nil), srcs...)
	targetPaths := append(append([]string(nil), cleanSrcs...), dstDir)
	exec := a.host.fileOpExec()
	resolveRoots := a.buildBackgroundRootsResolver(st, targetPaths)

	syncResult := true
	a.dispatchFileOp(st, func(ctx context.Context) func() {
		res := exec.TransferBatch(ctx, workspace.BatchTransferRequest{
			Srcs:         cleanSrcs,
			DstDir:       dstDir,
			Cut:          cut,
			Overwrite:    overwrite,
			Roots:        allRoots,
			ResolveRoots: resolveRoots,
		})
		return func() {
			syncResult = a.applyTransferResult(st, cleanSrcs, dstDir, cut, res)
		}
	})
	return syncResult
}

func (a *view) applyTransferResult(st *TabState, srcs []string, dstDir string, cut bool, res workspace.BatchTransferResult) bool {
	if res.Canceled {
		return false
	}
	if len(res.Conflicts) > 0 {
		win := a.app.CurrentWindow()
		if win == nil {
			win = a.app.MainWindow()
		}
		if win == nil {
			return false
		}
		a.host.setConfirmConflictTab(windowScopeID(win), st, res.Conflicts)
		win.Confirms.SetFileConflict(&stateoverlay.FileConflictConfirmState{
			Srcs:   append([]string(nil), srcs...),
			DstDir: dstDir,
			Cut:    cut,
			Name:   res.Conflicts[0],
		})
		if a.app.RT != nil && a.app.RT.HasDispatch() {
			a.app.RT.Dispatch(func() {})
		}
		if !win.Popout && a.app.Host.FocusMainWindow != nil {
			a.app.Host.FocusMainWindow()
		} else if win.Popout {
			a.app.NotifyPopoutWindows()
		}
		return true
	}
	for _, itemErr := range res.Errors {
		a.pushOpViolationToast(itemErr.Violation, itemErr.Err)
	}
	done := len(res.Pairs)
	if cut {
		for _, pair := range res.Pairs {
			st.renameNodePath(pair.Src, pair.Dst)
			a.repathPreviewTabs(pair.Src, pair.Dst)
		}
	}
	if cut && done > 0 {
		st.Clipboard = FileClipboard{}
		a.app.PushToast(ui.Toast{Title: locales.FilesMovedCountToast(done), Type: "success"})
	} else if done > 0 {
		a.app.PushToast(ui.Toast{Title: locales.FilesCopyCountToast(done), Type: "success"})
	}
	if done > 0 {
		a.refreshFilesPanel(st)
	}
	return done > 0
}

func (a *view) handleFilesDropCopy(st *TabState, paths []string) bool {
	if st == nil || len(paths) == 0 {
		return false
	}
	allRoots := st.AllRoots()
	if len(allRoots) == 0 {
		return false
	}
	dstDir := allRoots[0]
	if sel := st.selectedPath(); sel != "" {
		if n := st.nodeForPath(sel); n != nil {
			if n.IsDir {
				dstDir = n.Path
			} else {
				dstDir = filepath.Dir(n.Path)
			}
		} else if info, err := os.Stat(sel); err == nil {
			if info.IsDir() {
				dstDir = sel
			} else {
				dstDir = filepath.Dir(sel)
			}
		}
	}
	return a.moveOrCopyFilePaths(st, paths, dstDir, false, false)
}

func (a *view) trashFilePaths(st *TabState, paths []string) {
	if st == nil || len(paths) == 0 {
		return
	}
	allRoots := st.AllRoots()
	candidates := make([]string, 0, len(paths))
	for _, p := range paths {
		if a.uiCheckProtectedRoot(st, p) {
			a.app.PushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			continue
		}
		candidates = append(candidates, p)
	}
	if len(candidates) == 0 {
		return
	}
	// 因为 Windows 下预览音视频/文档句柄会锁死目标文件导致移入废纸篓失败，所以在派发后台删除前须在主线程先同步关闭预览标签。
	a.closePreviewTabsUnder(candidates)

	exec := a.host.fileOpExec()
	resolveRoots := a.buildBackgroundRootsResolver(st, candidates)
	a.dispatchFileOp(st, func(ctx context.Context) func() {
		res := exec.DeleteBatch(ctx, workspace.BatchDeleteRequest{
			Paths:        candidates,
			Roots:        allRoots,
			ResolveRoots: resolveRoots,
			TrashFn:      mygo.Shell.TrashItem,
		})
		return func() {
			for _, itemErr := range res.Errors {
				a.pushOpViolationToast(itemErr.Violation, itemErr.Err)
			}
			if len(res.Removed) > 0 {
				st.pruneRemovedPaths(res.Removed)
				a.app.PushToast(ui.Toast{Title: locales.FilesTrashedCountToast(len(res.Removed)), Type: "success"})
				a.refreshFilesPanel(st)
			}
		}
	})
}

func (a *view) requestPermanentDeleteFiles(st *TabState, paths []string) {
	if st == nil || len(paths) == 0 {
		return
	}
	allRoots := st.AllRoots()
	valid := make([]string, 0, len(paths))
	checkScratch := a.needsScratchLineageCheck(st, paths)
	var scratchDirs []string
	if checkScratch {
		if sid := strings.TrimSpace(a.ownerSessionID(st)); sid != "" {
			if dirs, err := a.uiLineageScratchDirs(sid); err == nil {
				scratchDirs = dirs
			}
		}
	}
	combined := append(append([]string(nil), allRoots...), scratchDirs...)
	for _, p := range paths {
		if workspace.IsProtectedRoot(combined, p) {
			a.app.PushToast(ui.Toast{Title: locales.FilesRootProtectedToast(), Type: "error"})
			continue
		}
		if workspace.IsWithinRoots(combined, p) {
			valid = append(valid, p)
		}
	}
	if len(valid) == 0 {
		return
	}
	win := a.app.CurrentWindow()
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}
	a.host.setConfirmDeleteTab(windowScopeID(win), st)
	win.Confirms.SetFileDelete(&stateoverlay.FileDeleteConfirmState{Paths: valid})
	if a.app.RT != nil && a.app.RT.HasDispatch() {
		a.app.RT.Dispatch(func() {})
	}
	if !win.Popout && a.app.Host.FocusMainWindow != nil {
		a.app.Host.FocusMainWindow()
	} else if win.Popout {
		a.app.NotifyPopoutWindows()
	}
}

func (a *view) uiLineageScratchDirs(sid string) ([]string, error) {
	if a.app == nil || a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.ScratchMgr == nil {
		return nil, nil
	}
	return scratch.LineageDirs(a.app.RT.Data.ScratchMgr, snapshotSessionLinks(a.app.Sessions, sid), sid)
}

func (a *view) confirmPermanentDeleteFiles() {
	a.confirmPermanentDeleteFilesFor(a.app.MainWindow())
}

func (a *view) confirmPermanentDeleteFilesFor(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}
	dc := win.Confirms.PeekFileDelete()
	st := a.host.takeConfirmDeleteTab(windowScopeID(win))
	if dc == nil {
		return
	}
	win.Confirms.SetFileDelete(nil)
	if st == nil || len(dc.Paths) == 0 {
		return
	}
	paths := append([]string(nil), dc.Paths...)
	// 先在主线程同步关闭受影响的预览标签并释放音视频/文档句柄，避免 Windows 下占锁导致永久删除报错。
	a.closePreviewTabsUnder(paths)

	allRoots := st.AllRoots()
	exec := a.host.fileOpExec()
	resolveRoots := a.buildBackgroundRootsResolver(st, paths)
	a.dispatchFileOp(st, func(ctx context.Context) func() {
		res := exec.DeleteBatch(ctx, workspace.BatchDeleteRequest{
			Paths:        paths,
			Roots:        allRoots,
			ResolveRoots: resolveRoots,
		})
		return func() {
			for _, itemErr := range res.Errors {
				if itemErr.Err != nil {
					a.app.PushToast(ui.Toast{Title: locales.FilesOpFailedToast(itemErr.Err.Error()), Type: "error"})
				}
			}
			if len(res.Removed) > 0 {
				st.pruneRemovedPaths(res.Removed)
				a.app.PushToast(ui.Toast{Title: locales.FilesDeletedCountToast(len(res.Removed)), Type: "success"})
				a.refreshFilesPanel(st)
			}
		}
	})
}
