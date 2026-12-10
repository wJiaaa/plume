// chat_composer_strips.go 渲染输入框上方的引用条、附件条、上下文环形指示器与连接引导按钮（排队条拆至 composer_queue_strip.go）。
package composer

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildComposerInlineChipsFor(draft *pane.ComposerDraftState, m locales.Messages, p theme.Palette) []richinput.InlineChip {
	attChips, quoteChips := a.buildInlineAttachmentChipsFor(draft, m, p), draft.InlineQuoteChips(icons.QuoteOpen)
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

func (a *view) removeQuoteChipFor(locale string, pc paneComposer, cardW float32, quoteID string) {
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
	draft.ComposerField.SyncChipsInDoc(a.buildComposerInlineChipsFor(draft, locales.In(locale), theme.Peek()), true, availW, fontSize, lineH, &draft.Input)
	draft.SyncInsertedChips()
	draft.QuoteChips.Version++
	a.syncDraftCrossWindow(pc)
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) buildQuoteChipContextMenuFor(pc paneComposer, cardW float32, q state.DraftQuote, menu *ui.Menu) {
	c := ui.Current()
	loc := ui.Untrack(c.Locale)
	m := locales.In(loc)
	menu.Item(m.QuotePopoverLabel()).OnClick(func() { a.toggleQuotePreviewFor(pc, q.Id, pc.draft.ComposerField.ChipRect(pane.QuoteChipID(q.Id))) })
	menu.Item(m.CommonCopy()).OnClick(func() {
		c.WriteClipboard(q.Text)
		a.PushToast(ui.Toast{Title: m.GalleryCopied(), Type: "success"})
	})
	menu.Separator()
	menu.Item(m.ChatRemoveQuote()).Danger().OnClick(func() { a.removeQuoteChipFor(loc, pc, cardW, q.Id) })
}

func (a *view) buildAttachmentStripFor(pc paneComposer, cardW func() float32) {
	c, pal := ui.Current(), theme.Reader()
	readRed, readMsgs := a.reducedReader(pal), func() locales.Messages { return locales.In(c.Locale()) }
	inkFaintCol, inkMutedCol := palFaint(pal), palMuted(pal)
	// 按 AttachmentChips.Version + ui.For 按 att.Id 挂载，打字与流式吐 token 期间零重建、不重播弹出动画。
	imgIDsMemo := ui.NewMemoFunc(func() []string {
		a.watchDomains(kit.DomainComposer)
		_ = pc.draft.AttachmentChips.Version
		var ids []string
		for _, item := range pc.draft.Attachments {
			if item.IsImage {
				ids = append(ids, item.Id)
			}
		}
		return ids
	}, slices.Equal)
	type attThumbSnap struct {
		name, mediaPath string
		loading         bool
	}
	type thumbKey struct {
		loading, imgLoad bool
		bmp              *ui.Bitmap
	}
	anim.NativeScrollHorizontal(
		pc.scoped("composer-attachments-scroll"),
		pc.draft.AttachmentChips.EnsureStripScroll(),
		anim.NativeScrollHorizontalOptions{},
		func(sc ui.Element) { sc.Style(s.Width(s.Fill)) },
		func() {
			ui.Row().Key(pc.scoped("composer-attachments")).Style(s.Padding(10, 16, 0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.For(imgIDsMemo, func(id string) string { return id }, func(attID string) {
					attMemo := ui.NewMemo(func() attThumbSnap {
						a.watchDomains(kit.DomainComposer)
						if att, ok := findAttachmentByID(pc.draft.Attachments, attID); ok {
							return attThumbSnap{att.Name, att.MediaPath, att.Loading}
						}
						return attThumbSnap{}
					})
					wrapHovered, rmHovered := ui.NewSignal(false), ui.NewSignal(false)
					ui.Box().Key(pc.scoped("att-wrap-"+attID)).Style(s.NoShrink(true), theme.MotionAttr(motion.TagPopSpec())).OnHover(wrapHovered.Set).Children(func() {
						ui.ButtonBase().Key(pc.scoped("att-tile-"+attID)).Style(
							s.Width(56), s.Height(56), s.BorderWidth(1), s.Overflow(s.Clip), s.Cursor(s.CursorPointer), s.Align(s.Center), s.Justify(s.Center), theme.HoverOf(pal),
							theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RBtn), s.BorderColor(cur.Line), s.Background(cur.Card), s.Hover(s.BorderColor(cur.LineFloat), s.Opacity(0.92)))
							}),
						).Label(func() string { return readMsgs().ChatPreviewImageLabel(attMemo.Get().name) }).
							Tooltip(func() string {
								return attMemo.Get().name + "\n" + kit.AttachmentKindLabel(readMsgs(), kit.AttachmentKindImage)
							}).
							ContextMenu(func(menu *ui.Menu) {
								if att, ok := findAttachmentByID(pc.draft.Attachments, attID); ok {
									a.buildAttachmentContextMenuFor(pc, cardW(), att, menu)
								}
							}).OnClick(func() {
							if att, ok := findAttachmentByID(pc.draft.Attachments, attID); ok && !att.Loading && att.MediaPath != "" {
								a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att)
							}
						}).Children(func() {
							thumbMemo := ui.NewMemo(func() thumbKey {
								_ = a.Composer.MediaBitmaps.EnsureVersion().Get()
								sn := attMemo.Get()
								if sn.loading {
									return thumbKey{loading: true}
								}
								var bmp *ui.Bitmap
								var imgLoad bool
								if a.host.MediaThumbBitmapState != nil && sn.mediaPath != "" {
									bmp, imgLoad = a.host.MediaThumbBitmapState(sn.mediaPath, state.MediaThumbSmallMax)
								}
								return thumbKey{imgLoad: imgLoad, bmp: bmp}
							})
							ui.DynamicOn(thumbMemo.Get, func(tk thumbKey) {
								switch {
								case tk.loading:
									anim.DrawStatusSpinner(15, inkFaintCol, ui.Untrack(readRed))
								case tk.bmp != nil:
									ui.Image(tk.bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
								case tk.imgLoad:
									ui.Icon(icons.Image).Style(s.Width(16), s.Height(16), s.TextColor(inkFaintCol))
								default:
									ui.Icon(icons.Image).Style(s.Width(16), s.Height(16), s.TextColor(inkMutedCol))
								}
							})
						})
						rmAlpha := anim.AnimateToOrJump(func() float32 { return anim.FadeRevealOpacity(wrapHovered.Get()) }, anim.HoverFadeAnimation(), readRed)
						ui.ButtonBase().Key(pc.scoped("att-rm-"+attID)).Style(
							s.Position(s.Absolute), s.Top(s.Offset(-6)), s.Right(s.Offset(-6)), s.Width(18), s.Height(18), s.Radius(9),
							s.BorderWidth(1), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), ui.LiveOpacity(rmAlpha),
							theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
								return s.Of(s.Background(cur.Float), s.BorderColor(cur.Line), s.Hover(s.Background(cur.CardHover)))
							}),
						).Label(func() string { return readMsgs().ChatRemoveAttachmentLabel(attMemo.Get().name) }).
							Tooltip(func() string { return readMsgs().ChatRemoveAttachmentTooltip(attMemo.Get().name) }).
							OnHover(rmHovered.Set).OnClick(func() { a.detachAttachmentFor(ui.Untrack(c.Locale), pc, cardW(), attID) }).Children(func() {
							ui.Icon(icons.Close).Style(s.Width(10), s.Height(10), s.TextColor(func() s.Color {
								cur := pal.Get()
								if rmHovered.Get() {
									return cur.Ink
								}
								return cur.InkMuted
							}))
						})
					})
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

func (a *view) openAttachmentTargetFor(pc paneComposer, att state.PendingAttachment) {
	a.openSentAttachmentTargetFor(pc.sid(), pendingAsSentAttachment(att), func() { a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att) })
}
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
	if c.Modifiers()&(ui.Cmd|ui.Ctrl) == 0 && a.isPathInWorkspaceFor(sid, target.Path) && a.host.OpenFilePreview != nil {
		a.host.OpenFilePreview(target.Path)
		return
	}
	mygo.Shell.ShowItemInFolder(target.Path)
}
func (a *view) buildAttachmentContextMenuFor(pc paneComposer, cardW float32, att state.PendingAttachment, menu *ui.Menu) {
	loc := ui.Untrack(ui.Current().Locale)
	a.buildSentAttachmentContextMenu(
		pendingAsSentAttachment(att),
		func() { a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att) },
		func() { a.detachAttachmentFor(loc, pc, cardW, att.Id) },
		menu,
	)
}
func (a *view) buildSentAttachmentContextMenu(target kit.SentAttachment, onPreviewImage, onRemove func(), menu *ui.Menu) {
	c := ui.Current()
	m := locales.In(ui.Untrack(c.Locale))
	onDisk, canCopyImg := strings.TrimSpace(target.Path) != "", target.IsImage && strings.TrimSpace(target.MediaPath) != ""
	canPreview, canCopy := target.IsImage && onPreviewImage != nil, canCopyImg || onDisk
	copyPath := func() {
		c.WriteClipboard(target.Path)
		a.PushToast(ui.Toast{Title: ui.Untrack(locales.MdContextCopiedPathToast), Type: "success"})
	}
	copyPrimary := func() {
		if canCopyImg {
			if a.host.CopyImageToClipboard != nil {
				if err := a.host.CopyImageToClipboard(target.MediaPath); err != nil {
					a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					return
				}
				a.PushToast(ui.Toast{Title: ui.Untrack(locales.ChatAttachmentImageCopiedToast), Type: "success"})
			}
			return
		}
		if onDisk {
			copyPath()
		}
	}
	hasTop := false
	if canPreview {
		hasTop = true
		menu.Item(ui.Untrack(locales.ChatAttachmentMenuPreview)).OnClick(onPreviewImage)
	}
	if onDisk {
		hasTop = true
		menu.Item(ui.Untrack(locales.ChatAttachmentMenuOpen)).OnClick(func() { a.openSentAttachmentExternal(m, target) })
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
		copyLabel := ui.Untrack(locales.SettingsModelsCopyPath)
		if canCopyImg {
			copyLabel = ui.Untrack(locales.ChatAttachmentMenuCopyImage)
		}
		menu.Item(copyLabel).OnClick(copyPrimary)
		if canCopyImg && onDisk {
			menu.Item(ui.Untrack(locales.SettingsModelsCopyPath)).OnClick(copyPath)
		}
	}
	if onRemove != nil {
		if hasTop || canCopy {
			menu.Separator()
		}
		if canCopy {
			menu.Item(ui.Untrack(locales.ChatAttachmentMenuCut)).OnClick(func() {
				copyPrimary()
				onRemove()
			})
		}
		menu.Item(ui.Untrack(locales.CommonRemove)).Danger().OnClick(onRemove)
	}
}
func (a *view) buildConnectMagpieButtonFor(pc paneComposer) {
	pal, hovered := theme.Reader(), ui.NewSignal(false)
	readLabel := locales.ChatConnectMagpie
	fgFn := func() s.Color {
		cur := pal.Get()
		if hovered.Get() {
			return cur.Ink
		}
		return cur.InkMuted
	}
	ui.ButtonBase().Key(pc.scoped("connect-magpie")).Style(
		s.Height(28), s.Shrink(1), s.MinWidth(0), s.Padding(0, 8), s.Gap(5), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), theme.HoverOf(pal),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.Hover(s.Background(cur.CardHover))) }),
	).Label(readLabel).OnHover(hovered.Set).OnClick(func() {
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
	}).Children(func() {
		ui.Icon(icons.Layers).Style(s.Width(13), s.Height(13), s.TextColor(fgFn), s.NoShrink(true))
		ui.Text(readLabel).Style(s.FontSize(theme.FontControl), s.TextColor(fgFn), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
	})
}
func (a *view) applyPendingDraftAndQuotes(loc string, pc paneComposer, cardW float32, isPopout, userTyped bool, chips []richinput.InlineChip, syncCross func()) {
	doCrossSync := func() {
		if syncCross != nil {
			syncCross()
			return
		}
		a.syncDraftCrossWindow(pc)
	}
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	if pc.draft.PendingDraft != "" || pc.draft.PendingDraftSet {
		appliedDraft, fromPeer := pc.draft.PendingDraft, pc.draft.PendingDraftFromPopout
		if isPopout {
			fromPeer = pc.draft.PendingDraftFromMain
		}
		pc.draft.PendingDraft = ""
		pc.draft.PendingDraftSet = false
		pc.draft.PendingDraftFromPopout = false
		pc.draft.PendingDraftFromMain = false
		if fromPeer && userTyped {
			doCrossSync()
		} else {
			pc.draft.ComposerField.ReplaceMarkdownWithChips(appliedDraft, &pc.draft.Input, chips, availW, fontSize, lineH)
			syncInsertedChipSetFor(pc.draft)
			if !fromPeer {
				doCrossSync()
			}
		}
	} else if userTyped {
		doCrossSync()
	}
	_ = a.materializePendingQuotesFor(pc, cardW) || (!userTyped && a.pruneRemovedQuoteChipsFor(pc, cardW, locales.In(loc), theme.Peek()))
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
