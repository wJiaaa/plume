// gallery_editbar.go 实现画廊详情底部的改图输入条与发往原会话逻辑：
// 对齐旧版 Electron EditBar.tsx 与 gallery/actions.ts：左侧标注按钮、标注副本缩略图及移除钮、
// 单行改图输入（Esc 退焦 / Enter 发送）、右侧 28×28 发送/停止切换钮，以及目标会话草稿保护与改图结果自动切图。
package image

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	pal theme.Palette,
	m locales.Messages,
	entry domain.GalleryEntry,
	reduced bool,
) {
	placeholderFn := func() string {
		_ = p.markedRev.Get()
		if len(p.markedPNG) > 0 {
			return m.GalleryEditMarkedPlaceholder()
		}
		return m.GalleryEditPlaceholder()
	}

	ui.Row().Key("gallery-editbar").Style(
		s.Width(s.Fill), s.MaxWidth(600), s.Padding(6, 6, 6, 8), s.Gap(6),
		s.Align(s.Center), s.Radius(pal.RCard), s.Background(pal.Card),
		s.BorderWidth(1), s.BorderColor(pal.Line),
	).Children(func() {
		action.IconButton(pal, action.IconSpec{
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

		ui.Show(func() bool {
			_ = p.markedRev.Get()
			return len(p.markedPNG) > 0
		}, func() {
			ui.Box().Key("gallery-marked-wrap").Style(s.Width(32), s.Height(32), s.NoShrink(true)).Children(func() {
				ui.Box().Key("gallery-marked-img").Style(
					s.Width(32), s.Height(32), s.Radius(pal.RBtn),
					s.BorderWidth(1), s.BorderColor(pal.Line),
					s.Background(pal.Elevated), s.Overflow(s.Clip),
				).Children(func() {
					ui.Dynamic(func() {
						_ = p.markedRev.Get()
						if p.markedBmp != nil {
							ui.Image(p.markedBmp).Fit(ui.Cover).Style(
								s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
							)
							return
						}
						ui.Box().Style(
							s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
							s.Align(s.Center), s.Justify(s.Center),
						).Children(func() {
							ui.Icon(icons.Images).Style(s.Width(14), s.Height(14), s.TextColor(pal.InkFaint))
						})
					})
				})
				unmark := ui.ButtonBase().Key("gallery-unmark").
					Label(m.GalleryUnmark()).Tooltip(m.GalleryUnmark()).
					Style(
						s.Position(s.Absolute), s.Top(-6), s.Right(-6),
						s.Width(16), s.Height(16), s.Radius(8), s.Background(pal.Ink),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					)
				unmark.Children(func() {
					ui.Icon(icons.Close).Style(s.Width(10), s.Height(10), s.TextColor(pal.Shell))
				})
				unmark.OnClick(p.clearMarkedImage)
			})
		})

		editFocusSig := ui.NewSignal(false)
		inp := ui.TextInputBase(p.editDraftSig).Placeholder(placeholderFn).
			OnChange(func() { p.editDraft = p.editDraftSig.Peek() })
		inp.Key("gallery-edit-words").Ref(&p.editEl).
			Label(placeholderFn).
			FocusBind(editFocusSig, true).
			Style(
				s.Grow(1), s.MinWidth(0), s.Padding(0, 6),
				s.FontSize(theme.FontBody), s.TextColor(pal.Ink), s.PlaceholderColor(pal.InkFaint),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		inp.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				editFocusSig.Set(false)
				if p.detailBackEl.Valid() {
					p.detailBackEl.Focus()
				}
				return true
			}
			if k.Mods == 0 && k.Key == ui.KeyEnter {
				words := k.Text()
				p.setEditDraft(words)
				if strings.TrimSpace(words) == "" && len(p.markedPNG) == 0 {
					return true
				}
				if p.submitGalleryEdit(m, entry, words) {
					k.SetText("")
					p.setEditDraft("")
				}
				return true
			}
			return false
		})

		ui.Dynamic(func() {
			_ = p.runningRev.Get()
			_ = p.markedRev.Get()
			draft := p.editDraftSig.Get()
			running := p.isSessionRunning(entry.Record.SessionID)
			ready := strings.TrimSpace(draft) != "" || len(p.markedPNG) > 0

			switch {
			case running:
				actBtn := ui.ButtonBase().Key("gallery-edit-action").Group().
					Label(m.CommonStop()).Tooltip(m.CommonStop()).
					Style(
						s.Width(28), s.Height(28), s.Radius(pal.RBtn), s.NoShrink(true),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Background(pal.Elevated), s.Hover(s.Background(pal.CardHover)),
						theme.HoverAttr(pal.Animating),
					)
				actBtn.Children(func() {
					action.AnimatedIconGroup("gallery-edit-stop-ic", icons.Stop, 18, pal.Ink, reduced)
				})
				actBtn.OnClick(func() {
					if p.shellHost.StopSession != nil && strings.TrimSpace(entry.Record.SessionID) != "" {
						p.shellHost.StopSession(entry.Record.SessionID)
					}
				})
			case ready:
				actBtn := ui.ButtonBase().Key("gallery-edit-action").Group().
					Label(m.GalleryEditSend()).Tooltip(m.GalleryEditSend()).
					Style(
						s.Width(28), s.Height(28), s.Radius(pal.RBtn), s.NoShrink(true),
						s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
						s.Background(pal.Ink), s.Hover(s.Background(pal.Ink.Alpha(0.80))),
						theme.HoverAttr(pal.Animating),
					)
				actBtn.Children(func() {
					action.AnimatedIconGroup("gallery-edit-send-ic", icons.Send, 15, pal.Shell, reduced)
				})
				actBtn.OnClick(func() {
					p.submitGalleryEdit(m, entry, p.editDraft)
				})
			default:
				actBtn := ui.ButtonBase().Key("gallery-edit-action").Disabled(true).
					Label(m.GalleryEditSend()).Tooltip(m.GalleryEditSend()).
					Style(
						s.Width(28), s.Height(28), s.Radius(pal.RBtn), s.NoShrink(true),
						s.Align(s.Center), s.Justify(s.Center),
						s.Background(pal.CardHover.Alpha(0.70)),
					)
				actBtn.Children(func() {
					ui.Icon(icons.Send).Style(s.Width(15), s.Height(15), s.TextColor(pal.InkFaint))
				})
			}
		})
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
		p.setEditDraft("")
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

	p.setEditDraft("")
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
