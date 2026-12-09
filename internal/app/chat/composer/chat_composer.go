// chat_composer.go 负责主输入框卡片渲染、插件扩展槽接入、附件芯片同步与提交调度。
package composer

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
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

func (a *view) watchDomains(ds ...kit.UIDomain) {
	for _, d := range ds {
		_ = a.Signals.Watch(d)
	}
}

// buildComposerFor 为目标 ChatPane 渲染 Retained 响应式输入框卡片、队列条、审批横幅、插件扩展槽与底部工具栏。
// 保证输入文字、切换模型/权限/思考档位、增删附件/引用芯片、排队条拖拽排序期间 richinput 零重建、零失焦。
func (a *view) buildComposerFor(centered bool, cp *pane.ChatPane) {
	c, pc := ui.Current(), a.composerBinding(cp)
	isChild, isPopout := pc.cp.Mode == pane.ModeChild, pc.cp.IsPopout()
	if isChild || isPopout {
		centered = false
	}
	initLoc := ui.Untrack(c.Locale)
	readMaxW := func() float32 {
		if centered {
			return kit.WelcomeMaxWidth
		}
		a.watchDomains(kit.DomainSettings)
		return a.ChatMaxWidth()
	}
	pal := theme.Reader()
	initM := locales.In(initLoc)
	var outer, card ui.Element
	var outerSize, paneSize, cardSize ui.Reader[ui.Size]
	if pc.paneEl != nil && pc.paneEl.Valid() {
		paneSize = pc.paneEl.Size()
	}
	resolveOuterW := func() float32 {
		var legacyW, outW, paneW, bW float32
		if pc.isLegacy {
			legacyW = a.ChatSplit.StageW
		}
		if outerSize != nil {
			outW = outerSize.Get().Width
		}
		if paneSize != nil {
			paneW = paneSize.Get().Width
		}
		if pc.paneEl != nil && pc.paneEl.Valid() {
			bW = pc.paneEl.Bounds().W
		}
		return cmp.Or(pc.cp.StageW, legacyW, outW, paneW, pc.cp.PaneRect.W, bW)
	}
	resolveCardW := func() float32 {
		if cardSize != nil && cardSize.Get().Width > 0 {
			return cardSize.Get().Width
		}
		return fallbackComposerCardW(resolveOuterW(), ui.Untrack(readMaxW), centered, isChild || isPopout, pc.compEl)
	}
	peekCardW := func() float32 { return ui.Untrack(resolveCardW) }
	// 首帧同步初始化（全在 Untrack 中执行，零 Untracked 读取）。
	ui.Untrack(func() struct{} {
		cw := resolveCardW()
		a.syncAttachmentLocaleOnChangeFor(initLoc, pc, cw)
		availW, fs, lh := a.composerChipMetrics(cw)
		chips, prevSynced := a.buildComposerInlineChipsFor(pc.draft, initM, pal.Peek()), pc.draft.ComposerField.LastSyncedMD
		edited := pc.draft.ComposerField.SyncExternalWithChips(&pc.draft.Input, chips, availW, fs, lh)
		if edited {
			a.reconcileAttachmentsFromEditorFor(initLoc, pc, cw)
			a.reconcileQuotesFromEditorFor(pc)
			chips = a.buildComposerInlineChipsFor(pc.draft, initM, pal.Peek())
		} else if pc.draft.ComposerField.LastSyncedMD != prevSynced {
			syncInsertedChipSetFor(pc.draft)
		}
		a.applyPendingDraftAndQuotes(initLoc, pc, cw, isPopout, edited, chips)
		return struct{}{}
	})
	inputSig, chipsRevSig := ui.NewSignal(pc.draft.Input), ui.NewSignal(pc.draft.AttachmentChips.Version^(pc.draft.QuoteChips.Version<<10))
	bumpChipsRev := func() {
		next := pc.draft.AttachmentChips.Version ^ (pc.draft.QuoteChips.Version << 10)
		if next == chipsRevSig.Peek() {
			next++
		}
		chipsRevSig.Set(next)
	}
	syncInputSig := func() {
		if inputSig.Peek() != pc.draft.Input {
			inputSig.Set(pc.draft.Input)
		}
	}
	outer = ui.Row().Key(pc.scoped("composer-dock")).PassThrough(true)
	outerSize = outer.Size()
	pc.cp.EnsureComposerDockH()
	if !centered {
		ui.Watch(outerSize.Get, func(sz, _ ui.Size) { pc.cp.SetComposerDockH(sz.Height) })
	}
	outer.Style(s.Width(s.Fill), s.Justify(s.Center), s.Dynamic(func() s.Attr {
		a.watchDomains(kit.DomainLayout)
		switch {
		case isChild:
			return s.Padding(0, 16, 19, 16)
		case isPopout:
			return s.Padding(0, 16, 14, 16)
		case centered:
			return s.Padding(0)
		default:
			pl, pr := kit.ChatColumnInsets(resolveOuterW(), readMaxW())
			return s.Padding(0, pr, 19, pl)
		}
	}))
	a.applyComposerDockFlight(outer, pc, centered, isChild || isPopout)
	currentView := func() *state.SessionView { return a.ViewForPane(pc.cp) }
	hasModelFn := func() bool {
		a.watchDomains(kit.DomainComposer, kit.DomainSettings)
		return a.hasModelForPane(pc)
	}
	runningFn := func() bool {
		a.watchDomains(kit.DomainChat)
		sv := currentView()
		return sv != nil && sv.Cancel != nil
	}
	canSendFn := func() bool {
		a.watchDomains(kit.DomainChat, kit.DomainComposer)
		sv := currentView()
		trimmed := strings.TrimSpace(inputSig.Get())
		if pc.cp.Child.ComposerDisabled || pc.draft.HasLoadingAttachments() {
			return false
		}
		if kit.IsOfflineExecutableCommand(trimmed) {
			return true
		}
		hasPayload := trimmed != "" || len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0
		popoutReady := !isPopout || (sv != nil && !sv.Disposed && !sv.Truncating)
		viewReady := sv == nil || !sv.Loading
		return viewReady && popoutReady && hasModelFn() && a.RT != nil && a.RT.Agent != nil && hasPayload
	}
	inputFocusedSig, cardHoveredSig := ui.NewSignal(false), ui.NewSignal(false)
	outer.Children(func() {
		ui.Column().Key(pc.scoped("composer-stack")).Style(
			s.Grow(1), s.MinWidth(0), s.MaxWidth(func() s.Length { return s.Px(readMaxW()) }), s.Gap(8),
		).Children(func() {
			if !centered {
				colWFn, suppressTodo := pc.cp.MainColWidthReader(resolveOuterW), func() bool { return chattools.ApprovalBannerSuppressesInlineCard(a.App, pc.cp) }
				type viewSlotKey struct {
					sv       *state.SessionView
					sid, loc string
				}
				ui.DynamicOn(ui.NewMemo(func() viewSlotKey {
					a.watchDomains(kit.DomainChat, kit.DomainLayout)
					if sv := currentView(); sv != nil {
						return viewSlotKey{sv, pc.sid(), c.Locale()}
					}
					return viewSlotKey{}
				}).Get, func(k viewSlotKey) {
					if k.sv != nil {
						if !isChild {
							cards.BuildHandedOffStripForSession(a.App, a.host.Cards, locales.In(k.loc), pc.cp.ID, k.sid)
							cards.BuildDockedComposerPlanLive(a.App, a.host.Cards, k.sv)
						}
						anim.InlineRelayFade(
							pc.scoped("todo-inline-relay"),
							suppressTodo,
							func() bool { return cards.HasOpenSessionTodos(a.App, k.sv) },
							a.reducedReader(pal),
							func() {
								cards.BuildInlineTodoCardLive(a.App, a.host.Cards, k.sv, colWFn, suppressTodo)
							},
						)
					}
				})
			}
			if !isChild && !isPopout {
				ui.Show(ui.NewMemo(func() bool {
					a.watchDomains(kit.DomainChat, kit.DomainComposer, kit.DomainLayout, kit.DomainOverlays)
					return a.IsActivePane(pc.cp)
				}), func() {
					if a.host.BuildSetupStatusBar != nil {
						a.host.BuildSetupStatusBar()
					}
					if a.host.BuildComposerExtWidgets != nil {
						a.host.BuildComposerExtWidgets()
					}
				})
			}
			if a.RT != nil && a.RT.Plugins != nil {
				type aboveKeyT struct {
					p, s, c, l string
					sig        uint64
				}
				aboveKey := ui.NewMemo(func() aboveKeyT {
					a.watchDomains(kit.DomainChat, kit.DomainPlugins)
					return aboveKeyT{pc.cp.ID, pc.sid(), pc.cwd(), c.Locale(), a.RT.Plugins.ComposerAboveSignature()}
				})
				ui.DynamicOn(aboveKey.Get, func(ak aboveKeyT) {
					req := stateplugins.ComposerAboveReq{
						PaneID:    ak.p,
						SessionID: ak.s,
						CWD:       ak.c,
						Width:     peekCardW(),
						Focused:   a.IsActivePane(pc.cp),
						IsChild:   isChild,
					}
					a.RT.Plugins.BuildComposerAbove(locales.In(ak.l), req)
				})
			}
			if !pc.cp.FloatingApprovalHost {
				chattools.BuildApprovalBannerFor(a.App, a.host.Tools, pc.cp)
			}
			ui.DynamicOn(ui.NewMemo(func() *state.SessionView {
				a.watchDomains(kit.DomainChat, kit.DomainComposer)
				if sv := currentView(); sv != nil && len(sv.Queue) > 0 {
					return sv
				}
				return nil
			}).Get, func(sv *state.SessionView) {
				if sv != nil {
					a.buildQueueStripFor(sv, pc)
				}
			})
			card = ui.Column().Key(pc.scoped("composer-card")).Ref(pc.compEl)
			cardSize = card.Size()
			card.Style(
				s.Width(s.Fill), s.Overflow(s.Clip), s.BorderWidth(1), theme.HoverOf(pal),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					if pc.cp.Child.ComposerDisabled {
						return s.Of(s.Radius(cur.RDialog), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
					}
					focused := inputFocusedSig.Get() || (card.Valid() && card.FocusWithin())
					return composerCardSurfaceAttr(cur, focused, cardHoveredSig.Get())
				}),
			).OnHover(cardHoveredSig.Set)
			if pc.isLegacy && pc.cp != nil && pc.compEl != &pc.cp.Composer.ComposerHandle {
				pc.cp.Composer.ComposerHandle = card
			}
			card.Children(func() {
				ui.Show(func() bool {
					a.watchDomains(kit.DomainComposer)
					return *pc.histCursor >= 0 && len(a.userInputHistoryFor(currentView())) > 0
				}, func() {
					ui.Row().Key(pc.scoped("history-banner")).Style(s.Width(s.Fill), s.Padding(10, 18, 0, 18), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(func() string {
							a.watchDomains(kit.DomainComposer)
							hist := a.userInputHistoryFor(currentView())
							if len(hist) == 0 {
								return ""
							}
							return locales.ChatHistoryPosition(min(max(*pc.histCursor, 0), len(hist)-1)+1, len(hist))
						}).Style(s.FontSize(12), s.TextColor(palFaint(pal)), s.FontFeatures("tnum"))
					})
				})
				hasImages := func() bool {
					a.watchDomains(kit.DomainComposer)
					return hasImageAttachments(pc.draft.Attachments)
				}
				ui.Show(hasImages, func() {
					a.buildAttachmentStripFor(pc, peekCardW)
				})
				_, fontSize, lineH := a.composerChipMetrics(0)
				if pc.cp.Child.ComposerDisabled {
					a.buildDisabledComposerInput(pc, composerPlaceholderFor(initM, ui.Untrack(runningFn), pc.cp), fontSize, lineH)
				} else {
					a.buildComposerRichInput(composerRichInputParams{
						c:               c,
						pal:             pal,
						initM:           initM,
						pc:              pc,
						centered:        centered,
						isChild:         isChild,
						fontSize:        fontSize,
						lineH:           lineH,
						inputSig:        inputSig,
						chipsRevSig:     chipsRevSig,
						inputFocusedSig: inputFocusedSig,
						currentView:     currentView,
						runningFn:       runningFn,
						resolveCardW:    resolveCardW,
						peekCardW:       peekCardW,
						syncInputSig:    syncInputSig,
					})
					a.buildExternalComposerHintFor(pc)
				}
				a.buildComposerToolbarFor(pc, resolveCardW, hasModelFn, runningFn, canSendFn, func() {
					a.submitComposerForPane(pc, currentView(), false)
					syncInputSig()
				})
			})
		})
	})

	a.watchComposerSync(c, pal, pc, isPopout, inputSig, inputFocusedSig, peekCardW, bumpChipsRev)
}

type composerRichInputParams struct {
	c               *ui.Context
	pal             ui.Reader[theme.Palette]
	initM           locales.Messages
	pc              paneComposer
	centered        bool
	isChild         bool
	fontSize        float32
	lineH           float32
	inputSig        *ui.Signal[string]
	chipsRevSig     *ui.Signal[int]
	inputFocusedSig *ui.Signal[bool]
	currentView     func() *state.SessionView
	runningFn       func() bool
	resolveCardW    func() float32
	peekCardW       func() float32
	syncInputSig    func()
}

func composerCardSurfaceAttr(cur theme.Palette, focused, hovered bool) s.Attr {
	d := cur.DarkMix
	borderCol := cur.Ink.Alpha(theme.Lerp(0.13, 0.16, d))
	contactA := theme.Lerp(0.08, 0.34, d)
	ambientA := theme.Lerp(0.11, 0.48, d)
	ambientBlur := float32(28)
	ambientY := float32(10)
	if focused {
		borderCol = cur.Ink.Alpha(theme.Lerp(0.26, 0.36, d))
		contactA = theme.Lerp(0.11, 0.42, d)
		ambientA = theme.Lerp(0.15, 0.56, d)
		ambientBlur = 32
		ambientY = 12
	} else if hovered {
		borderCol = cur.Ink.Alpha(theme.Lerp(0.18, 0.24, d))
		contactA = theme.Lerp(0.095, 0.38, d)
		ambientA = theme.Lerp(0.13, 0.52, d)
	}
	return s.Of(
		s.Radius(cur.RDialog),
		s.Background(cur.Float),
		s.BorderColor(borderCol),
		s.Shadow(
			s.BoxShadow{Y: 2, Blur: 8, Spread: -2, Color: s.RGBA(0, 0, 0, contactA)},
			s.BoxShadow{Y: ambientY, Blur: ambientBlur, Spread: -6, Color: s.RGBA(0, 0, 0, ambientA)},
		),
	)
}

func (a *view) buildComposerRichInput(p composerRichInputParams) {
	c := p.c
	pal := p.pal
	initM := p.initM
	pc := p.pc
	centered := p.centered
	isChild := p.isChild
	fontSize := p.fontSize
	lineH := p.lineH
	inputSig := p.inputSig
	chipsRevSig := p.chipsRevSig
	inputFocusedSig := p.inputFocusedSig
	currentView := p.currentView
	runningFn := p.runningFn
	resolveCardW := p.resolveCardW
	peekCardW := p.peekCardW
	syncInputSig := p.syncInputSig
	pendingFocus := pc.draft.PendingFocus
	if pendingFocus {
		c.Post(func() { pc.draft.PendingFocus = false })
	}
	sid, winSize := pc.sid(), c.Size()
	hasHumanCard := sid != "" && slices.ContainsFunc(a.Overlays.Approvals, func(pa *state.PendingApproval) bool { return pa != nil && pa.Req.SessionID == sid })
	input := richinput.View(&pc.draft.ComposerField, inputSig, pal, richinput.Options{
		Key: pc.scoped("composer-input"), LabelFunc: locales.ChatComposerLabel,
		Placeholder: composerPlaceholderFor(initM, ui.Untrack(runningFn), pc.cp),
		PlaceholderFunc: func() string {
			return composerLivePlaceholderFor(locales.In(c.Locale()), runningFn(), pc.cp, resolveCardW())
		},
		GhostSuggestion: func() string {
			a.watchDomains(kit.DomainChat, kit.DomainComposer, kit.DomainPlugins)
			if inputSig.Get() != "" {
				return ""
			}
			return a.activeFollowupSuggestionFor(currentView(), &pc, runningFn())
		},
		GhostHintFunc: locales.FollowupTabHint, FontSize: fontSize, LineHeight: lineH,
		CodeFont: a.ResolvedCodeFont(), CodeFontSize: a.Prefs.CodeFontSizeValue(), MinLines: 1, MaxLines: 8,
		MaxHeightFunc: func() float32 { return winSize.Get().Height / 3 },
		PadTop:        14, PadRight: 18, PadBottom: 8, PadLeft: 18, AutoFocus: (centered && !hasHumanCard) || pendingFocus, Ref: pc.inputEl,
		TokensVersion: func() int {
			a.watchDomains(kit.DomainComposer)
			return (pc.ac.ExtCacheGen << 20) ^ (len(pc.ac.Commands) << 10) ^ len(pc.ac.Skills)
		},
		Chips: func() []richinput.InlineChip {
			return a.buildComposerInlineChipsFor(pc.draft, locales.In(ui.Untrack(c.Locale)), pal.Peek())
		},
		ChipsVersion: chipsRevSig.Get,
		OnChipClick: func(id string, rect ui.Rect) {
			if qid, ok := pane.ParseQuoteChipID(id); ok {
				a.toggleQuotePreviewFor(pc, qid, rect)
			} else if att, ok := findAttachmentByID(pc.draft.Attachments, id); ok {
				a.openAttachmentTargetFor(pc, att)
			}
		},
		OnChipContextMenu: func(id string, menu *ui.Menu) {
			if qid, ok := pane.ParseQuoteChipID(id); ok {
				if q, found := pc.draft.FindQuoteByID(qid); found {
					a.buildQuoteChipContextMenuFor(pc, peekCardW(), q, menu)
				}
			} else if att, ok := findAttachmentByID(pc.draft.Attachments, id); ok {
				a.buildAttachmentContextMenuFor(pc, peekCardW(), att, menu)
			}
		},
		TokenMatcher: func(paraIndex int, style richtext.ParagraphStyle, text string) []richinput.TokenSpan {
			var skillNames []string
			if len(pc.ac.Skills) > 0 {
				skillNames = make([]string, len(pc.ac.Skills))
				for i, sk := range pc.ac.Skills {
					skillNames[i] = sk.Name
				}
			}
			return kit.MatchComposerCommandTokens(locales.In(ui.Untrack(c.Locale)), pc.ac.Commands, skillNames, paraIndex, style, text)
		},
		OnPasteImage: func() bool { return a.tryPasteClipboardImageFor(pc) },
		OnSubmit: func(later bool) {
			a.submitComposerForPane(pc, currentView(), later && !pc.cp.Child.SteerMode)
			syncInputSig()
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			if a.host.HandleGlobalKey != nil && a.host.HandleGlobalKey(mods, key) {
				return true
			}
			if a.handleAutocompleteKeyFor(pc, key, mods) || a.handleComposerHistoryKeyFor(pc, currentView(), key, mods) {
				syncInputSig()
				return true
			}
			return false
		},
	})
	if pc.isLegacy {
		input.Ref(&pc.cp.Composer.InputHandle)
	}
	ui.Watch(input.Focused, func(in, _ bool) {
		inputFocusedSig.Set(in)
		if !isChild && a.IsActivePane(pc.cp) {
			a.Overlays.ComposerFocusedLast = in
		}
	})
}
func (a *view) watchComposerSync(
	c *ui.Context,
	pal ui.Reader[theme.Palette],
	pc paneComposer,
	isPopout bool,
	inputSig *ui.Signal[string],
	inputFocusedSig *ui.Signal[bool],
	peekCardW func() float32,
	bumpChipsRev func(),
) {
	ui.Watch(inputSig.Get, func(next, _ string) {
		if next == pc.draft.Input {
			return
		}
		pc.draft.Input = next
		cw, loc := peekCardW(), ui.Untrack(c.Locale)
		a.reconcileAttachmentsFromEditorFor(loc, pc, cw)
		a.reconcileQuotesFromEditorFor(pc)
		if pc.draft.Input != next {
			inputSig.Set(pc.draft.Input)
		}
		bumpChipsRev()
		a.syncDraftCrossWindow(pc)
		a.Signals.Notify(kit.DomainComposer)
	})
	ui.Watch(func() [2]uint64 {
		return [2]uint64{a.Signals.Watch(kit.DomainComposer), kit.FnvMixString(1, c.Locale())}
	}, func(_, _ [2]uint64) {
		cw, p, loc := peekCardW(), pal.Peek(), ui.Untrack(c.Locale)
		a.syncAttachmentLocaleOnChangeFor(loc, pc, cw)
		availW, fs, lh := a.composerChipMetrics(cw)
		chips := a.buildComposerInlineChipsFor(pc.draft, locales.In(loc), p)
		a.applyPendingDraftAndQuotes(loc, pc, cw, isPopout, false, chips)
		if pc.draft.Input != pc.draft.ComposerField.LastSyncedMD {
			pc.draft.ComposerField.SetMarkdownWithChips(pc.draft.Input, &pc.draft.Input, chips, availW, fs, lh)
			syncInsertedChipSetFor(pc.draft)
		}
		if inputSig.Peek() != pc.draft.Input {
			inputSig.Set(pc.draft.Input)
		}
		if strings.HasPrefix(strings.TrimLeft(pc.draft.Input, " \t"), "/") {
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
		bumpChipsRev()
	})
	if !pc.cp.Child.ComposerDisabled {
		doc := pc.draft.ComposerField.EnsureDoc()
		firstAcSync := true
		ui.Watch(func() [5]uint64 {
			anc, car := doc.Selection()
			meta := kit.FnvMixString(kit.FnvMixString(0, c.Locale()), pc.draft.ComposerField.WatchPreedit())
			selKey := uint64(anc)<<32 | uint64(uint32(car))
			return [5]uint64{
				doc.Version(),
				a.Signals.Watch(kit.DomainComposer),
				a.Signals.Watch(kit.DomainChat),
				selKey,
				kit.FnvMixBool(meta, inputFocusedSig.Get()),
			}
		}, func(_, _ [5]uint64) {
			if firstAcSync {
				firstAcSync = false
				if a.syncComposerAutocompleteFor(pc) {
					c.Post(func() { a.Signals.Notify(kit.DomainOverlays) })
				}
				return
			}
			if a.syncComposerAutocompleteFor(pc) {
				a.Signals.Notify(kit.DomainOverlays)
			}
		})
	}
}
