// panel_files_dialogs.go 负责文件树改名/删除与已开预览标签页的联动同步、目录打开终端与永久删除/同名替换确认弹窗。
package files

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) repathPreviewTabs(oldPath, newPath string) {
	cleanOld := filepath.Clean(oldPath)
	cleanNew := filepath.Clean(newPath)
	updateTab := func(tab *state.PanelTab) {
		if tab == nil || tab.Kind != state.PanelPreview || tab.Preview == nil {
			return
		}
		cur := filepath.Clean(tab.Preview.Path)
		if cur == cleanOld {
			tab.Preview.Path = cleanNew
			tab.Preview.RelPath = a.Bus.PreviewRelPath(cleanNew)
		} else if rel, err := filepath.Rel(cleanOld, cur); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			next := filepath.Join(cleanNew, rel)
			tab.Preview.Path = next
			tab.Preview.RelPath = a.Bus.PreviewRelPath(next)
		}
	}
	for _, tab := range a.PanelTabs {
		updateTab(tab)
	}
	for _, pw := range a.PanelWindows {
		if pw != nil {
			updateTab(pw.Tab)
		}
	}
	a.Bus.SyncCurrentSessionPanelPersistence()
}

func (a *view) closePreviewTabsUnder(c *ui.Context, removed []string) {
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
	for _, tab := range a.PanelTabs {
		if tab != nil && tab.Kind == state.PanelPreview && tab.Preview != nil && isRemoved(tab.Preview.Path) {
			toClose = append(toClose, tab.Id)
		}
	}
	for _, id := range toClose {
		a.Bus.ForceClosePanelTab(c, id)
	}
	for _, pw := range append([]*state.PanelPopoutWindow(nil), a.PanelWindows...) {
		if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelPreview && pw.Tab.Preview != nil && isRemoved(pw.Tab.Preview.Path) {
			a.Bus.ClosePanelWindow(pw, true)
		}
	}
}

func (a *view) openDirInTerminalTab(c *ui.Context, dir string) {
	if dir == "" {
		return
	}
	a.ClosePanelAddMenu()
	a.PanelOpen = true
	a.NextPanelTabID++
	a.NextTerminalNum++
	tab := &state.PanelTab{
		Id:     a.NextPanelTabID,
		Kind:   state.PanelTerminal,
		Number: a.NextTerminalNum,
		Dir:    filepath.Clean(dir),
	}
	a.InsertPanelTab(tab)
	a.Bus.StartTerminal(tab)
	a.Bus.SyncCurrentSessionPanelPersistence()
	if c != nil {
		if tab.Term != nil {
			tab.Handle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *view) buildFilesConfirmDialogs(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	if dc := a.FileDeleteConfirm; dc != nil && len(dc.Paths) > 0 {
		kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
			BackdropKey:  "files-delete-backdrop",
			DialogKey:    "files-delete-confirm",
			Width:        400,
			EstHeight:    172,
			Title:        m.FilesDeleteConfirmTitle(),
			Detail:       m.FilesDeleteConfirmDetail(filepath.Base(dc.Paths[0]), len(dc.Paths)),
			CancelKey:    "files-delete-cancel",
			ConfirmKey:   "files-delete-confirm-ok",
			ConfirmLabel: m.FilesDeletePermanentLabel(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel:     func() { a.FileDeleteConfirm = nil },
			OnConfirm:    func() { a.confirmPermanentDeleteFiles(c) },
		})
	}
	if fc := a.FileConflictConfirm; fc != nil {
		kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
			BackdropKey:  "files-conflict-backdrop",
			DialogKey:    "files-conflict-confirm",
			Width:        400,
			EstHeight:    172,
			Title:        m.FilesConflictTitle(),
			Detail:       m.FilesConflictDetail(fc.Name),
			CancelKey:    "files-conflict-cancel",
			ConfirmKey:   "files-conflict-confirm-ok",
			ConfirmLabel: m.FilesConflictReplace(),
			ConfirmTone:  kit.DialogTonePrimary,
			OnCancel:     func() { a.FileConflictConfirm = nil },
			OnConfirm: func() {
				cur := a.FileConflictConfirm
				a.FileConflictConfirm = nil
				a.moveOrCopyFilePaths(c, cur.St, cur.Srcs, cur.DstDir, cur.Cut, true)
			},
		})
	}
}
