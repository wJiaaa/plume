// session_attach.go 负责系统文件选择框、拖拽路径与剪贴板图片/文件的附件接入。
package sessionctl

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
)

// AddAttachmentsFromDialog 弹系统文件选择框添加图片、文本或任意本地文件附件（默认当前激活窗格）。
func (s *Controller) AddAttachmentsFromDialog() {
	s.AddAttachmentsFromDialogFor(s.App.ActivePane())
}

// AddAttachmentsFromDialogFor 弹系统文件选择框为指定窗格添加本地文件附件。
func (s *Controller) AddAttachmentsFromDialogFor(cp *state.ChatPane) {
	a := s.App
	if a.Host.OpenFileDialog == nil {
		return
	}
	target := cp
	openDlg, rt := a.Host.OpenFileDialog, a.RT
	go func() {
		paths, err := openDlg(mygo.OpenDialogOptions{
			Title:    locales.AppAttachDialogTitle(),
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: locales.AppFileFilterAllFiles(), Extensions: []string{"*"}},
				{
					Name: locales.AppFileFilterMediaAndText(),
					Extensions: []string{
						"png", "jpg", "jpeg", "gif", "webp",
						"pdf", "docx", "odt", "pptx", "odp",
						"xlsx", "xlsm", "xlsb", "ods", "zip",
						"txt", "md", "go", "ts", "tsx", "js",
						"json", "yaml", "yml", "py", "rs", "sh",
						"css", "html", "sql", "csv",
					},
				},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		rt.Dispatch(func() { s.AttachFilePathsFor(target, paths) })
	}()
}

// AttachFilePaths 把拖拽或选中的本地路径加载为当前激活窗格待发附件。
func (s *Controller) AttachFilePaths(paths []string) {
	s.AttachFilePathsFor(s.App.ActivePane(), paths)
}

// AttachFilePathsFor 把拖拽或选中的本地路径加载为指定窗格待发附件，并在光标处同步插入内联芯片。
func (s *Controller) AttachFilePathsFor(cp *state.ChatPane, paths []string) {
	a := s.App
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
	var asyncImgFiles []struct{ id, path string }
	for _, p := range paths {
		if a.RT.HasDispatch() && deskmedia.ShouldAttachImageFileAsync(p) {
			ph := deskmedia.PreparePendingImagePlaceholder(a, "", p)
			added = append(added, ph)
			asyncImgFiles = append(asyncImgFiles, struct{ id, path string }{ph.Id, p})
			continue
		}
		att, err := deskmedia.LoadFileAttachment(a, p)
		if err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			continue
		}
		added = append(added, att)
	}
	if len(added) > 0 {
		if cp != nil && !a.IsLegacyPrimaryPane(cp) {
			cp.Composer.PendingFocus = true
		} else {
			a.Composer.PendingFocus = true
		}
		chatcomposer.AttachPendingAttachmentsFor(a, s.ChatComposer, cp, added, "")
		if cp != nil && (cp.IsChild() || cp.IsPopout()) {
			deskwin.NotifyPopoutWindows(a)
		}
	}
	for _, item := range asyncImgFiles {
		targetPane := cp
		deskmedia.StartAsyncImageFile(a, item.id, item.path, func(res deskmedia.AsyncImageResult) {
			s.finishAsyncImageAttachment(targetPane, res)
		})
	}
}

func (s *Controller) finishAsyncImageAttachment(cp *state.ChatPane, res deskmedia.AsyncImageResult) {
	a := s.App
	updateSlice := func(list []state.PendingAttachment) ([]state.PendingAttachment, bool) {
		for i := range list {
			if list[i].Id != res.AttachmentID {
				continue
			}
			if res.Err != nil {
				return append(list[:i], list[i+1:]...), true
			}
			list[i].Name = res.Name
			list[i].MediaType = res.MediaType
			list[i].MediaPath = res.MediaPath
			list[i].SourcePath = res.SourcePath
			list[i].Loading = false
			return list, true
		}
		return list, false
	}
	changed := false
	if cp != nil && !a.IsLegacyPrimaryPane(cp) {
		cp.Composer.Attachments, changed = updateSlice(cp.Composer.Attachments)
	} else {
		a.Composer.Attachments, changed = updateSlice(a.Composer.Attachments)
	}
	if !changed {
		for sid, d := range a.Drafts {
			if next, ok := updateSlice(d.Attachments); ok {
				d.Attachments = next
				a.Drafts[sid] = d
				changed = true
				break
			}
		}
	}
	if res.Err != nil {
		a.PushToast(ui.Toast{Title: res.Err.Error(), Type: "error"})
	}
	if changed {
		a.Signals.Notify(kit.DomainComposer)
		if cp != nil && (cp.IsChild() || cp.IsPopout()) {
			deskwin.NotifyPopoutWindows(a)
		}
	}
}

// TryPasteClipboardImage 尝试从系统剪贴板读取文件或图片并添加到当前激活窗格；无附件返回 false。
func (s *Controller) TryPasteClipboardImage() bool {
	return s.TryPasteClipboardImageFor(s.App.ActivePane())
}

// TryPasteClipboardImageFor 尝试从系统剪贴板读取本地文件或图片并添加到指定窗格（在光标处落下内联芯片）。
// 先检查文件列表再检查位图，避免 macOS 访达复制非图片文件时把文件图标 TIFF 误贴成图片。
func (s *Controller) TryPasteClipboardImageFor(cp *state.ChatPane) bool {
	a := s.App
	if cp == nil {
		cp = a.ActivePane()
	}
	if a.Host.ReadClipboardFiles != nil {
		if paths, err := a.Host.ReadClipboardFiles(); err == nil && len(paths) > 0 {
			s.AttachFilePathsFor(cp, paths)
			return true
		}
	}
	if a.Host.ReadClipboardImage == nil {
		return false
	}
	raw := a.Host.ReadClipboardImage()
	if len(raw) == 0 {
		return false
	}
	if a.RT.HasDispatch() && len(raw) > deskmedia.AsyncImageThresholdBytes {
		ph := deskmedia.PreparePendingImagePlaceholder(a, "", "")
		chatcomposer.AttachPendingAttachmentsFor(a, s.ChatComposer, cp, []state.PendingAttachment{ph}, "")
		if cp != nil && (cp.IsChild() || cp.IsPopout()) {
			deskwin.NotifyPopoutWindows(a)
		}
		targetPane := cp
		deskmedia.StartAsyncImageBytes(a, ph.Id, "", raw, "", func(res deskmedia.AsyncImageResult) {
			s.finishAsyncImageAttachment(targetPane, res)
		})
		return true
	}
	att, err := deskmedia.SaveImageAttachment(a, "", raw, "")
	if err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return true
	}
	chatcomposer.AttachPendingAttachmentsFor(a, s.ChatComposer, cp, []state.PendingAttachment{att}, "")
	if cp != nil && (cp.IsChild() || cp.IsPopout()) {
		deskwin.NotifyPopoutWindows(a)
	}
	return true
}
