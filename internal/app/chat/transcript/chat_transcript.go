// chat_transcript.go 负责面向指定 ChatPane 的虚拟化对话流列表渲染、浮层键隔离与子会话布局裁剪。
package transcript

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

type transcriptColMetrics struct{ padLeft, padRight, bubbleMaxW float32 }

type transcriptRowCtx struct {
	view              *state.SessionView
	cp                *pane.ChatPane
	vp                *state.TranscriptViewport
	mdOpts            *markdown.Options
	readSnap          func() transcriptSnap
	readCols          func() transcriptColMetrics
	readHoveredTurn   func() int
	readFollow        func() bool
	lastReplyRevealed *ui.Signal[bool]
	initialMsgIDs     map[int]bool
	arriveTracker     *anim.UserBubbleArriveTracker
	replyTracker      *anim.ReplyEntranceTracker
	turnTracker       *turnAnchorTracker
	jumpFlash         *jumpFlashTracker
	tailHandoff       *chatrun.HandoffState
	mountedAtInit     bool
	chips             *transcriptChipRegistry
	bumpWindow        func()
}

func (a *view) buildTranscriptMarkdownOpts(cp *pane.ChatPane, pal ui.Reader[theme.Palette], cwd string, initRed bool) *markdown.Options {
	mdOpts := chatmd.OptionsForPane(a.app, a.host.Markdown, cp, pal.Peek(), cwd, 0, chatmd.KindReply)
	mdOpts.Reveal = replyReveal(a.app, initRed)
	syncPaneMarkdownOptions(&cp.EnsureComposer().Md, mdOpts)
	return mdOpts
}

func (a *view) bindTranscriptScrollAndMenu(
	c *ui.Context, view *state.SessionView, cp *pane.ChatPane, vp *state.TranscriptViewport,
	wrap, selectHost ui.Element, listEl *ui.ListElement[state.TranscriptItem, string], scrollSt *ui.ScrollState,
	snapMemo *ui.Memo[transcriptSnap], resizeAnchor *anim.ResizeScrollAnchor,
	userDragging, followReleasedSig *ui.Signal[bool], focusedFrom *ui.Signal[string], quoteTick *ui.Signal[uint64],
	chips *transcriptChipRegistry, readRed func() bool, readMsgs func() locales.Messages,
	bumpWindow func(), stopHoldTimer func(), setHoldTimer func(time.Duration),
	followAnim followAnimCtrl, sid, sessionKey string, bottomInset func() float32,
	turnTracker *turnAnchorTracker,
) {
	bindTranscriptHoldGuard(c, vp, listEl, readRed, bumpWindow, stopHoldTimer, setHoldTimer)
	followReleaseGen := uint64(0)
	ui.WatchFunc(snapMemo.Get, func(sn, prev transcriptSnap) {
		followAnim.arm(sn.tail.running)
		if sn.holding {
			stopHoldTimer()
			if rem := vp.HoldUntil.Sub(c.Now()); rem > 0 {
				setHoldTimer(rem)
			}
		}
		if shouldTrimSlackOnSettle(vp, c.Now(), prev, sn) {
			vp.Slack = 0
			c.Post(bumpWindow)
		}
		if !vp.PendingScrollToEnd && !vp.TurnAnchor.PendingScroll && !vp.TurnAnchor.Gliding &&
			(sn.holding || vp.Slack > 0 || sn.hasLater) {
			listEl.HoldPlace()
		}
		if vp.PendingScrollToEnd || vp.TurnAnchor.PendingScroll {
			kit.SetSignalIfChanged(followReleasedSig, false)
		}
		wasPendingScroll := vp.PendingScrollToEnd || vp.TurnAnchor.PendingScroll
		a.applyTurnAnchorSnapEffects(
			c, vp, listEl, scrollSt, sn, followReleasedSig,
			resizeAnchor, readRed, func() uint64 { return followReleaseGen }, turnTracker,
		)
		applyTranscriptWindowPendingScroll(vp, sn.items, func() uint64 { return followReleaseGen })
		if !wasPendingScroll && shouldSnapFollowOnInsert(vp, listEl, scrollSt, prev, sn, userDragging.Peek(), followReleasedSig.Peek()) {
			// snapMemo 监听早于 ui.List 内部 bindItems（经 listItemsMemo）更新 v.n；
			// 同步 ScrollToEnd 会把 v.want 锁在旧末尾并短路 followEnd 导致脱底，必须延后到 c.Post。
			startGen := followReleaseGen
			c.Post(func() {
				if canSnapInsertedTranscript(c, vp, listEl, scrollSt, snapMemo, followReleaseGen == startGen, userDragging.Peek(), followReleasedSig.Peek()) {
					listEl.ScrollToEnd()
				}
			})
		}
		a.syncVisiblePluginCardsForSnap(cp, sid, view, listEl, sn.items, sn.turnAnchorIdx)
	}, nil)
	ui.AfterFrame(func() {
		if listEl.Valid() {
			vp.SelQuote.ListRect = listEl.Bounds()
		}
	})
	listEl.ObserveInput(func(ev ui.InputEvent) {
		if vp.SelQuote.ObserveListInput(ev, scrollSt.Y()) {
			quoteTick.Set(quoteTick.Peek() + 1)
		}
	})
	releaseFollow := func() {
		releaseTranscriptFollow(vp, listEl, followReleasedSig, &followReleaseGen, resizeAnchor.ClearLock, bumpWindow)
	}
	kit.AttachFollowListPhysics(
		paneScopedKey(cp, "transcript-thumb-"+sessionKey), wrap, listEl.Element, scrollSt,
		userDragging, 6, bottomInset, resizeAnchor.ClearLock, releaseFollow,
	)
	selectHost.CopyData(func(parts []ui.SelectedText) transfer.Data {
		return a.copyDataForTranscriptSelection(parts, chips, ui.Untrack(readMsgs))
	}).ContextMenu(func(menu *ui.Menu) {
		theme.StylePopoverMenu(menu)
		if canQuoteToPaneComposer(cp) {
			if selQuote := display.FormatSelectedTexts(selectHost.SelectedTexts(), chips.text); selQuote != "" {
				menu.Item(ui.Untrack(readMsgs).ChatQuoteToComposer()).OnClick(func() {
					a.addQuoteForPane(cp, selQuote, focusedFrom.Peek())
					vp.SelQuote.Dismiss()
					quoteTick.Set(quoteTick.Peek() + 1)
				})
				menu.Separator()
			}
		}
		menu.EditItems()
	})
	ui.Watch(func() [3]float32 { return [3]float32{scrollSt.Y(), scrollSt.MaxY(), boolFloat(scrollSt.Scrolling())} }, func(cur, prev [3]float32) {
		if userDragging.Peek() {
			listEl.HoldPlace()
			return
		}
		if syncDragSelectScroll(selectHost, cur[0], prev[0], resizeAnchor.ClearLock, releaseFollow) {
			return
		}
		if cur[2] != 0 {
			resizeAnchor.ClearLock()
		}
		dist := cur[1] - cur[0]
		if !vp.Returning && !vp.TurnAnchor.Gliding && cur[2] == 0 && cur[0] == prev[0] && dist > 1 && !ui.Untrack(listEl.AtEnd) {
			vp.WindowLeftBottom = vp.WindowLeftBottom || dist > listEl.Bounds().H
			if (vp.Slack > 0 && !c.Now().Before(vp.SlackHoldUntil)) || (vp.TurnAnchor.Frozen && vp.TurnAnchor.MsgID > 0) {
				c.Post(bumpWindow)
			}
			return
		}
		now, sn, wasRet := c.Now(), ui.Untrack(snapMemo.Get), vp.Returning
		a.syncReturnToBottom(vp, now)
		if wasRet && !vp.Returning {
			c.Post(bumpWindow)
		}
		if syncTurnAnchorGlide(vp, listEl, scrollSt, sn, now, turnTracker) {
			c.Post(bumpWindow)
		}
		if now.Before(vp.HoldUntil) || vp.Slack > 0 || sn.hasLater {
			listEl.HoldPlace()
			if !now.Before(vp.SlackHoldUntil) && vp.Slack > 0 && (dist > 0.5 || cur[1] <= 0.5) {
				c.Post(bumpWindow)
			}
		}
		if vp.TurnAnchor.Frozen && vp.TurnAnchor.MsgID > 0 && dist > 0.5 {
			c.Post(bumpWindow)
		}
		followIdle := !sn.holding && sn.slack == 0 && !vp.TurnAnchor.Gliding && !sn.hasLater
		if followReleasedSig.Peek() && followIdle && dist <= 0.5 && cur[0] >= prev[0] && ui.Untrack(listEl.AtEnd) {
			followReleasedSig.Set(false)
		}
		if followIdle && !followReleasedSig.Peek() && (dist <= 0.5 || ui.Untrack(listEl.AtEnd)) {
			followAnim.settleOrSync(sn.tail.running, vp, now)
		}
		if !sn.hasLater && listEl.AtEnd() {
			vp.UnreadWhileAway = 0
		}
		if syncTranscriptWindowTrim(vp, sn.items, sn.startRound, sn.endRound, sn.totalRounds, sn.roundWeights, listEl.Bounds().H, dist, sn.holding) {
			c.Post(bumpWindow)
		}
	})
}

func (a *view) buildTranscriptForWithDock(view *state.SessionView, cp *pane.ChatPane, readDockW func() float32, floatingComposer bool) {
	if cp == nil {
		if cp = a.app.ActivePane(); cp == nil {
			cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
		}
	}
	c := ui.Current()
	pal := theme.Reader()
	inScope := theme.CaptureScope()
	isChild := cp.Mode == pane.ModeChild

	readRed := a.reducedReader(pal)
	readMsgs := localeMsgsReader(c)
	sid := paneSessionID(cp, view)
	sessionKey := view.UiKey()
	initRed := ui.Untrack(readRed)

	maxWMemo := ui.NewMemo(func() float32 {
		a.watchDomains(kit.DomainSettings, kit.DomainLayout)
		return a.app.ChatMaxWidth()
	})
	mdOpts := a.buildTranscriptMarkdownOpts(cp, pal, a.paneCWD(cp, view), initRed)
	vp := a.app.TranscriptViewportFor(cp, view)
	scrollSt := kit.EnsureScroll(&vp.ScrollState)
	vpTick := ui.NewSignal[uint64](0)
	quoteTick := ui.NewSignal[uint64](0)
	bumpWindow := func() { vpTick.Set(vpTick.Peek() + 1) }
	hoveredTurn := newTurnHoverTracker()
	lastReplyRevealed := ui.NewSignal(true)
	focusedFrom := ui.NewSignal("assistant")
	focusedRowRect := ui.NewSignal(ui.Rect{})
	slackMeasured := float32(0)

	var holdCancel func()
	stopHoldTimer := func() {
		if holdCancel != nil {
			holdCancel()
			holdCancel = nil
		}
	}
	setHoldTimer := func(rem time.Duration) {
		holdCancel = c.After(rem, func() {
			holdCancel = nil
			bumpWindow()
		})
	}
	ui.OnCleanup(stopHoldTimer)

	a.app.AgentRuntime.Workflow.EnsureInit()
	planKey := sid
	if planKey == "" && view != nil {
		if view.Id != "" {
			planKey = view.Id
		} else {
			planKey = view.UiKey()
		}
	}
	planSig := a.app.AgentRuntime.Workflow.Plans.SessionSignal(planKey)
	var taskGroupCache *TaskCapsuleGroupCache
	var taskProjVerSig *ui.Signal[uint64]
	if !isChild && a.host.TaskProjection != nil {
		taskGroupCache = &TaskCapsuleGroupCache{}
		taskProjVerSig = mountTaskProjectionSignal(c, a.host.TaskProjection, sid)
	}
	wrap := ui.Box().Key(paneScopedKey(cp, "transcript-wrap")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	wrapSize := wrap.Size()
	turnTracker := newTurnAnchorTracker()
	anchoredMsgID := 0
	anchoredRowH, anchoredContentH := float32(0), float32(0)
	dockHSig := cp.EnsureComposerDockH()
	effDockH := a.smoothDockHeightFor(cp, floatingComposer, readRed)
	snapMemo := ui.NewMemoFunc(func() transcriptSnap {
		a.watchDomains(kit.DomainChat, kit.DomainSettings, kit.DomainOverlays, kit.DomainPlugins)
		_, _ = vpTick.Get(), planSig.Get()
		if taskProjVerSig != nil {
			_ = taskProjVerSig.Get()
		}
		var anchorIn turnAnchorInputs
		if vp != nil && vp.TurnAnchor.MsgID > 0 {
			viewH := wrapSize.Get().Height
			if viewH <= 0.5 {
				viewH = vp.SelQuote.ListRect.H
			}
			if viewH <= 0.5 {
				viewH = cp.PaneRect.H
			}
			rowH, contentH := float32(0), float32(0)
			if anchoredMsgID == vp.TurnAnchor.MsgID {
				rowH, contentH = anchoredRowH, anchoredContentH
			}
			anchorIn = turnAnchorInputs{
				viewH:            viewH,
				bottomInset:      transcriptBottomPadding(floatingComposer, effDockH.Get(), dockHSig.Get(), viewH),
				anchoredRowH:     rowH,
				anchoredContentH: contentH,
				live:             (view != nil && view.Cancel != nil) || !lastReplyRevealed.Get(),
			}
		}
		return a.computeTranscriptSnapWithCache(view, cp, vp, scrollSt, sid, sessionKey, isChild, c.Now(), slackMeasured, taskGroupCache, anchorIn)
	}, nil)
	watchStreamBootstrap(a, view, bumpWindow)
	listW := ui.NewSignal(a.paneInitialWidth(cp, c.Size().Peek().Width))
	stageWSig := cp.EnsureStageW()
	initEff := ui.Untrack(effDockH.Get)
	if cp.EffDockHSig == nil {
		cp.EffDockHSig = ui.NewSignal(initEff)
	}
	firstEffWatch := true
	ui.Watch(effDockH.Get, func(v, _ float32) {
		if firstEffWatch {
			firstEffWatch = false
			if v-cp.EnsureEffDockH().Peek() > 0.5 || cp.EnsureEffDockH().Peek()-v > 0.5 {
				c.Post(func() { cp.SetEffDockH(ui.Untrack(effDockH.Get)) })
			}
			return
		}
		cp.SetEffDockH(v)
	})
	colMetrics := ui.NewMemo(func() transcriptColMetrics {
		a.watchDomains(kit.DomainLayout, kit.DomainPanel)
		_ = stageWSig.Get()
		w := a.paneInitialWidth(cp, 0)
		if isChild || w <= 0 {
			// 子窗格无主舞台滑行冻结，以列表实测宽为第一事实源，防止被未同步的旧 StageW 锁死。
			if lw := listW.Get(); lw > 0 {
				w = lw
			}
		}
		pl, pr, bw := kit.ComputeTranscriptColumnMetrics(w, safeDockWidth(readDockW), maxWMemo.Get(), isChild)
		return transcriptColMetrics{padLeft: pl, padRight: pr, bubbleMaxW: bw}
	})
	initialMsgIDs := make(map[int]bool, len(view.Messages))
	seenToolGroups := make(map[string]bool)
	for gk := range ui.Untrack(snapMemo.Get).groups {
		seenToolGroups[gk] = true
	}
	arriveTracker := anim.NewUserBubbleArriveTracker()
	replyTracker := anim.NewReplyEntranceTracker()
	jumpFlash := newJumpFlashTracker(vp)
	tailHandoff := chatrun.NewHandoffState()
	chips := newTranscriptChipRegistry()
	for _, msg := range view.Messages {
		if msg != nil {
			initialMsgIDs[msg.Id] = true
		}
	}
	wrap.Children(func() {
		sessionHost := ui.Box().Key(paneScopedKey(cp, "transcript-session-"+sessionKey)).Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))
		sessionHost.Children(func() {
			var listEl *ui.ListElement[state.TranscriptItem, string]
			followReleasedSig := ui.NewSignal(false)
			resizeAnchor := anim.NewResizeScrollAnchor()
			userDragging := ui.NewSignal(false)
			overflowMemo := ui.NewMemo(func() bool { return scrollSt.MaxY() > 1 })
			followMemo := ui.NewMemo(func() bool {
				return !userDragging.Get() && !followReleasedSig.Get() && (listEl == nil || listEl.AtEnd() || !overflowMemo.Get())
			})
			rowCtx := &transcriptRowCtx{
				view: view, cp: cp, vp: vp, mdOpts: mdOpts, readSnap: snapMemo.Get, readCols: colMetrics.Get,
				readHoveredTurn: hoveredTurn.Get, readFollow: followMemo.Get, lastReplyRevealed: lastReplyRevealed,
				initialMsgIDs: initialMsgIDs, arriveTracker: arriveTracker, replyTracker: replyTracker,
				turnTracker: turnTracker, jumpFlash: jumpFlash, tailHandoff: tailHandoff, mountedAtInit: true, chips: chips, bumpWindow: bumpWindow,
			}
			c.Post(func() { rowCtx.mountedAtInit = false })
			contentTracker := newTranscriptContentBottomTracker()
			readBottomPad := func() float32 {
				return transcriptBottomPadding(floatingComposer, effDockH.Get(), dockHSig.Get(), wrapSize.Get().Height)
			}
			listItemsMemo := ui.NewMemoFunc(func() []state.TranscriptItem {
				return visibleTranscriptListItems(snapMemo.Get().listItems, lastReplyRevealed.Get())
			}, transcriptItemsEqual)
			renderContentRow := func(it state.TranscriptItem) {
				topGap, rowTopGap, enterToolGroup := it.TopGap, it.TopGap, false
				if it.Kind == state.ItemReply && it.ReplyDoc != nil && it.ReplyChunkIdx > 0 {
					var mdTheme *markdown.Theme
					if mdOpts.Theme != nil {
						mdTheme = ui.Untrack(mdOpts.Theme)
					}
					topGap = it.ReplyDoc.ChunkTopGap(it.ReplyChunkIdx, mdTheme)
					rowTopGap = topGap
				} else if it.Kind == state.ItemToolGroup {
					firstSeen := !seenToolGroups[it.GroupKey]
					seenToolGroups[it.GroupKey] = true
					// 因为 ui.List 虚拟化在滚动离开 overscan 后会卸载再重建行，
					// 所以仅对首次在流式跟底期间出现的新活跃工具组播放一次入场缓释，避免滚回底端重播触发 FollowEnd 慢滑。
					if firstSeen && !rowCtx.mountedAtInit && !ui.Untrack(readRed) && view.Cancel != nil &&
						ui.Untrack(followMemo.Get) && ui.Untrack(snapMemo.Get).groups[it.GroupKey].tailLive {
						enterToolGroup, rowTopGap = true, 0
					}
				}
				rowEl := ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(func() s.Edges {
					cm := colMetrics.Get()
					return s.Pad(0, cm.padRight, 0, cm.padLeft)
				}))
				contentTracker.trackRow(it.Key, rowEl)
				rowEl.Children(func() {
					// 跨行悬停与焦点监听收敛在内层正文列（含 rowTopGap 保持同回合垂直无缝衔接），
					// 避免外层全宽行上的 OnPointerMove 吞掉右侧留白与滚动条右缘唤醒事件。
					contentCol := ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Padding(rowTopGap, 0, 0, 0), s.MaxWidth(func() s.Length { return s.Px(maxWMemo.Get()) }))
					bindTranscriptRowFocusHover(contentCol, it, hoveredTurn, focusedFrom, focusedRowRect)
					contentCol.Children(func() {
						inScope(func() { a.renderTranscriptRow(rowCtx, it, topGap, enterToolGroup) })
					})
				})
			}
			listEl = ui.List(listItemsMemo.Get, func(it state.TranscriptItem) string { return it.Key }, func(it state.TranscriptItem, r ui.ListRow) {
				resizeAnchor.TrackRow(r.Index, r.Element())
				if it.Kind == state.ItemSlack {
					slackBox := ui.Box().Style(s.Width(s.Fill), s.Height(func() s.Length { return s.Px(snapMemo.Get().slack) }))
					contentTracker.trackSlack(slackBox)
					slackSz := slackBox.Size()
					ui.Watch(func() float32 { return slackSz.Get().Height }, func(h, _ float32) {
						slackMeasured = h
					})
					return
				}
				if it.Kind == state.ItemAnchoredTurn {
					rowKey := it.Key
					buildAnchoredTurnRow(
						c, vp, snapMemo,
						&anchoredMsgID, &anchoredRowH, &anchoredContentH,
						bumpWindow,
						func(inner ui.Element) { contentTracker.trackRow(rowKey, inner) },
						renderContentRow,
					)
					return
				}
				renderContentRow(it)
			}).RowStyle(s.Of(s.Radius(0), s.Padding(0))).Overscan(2).FollowEnd().OnWidth(func(w float32) {
				if w > 0 {
					resizeAnchor.OnWidth(w)
					kit.SetSignalIfChanged(listW, w)
				}
			})
			// 因为 MyGo 划选边缘自动滚从选区宿主出发沿滚动容器查找，直接将 Selectable 挂在 listEl 上消除多余外层壳。
			selectHost := listEl.Element.Key(paneScopedKey(cp, "transcript-sel-"+sessionKey)).Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(func() s.Edges {
				return s.Pad(transcriptTopPadding, 0, readBottomPad(), 0)
			})).Selectable()
			listEl.HoldRow(func() (int, float32, bool) {
				return resizeAnchor.Resolve(
					listEl.Bounds,
					listEl.Visible,
					func() float32 { return ui.Untrack(scrollSt.Y) },
					func() bool { return !listEl.AtEnd() && !vp.Returning },
				)
			})
			prevY, prevMaxY := ui.Untrack(scrollSt.Y), ui.Untrack(scrollSt.MaxY)
			listEl.TrackScroll(scrollSt).Scrollbars(false)
			if vp.PendingScrollToEnd {
				listEl.ScrollToEnd()
			} else if vp.TurnAnchor.PendingScroll {
				// 交由首帧 snapMemo 的 applyTurnAnchorSnapEffects 统一驱动，避免挂载瞬间跳底破坏平滑上顶。
			} else if prevMaxY > 1 && prevMaxY-prevY > 8 && !vp.Returning {
				listEl.HoldPlace()
				if prevY > 0 {
					listEl.Element.ScrollTo(0, prevY)
				}
			}
			followAnim := newFollowAnimCtrl(view, listEl, scrollSt, lastReplyRevealed, readRed)
			followAnim.arm(ui.Untrack(snapMemo.Get).tail.running)
			vp.ListEl = listEl
			ui.OnCleanup(func() {
				if vp.ListEl == listEl {
					vp.ListEl = nil
					vp.OnHold = nil
					vp.OnJumpFlash = nil
					vp.ClearTurnAnchor()
					if !a.app.HasAtEndTranscript(view) {
						view.ReleasePendingRevealWaiters(c.Post)
					}
				}
			})
			a.bindTranscriptScrollAndMenu(
				c, view, cp, vp, wrap, selectHost, listEl, scrollSt, snapMemo, resizeAnchor,
				userDragging, followReleasedSig, focusedFrom, quoteTick, chips, readRed, readMsgs,
				bumpWindow, stopHoldTimer, setHoldTimer, followAnim, sid, sessionKey,
				func() float32 { return transcriptScrollbarBottomInset(floatingComposer, dockHSig.Get()) },
				turnTracker,
			)
			followBlocked := func() bool {
				turnBlocked := vp.TurnAnchor.Gliding || vp.TurnAnchor.PendingScroll
				return followReleasedSig.Peek() || vp.Returning || userDragging.Peek() ||
					c.Now().Before(vp.HoldUntil) || vp.Slack > 0 || turnBlocked || ui.Untrack(snapMemo.Get).hasLater
			}
			syncDockH := ui.NewMemo(func() float32 { return max(effDockH.Get(), dockHSig.Get()) })
			watchTranscriptDockGrowth(syncDockH, listEl, scrollSt, followBlocked)
			watchTranscriptRevealSettle(c, vp, listEl, scrollSt, lastReplyRevealed, snapMemo, bumpWindow, followBlocked, followAnim.arm)
			readContentBelow := contentTracker.bind(vp, listEl, scrollSt, snapMemo, listItemsMemo, readBottomPad)
			buildTranscriptEdgeFades(paneScopedKey(cp, "transcript"), vp, listEl, scrollSt, readContentBelow, floatingComposer, dockHSig)
			a.buildSelectionQuoteHostFor(view, cp, selectHost, listEl, scrollSt, focusedRowRect, focusedFrom, quoteTick, chips.text, pal)
			a.buildQuestionNavFor(view, cp, snapMemo.Get,
				func() float32 { return max(float32(0), listW.Get()-safeDockWidth(readDockW)) }, maxWMemo.Get, scrollSt, bumpWindow,
				func() float32 { return transcriptScrollbarBottomInset(floatingComposer, dockHSig.Get()) + 2 })
			bottom := floatingDockBottom(floatingComposer, dockHSig, 12, 16)
			a.buildBackToLatestButton(cp, vp, listEl, readContentBelow, snapMemo.Get, bumpWindow, readRed, readMsgs, pal, readDockW, bottom)
			if !isChild {
				a.buildTranscriptFloatEnvCard(view, cp, floatingComposer, dockHSig, listW)
			}
		})
	})
}

func (a *view) renderTranscriptRow(rc *transcriptRowCtx, it state.TranscriptItem, topGap float32, enterToolGroup bool) {
	view := rc.view
	cp := rc.cp
	vp := rc.vp
	mdOpts := rc.mdOpts
	readSnap := rc.readSnap
	readCols := rc.readCols
	readHoveredTurn := rc.readHoveredTurn
	readFollow := rc.readFollow
	lastReplyRevealed := rc.lastReplyRevealed
	freshMount := it.Msg != nil && rc.initialMsgIDs[it.Msg.Id]
	arriveTracker := rc.arriveTracker
	chips := rc.chips
	bumpWindow := rc.bumpWindow

	rowKey := it.Key
	readBubbleW := func() float32 { return readCols().bubbleMaxW }
	buildTail := func(handoff *chatrun.HandoffState) {
		a.buildTranscriptTailLiveWithHandoffFor(
			view,
			cp,
			func() []*state.ChatMessage { return readSnap().tail.turnMsgs },
			func() *state.ChatMessage { return readSnap().tail.lastReply },
			func() bool { return readSnap().tail.running },
			lastReplyRevealed.Get,
			handoff,
		)
	}
	if it.Kind == state.ItemThinking || it.Kind == state.ItemToolGroup || it.Kind == state.ItemRetry {
		rc.tailHandoff.Clear()
	}
	switch it.Kind {
	case state.ItemShowEarlier, state.ItemShowLater:
		a.buildTranscriptWindowButtonFor(cp, vp, it, readSnap, bumpWindow)
	case state.ItemUser:
		if it.ShowTimeSep && !isChildFirstUserMsg(view, cp, it.Msg) {
			a.buildConversationTime(it.Msg.CreatedAt, kit.WallNow(ui.Current()))
		}
		hasPeer := it.Msg != nil && it.Msg.Peer != nil && len(it.Msg.Peer.Letters) > 0
		hasDeliv := it.Msg != nil && (it.Msg.Delivery != nil || cards.IsSpawnedReportDelivery(it.Msg)) && !isRelayUserBubble(it.Msg)
		if hasPeer || hasDeliv {
			a.buildCollabMessageRowsFor(view, cp, it.Msg, ui.Untrack(readBubbleW), hasDeliv, hasPeer)
		} else if isChildFirstUserMsg(view, cp, it.Msg) && cp.Child.RenderFirstUserMsg(it.Msg.SpokenText(), it.Msg.Id, ui.Untrack(readBubbleW)) {
		} else {
			a.buildUserBubbleFor(
				view,
				cp,
				it.Msg,
				func() bool { return snapItemIsLastUser(readSnap(), rowKey) },
				func() bool { return readSnap().tail.running },
				freshMount,
				arriveTracker,
				rc.turnTracker,
				rc.jumpFlash,
				readBubbleW,
				chips.text, chips.media,
			)
		}
	case state.ItemThinking:
		a.buildThinkingBlockLiveFor(view, cp, it.Msg, func() bool { return snapItemThinkingLive(readSnap(), rowKey) })
	case state.ItemToolGroup:
		gk := it.GroupKey
		drawGroup := func() {
			a.buildToolGroupOrPluginCardsLiveFor(
				view,
				cp,
				gk,
				func() []state.ToolGroupMember { return readSnap().groups[gk].members },
				func() bool { return readSnap().groups[gk].tailLive },
				readBubbleW,
			)
		}
		if enterToolGroup {
			reduced := ui.Untrack(a.reducedReader(theme.Reader()))
			display.RevealEntrance(
				paneScopedKey(cp, "tgrp-enter-"+gk),
				true,
				reduced,
				func() {
					col := ui.Column().Style(s.Width(s.Fill), s.Padding(topGap, 0, 0, 0))
					anim.AnimateStepArrival(col, anim.PlumeDurationSlow, anim.EasePlumeOut, reduced)
					col.Children(drawGroup)
				},
			)
		} else {
			drawGroup()
		}
	case state.ItemCompaction:
		a.buildCompactionRowFor(cp, it.Compaction)
	case state.ItemModelSwitch:
		a.buildModelSwitchRowFor(cp, it.Key, it.FromModel, it.ToModel)
	case state.ItemRetry:
		a.buildRetryRowFor(view, cp, it.Msg)
	case state.ItemReply:
		hasPeer := it.Msg != nil && it.ReplyChunkIdx == 0 && it.Msg.Peer != nil && len(it.Msg.Peer.Letters) > 0
		hasDeliv := it.Msg != nil && it.ReplyChunkIdx == 0 && it.Msg.Delivery != nil
		if hasPeer || hasDeliv {
			a.buildCollabMessageRowsFor(view, cp, it.Msg, ui.Untrack(readBubbleW), hasDeliv, hasPeer)
		} else if it.ReplyDoc != nil {
			a.buildReplyChunkSegmentFor(view, cp, it.Msg, it.ReplyDoc, it.ReplyChunkIdx)
		} else {
			handoff := rc.consumeReplyHandoff(it.Msg, rowKey)
			onReveal := makeReplyRevealCallback(readSnap, rowKey, it.Msg, lastReplyRevealed)
			a.buildReplySegmentWithHandoffFor(view, cp, mdOpts, it.Msg, readFollow, onReveal, handoff, rc.replyTracker, rc.mountedAtInit)
		}
	case state.ItemFooter:
		if !isChildSuppressedReply(view, cp, it.Msg) {
			turn, footerHovered := it.Turn, ui.NewSignal(false)
			footer := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("footer-wrap-%d", it.Msg.Id))).Style(s.Width(s.Fill)).OnHover(footerHovered.Set)
			type footerRenderKey struct {
				rev bool
				act replyActionSig
			}
			footer.Children(func() {
				ui.DynamicOn(func() footerRenderKey {
					rm := snapFooterMeta(readSnap(), rowKey)
					rev := !rm.isLastRound || lastReplyRevealed == nil || lastReplyRevealed.Get()
					return footerRenderKey{rev: rev, act: replyActionSigOf(rm)}
				}, func(fk footerRenderKey) {
					if !fk.rev {
						// 因为末轮正文流式淡入期间需维持 30dp 占槽与运行尾槽精确等高防上下跳动，所以先占位再切换真实操作栏。
						ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("actions-slot-%d", it.Msg.Id))).Style(s.Height(action.ActionRowHeight))
						return
					}
					rm := ui.Untrack(func() footerRowMeta { return snapFooterMeta(readSnap(), rowKey) })
					a.buildReplyActionsFor(view, cp, it.Msg, footer, footerHovered.Get, rm.userSeq, rm.isLastRound, func() bool { return readHoveredTurn() == turn }, rm.stats, rm.running)
				})
			})
		}
	case state.ItemDelivery:
		ui.Show(func() bool { return lastReplyRevealed == nil || lastReplyRevealed.Get() }, func() {
			cards.BuildDeliveryCard(a.app, a.host.Cards, view, it.Key, it.TurnMessages)
		})
	case state.ItemTodoCard:
		ui.Column().Key(paneScopedKey(cp, "unified-plan-wrap-"+view.UiKey())).Style(
			s.Width(s.Fill),
			s.Padding(10, 0, 6, 0),
		).Children(func() {
			cards.BuildTranscriptTodoCard(a.app, a.host.Cards, view)
		})
	case state.ItemConversationCard:
		a.buildConversationCardsFor(view, cp, ui.Untrack(readBubbleW))
	case state.ItemTail:
		var handoff *chatrun.HandoffState
		if it.TopGap == tailAfterUserTopGap {
			handoff = rc.tailHandoff
		}
		tailWrap := ui.Column().Style(s.Width(s.Fill))
		applyTurnAnchorTailReveal(rc.turnTracker, vp, tailWrap, ui.Untrack(a.reducedReader(theme.Reader())))
		tailWrap.Children(func() { buildTail(handoff) })
	case state.ItemInlineRequest:
		a.buildInlineRequestRow(cp)
	case state.ItemAgentStatus:
		a.buildTranscriptAgentStatusFor(view, cp, it, readSnap)
	}
	ui.Show(func() bool { return snapItemHasTail(readSnap(), rowKey) }, func() {
		ui.Column().Key(paneScopedKey(cp, "embedded-tail")).Style(s.Width(s.Fill), s.Padding(6, 0, 0, 0)).Children(func() { buildTail(nil) })
	})
}
