// panel_files_dialogs.go 负责文件树改名/删除与已开预览标签页的联动同步、目录打开终端与永久删除/同名替换确认弹窗。
package files

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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
			tab.Preview.RelPath = a.host.PreviewRelPath(cleanNew)
		} else if rel, err := filepath.Rel(cleanOld, cur); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			next := filepath.Join(cleanNew, rel)
			tab.Preview.Path = next
			tab.Preview.RelPath = a.host.PreviewRelPath(next)
		}
	}
	for _, tab := range a.Panels.PanelTabs {
		updateTab(tab)
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil {
			updateTab(pw.Tab)
		}
	}
	if a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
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
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && tab.Kind == state.PanelPreview && tab.Preview != nil && isRemoved(tab.Preview.Path) {
			toClose = append(toClose, tab.Id)
		}
	}
	for _, id := range toClose {
		a.host.ForceClosePanelTab(c, id)
	}
	for _, pw := range append([]*state.PanelPopoutWindow(nil), a.Panels.PanelWindows...) {
		if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelPreview && pw.Tab.Preview != nil && isRemoved(pw.Tab.Preview.Path) {
			a.host.ClosePanelWindow(pw, true)
		}
	}
}

var sendTerminalCD = func(tab *state.PanelTab, cmdline string) bool {
	if tab == nil || tab.Term == nil || cmdline == "" {
		return false
	}
	tab.Term.Send([]byte(cmdline + "\r"))
	return true
}

func (a *view) findReusableTerminalTab() *state.PanelTab {
	isLive := func(t *state.PanelTab) bool {
		return t != nil && t.Kind == state.PanelTerminal && !t.Exited && t.Term != nil
	}
	if cur := a.ActivePanelTab(); isLive(cur) {
		return cur
	}
	for _, t := range a.Panels.PanelTabs {
		if isLive(t) {
			return t
		}
	}
	return nil
}

func detectFilesTerminalShellKind(tab *state.PanelTab) string {
	classify := func(raw string) string {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "" {
			return ""
		}
		if strings.Contains(s, "powershell") || strings.Contains(s, "pwsh") {
			return "powershell"
		}
		if strings.Contains(s, "cmd.exe") || s == "cmd" || strings.HasSuffix(s, `\cmd`) || strings.HasSuffix(s, "/cmd") {
			return "cmd"
		}
		if strings.Contains(s, "git bash") || strings.Contains(s, "mingw") {
			return "posix"
		}
		base := strings.TrimSuffix(filepath.Base(strings.ReplaceAll(s, `\`, "/")), ".exe")
		switch base {
		case "pwsh", "powershell":
			return "powershell"
		case "cmd":
			return "cmd"
		case "bash", "zsh", "sh", "dash", "fish", "ksh":
			return "posix"
		}
		return ""
	}
	if tab != nil {
		if k := classify(tab.Title); k != "" {
			return k
		}
		if tab.Term != nil {
			if k := classify(tab.Term.Title()); k != "" {
				return k
			}
		}
		if k := classify(tab.CustomTitle); k != "" {
			return k
		}
	}
	for _, envVal := range []string{os.Getenv("PLUME_SHELL"), os.Getenv("SHELL")} {
		if k := classify(envVal); k != "" {
			return k
		}
	}
	if runtime.GOOS == "windows" {
		if k := classify(os.Getenv("COMSPEC")); k != "" {
			return k
		}
		return "powershell"
	}
	return "posix"
}

func formatShellCDCommand(dir, shellKind string) string {
	clean := filepath.Clean(dir)
	switch strings.ToLower(strings.TrimSpace(shellKind)) {
	case "powershell", "pwsh":
		return "Set-Location -LiteralPath '" + strings.ReplaceAll(clean, "'", "''") + "'"
	case "cmd":
		return fmt.Sprintf(`cd /d "%s"`, strings.ReplaceAll(clean, `"`, `\"`))
	default:
		return "cd -- '" + strings.ReplaceAll(clean, "'", `'\''`) + "'"
	}
}

func (a *view) openDirInTerminalTab(c *ui.Context, dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	cleanDir := filepath.Clean(dir)
	a.ClosePanelAddMenu()
	a.Panels.PanelOpen = true
	if existing := a.findReusableTerminalTab(); existing != nil {
		a.DropActiveStartTab()
		a.Panels.ActivePanelTabID = existing.Id
		existing.Dir = cleanDir
		cdCmd := formatShellCDCommand(cleanDir, detectFilesTerminalShellKind(existing))
		sendTerminalCD(existing, cdCmd)
		if a.host.SyncCurrentSessionPanelPersistence != nil {
			a.host.SyncCurrentSessionPanelPersistence()
		}
		if c != nil {
			existing.Handle.Focus(c)
			c.Invalidate()
		}
		return
	}
	a.Panels.NextPanelTabID++
	a.Panels.NextTerminalNum++
	tab := &state.PanelTab{
		Id:     a.Panels.NextPanelTabID,
		Kind:   state.PanelTerminal,
		Number: a.Panels.NextTerminalNum,
		Dir:    cleanDir,
	}
	a.InsertPanelTab(tab)
	if a.host.StartTerminal != nil {
		a.host.StartTerminal(tab)
	}
	if a.host.SyncCurrentSessionPanelPersistence != nil {
		a.host.SyncCurrentSessionPanelPersistence()
	}
	if c != nil {
		if tab.Term != nil {
			tab.Handle.Focus(c)
		}
		c.Invalidate()
	}
}

func (a *view) buildFilesConfirmDialogs(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	if dc := a.Overlays.FileDeleteConfirm; dc != nil && len(dc.Paths) > 0 {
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
			OnCancel:     func() { a.Overlays.FileDeleteConfirm = nil },
			OnConfirm:    func() { a.confirmPermanentDeleteFiles(c) },
		})
	}
	if fc := a.Overlays.FileConflictConfirm; fc != nil {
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
			OnCancel:     func() { a.Overlays.FileConflictConfirm = nil },
			OnConfirm: func() {
				cur := a.Overlays.FileConflictConfirm
				a.Overlays.FileConflictConfirm = nil
				a.moveOrCopyFilePaths(c, cur.St, cur.Srcs, cur.DstDir, cur.Cut, true)
			},
		})
	}
}
