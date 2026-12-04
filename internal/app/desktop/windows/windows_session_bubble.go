// windows_session_bubble.go 渲染独立弹出会话窗口中的用户气泡（含内联附件芯片与图片缩略图）与助手回复预览。
package windows

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildRichPreviewMessage(c *ui.Context, keyPrefix string, m *state.ChatMessage, freshMount bool, p theme.Palette) {
	msg := locales.In(c.Locale())
	if m.Mine {
		a.buildPopoutUserBubble(c, keyPrefix, m, freshMount, msg, p)
		return
	}
	text := strings.TrimSpace(m.Text)
	ui.Column(c.Key(fmt.Sprintf("%sm-%d", keyPrefix, m.Id))).FillWidth().Gap(6).Children(func() {
		if len(m.ToolCalls) > 0 {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 8).Radius(p.RSM).Background(p.Card).Border(1, p.LineSoft).Children(func() {
				ui.Icon(c, icons.Wrench).Size(12.5, 12.5).TextColor(p.InkFaint)
				ui.Text(c, msg.WindowToolCallsSummary(len(m.ToolCalls))).FontSize(12).TextColor(p.InkMuted).SingleLine()
			})
		}
		if text != "" {
			var opts markdown.Options
			opts.Theme = a.Bus.ReplyMarkdownTheme(p)
			markdown.View(c.Key(fmt.Sprintf("%smd-%d", keyPrefix, m.Id)), text, &opts)
		}
		if !m.Done {
			ui.Text(c, msg.WindowGenerating()).FontSize(12).TextColor(p.Accent)
		}
	})
}

func (a *view) buildPopoutUserBubble(c *ui.Context, keyPrefix string, m *state.ChatMessage, freshMount bool, msg locales.Messages, p theme.Palette) {
	row := ui.Column(c.Key(fmt.Sprintf("%sm-%d", keyPrefix, m.Id))).FillWidth().AlignItems(ui.End).Gap(6)
	bubbleCache := ui.Local(row, "popout-user-bubble-parsed", func() kit.SentBubbleCache { return kit.SentBubbleCache{} })
	bubbleCache.Ensure(m.Text, m.DisplayText, m.Images, m.FileRefs, c.Locale(), msg)
	spoken := bubbleCache.Spoken
	said := strings.TrimSpace(spoken)
	if said == "" && len(m.Images) == 0 {
		return
	}
	var lbImages []state.LightboxImage
	for _, img := range m.Images {
		name := img.Name
		if name == "" {
			name = msg.ChatImageAttachmentFallback()
		}
		lbImages = append(lbImages, state.LightboxImage{Title: name, Path: img.Path})
	}
	anim.ApplyUserBubbleArrive(c, row, m.Id, m.SentAt, freshMount, a.ReduceMotion(c))
	row.Children(func() {
		if len(m.Images) > 0 {
			ui.Row(c).Wrap().Gap(6).Justify(ui.End).MaxWidth(540).Children(func() {
				for idx, img := range m.Images {
					imgIdx := idx
					if bmp, _ := a.Bus.MediaThumbBitmapState(img.Path, state.MediaThumbSmallMax); bmp != nil {
						tile := ui.ButtonBase(c.Key(fmt.Sprintf("%suimg-%d-%d", keyPrefix, m.Id, idx))).Size(64, 64).Radius(p.RBtn).
							Border(1, p.Line).Background(p.Card).Clip().Cursor(ui.CursorPointer).Center().
							Label(msg.ChatViewImageLabel(lbImages[idx].Title))
						tile.Children(func() { ui.Image(c, bmp).Fill().Fit(ui.Cover) })
						tile.OnClick(func() { a.OpenImageLightbox(lbImages, imgIdx) })
					}
				}
			})
		}
		if said == "" {
			return
		}
		segs, hasChips := bubbleCache.Segments, bubbleCache.HasChips
		ui.Box(c).MaxWidth(540).Padding(9, 13).Radius(p.RCard).Background(p.BubbleUserBg).Border(1, p.LineSoft).Children(func() {
			if hasChips {
				chipSegs := make([]display.InlineChipSegment, 0, len(segs))
				for segIdx, seg := range segs {
					if seg.File == nil {
						chipSegs = append(chipSegs, display.InlineChipSegment{Text: seg.Text})
						continue
					}
					file := *seg.File
					ic, icCol := kit.AttachmentIconAndColor(file.Name, file.Kind, p)
					tip := ""
					if file.Bodiless {
						tip = msg.ChatAttachmentFilenameOnly()
					}
					var previewFn func()
					if file.IsImage && file.ImageIndex >= 0 && file.ImageIndex < len(lbImages) {
						targetIdx := file.ImageIndex
						previewFn = func() { a.OpenImageLightbox(lbImages, targetIdx) }
					}
					chipSegs = append(chipSegs, display.InlineChipSegment{
						Chip: &display.InlineChipItem{
							Key:       fmt.Sprintf("%schip-%d-%d", keyPrefix, m.Id, segIdx),
							Label:     file.Label,
							Tooltip:   tip,
							Icon:      ic,
							IconColor: icCol,
							Muted:     file.Bodiless,
							OnClick: func() {
								if a.Bus.OpenSentAttachment != nil {
									a.Bus.OpenSentAttachment(c, file, previewFn)
								}
							},
							ContextMenu: func(menu *ui.Menu) {
								if a.Bus.BuildSentAttachmentMenu != nil {
									a.Bus.BuildSentAttachmentMenu(c, file, previewFn, menu)
								}
							},
						},
					})
				}
				display.InlineChipParagraph(c, p, display.InlineChipParagraphSpec{
					Key:          fmt.Sprintf("%schips-%d", keyPrefix, m.Id),
					FontSize:     a.Prefs.FontSizeValue(),
					LineHeight:   24.0 / 14.0,
					MaxChipW:     240,
					TextColor:    p.Ink,
					ReduceMotion: a.ReduceMotion(c),
					Segments:     chipSegs,
				})
				return
			}
			var opts markdown.Options
			opts.Theme = a.Bus.BubbleMarkdownTheme(p)
			markdown.View(c.Key(fmt.Sprintf("%smd-%d", keyPrefix, m.Id)), spoken, &opts)
		})
	})
}
