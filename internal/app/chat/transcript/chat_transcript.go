// chat_transcript.go 负责面向指定 ChatPane 的虚拟化对话流列表渲染、浮层键隔离与子会话布局裁剪。
package transcript

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type transcriptColMetrics struct{ padLeft, padRight, bubbleMaxW float32 }

func (a *view) buildTranscriptForWithDock(view *state.SessionView, cp *pane.ChatPane, p theme.Palette, readDockW func() float32, floatingComposer bool) {
	if cp == nil {
		if cp = a.ActivePane(); cp == nil {
			cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
		}
	}
	c, msgs, isLegacy, isChild := ui.Current(), locales.In(ui.Current().Locale()), a.IsLegacyPrimaryPane(cp), cp.Mode == pane.ModeChild
	sid, cwd, sessionKey := paneSessionID(cp, view), a.paneCWD(cp, view), view.UiKey()
	maxWMemo := ui.NewMemo(func() float32 { a.watchDomains(kit.DomainSettings, kit.DomainLayout); return a.ChatMaxWidth() })
	mdOpts, reduced, revealFade := chatmd.OptionsForPane(a.App, a.host.Markdown, cp, p, cwd, 0, chatmd.KindReply), a.ReduceMotion() || p.Reduced, anim.PaceFade
	if reduced {
		revealFade = -1
	}
	mdOpts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: revealFade, Phrase: 32 * time.Millisecond, Rush: 120 * time.Millisecond, Direct: true, CompleteTail: true}
	if isLegacy {
		syncLegacyMarkdownOptions(&a.Composer.Md, mdOpts)
	}
	vp, envState := a.TranscriptViewportFor(cp, view), a.EnvCardStateFor(cp)
	scrollSt, vpTick, quoteTick := kit.EnsureScroll(&vp.ScrollState), ui.NewSignal[uint64](0), ui.NewSignal[uint64](0)
	bumpWindow, hoveredTurn, lastReplyRevealed := func() { vpTick.Set(vpTick.Peek() + 1) }, ui.NewSignal(-1), ui.NewSignal(true)
	focusedFrom, focusedRowRect, slackMeasured, holdCancel := ui.NewSignal("assistant"), ui.NewSignal(ui.Rect{}), float32(0), (func())(nil)
	stopHoldTimer := func() {
		if holdCancel != nil {
			holdCancel()
			holdCancel = nil
		}
	}
	ui.OnCleanup(stopHoldTimer)
	snapMemo := ui.NewMemoFunc(func() transcriptSnap {
		a.watchDomains(kit.DomainChat, kit.DomainSettings, kit.DomainOverlays, kit.DomainPlugins)
		_ = vpTick.Get()
		return a.computeTranscriptSnap(view, cp, vp, scrollSt, sid, sessionKey, isChild, c.Now(), slackMeasured)
	}, nil)
	watchStreamBootstrap(a, view, bumpWindow)
	listW, dockHSig, effDockH := ui.NewSignal(a.paneInitialWidth(cp, isLegacy, c.Size().Peek().Width)), cp.EnsureComposerDockH(), cards.SmoothEffectiveFloatingDockHeight(floatingComposer, cp.EnsureComposerDockH(), cp.EnsureApprovalFloatH(), func() bool { return a.ReduceMotion() || p.Reduced }, cp.EnsureApprovalExpandFloor(), cp.EnsureApprovalExiting())
	colMetrics := ui.NewMemo(func() transcriptColMetrics {
		pl, pr, bw := kit.ComputeTranscriptColumnMetrics(listW.Get(), cards.SafeDockWidth(readDockW), maxWMemo.Get(), isChild)
		return transcriptColMetrics{pl, pr, bw}
	})
	wrap, initialMsgIDs, mountedAtInit := ui.Box().Key(paneScopedKey(cp, "transcript-wrap")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)), make(map[int]bool, len(view.Messages)), true
	c.Post(func() { mountedAtInit = false })
	wrapSize, arriveTracker, chipCopyMap := wrap.Size(), anim.NewUserBubbleArriveTracker(), map[ui.Element]map[int]string{}
	for _, msg := range view.Messages {
		if msg != nil {
			initialMsgIDs[msg.Id] = true
		}
	}
	wrap.Children(func() {
		sessionHost := ui.Box().Key(paneScopedKey(cp, "transcript-session-"+sessionKey)).Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))
		sessionHost.Children(func() {
			var listEl *ui.ListElement[state.TranscriptItem, string]
			followReleaseGen, followReleasedSig := uint64(0), ui.NewSignal(false)
			resizeAnchor, userDragging, overflowMemo := anim.NewResizeScrollAnchor(), ui.NewSignal(false), ui.NewMemo(func() bool { return scrollSt.MaxY() > 1 })
			followMemo := ui.NewMemo(func() bool {
				return !userDragging.Get() && !followReleasedSig.Get() && (listEl == nil || listEl.AtEnd() || !overflowMemo.Get())
			})
			listItemsMemo := ui.NewMemoFunc(func() []state.TranscriptItem { return snapMemo.Get().listItems }, transcriptListItemsEqual)
			selectHost := ui.Box().Key(paneScopedKey(cp, "transcript-sel-"+sessionKey)).Style(s.Width(s.Fill), s.Height(s.Fill)).Selectable()
			selectHost.Children(func() {
				listEl = ui.List(listItemsMemo.Get, func(it state.TranscriptItem) string { return it.Key }, func(it state.TranscriptItem, r ui.ListRow) {
					resizeAnchor.TrackRow(r.Index, r.Element())
					if it.Kind == state.ItemSlack {
						slackMeasured = vp.Slack
						ui.Box().Style(s.Width(s.Fill), s.Height(func() s.Length { return s.Px(snapMemo.Get().slack) }))
						return
					}
					topGap, rowTopGap, enterToolGroup := it.TopGap, it.TopGap, false
					if it.Kind == state.ItemReply && it.ReplyDoc != nil && it.ReplyChunkIdx > 0 {
						topGap = it.ReplyDoc.ChunkTopGap(it.ReplyChunkIdx, mdOpts.Theme)
						rowTopGap = topGap
					} else if it.Kind == state.ItemToolGroup && !mountedAtInit && !reduced && view.Cancel != nil && ui.Untrack(snapMemo.Get).groups[it.GroupKey].tailLive {
						enterToolGroup, rowTopGap = true, 0
					}
					rowEl := ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(func() s.Edges { cm := colMetrics.Get(); return s.Pad(rowTopGap, cm.padRight, 0, cm.padLeft) }))
					bindTranscriptRowFocusHover(rowEl, it, hoveredTurn, focusedFrom, focusedRowRect)
					rowEl.Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(func() s.Length { return s.Px(maxWMemo.Get()) })).Children(func() {
							a.renderTranscriptRow(view, cp, vp, mdOpts, it, topGap, enterToolGroup, snapMemo.Get, colMetrics.Get, hoveredTurn.Get, followMemo.Get, lastReplyRevealed, it.Msg != nil && initialMsgIDs[it.Msg.Id], arriveTracker, chipCopyMap, bumpWindow, p)
						})
					})
				}).RowStyle(s.Of(s.Radius(0), s.Padding(0))).Overscan(2).FollowEnd().OnWidth(func(w float32) {
					if w > 0 {
						resizeAnchor.OnWidth(w)
						kit.SetSignalIfChanged(listW, w)
					}
				}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(func() s.Edges {
					return s.Pad(20, 0, cards.ClampTranscriptBottomInset(cards.TranscriptBottomInsetWithDock(a.App, cp.Mode == pane.ModeChild, view.Id, floatingComposer, effDockH.Get(), transcriptBottomInset, 34, 0), dockHSig.Get(), wrapSize.Get().Height), 0)
				}))
			})
			listEl.HoldRow(func() (int, float32, bool) {
				return resizeAnchor.Resolve(listEl.Bounds, listEl.Visible, func() float32 { return ui.Untrack(scrollSt.Y) }, func() bool { return !listEl.AtEnd() && !vp.Returning })
			})
			prevY, prevMaxY := ui.Untrack(scrollSt.Y), ui.Untrack(scrollSt.MaxY)
			listEl.TrackScroll(scrollSt).Scrollbars(false)
			if vp.PendingScrollToEnd {
				listEl.ScrollToEnd()
			} else if prevMaxY > 1 && prevMaxY-prevY > 8 && !vp.Returning {
				listEl.HoldPlace()
				if prevY > 0 {
					listEl.Element.ScrollTo(0, prevY)
				}
			}
			var lastFollow *ui.Animation
			setFollowAnim := func(an ui.Animation) {
				if lastFollow == nil || kit.ShouldUpdateFollowAnim(true, *lastFollow, an) {
					listEl.FollowAnimation(an)
					lastFollow = &an
				}
			}
			if !reduced {
				setFollowAnim(ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond}})
			}
			vp.ListEl = listEl
			ui.OnCleanup(func() {
				if vp.ListEl == listEl {
					vp.ListEl = nil
				}
			})
			ui.WatchFunc(snapMemo.Get, func(sn, _ transcriptSnap) {
				if sn.holding {
					stopHoldTimer()
					if rem := vp.HoldUntil.Sub(c.Now()); rem > 0 {
						holdCancel = c.After(rem, func() { holdCancel = nil; bumpWindow() })
					}
				}
				if !vp.PendingScrollToEnd && (sn.holding || sn.slack > 0 || sn.hasLater) {
					listEl.HoldPlace()
				}
				if vp.PendingScrollToEnd {
					kit.SetSignalIfChanged(followReleasedSig, false)
				}
				applyTranscriptWindowPendingScroll(vp, sn.items, func() uint64 { return followReleaseGen })
				a.syncVisiblePluginCardsForSnap(cp, sid, view, listEl, sn.items)
			}, nil)
			listEl.DrawOver(func(_ *ui.Painter, r ui.Rect) { vp.SelQuote.ListRect = r }).ObserveInput(func(ev ui.InputEvent) {
				if vp.SelQuote.ObserveListInput(ev, scrollSt.Y()) {
					quoteTick.Set(quoteTick.Peek() + 1)
				}
			})
			kit.AttachFollowListPhysics(p, paneScopedKey(cp, "transcript-thumb-"+sessionKey), wrap, listEl.Element, scrollSt, userDragging, reduced, a.ReduceMotion, 6, 10, resizeAnchor.ClearLock, func() {
				resizeAnchor.ClearLock()
				followReleaseGen++
				vp.PendingScrollToEnd = false
				kit.SetSignalIfChanged(followReleasedSig, true)
				listEl.ScrollTo(-1, 0)
				listEl.HoldPlace()
				if vp.Returning {
					vp.Returning = false
					bumpWindow()
				}
			})
			selectHost.CopyData(func(parts []ui.SelectedText) transfer.Data { return display.CopyDataForSelection(parts, chipCopyMap) }).ContextMenu(func(menu *ui.Menu) {
				if selQuote := display.FormatSelectedTexts(selectHost.SelectedTexts(), chipCopyMap); selQuote != "" {
					menu.Item(msgs.ChatQuoteToComposer()).OnClick(func() {
						a.addQuoteForPane(cp, selQuote, focusedFrom.Peek())
						vp.SelQuote.Dismiss()
						quoteTick.Set(quoteTick.Peek() + 1)
					})
					menu.Separator()
				}
				menu.EditItems()
			})
			ui.Watch(func() [3]float32 { return [3]float32{scrollSt.Y(), scrollSt.MaxY(), boolFloat(scrollSt.Scrolling())} }, func(cur, prev [3]float32) {
				if userDragging.Peek() {
					listEl.HoldPlace()
					return
				}
				if cur[2] != 0 {
					resizeAnchor.ClearLock()
				}
				dist := cur[1] - cur[0]
				if !vp.Returning && cur[2] == 0 && cur[0] == prev[0] && dist > 1 && !ui.Untrack(listEl.AtEnd) {
					vp.WindowLeftBottom = vp.WindowLeftBottom || dist > listEl.Bounds().H
					return
				}
				now, sn, wasRet := c.Now(), ui.Untrack(snapMemo.Get), vp.Returning
				a.syncReturnToBottom(vp, now)
				if wasRet && !vp.Returning {
					c.Post(bumpWindow)
				}
				if now.Before(vp.HoldUntil) || vp.Slack > 0 || sn.hasLater {
					listEl.HoldPlace()
					if !now.Before(vp.HoldUntil) && vp.Slack > 0 && dist > 0.5 {
						c.Post(bumpWindow)
					}
				}
				if followReleasedSig.Peek() && !sn.holding && sn.slack == 0 && !sn.hasLater && dist <= 0.5 && cur[0] >= prev[0] && ui.Untrack(listEl.AtEnd) {
					followReleasedSig.Set(false)
				}
				if !reduced && !sn.holding && sn.slack == 0 && !sn.hasLater && dist <= 0.5 {
					if animPtr := updateSessionFollowAnimation(vp, now); animPtr != nil {
						setFollowAnim(*animPtr)
					}
				}
				if !sn.hasLater && (listEl.AtEnd() || dist <= 8) {
					vp.UnreadWhileAway = 0
				}
				if syncTranscriptWindowTrim(vp, sn.items, sn.startRound, sn.endRound, sn.totalRounds, sn.roundWeights, listEl.Bounds().H, dist, sn.holding) {
					c.Post(bumpWindow)
				}
			})
			cards.WatchTranscriptDockGrowth(effDockH, listEl, scrollSt, func() bool {
				return followReleasedSig.Peek() || vp.Returning || userDragging.Peek() || c.Now().Before(vp.HoldUntil) || vp.Slack > 0 || ui.Untrack(snapMemo.Get).hasLater
			})
			cards.BuildTranscriptEdgeFadesWithDock(paneScopedKey(cp, "transcript"), listEl, scrollSt, cards.FloatingDockReader(floatingComposer, dockHSig), p)
			hasSelQuote := ui.NewMemo(func() bool {
				_, _ = quoteTick.Get(), vp.SelQuote.EnsureTick().Get()
				a.watchDomains(kit.DomainOverlays)
				if selectHost.Selecting() || vp.SelQuote.Pressing {
					return false
				}
				if display.FormatSelectedTexts(selectHost.SelectedTexts(), chipCopyMap) != "" {
					return true
				}
				vp.SelQuote.Reset()
				return false
			})
			ui.Show(hasSelQuote.Get, func() {
				ui.Dynamic(func() {
					_, _, _ = quoteTick.Get(), vp.SelQuote.EnsureTick().Get(), scrollSt.Y()
					a.watchDomains(kit.DomainOverlays)
					if selQuote := display.FormatSelectedTexts(selectHost.SelectedTexts(), chipCopyMap); !selectHost.Selecting() && selQuote != "" {
						a.buildSelectionQuotePopoverFor(view, cp, selectHost, listEl.Bounds(), focusedRowRect.Get(), selQuote, focusedFrom.Get(), c.Now(), p)
					}
				})
			})
			a.buildQuestionNavFor(view, cp, snapMemo.Get, listW.Get, scrollSt, bumpWindow, p)
			a.buildBackToLatestButton(cp, vp, listEl, scrollSt, snapMemo.Get, bumpWindow, reduced, msgs, p, readDockW, floatingComposer, dockHSig)
			if !isChild {
				ui.Box().Key(paneScopedKey(cp, "transcript-float-cards")).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), cards.FloatingDockBottomAttr(floatingComposer, dockHSig, 0, 0), s.ZIndex(25)).PassThrough(true).Children(func() {
					ui.DynamicOn(func() [3]bool {
						a.watchDomains(kit.DomainLayout, kit.DomainOverlays)
						if envState != nil {
							_ = envState.Version()
						}
						ap := a.ActivePane()
						owns := envState != nil && (cp.IsPopout() || !a.Composer.Panes.IsSplit() || ap == nil || ap.ID == cp.ID)
						return [3]bool{owns, owns && envState.DockedActive, owns && envState.OverlayOpen}
					}, func(st [3]bool) {
						if st[1] {
							return
						}
						prev := a.Overlays.RenderPane
						a.Overlays.RenderPane = cp
						if st[0] && a.host.BuildEnvironmentCard != nil {
							a.host.BuildEnvironmentCard(view, listW.Peek(), p)
						}
						cards.BuildFloatingTodoCardLive(a.App, a.host.Cards, view, cp.MainColWidthReader(listW.Get), func() float32 {
							return cards.FloatingStageHeight(resolveTranscriptStageH(wrapSize, cp, isLegacy, a.ChatPaneHandle), floatingComposer, dockHSig)
						}, p)
						a.Overlays.RenderPane = prev
					})
				})
			}
		})
	})
}

func (a *view) renderTranscriptRow(view *state.SessionView, cp *pane.ChatPane, vp *state.TranscriptViewport, mdOpts *markdown.Options, it state.TranscriptItem, topGap float32, enterToolGroup bool, readSnap func() transcriptSnap, readCols func() transcriptColMetrics, readHoveredTurn func() int, readFollow func() bool, lastReplyRevealed *ui.Signal[bool], freshMount bool, arriveTracker *anim.UserBubbleArriveTracker, chipCopyMap map[ui.Element]map[int]string, bumpWindow func(), p theme.Palette) {
	rowKey, readBubbleW := it.Key, func() float32 { return readCols().bubbleMaxW }
	buildTail := func() {
		a.buildTranscriptTailLiveFor(view, cp, func() []*state.ChatMessage { return readSnap().tail.turnMsgs }, func() *state.ChatMessage { return readSnap().tail.lastReply }, func() bool { return readSnap().tail.running }, lastReplyRevealed.Get, p)
	}
	switch it.Kind {
	case state.ItemShowEarlier, state.ItemShowLater:
		a.buildTranscriptWindowButtonFor(cp, vp, it, readSnap, bumpWindow, p)
	case state.ItemUser:
		if it.ShowTimeSep && !isChildFirstUserMsg(view, cp, it.Msg) {
			a.buildConversationTime(it.Msg.CreatedAt, kit.WallNow(ui.Current()), p)
		}
		if it.Msg != nil && it.Msg.Peer != nil {
			a.buildPeerLetterMessageFor(cp, it.Msg, p)
		} else if it.Msg != nil && (it.Msg.Delivery != nil || cards.IsSpawnedReportDelivery(it.Msg)) {
			a.buildDeliveryMessageFor(view, cp, it.Msg, ui.Untrack(readBubbleW), p)
		} else if isChildFirstUserMsg(view, cp, it.Msg) && cp.Child.RenderFirstUserMsg(p, it.Msg.SpokenText(), it.Msg.Id, ui.Untrack(readBubbleW)) {
		} else {
			a.buildUserBubbleFor(view, cp, it.Msg, func() bool { return snapItemIsLastUser(readSnap(), rowKey) }, func() bool { return readSnap().tail.running }, freshMount, arriveTracker, readBubbleW, p, chipCopyMap)
		}
	case state.ItemThinking:
		a.buildThinkingBlockLiveFor(view, cp, it.Msg, func() bool { return snapItemThinkingLive(readSnap(), rowKey) }, p)
	case state.ItemToolGroup:
		gk := it.GroupKey
		drawGroup := func() {
			a.buildToolGroupOrPluginCardsLiveFor(view, cp, gk, func() []state.ToolGroupMember { return readSnap().groups[gk].members }, func() bool { return readSnap().groups[gk].tailLive }, readBubbleW, p)
		}
		if enterToolGroup {
			display.RevealEntrance(paneScopedKey(cp, "tgrp-enter-"+gk), true, a.ReduceMotion() || p.Reduced, func() { ui.Column().Style(s.Width(s.Fill), s.Padding(topGap, 0, 0, 0)).Children(drawGroup) })
		} else {
			drawGroup()
		}
	case state.ItemCompaction:
		a.buildCompactionRowFor(cp, it.Compaction, p)
	case state.ItemModelSwitch:
		a.buildModelSwitchRowFor(cp, it.Key, it.FromModel, it.ToModel, p)
	case state.ItemRetry:
		a.buildRetryRowFor(view, cp, it.Msg, p)
	case state.ItemReply:
		if it.Msg != nil && it.ReplyChunkIdx == 0 && it.Msg.Peer != nil {
			a.buildPeerLetterMessageFor(cp, it.Msg, p)
		} else if it.Msg != nil && it.ReplyChunkIdx == 0 && it.Msg.Delivery != nil {
			a.buildDeliveryMessageFor(view, cp, it.Msg, ui.Untrack(readBubbleW), p)
		} else if it.ReplyDoc != nil {
			turn := it.Turn
			a.buildReplyChunkSegmentFor(view, cp, mdOpts, it.Msg, it.ReplyDoc, it.ReplyChunkIdx, rowKey, readSnap, func() bool { return readHoveredTurn() == turn }, p)
		} else {
			a.buildReplySegmentFor(view, cp, mdOpts, it.Msg, 0, false, false, nil, false, readSnap, readFollow, makeReplyRevealCallback(readSnap, rowKey, it.Msg, lastReplyRevealed), p)
		}
	case state.ItemFooter:
		if !isChildSuppressedReply(view, cp, it.Msg) {
			turn, footerHovered := it.Turn, ui.NewSignal(false)
			footer := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("footer-wrap-%d", it.Msg.Id))).Style(s.Width(s.Fill)).OnHover(footerHovered.Set)
			footer.Children(func() {
				ui.DynamicOn(func() replyActionSig { return replyActionSigOf(snapReplyMeta(readSnap(), rowKey)) }, func(_ replyActionSig) {
					rm := ui.Untrack(func() replyRowMeta { return snapReplyMeta(readSnap(), rowKey) })
					a.buildReplyActionsFor(view, cp, it.Msg, footer, footerHovered.Get, rm.userSeq, rm.isLastRound, func() bool { return readHoveredTurn() == turn }, rm.stats, rm.running, p)
				})
			})
		}
	case state.ItemDelivery:
		cards.BuildDeliveryCard(a.App, a.host.Cards, view, it.Key, it.TurnMessages, p)
	case state.ItemPlanApproval:
		if sn := ui.Untrack(readSnap); sn.pendingPlan != nil {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 12, 0)).Children(func() {
				chattools.BuildPlanApprovalCardFor(a.App, a.host.Tools, cp, sn.pendingPlan, sn.pendingPlanExtra, p)
			})
		}
	case state.ItemTodoCard:
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 0, 6, 0)).Children(func() { cards.BuildTranscriptTodoCard(a.App, a.host.Cards, view, p) })
	case state.ItemConversationCard:
		a.buildConversationCardsFor(view, cp, ui.Untrack(readBubbleW), p)
	case state.ItemTail:
		buildTail()
	case state.ItemAgentStatus:
		a.buildTranscriptAgentStatusFor(view, cp, p)
	}
	ui.Show(func() bool { return snapItemHasTail(readSnap(), rowKey) }, func() {
		ui.Column().Key(paneScopedKey(cp, "embedded-tail")).Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0)).Children(buildTail)
	})
}
func (a *view) buildBackToLatestButton(cp *pane.ChatPane, vp *state.TranscriptViewport, listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, readSnap func() transcriptSnap, bumpWindow func(), reduced bool, msgs locales.Messages, p theme.Palette, readDockW func() float32, floatingComposer bool, dockHSig *ui.Signal[float32]) {
	away := func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainPlugins)
		return !chattools.ApprovalBannerSuppressesInlineCard(a.App, cp) && (readSnap().hasLater || (!listEl.AtEnd() && scrollSt.MaxY()-scrollSt.Y() > backToLatestThreshold && !vp.Returning))
	}
	ui.Row().Key(paneScopedKey(cp, "scroll-bottom-wrap")).Style(s.Position(s.Absolute), s.Left(0), s.Right(func() s.Length { return s.Px(cards.SafeDockWidth(readDockW)) }), cards.FloatingDockBottomAttr(floatingComposer, dockHSig, 12, 16), s.Height(32), s.Justify(s.Center), s.ZIndex(30)).PassThrough(true).Children(func() {
		ui.Show(away, func() {
			hovered := ui.NewSignal(false)
			tip := func() string {
				if a.watchDomains(kit.DomainChat); vp.UnreadWhileAway > 0 {
					return msgs.ChatScrollNewContent()
				}
				return msgs.ChatScrollLatest()
			}
			ui.ButtonBase().Key(paneScopedKey(cp, "scroll-bottom")).Style(s.Width(32), s.Height(32), s.Radius(16), s.Background(p.Float), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.BorderWidth(1), s.BorderColor(hoverColor(hovered, p.LineSoft, p.Ink.Alpha(0.15))), s.Shadow(s.BoxShadow{Y: 20, Blur: 25, Spread: -5, Color: s.RGBA(0, 0, 0, 0.05)}, s.BoxShadow{Y: 8, Blur: 10, Spread: -6, Color: s.RGBA(0, 0, 0, 0.05)}), theme.MotionAttr(anim.BackToLatestTransition())).Label(msgs.ChatScrollBottomLabel()).Tooltip(tip).OnHover(hovered.Set).OnClick(func() {
				if ui.Untrack(readSnap).hasLater {
					vp.ResetToLatest()
				} else {
					vp.UnreadWhileAway, vp.PendingJumpMsgID, vp.PendingAnchorKey = 0, 0, ""
					vp.Window.Latest()
					a.returnToBottom(vp, ui.Current().Now(), reduced || a.ReduceMotion())
				}
				bumpWindow()
			}).Children(func() {
				ui.Icon(icons.ArrowDown).Style(s.Width(14), s.Height(14), theme.HoverAttr(p.Animating), s.TextColor(hoverColor(hovered, p.InkMuted, p.Ink)))
				ui.Show(func() bool { a.watchDomains(kit.DomainChat); return vp.UnreadWhileAway > 0 }, func() {
					ui.Box().Style(s.Position(s.Absolute), s.Top(5), s.Right(5), s.Width(6), s.Height(6), s.Radius(3), s.Background(p.Accent)).IgnoreInput(true)
				})
			})
		})
	})
}
