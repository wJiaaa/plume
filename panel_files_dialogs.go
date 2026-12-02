// panel_files_dialogs.go 负责文件树改名/删除与已开预览标签页的联动同步、目录打开终端与永久删除/同名替换确认弹窗。
package main

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

func (a *app) repathPreviewTabs(oldPath, newPath string) {
	cleanOld := filepath.Clean(oldPath)
	cleanNew := filepath.Clean(newPath)
	updateTab := func(tab *panelTab) {
		if tab == nil || tab.kind != panelPreview || tab.preview == nil {
			return
		}
		cur := filepath.Clean(tab.preview.path)
		if cur == cleanOld {
			tab.preview.path = cleanNew
			tab.preview.relPath = a.previewRelPath(cleanNew)
		} else if rel, err := filepath.Rel(cleanOld, cur); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			next := filepath.Join(cleanNew, rel)
			tab.preview.path = next
			tab.preview.relPath = a.previewRelPath(next)
		}
	}
	for _, tab := range a.panelTabs {
		updateTab(tab)
	}
	for _, pw := range a.panelWindows {
		if pw != nil {
			updateTab(pw.tab)
		}
	}
	a.syncCurrentSessionPanelPersistence()
}

func (a *app) closePreviewTabsUnder(c *ui.Context, removed []string) {
	isRemoved := func(p string) bool {
		cleanP := filepath.Clean(p)
		for _, r := range removed {
			cleanR := filepath.Clean(r)
			if cleanP == cleanR {
				return true
			}
			if rel, err := filepath.Rel(cleanR, cleanP); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	var toClose []int
	for _, tab := range a.panelTabs {
		if tab != nil && tab.kind == panelPreview && tab.preview != nil && isRemoved(tab.preview.path) {
			toClose = append(toClose, tab.id)
		}
	}
	for _, id := range toClose {
		a.forceClosePanelTab(c, id)
	}
	for _, pw := range append([]*panelPopoutWindow(nil), a.panelWindows...) {
		if pw != nil && pw.tab != nil && pw.tab.kind == panelPreview && pw.tab.preview != nil && isRemoved(pw.tab.preview.path) {
			a.closePanelWindow(pw, true)
		}
	}
}

func (a *app) openDirInTerminalTab(c *ui.Context, dir string) {
	if dir == "" {
		return
	}
	a.closePanelAddMenu()
	a.panelOpen = true
	a.nextPanelTabID++
	a.nextTerminalNum++
	tab := &panelTab{
		id:     a.nextPanelTabID,
		kind:   panelTerminal,
		number: a.nextTerminalNum,
		dir:    filepath.Clean(dir),
	}
	a.insertPanelTab(tab)
	a.startTerminal(tab)
	a.syncCurrentSessionPanelPersistence()
	if c != nil {
		if tab.term != nil {
			tab.handle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *app) buildFilesConfirmDialogs(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	if dc := a.fileDeleteConfirm; dc != nil && len(dc.paths) > 0 {
		a.buildConfirmDialog(c, p, confirmDialogSpec{
			backdropKey:  "files-delete-backdrop",
			dialogKey:    "files-delete-confirm",
			width:        400,
			estHeight:    172,
			title:        m.FilesDeleteConfirmTitle(),
			detail:       m.FilesDeleteConfirmDetail(filepath.Base(dc.paths[0]), len(dc.paths)),
			cancelKey:    "files-delete-cancel",
			confirmKey:   "files-delete-confirm-ok",
			confirmLabel: m.FilesDeletePermanentLabel(),
			confirmTone:  dialogToneDanger,
			onCancel:     func() { a.fileDeleteConfirm = nil },
			onConfirm:    func() { a.confirmPermanentDeleteFiles(c) },
		})
	}
	if fc := a.fileConflictConfirm; fc != nil {
		a.buildConfirmDialog(c, p, confirmDialogSpec{
			backdropKey:  "files-conflict-backdrop",
			dialogKey:    "files-conflict-confirm",
			width:        400,
			estHeight:    172,
			title:        m.FilesConflictTitle(),
			detail:       m.FilesConflictDetail(fc.name),
			cancelKey:    "files-conflict-cancel",
			confirmKey:   "files-conflict-confirm-ok",
			confirmLabel: m.FilesConflictReplace(),
			confirmTone:  dialogTonePrimary,
			onCancel:     func() { a.fileConflictConfirm = nil },
			onConfirm: func() {
				cur := a.fileConflictConfirm
				a.fileConflictConfirm = nil
				a.moveOrCopyFilePaths(c, cur.st, cur.srcs, cur.dstDir, cur.cut, true)
			},
		})
	}
}
