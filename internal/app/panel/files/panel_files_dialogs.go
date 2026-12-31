// panel_files_dialogs.go 负责文件树改名/删除与预览面板回调联动、目录打开终端委托与永久删除/同名替换确认弹窗。
package files

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
)

func (a *view) repathPreviewTabs(oldPath, newPath string) {
	if a.host.RepathPreviewTabs != nil {
		a.host.RepathPreviewTabs(filepath.Clean(oldPath), filepath.Clean(newPath))
	}
}

func (a *view) closePreviewTabsUnder(removed []string) {
	if len(removed) == 0 || a.host.ClosePreviewTabsUnder == nil {
		return
	}
	a.host.ClosePreviewTabsUnder(removed)
}

func (a *view) openDirInTerminalTab(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	cleanDir := filepath.Clean(dir)
	a.closePanelAddMenu()
	if a.host.OpenTerminalInDir != nil {
		a.host.OpenTerminalInDir(cleanDir)
	}
}

func formatConflictSummaryNames(names []string) string {
	const maxShown = 4
	if len(names) <= maxShown {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:maxShown], ", ") + ", …"
}

func (a *view) buildFilesConfirmDialogs(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}
	winID := windowScopeID(win)

	ui.Show(func() bool {
		dc := win.Confirms.WatchFileDelete()
		return dc != nil && len(dc.Paths) > 0
	}, func() {
		dc := win.Confirms.PeekFileDelete()
		if dc == nil || len(dc.Paths) == 0 {
			return
		}
		firstName, count := filepath.Base(dc.Paths[0]), len(dc.Paths)
		kit.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "files-delete-backdrop",
			DialogKey:    "files-delete-confirm",
			Width:        400,
			EstHeight:    172,
			Title:        locales.FilesDeleteConfirmTitle,
			Detail:       func() string { return locales.FilesDeleteConfirmDetail(firstName, count) },
			CancelKey:    "files-delete-cancel",
			ConfirmKey:   "files-delete-confirm-ok",
			ConfirmLabel: locales.FilesDeletePermanentLabel,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel: func() {
				a.host.clearConfirmDeleteTab(winID)
				win.Confirms.SetFileDelete(nil)
			},
			OnConfirm: func() { a.confirmPermanentDeleteFilesFor(win) },
		})
	})

	ui.Show(func() bool {
		return win.Confirms.WatchFileConflict() != nil
	}, func() {
		fc := win.Confirms.PeekFileConflict()
		if fc == nil {
			return
		}
		conflictName := fc.Name
		conflictNames := append([]string(nil), a.host.peekConfirmConflictNames(winID)...)
		detailFn := func() string {
			if len(conflictNames) > 1 {
				return locales.FilesConflictMultiDetail(formatConflictSummaryNames(conflictNames), len(conflictNames))
			}
			return locales.FilesConflictDetail(conflictName)
		}
		kit.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "files-conflict-backdrop",
			DialogKey:    "files-conflict-confirm",
			Width:        420,
			EstHeight:    182,
			Title:        locales.FilesConflictTitle,
			Detail:       detailFn,
			CancelKey:    "files-conflict-cancel",
			ConfirmKey:   "files-conflict-confirm-ok",
			ConfirmLabel: locales.FilesConflictReplace,
			ConfirmTone:  overlay.DialogTonePrimary,
			OnCancel: func() {
				a.host.clearConfirmConflictTab(winID)
				win.Confirms.SetFileConflict(nil)
			},
			OnConfirm: func() {
				cur := win.Confirms.PeekFileConflict()
				st := a.host.takeConfirmConflictTab(winID)
				win.Confirms.SetFileConflict(nil)
				if cur != nil {
					a.moveOrCopyFilePaths(st, cur.Srcs, cur.DstDir, cur.Cut, true)
				}
			},
		})
	})
}
