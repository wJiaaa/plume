// chat_composer_strips.go 渲染输入框上方的引用条、附件条、上下文环形指示器与连接引导按钮（排队条拆至 composer_queue_strip.go）。
package composer

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildComposerInlineChipsFor(draft *pane.ComposerDraftState, m locales.Messages, p theme.Palette) []richinput.InlineChip {
	attChips := a.buildInlineAttachmentChipsFor(draft, m, p)
	quoteChips := draft.InlineQuoteChips(icons.QuoteOpen)
	if len(quoteChips) == 0 {
		return attChips
	}
	if len(attChips) == 0 {
		return quoteChips
	}
	return append(append(make([]richinput.InlineChip, 0, len(attChips)+len(quoteChips)), attChips...), quoteChips...)
}

func (a *view) materializePendingQuotesFor(pc paneComposer, cardW float32) bool {
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	if !pc.draft.MaterializePendingQuotes(icons.QuoteOpen, availW, fontSize, lineH) {
		return false
	}
	a.syncDraftCrossWindow(pc)
	return true
}
func (a *view) reconcileQuotesFromEditorFor(pc paneComposer) {
	changed, closedPreview := pc.draft.ReconcileQuotesFromEditor()
	if closedPreview {
		a.ClearAnchorPane()
	}
	if changed {
		a.syncDraftCrossWindow(pc)
	}
}
func (a *view) pruneRemovedQuoteChipsFor(pc paneComposer, cardW float32, m locales.Messages, p theme.Palette) bool {
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	if !pc.draft.PruneRemovedQuoteChips(a.buildComposerInlineChipsFor(pc.draft, m, p), availW, fontSize, lineH) {
		return false
	}
	a.syncDraftCrossWindow(pc)
	return true
}

func (a *view) toggleQuotePreviewFor(pc paneComposer, quoteID string, rect ui.Rect) {
	if quoteID == "" {
		return
	}
	if pc.draft.QuotePreviewID == quoteID {
		pc.draft.QuotePreviewID, pc.draft.QuoteChips.AnchorRect = "", ui.Rect{}
		pc.draft.QuoteChips.Version++
		a.ClearAnchorPane()
		a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		return
	}
	a.CloseTransientPopovers()
	pc.draft.QuotePreviewID, pc.draft.QuoteChips.AnchorRect = quoteID, rect
	pc.draft.QuoteChips.Version++
	a.SetAnchorPane(pc.cp)
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) removeQuoteChipFor(locale string, pc paneComposer, cardW float32, p theme.Palette, quoteID string) {
	if quoteID == "" {
		return
	}
	draft := pc.draft
	if q, ok := draft.FindQuoteByID(quoteID); ok {
		draft.StashDetachedQuote(q)
	}
	if pc.isLegacy && a.host.RemoveQuote != nil {
		if draft.QuotePreviewID == quoteID {
			a.ClearAnchorPane()
		}
		a.host.RemoveQuote(quoteID)
	} else if _, closedPreview := draft.RemoveQuoteByID(quoteID); closedPreview {
		a.ClearAnchorPane()
	}
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	draft.ComposerField.SyncChipsInDoc(a.buildComposerInlineChipsFor(draft, locales.In(locale), p), true, availW, fontSize, lineH, &draft.Input)
	draft.SyncInsertedChips()
	draft.QuoteChips.Version++
	a.syncDraftCrossWindow(pc)
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) buildQuoteChipContextMenuFor(pc paneComposer, cardW float32, p theme.Palette, q state.DraftQuote, menu *ui.Menu) {
	c := ui.Current()
	loc := ui.Untrack(c.Locale)
	m := locales.In(loc)
	menu.Item(m.QuotePopoverLabel()).OnClick(func() {
		a.toggleQuotePreviewFor(pc, q.Id, pc.draft.ComposerField.ChipRect(pane.QuoteChipID(q.Id)))
	})
	menu.Item(m.CommonCopy()).OnClick(func() {
		c.WriteClipboard(q.Text)
		a.PushToast(ui.Toast{Title: m.GalleryCopied(), Type: "success"})
	})
	menu.Separator()
	menu.Item(m.ChatRemoveQuote()).Danger().OnClick(func() {
		a.removeQuoteChipFor(loc, pc, cardW, p, q.Id)
	})
}

func (a *view) buildAttachmentStripFor(pc paneComposer, cardW func() float32, p theme.Palette) {
	c, reduced := ui.Current(), a.ReduceMotion() || p.Reduced
	anim.NativeScrollHorizontal(pc.scoped("composer-attachments-scroll"), pc.draft.AttachmentChips.EnsureStripScroll(), anim.NativeScrollHorizontalOptions{Reduced: p.Reduced}, func(sc ui.Element) { sc.Style(s.Width(s.Fill)) }, func() {
		ui.Row().Key(pc.scoped("composer-attachments")).Style(s.Padding(10, 16, 0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Dynamic(func() {
				a.watchDomains(kit.DomainComposer, kit.DomainChat)
				loc := c.Locale()
				m := locales.In(loc)
				var lbImages []state.LightboxImage
				var imageAtts []state.PendingAttachment
				for _, item := range pc.draft.Attachments {
					if item.IsImage {
						imageAtts = append(imageAtts, item)
						lbImages = append(lbImages, state.LightboxImage{Title: item.Name, Path: item.MediaPath, FromBubble: true})
					}
				}
				for idx, item := range imageAtts {
					att, imgIdx, wrapHovered := item, idx, ui.NewSignal(false)
					wrap := ui.Box().Key(pc.scoped("att-wrap-"+att.Id)).Style(s.NoShrink(true), theme.MotionAttr(motion.TagPopSpec())).OnHover(wrapHovered.Set)
					wrap.Children(func() {
						tip := att.Name + "\n" + kit.AttachmentKindLabel(m, kit.AttachmentKindImage)
						tile := ui.ButtonBase().Key(pc.scoped("att-tile-"+att.Id)).Style(
							s.Width(56), s.Height(56), s.Radius(p.RBtn), s.BorderWidth(1), s.BorderColor(p.Line), s.Background(p.Card),
							s.Overflow(s.Clip), s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center),
							s.Hover(s.BorderColor(p.LineFloat), s.Opacity(0.92)), theme.HoverAttr(p.Animating),
						).Label(m.ChatPreviewImageLabel(att.Name)).Tooltip(tip).
							ContextMenu(func(menu *ui.Menu) { a.buildAttachmentContextMenuFor(pc, cardW(), p, att, menu) }).
							OnClick(func() {
								if !att.Loading && att.MediaPath != "" {
									a.OpenImageLightboxFor(pc.cp.ID, lbImages, imgIdx)
								}
							})
						tile.Children(func() {
							ui.Dynamic(func() {
								_ = a.Composer.MediaBitmaps.EnsureVersion().Get()
								if att.Loading {
									anim.DrawStatusSpinner(15, p.InkFaint, reduced)
									return
								}
								var bmp *ui.Bitmap
								var imgLoading bool
								if a.host.MediaThumbBitmapState != nil {
									bmp, imgLoading = a.host.MediaThumbBitmapState(att.MediaPath, state.MediaThumbSmallMax)
								}
								if bmp != nil {
									ui.Image(bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
								} else if imgLoading {
									ui.Icon(icons.Image).Style(s.Width(16), s.Height(16), s.TextColor(p.InkFaint))
								} else {
									ui.Icon(icons.Image).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted))
								}
							})
						})
						rmAlpha := anim.AnimateToOrJump(func() float32 { return anim.FadeRevealOpacity(wrapHovered.Get()) }, anim.HoverFadeAnimation(), func() bool { return reduced })
						rmHovered := ui.NewSignal(false)
						rm := ui.ButtonBase().Key(pc.scoped("att-rm-"+att.Id)).Style(
							s.Position(s.Absolute), s.Top(s.Offset(-6)), s.Right(s.Offset(-6)), s.Width(18), s.Height(18), s.Radius(9),
							s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.Line), s.Align(s.Center), s.Justify(s.Center),
							s.Cursor(s.CursorPointer), s.Hover(s.Background(p.CardHover)), ui.LiveOpacity(rmAlpha),
						).Label(m.ChatRemoveAttachmentLabel(att.Name)).Tooltip(m.ChatRemoveAttachmentTooltip(att.Name)).
							OnHover(rmHovered.Set).OnClick(func() { a.detachAttachmentFor(loc, pc, cardW(), p, att.Id) })
						rm.Children(func() {
							ui.Icon(icons.Close).Style(s.Width(10), s.Height(10), s.TextColor(func() s.Color {
								if rmHovered.Get() {
									return p.Ink
								}
								return p.InkMuted
							}))
						})
					})
				}
			})
		})
	})
}

func pendingAsSentAttachment(att state.PendingAttachment) kit.SentAttachment {
	return kit.SentAttachment{
		Key: att.Id, Name: att.Name, Label: att.Label, Kind: resolveAttachmentKind(att),
		Path: strings.TrimSpace(att.SourcePath), MediaPath: strings.TrimSpace(att.MediaPath),
		IsImage: att.IsImage, IsFolder: att.IsFolder || att.Kind == kit.AttachmentKindFolder, Bodiless: att.Bodiless,
	}
}

// openAttachmentTargetFor 复刻 Electron attachmentActions.openOrPreview（待发附件委托给统一实现）。
func (a *view) openAttachmentTargetFor(pc paneComposer, att state.PendingAttachment) {
	a.openSentAttachmentTargetFor(pc.sid(), pendingAsSentAttachment(att), func() {
		a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att)
	})
}

// openSentAttachmentTargetFor 复刻 Electron attachmentActions.openOrPreview：
// 文件夹直接打开，图片进看图器，目标会话工作区内文件进文件预览面板（Cmd/Ctrl+单击访达显示），其余有路径的在访达中显示。
func (a *view) openSentAttachmentTargetFor(sid string, target kit.SentAttachment, onPreviewImage func()) {
	c := ui.Current()
	m := locales.In(ui.Untrack(c.Locale))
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
		a.host.OpenFilePreview(target.Path)
		return
	}
	mygo.Shell.ShowItemInFolder(target.Path)
}

// buildAttachmentContextMenuFor 构建输入框附件右键菜单（正文芯片与顶部缩略图共用）。
func (a *view) buildAttachmentContextMenuFor(pc paneComposer, cardW float32, p theme.Palette, att state.PendingAttachment, menu *ui.Menu) {
	loc := ui.Untrack(ui.Current().Locale)
	a.buildSentAttachmentContextMenu(pendingAsSentAttachment(att), func() {
		a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att)
	}, func() {
		a.detachAttachmentFor(loc, pc, cardW, p, att.Id)
	}, menu)
}

// buildSentAttachmentContextMenu 构建对齐 Electron AttachmentMenu.tsx 的附件右键菜单：
// 已发消息气泡传入 onRemove == nil，自动隐藏「剪切」与「移除」。
func (a *view) buildSentAttachmentContextMenu(target kit.SentAttachment, onPreviewImage, onRemove func(), menu *ui.Menu) {
	c := ui.Current()
	m := locales.In(ui.Untrack(c.Locale))
	onDisk := strings.TrimSpace(target.Path) != ""
	canCopyImg := target.IsImage && strings.TrimSpace(target.MediaPath) != ""
	canPreview := target.IsImage && onPreviewImage != nil
	canCopy := canCopyImg || onDisk

	copyPrimary := func() {
		if canCopyImg {
			if a.host.CopyImageToClipboard != nil {
				if err := a.host.CopyImageToClipboard(target.MediaPath); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					return
				}
				a.PushToast(ui.Toast{Title: m.ChatAttachmentImageCopiedToast(), Type: "success"})
			}
			return
		}
		if onDisk {
			c.WriteClipboard(target.Path)
			a.PushToast(ui.Toast{Title: m.MdContextCopiedPathToast(), Type: "success"})
		}
	}

	hasTop := false
	if canPreview {
		hasTop = true
		menu.Item(m.ChatAttachmentMenuPreview()).OnClick(onPreviewImage)
	}
	if onDisk {
		hasTop = true
		menu.Item(m.ChatAttachmentMenuOpen()).OnClick(func() { a.openSentAttachmentExternal(m, target) })
		menu.Item(kit.PreferredEditorRevealLabel(m)).OnClick(func() {
			if a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
				mygo.Shell.ShowItemInFolder(target.Path)
			}
		})
	}
	if canCopy {
		if hasTop {
			menu.Separator()
		}
		copyLabel := m.SettingsModelsCopyPath()
		if canCopyImg {
			copyLabel = m.ChatAttachmentMenuCopyImage()
		}
		menu.Item(copyLabel).OnClick(copyPrimary)
		if canCopyImg && onDisk {
			menu.Item(m.SettingsModelsCopyPath()).OnClick(func() {
				c.WriteClipboard(target.Path)
				a.PushToast(ui.Toast{Title: m.MdContextCopiedPathToast(), Type: "success"})
			})
		}
	}
	if onRemove != nil {
		if hasTop || canCopy {
			menu.Separator()
		}
		if canCopy {
			menu.Item(m.ChatAttachmentMenuCut()).OnClick(func() { copyPrimary(); onRemove() })
		}
		menu.Item(m.CommonRemove()).Danger().OnClick(onRemove)
	}
}

func (a *view) buildConnectMagpieButtonFor(pc paneComposer, p theme.Palette) {
	m, hovered := locales.In(ui.Current().Locale()), ui.NewSignal(false)
	fgFn := func() s.Color {
		if hovered.Get() {
			return p.Ink
		}
		return p.InkMuted
	}
	btn := ui.ButtonBase().Key(pc.scoped("connect-magpie")).Style(
		s.Height(28), s.Shrink(1), s.MinWidth(0), s.Padding(0, 8), s.Radius(p.RBtn), s.Gap(5),
		s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
	).Label(m.ChatConnectMagpie()).OnHover(hovered.Set).OnClick(func() {
		if a.Gateway.Connected && a.host.SelectSettingsProvider != nil {
			a.host.SelectSettingsProvider(state.MagpieVirtualProviderID)
		}
		a.Settings.SettingsSection, a.Settings.SettingsOpen = state.SecModels, true
		a.Signals.Notify(kit.DomainSettings)
		if pc.cp.IsPopout() {
			if a.RT.HasDispatch() {
				a.RT.Dispatch(func() {})
			}
			if a.Host.FocusMainWindow != nil {
				a.Host.FocusMainWindow()
			}
		}
	})
	btn.Children(func() {
		ui.Icon(icons.Layers).Style(s.Width(13), s.Height(13), s.TextColor(fgFn), s.NoShrink(true))
		ui.Text(m.ChatConnectMagpie()).Style(s.FontSize(theme.FontControl), s.TextColor(fgFn), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
	})
}
func (a *view) applyPendingDraftAndQuotes(loc string, pc paneComposer, cardW float32, p theme.Palette, isPopout, userTyped bool, chips []richinput.InlineChip) {
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	if pc.draft.PendingDraft != "" || pc.draft.PendingDraftSet {
		appliedDraft, fromPeer := pc.draft.PendingDraft, pc.draft.PendingDraftFromPopout
		if isPopout {
			fromPeer = pc.draft.PendingDraftFromMain
		}
		pc.draft.PendingDraft, pc.draft.PendingDraftSet, pc.draft.PendingDraftFromPopout, pc.draft.PendingDraftFromMain = "", false, false, false
		if fromPeer && userTyped {
			a.syncDraftCrossWindow(pc)
		} else {
			pc.draft.ComposerField.ReplaceMarkdownWithChips(appliedDraft, &pc.draft.Input, chips, availW, fontSize, lineH)
			syncInsertedChipSetFor(pc.draft)
			if !fromPeer {
				a.syncDraftCrossWindow(pc)
			}
		}
	} else if userTyped {
		a.syncDraftCrossWindow(pc)
	}
	_ = a.materializePendingQuotesFor(pc, cardW) || (!userTyped && a.pruneRemovedQuoteChipsFor(pc, cardW, locales.In(loc), p))
	if pc.ac.PendingCursor >= 0 {
		pc.draft.ComposerField.SetCaret(pc.ac.PendingCursor)
		pc.ac.PendingCursor = -1
	} else if pc.draft.PendingFocusEnd {
		pc.draft.ComposerField.SetCaretEnd()
		pc.draft.PendingFocusEnd = false
	}
}
func (a *view) openSentAttachmentExternal(m locales.Messages, target kit.SentAttachment) {
	if !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		return
	}
	if pref := strings.TrimSpace(a.Prefs.PreferredEditor); !target.IsFolder && pref != "" && pref != kit.PreferredEditorReveal {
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
