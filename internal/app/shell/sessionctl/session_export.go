// session_export.go 负责会话 Markdown 与 SQLite 异步导出（后台协程仅访问 *state.Runtime 与值快照）。
package sessionctl

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/infra/locales"
)

// ExportSessionMarkdown 经系统保存框导出单个会话为 Markdown。
func (s *Controller) ExportSessionMarkdown(sessionID string) {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	title := sanitizeFilename(s.SessionTitleByID(sessionID))
	rt, store, saveDlg := a.RT, a.RT.Data.Store, a.Host.SaveFileDialog
	rt.Spawn(func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportMarkdownTitle(),
			DefaultPath: title + ".md",
			Filters:     []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}},
		})
		if err != nil || dst == "" {
			return
		}
		md, err := store.ExportMarkdown(context.Background(), sessionID)
		if err == nil {
			err = deskmedia.WriteFileAtomic(dst, []byte(md), 0o644)
		}
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppExportMarkdownFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.PushToast(ui.Toast{
				Title:    locales.AppExportMarkdownDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	})
}

// ExportSessionSQLite 经系统保存框导出单个会话为独立 SQLite 文件。
func (s *Controller) ExportSessionSQLite(sessionID string) {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	title := sanitizeFilename(s.SessionTitleByID(sessionID))
	rt, store, saveDlg := a.RT, a.RT.Data.Store, a.Host.SaveFileDialog
	rt.Spawn(func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportSQLiteTitle(),
			DefaultPath: title + ".db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportSessionSQLite(context.Background(), sessionID, dst)
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppExportSQLiteFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.PushToast(ui.Toast{
				Title:    locales.AppExportSQLiteDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	})
}

// ExportAllSQLite 导出整个会话库。
func (s *Controller) ExportAllSQLite() {
	a := s.App
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || a.Host.SaveFileDialog == nil {
		return
	}
	rt, store, saveDlg := a.RT, a.RT.Data.Store, a.Host.SaveFileDialog
	rt.Spawn(func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportAllTitle(),
			DefaultPath: "plume-sessions.db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportAllSQLite(context.Background(), dst)
		rt.Dispatch(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppExportAllFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.PushToast(ui.Toast{
				Title:    locales.AppExportAllDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	})
}

func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "", "\"", "", "<", "", ">", "", "|", "-")
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" {
		return "session"
	}
	return clean
}
