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

// buildTranscriptFor 为目标 ChatPane 渲染 1.0 Retained Mode 虚拟化消息流列表。
func (a *view) buildTranscriptFor(view *state.SessionView, cp *pane.ChatPane, p theme.Palette) {
	if cp == nil {
		if cp = a.ActivePane(); cp == nil {
			cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
		}
	}
	c, msgs := ui.Current(), locales.In(ui.Current().Locale())
	isLegacy, isChild := a.IsLegacyPrimaryPane(cp), cp.Mode == pane.ModeChild
	sid, cwd, maxW, sessionKey := paneSessionID(cp, view), a.paneCWD(cp, view), a.ChatMaxWidth(), view.UiKey()

	// 严格使用目标窗格独占的 Markdown 选项指针，绝不值拷贝、绝不污染全局 a.Composer.Md。
	mdOpts := chatmd.OptionsForPane(a.App, a.host.Markdown, cp, p, cwd, 0, chatmd.KindReply)
	reduced := a.ReduceMotion() || p.Reduced
	revealFade := anim.PaceFade
	if reduced {
		revealFade = -1
	}
	mdOpts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, Fade: revealFade, Phrase: 32 * time.Millisecond, Rush: 120 * time.Millisecond, Direct: true, CompleteTail: true}
	if isLegacy {
		syncLegacyMarkdownOptions(&a.Composer.Md, mdOpts)
	}

	vp := a.TranscriptViewportFor(cp, view)
	scrollSt, envState := kit.EnsureScroll(&vp.ScrollState), a.EnvCardStateFor(cp)
	vpTick, quoteTick := ui.NewSignal[uint64](0), ui.NewSignal[uint64](0)
	bumpWindow := func() { vpTick.Set(vpTick.Peek() + 1) }
	hoveredTurn, lastReplyRevealed := ui.NewSignal(-1), ui.NewSignal(true)
	focusedFrom, focusedRowRect := ui.NewSignal("assistant"), ui.NewSignal(ui.Rect{})
	slackMeasured := float32(0)

	var holdCancel func()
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

	listW := ui.NewSignal(a.paneInitialWidth(cp, isLegacy, c.Size().Peek().Width))
	colMetrics := ui.NewMemo(func() transcriptColMetrics {
		w := listW.Get()
		pl, pr := kit.ChatColumnInsets(w, maxW)
		minColW := float32(240)
		if isChild {
			minColW = 200
		}
		return transcriptColMetrics{pl, pr, max(minColW, min(maxW, max(minColW, w-pl-pr)))}
	})

	wrap := ui.Box().Key(paneScopedKey(cp, "transcript-wrap")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	freshTracker, arriveTracker := anim.NewFreshMountTracker(), anim.NewUserBubbleArriveTracker()
	chipCopyMap := map[ui.Element]map[int]string{}

	wrap.Children(func() {
		sessionHost := ui.Box().Key(paneScopedKey(cp, "transcript-session-"+sessionKey)).Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))
		sessionHost.Children(func() {
			listEl := ui.List(
				func() []state.TranscriptItem { return snapMemo.Get().listItems },
				func(it state.TranscriptItem) string { return it.Key },
				func(it state.TranscriptItem, _ ui.ListRow) {
					if it.Kind == state.ItemSlack {
						slackMeasured = vp.Slack
						ui.Box().Style(s.Width(s.Fill), s.Height(func() s.Length { return s.Px(snapMemo.Get().slack) }))
						return
					}
					topGap := it.TopGap
					if it.Kind == state.ItemReply && it.ReplyDoc != nil && it.ReplyChunkIdx > 0 {
						topGap = it.ReplyDoc.ChunkTopGap(it.ReplyChunkIdx, mdOpts.Theme)
					}
					rowEl := ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(func() s.Edges {
						cm := colMetrics.Get()
						return s.Pad(topGap, cm.padRight, 0, cm.padLeft)
					}))
					if it.Kind != state.ItemUser && it.Kind != state.ItemShowEarlier && it.Kind != state.ItemShowLater && it.Turn >= 0 {
						turn := it.Turn
						rowEl.OnHover(func(in bool) {
							if in {
								hoveredTurn.Set(turn)
							} else if hoveredTurn.Peek() == turn {
								hoveredTurn.Set(-1)
							}
						})
					}
					ui.Watch(rowEl.FocusWithin, func(in, _ bool) {
						if in {
							if it.Kind == state.ItemUser {
								focusedFrom.Set("user")
							} else {
								focusedFrom.Set("assistant")
							}
							focusedRowRect.Set(rowEl.Bounds())
						}
					})
					rowEl.Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(maxW)).Children(func() {
							a.renderTranscriptRow(view, cp, vp, mdOpts, it, snapMemo.Get, colMetrics.Get, hoveredTurn.Get, lastReplyRevealed, freshTracker.IsFresh(), arriveTracker, chipCopyMap, bumpWindow, p)
						})
					})
				},
			).RowStyle(s.Of(s.Radius(0), s.Padding(0))).FollowEnd().OnWidth(func(w float32) {
				if w > 0 {
					setIfChanged(listW, w)
				}
			}).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20, 0, transcriptBottomInset, 0))

			listEl.TrackScroll(scrollSt).Selectable().Scrollbars(false)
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
				if sn.holding || sn.slack > 0 || sn.hasLater {
					listEl.HoldPlace()
				}
				applyTranscriptWindowPendingScroll(vp, sn.items)
				if a.host.SyncVisiblePluginCards != nil {
					vis := VisiblePluginCards{CallIDs: map[string]struct{}{}, DeliverySeqs: map[int]struct{}{}, ConversationCardIDs: map[string]struct{}{}}
					first, last := listEl.Visible()
					if last <= first {
						first, last = 0, len(sn.items)
					}
					for i := max(0, first); i < min(len(sn.items), last); i++ {
						recordVisiblePluginCardItem(sn.items[i], sid, view, &vis)
					}
					a.host.SyncVisiblePluginCards(paneID(cp), sid, vis)
				}
			}, nil)

			listEl.DrawOver(func(_ *ui.Painter, r ui.Rect) { vp.SelQuote.ListRect = r })
			listEl.ObserveInput(func(ev ui.InputEvent) {
				vp.SelQuote.ObserveListInput(ev, scrollSt.Y())
				quoteTick.Set(quoteTick.Peek() + 1)
			})
			anim.AttachNativeListPhysics(p, paneScopedKey(cp, "transcript-thumb-"+sessionKey), wrap, listEl.Element, scrollSt, anim.NativeScrollOptions{Reduced: reduced, TopInset: 6, BottomInset: 6})
			listEl.CopyData(func(parts []ui.SelectedText) transfer.Data { return display.CopyDataForSelection(parts, chipCopyMap) })
			listEl.ContextMenu(func(menu *ui.Menu) {
				if selQuote := display.FormatSelectedTexts(listEl.SelectedTexts(), chipCopyMap); selQuote != "" {
					menu.Item(msgs.ChatQuoteToComposer()).OnClick(func() {
						a.addQuoteForPane(cp, selQuote, focusedFrom.Peek())
						vp.SelQuote.Dismiss()
						quoteTick.Set(quoteTick.Peek() + 1)
					})
					menu.Separator()
				}
				menu.EditItems()
			})

			ui.Watch(func() [3]float32 { return [3]float32{scrollSt.Y(), scrollSt.MaxY(), boolFloat(scrollSt.Scrolling())} }, func(_, _ [3]float32) {
				now, sn := c.Now(), ui.Untrack(snapMemo.Get)
				a.syncReturnToBottom(vp, now)
				if !reduced && !sn.holding && sn.slack == 0 && !sn.hasLater {
					if animPtr := updateSessionFollowAnimation(vp, now); animPtr != nil {
						listEl.FollowAnimation(*animPtr)
					}
				}
				dist := scrollSt.MaxY() - scrollSt.Y()
				if !sn.hasLater && (listEl.AtEnd() || dist <= 8) {
					vp.UnreadWhileAway = 0
				}
				if syncTranscriptWindowTrim(vp, sn.items, sn.startRound, sn.endRound, sn.totalRounds, sn.roundWeights, listEl.Bounds().H, dist, sn.holding) {
					c.Post(bumpWindow)
				}
			})

			buildTranscriptEdgeFade(paneScopedKey(cp, "transcript-fade-top"), true, func() bool { return scrollSt.Y() > 0.5 }, func() float32 { return min(float32(32), scrollSt.Y()) }, 180, p)
			buildTranscriptEdgeFade(paneScopedKey(cp, "transcript-fade-bottom"), false, func() bool { return scrollSt.MaxY()-scrollSt.Y() > 1 && !listEl.AtEnd() }, func() float32 { return min(float32(48), max(float32(0), scrollSt.MaxY()-scrollSt.Y())) }, 0, p)

			ui.Dynamic(func() {
				_ = quoteTick.Get()
				a.watchDomains(kit.DomainOverlays)
				_ = scrollSt.Y()
				if listEl.Selecting() {
					return
				}
				selQuote := display.FormatSelectedTexts(listEl.SelectedTexts(), chipCopyMap)
				if selQuote == "" {
					if !vp.SelQuote.Pressing {
						vp.SelQuote.Reset()
					}
					return
				}
				a.buildSelectionQuotePopoverFor(view, cp, listEl.Element, listEl.Bounds(), focusedRowRect.Get(), selQuote, focusedFrom.Get(), c.Now(), p)
			})

			a.buildQuestionNavFor(view, cp, snapMemo.Get, listW.Get, scrollSt, bumpWindow, p)
			a.buildBackToLatestButton(cp, vp, listEl, scrollSt, snapMemo.Get, bumpWindow, reduced, msgs, p)

			ap := a.ActivePane()
			ownsEnvCard := !isChild && envState != nil && (cp.IsPopout() || !a.Composer.Panes.IsSplit() || ap == nil || ap.ID == cp.ID)
			if !isChild && !(ownsEnvCard && envState.DockedActive) {
				prev := a.Overlays.RenderPane
				a.Overlays.RenderPane = cp
				if ownsEnvCard && a.host.BuildEnvironmentCard != nil {
					a.host.BuildEnvironmentCard(view, listW.Peek(), p)
				}
				stageH := wrap.Bounds().H
				if stageH <= 0 && cp.PaneHandle.Valid() {
					stageH = cp.PaneHandle.Bounds().H
				}
				if stageH <= 0 && isLegacy && a.ChatPaneHandle.Valid() {
					stageH = a.ChatPaneHandle.Bounds().H
				}
				cards.BuildFloatingTodoCard(a.App, a.host.Cards, view, listW.Peek(), stageH, p)
				a.Overlays.RenderPane = prev
			}
		})
	})
}

func (a *view) renderTranscriptRow(view *state.SessionView, cp *pane.ChatPane, vp *state.TranscriptViewport, mdOpts *markdown.Options, it state.TranscriptItem, readSnap func() transcriptSnap, readCols func() transcriptColMetrics, readHoveredTurn func() int, lastReplyRevealed *ui.Signal[bool], freshMount bool, arriveTracker *anim.UserBubbleArriveTracker, chipCopyMap map[ui.Element]map[int]string, bumpWindow func(), p theme.Palette) {
	readBubbleW, running := func() float32 { return readCols().bubbleMaxW }, view.Cancel != nil
	buildTail := func() {
		a.buildTranscriptTailLiveFor(view, cp, func() []*state.ChatMessage { return readSnap().tail.turnMsgs }, func() *state.ChatMessage { return readSnap().tail.lastReply }, func() bool { return readSnap().tail.running }, lastReplyRevealed.Get, p)
	}
	switch it.Kind {
	case state.ItemShowEarlier, state.ItemShowLater:
		a.buildTranscriptWindowButtonFor(cp, vp, it, readSnap, bumpWindow, p)
	case state.ItemUser:
		if it.ShowTimeSep && !isChildFirstUserMsg(view, cp, it.Msg) {
			a.buildConversationTime(it.Msg.CreatedAt, ui.Current().Now(), p)
		}
		if it.Msg != nil && it.Msg.Peer != nil {
			a.buildPeerLetterMessageFor(cp, it.Msg, p)
		} else if it.Msg != nil && (it.Msg.Delivery != nil || cards.IsSpawnedReportDelivery(it.Msg)) {
			a.buildDeliveryMessageFor(view, cp, it.Msg, ui.Untrack(readBubbleW), p)
		} else if isChildFirstUserMsg(view, cp, it.Msg) && cp.Child.RenderFirstUserMsg(p, it.Msg.SpokenText(), it.Msg.Id, ui.Untrack(readBubbleW)) {
		} else {
			a.buildUserBubbleFor(view, cp, it.Msg, it.IsLastUser, running, freshMount, arriveTracker, readBubbleW, p, chipCopyMap)
		}
	case state.ItemThinking:
		a.buildThinkingBlockFor(view, cp, it.Msg, it.ThinkingLive, p)
	case state.ItemToolGroup:
		gk := it.GroupKey
		a.buildToolGroupOrPluginCardsLiveFor(view, cp, gk, func() []state.ToolGroupMember { return readSnap().groups[gk].members }, func() bool { return readSnap().groups[gk].tailLive }, readBubbleW, p)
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
			a.buildReplyChunkSegmentFor(view, cp, mdOpts, it.Msg, it.ReplyDoc, it.ReplyChunkIdx, it.UserSeq, it.IsLastRound, it.ShowActions, func() bool { return readHoveredTurn() == turn }, it.TurnStats, running, p)
		} else {
			var onRev func(bool)
			if it.IsTurnTail {
				onRev = func(rev bool) { setIfChanged(lastReplyRevealed, rev) }
			}
			a.buildReplySegmentFor(view, cp, mdOpts, it.Msg, it.UserSeq, it.IsLastRound, it.ShowActions, it.TurnStats, running, onRev, p)
		}
	case state.ItemFooter:
		if !isChildSuppressedReply(view, cp, it.Msg) {
			turn, footerHovered := it.Turn, ui.NewSignal(false)
			footer := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("footer-wrap-%d", it.Msg.Id))).Style(s.Width(s.Fill)).OnHover(footerHovered.Set)
			footer.Children(func() {
				a.buildReplyActionsFor(view, cp, it.Msg, footer, footerHovered.Get, it.UserSeq, it.IsLastRound, func() bool { return readHoveredTurn() == turn }, it.TurnStats, running, p)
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
	}
	if it.HasTail {
		ui.Column().Key(paneScopedKey(cp, "embedded-tail")).Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0)).Children(buildTail)
	}
}

func (a *view) buildBackToLatestButton(cp *pane.ChatPane, vp *state.TranscriptViewport, listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState, readSnap func() transcriptSnap, bumpWindow func(), reduced bool, msgs locales.Messages, p theme.Palette) {
	awayMemo := ui.NewMemo(func() bool {
		if readSnap().hasLater {
			return true
		}
		return !listEl.AtEnd() && !vp.Returning && scrollSt.MaxY()-scrollSt.Y() > backToLatestThreshold
	})
	ui.Row().Key(paneScopedKey(cp, "scroll-bottom-wrap")).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(12), s.Height(32), s.Justify(s.Center), s.ZIndex(20)).PassThrough(true).Children(func() {
		ui.Show(awayMemo.Get, func() {
			hovered := ui.NewSignal(false)
			tip := func() string {
				a.watchDomains(kit.DomainChat)
				if vp.UnreadWhileAway > 0 {
					return msgs.ChatScrollNewContent()
				}
				return msgs.ChatScrollLatest()
			}
			back := ui.ButtonBase().Key(paneScopedKey(cp, "scroll-bottom")).Style(
				s.Width(32), s.Height(32), s.Radius(16), s.Background(p.Float),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.BorderWidth(1),
				s.BorderColor(hoverColor(hovered, p.LineSoft, p.Ink.Alpha(0.15))),
				s.Shadow(s.BoxShadow{Y: 20, Blur: 25, Spread: -5, Color: s.RGBA(0, 0, 0, 0.05)}, s.BoxShadow{Y: 8, Blur: 10, Spread: -6, Color: s.RGBA(0, 0, 0, 0.05)}),
				theme.MotionAttr(anim.BackToLatestTransition()),
			).Label(msgs.ChatScrollBottomLabel()).Tooltip(tip).OnHover(hovered.Set).OnClick(func() {
				if ui.Untrack(readSnap).hasLater {
					vp.ResetToLatest()
					bumpWindow()
					return
				}
				vp.UnreadWhileAway, vp.PendingJumpMsgID, vp.PendingAnchorKey = 0, 0, ""
				vp.Window.Latest()
				a.returnToBottom(vp, ui.Current().Now(), reduced)
				bumpWindow()
			})
			back.Children(func() {
				ui.Icon(icons.ArrowDown).Style(s.Width(14), s.Height(14), theme.HoverAttr(p.Animating), s.TextColor(hoverColor(hovered, p.InkMuted, p.Ink)))
				ui.Show(func() bool { a.watchDomains(kit.DomainChat); return vp.UnreadWhileAway > 0 }, func() {
					ui.Box().Style(s.Position(s.Absolute), s.Top(5), s.Right(5), s.Width(6), s.Height(6), s.Radius(3), s.Background(p.Accent)).IgnoreInput(true)
				})
			})
		})
	})
}

func buildTranscriptEdgeFade(key string, atTop bool, show func() bool, height func() float32, angle float32, p theme.Palette) {
	pos := s.Bottom(0)
	if atTop {
		pos = s.Top(0)
	}
	ui.Show(show, func() {
		ui.Box().Key(key).Style(s.Position(s.Absolute), pos, s.Left(0), s.Right(0), s.ZIndex(10), s.Height(func() s.Length { return s.Px(height()) })).
			IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.FillGradient(r, anim.PlumeEdgeFadeGradient(p.Shell, angle), 0)
		})
	})
}

func boolFloat(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

func hoverColor(hovered *ui.Signal[bool], idle, hover s.Color) func() s.Color {
	return func() s.Color {
		if hovered.Get() {
			return hover
		}
		return idle
	}
}
