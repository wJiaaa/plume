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

// addAttachmentsFromDialog 弹系统文件选择框添加图片、文本或任意本地文件附件。
func (a *app) addAttachmentsFromDialog() {
	if a.OpenFileDialog == nil {
		return
	}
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
		update(func() { a.attachFilePaths(paths) })
	}()
}

// attachFilePaths 把拖拽或选中的本地路径加载为待发附件，并在输入框光标处同步插入内联芯片。
func (a *app) attachFilePaths(paths []string) {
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
		chatcomposer.AttachPendingAttachments(&a.App, added, "")
		a.PendingFocus = true
	}
}

// tryPasteClipboardImage 尝试从系统剪贴板读取图片并添加为附件（在光标处落下内联芯片）；
// 若剪贴板里没有图片返回 false，交还默认文本粘贴。
func (a *app) tryPasteClipboardImage() bool {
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
	chatcomposer.AttachPendingAttachments(&a.App, []state.PendingAttachment{att}, "")
	return true
}
