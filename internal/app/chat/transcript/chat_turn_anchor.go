// chat_turn_anchor.go 实现发送消息后的活跃回合单行最小高计算、平滑推顶滑行、上滚裁切回收与会话内查找定位。
package transcript

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
)

const (
	transcriptTopPadding    = layout.TurnAnchorTopPadding
	turnAnchorGlideDuration = layout.TurnAnchorGlideDuration
	turnAnchorRetargetDelta = layout.TurnAnchorRetargetDelta
)

type turnAnchorInputs struct {
	viewH            float32
	bottomInset      float32
	anchoredRowH     float32
	anchoredContentH float32
	live             bool
}

type turnAnchorSnapResult struct {
	anchorIdx int
	minHeight float32
}

// computeTurnAnchorTargetSpace 委托 layout.ComputeTurnAnchorTargetSpace 计算本回合最小目标净高。
func computeTurnAnchorTargetSpace(viewH, bottomInset float32) float32 {
	return layout.ComputeTurnAnchorTargetSpace(viewH, bottomInset)
}

func findTurnAnchorRowIndex(items []statetranscript.TranscriptItem, msgID int) int {
	if msgID <= 0 {
		return -1
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == statetranscript.ItemUser && items[i].Msg != nil && items[i].Msg.Id == msgID {
			return i
		}
	}
	return -1
}

// reconcileTurnAnchorSnap 决定是否将活跃回合封装为单一 ItemAnchoredTurn 行及其最小高度：
// - 内容未超 targetSpace 时行高恒为 targetSpace，流式更新、工具组入场与尾槽消失对列表几何零扰动；
// - 内容超过 targetSpace 后外层高度自动随内容增长并由原生 FollowEnd 无缝跟底，流式结束即拆回普通行；
// - 用户手动上滚后冻结并随滚离平滑收窄最小高，避免回底残余空白。
func reconcileTurnAnchorSnap(
	vp *statetranscript.TranscriptViewport,
	scrollSt *ui.ScrollState,
	items []statetranscript.TranscriptItem,
	hasLater, holding bool,
	in turnAnchorInputs,
) turnAnchorSnapResult {
	none := turnAnchorSnapResult{anchorIdx: -1}
	if vp == nil || vp.TurnAnchor.MsgID <= 0 {
		return none
	}
	if hasLater {
		vp.ClearTurnAnchor()
		return none
	}
	anchorIdx := findTurnAnchorRowIndex(items, vp.TurnAnchor.MsgID)
	// 未找到或处于首轮（上方无历史内容）时无需最小高封装，避免首轮撑出假滚动条。
	if anchorIdx <= 0 {
		vp.TurnAnchor.MinHeight = 0
		if !vp.TurnAnchor.PendingScroll && !vp.TurnAnchor.Gliding {
			vp.ClearTurnAnchor()
		}
		return none
	}
	if in.viewH <= 0.5 {
		if vp.TurnAnchor.MinHeight > 0.5 {
			return turnAnchorSnapResult{anchorIdx: anchorIdx, minHeight: vp.TurnAnchor.MinHeight}
		}
		return none
	}
	targetSpace := computeTurnAnchorTargetSpace(in.viewH, in.bottomInset)
	if targetSpace <= 0.5 {
		vp.ClearTurnAnchor()
		return none
	}

	if vp.TurnAnchor.Frozen {
		curY, curMax := kit.ScrollY(scrollSt), kit.ScrollMaxY(scrollSt)
		if curMax > 0.5 {
			rowH := in.anchoredRowH
			if rowH <= 0.5 {
				rowH = vp.TurnAnchor.MinHeight
			}
			visibleH := max(0, rowH-max(0, curMax-curY))
			vp.TurnAnchor.MinHeight = min(vp.TurnAnchor.MinHeight, visibleH)
		}
		if vp.TurnAnchor.MinHeight <= 0.5 || (in.anchoredContentH > 0.5 && vp.TurnAnchor.MinHeight <= in.anchoredContentH+0.5) {
			vp.TurnAnchor.MinHeight = 0
			if !in.live {
				vp.ClearTurnAnchor()
				return none
			}
		}
		return turnAnchorSnapResult{anchorIdx: anchorIdx, minHeight: vp.TurnAnchor.MinHeight}
	}

	if holding {
		return turnAnchorSnapResult{anchorIdx: anchorIdx, minHeight: vp.TurnAnchor.MinHeight}
	}

	if !vp.TurnAnchor.PendingScroll && !vp.TurnAnchor.Gliding && in.anchoredContentH >= targetSpace-0.5 {
		vp.TurnAnchor.MinHeight = 0
		if !in.live {
			vp.ClearTurnAnchor()
			return none
		}
		return turnAnchorSnapResult{anchorIdx: anchorIdx, minHeight: 0}
	}

	vp.TurnAnchor.MinHeight = targetSpace
	return turnAnchorSnapResult{anchorIdx: anchorIdx, minHeight: targetSpace}
}

func startTurnAnchorGlide(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	now time.Time,
	tracker *turnAnchorTracker,
) {
	listEl.HoldPlace()
	vp.TurnAnchor.Gliding = true
	vp.TurnAnchor.GlideEndAt = now.Add(turnAnchorGlideDuration)
	if tracker != nil {
		tracker.glideGoal = -1
	}
	scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: turnAnchorGlideDuration,
		Ease:     anim.EasePlumeOut,
	})
	if c != nil {
		c.After(32*time.Millisecond, func() {
			if vp.ListEl != listEl || !vp.TurnAnchor.Gliding || scrollSt == nil {
				return
			}
			// 短会话叠加最小高后仍未溢出（MaxY==0）时不会触发滚动监视器，首帧测量后再结束滑行。
			if !ui.Untrack(scrollSt.Scrolling) && ui.Untrack(scrollSt.MaxY) <= 0.5 {
				vp.TurnAnchor.Gliding = false
				listEl.ScrollToEnd()
			}
		})
	}
}

func snapTurnAnchorToEnd(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	itemCount int,
	startGen uint64,
	readReleaseGen func() uint64,
) {
	if itemCount > 0 {
		listEl.ScrollTo(itemCount-1, s.End)
	} else {
		listEl.ScrollToEnd()
	}
	if c == nil {
		return
	}
	c.Post(func() {
		if readReleaseGen != nil && readReleaseGen() != startGen {
			return
		}
		if vp.ListEl != listEl || vp.PendingJumpMsgID != 0 || vp.PendingAnchorKey != "" || vp.Returning || !vp.HoldUntil.IsZero() {
			return
		}
		if scrollSt != nil && ui.Untrack(scrollSt.Scrolling) {
			return
		}
		listEl.ScrollToEnd()
	})
}

func (a *view) applyTurnAnchorSnapEffects(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	sn transcriptSnap,
	followReleasedSig *ui.Signal[bool],
	resizeAnchor *layout.ResizeScrollAnchor,
	readRed func() bool,
	readReleaseGen func() uint64,
	tracker *turnAnchorTracker,
) {
	if vp == nil || listEl == nil || !vp.TurnAnchor.PendingScroll {
		return
	}
	vp.TurnAnchor.PendingScroll = false
	resizeAnchor.ClearLock()
	followReleasedSig.Set(false)

	startGen := uint64(0)
	if readReleaseGen != nil {
		startGen = readReleaseGen()
	}
	reduced := readRed != nil && ui.Untrack(readRed)
	oldMaxY := ui.Untrack(scrollSt.MaxY)
	oldDist := oldMaxY - ui.Untrack(scrollSt.Y)
	viewH := listEl.Bounds().H
	farAway := viewH > 0 && oldDist > viewH*layout.TurnAnchorFarAwayMultiplier
	instant := reduced || vp.TurnAnchor.FromHistoryWindow || farAway
	vp.TurnAnchor.FromHistoryWindow = false
	if tracker != nil {
		// 发送前整段对话已在视口上方（未发生溢出滚动）时，新气泡本来就出现在中上方，直接原位弹出无需延迟隐藏。
		tracker.skipBubbleDelayMsgID = 0
		if oldMaxY <= 0.5 {
			tracker.skipBubbleDelayMsgID = vp.TurnAnchor.MsgID
		}
	}

	if sn.turnAnchorIdx < 0 {
		vp.TurnAnchor.Gliding = false
		vp.ClearTurnAnchor()
		if instant || ui.Untrack(listEl.AtEnd) || oldDist <= 1 {
			snapTurnAnchorToEnd(c, vp, listEl, scrollSt, len(sn.listItems), startGen, readReleaseGen)
			return
		}
		startTurnAnchorGlide(c, vp, listEl, scrollSt, c.Now(), tracker)
		return
	}
	if instant {
		vp.TurnAnchor.Gliding = false
		snapTurnAnchorToEnd(c, vp, listEl, scrollSt, len(sn.listItems), startGen, readReleaseGen)
		return
	}
	// 正常平滑发送：视口先以 220ms EasePlumeOut 平推到目标净高底端，滚到位后再由气泡按原生微弹原位浮现。
	startTurnAnchorGlide(c, vp, listEl, scrollSt, c.Now(), tracker)
}

func syncTurnAnchorGlide(
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	sn transcriptSnap,
	now time.Time,
	tracker *turnAnchorTracker,
) bool {
	if vp == nil || !vp.TurnAnchor.Gliding || scrollSt == nil || listEl == nil {
		return false
	}
	if !scrollSt.Scrolling() {
		atEnd := ui.Untrack(listEl.AtEnd)
		dist := scrollSt.MaxY() - scrollSt.Y()
		if !now.Before(vp.TurnAnchor.GlideEndAt) || atEnd || dist <= 1 {
			vp.TurnAnchor.Gliding = false
			if !vp.TurnAnchor.Frozen {
				if dist > 1 && len(sn.listItems) > 0 {
					listEl.ScrollTo(len(sn.listItems)-1, s.End)
				} else if !atEnd {
					listEl.ScrollToEnd()
				}
			}
			return true
		}
		return false
	}
	// 输入区从多行收起引起底边距微变时，在原截止时间内无缝微调滑行终点。
	if tracker == nil {
		return false
	}
	maxY := scrollSt.MaxY()
	if tracker.glideGoal < 0 {
		tracker.glideGoal = maxY
		return false
	}
	if math.Abs(float64(maxY-tracker.glideGoal)) > float64(turnAnchorRetargetDelta) {
		if rem := vp.TurnAnchor.GlideEndAt.Sub(now); rem > 16*time.Millisecond {
			tracker.glideGoal = maxY
			scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{
				Duration: rem,
				Ease:     anim.EasePlumeOut,
			})
		}
	}
	return false
}

func freezeTurnAnchorOnUserScroll(vp *statetranscript.TranscriptViewport) bool {
	if vp == nil {
		return false
	}
	changed := vp.TurnAnchor.PendingScroll || vp.TurnAnchor.Gliding || (vp.TurnAnchor.MsgID > 0 && !vp.TurnAnchor.Frozen)
	if !changed {
		return false
	}
	vp.TurnAnchor.PendingScroll = false
	vp.TurnAnchor.Gliding = false
	vp.TurnAnchor.Frozen = true
	return true
}

// buildAnchoredTurnRow 将当前锚定回合的全部子项包在单一 MinHeight 容器行内渲染，
// 并仅在用户冻结上滚或内容已超目标净高时通知快照回收最小高，稳态与流式未满屏期间零额外刷新。
func buildAnchoredTurnRow(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	snapMemo *ui.Memo[transcriptSnap],
	anchoredMsgID *int,
	anchoredRowH, anchoredContentH *float32,
	bumpWindow func(),
	trackInner func(ui.Element),
	renderContentRow func(statetranscript.TranscriptItem),
) {
	boundID := vp.TurnAnchor.MsgID
	*anchoredMsgID, *anchoredRowH, *anchoredContentH = boundID, 0, 0
	ui.OnCleanup(func() {
		if *anchoredMsgID == boundID {
			*anchoredMsgID, *anchoredRowH, *anchoredContentH = 0, 0, 0
		}
	})
	// 仅在快照仍属于本回合 boundID 时透出子项，防止发送下一条消息切换锚定瞬间，
	// 即将被卸载的旧 ItemAnchoredTurn 容器抢先幽灵挂载新气泡并消耗入场动效标记。
	boundItemsMemo := ui.NewMemoFunc(func() []statetranscript.TranscriptItem {
		sn := snapMemo.Get()
		if sn.turnAnchorMsgID != boundID {
			return nil
		}
		return sn.anchoredItems
	}, transcriptItemsEqual)
	outer := ui.Column().Style(
		s.Width(s.Fill),
		s.MinHeight(func() s.Length { return s.Px(snapMemo.Get().turnMinH) }),
	)
	outerSz := outer.Size()
	ui.Watch(func() float32 { return outerSz.Get().Height }, func(h, _ float32) {
		if *anchoredMsgID == boundID {
			*anchoredRowH = h
		}
	})
	outer.Children(func() {
		inner := ui.Column().Style(s.Width(s.Fill))
		if trackInner != nil {
			trackInner(inner)
		}
		innerSz := inner.Size()
		firstInner := true
		ui.Watch(func() float32 { return innerSz.Get().Height }, func(h, _ float32) {
			if *anchoredMsgID == boundID {
				*anchoredContentH = h
			}
			if firstInner {
				firstInner = false
				return
			}
			if vp.TurnAnchor.MsgID == boundID && (vp.TurnAnchor.Frozen || (vp.TurnAnchor.MinHeight > 0.5 && h >= vp.TurnAnchor.MinHeight-0.5)) {
				c.Post(bumpWindow)
			}
		})
		inner.Children(func() {
			ui.For(boundItemsMemo.Get, func(sub statetranscript.TranscriptItem) string { return sub.Key }, renderContentRow)
		})
	})
}

func (a *view) scanChatFindMatches(view *state.SessionView, cp *pane.ChatPane, query string, msgs locales.Messages) []pane.ChatFindMatch {
	if view == nil || query == "" {
		return nil
	}
	isChild := cp != nil && cp.IsChild()
	stripFollowup := !isChild && a.app.NativeUIEnabled()
	if stripFollowup {
		if sid := paneSessionID(cp, view); sid != "" {
			if sum, ok := a.app.FindSession(sid); ok && sum.IsChild() {
				stripFollowup = false
			}
		}
	}
	var replyTransform func(string) string
	if a.app.PluginRules.HasReplyTransforms() {
		replyTransform = a.app.PluginRules.ApplyReplyTransforms
	}
	resolveSess := a.resolveBubbleSessionFor(msgs)
	return chatmd.ScanSessionMessagesForFind(chatmd.FindScanSpec{
		Messages:       view.Messages,
		Query:          query,
		StripFollowup:  stripFollowup,
		ReplyTransform: replyTransform,
		IsRegularUser:  isRegularUserMsg,
		IsHiddenDelivery: func(m *statetranscript.ChatMessage) bool {
			if cards.IsBackgroundCommandDelivery(m) {
				return true
			}
			return (m.Delivery != nil || cards.IsSpawnedReportDelivery(m)) && !isRelayUserBubble(m)
		},
		IsSuppressedReply: func(m *statetranscript.ChatMessage) bool {
			return isChildSuppressedReply(view, cp, m)
		},
		UserSpokenText: func(m *statetranscript.ChatMessage) string {
			disp := m.DisplayText
			if cp != nil && cp.Child.UserText != nil {
				disp = paneUserText(cp, m)
			}
			return kit.ResolveSentBubbleWithSessions(m.Text, disp, m.Images, m.FileRefs, msgs, resolveSess).Spoken
		},
	})
}

func (a *view) jumpToChatFindMatch(
	view *state.SessionView,
	vp *statetranscript.TranscriptViewport,
	match pane.ChatFindMatch,
	sn transcriptSnap,
	bumpWindow func(),
) {
	if vp == nil {
		return
	}
	if match.IsUser && view != nil {
		for _, m := range view.Messages {
			if m != nil && m.Id == match.MsgID {
				m.BubbleExpanded = true
				break
			}
		}
	}
	vp.Returning = false
	freezeTurnAnchorOnUserScroll(vp)
	if vp.ListEl != nil {
		vp.ListEl.HoldPlace()
	}
	if idx := findTranscriptRowIndex(sn, match); idx >= 0 {
		vp.PendingJumpMsgID = 0
		vp.PendingAnchorKey = ""
		if vp.ListEl != nil {
			vp.ListEl.ScrollTo(idx, s.Center)
		}
		return
	}
	if len(sn.roundWeights) > 0 {
		vp.Window.RevealForWeights(match.RoundIdx, sn.roundWeights)
	} else {
		vp.Window.Reveal(match.RoundIdx, sn.totalRounds)
	}
	vp.PendingJumpMsgID = 0
	vp.PendingAnchorKey = match.ItemKey
	if bumpWindow != nil {
		bumpWindow()
	}
}

func findTranscriptRowIndex(sn transcriptSnap, match pane.ChatFindMatch) int {
	for idx, it := range sn.listItems {
		if it.Key == match.ItemKey {
			return idx
		}
	}
	if sn.turnAnchorMsgID > 0 && sn.turnAnchorIdx >= 0 && sn.turnAnchorIdx < len(sn.listItems) {
		for _, it := range sn.anchoredItems {
			if it.Key == match.ItemKey {
				return sn.turnAnchorIdx
			}
		}
	}
	for idx, it := range sn.listItems {
		if it.Msg != nil && it.Msg.Id == match.MsgID && ((match.IsUser && it.Kind == statetranscript.ItemUser) || (!match.IsUser && it.Kind == statetranscript.ItemReply)) {
			return idx
		}
	}
	return -1
}

func (a *view) buildChatFindOverlayFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	vp *statetranscript.TranscriptViewport,
	readSnap func() transcriptSnap,
	readDockW func() float32,
	readListW func() float32,
	bumpWindow func(),
	readMsgs func() locales.Messages,
) {
	if cp == nil {
		return
	}
	find := cp.EnsureFind()
	ui.Show(func() bool {
		_ = find.WatchRev()
		return find.IsOpen()
	}, func() {
		a.buildChatFindBarMounted(view, cp, vp, find, readSnap, readDockW, readListW, bumpWindow, readMsgs)
	})
}

func (a *view) buildChatFindBarMounted(
	view *state.SessionView,
	cp *pane.ChatPane,
	vp *statetranscript.TranscriptViewport,
	find *pane.ChatFindState,
	readSnap func() transcriptSnap,
	readDockW func() float32,
	readListW func() float32,
	bumpWindow func(),
	readMsgs func() locales.Messages,
) {
	c := ui.Current()
	sid := paneSessionID(cp, view)
	querySig := ui.NewSignal(find.Query)
	lastQuery := ""
	lastMsgSig := uint64(0)
	scanned := false

	focusInput := func() {
		find.FocusPending = false
		find.SelectAllPending = false
		c.Post(func() {
			if find.IsOpen() && find.InputHandle.Valid() {
				find.InputHandle.Focus()
			}
		})
	}
	syncMatches := func(q string, scrollToActive bool) {
		matches := a.scanChatFindMatches(view, cp, q, ui.Untrack(readMsgs))
		find.SetMatches(matches, scrollToActive)
		if scrollToActive {
			if act, ok := find.ActiveMatch(); ok {
				a.jumpToChatFindMatch(view, vp, act, ui.Untrack(readSnap), bumpWindow)
			}
		}
	}
	stepMatch := func(delta int) {
		if act, ok := find.Step(delta); ok {
			a.jumpToChatFindMatch(view, vp, act, ui.Untrack(readSnap), bumpWindow)
		}
	}
	// 挂载首帧经 c.Post 延迟聚焦与初始扫描，避免在构建体内直接写信号触发 OwnedWrites。
	c.Post(func() {
		if !find.IsOpen() {
			return
		}
		if find.FocusPending {
			focusInput()
		}
		if !scanned {
			scanned = true
			lastQuery = find.Query
			lastMsgSig = chatmd.ChatFindMessagesSig(view)
			if find.Query != "" {
				syncMatches(find.Query, true)
			}
		}
	})

	firstWatch := true
	ui.Watch(func() [2]uint64 {
		var msgRev uint64
		if sig := a.app.ViewSignal(sid, view); sig != nil {
			msgRev = sig.WatchMessages()
		}
		return [2]uint64{find.WatchRev(), msgRev}
	}, func(_, _ [2]uint64) {
		if firstWatch {
			firstWatch = false
			return
		}
		if !find.IsOpen() {
			return
		}
		if find.Query != querySig.Peek() {
			querySig.Set(find.Query)
		}
		if find.FocusPending {
			focusInput()
		}
		curMsgSig := chatmd.ChatFindMessagesSig(view)
		if !scanned || find.Query != lastQuery || curMsgSig != lastMsgSig {
			queryChanged := !scanned || find.Query != lastQuery
			scanned, lastQuery, lastMsgSig = true, find.Query, curMsgSig
			syncMatches(find.Query, queryChanged)
		}
	})

	ui.Box().Key(paneScopedKey(cp, "chat-find-host")).Style(
		s.Position(s.Absolute),
		s.Top(10),
		s.Right(func() s.Length { return s.Px(safeDockWidth(readDockW) + 14) }),
		s.Width(func() s.Length {
			avail := max(float32(220), readListW()-safeDockWidth(readDockW)-28)
			return s.Px(min(float32(332), avail))
		}),
		s.ZIndex(36),
	).Children(func() {
		form.FindBar(form.FindBarSpec{
			BarKey:      paneScopedKey(cp, "chat-find-bar"),
			InputKey:    paneScopedKey(cp, "chat-find-input"),
			PrevKey:     paneScopedKey(cp, "chat-find-prev"),
			NextKey:     paneScopedKey(cp, "chat-find-next"),
			CloseKey:    paneScopedKey(cp, "chat-find-close"),
			Query:       querySig,
			Ref:         &find.InputHandle,
			Placeholder: locales.ChatFindPlaceholder,
			PrevLabel:   locales.ChatFindPrev,
			NextLabel:   locales.ChatFindNext,
			CloseLabel:  locales.ChatFindClose,
			AutoFocus:   true,
			Count: func() (int, int) {
				_ = find.WatchRev()
				total := len(find.Matches)
				if total == 0 {
					return 0, 0
				}
				return find.ActiveIdx + 1, total
			},
			ShiftHeld: func() bool {
				if win := a.app.CurrentWindow(); win != nil {
					return win.ShiftHeld
				}
				return false
			},
			OnChange: func(v string) { find.SetQuery(v) },
			OnPrev:   func() { stepMatch(-1) },
			OnNext:   func() { stepMatch(+1) },
			OnClose:  func() { find.Close() },
		})
	})
}
