// chat_composer.go 负责主输入框卡片渲染、插件扩展槽接入、附件芯片同步与提交调度。
package composer

import (
	"cmp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/richinput"
	uicomposer "plume/internal/ui/engines/richinput/composer"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// paneComposer 统一绑定单个聊天窗格的输入草稿、补全态与元素引用视图。
type paneComposer struct {
	panes                   *pane.Manager
	currentID               func() string
	sessionCWD              func(string) string
	cp                      *pane.ChatPane
	draft                   *pane.ComposerDraftState
	ac                      *pane.ComposerAutocompleteState
	fileCache               *acFileScoreCache
	histCursor              *int
	paneEl, compEl, inputEl *ui.Element
}

func (pc paneComposer) sid() string {
	if pc.cp != nil && pc.cp.SessionID != "" {
		return pc.cp.SessionID
	}
	if pc.cp != nil && pc.cp.IsPrimary() && pc.panes != nil && !pc.panes.IsSplit() && pc.currentID != nil {
		return pc.currentID()
	}
	return ""
}
func (pc paneComposer) cwd() string {
	if pc.sessionCWD == nil {
		return ""
	}
	return pc.sessionCWD(pc.sid())
}
func (pc paneComposer) scoped(name string) string {
	if pc.cp != nil {
		return pc.cp.ScopedKey(name)
	}
	return name
}
func (a *view) composerBinding(cp *pane.ChatPane) paneComposer {
	if cp == nil {
		cp = a.app.ActivePane()
	}
	if cp == nil {
		cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	}
	var panes *pane.Manager
	if a != nil {
		panes = &a.app.Composer.Panes
	}
	comp := cp.EnsureComposer()
	return paneComposer{
		panes:      panes,
		currentID:  func() string { return a.app.CurrentID },
		sessionCWD: a.app.SessionCWD,
		cp:         cp,
		draft:      &comp.ComposerDraftState,
		ac:         &comp.Ac,
		histCursor: &comp.InputHistoryCursor,
		paneEl:     &cp.PaneHandle,
		compEl:     &comp.ComposerHandle,
		inputEl:    &comp.InputHandle,
	}
}

// buildComposerFor 为目标 ChatPane 渲染 Retained 响应式输入框卡片、队列条、审批横幅、插件扩展槽与底部工具栏。
// 保证模式切换（欢迎页居中↔对话停靠）、输入文字、切换模型/权限/思考档位、增删附件/引用芯片及排队条操作期间 richinput 零重建、零失焦。
func (a *view) buildComposerFor(opts PersistentOptions, cp *pane.ChatPane) {
	c, pc := ui.Current(), a.composerBinding(cp)
	pc.fileCache = &acFileScoreCache{}
	isChild, isPopout := pc.cp.Mode == pane.ModeChild, pc.cp.IsPopout()
	var reactiveCentered func() bool
	if !isChild && !isPopout && opts.Centered != nil {
		reactiveCentered = opts.Centered
	}
	centeredFn := func() bool {
		return reactiveCentered != nil && reactiveCentered()
	}
	initLoc := ui.Untrack(c.Locale)
	readMaxW := func() float32 {
		if centeredFn() {
			return kit.WelcomeMaxWidth
		}
		return a.app.ChatMaxWidth()
	}
	pal := theme.Reader()
	initM := locales.In(initLoc)
	var outer, card ui.Element
	var outerSize, paneSize, cardSize ui.Reader[ui.Size]
	if pc.paneEl != nil && pc.paneEl.Valid() {
		paneSize = pc.paneEl.Size()
	}
	mainColSig := pc.cp.EnsureMainColWidth()
	resolveOuterW := func() float32 {
		centered := centeredFn()
		var stageW, outW, paneW, bW float32
		// 悬浮主舞台模式下优先读取已扣除右侧停靠栏且切会话同帧预置的 MainColWidth，彻底消除首/次帧缩进跳动。
		if !centered && pc.cp.WatchFloatingApprovalHost() && mainColSig != nil {
			if mw := mainColSig.Get(); mw > 0 {
				return mw
			}
		}
		if outerSize != nil {
			outW = outerSize.Get().Width
		}
		// 非居中停靠态下 outer 直接铺满扣除右侧停靠栏后的真实对话列，优先使用其实时测量宽，避免被陈旧/未扣 dockW 的 StageW 盖掉。
		if !centered && outW > 0 {
			return outW
		}
		if pc.cp.IsPrimary() && !a.app.Composer.Panes.IsSplit() {
			stageW = a.app.ChatSplit.StageW
		}
		if paneSize != nil {
			paneW = paneSize.Get().Width
		}
		if pc.paneEl != nil && pc.paneEl.Valid() {
			bW = pc.paneEl.Bounds().W
		}
		return cmp.Or(pc.cp.StageW, stageW, outW, paneW, pc.cp.PaneRect.W, bW)
	}
	resolveCardW := func() float32 {
		if cardSize != nil && cardSize.Get().Width > 0 {
			return cardSize.Get().Width
		}
		return fallbackComposerCardW(resolveOuterW(), readMaxW(), centeredFn(), isChild || isPopout, pc.compEl)
	}
	peekCardW := func() float32 { return ui.Untrack(resolveCardW) }
	// 首帧同步初始化（全在 Untrack 中执行，零 Untracked 读取）。
	ui.Untrack(func() struct{} {
		cw := resolveCardW()
		a.syncAttachmentLocaleOnChangeFor(initLoc, pc, cw)
		availW, fs, lh := a.composerChipMetrics(cw)
		chips, prevSynced := a.buildComposerInlineChipsFor(pc.draft, pc.ac, initM), pc.draft.ComposerField.LastSyncedMD
		edited := pc.draft.ComposerField.SyncExternalWithChips(&pc.draft.Input, chips, availW, fs, lh)
		if edited {
			a.reconcileAttachmentsFromEditorFor(initLoc, pc, cw)
			a.reconcileQuotesFromEditorFor(pc)
			chips = a.buildComposerInlineChipsFor(pc.draft, pc.ac, initM)
		} else if pc.draft.ComposerField.LastSyncedMD != prevSynced {
			syncInsertedChipSetFor(pc.draft)
		}
		a.applyPendingDraftAndQuotes(initLoc, pc, cw, isPopout, edited, chips, func() {
			c.Post(func() { a.syncDraftCrossWindow(pc) })
		})
		return struct{}{}
	})
	inputSig, chipsRevSig := ui.NewSignal(pc.draft.Input), ui.NewSignal(pc.draft.AttachmentChips.Version^(pc.draft.QuoteChips.Version<<10))
	lastChipsSnap := a.readComposerChipsSnap(pc.draft, pc.ac, initLoc, pc.sid())
	syncChipsRev := func(loc, sid string) bool {
		cur := a.readComposerChipsSnap(pc.draft, pc.ac, loc, sid)
		if cur == lastChipsSnap {
			return false
		}
		lastChipsSnap = cur
		chipsRevSig.Set(chipsRevSig.Peek() + 1)
		return true
	}
	syncInputSig := func() {
		if inputSig.Peek() != pc.draft.Input {
			inputSig.Set(pc.draft.Input)
		}
	}
	outer = ui.Row().Key(pc.scoped("composer-dock")).PassThrough(true)
	outerSize = outer.Size()
	a.bindComposerDockHeight(outer, outerSize, pc, centeredFn, reactiveCentered)
	switch {
	case isChild:
		outer.Style(childComposerDockStyle)
	case isPopout:
		outer.Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(0, 16, 14, 16))
	default:
		stageWSig := pc.cp.EnsureStageW()
		outer.Style(s.Width(s.Fill), s.Justify(s.Center), s.Dynamic(func() s.Attr {
			if centeredFn() {
				return s.Padding(0)
			}
			_ = stageWSig.Get()
			_ = a.app.WatchStageNav()
			_ = a.app.WatchPanelGeomRev()
			pl, pr := kit.ChatColumnInsets(resolveOuterW(), readMaxW())
			return s.Padding(0, pr, 19, pl)
		}))
	}
	a.watchComposerWelcomeFocus(c, pc, reactiveCentered)
	a.applyComposerDockFlight(outer, pc, centeredFn, reactiveCentered, isChild || isPopout)
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	currentView := func() *state.SessionView { return a.app.ViewForPane(pc.cp) }
	hasModelFn := func() bool {
		_, _, _ = compSig.WatchDraftRev(), a.app.ModelCatalogRev(), a.app.Workspace.WatchWorkspaceRev()
		return a.hasModelForPane(pc)
	}
	runningFn := func() bool {
		_, _ = a.app.WatchStageNav(), a.app.WatchViewsRev()
		sv := currentView()
		_ = a.app.ViewSignal(pc.sid(), sv).WatchRunning()
		return sv != nil && sv.Cancel != nil
	}
	canSendFn := func() bool {
		_, _, _ = a.app.WatchStageNav(), a.app.WatchViewsRev(), compSig.WatchDraftRev()
		sv := currentView()
		if sig := a.app.ViewSignal(pc.sid(), sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchRunning()
		}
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
		rt := a.app.RT
		return viewReady && popoutReady && hasModelFn() && rt != nil && rt.Agent != nil && hasPayload
	}
	inputFocusedSig, cardHoveredSig := ui.NewSignal(false), ui.NewSignal(false)
	outer.Children(func() {
		stack := ui.Column().Key(pc.scoped("composer-stack")).Style(
			s.Grow(1), s.MinWidth(0), s.MaxWidth(func() s.Length { return s.Px(readMaxW()) }),
		)
		stack.Children(func() {
			aboveBox := ui.Column().Key(pc.scoped("composer-above-group")).Style(s.Width(s.Fill), s.Gap(8), s.ZIndex(3))
			aboveSize := aboveBox.Size()
			aboveBox.Style(s.Dynamic(func() s.Attr {
				if aboveSize.Get().Height > 0.5 {
					return s.Margin(0, 0, 8, 0)
				}
				return s.Attr{}
			}))
			aboveBox.Children(func() {
				if !isChild && !isPopout {
					ui.Show(ui.NewMemo(func() bool {
						_, _ = a.app.WatchStageNav(), a.app.AgentRuntime.SetupBar.WatchRev()
						return a.app.IsActivePane(pc.cp)
					}), func() {
						if a.host.BuildSetupStatusBar != nil {
							a.host.BuildSetupStatusBar()
						}
					})
				}
				if a.host.BuildComposerAbove != nil {
					type aboveKeyT struct {
						p, w, s, c, l, sig string
						focused            bool
					}
					aboveKey := ui.NewMemo(func() aboveKeyT {
						_, _ = a.app.WatchStageNav(), a.app.WatchChatBannerRev()
						_ = a.app.Workspace.WatchWorkspaceRev()
						ps := a.app.PluginsSignals()
						_, _, _ = ps.WatchCatalog(), ps.WatchUIMount(), ps.WatchLightSlots()
						if a.app.PluginSurfaces != nil {
							_ = a.app.PluginSurfaces.Rev()
						}
						sig := ""
						if a.host.ComposerAboveSignature != nil {
							sig = a.host.ComposerAboveSignature()
						}
						winID := ""
						if win := a.app.WindowForPane(pc.cp); win != nil {
							winID = win.WindowID
						}
						return aboveKeyT{pc.cp.ID, winID, pc.sid(), pc.cwd(), c.Locale(), sig, a.app.IsActivePane(pc.cp)}
					})
					ui.DynamicOn(aboveKey.Get, func(ak aboveKeyT) {
						req := stateplugins.ComposerAboveReq{
							PaneID:    ak.p,
							WindowID:  ak.w,
							SessionID: ak.s,
							CWD:       ak.c,
							Width:     peekCardW(),
							Focused:   ak.focused,
							IsChild:   isChild,
						}
						a.host.BuildComposerAbove(locales.In(ak.l), req)
					})
				}
				ui.Show(func() bool {
					return centeredFn() || !pc.cp.WatchFloatingApprovalHost()
				}, func() {
					chattools.BuildApprovalBannerFor(a.app, a.host.Tools, pc.cp)
				})
			})
			auxSize := a.buildComposerAuxSlot(pc, pal, reactiveCentered, isChild, currentView, resolveOuterW)
			ui.Box().Key(pc.scoped("composer-card-anchor")).Style(s.Width(s.Fill)).Children(func() {
				card = ui.Column().Key(pc.scoped("composer-card")).Ref(pc.compEl)
				cardSize = card.Size()
				pc.cp.EnsureComposerCardH()
				ui.Watch(cardSize.Get, func(sz, _ ui.Size) { pc.cp.SetComposerCardH(sz.Height) })
				card.Style(
					s.Width(s.Fill), s.Overflow(s.Clip), s.BorderWidth(1), theme.HoverOf(pal),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						if pc.cp.Child.ComposerDisabled {
							return uicomposer.CardDisabledSurface(cur)
						}
						focused := inputFocusedSig.Get() || (card.Valid() && card.FocusWithin())
						return uicomposer.CardSurface(cur, focused, cardHoveredSig.Get())
					}),
				).OnHover(cardHoveredSig.Set)
				card.Children(func() {
					ui.Show(func() bool {
						_ = compSig.WatchDraftRev()
						return *pc.histCursor >= 0 && len(a.userInputHistoryFor(currentView())) > 0
					}, func() {
						ui.Row().Key(pc.scoped("history-banner")).Style(s.Width(s.Fill), s.Padding(10, 18, 0, 18), s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text(func() string {
								_ = compSig.WatchDraftRev()
								hist := a.userInputHistoryFor(currentView())
								if len(hist) == 0 {
									return ""
								}
								return locales.ChatHistoryPosition(min(max(*pc.histCursor, 0), len(hist)-1)+1, len(hist))
							}).Style(s.FontSize(12), s.TextColor(palFaint(pal)), s.FontFeatures("tnum"))
						})
					})
					type attStripKey struct {
						show bool
						sid  string
					}
					ui.DynamicOn(ui.NewMemo(func() attStripKey {
						_, _ = compSig.WatchDraftRev(), a.app.WatchStageNav()
						return attStripKey{show: hasImageAttachments(pc.draft.Attachments), sid: pc.sid()}
					}).Get, func(k attStripKey) {
						if k.show {
							a.buildAttachmentStripFor(pc, peekCardW)
						}
					})
					_, fontSize, lineH := a.composerChipMetrics(0)
					if pc.cp.Child.ComposerDisabled {
						ph := func() string {
							return composerPlaceholderWithApprovalFor(locales.In(c.Locale()), runningFn(), a.waitingApprovalForPane(pc), pc.cp, 0)
						}
						a.buildDisabledComposerInput(pc, ph, fontSize, lineH)
					} else {
						a.buildComposerRichInput(composerRichInputParams{
							c:               c,
							pal:             pal,
							pc:              pc,
							centeredFn:      centeredFn,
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
				if isChild || isPopout {
					return
				}
				ui.Show(centeredFn, func() {
					a.buildWelcomePixelFox(pc, pal, welcomeFoxAnchors{
						card: &card, above: &aboveBox, aboveSize: aboveSize, auxSize: auxSize,
						input: inputSig, focused: inputFocusedSig,
					})
				})
				ui.Show(func() bool { return !centeredFn() }, func() {
					a.buildSendFarewellPixelFox(pc, pal, &card, aboveSize, auxSize, inputSig)
				})
			})
		})
	})

	a.watchComposerSync(c, pc, isPopout, inputSig, inputFocusedSig, peekCardW, syncChipsRev)
}

type composerRichInputParams struct {
	c               *ui.Context
	pal             ui.Reader[theme.Palette]
	pc              paneComposer
	centeredFn      func() bool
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

func (a *view) buildComposerRichInput(p composerRichInputParams) {
	c := p.c
	pal := p.pal
	pc := p.pc
	centeredFn := p.centeredFn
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
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	chipCtxMenu := overlay.NewPointMenuController[string]()
	hasHumanCard := sid != "" && slices.ContainsFunc(a.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool { return pa != nil && pa.Req.SessionID == sid })
	input := richinput.View(&pc.draft.ComposerField, inputSig, pal, richinput.Options{
		Key:   pc.scoped("composer-input"),
		Label: locales.ChatComposerLabel,
		Placeholder: func() string {
			_ = compSig.WatchDraftRev()
			return composerPlaceholderWithApprovalFor(locales.In(c.Locale()), runningFn(), a.waitingApprovalForPane(pc), pc.cp, resolveCardW())
		},
		GhostSuggestion: func() string {
			_, _, _ = a.app.WatchStageNav(), a.app.WatchViewsRev(), compSig.WatchDraftRev()
			sv := currentView()
			if sig := a.app.ViewSignal(pc.sid(), sv); sig != nil {
				_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchMeta()
			}
			if inputSig.Get() != "" {
				return ""
			}
			return a.activeFollowupSuggestionFor(sv, &pc, runningFn())
		},
		GhostHint:    locales.FollowupTabHint,
		FontSize:     fontSize,
		LineHeight:   lineH,
		CodeFont:     ui.Untrack(a.app.ResolvedCodeFont),
		CodeFontSize: ui.Untrack(a.app.Prefs.CodeFontSizeValue),
		MinLines:     1,
		MaxLines:     8,
		MaxHeight:    func() float32 { return winSize.Get().Height / 3 },
		PadTop:       uicomposer.InputPadTop,
		PadRight:     uicomposer.InputPadRight,
		PadBottom:    uicomposer.InputPadBottom,
		PadLeft:      uicomposer.InputPadLeft,
		AutoFocus:    (ui.Untrack(centeredFn) && !hasHumanCard) || pendingFocus,
		Ref:          pc.inputEl,
		TokensVersion: func() int {
			return a.composerTokensVersionFor(pc, locales.In(ui.Untrack(c.Locale)))
		},
		Chips: func() []richinput.InlineChip {
			return a.buildComposerInlineChipsFor(pc.draft, pc.ac, locales.In(ui.Untrack(c.Locale)))
		},
		ChipsVersion: chipsRevSig.Get,
		OnChipClick: func(id string, rect ui.Rect) {
			if sid, ok := pane.ParseSessionChipID(id); ok {
				a.openSessionChipTargetFor(sid)
			} else if skName, ok := pane.ParseSkillChipID(id); ok {
				a.openSkillChipTargetFor(pc, skName)
			} else if qid, ok := pane.ParseQuoteChipID(id); ok {
				a.toggleQuotePreviewFor(pc, qid, rect)
			} else if att, ok := findAttachmentByID(pc.draft.Attachments, id); ok {
				a.openAttachmentTargetFor(pc, att)
			}
		},
		OnChipRightClick: func(id string, pt ui.Point) {
			chipCtxMenu.Open(pt, "", id)
		},
		TokenMatcher: func(paraIndex int, style richtext.ParagraphStyle, text string) []richinput.TokenSpan {
			return a.composerMatchTokensFor(pc, locales.In(ui.Untrack(c.Locale)), paraIndex, style, text)
		},
		BuildChipCopyData: func(plain, _ string, chipIDs []string) (transfer.Data, bool) {
			return a.buildComposerChipCopyDataFor(pc, plain, chipIDs, locales.In(ui.Untrack(c.Locale)))
		},
		OnPasteImage: func() bool {
			if a.tryPasteClipboardImageFor(pc) {
				syncInputSig()
				return true
			}
			return false
		},
		OnSubmit: func(later bool) {
			a.submitComposerForPane(pc, currentView(), later && !pc.cp.Child.SteerMode)
			syncInputSig()
		},
		OnKey: func(key ui.Key, mods ui.Modifiers) bool {
			if pc.cp.IsPopout() && mods == ui.Cmd && (key == ui.KeyBracketLeft || key == ui.KeyBracketRight) {
				// 独立会话窗无主窗历史栈，阻止 Cmd+[/] 越权切换主窗历史或落入缩进。
				return true
			}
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
	ui.Watch(input.Focused, func(in, _ bool) {
		inputFocusedSig.Set(in)
		if !isChild {
			if ps := a.app.PaneScopeFor(pc.cp); ps != nil {
				ps.ComposerFocusedLast = in
			}
		}
	})
	chipCtxMenu.Host(pc.scoped("composer-chip-ctx"), overlay.PopoverWidthCompact, func(id string, closeMenu func()) {
		if sid, ok := pane.ParseSessionChipID(id); ok {
			a.renderSessionChipMenuFor(pc, sid, closeMenu)
		} else if skName, ok := pane.ParseSkillChipID(id); ok {
			a.renderSkillChipMenuFor(pc, skName, closeMenu)
		} else if qid, ok := pane.ParseQuoteChipID(id); ok {
			if q, found := pc.draft.FindQuoteByID(qid); found {
				a.renderQuoteChipMenuFor(pc, peekCardW(), q, closeMenu)
			}
		} else if att, ok := findAttachmentByID(pc.draft.Attachments, id); ok {
			a.renderAttachmentMenuFor(pc, peekCardW(), att, closeMenu)
		}
	})
}
func (a *view) watchComposerSync(
	c *ui.Context,
	pc paneComposer,
	isPopout bool,
	inputSig *ui.Signal[string],
	inputFocusedSig *ui.Signal[bool],
	peekCardW func() float32,
	syncChipsRev func(loc, sid string) bool,
) {
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	ui.Watch(inputSig.Get, func(next, _ string) {
		if next == pc.draft.Input {
			return
		}
		prev := pc.draft.Input
		pc.draft.Input = next
		cw, loc := peekCardW(), ui.Untrack(c.Locale)
		attVerBefore := pc.draft.AttachmentChips.Version
		quoteVerBefore := pc.draft.QuoteChips.Version
		a.reconcileAttachmentsFromEditorFor(loc, pc, cw)
		a.reconcileQuotesFromEditorFor(pc)
		a.materializeRawSessionChipsFor(pc, cw, loc)
		if pc.draft.Input != next {
			inputSig.Set(pc.draft.Input)
		}
		chipsChanged := syncChipsRev(loc, pc.sid())
		a.syncDraftCrossWindow(pc)
		if strings.HasPrefix(strings.TrimLeft(pc.draft.Input, " \t"), "/") || strings.ContainsRune(pc.draft.Input, '$') {
			a.ensureLocalExtensionsLoadedFor(pc)
		}
		// 纯文本连续输入时发送按钮、幽灵建议与补全已分别经 inputSig / doc.Version 就地响应；
		// 仅在空/非空切换、芯片变化或历史浏览态才递增窗格 DraftRev，避免每键唤醒工具栏排版。
		prevNonEmpty := strings.TrimSpace(prev) != ""
		nextNonEmpty := strings.TrimSpace(pc.draft.Input) != ""
		attNotified := attVerBefore != pc.draft.AttachmentChips.Version
		if !attNotified && (chipsChanged || quoteVerBefore != pc.draft.QuoteChips.Version || prevNonEmpty != nextNonEmpty || *pc.histCursor >= 0) {
			compSig.BumpDraft()
		}
	})
	sidMemo := ui.NewMemo(func() string {
		_, _ = a.app.WatchStageNav(), compSig.WatchDraftRev()
		return pc.sid()
	})
	lastSyncedSID, lastSyncCmdSeq := ui.Untrack(sidMemo.Get), ui.Untrack(compSig.PeekDraftSyncCmd).Seq
	firstSyncWatch := true
	ui.Watch(func() [5]uint64 {
		cmd := compSig.WatchDraftSyncCmd()
		return [5]uint64{compSig.WatchDraftRev(), cmd.Seq, a.app.SidebarSignals().WatchSessions(), kit.FnvMixString(1, c.Locale()), kit.FnvMixString(1, sidMemo.Get())}
	}, func(_, _ [5]uint64) {
		curSID := sidMemo.Peek()
		sidChanged := curSID != lastSyncedSID
		lastSyncedSID = curSID
		cmd := compSig.PeekDraftSyncCmd()
		hasNewCmd := cmd.Seq != 0 && cmd.Seq != lastSyncCmdSeq
		if hasNewCmd {
			lastSyncCmdSeq = cmd.Seq
		}
		if firstSyncWatch {
			firstSyncWatch = false
			if !sidChanged {
				return
			}
		}
		a.syncComposerFromState(c, pc, isPopout, inputSig, peekCardW, syncChipsRev, curSID, sidChanged, hasNewCmd, cmd)
	})
	if !pc.cp.Child.ComposerDisabled {
		doc := pc.draft.ComposerField.EnsureDoc()
		firstAcSync := true
		notifyAc := func() {
			compSig.BumpAutocomplete()
			if ps := a.app.PaneScopeFor(pc.cp); ps != nil {
				ps.SyncTransientComposerPopovers()
			}
		}
		ui.Watch(func() [5]uint64 {
			anc, car := doc.Selection()
			meta := kit.FnvMixString(kit.FnvMixString(0, c.Locale()), pc.draft.ComposerField.WatchPreedit())
			meta = kit.FnvMixUint64(meta, compSig.WatchDraftRev())
			ctxRev := kit.FnvMixUint64(a.app.WatchViewsRev(), a.app.Workspace.WatchWorkspaceRev())
			ctxRev = kit.FnvMixUint64(kit.FnvMixString(ctxRev, sidMemo.Get()), a.app.SidebarSignals().WatchSessions())
			ctxRev = kit.FnvMixUint64(ctxRev, a.app.PluginsSignals().WatchCatalog())
			if sv := a.app.ViewForPane(pc.cp); sv != nil {
				ctxRev = kit.FnvMixUint64(ctxRev, a.app.ViewSignal(pc.sid(), sv).WatchMessages())
			}
			selKey := uint64(anc)<<32 | uint64(uint32(car))
			return [5]uint64{doc.Version(), compSig.WatchAutocompleteRev(), ctxRev, selKey, kit.FnvMixBool(meta, inputFocusedSig.Get())}
		}, func(_, _ [5]uint64) {
			if firstAcSync {
				firstAcSync = false
				if a.syncComposerAutocompleteFor(pc) {
					c.Post(notifyAc)
				}
				return
			}
			if a.syncComposerAutocompleteFor(pc) {
				notifyAc()
			}
		})
	}
}
