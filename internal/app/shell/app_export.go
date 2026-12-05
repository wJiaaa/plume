// app_export.go 负责会话 Markdown/SQLite 导出以及文件附件选择与剪贴板图片粘贴。
package shell

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
)

// exportSessionMarkdown 经系统保存框导出单个会话为 Markdown。
func (a *app) exportSessionMarkdown(sessionID string) {
	if a.Store == nil || a.SaveFileDialog == nil {
		return
	}
	title := sanitizeFilename(a.sessionTitleByID(sessionID))
	store, saveDlg, update := a.Store, a.SaveFileDialog, a.Update
	go func() {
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
		update(func() {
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
	}()
}

// exportSessionSQLite 经系统保存框导出单个会话为独立 SQLite 文件。
func (a *app) exportSessionSQLite(sessionID string) {
	if a.Store == nil || a.SaveFileDialog == nil {
		return
	}
	title := sanitizeFilename(a.sessionTitleByID(sessionID))
	store, saveDlg, update := a.Store, a.SaveFileDialog, a.Update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportSQLiteTitle(),
			DefaultPath: title + ".db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportSessionSQLite(context.Background(), sessionID, dst)
		update(func() {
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
	}()
}

// exportAllSQLite 导出整个会话库。
func (a *app) exportAllSQLite() {
	if a.Store == nil || a.SaveFileDialog == nil {
		return
	}
	store, saveDlg, update := a.Store, a.SaveFileDialog, a.Update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportAllTitle(),
			DefaultPath: "plume-sessions.db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportAllSQLite(context.Background(), dst)
		update(func() {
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
	}()
}

func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "", "\"", "", "<", "", ">", "", "|", "-")
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" {
		return "session"
	}
	return clean
}

// addAttachmentsFromDialog 弹系统文件选择框添加图片、文本或任意本地文件附件（默认当前激活窗格）。
func (a *app) addAttachmentsFromDialog() {
	a.addAttachmentsFromDialogFor(a.ActivePane())
}

// addAttachmentsFromDialogFor 弹系统文件选择框为指定窗格添加本地文件附件。
func (a *app) addAttachmentsFromDialogFor(cp *state.ChatPane) {
	if a.OpenFileDialog == nil {
		return
	}
	target := cp
	openDlg, update := a.OpenFileDialog, a.Update
	go func() {
		paths, err := openDlg(mygo.OpenDialogOptions{
			Title:    locales.AppAttachDialogTitle(),
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: locales.AppFileFilterAllFiles(), Extensions: []string{"*"}},
				{Name: locales.AppFileFilterMediaAndText(), Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "pdf", "docx", "odt", "pptx", "odp", "xlsx", "xlsm", "xlsb", "ods", "zip", "txt", "md", "go", "ts", "tsx", "js", "json", "yaml", "yml", "py", "rs", "sh", "css", "html", "sql", "csv"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		update(func() { a.attachFilePathsFor(target, paths) })
	}()
}

// attachFilePaths 把拖拽或选中的本地路径加载为当前激活窗格待发附件。
func (a *app) attachFilePaths(paths []string) {
	a.attachFilePathsFor(a.ActivePane(), paths)
}

// attachFilePathsFor 把拖拽或选中的本地路径加载为指定窗格待发附件，并在光标处同步插入内联芯片。
func (a *app) attachFilePathsFor(cp *state.ChatPane, paths []string) {
	if cp == nil {
		cp = a.ActivePane()
	}
	if len(paths) > kit.MaxAttachmentBatchCount {
		a.PushToast(ui.Toast{
			Title: locales.ChatAttachmentTooManyToast(kit.MaxAttachmentBatchCount, len(paths)-kit.MaxAttachmentBatchCount),
			Type:  "warning",
		})
		paths = paths[:kit.MaxAttachmentBatchCount]
	}
	var added []state.PendingAttachment
	for _, p := range paths {
		att, err := deskmedia.LoadFileAttachment(&a.App, p)
		if err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			continue
		}
		added = append(added, att)
	}
	if len(added) > 0 {
		chatcomposer.AttachPendingAttachmentsFor(&a.App, cp, added, "")
		if cp != nil && !a.IsLegacyPrimaryPane(cp) {
			cp.Composer.PendingFocus = true
		} else {
			a.PendingFocus = true
		}
		if cp != nil && (cp.IsChild() || cp.IsPopout()) && a.Bus.NotifyPopoutWindows != nil {
			a.Bus.NotifyPopoutWindows()
		}
	}
}

// tryPasteClipboardImage 尝试从系统剪贴板读取文件或图片并添加到当前激活窗格；无附件返回 false。
func (a *app) tryPasteClipboardImage() bool {
	return a.tryPasteClipboardImageFor(a.ActivePane())
}

// tryPasteClipboardImageFor 尝试从系统剪贴板读取本地文件或图片并添加到指定窗格（在光标处落下内联芯片）。
// 先检查文件列表再检查位图，避免 macOS 访达复制非图片文件时把文件图标 TIFF 误贴成图片。
func (a *app) tryPasteClipboardImageFor(cp *state.ChatPane) bool {
	if cp == nil {
		cp = a.ActivePane()
	}
	if a.ReadClipboardFiles != nil {
		if paths, err := a.ReadClipboardFiles(); err == nil && len(paths) > 0 {
			a.attachFilePathsFor(cp, paths)
			return true
		}
	}
	if a.ReadClipboardImage == nil {
		return false
	}
	raw := a.ReadClipboardImage()
	if len(raw) == 0 {
		return false
	}
	att, err := deskmedia.SaveImageAttachment(&a.App, "", raw, "")
	if err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return true
	}
	chatcomposer.AttachPendingAttachmentsFor(&a.App, cp, []state.PendingAttachment{att}, "")
	if cp != nil && (cp.IsChild() || cp.IsPopout()) && a.Bus.NotifyPopoutWindows != nil {
		a.Bus.NotifyPopoutWindows()
	}
	return true
}
