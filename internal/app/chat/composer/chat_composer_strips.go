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

// buildAttachmentStrip 完全对齐旧 Plume AttachmentStrip.tsx（layout="row"）：
// - 输入框上方仅渲染图片缩略图（普通文件、文件夹与 bodiless 文件仅在正文内联芯片中呈现）；
// - 横向单行滚动，避免多张图片挤占输入区垂直空间；
// - 点击缩略图进看图器，右键复用与正文芯片一致的附件菜单，点右上角 × 同步删除正文芯片并重编号。
func (a *view) buildAttachmentStrip(c *ui.Context, cardW float32, p theme.Palette) {
	m := locales.In(c.Locale())
	var lbImages []state.LightboxImage
	var imageAtts []state.PendingAttachment
	for _, item := range a.Attachments {
		if !item.IsImage {
			continue
		}
		imageAtts = append(imageAtts, item)
		lbImages = append(lbImages, state.LightboxImage{Title: item.Name, Path: item.MediaPath})
	}
	if len(imageAtts) == 0 {
		return
	}

	ui.ScrollHorizontal(c.Key("composer-attachments-scroll")).FillWidth().Scrollbars(false).
		TrackScroll(&a.AttachmentChips.StripScroll).Children(func() {
		ui.Row(c.Key("composer-attachments")).Padding(10, 16, 0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			for idx, item := range imageAtts {
				att := item
				imgIdx := idx
				wrap := ui.Box(c.Key("att-wrap-" + att.Id)).Shrink(0)
				p.Motion(wrap, motion.TagPop())
				hovered := wrap.Hovered()
				wrap.Children(func() {
					bmp, imgLoading := a.Bus.MediaThumbBitmapState(att.MediaPath, state.MediaThumbSmallMax)
					tip := att.Name + "\n" + kit.AttachmentKindLabel(m, kit.AttachmentKindImage)
					tile := ui.ButtonBase(c.Key("att-tile-"+att.Id)).Size(56, 56).Radius(p.RBtn).
						Border(1, p.Line).Background(p.Card).Clip().Cursor(ui.CursorPointer).Center().
						Label(m.ChatPreviewImageLabel(att.Name)).Tooltip(tip).
						ContextMenu(func(menu *ui.Menu) {
							a.buildAttachmentContextMenu(c, cardW, p, att, menu)
						})
					if tile.Hovered() {
						tile.Border(1, p.LineFloat).Opacity(0.92)
					}
					tile.Children(func() {
						if bmp != nil {
							ui.Image(c, bmp).Fill().Fit(ui.Cover)
						} else if imgLoading {
							ui.Icon(c, icons.Image).Size(16, 16).TextColor(p.InkFaint)
						} else {
							ui.Icon(c, icons.Image).Size(16, 16).TextColor(p.InkMuted)
						}
					})
					tile.OnClick(func() { a.OpenImageLightbox(lbImages, imgIdx) })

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
						a.detachAttachment(c, cardW, p, att.Id)
					})
				})
			}
		})
	})
}

func quoteHoverExcerpt(text string) string {
	t := strings.TrimSpace(text)
	if r := []rune(t); len(r) > 600 {
		return string(r[:600]) + "…"
	}
	return t
}

func (a *view) isPathInActiveWorkspace(target string) bool {
	if target == "" {
		return false
	}
	if cwd := a.CurrentSessionCWD(); cwd != "" && pathWithinDir(target, cwd) {
		return true
	}
	if proj := a.CurrentProject(); proj != nil {
		for _, extra := range proj.ExtraFolders() {
			if pathWithinDir(target, extra) {
				return true
			}
		}
	}
	return false
}

func pathWithinDir(target, dir string) bool {
	absDir, err1 := filepath.Abs(dir)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	if realDir, err := filepath.EvalSymlinks(absDir); err == nil && realDir != "" {
		absDir = realDir
	}
	if realTarget, err := filepath.EvalSymlinks(absTarget); err == nil && realTarget != "" {
		absTarget = realTarget
	}
	rel, err := filepath.Rel(filepath.Clean(absDir), filepath.Clean(absTarget))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// openAttachmentTarget 复刻 Electron attachmentActions.openOrPreview：
// 文件夹直接打开，图片进看图器，工作区内文件进文件预览面板（Cmd+Click 访达显示），其余有路径的在访达中显示。
func (a *view) openAttachmentTarget(c *ui.Context, att state.PendingAttachment) {
	m := locales.In(c.Locale())
	if att.IsFolder && att.SourcePath != "" {
		if !a.checkAttachmentPathExists(m, att) {
			return
		}
		if err := mygo.Shell.OpenPath(att.SourcePath); err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return
	}
	if att.IsImage {
		a.previewImageAttachment(att)
		return
	}
	if att.SourcePath == "" || !a.checkAttachmentPathExists(m, att) {
		return
	}
	if c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0 {
		mygo.Shell.ShowItemInFolder(att.SourcePath)
		return
	}
	if a.isPathInActiveWorkspace(att.SourcePath) && a.Bus.OpenFilePreview != nil {
		a.Bus.OpenFilePreview(c, att.SourcePath)
		return
	}
	mygo.Shell.ShowItemInFolder(att.SourcePath)
}

func (a *view) openAttachmentExternal(m locales.Messages, att state.PendingAttachment) {
	if !a.checkAttachmentPathExists(m, att) {
		return
	}
	pref := strings.TrimSpace(a.Prefs.PreferredEditor)
	if !att.IsFolder && pref != "" && pref != kit.PreferredEditorReveal {
		if ed, ok := kit.PreferredEditorFor(pref); ok {
			if err := kit.OpenPathInEditor(ed, att.SourcePath, 0); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if err := mygo.Shell.OpenPath(att.SourcePath); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

// buildAttachmentContextMenu 构建对齐 Electron AttachmentMenu.tsx 的附件右键菜单（正文芯片与顶部缩略图共用）。
func (a *view) buildAttachmentContextMenu(c *ui.Context, cardW float32, p theme.Palette, att state.PendingAttachment, menu *ui.Menu) {
	m := locales.In(c.Locale())
	svc := c.Services()
	onDisk := strings.TrimSpace(att.SourcePath) != ""
	canCopyImg := att.IsImage && att.MediaPath != ""
	canCopy := canCopyImg || onDisk

	copyPrimary := func() {
		if canCopyImg {
			if a.Bus.CopyImageToClipboard != nil {
				if err := a.Bus.CopyImageToClipboard(svc, att.MediaPath); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					return
				}
				a.PushToast(ui.Toast{Title: m.ChatAttachmentImageCopiedToast(), Type: "success"})
			}
			return
		}
		if onDisk {
			svc.WriteClipboard(att.SourcePath)
			a.PushToast(ui.Toast{Title: m.MdContextCopiedPathToast(), Type: "success"})
		}
	}

	if canCopyImg && menu.Item(m.ChatAttachmentMenuPreview()).Chosen() {
		a.previewImageAttachment(att)
	}
	if onDisk {
		if menu.Item(m.ChatAttachmentMenuOpen()).Chosen() {
			a.openAttachmentExternal(m, att)
		}
		if menu.Item(kit.PreferredEditorRevealLabel(m)).Chosen() && a.checkAttachmentPathExists(m, att) {
			mygo.Shell.ShowItemInFolder(att.SourcePath)
		}
	}
	if canCopy {
		menu.Separator()
		copyLabel := m.SettingsModelsCopyPath()
		if canCopyImg {
			copyLabel = m.ChatAttachmentMenuCopyImage()
		}
		if menu.Item(copyLabel).Chosen() {
			copyPrimary()
		}
		if canCopyImg && onDisk && menu.Item(m.SettingsModelsCopyPath()).Chosen() {
			svc.WriteClipboard(att.SourcePath)
			a.PushToast(ui.Toast{Title: m.MdContextCopiedPathToast(), Type: "success"})
		}
	}
	menu.Separator()
	if canCopy && menu.Item(m.ChatAttachmentMenuCut()).Chosen() {
		copyPrimary()
		a.detachAttachment(c, cardW, p, att.Id)
	}
	if menu.Item(m.CommonRemove()).Danger().Chosen() {
		a.detachAttachment(c, cardW, p, att.Id)
	}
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
					painter.StrokePath((&ui.Path{}).Circle(cx, cy, radius).Trim(cursor, end), strokeW, kit.ContextSegmentColor(seg.Key, p))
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
