// chat_composer_strips.go 渲染输入框上方的引用条、附件条、上下文环形指示器与连接引导按钮（排队条拆至 composer_queue_strip.go）。
package composer

import (
	"math"
	"path/filepath"
	"plume/internal/app/state"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildQuoteStrip 对齐旧 Plume QuoteChip.tsx：
// 多条引用横向紧凑排列（每枚高 32px、最宽 240px、ClipboardPen 图标 + 首行截断 + 右侧 ×），点击签打开 6 行完整引文预览弹层。
func (a *view) buildQuoteStrip(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	ui.Row(c.Key("composer-quotes")).FillWidth().Wrap().Padding(10, 16, 0, 16).Gap(6).Children(func() {
		for i := range a.Quotes {
			q := a.Quotes[i]
			firstLine := q.Text
			for _, line := range strings.Split(q.Text, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					firstLine = trimmed
					break
				}
			}
			isOpen := a.QuotePreviewID == q.Id
			chip := ui.Row(c.Key("quote-chip-"+q.Id)).Height(32).MaxWidth(240).Radius(p.RBtn).
				Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).
				Bind(&a.Quotes[i].Handle)
			p.Motion(chip, motion.TagPop())
			fg := p.InkMuted
			if chip.Hovered() || isOpen {
				fg = p.Ink
			}
			chip.Children(func() {
				openBtn := ui.ButtonBase(c.Key("quote-open-"+q.Id)).FillHeight().Padding(0, 4, 0, 8).
					Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(1).MinWidth(0).
					Label(m.ChatViewQuoteLabel(firstLine)).Tooltip(quoteHoverExcerpt(q.Text))
				openBtn.Children(func() {
					ui.Icon(c, icons.ClipboardPen).Size(12, 12).TextColor(fg).Shrink(0)
					ui.Text(c, firstLine).FontSize(12).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
				})
				openBtn.OnClick(func() {
					if a.QuotePreviewID == q.Id {
						a.QuotePreviewID = ""
					} else {
						a.CloseTransientPopovers()
						a.QuotePreviewID = q.Id
					}
				})

				rmBtn := ui.ButtonBase(c.Key("quote-clear-"+q.Id)).FillHeight().Padding(0, 6).Center().
					Cursor(ui.CursorPointer).Shrink(0).Label(m.ChatRemoveQuote()).Tooltip(m.ChatRemoveQuote())
				rmFg := p.InkFaint
				if rmBtn.Hovered() {
					rmFg = p.Ink
				}
				rmBtn.Children(func() {
					ui.Icon(c, icons.Close).Size(12, 12).TextColor(rmFg)
				})
				rmBtn.OnClick(func() { a.Bus.RemoveQuote(q.Id) })
			})
		}
	})
}

// buildAttachmentStrip 对齐旧 Plume AttachmentStrip.tsx + attachments.css：
// - 图片为 56×56 正方形圆角缩略图（点击进看图器预览）；
// - 文件为 32px 高横签（按扩展名显示图标 + 中间截断保留扩展名）；
// - 移除按钮 × 仅在悬停附件时在右上角淡入显现，平时无遮挡。
func (a *view) buildAttachmentStrip(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	var lbImages []state.LightboxImage
	imgIndexByID := map[string]int{}
	for _, item := range a.Attachments {
		if item.IsImage {
			imgIndexByID[item.Id] = len(lbImages)
			lbImages = append(lbImages, state.LightboxImage{Title: item.Name, Path: item.MediaPath})
		}
	}

	ui.Row(c.Key("composer-attachments")).FillWidth().Wrap().Padding(10, 16, 0, 16).GapX(8).GapY(12).AlignItems(ui.Center).Children(func() {
		for _, item := range a.Attachments {
			att := item
			wrap := ui.Box(c.Key("att-wrap-" + att.Id)).Shrink(0)
			p.Motion(wrap, motion.TagPop())
			hovered := wrap.Hovered()
			wrap.Children(func() {
				if att.IsImage {
					if bmp, imgLoading := a.Bus.MediaThumbBitmapState(att.MediaPath, state.MediaThumbSmallMax); bmp != nil || imgLoading {
						imgIdx := imgIndexByID[att.Id]
						tile := ui.ButtonBase(c.Key("att-tile-"+att.Id)).Size(56, 56).Radius(p.RBtn).
							Border(1, p.Line).Background(p.Card).Clip().Cursor(ui.CursorPointer).Center().
							Label(m.ChatPreviewImageLabel(att.Name)).Tooltip(att.Name)
						if tile.Hovered() {
							tile.Border(1, p.LineFloat).Opacity(0.92)
						}
						tile.Children(func() {
							if bmp != nil {
								ui.Image(c, bmp).Fill().Fit(ui.Cover)
							} else {
								ui.Icon(c, icons.Image).Size(16, 16).TextColor(p.InkFaint)
							}
						})
						tile.OnClick(func() { a.OpenImageLightbox(lbImages, imgIdx) })
					} else {
						a.buildFileAttachmentChip(c, att, p)
					}
				} else {
					a.buildFileAttachmentChip(c, att, p)
				}

				// 右上角悬浮移除按钮：平时透明，悬停该附件时淡入（对齐 .plume-attachment-control）。
				rmReveal := anim.FadeRevealPose(hovered)
				rm := ui.ButtonBase(c.Key("att-rm-"+att.Id)).Absolute().Top(-6).Right(-6).Size(18, 18).
					Radius(9).Background(p.Float).Border(1, p.Line).Center().Cursor(ui.CursorPointer).
					Label(m.ChatRemoveAttachmentLabel(att.Name)).Tooltip(m.ChatRemoveAttachmentTooltip(att.Name))
				anim.AnimatePoseOrInstant(rm, rmReveal, anim.HoverFadeAnimation(), a.ReduceMotion(c))
				rmFg := p.InkMuted
				if rm.Hovered() {
					rm.Background(p.CardHover)
					rmFg = p.Ink
				}
				rm.Children(func() {
					ui.Icon(c, icons.Close).Size(10, 10).TextColor(rmFg)
				})
				rm.OnClick(func() {
					next := a.Attachments[:0]
					for _, x := range a.Attachments {
						if x.Id != att.Id {
							next = append(next, x)
						}
					}
					a.Attachments = next
				})
			})
		}
	})
}

func quoteHoverExcerpt(text string) string {
	t := strings.TrimSpace(text)
	if r := []rune(t); len(r) > 600 {
		return string(r[:600]) + "…"
	}
	return t
}

func (a *view) buildFileAttachmentChip(c *ui.Context, att state.PendingAttachment, p theme.Palette) {
	ic, icCol := filelink.FileKindSVGAndColor(filepath.Ext(att.Name), p)
	tip := att.Name
	if att.SourcePath != "" {
		tip = kit.ShortenHomePath(att.SourcePath)
	}
	chip := ui.ButtonBase(c.Key("att-file-"+att.Id)).Height(32).MaxWidth(240).Padding(0, 12, 0, 8).Gap(6).
		Radius(p.RBtn).Background(p.Card).Border(1, p.Line).AlignItems(ui.Center).
		Label(att.Name).Tooltip(tip)
	if att.SourcePath == "" {
		chip.Disabled(true)
	} else {
		chip.Cursor(ui.CursorPointer)
		if chip.Hovered() {
			chip.Background(p.CardHover)
		}
		p.Hover(chip)
		srcPath := att.SourcePath
		chip.OnClick(func() {
			if c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0 {
				mygo.Shell.ShowItemInFolder(srcPath)
				return
			}
			a.Bus.OpenFilePreview(c, srcPath)
		})
	}
	chip.Children(func() {
		ui.Icon(c, ic).Size(14, 14).TextColor(icCol).Shrink(0)
		ui.Text(c, att.Name).FontSize(12).TextColor(p.Ink).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
	})
}

// buildContextRingTrigger 对齐旧 Plume ContextMeter.tsx：14px 圆环，hover 不铺灰底（仅提透明度防糊掉轨道），>=80% 切红。
func (a *view) buildContextRingTrigger(c *ui.Context, info state.ContextUsageInfo, p theme.Palette) {
	m := locales.In(c.Locale())
	pct := int(math.Round(min(max(info.Ratio, 0), 1) * 100))
	tip := m.ChatContextUsageTooltip(pct, kit.FormatTokens(info.UsedTokens), kit.FormatTokens(info.WindowTotal))
	btn := ui.ButtonBase(c.Key("ctx-meter-btn")).Size(28, 28).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(m.ChatContextUsageLabel()).Tooltip(tip).
		Bind(&a.ContextBtnHandle)
	p.Hover(btn)
	if a.ContextMenuOpen || btn.Hovered() {
		btn.Opacity(1.0)
	} else {
		btn.Opacity(0.80)
	}

	ratio := float32(min(max(info.Ratio, 0), 1))
	trackCol, arcCol := p.Line, p.Accent
	if info.Ratio >= 0.80 {
		arcCol = p.Danger
	}
	segs := info.Segments
	winTotal := float32(max(1, info.WindowTotal))
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		const radius, strokeW float32 = 5.25, 2.0 // 14px 视框内对应 24px 视框的 r=9
		painter.StrokePath((&ui.Path{}).Circle(cx, cy, radius), strokeW, trackCol)
		if info.Ratio < 0.80 && len(segs) > 0 {
			var cursor float32
			for _, seg := range segs {
				if seg.Tokens <= 0 {
					continue
				}
				span := float32(seg.Tokens) / winTotal
				if span < 0.015 {
					span = 0.015
				}
				end := min(float32(1), cursor+span)
				if end > cursor {
					painter.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Trim(cursor, end), strokeW, contextSegmentColor(seg.Key, p))
					cursor = end
				}
				if cursor >= 1 {
					break
				}
			}
			return
		}
		if ratio > 0 {
			painter.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), ratio)), strokeW, arcCol)
		}
	})
	btn.OnClick(func() {
		open := !a.ContextMenuOpen
		a.CloseTransientPopovers()
		a.ContextMenuOpen = open
	})
}

func contextSegmentColor(key string, p theme.Palette) ui.Color {
	switch key {
	case "systemPrompt":
		return p.Accent
	case "memoryFiles":
		return p.Violet
	case "tools":
		return p.Chart2
	case "mcpTools":
		return p.Chart5
	case "skills":
		return p.Chart3
	case "messages":
		return p.InkMuted
	default:
		return p.Line
	}
}

// buildConnectMagpieButton 在还没有模型时占着模型按钮的位置，点开设置里的模型页。
func (a *view) buildConnectMagpieButton(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	button := ui.ButtonBase(c.Key("connect-magpie")).Height(28).Shrink(1).MinWidth(0).Padding(0, 8).Radius(p.RBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatConnectMagpie())
	if button.Hovered() {
		button.Background(p.CardHover)
	}
	p.Hover(button).Children(func() {
		ui.Icon(c, icons.Layers).Size(13, 13).TextColor(p.InkMuted).Shrink(0)
		ui.Text(c, m.ChatConnectMagpie()).FontSize(13).TextColor(p.InkMuted).SingleLine().Shrink(1).MinWidth(0)
	})
	button.OnClick(func() {
		a.SettingsModels.SetupExpanded = true
		a.Bus.SelectSettingsProvider(state.MagpieVirtualProviderID)
		a.SettingsSection = state.SecModels
		a.SettingsOpen = true
	})
}
