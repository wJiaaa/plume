// chat_composer_strips.go 渲染输入框上方的引用条、附件条、上下文环形指示器与连接引导按钮（排队条拆至 composer_queue_strip.go）。
package composer

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildQuoteStrip 对齐旧 Plume QuoteChip.tsx：
// 多条引用横向紧凑排列（每枚高 32px、最宽 240px、ClipboardPen 图标 + 首行截断 + 右侧 ×），点击签打开 6 行完整引文预览弹层。
func (a *view) buildQuoteStripFor(c *ui.Context, pc paneComposer, p theme.Palette) {
	m := locales.In(c.Locale())
	ui.Row(pc.key(c, "composer-quotes")).FillWidth().Wrap().Padding(10, 16, 0, 16).Gap(6).Children(func() {
		for i := range pc.draft.Quotes {
			q := pc.draft.Quotes[i]
			firstLine := q.Text
			for _, line := range strings.Split(q.Text, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					firstLine = trimmed
					break
				}
			}
			isOpen := pc.draft.QuotePreviewID == q.Id
			chip := ui.Row(pc.key(c, "quote-chip-"+q.Id)).Height(32).MaxWidth(240).Radius(p.RBtn).
				Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).
				Bind(&pc.draft.Quotes[i].Handle)
			p.Motion(chip, motion.TagPop())
			fg := p.InkMuted
			if chip.Hovered() || isOpen {
				fg = p.Ink
			}
			chip.Children(func() {
				openBtn := ui.ButtonBase(pc.key(c, "quote-open-"+q.Id)).FillHeight().Padding(0, 4, 0, 8).
					Gap(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(1).MinWidth(0).
					Label(m.ChatViewQuoteLabel(firstLine)).Tooltip(quoteHoverExcerpt(q.Text))
				openBtn.Children(func() {
					ui.Icon(c, icons.ClipboardPen).Size(12, 12).TextColor(fg).Shrink(0)
					ui.Text(c, firstLine).FontSize(12).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
				})
				openBtn.OnClick(func() {
					if pc.draft.QuotePreviewID == q.Id {
						pc.draft.QuotePreviewID = ""
						a.ClearAnchorPane()
					} else {
						a.CloseTransientPopovers()
						pc.draft.QuotePreviewID = q.Id
						a.SetAnchorPane(pc.cp)
					}
				})

				rmBtn := ui.ButtonBase(pc.key(c, "quote-clear-"+q.Id)).FillHeight().Padding(0, 6).Center().
					Cursor(ui.CursorPointer).Shrink(0).Label(m.ChatRemoveQuote()).Tooltip(m.ChatRemoveQuote())
				rmFg := p.InkFaint
				if rmBtn.Hovered() {
					rmFg = p.Ink
				}
				rmBtn.Children(func() {
					ui.Icon(c, icons.Close).Size(12, 12).TextColor(rmFg)
				})
				rmBtn.OnClick(func() {
					if pc.isLegacy && a.host.RemoveQuote != nil {
						a.host.RemoveQuote(q.Id)
						return
					}
					if pc.draft.QuotePreviewID == q.Id {
						pc.draft.QuotePreviewID = ""
					}
					next := pc.draft.Quotes[:0]
					for _, item := range pc.draft.Quotes {
						if item.Id != q.Id {
							next = append(next, item)
						}
					}
					pc.draft.Quotes = next
					a.syncDraftCrossWindow(pc)
				})
			})
		}
	})
}

func (a *view) buildAttachmentStripFor(c *ui.Context, pc paneComposer, cardW float32, p theme.Palette) {
	m := locales.In(c.Locale())
	var lbImages []state.LightboxImage
	var imageAtts []state.PendingAttachment
	for _, item := range pc.draft.Attachments {
		if !item.IsImage {
			continue
		}
		imageAtts = append(imageAtts, item)
		lbImages = append(lbImages, state.LightboxImage{Title: item.Name, Path: item.MediaPath, FromBubble: true})
	}
	if len(imageAtts) == 0 {
		return
	}

	ui.ScrollHorizontal(pc.key(c, "composer-attachments-scroll")).FillWidth().Scrollbars(false).
		TrackScroll(&pc.draft.AttachmentChips.StripScroll).Children(func() {
		ui.Row(pc.key(c, "composer-attachments")).Padding(10, 16, 0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			for idx, item := range imageAtts {
				att := item
				imgIdx := idx
				wrap := ui.Box(pc.key(c, "att-wrap-"+att.Id)).Shrink(0)
				p.Motion(wrap, motion.TagPop())
				hovered := wrap.Hovered()
				wrap.Children(func() {
					var bmp *ui.Bitmap
					var imgLoading bool
					if a.host.MediaThumbBitmapState != nil {
						bmp, imgLoading = a.host.MediaThumbBitmapState(att.MediaPath, state.MediaThumbSmallMax)
					}
					tip := att.Name + "\n" + kit.AttachmentKindLabel(m, kit.AttachmentKindImage)
					tile := ui.ButtonBase(pc.key(c, "att-tile-"+att.Id)).Size(56, 56).Radius(p.RBtn).
						Border(1, p.Line).Background(p.Card).Clip().Cursor(ui.CursorPointer).Center().
						Label(m.ChatPreviewImageLabel(att.Name)).Tooltip(tip).
						ContextMenu(func(menu *ui.Menu) {
							a.buildAttachmentContextMenuFor(c, pc, cardW, p, att, menu)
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
					tile.OnClick(func() { a.OpenImageLightboxFor(pc.cp.ID, lbImages, imgIdx) })

					rmReveal := anim.FadeRevealPose(hovered)
					rm := ui.ButtonBase(pc.key(c, "att-rm-"+att.Id)).Absolute().Top(-6).Right(-6).Size(18, 18).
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
						a.detachAttachmentFor(c, pc, cardW, p, att.Id)
					})
				})
			}
		})
	})
}

func pendingAsSentAttachment(att state.PendingAttachment) kit.SentAttachment {
	return kit.SentAttachment{
		Key:       att.Id,
		Name:      att.Name,
		Label:     att.Label,
		Kind:      resolveAttachmentKind(att),
		Path:      strings.TrimSpace(att.SourcePath),
		MediaPath: strings.TrimSpace(att.MediaPath),
		IsImage:   att.IsImage,
		IsFolder:  att.IsFolder || att.Kind == kit.AttachmentKindFolder,
		Bodiless:  att.Bodiless,
	}
}

// openAttachmentTargetFor 复刻 Electron attachmentActions.openOrPreview（待发附件委托给统一实现）。
func (a *view) openAttachmentTargetFor(c *ui.Context, pc paneComposer, att state.PendingAttachment) {
	a.openSentAttachmentTargetFor(c, pc.sid, pendingAsSentAttachment(att), func() {
		a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att)
	})
}

// openSentAttachmentTargetFor 复刻 Electron attachmentActions.openOrPreview：
// 文件夹直接打开，图片进看图器，目标会话工作区内文件进文件预览面板（Cmd/Ctrl+单击访达显示），其余有路径的在访达中显示。
func (a *view) openSentAttachmentTargetFor(c *ui.Context, sid string, target kit.SentAttachment, onPreviewImage func()) {
	m := locales.In(c.Locale())
	if target.IsFolder && target.Path != "" {
		if !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
			return
		}
		if err := mygo.Shell.OpenPath(target.Path); err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return
	}
	if target.IsImage {
		if onPreviewImage != nil {
			onPreviewImage()
		}
		return
	}
	if target.Path == "" || !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		return
	}
	if c.Modifiers()&(ui.Cmd|ui.Ctrl) != 0 {
		mygo.Shell.ShowItemInFolder(target.Path)
		return
	}
	if a.isPathInWorkspaceFor(sid, target.Path) && a.host.OpenFilePreview != nil {
		a.host.OpenFilePreview(c, target.Path)
		return
	}
	mygo.Shell.ShowItemInFolder(target.Path)
}

// buildAttachmentContextMenuFor 构建输入框附件右键菜单（正文芯片与顶部缩略图共用）。
func (a *view) buildAttachmentContextMenuFor(c *ui.Context, pc paneComposer, cardW float32, p theme.Palette, att state.PendingAttachment, menu *ui.Menu) {
	a.buildSentAttachmentContextMenu(c, pendingAsSentAttachment(att), func() {
		a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att)
	}, func() {
		a.detachAttachmentFor(c, pc, cardW, p, att.Id)
	}, menu)
}

// buildSentAttachmentContextMenu 构建对齐 Electron AttachmentMenu.tsx 的附件右键菜单：
// 已发消息气泡传入 onRemove == nil，自动隐藏「剪切」与「移除」。
func (a *view) buildSentAttachmentContextMenu(c *ui.Context, target kit.SentAttachment, onPreviewImage, onRemove func(), menu *ui.Menu) {
	m := locales.In(c.Locale())
	svc := c.Services()
	onDisk := strings.TrimSpace(target.Path) != ""
	canCopyImg := target.IsImage && strings.TrimSpace(target.MediaPath) != ""
	canPreview := target.IsImage && onPreviewImage != nil
	canCopy := canCopyImg || onDisk

	copyPrimary := func() {
		if canCopyImg {
			if a.host.CopyImageToClipboard != nil {
				if err := a.host.CopyImageToClipboard(svc, target.MediaPath); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					return
				}
				a.PushToast(ui.Toast{Title: m.ChatAttachmentImageCopiedToast(), Type: "success"})
			}
			return
		}
		if onDisk {
			svc.WriteClipboard(target.Path)
			a.PushToast(ui.Toast{Title: m.MdContextCopiedPathToast(), Type: "success"})
		}
	}

	hasTop := false
	if canPreview {
		hasTop = true
		if menu.Item(m.ChatAttachmentMenuPreview()).Chosen() {
			onPreviewImage()
		}
	}
	if onDisk {
		hasTop = true
		if menu.Item(m.ChatAttachmentMenuOpen()).Chosen() {
			a.openSentAttachmentExternal(m, target)
		}
		if menu.Item(kit.PreferredEditorRevealLabel(m)).Chosen() && a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
			mygo.Shell.ShowItemInFolder(target.Path)
		}
	}
	if canCopy {
		if hasTop {
			menu.Separator()
		}
		copyLabel := m.SettingsModelsCopyPath()
		if canCopyImg {
			copyLabel = m.ChatAttachmentMenuCopyImage()
		}
		if menu.Item(copyLabel).Chosen() {
			copyPrimary()
		}
		if canCopyImg && onDisk && menu.Item(m.SettingsModelsCopyPath()).Chosen() {
			svc.WriteClipboard(target.Path)
			a.PushToast(ui.Toast{Title: m.MdContextCopiedPathToast(), Type: "success"})
		}
	}
	if onRemove != nil {
		if hasTop || canCopy {
			menu.Separator()
		}
		if canCopy && menu.Item(m.ChatAttachmentMenuCut()).Chosen() {
			copyPrimary()
			onRemove()
		}
		if menu.Item(m.CommonRemove()).Danger().Chosen() {
			onRemove()
		}
	}
}

func (a *view) buildConnectMagpieButtonFor(c *ui.Context, pc paneComposer, p theme.Palette) {
	m := locales.In(c.Locale())
	button := ui.ButtonBase(pc.key(c, "connect-magpie")).Height(28).Shrink(1).MinWidth(0).Padding(0, 8).Radius(p.RBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatConnectMagpie())
	fg := p.InkMuted
	if button.Hovered() {
		button.Background(p.CardHover)
		fg = p.Ink
	}
	p.Hover(button).Children(func() {
		ui.Icon(c, icons.Layers).Size(13, 13).TextColor(fg).Shrink(0)
		ui.Text(c, m.ChatConnectMagpie()).FontSize(theme.FontControl).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
	})
	button.OnClick(func() {
		if a.Gateway.Connected && a.host.SelectSettingsProvider != nil {
			a.host.SelectSettingsProvider(state.MagpieVirtualProviderID)
		}
		a.Settings.SettingsSection = state.SecModels
		a.Settings.SettingsOpen = true
		if pc.cp.IsPopout() {
			if a.RT.HasDispatch() {
				a.RT.Dispatch(func() {})
			}
			if a.Host.FocusMainWindow != nil {
				a.Host.FocusMainWindow()
			}
		}
	})
}

func (a *view) showScreenshotInComposer(isChild bool) bool {
	return !isChild && a.Prefs.ShowScreenshotInComposer() && a.host.OpenGlobalScreenshot != nil &&
		(a.RT == nil || a.RT.Plugins == nil || a.RT.Plugins.IsEnabled("plume.screenshot"))
}

func (a *view) buildComposerScreenshotButtonFor(c *ui.Context, pc paneComposer, p theme.Palette, m locales.Messages) {
	shotBtn := ui.ButtonBase(pc.key(c, "composer-screenshot")).Size(28, 28).Shrink(0).Radius(14).Center().
		Cursor(ui.CursorPointer).Label(m.SettingsNavScreenshot()).Tooltip(m.ShotTriggerNow())
	p.Hover(shotBtn)
	fg := p.InkMuted
	if shotBtn.Hovered() {
		shotBtn.Background(p.CardHover)
		fg = p.Ink
	}
	shotBtn.Children(func() {
		ui.Icon(c, icons.Camera).Size(15, 15).TextColor(fg)
	})
	shotBtn.OnClick(func() {
		if a.host.OpenGlobalScreenshot != nil {
			a.host.OpenGlobalScreenshot()
		}
	})
}

func (a *view) openSentAttachmentExternal(m locales.Messages, target kit.SentAttachment) {
	if !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		return
	}
	pref := strings.TrimSpace(a.Prefs.PreferredEditor)
	if !target.IsFolder && pref != "" && pref != kit.PreferredEditorReveal {
		if ed, ok := kit.PreferredEditorFor(pref); ok {
			if err := kit.OpenPathInEditor(ed, target.Path, 0); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	if err := mygo.Shell.OpenPath(target.Path); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}
