// chat_composer_strips.go 渲染输入框上方的引用条、附件条、上下文环形指示器与连接引导按钮（排队条拆至 composer_queue_strip.go）。
package composer

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type composerChipsSnap struct {
	attVer         int
	quoteVer       int
	attCount       int
	quoteCount     int
	quotePreviewID string
	sessionSig     uint64
	skillSig       uint64
	locale         string
	sid            string
}

func (a *view) readComposerChipsSnap(draft *pane.ComposerDraftState, ac *pane.ComposerAutocompleteState, loc, sid string) composerChipsSnap {
	return composerChipsSnap{
		attVer:         draft.AttachmentChips.Version,
		quoteVer:       draft.QuoteChips.Version,
		attCount:       len(draft.Attachments),
		quoteCount:     len(draft.Quotes),
		quotePreviewID: draft.QuotePreviewID,
		sessionSig:     a.sessionChipsSignatureFor(draft, locales.In(loc)),
		skillSig:       a.skillChipsSignatureFor(draft, ac),
		locale:         loc,
		sid:            sid,
	}
}

func (a *view) buildComposerInlineChipsFor(draft *pane.ComposerDraftState, ac *pane.ComposerAutocompleteState, m locales.Messages) []richinput.InlineChip {
	attChips := a.buildInlineAttachmentChipsFor(draft, m)
	quoteChips := draft.InlineQuoteChips(icons.QuoteOpen)
	sessChips := a.buildInlineSessionChipsFor(draft, m)
	skillChips := a.buildInlineSkillChipsFor(draft, ac)
	total := len(attChips) + len(quoteChips) + len(sessChips) + len(skillChips)
	if total == 0 {
		return nil
	}
	out := make([]richinput.InlineChip, 0, total)
	out = append(out, attChips...)
	out = append(out, quoteChips...)
	out = append(out, sessChips...)
	out = append(out, skillChips...)
	return out
}
func (a *view) materializePendingQuotesFor(pc paneComposer, cardW float32) bool {
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	if !pc.draft.MaterializePendingQuotes(icons.QuoteOpen, availW, fontSize, lineH) {
		return false
	}
	a.syncDraftCrossWindow(pc)
	return true
}
func (a *view) clearPaneAnchor(cp *pane.ChatPane) {
	win := a.app.WindowForPane(cp)
	if win == nil {
		return
	}
	if cp == nil || win.AnchorPaneID == cp.ID {
		win.ClearAnchorPane()
	}
	if cp != nil {
		if ps := win.Pane(cp.ID); ps != nil {
			ps.SyncTransientComposerPopovers()
			return
		}
	}
	win.RefreshPanePopoverState()
}

func (a *view) reconcileQuotesFromEditorFor(pc paneComposer) {
	changed, closedPreview := pc.draft.ReconcileQuotesFromEditor()
	if closedPreview {
		a.clearPaneAnchor(pc.cp)
	}
	if changed {
		a.syncDraftCrossWindow(pc)
	}
}
func (a *view) pruneRemovedQuoteChipsFor(pc paneComposer, cardW float32, m locales.Messages) bool {
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	if !pc.draft.PruneRemovedQuoteChips(a.buildComposerInlineChipsFor(pc.draft, pc.ac, m), availW, fontSize, lineH) {
		return false
	}
	a.syncDraftCrossWindow(pc)
	return true
}

func (a *view) toggleQuotePreviewFor(pc paneComposer, quoteID string, rect ui.Rect) {
	if quoteID == "" {
		return
	}
	win := a.app.WindowForPane(pc.cp)
	ps := win.EnsurePane(pc.cp)
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	if pc.draft.QuotePreviewID == quoteID {
		pc.draft.QuotePreviewID, pc.draft.QuoteChips.AnchorRect = "", ui.Rect{}
		pc.draft.QuoteChips.Version++
		a.clearPaneAnchor(pc.cp)
		compSig.BumpDraft()
		ps.SyncTransientComposerPopovers()
		return
	}
	ps.CloseTransientPopovers()
	pc.draft.QuotePreviewID, pc.draft.QuoteChips.AnchorRect = quoteID, rect
	pc.draft.QuoteChips.Version++
	win.SetAnchorPane(pc.cp)
	compSig.BumpDraft()
	ps.SyncTransientComposerPopovers()
}

func (a *view) removeQuoteChipFor(locale string, pc paneComposer, cardW float32, quoteID string) {
	if quoteID == "" {
		return
	}
	draft := pc.draft
	if q, ok := draft.FindQuoteByID(quoteID); ok {
		draft.StashDetachedQuote(q)
	}
	if pc.cp != nil && pc.cp.IsPrimary() && !a.app.Composer.Panes.IsSplit() && a.host.RemoveQuote != nil {
		if draft.QuotePreviewID == quoteID {
			a.clearPaneAnchor(pc.cp)
		}
		a.host.RemoveQuote(quoteID)
	} else if _, closedPreview := draft.RemoveQuoteByID(quoteID); closedPreview {
		a.clearPaneAnchor(pc.cp)
	}
	availW, fontSize, lineH := a.composerChipMetrics(cardW)
	draft.ComposerField.SyncChipsInDoc(a.buildComposerInlineChipsFor(draft, pc.ac, locales.In(locale)), true, availW, fontSize, lineH, &draft.Input)
	draft.SyncInsertedChips()
	draft.QuoteChips.Version++
	a.syncDraftCrossWindow(pc)
	pc.cp.EnsureComposer().ComposerSignals().BumpDraft()
	if ps := a.app.PaneScopeFor(pc.cp); ps != nil {
		ps.SyncTransientComposerPopovers()
	}
}

func (a *view) renderQuoteChipMenuFor(pc paneComposer, cardW float32, q pane.DraftQuote, closeMenu func()) {
	c := ui.Current()
	add := func(key string, title func() string, danger bool, run func()) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Title: title, Danger: danger,
			OnClick: func() {
				closeMenu()
				run()
			},
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		add("quote-preview", locales.QuotePopoverLabel, false, func() {
			a.toggleQuotePreviewFor(pc, q.Id, pc.draft.ComposerField.ChipRect(pane.QuoteChipID(q.Id)))
		})
		add("quote-copy", locales.CommonCopy, false, func() {
			c.WriteClipboard(q.Text)
			a.app.PushToast(ui.Toast{Title: locales.GalleryCopied(), Type: "success"})
		})
		overlay.MenuSeparator()
		add("quote-rm", locales.ChatRemoveQuote, true, func() { a.removeQuoteChipFor(ui.Untrack(c.Locale), pc, cardW, q.Id) })
	})
}

func (a *view) buildAttachmentStripFor(pc paneComposer, cardW func() float32) {
	c := ui.Current()
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	stripCtxMenu := overlay.NewPointMenuController[string]()
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	// 按 AttachmentChips.Version + ui.For 按 att.Id 挂载，打字与流式吐 token 期间零重建、不重播弹出动画。
	imgIDsMemo := ui.NewMemoFunc(func() []string {
		_ = compSig.WatchDraftRev()
		_ = pc.draft.AttachmentChips.Version
		var ids []string
		for _, item := range pc.draft.Attachments {
			if item.IsImage {
				ids = append(ids, item.Id)
			}
		}
		return ids
	}, slices.Equal)
	batchTracker := newTileBatchTracker(ui.Untrack(imgIDsMemo.Get))
	firstWatch := true
	ui.WatchFunc(imgIDsMemo.Get, func(cur, _ []string) {
		if firstWatch {
			firstWatch = false
			return
		}
		batchTracker.syncAlive(cur)
	}, slices.Equal)
	layout.NativeScrollHorizontal(
		pc.scoped("composer-attachments-scroll"),
		pc.draft.AttachmentChips.EnsureStripScroll(),
		layout.NativeScrollHorizontalOptions{},
		func(sc ui.Element) { sc.Style(s.Width(s.Fill)) },
		func() {
			ui.Row().Key(pc.scoped("composer-attachments")).Style(s.Padding(10, 16, 0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.For(imgIDsMemo, func(id string) string { return id }, func(attID string) {
					attMemo := ui.NewMemo(func() attThumbSnap {
						_ = compSig.WatchDraftRev()
						if att, ok := findAttachmentByID(pc.draft.Attachments, attID); ok {
							return attThumbSnap{att.Name, att.MediaPath, att.Loading}
						}
						return attThumbSnap{}
					})
					staggerIdx := batchTracker.takeStaggerIdx(attID, ui.Untrack(imgIDsMemo.Get))
					a.buildAttachmentTile(attTileSpec{
						key:        func(part string) string { return pc.scoped(part + attID) },
						snap:       attMemo.Get,
						isImage:    true,
						staggerIdx: staggerIdx,
						label:      func() string { return readMsgs().ChatPreviewImageLabel(attMemo.Get().name) },
						tooltip: func() string {
							return attMemo.Get().name + "\n" + kit.AttachmentKindLabel(readMsgs(), kit.AttachmentKindImage)
						},
						onOpen: func() {
							if att, ok := findAttachmentByID(pc.draft.Attachments, attID); ok && !att.Loading && att.MediaPath != "" {
								a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att)
							}
						},
						onRemove: func() { a.detachAttachmentFor(ui.Untrack(c.Locale), pc, cardW(), attID) },
						onMenu:   func(pt ui.Point) { stripCtxMenu.Open(pt, attMemo.Peek().name, attID) },
					})
				})
			})
		})
	stripCtxMenu.Host(pc.scoped("composer-att-ctx"), overlay.PopoverWidthCompact, func(attID string, closeMenu func()) {
		if att, ok := findAttachmentByID(pc.draft.Attachments, attID); ok {
			a.renderAttachmentMenuFor(pc, cardW(), att, closeMenu)
		}
	})
}

func pendingAsSentAttachment(att pane.PendingAttachment) kit.SentAttachment {
	return kit.SentAttachment{
		Key: att.Id, Name: att.Name, Label: att.Label, Kind: resolveAttachmentKind(att),
		Path: strings.TrimSpace(att.SourcePath), MediaPath: strings.TrimSpace(att.MediaPath),
		IsImage: att.IsImage, IsFolder: att.IsFolder || att.Kind == kit.AttachmentKindFolder, Bodiless: att.Bodiless,
	}
}

func (a *view) openAttachmentTargetFor(pc paneComposer, att pane.PendingAttachment) {
	a.openSentAttachmentTargetFor(pc.sid(), pendingAsSentAttachment(att), func() { a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att) })
}
func (a *view) openSentAttachmentTargetFor(sid string, target kit.SentAttachment, onPreviewImage func()) {
	c := ui.Current()
	m := locales.In(ui.Untrack(c.Locale))
	if target.IsFolder && target.Path != "" {
		if !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
			return
		}
		a.app.OpenLocalPath(target.Path)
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
	if c.Modifiers()&(ui.Cmd|ui.Ctrl) == 0 && (a.isPathInWorkspaceFor(sid, target.Path) || kit.IsPreviewVideoExt(filepath.Ext(target.Path))) && a.host.OpenFilePreview != nil {
		a.host.OpenFilePreview(target.Path)
		return
	}
	mygo.Shell.ShowItemInFolder(target.Path)
}
func (a *view) renderAttachmentMenuFor(pc paneComposer, cardW float32, att pane.PendingAttachment, closeMenu func()) {
	loc := ui.Untrack(ui.Current().Locale)
	a.renderSentAttachmentMenu(
		pendingAsSentAttachment(att),
		func() { a.previewImageAttachmentFor(pc.cp.ID, pc.draft.Attachments, att) },
		func() { a.detachAttachmentFor(loc, pc, cardW, att.Id) },
		closeMenu,
	)
}
func (a *view) renderSentAttachmentMenu(target kit.SentAttachment, onPreviewImage, onRemove, closeMenu func()) {
	c := ui.Current()
	m := locales.In(ui.Untrack(c.Locale))
	onDisk, canCopyImg := strings.TrimSpace(target.Path) != "", target.IsImage && strings.TrimSpace(target.MediaPath) != ""
	canPreviewVideo := !target.IsImage && !target.IsFolder && onDisk && kit.IsPreviewVideoExt(filepath.Ext(target.Path)) && a.host.OpenFilePreview != nil
	canPreview, canCopy := (target.IsImage && onPreviewImage != nil) || canPreviewVideo, canCopyImg || onDisk
	copyPath := func() {
		c.WriteClipboard(target.Path)
		a.app.PushToast(ui.Toast{Title: ui.Untrack(locales.MdContextCopiedPathToast), Type: "success"})
	}
	copyPrimary := func() {
		if canCopyImg {
			if a.host.CopyImageToClipboard != nil {
				if err := a.host.CopyImageToClipboard(target.MediaPath); err != nil {
					a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
					return
				}
				a.app.PushToast(ui.Toast{Title: ui.Untrack(locales.ChatAttachmentImageCopiedToast), Type: "success"})
			}
			return
		}
		if onDisk {
			copyPath()
		}
	}
	add := func(key string, title func() string, danger bool, run func()) {
		overlay.MenuItem(overlay.MenuItemSpec{
			Key: key, Title: title, Danger: danger,
			OnClick: func() {
				if closeMenu != nil {
					closeMenu()
				}
				run()
			},
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		hasTop := false
		if canPreview {
			hasTop = true
			onPreview := onPreviewImage
			if canPreviewVideo {
				onPreview = func() { a.openVideoPreview(m, target) }
			}
			add("att-preview", locales.ChatAttachmentMenuPreview, false, onPreview)
		}
		if onDisk {
			hasTop = true
			add("att-open", locales.ChatAttachmentMenuOpen, false, func() { a.openSentAttachmentExternal(m, target) })
			add("att-reveal", func() string { return kit.PreferredEditorRevealLabel(locales.In(locales.ActiveLocale())) }, false, func() {
				if a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
					mygo.Shell.ShowItemInFolder(target.Path)
				}
			})
		}
		if canCopy {
			if hasTop {
				overlay.MenuSeparator()
			}
			copyLabel := locales.SettingsModelsCopyPath
			if canCopyImg {
				copyLabel = locales.ChatAttachmentMenuCopyImage
			}
			add("att-copy", copyLabel, false, copyPrimary)
			if canCopyImg && onDisk {
				add("att-copy-path", locales.SettingsModelsCopyPath, false, copyPath)
			}
		}
		if onRemove != nil {
			if hasTop || canCopy {
				overlay.MenuSeparator()
			}
			if canCopy {
				add("att-cut", locales.ChatAttachmentMenuCut, false, func() {
					copyPrimary()
					onRemove()
				})
			}
			add("att-remove", locales.CommonRemove, true, onRemove)
		}
	})
}
func (a *view) buildConfigureModelsButtonFor(pc paneComposer) {
	pal, readLabel := theme.Reader(), locales.ChatConfigureModels
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: pc.scoped("configure-models"), Label: readLabel, Tone: primitive.ToneGhost,
		Radius: primitive.RadiusBtn, Height: 28, Padding: s.Padding(0, 8), Gap: 5,
		ExtraStyle: []s.Attr{s.Shrink(1), s.MinWidth(0)},
		OnClick: func() {
			a.app.OpenSettings(statenav.SecModels)
			if pc.cp.IsPopout() {
				if rt := a.app.RT; rt != nil && rt.HasDispatch() {
					rt.Dispatch(func() {})
				}
				if a.app.Host.FocusMainWindow != nil {
					a.app.Host.FocusMainWindow()
				}
			}
		},
		Children: func(st primitive.InteractiveState) {
			fgFn := func() s.Color {
				cur := pal.Get()
				if st.Hovered() {
					return cur.Ink
				}
				return cur.InkMuted
			}
			ui.Icon(icons.Layers).Style(s.Width(13), s.Height(13), s.TextColor(fgFn), s.NoShrink(true))
			ui.Text(readLabel).Style(s.FontSize(theme.FontControl), s.TextColor(fgFn), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		},
	})
}
func (a *view) syncComposerFromState(
	c *ui.Context,
	pc paneComposer,
	isPopout bool,
	inputSig *ui.Signal[string],
	peekCardW func() float32,
	syncChipsRev func(loc, sid string) bool,
	curSID string,
	sidChanged, hasNewCmd bool,
	cmd pane.DraftSyncCommand,
) {
	cw, loc := peekCardW(), ui.Untrack(c.Locale)
	a.syncAttachmentLocaleOnChangeFor(loc, pc, cw)
	availW, fs, lh := a.composerChipMetrics(cw)
	chips := a.buildComposerInlineChipsFor(pc.draft, pc.ac, locales.In(loc))
	hadPending := pc.draft.PendingDraft != "" || pc.draft.PendingDraftSet
	a.applyPendingDraftAndQuotes(loc, pc, cw, isPopout, false, chips, nil)
	if sidChanged || (hasNewCmd && !hadPending) || pc.draft.Input != pc.draft.ComposerField.LastSyncedMD {
		// 跨会话复用常驻输入框或收到草稿同步指令时即使文本同为空串也强制重置文档，清空旧撤销栈、选区与 IME 组合态。
		pc.draft.ComposerField.SetMarkdownWithChips(pc.draft.Input, &pc.draft.Input, chips, availW, fs, lh)
		syncInsertedChipSetFor(pc.draft)
	}
	if hasNewCmd && cmd.FocusEnd && !hadPending {
		pc.draft.ComposerField.SetCaretEnd()
	}
	if inputSig.Peek() != pc.draft.Input {
		inputSig.Set(pc.draft.Input)
	}
	if strings.HasPrefix(strings.TrimLeft(pc.draft.Input, " \t"), "/") || strings.ContainsRune(pc.draft.Input, '$') {
		a.ensureLocalExtensionsLoadedFor(pc)
	}
	if pc.draft.PendingFocus {
		c.Post(func() {
			if pc.draft.PendingFocus && pc.inputEl != nil && pc.inputEl.Valid() {
				pc.draft.PendingFocus = false
				pc.inputEl.Focus()
			}
		})
	}
	syncChipsRev(loc, curSID)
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
	_ = a.materializePendingQuotesFor(pc, cardW) || (!userTyped && a.pruneRemovedQuoteChipsFor(pc, cardW, locales.In(loc)))
	if pc.ac.PendingCursor >= 0 {
		pc.draft.ComposerField.SetCaret(pc.ac.PendingCursor)
		pc.ac.PendingCursor = -1
	} else if pc.draft.PendingFocusEnd {
		pc.draft.ComposerField.SetCaretEnd()
		pc.draft.PendingFocusEnd = false
	}
}
func (a *view) openVideoPreview(m locales.Messages, target kit.SentAttachment) {
	if a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		a.host.OpenFilePreview(target.Path)
	}
}
func (a *view) openSentAttachmentExternal(m locales.Messages, target kit.SentAttachment) {
	if !a.checkSentPathExists(m, target.Label, target.Name, target.Path) {
		return
	}
	if pref := strings.TrimSpace(a.app.Prefs.PreferredEditor()); !target.IsFolder && pref != "" && pref != kit.PreferredEditorReveal {
		if ed, ok := kit.PreferredEditorFor(pref); ok {
			if err := kit.OpenPathInEditor(ed, target.Path, 0); err != nil {
				a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			return
		}
	}
	a.app.OpenLocalPath(target.Path)
}

// buildSessionQueueSlotFor 为单一会话提供受控排队条入退场宿主：
// 同一会话内队列排空时平滑折叠淡出，切换会话时由外层会话键或 sessionSwitched 单帧卸载，严禁 flagExiting 跨会话残影。
func (a *view) buildSessionQueueSlotFor(sv *state.SessionView, pc paneComposer) {
	pal := theme.Reader()
	readRed := a.reducedReader(pal)
	// 按 *state.SessionView 指针判定是否仍在同一会话，兼容空白草稿首条消息发送后 Draft→Views[newID] 原地晋升。
	sessionSwitched := func() bool { return a.app.ViewForPane(pc.cp) != sv }
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	hasQueueMemo := ui.NewMemo(func() bool {
		_, _ = a.app.WatchStageNav(), a.app.WatchViewsRev()
		_, _ = a.app.ViewSignal(sv.Id, sv).WatchQueue(), compSig.WatchDraftRev()
		return !sessionSwitched() && hasHumanQueueItems(sv.Queue)
	})
	exitSpec := ui.Animation{Duration: motion.CollapseSpec().Transition.ExitDuration, Ease: motion.EaseIn}
	initVis := float32(0)
	if ui.Untrack(hasQueueMemo.Get) {
		initVis = 1
	}
	exitProg := ui.NewAnimated(initVis, exitSpec)
	firstVis := true
	ui.Watch(hasQueueMemo.Get, func(nowVis, _ bool) {
		if firstVis {
			firstVis = false
			return
		}
		if nowVis {
			exitProg.Jump(1)
			return
		}
		if sessionSwitched() || ui.Untrack(readRed) {
			exitProg.Jump(0)
			return
		}
		exitProg.Animate(0, exitSpec)
	})
	mountedMemo := ui.NewMemo(func() bool {
		_, _ = a.app.WatchStageNav(), a.app.WatchViewsRev()
		return !sessionSwitched() && (hasQueueMemo.Get() || exitProg.Get() > 0.005)
	})
	ui.Show(mountedMemo, func() {
		clip := ui.Box().Key(pc.scoped("queue-slot")).Style(s.Width(s.Fill), s.Shrink(0))
		var innerSize ui.Reader[ui.Size]
		clip.Children(func() {
			inner := ui.Box().Key(pc.scoped("queue-slot-inner")).Style(
				s.Width(s.Fill), s.Shrink(0),
				s.When(func() bool { return exitProg.Get() < 0.998 },
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
				),
			).IgnoreInput(func() bool { return !hasQueueMemo.Get() })
			innerSize = inner.Size()
			inner.Children(func() {
				a.buildQueueStripFor(sv, pc)
			})
		})
		clip.Style(s.Dynamic(func() s.Attr {
			g := exitProg.Get()
			if g >= 0.998 {
				return s.Attr{}
			}
			return s.Of(
				s.Overflow(s.ClipY),
				s.Height(max(float32(0), g*innerSize.Get().Height)),
				s.Opacity(min(float32(1), g*1.25)),
			)
		}))
	})
}

func (a *view) hasDockedPlanForPane(cp *pane.ChatPane, sv *state.SessionView) bool {
	win := a.app.CurrentWindow()
	prev := win.RenderPane
	win.RenderPane = cp
	// 新建草稿落盘后 sv.UiKey() 仍保留 draft-0x...，优先按 sv.Id 对齐 UnifiedPlanManager。
	ok := cards.HasDockedComposerPlan(a.app, sv, cmp.Or(strings.TrimSpace(sv.Id), sv.UiKey()))
	win.RenderPane = prev
	return ok
}

func (a *view) composerAuxFlags(
	pc paneComposer,
	centered, isChild bool,
	currentView func() *state.SessionView,
	suppressTodo func() bool,
) (planOrTodo, queue bool) {
	_, _, _ = a.app.WatchStageNav(), a.app.WatchViewsRev(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
	sv := currentView()
	if sv == nil {
		return false, false
	}
	if sig := a.app.ViewSignal(pc.sid(), sv); sig != nil {
		_, _, _ = sig.WatchQueue(), sig.WatchTodo(), sig.WatchMessages()
	}
	queue = hasHumanQueueItems(sv.Queue)
	if centered {
		return false, queue
	}
	rightBusy, planKey := false, cmp.Or(strings.TrimSpace(sv.Id), sv.UiKey())
	if !isChild {
		if panePlan := a.app.PlanCardStateFor(pc.cp); panePlan != nil {
			rightBusy = panePlan.IsRightPlanDocked() || panePlan.IsRightPlanAlive()
		} else if envSt := a.app.EnvCardStateFor(pc.cp); envSt != nil {
			_ = envSt.Version()
			rightBusy = envSt.IsRightPlanDocked() || envSt.IsRightPlanAlive()
		}
		a.app.AgentRuntime.Workflow.EnsureInit()
		_ = a.app.AgentRuntime.Workflow.Plans.SessionSignal(planKey).Get()
		if !rightBusy && (suppressTodo == nil || !suppressTodo()) {
			planOrTodo = a.hasDockedPlanForPane(pc.cp, sv)
		}
	}
	if !planOrTodo && !rightBusy && !a.app.Prefs.TodoInTranscript() && (suppressTodo == nil || !suppressTodo()) {
		planOrTodo = cards.HasOpenSessionTodos(a.app, sv)
	}
	return planOrTodo, queue
}
