// gallery_editbar.go 实现画廊详情底部的改图输入条与发往原会话逻辑：
// 对齐旧版 Electron EditBar.tsx 与 gallery/actions.ts：左侧标注按钮、标注副本缩略图及移除钮、
// 单行改图输入（Esc 退焦 / Enter 发送）、右侧 28×28 发送/停止切换钮，以及目标会话草稿保护与改图结果自动切图。
package image

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildGalleryEditBar(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	running bool,
) {
	hasMarked := len(p.markedPNG) > 0
	placeholder := m.GalleryEditPlaceholder()
	if hasMarked {
		placeholder = m.GalleryEditMarkedPlaceholder()
	}
	ready := strings.TrimSpace(p.editDraft) != "" || hasMarked

	ui.Row(c.Key("gallery-editbar")).FillWidth().MaxWidth(600).Padding(6, 6, 6, 8).Gap(6).
		AlignItems(ui.Center).Radius(pal.RCard).Background(pal.Card).Border(1, pal.Line).Children(func() {
		action.IconButton(c, pal, action.IconSpec{
			Key:        "gallery-annotate",
			Icon:       icons.PenLine,
			Size:       theme.HeightMD,
			IconSize:   16,
			Tone:       action.IconToneMuted,
			ShrinkZero: true,
			Label:      m.GalleryAnnotate(),
			Tooltip:    m.GalleryAnnotate(),
			OnClick:    func() { p.openGalleryAnnotate(entry) },
		})

		if hasMarked {
			ui.Box(c.Key("gallery-marked-wrap")).Size(32, 32).Shrink(0).Children(func() {
				ui.Box(c.Key("gallery-marked-img")).Size(32, 32).Radius(pal.RBtn).
					Border(1, pal.Line).Background(pal.Elevated).Clip().Children(func() {
					if p.markedBmp != nil {
						ui.Image(c, p.markedBmp).Absolute().Fill().Fit(ui.Cover)
					} else {
						ui.Box(c).Absolute().Fill().Center().Children(func() {
							ui.Icon(c, icons.Images).Size(14, 14).TextColor(pal.InkFaint)
						})
					}
				})
				unmark := ui.ButtonBase(c.Key("gallery-unmark")).Absolute().Top(-6).Right(-6).
					Size(16, 16).Radius(8).Background(pal.Ink).Center().Cursor(ui.CursorPointer).
					Label(m.GalleryUnmark()).Tooltip(m.GalleryUnmark())
				unmark.Children(func() {
					ui.Icon(c, icons.Close).Size(10, 10).TextColor(pal.Shell)
				})
				unmark.OnClick(p.clearMarkedImage)
			})
		}

		inp := ui.TextInputBase(c.Key("gallery-edit-words"), &p.editDraft).
			Grow(1).MinWidth(0).Padding(0, 6).
			FontSize(theme.FontBody).TextColor(pal.Ink).PlaceholderColor(pal.InkFaint).
			Placeholder(placeholder).Label(placeholder).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
			Bind(&p.editHandle)
		inp.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				p.editHandle.CancelFocus(c)
				p.detailBackHandle.Focus(c)
				return true
			}
			if k.Mods == 0 && k.Key == ui.KeyEnter {
				words := k.Text()
				p.editDraft = words
				if strings.TrimSpace(words) == "" && len(p.markedPNG) == 0 {
					return true
				}
				if p.submitGalleryEdit(m, entry, words) {
					k.SetText("")
					p.editDraft = ""
				}
				return true
			}
			return false
		})

		actBtn := ui.ButtonBase(c.Key("gallery-edit-action")).Size(28, 28).Radius(pal.RBtn).Shrink(0).Center()
		switch {
		case running:
			bg := pal.Elevated
			if actBtn.Hovered() {
				bg = pal.CardHover
			}
			pal.Hover(actBtn.Background(bg)).Cursor(ui.CursorPointer).
				Label(m.CommonStop()).Tooltip(m.CommonStop())
			actBtn.Children(func() {
				ui.Icon(c, icons.Stop).Size(18, 18).TextColor(pal.Ink)
			})
			actBtn.OnClick(func() {
				if p.shellHost.StopSession != nil && strings.TrimSpace(entry.Record.SessionID) != "" {
					p.shellHost.StopSession(entry.Record.SessionID)
				}
			})
		case ready:
			bg := pal.Ink
			if actBtn.Hovered() {
				bg = pal.Ink.Alpha(0.80)
			}
			pal.Hover(actBtn.Background(bg)).Cursor(ui.CursorPointer).
				Label(m.GalleryEditSend()).Tooltip(m.GalleryEditSend())
			actBtn.Children(func() {
				ui.Icon(c, icons.Send).Size(15, 15).TextColor(pal.Shell)
			})
			actBtn.OnClick(func() {
				p.submitGalleryEdit(m, entry, p.editDraft)
			})
		default:
			actBtn.Background(pal.CardHover.Alpha(0.70)).Disabled(true).
				Label(m.GalleryEditSend()).Tooltip(m.GalleryEditSend())
			actBtn.Children(func() {
				ui.Icon(c, icons.Send).Size(15, 15).TextColor(pal.InkFaint)
			})
		}
	})
}

// submitGalleryEdit 将改图指令与原图（或标注副本）送回所属对话：
// 失败时保留草稿；目标会话无草稿且视图就绪、有文字指令时直接发出并登记 awaitEdit；
// 目标会话已有草稿或仅有标注副本时仅追加到输入框不覆盖用户草稿也不误发。
func (p *Plugin) submitGalleryEdit(m locales.Messages, entry domain.GalleryEntry, rawWords string) bool {
	if p.app == nil {
		return false
	}
	text := strings.TrimSpace(rawWords)
	if text == "" && len(p.markedPNG) == 0 {
		return false
	}

	attachMedia, attachFull, mimeType, ok := p.prepareGalleryEditAttachment(m, entry)
	if !ok {
		return false
	}

	sid := strings.TrimSpace(entry.Record.SessionID)
	if !p.galleryTargetSessionExists(sid) {
		p.app.PushToast(ui.Toast{Title: m.GalleryConversationGone(), Type: "error"})
		return false
	}

	var targetView *state.SessionView
	if p.app.Views != nil {
		targetView = p.app.Views[sid]
	}

	if text != "" && !p.sessionHasNonEmptyDraft(sid) && targetView != nil && !targetView.Loading && p.shellHost.SendMessageToViewWithDelivery != nil {
		p.awaitEditFrom = entry.Record.MediaPath
		p.awaitEditSince = time.Now()
		p.editDraft = ""
		p.clearMarkedImage()
		p.app.Overlays.ActivePluginRailPage = ""
		if p.shellHost.OpenSession != nil {
			p.shellHost.OpenSession(sid)
		}
		att := state.PendingAttachment{
			IsImage:    true,
			Name:       filepath.Base(attachMedia),
			MediaPath:  attachMedia,
			MediaType:  mimeType,
			SourcePath: attachFull,
		}
		p.shellHost.SendMessageToViewWithDelivery(targetView, false, text, []state.PendingAttachment{att}, nil, commands.DeliveryDefault, false)
		p.requestRepaint()
		return true
	}

	p.editDraft = ""
	p.clearMarkedImage()
	p.app.Overlays.ActivePluginRailPage = ""
	if p.shellHost.OpenSession != nil {
		p.shellHost.OpenSession(sid)
	}
	if p.shellHost.ApplyComposerDraft != nil {
		p.shellHost.ApplyComposerDraft(sid, text, true, []string{attachFull})
	} else {
		if p.shellHost.AttachFilePaths != nil {
			p.shellHost.AttachFilePaths([]string{attachFull})
		}
		if text != "" {
			next := text
			if strings.TrimSpace(p.app.Composer.Input) != "" {
				next = strings.TrimRight(p.app.Composer.Input, "\n") + "\n" + text
			}
			p.app.Composer.Input = next
			p.app.Composer.PendingDraft = next
			p.app.Composer.PendingDraftSet = true
			p.app.Composer.PendingFocusEnd = true
			p.app.Composer.PendingFocus = true
		}
	}
	p.requestRepaint()
	return true
}

func (p *Plugin) prepareGalleryEditAttachment(m locales.Messages, entry domain.GalleryEntry) (media, full, mimeType string, ok bool) {
	if len(p.markedPNG) > 0 {
		savedName, w, h, resolvedMIME, err := domain.SaveContentAddressed(p.resolveDataDir(nil), p.markedPNG, "image/png")
		if err != nil {
			p.app.PushToast(ui.Toast{Title: m.GalleryUnreadable(), Type: "error"})
			return "", "", "", false
		}
		if st := p.Store(); st != nil {
			_ = st.EnsureGiven(domain.Record{
				Kind:            domain.RecordKindGiven,
				SessionID:       entry.Record.SessionID,
				ParentSessionID: entry.Record.ParentSessionID,
				SessionTitle:    p.liveSessionTitle(entry.Record),
				ProjectName:     p.liveProjectName(entry.Record),
				MediaPath:       savedName,
				MediaType:       resolvedMIME,
				Width:           w,
				Height:          h,
				FromMedia:       entry.Record.MediaPath,
				CreatedAt:       time.Now(),
			})
		}
		return savedName, p.galleryFullMediaPath(savedName), resolvedMIME, true
	}

	media = entry.Record.MediaPath
	full = p.galleryFullMediaPath(media)
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		p.app.PushToast(ui.Toast{Title: m.GalleryUnreadable(), Type: "error"})
		return "", "", "", false
	}
	return media, full, galleryMediaMIME(media, entry.Record.MediaType), true
}

func (p *Plugin) galleryTargetSessionExists(sid string) bool {
	if sid == "" {
		return false
	}
	if p.app != nil && p.app.RT != nil && p.app.RT.Store != nil && len(p.app.Sessions) > 0 {
		if _, ok := p.app.FindSession(sid); ok {
			return true
		}
		if p.app.Views != nil {
			if _, ok := p.app.Views[sid]; ok {
				return true
			}
		}
		return false
	}
	return true
}

func (p *Plugin) sessionHasNonEmptyDraft(sid string) bool {
	if p.app == nil || sid == "" {
		return false
	}
	if p.app.Panels.SessionWindows != nil {
		if sw := p.app.Panels.SessionWindows[sid]; sw != nil && !sw.Closing && sw.Pane != nil {
			d := &sw.Pane.Composer.ComposerDraftState
			if strings.TrimSpace(d.Input) != "" || len(d.Attachments) > 0 || len(d.Quotes) > 0 {
				return true
			}
		}
	}
	for _, vp := range p.app.VisiblePanes() {
		if vp == nil || strings.TrimSpace(vp.SessionID) != sid {
			continue
		}
		d := &vp.Composer.ComposerDraftState
		if p.app.IsLegacyPrimaryPane(vp) {
			d = &p.app.Composer.ComposerDraftState
		}
		if strings.TrimSpace(d.Input) != "" || len(d.Attachments) > 0 || len(d.Quotes) > 0 {
			return true
		}
	}
	if sid == strings.TrimSpace(p.app.CurrentID) {
		if strings.TrimSpace(p.app.Composer.Input) != "" || len(p.app.Composer.Attachments) > 0 || len(p.app.Composer.Quotes) > 0 {
			return true
		}
	}
	if p.app.Drafts != nil {
		if d, ok := p.app.Drafts[sid]; ok {
			if strings.TrimSpace(d.Text) != "" || len(d.Attachments) > 0 || len(d.Quotes) > 0 {
				return true
			}
		}
	}
	return false
}

func galleryMediaMIME(mediaPath, hint string) string {
	if h := strings.TrimSpace(hint); h != "" {
		return h
	}
	switch strings.ToLower(filepath.Ext(mediaPath)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return "image/png"
	}
}
