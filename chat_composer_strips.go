// chat_composer_strips.go 渲染输入框上方的待发送队列条、引用条、附件条、上下文环形指示器与连接引导按钮。
package main

import (
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
)

// buildQueueStrip 对齐旧 Plume QueuedMessages.tsx：
// 外圈单层轻描边卡片（rounded-xl bg-card/40 border-line-soft），无多余标题和每行套娃边框；
// 每行 32px，含拖拽排序手柄、截断预览文本与右侧紧凑图标按钮（现在就发 / 删除 / 编辑）。
func (a *app) buildQueueStrip(c *ui.Context, view *sessionView, p palette) {
	m := locales.In(c.Locale())
	running := view.cancel != nil
	statusText := m.ChatQueuePausedStatus()
	nowTip := m.ChatQueueSendNow()
	if running {
		statusText = m.ChatQueueWaitingStatus()
		nowTip = m.ChatQueueSendNowBusyTooltip()
	}
	sortable := len(view.queue) > 1
	if view.queueDragging && (!sortable || !queueHasDragTarget(view)) {
		view.queueDragging, view.queueDragID, view.queueDragDeltaY = false, "", 0
	}
	const rowH float32 = 32

	p.motion(
		ui.Column(c.Key("queue-strip")).FillWidth().Radius(p.rCard).Background(p.card.Alpha(0.65)).
			Border(1, p.lineSoft).Clip().Role(ui.RoleList).Label(m.ChatQueueListLabel()),
		motion.Collapse(),
	).Children(func() {
		for i, item := range view.queue {
			q := item
			idx := i
			preview := strings.TrimSpace(q.Text)
			if nl := strings.IndexAny(preview, "\r\n"); nl >= 0 {
				preview = preview[:nl]
			}
			if preview == "" && len(q.Attachments) > 0 {
				preview = m.ChatQueueAttachmentsPreview(len(q.Attachments))
			}

			// 拖拽排序偏移量（对齐 QueuedMessages.tsx offsetOf）。
			var offsetY float32
			draggingThis := view.queueDragging && view.queueDragID == q.ID
			if view.queueDragging {
				switch {
				case idx == view.queueDragFrom:
					offsetY = view.queueDragDeltaY
				case view.queueDragFrom < view.queueDragTo && idx > view.queueDragFrom && idx <= view.queueDragTo:
					offsetY = -rowH
				case view.queueDragFrom > view.queueDragTo && idx >= view.queueDragTo && idx < view.queueDragFrom:
					offsetY = rowH
				}
			}

			row := ui.Row(c.Key("qitem-"+q.ID)).FillWidth().Height(rowH).Padding(0, 8).
				AlignItems(ui.Center).Gap(8)
			p.hover(row)
			if draggingThis {
				row.Background(p.cardHover).ZIndex(2)
				if offsetY != 0 {
					row.Translate(0, offsetY)
				}
			} else {
				if row.Hovered() {
					row.Background(p.cardHover)
				}
				if offsetY != 0 {
					animatePoseOrInstant(row, ui.Pose{Y: offsetY}, ui.Animation{Duration: 180 * time.Millisecond, Ease: easePlumeOut}, a.reduceMotion(c))
				}
			}

			row.Children(func() {
				// 拖拽手柄（多条时支持拖动排序与 ↑↓ 键调整顺序）。
				grip := ui.ButtonBase(c.Key("qgrip-"+q.ID)).Size(16, 24).Center().Disabled(!sortable).
					Label(m.ChatQueueDragTooltip())
				if sortable {
					grip.Cursor(ui.CursorGrab).Tooltip(m.ChatQueueDragTooltip())
				}
				gripFg := p.inkFaint
				if sortable && grip.Hovered() {
					gripFg = p.inkMuted
				}
				grip.Children(func() {
					ui.Icon(c, iconGripVertical).Size(13, 13).TextColor(gripFg)
				})
				if sortable {
					if _, dy, held := grip.Dragged(); held {
						if !view.queueDragging {
							view.queueDragging, view.queueDragID, view.queueDragFrom, view.queueDragDeltaY = true, q.ID, idx, 0
						}
						if view.queueDragID == q.ID {
							minDelta := -float32(view.queueDragFrom) * rowH
							maxDelta := float32(len(view.queue)-1-view.queueDragFrom) * rowH
							view.queueDragDeltaY = min(max(view.queueDragDeltaY+dy, minDelta), maxDelta)
							view.queueDragTo = min(max(view.queueDragFrom+int(math.Round(float64(view.queueDragDeltaY/rowH))), 0), len(view.queue)-1)
						}
					} else if view.queueDragging && view.queueDragID == q.ID {
						from, to := view.queueDragFrom, view.queueDragTo
						view.queueDragging, view.queueDragID, view.queueDragDeltaY = false, "", 0
						if _, _, ended := grip.DragEnded(); ended && from != to && from >= 0 && from < len(view.queue) {
							a.moveQueueItem(view, q.ID, to-from)
						}
					}
					if grip.PressCanceled() && view.queueDragging && view.queueDragID == q.ID {
						view.queueDragging, view.queueDragID, view.queueDragDeltaY = false, "", 0
					}
					if grip.Shortcut(0, ui.KeyUp) && idx > 0 {
						a.moveQueueItem(view, q.ID, -1)
					}
					if grip.Shortcut(0, ui.KeyDown) && idx+1 < len(view.queue) {
						a.moveQueueItem(view, q.ID, 1)
					}
				}

				ui.Text(c, preview).FontSize(13.5).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0).
					Tooltip(preview + "\n\n" + statusText)

				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
					a.queueIconButton(c, "qnow-"+q.ID, iconCornerDownLeft, m.ChatQueueSendNow(), nowTip, false, p, func() {
						a.sendQueueItemNow(view, q.ID)
					})
					a.queueIconButton(c, "qdel-"+q.ID, iconTrash2, m.ChatQueueDeleteItem(), m.ChatQueueDeleteItem(), true, p, func() {
						a.removeQueueItem(view, q.ID)
					})
					a.queueIconButton(c, "qedit-"+q.ID, iconPencil, m.ChatEditMessageLabel(), m.ChatEditMessageLabel(), false, p, func() {
						a.editQueueItem(c, view, q.ID)
					})
				})
			})
		}
	})
}

func (a *app) queueIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, danger bool, p palette, onClick func()) {
	tone := iconToneGhost
	if danger {
		tone = iconToneDangerHover
	}
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    label,
		tooltip:  tip,
		size:     22,
		iconSize: 13.5,
		radius:   p.rSM,
		tone:     tone,
		onClick:  onClick,
	})
}

// buildQuoteStrip 对齐旧 Plume QuoteChip.tsx：
// 多条引用横向紧凑排列（每枚高 32px、最宽 240px、ClipboardPen 图标 + 首行截断 + 右侧 ×），点击签打开 6 行完整引文预览弹层。
func (a *app) buildQuoteStrip(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	ui.Row(c.Key("composer-quotes")).FillWidth().Wrap().Padding(10, 16, 0, 16).Gap(6).Children(func() {
		for i := range a.quotes {
			q := a.quotes[i]
			firstLine := q.text
			for _, line := range strings.Split(q.text, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					firstLine = trimmed
					break
				}
			}
			isOpen := a.quotePreviewID == q.id
			chip := ui.Row(c.Key("quote-chip-"+q.id)).Height(32).MaxWidth(240).Radius(p.rBtn).
				Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).
				Bind(&a.quotes[i].handle)
			p.motion(chip, motion.TagPop())
			fg := p.inkMuted
			if chip.Hovered() || isOpen {
				fg = p.ink
			}
			chip.Children(func() {
				openBtn := ui.ButtonBase(c.Key("quote-open-"+q.id)).FillHeight().Padding(0, 4, 0, 8).
					Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(1).MinWidth(0).
					Label(m.ChatViewQuoteLabel(firstLine)).Tooltip(quoteHoverExcerpt(q.text))
				openBtn.Children(func() {
					ui.Icon(c, iconClipboardPen).Size(12, 12).TextColor(fg).Shrink(0)
					ui.Text(c, firstLine).FontSize(12).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
				})
				openBtn.OnClick(func() {
					if a.quotePreviewID == q.id {
						a.quotePreviewID = ""
					} else {
						a.closeTransientPopovers()
						a.quotePreviewID = q.id
					}
				})

				rmBtn := ui.ButtonBase(c.Key("quote-clear-"+q.id)).FillHeight().Padding(0, 6).Center().
					Cursor(ui.CursorPointer).Shrink(0).Label(m.ChatRemoveQuote()).Tooltip(m.ChatRemoveQuote())
				rmFg := p.inkFaint
				if rmBtn.Hovered() {
					rmFg = p.ink
				}
				rmBtn.Children(func() {
					ui.Icon(c, iconClose).Size(12, 12).TextColor(rmFg)
				})
				rmBtn.OnClick(func() { a.removeQuote(q.id) })
			})
		}
	})
}

// buildAttachmentStrip 对齐旧 Plume AttachmentStrip.tsx + attachments.css：
// - 图片为 56×56 正方形圆角缩略图（点击进看图器预览）；
// - 文件为 32px 高横签（按扩展名显示图标 + 中间截断保留扩展名）；
// - 移除按钮 × 仅在悬停附件时在右上角淡入显现，平时无遮挡。
func (a *app) buildAttachmentStrip(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	var lbImages []lightboxImage
	imgIndexByID := map[string]int{}
	for _, item := range a.attachments {
		if item.isImage {
			imgIndexByID[item.id] = len(lbImages)
			lbImages = append(lbImages, lightboxImage{title: item.name, path: item.mediaPath})
		}
	}

	ui.Row(c.Key("composer-attachments")).FillWidth().Wrap().Padding(10, 16, 0, 16).GapX(8).GapY(12).AlignItems(ui.Center).Children(func() {
		for _, item := range a.attachments {
			att := item
			wrap := ui.Box(c.Key("att-wrap-" + att.id)).Shrink(0)
			p.motion(wrap, motion.TagPop())
			hovered := wrap.Hovered()
			wrap.Children(func() {
				if att.isImage {
					if bmp, imgLoading := a.mediaThumbBitmapState(att.mediaPath, mediaThumbSmallMax); bmp != nil || imgLoading {
						imgIdx := imgIndexByID[att.id]
						tile := ui.ButtonBase(c.Key("att-tile-"+att.id)).Size(56, 56).Radius(p.rBtn).
							Border(1, p.line).Background(p.card).Clip().Cursor(ui.CursorPointer).Center().
							Label(m.ChatPreviewImageLabel(att.name)).Tooltip(att.name)
						if tile.Hovered() {
							tile.Border(1, p.lineFloat).Opacity(0.92)
						}
						tile.Children(func() {
							if bmp != nil {
								ui.Image(c, bmp).Fill().Fit(ui.Cover)
							} else {
								ui.Icon(c, iconImage).Size(16, 16).TextColor(p.inkFaint)
							}
						})
						tile.OnClick(func() { a.openImageLightbox(lbImages, imgIdx) })
					} else {
						a.buildFileAttachmentChip(c, att, p)
					}
				} else {
					a.buildFileAttachmentChip(c, att, p)
				}

				// 右上角悬浮移除按钮：平时透明，悬停该附件时淡入（对齐 .plume-attachment-control）。
				rmReveal := fadeRevealPose(hovered)
				rm := ui.ButtonBase(c.Key("att-rm-"+att.id)).Absolute().Top(-6).Right(-6).Size(18, 18).
					Radius(9).Background(p.float).Border(1, p.line).Center().Cursor(ui.CursorPointer).
					Label(m.ChatRemoveAttachmentLabel(att.name)).Tooltip(m.ChatRemoveAttachmentTooltip(att.name))
				animatePoseOrInstant(rm, rmReveal, hoverFadeAnimation(), a.reduceMotion(c))
				rmFg := p.inkMuted
				if rm.Hovered() {
					rm.Background(p.cardHover)
					rmFg = p.ink
				}
				rm.Children(func() {
					ui.Icon(c, iconClose).Size(10, 10).TextColor(rmFg)
				})
				rm.OnClick(func() {
					next := a.attachments[:0]
					for _, x := range a.attachments {
						if x.id != att.id {
							next = append(next, x)
						}
					}
					a.attachments = next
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

func queueHasDragTarget(view *sessionView) bool {
	for _, it := range view.queue {
		if it.ID == view.queueDragID {
			return true
		}
	}
	return false
}

func (a *app) buildFileAttachmentChip(c *ui.Context, att pendingAttachment, p palette) {
	ic, icCol := fileKindSVGAndColor(filepath.Ext(att.name), p)
	tip := att.name
	if att.sourcePath != "" {
		tip = shortenHomePath(att.sourcePath)
	}
	chip := ui.ButtonBase(c.Key("att-file-"+att.id)).Height(32).MaxWidth(240).Padding(0, 12, 0, 8).Gap(6).
		Radius(p.rBtn).Background(p.card).Border(1, p.line).AlignItems(ui.Center).
		Label(att.name).Tooltip(tip)
	if att.sourcePath == "" {
		chip.Disabled(true)
	} else {
		chip.Cursor(ui.CursorPointer)
		if chip.Hovered() {
			chip.Background(p.cardHover)
		}
		p.hover(chip)
		srcPath := att.sourcePath
		chip.OnClick(func() {
			if c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0 {
				mygo.Shell.ShowItemInFolder(srcPath)
				return
			}
			a.openFilePreview(c, srcPath)
		})
	}
	chip.Children(func() {
		ui.Icon(c, ic).Size(14, 14).TextColor(icCol).Shrink(0)
		ui.Text(c, att.name).FontSize(12).TextColor(p.ink).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
	})
}

// buildContextRingTrigger 对齐旧 Plume ContextMeter.tsx：14px 圆环，hover 不铺灰底（仅提透明度防糊掉轨道），>=80% 切红。
func (a *app) buildContextRingTrigger(c *ui.Context, info contextUsageInfo, p palette) {
	m := locales.In(c.Locale())
	pct := int(math.Round(min(max(info.ratio, 0), 1) * 100))
	tip := m.ChatContextUsageTooltip(pct, formatTokens(info.usedTokens), formatTokens(info.windowTotal))
	btn := ui.ButtonBase(c.Key("ctx-meter-btn")).Size(28, 28).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(m.ChatContextUsageLabel()).Tooltip(tip).
		Bind(&a.contextBtnHandle)
	p.hover(btn)
	if a.contextMenuOpen || btn.Hovered() {
		btn.Opacity(1.0)
	} else {
		btn.Opacity(0.80)
	}

	ratio := float32(min(max(info.ratio, 0), 1))
	trackCol := p.line
	arcCol := p.accent
	if info.ratio >= 0.80 {
		arcCol = p.danger
	}
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		radius := float32(5.25) // 14px 视框内对应 24px 视框的 r=9
		strokeW := float32(2.0)
		track := (&ui.Path{}).Circle(cx, cy, radius)
		painter.StrokePath(track, strokeW, trackCol)
		if ratio > 0 {
			arc := (&ui.Path{}).Circle(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), ratio))
			painter.StrokePath(arc, strokeW, arcCol)
		}
	})
	btn.OnClick(func() {
		open := !a.contextMenuOpen
		a.closeTransientPopovers()
		a.contextMenuOpen = open
	})
}

// buildConnectMagpieButton 在还没有模型时占着模型按钮的位置，点开设置里的模型页。
func (a *app) buildConnectMagpieButton(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	button := ui.ButtonBase(c.Key("connect-magpie")).Height(28).Shrink(1).MinWidth(0).Padding(0, 8).Radius(p.rBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatConnectMagpie())
	p.hover(button)
	if button.Hovered() {
		button.Background(p.cardHover)
	}
	button.Children(func() {
		ui.Icon(c, iconLayers).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
		ui.Text(c, m.ChatConnectMagpie()).FontSize(13).TextColor(p.inkMuted).SingleLine().Shrink(1).MinWidth(0)
	})
	button.OnClick(func() {
		a.settingsModels.setupExpanded = true
		a.selectSettingsProvider(magpieVirtualProviderID)
		a.settingsSection = secModels
		a.settingsOpen = true
	})
}
