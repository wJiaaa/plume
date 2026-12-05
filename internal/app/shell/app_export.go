// app_export.go 负责会话 Markdown/SQLite 导出以及文件附件选择与剪贴板图片粘贴。
package shell

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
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

// validateSafeExternalURL 严格校验外链协议，仅放行具备有效 Host 的 http:// 与 https://，拦截 file://、smb://、UNC 与脚本协议。
func validateSafeExternalURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("empty external url")
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("blocked unsafe external url: %q", trimmed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid external url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("blocked unsafe url scheme %q: only http/https allowed", u.Scheme)
	}
	if strings.TrimSpace(u.Host) == "" {
		return "", fmt.Errorf("invalid external url without host: %q", trimmed)
	}
	return trimmed, nil
}

// defaultOpenExternalURL 是 Bus.OpenURL 的安全兜底实现，放行前强制校验 http/https。
func (a *app) defaultOpenExternalURL(rawURL, _ string, _ bool) error {
	cleanURL, err := validateSafeExternalURL(rawURL)
	if err != nil {
		return err
	}
	if a.OpenExternalURL != nil {
		return a.OpenExternalURL(cleanURL)
	}
	if a.Bus.MainWindow != nil && a.Bus.MainWindow() != nil {
		return mygo.Shell.OpenExternal(cleanURL)
	}
	return nil
}

// hasAnyWindowFocused 判断主窗口或任意独立会话窗/面板弹出窗是否正处于前台焦点。
func (a *app) hasAnyWindowFocused() bool {
	if a.IsWindowFocused != nil && a.IsWindowFocused() {
		return true
	}
	return deskwin.HasFocusedPopoutWindow(&a.App)
}

func mergeComposerDraftText(existing, incoming string, appendMode bool) string {
	if incoming == "" {
		return existing
	}
	if !appendMode || strings.TrimSpace(existing) == "" {
		return incoming
	}
	if strings.HasSuffix(existing, "\n") || strings.HasPrefix(incoming, "\n") {
		return existing + incoming
	}
	return existing + "\n" + incoming
}

// applyComposerDraft 精准定位目标会话的主屏、双分屏副屏、独立会话窗或离线草稿槽，写入文本与附件并聚焦输入框。
func (a *app) applyComposerDraft(sessionID, text string, appendMode bool, attachPaths []string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = strings.TrimSpace(a.ActiveSessionID())
	}
	shouldSetText := !(text == "" && (appendMode || len(attachPaths) > 0))
	applyText := func(dst *pane.ComposerDraftState) {
		if !shouldSetText {
			return
		}
		next := mergeComposerDraftText(dst.Input, text, appendMode)
		dst.Input = next
		dst.PendingDraft = next
		dst.PendingDraftSet = true
	}

	if sid != "" && a.SessionWindows != nil {
		if sw := a.SessionWindows[sid]; sw != nil && !sw.Closing {
			cp := sw.EnsurePane()
			applyText(&cp.Composer.ComposerDraftState)
			cp.Composer.PendingFocus = true
			cp.Composer.PendingFocusEnd = true
			if len(attachPaths) > 0 {
				a.attachFilePathsFor(cp, attachPaths)
			}
			sw.InputDirty = true
			deskwin.SyncSessionWindowDraftByID(&a.App, sid)
			if sw.Win != nil {
				sw.Win.Focus()
				sw.Win.Update(func() {})
			}
			return
		}
	}

	var targetPane *state.ChatPane
	for _, vp := range a.VisiblePanes() {
		if vp != nil && strings.TrimSpace(vp.SessionID) == sid {
			targetPane = vp
			break
		}
	}
	if targetPane == nil && sid == strings.TrimSpace(a.CurrentID) {
		if active := a.ActivePane(); active != nil && (!a.Panes.IsSplit() || strings.TrimSpace(active.SessionID) == sid) {
			targetPane = active
		}
	}
	if targetPane != nil {
		dst := &targetPane.Composer.ComposerDraftState
		if a.IsLegacyPrimaryPane(targetPane) {
			dst = &a.ComposerDraftState
		}
		applyText(dst)
		dst.PendingFocus = true
		dst.PendingFocusEnd = true
		if len(attachPaths) > 0 {
			a.attachFilePathsFor(targetPane, attachPaths)
		}
		if a.Panes.IsSplit() {
			a.Panes.SetActive(targetPane.ID)
		}
		if sid != "" {
			if a.Drafts == nil {
				a.Drafts = map[string]state.SessionDraft{}
			}
			snap := state.SessionDraft{
				Text:        dst.Input,
				Attachments: append([]state.PendingAttachment(nil), dst.Attachments...),
				Quotes:      append([]state.DraftQuote(nil), dst.Quotes...),
			}
			a.Drafts[sid] = snap
			a.SessionUIEntryFor(sid).Draft = snap
		}
		if a.Update != nil {
			a.Update(func() {})
		}
		return
	}

	if a.Drafts == nil {
		a.Drafts = map[string]state.SessionDraft{}
	}
	d := a.Drafts[sid]
	if shouldSetText {
		d.Text = mergeComposerDraftText(d.Text, text, appendMode)
	}
	for _, p := range attachPaths {
		att, err := deskmedia.LoadFileAttachment(&a.App, p)
		if err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			continue
		}
		d.Attachments = append(d.Attachments, att)
	}
	a.Drafts[sid] = d
	a.SessionUIEntryFor(sid).Draft = d
	if a.Update != nil {
		a.Update(func() {})
	}
}
