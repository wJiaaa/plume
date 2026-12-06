// chat_composer.go 负责主输入框卡片渲染、插件扩展槽接入、附件芯片同步与提交调度。
package composer

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/theme"
)

// buildComposerFor 为目标 ChatPane 渲染输入框卡片、队列条、审批横幅、插件扩展槽与底部工具栏。
func (a *view) buildComposerFor(c *ui.Context, p theme.Palette, centered bool, cp *pane.ChatPane) {
	m := locales.In(c.Locale())
	pc := a.composerBinding(cp)
	isChild := pc.cp.Mode == pane.ModeChild
	isPopout := pc.cp.IsPopout()
	if isChild || isPopout {
		centered = false
	}
	view := a.ViewForPane(pc.cp)
	loading := view != nil && view.Loading
	running := view != nil && view.Cancel != nil
	hasModel := a.hasModelForPane(pc)

	stageW := pc.cp.StageW
	if stageW <= 0 && pc.isLegacy {
		stageW = a.ChatSplit.StageW
	}
	outer := ui.Row(pc.key(c, "composer-dock")).FillWidth().Justify(ui.Center)
	maxW := a.ChatMaxWidth()
	var cardW float32
	switch {
	case isChild, isPopout:
		outerW := stageW
		if outerW <= 0 {
			outerW = outer.Bounds().W
		}
		if outerW <= 0 {
			outerW = pc.paneHandle.Bounds(c).W
		}
		// 子会话输入框窄栏左右 16px、底 19px 铺满，展开宽屏时按 ChatMaxWidth 居中收束，与上方消息流对齐且不过宽。
		padX, padB := float32(16), float32(19)
		if isPopout {
			padX, padB = 16, 14
		}
		outer.Padding(0, padX, padB, padX)
		if outerW > 0 {
			cardW = min(maxW, max(0, outerW-2*padX))
		}
	case centered:
		maxW = kit.WelcomeMaxWidth
		if stageW > 0 {
			cardW = min(maxW, max(0, stageW-48))
		}
		if cardW <= 0 {
			cardW = pc.compHandle.Bounds(c).W
		}
	default:
		// 和消息流一样优先使用当前帧舞台宽度，保证开合动画与首帧挂起时输入框和正文严格对齐。
		outerW := stageW
		if outerW <= 0 {
			outerW = outer.Bounds().W
		}
		if outerW <= 0 {
			outerW = pc.paneHandle.Bounds(c).W
		}
		padLeft, padRight := kit.ChatColumnInsets(outerW, maxW)
		outer.Padding(0, padRight, 19, padLeft)
		if outerW > 0 {
			cardW = min(maxW, max(0, outerW-padLeft-padRight))
		}
		if !pc.draft.ComposerArriveAt.IsZero() && !a.ReduceMotion(c) {
			from := ui.Pose{}
			if c.Now().Sub(pc.draft.ComposerArriveAt) < kit.FreshWindow {
				from = ui.Pose{Y: 16, Fade: 1}
			}
			anim.AnimateFrom(c, outer, from, ui.Pose{}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut})
		}
	}

	outer.Children(func() {
		stack := ui.Column(pc.key(c, "composer-stack")).Grow(1).MinWidth(0).MaxWidth(maxW).Gap(8)
		stack.Children(func() {
			if !centered && view != nil {
				if !isChild {
					cards.BuildHandedOffStripForSession(a.App, a.host.Cards, c, p, m, pc.cp.ID, pc.sid)
				}
				cards.BuildInlineTodoCard(a.App, a.host.Cards, c, view, composerColWidth(stageW, outer), p)
			}
			if !isChild && !isPopout && a.IsActivePane(pc.cp) {
				if a.host.BuildSetupStatusBar != nil {
					a.host.BuildSetupStatusBar(c, p)
				}
				if a.host.BuildComposerExtWidgets != nil {
					a.host.BuildComposerExtWidgets(c, p)
				}
			}
			if a.RT != nil && a.RT.Plugins != nil {
				a.RT.Plugins.BuildComposerAbove(c, p, m, stateplugins.ComposerAboveReq{
					PaneID:    pc.cp.ID,
					SessionID: pc.sid,
					CWD:       pc.cwd,
					Width:     cardW,
					Focused:   a.IsActivePane(pc.cp) || pc.compHandle.FocusWithin(c),
					IsChild:   isChild,
				})
			}
			chattools.BuildApprovalBannerFor(a.App, a.host.Tools, c, p, pc.cp)
			if view != nil && len(view.Queue) > 0 {
				a.buildQueueStripFor(c, view, pc, p)
			}
			ui.Box(pc.key(c, "composer-tray-wrap")).FillWidth().Children(func() {
				trayRadius := min(2*p.RBtn, 16)
				// 外层灰色托盘包住顶部工作区条与内部输入卡片，只由外层投射阴影避免两层间出现暗缝（对齐旧 Plume .plume-composer-tray）。
				ui.Column(pc.key(c, "composer-tray")).FillWidth().Radius(trayRadius).
					Background(p.ComposerTray).
					Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
					Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
					Children(func() {
						if !isChild && a.host.BuildComposerWorkspaceBar != nil {
							prev := a.Overlays.RenderPane
							a.Overlays.RenderPane = pc.cp
							a.host.BuildComposerWorkspaceBar(c, p)
							a.Overlays.RenderPane = prev
						}

						card := ui.Column(pc.key(c, "composer-card")).FillWidth().Radius(trayRadius).
							Background(p.Float).Clip().
							Bind(pc.compHandle)
						if pc.isLegacy {
							card.Bind(&pc.cp.Composer.ComposerHandle)
						}
						p.Hover(card)
						cardFocused := pc.compHandle.FocusWithin(c)

						card.Children(func() {
							if *pc.histCursor >= 0 {
								hist := a.userInputHistoryFor(view)
								if len(hist) == 0 {
									*pc.histCursor = -1
								} else {
									if *pc.histCursor >= len(hist) {
										*pc.histCursor = len(hist) - 1
									}
									ui.Row(pc.key(c, "history-banner")).FillWidth().Padding(10, 16, 0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, m.ChatHistoryPosition(*pc.histCursor+1, len(hist))).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum")
									})
								}
							}

							a.syncAttachmentLocaleOnChangeFor(c, pc, cardW, p)
							if hasImageAttachments(pc.draft.Attachments) {
								a.buildAttachmentStripFor(c, pc, cardW, p)
							}

							placeholder := composerPlaceholderFor(m, running, pc.cp)
							availW, fontSize, lineH := a.composerChipMetrics(cardW)
							chips := a.buildComposerInlineChipsFor(pc.draft, m, p)
							prevSynced := pc.draft.ComposerField.LastSyncedMD
							userTypedThisFrame := pc.draft.ComposerField.SyncExternalWithChips(&pc.draft.Input, chips, availW, fontSize, lineH)
							if userTypedThisFrame {
								a.reconcileAttachmentsFromEditorFor(c, pc, cardW, p)
								a.reconcileQuotesFromEditorFor(pc)
								chips = a.buildComposerInlineChipsFor(pc.draft, m, p)
							} else if pc.draft.ComposerField.LastSyncedMD != prevSynced {
								// 外部主动改写 Input（如切会话或测试直接写 Input）时刷新已落位芯片集合，不误删未落位条目。
								syncInsertedChipSetFor(pc.draft)
							}
							if pc.draft.PendingDraft != "" || pc.draft.PendingDraftSet {
								appliedDraft := pc.draft.PendingDraft
								fromPeer := pc.draft.PendingDraftFromPopout
								if isPopout {
									fromPeer = pc.draft.PendingDraftFromMain
								}
								pc.draft.PendingDraft = ""
								pc.draft.PendingDraftSet = false
								pc.draft.PendingDraftFromPopout = false
								pc.draft.PendingDraftFromMain = false
								if fromPeer && userTypedThisFrame {
									a.syncDraftCrossWindow(pc)
								} else {
									pc.draft.ComposerField.ReplaceMarkdownWithChips(appliedDraft, &pc.draft.Input, chips, availW, fontSize, lineH)
									syncInsertedChipSetFor(pc.draft)
									if !fromPeer {
										a.syncDraftCrossWindow(pc)
									}
								}
							} else if userTypedThisFrame {
								a.syncDraftCrossWindow(pc)
							}
							if a.materializePendingQuotesFor(pc, cardW) || (!userTypedThisFrame && a.pruneRemovedQuoteChipsFor(pc, cardW, m, p)) {
								chips = a.buildComposerInlineChipsFor(pc.draft, m, p)
							}
							if pc.ac.PendingCursor >= 0 {
								pc.draft.ComposerField.SetCaret(pc.ac.PendingCursor)
								pc.ac.PendingCursor = -1
							} else if pc.draft.PendingFocusEnd {
								pc.draft.ComposerField.SetCaretEnd()
								pc.draft.PendingFocusEnd = false
							}

							var skillNames []string
							if len(pc.ac.Skills) > 0 {
								skillNames = make([]string, len(pc.ac.Skills))
								for i, sk := range pc.ac.Skills {
									skillNames[i] = sk.Name
								}
							}
							_, winH := c.Size()
							var maxHeight float32
							if winH > 0 {
								maxHeight = winH / 3
							}
							tokensVersion := (pc.ac.ExtCacheGen << 20) ^ (len(pc.ac.Commands) << 10) ^ len(pc.ac.Skills)

							prevAfterSync := pc.draft.Input
							if pc.cp.Child.ComposerDisabled {
								a.buildDisabledComposerInput(c, p, pc, placeholder, fontSize, lineH)
							} else {
								input := richinput.View(c, &pc.draft.ComposerField, &pc.draft.Input, p, richinput.Options{
									Key:             pc.scoped("composer-input"),
									Label:           m.ChatComposerLabel(),
									Placeholder:     placeholder,
									GhostSuggestion: a.activeFollowupSuggestionFor(view, &pc, running),
									GhostHint:       m.FollowupTabHint(),
									FontSize:        fontSize,
									LineHeight:      lineH,
									CodeFont:        a.ResolvedCodeFont(),
									CodeFontSize:    a.Prefs.CodeFontSizeValue(),
									MinLines:        2,
									MaxLines:        8,
									MaxHeight:       maxHeight,
									PadTop:          12,
									PadRight:        16,
									PadBottom:       12,
									PadLeft:         16,
									AutoFocus:       centered,
									Handle:          pc.inputHandle,
									TokensVersion:   tokensVersion,
									Chips:           chips,
									ChipsVersion:    pc.draft.AttachmentChips.Version ^ (pc.draft.QuoteChips.Version << 10),
									OnChipClick: func(id string, rect ui.Rect) {
										if qid, ok := pane.ParseQuoteChipID(id); ok {
											a.toggleQuotePreviewFor(pc, qid, rect)
											return
										}
										if att, ok := findAttachmentByID(pc.draft.Attachments, id); ok {
											a.openAttachmentTargetFor(c, pc, att)
										}
									},
									OnChipContextMenu: func(id string, menu *ui.Menu) {
										if qid, ok := pane.ParseQuoteChipID(id); ok {
											if q, found := pc.draft.FindQuoteByID(qid); found {
												a.buildQuoteChipContextMenuFor(c, pc, cardW, p, q, menu)
											}
											return
										}
										if att, ok := findAttachmentByID(pc.draft.Attachments, id); ok {
											a.buildAttachmentContextMenuFor(c, pc, cardW, p, att, menu)
										}
									},
									TokenMatcher: func(paraIndex int, style richtext.ParagraphStyle, text string) []richinput.TokenSpan {
										return kit.MatchComposerCommandTokens(m, pc.ac.Commands, skillNames, paraIndex, style, text)
									},
									OnPasteImage: func() bool { return a.tryPasteClipboardImageFor(pc) },
									OnSubmit: func(later bool) {
										if pc.cp.Child.SteerMode {
											later = false
										}
										a.submitComposerForPane(pc, view, later)
									},
									OnKey: func(key ui.Key, mods ui.Modifiers) bool {
										if a.handleAutocompleteKeyFor(pc, key, mods) {
											return true
										}
										return a.handleComposerHistoryKeyFor(pc, view, key, mods)
									},
								})
								if pc.isLegacy {
									input.Bind(&pc.cp.Composer.InputHandle)
								}
								if !isChild && a.IsActivePane(pc.cp) {
									a.Overlays.ComposerFocusedLast = input.Focused()
								}
								if input.Focused() {
									cardFocused = true
								}
								if pc.draft.PendingFocus {
									pc.inputHandle.Focus(c)
									pc.draft.PendingFocus = false
								}
								editedAfterView := pc.draft.ComposerField.SyncExternalWithChips(&pc.draft.Input, chips, availW, fontSize, lineH)
								if editedAfterView {
									a.reconcileAttachmentsFromEditorFor(c, pc, cardW, p)
									a.reconcileQuotesFromEditorFor(pc)
								}
								if editedAfterView || pc.draft.Input != prevAfterSync {
									a.syncDraftCrossWindow(pc)
								}
								a.syncComposerAutocompleteFor(c, pc)
							}

							if !pc.cp.Child.ComposerDisabled {
								if hintName, argHint, ok := a.activeCommandArgHintFor(m, pc); ok {
									kit.BuildCommandArgHintRow(c, p, pc.scoped("composer-arg-hint"), 16, hintName, argHint)
								}
								a.buildExternalComposerHintFor(c, p, pc)
							}

							trimmedInput := strings.TrimSpace(pc.draft.Input)
							isBuiltinCmd := kit.IsOfflineExecutableCommand(trimmedInput)
							hasPayload := trimmedInput != "" || len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0
							popoutReady := !isPopout || (view != nil && !view.Disposed && !view.Truncating)
							canSend := !pc.cp.Child.ComposerDisabled && (isBuiltinCmd || (!loading && popoutReady && hasModel && a.RT != nil && a.RT.Agent != nil && hasPayload))
							submit := func() { a.submitComposerForPane(pc, view, false) }

							a.buildComposerToolbarFor(c, p, pc, cardW, hasModel, running, canSend, submit)
						})
						borderCol := p.Ink.Alpha(0.10)
						if pc.cp.Child.ComposerDisabled {
							borderCol = p.Ink.Alpha(0.08)
						} else if cardFocused {
							const accentWeight, inkAlpha = float32(0.34), float32(0.15)
							outAlpha := accentWeight + (1-accentWeight)*inkAlpha
							borderCol = p.Ink.Mix(p.Accent, accentWeight/outAlpha).Alpha(outAlpha)
						} else if card.Hovered() {
							borderCol = p.Ink.Alpha(0.15)
						}
						card.Border(1, borderCol)
					})
			})
		})
	})
}

// clearComposerTextOnly 仅清空当前激活窗格输入文本、历史游标与补全浮层，保留当前已挂接的附件与引文。
func (a *view) clearComposerTextOnly(setText func(string)) {
	pc := a.composerBinding(a.ActivePane())
	if setText != nil {
		setText("")
	} else {
		pc.draft.PendingDraft = ""
		pc.draft.PendingDraftSet = true
	}
	pc.draft.Input = ""
	pc.ac.Open = false
	pc.ac.Items = nil
	pc.ac.SlashWasActive = false
	*pc.histCursor = -1
	pc.draft.InputHistoryBackup = ""
	draftKey := a.CurrentID
	if draftKey == "" {
		draftKey = "blank:" + a.Prefs.SelectedProjectID
	}
	if len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0 {
		if a.Drafts == nil {
			a.Drafts = map[string]state.SessionDraft{}
		}
		atts := make([]state.PendingAttachment, len(pc.draft.Attachments))
		copy(atts, pc.draft.Attachments)
		qs := make([]state.DraftQuote, len(pc.draft.Quotes))
		copy(qs, pc.draft.Quotes)
		draft := state.SessionDraft{Attachments: atts, Quotes: qs}
		a.Drafts[draftKey] = draft
		a.SessionUIEntryFor(draftKey).Draft = draft
	} else {
		delete(a.Drafts, draftKey)
		if entry := a.Composer.SessionUIStore[draftKey]; entry != nil {
			entry.Draft = state.SessionDraft{}
		}
	}
	if a.CurrentID != "" && a.host.PushDraftToSessionWindow != nil {
		a.host.PushDraftToSessionWindow(a.CurrentID, "")
	}
}

func (a *view) clearComposerDraft(setText func(string)) {
	pc := a.composerBinding(a.ActivePane())
	pc.draft.Attachments = nil
	pc.draft.AttachmentChips.Reset()
	pc.draft.Quotes = nil
	pc.draft.QuoteChips.Reset()
	pc.draft.QuotePreviewID = ""
	a.clearComposerTextOnly(setText)
}
