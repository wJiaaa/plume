// chat_follow_release.go 让正在输出的回复按「释放层 + 第一级弹簧」长高，列表跟底弹簧当第二级，两级串起来抹平单行台阶。
package transcript

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

const (
	FollowReleaseMs, followReleaseFastRate, followReleaseTailMs = 40.0, 0.5, 80.0
	followGapMaxMs, followGapResetMs, followGapAlpha            = 300.0, 1500.0, 0.3
	followTail, followJumpMax                                   = time.Second, 600.0
)

type replyGrowth struct {
	natural, release, flow, gap          float64
	measured, seenLive, catching         bool
	ramp                                 display.Spring
	at, flowAt, since, lastGrow, endedAt time.Time
}

func followStiffness(rate float64) float64 {
	return min(1/followTauMinMs, max(1/followTauMaxMs, 3*rate/followChaseLag))
}

// FollowReleaseSpeed 返回释放层此刻的放出速率（像素/毫秒）。
func FollowReleaseSpeed(rate, buffered, gap float64, live bool) float64 {
	if rate >= followReleaseFastRate {
		return rate + buffered/FollowReleaseMs
	}
	if !live {
		return rate + buffered/followReleaseTailMs
	}
	window := max(FollowReleaseMs, min(followGapMaxMs, gap))
	normal := min(followChaseLag, rate*window)
	return max(rate, min(buffered, normal)/window) + max(0.0, buffered-normal)/FollowReleaseMs
}

// buildGrowingReply 画一条回复正文：live（还在写、或写完后 followTail 内）时按释放层和第一级弹簧追向真实高度，返回追平信号。
func (a *view) buildGrowingReply(vp *state.TranscriptViewport, key string, readLive func() bool, body func() ui.Element) ui.Reader[bool] {
	initLive := readLive != nil && ui.Untrack(readLive)
	settledSig, pinnedHSig := ui.NewSignal(!initLive), ui.NewSignal(float32(-1))

	wrap := ui.Column().Key(key).Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
		if h := pinnedHSig.Get(); h >= 0 {
			return s.Height(s.Px(h))
		}
		return s.Attr{}
	}))
	var host ui.Element
	wrap.Children(func() {
		host = ui.Column().Key(key+"-body").Style(s.Width(s.Fill), s.NoShrink(true))
		host.Children(func() { body().Style(s.NoShrink(true)) })
	})
	if !initLive {
		return settledSig
	}

	c, st := ui.Current(), &replyGrowth{seenLive: true}
	var step func(time.Time) bool
	loop := ui.OnFrame(func(f ui.Frame) bool {
		return step != nil && step(f.Now)
	})
	loop.Stop()
	step = func(now time.Time) bool {
		live := readLive != nil && ui.Untrack(readLive)
		if live {
			st.seenLive, st.endedAt = true, time.Time{}
		} else if st.seenLive && st.endedAt.IsZero() {
			st.endedAt = now
		}
		output := live || (st.seenLive && now.Sub(st.endedAt) < followTail)
		if host.Valid() {
			if measured := float64(host.LayoutBounds().H); measured > 0 {
				if st.measured {
					st.addFlow(now, measured-st.natural)
				} else {
					st.ramp, st.release = display.Spring{At: measured}, measured
				}
				st.natural, st.measured = measured, true
			}
		}
		natural, dt := st.natural, 16.0
		if !st.at.IsZero() {
			dt = min(50, max(0, float64(now.Sub(st.at))/float64(time.Millisecond)))
		}
		st.at = now
		settled, pinned, pending := true, false, natural-st.ramp.At
		active := output || (st.catching && pending >= 0.5 && pending <= followJumpMax)
		// 流式输出期间 Markdown 临时块重排导致高度小幅回缩（<=48px）时维持单调高水位防整屏下坠抖动，待输出结束再贴合真实高。
		if st.measured && live && !a.ReduceMotion() && pending < 0 && -pending <= 48 {
			pinned = true
		} else if !st.measured || !active || a.ReduceMotion() || pending < 0 || pending > followJumpMax {
			st.ramp, st.release, st.catching = display.Spring{At: natural}, natural, false
			if !output {
				st.seenLive = false
			}
		} else {
			rate := st.outputRate(now)
			omega := followStiffness(rate)
			if natural > st.release {
				buffered := natural - st.release
				var adv float64
				switch {
				case rate >= followReleaseFastRate:
					adv = (buffered + rate*FollowReleaseMs) * (1 - math.Exp(-dt/FollowReleaseMs))
				case !live:
					adv = (buffered + rate*followReleaseTailMs) * (1 - math.Exp(-dt/followReleaseTailMs))
				default:
					adv = FollowReleaseSpeed(rate, buffered, st.gap, live) * dt
				}
				st.release += min(buffered, adv)
			} else {
				st.release = natural
			}
			if st.release > st.ramp.At {
				display.AdvanceSpring(&st.ramp, st.release, omega, dt)
			}
			if st.ramp.At > natural {
				st.ramp = display.Spring{At: natural}
			}
			if vp != nil {
				vp.FollowFlow.ChaseOmega, vp.FollowFlow.ChaseAt = omega, now
			}
			pinned = true
			if natural-st.ramp.At >= 0.5 {
				settled, st.catching = false, true
			} else {
				st.ramp, st.release, st.catching = display.Spring{At: natural}, natural, false
				if !output {
					pinned, st.seenLive = false, false
				}
			}
		}
		nextPin := float32(-1)
		if pinned {
			nextPin = float32(st.ramp.At)
		}
		setIfChanged(pinnedHSig, nextPin)
		setIfChanged(settledSig, settled)
		return !settled || output
	}
	ensureLoop := func() {
		if host.Valid() && !loop.Running() {
			loop.Start()
		}
	}
	ensureLoop()
	host.DrawOver(func(_ *ui.Painter, r ui.Rect) {
		if st.seenLive && !loop.Running() && r.H > 0 && math.Abs(float64(r.H)-st.natural) >= 0.5 {
			c.Post(ensureLoop)
		}
	})
	ui.Watch(readLive, func(_, _ bool) { ensureLoop() })
	ui.OnCleanup(func() { loop.Stop() })
	return settledSig
}
func (st *replyGrowth) addFlow(now time.Time, grew float64) {
	kept, added := 0.0, 0.0
	if !st.flowAt.IsZero() {
		kept = st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs)
	}
	if grew >= 1 && grew <= followChaseMax {
		added = grew
	}
	if added > 0 {
		if kept < 1 {
			st.since, st.gap, st.lastGrow = now, 0, time.Time{}
		}
		if !st.lastGrow.IsZero() {
			if iv := float64(now.Sub(st.lastGrow)) / float64(time.Millisecond); iv > followGapResetMs {
				st.gap = 0
			} else if iv > 0 {
				clamped := min(followGapMaxMs, iv)
				if st.gap == 0 {
					st.gap = clamped
				} else {
					st.gap += followGapAlpha * (clamped - st.gap)
				}
			}
		}
		st.lastGrow = now
	}
	st.flow, st.flowAt = kept+added, now
}
func (st *replyGrowth) outputRate(now time.Time) float64 {
	if st.flowAt.IsZero() {
		return 0
	}
	elapsed := max(150, float64(now.Sub(st.since))/float64(time.Millisecond))
	return st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs) / (followFlowTauMs * (1 - math.Exp(-elapsed/followFlowTauMs)))
}
func firstVisibleTranscriptRound(items []state.TranscriptItem, firstVis int) int {
	if len(items) == 0 {
		return -1
	}
	firstVis = max(0, firstVis)
	for i := firstVis; i < len(items); i++ {
		if items[i].RoundIdx >= 0 {
			return items[i].RoundIdx
		}
	}
	for i := min(firstVis-1, len(items)-1); i >= 0; i-- {
		if items[i].RoundIdx >= 0 {
			return items[i].RoundIdx
		}
	}
	return -1
}

func applyTranscriptWindowPendingScroll(vp *state.TranscriptViewport, items []state.TranscriptItem) {
	if vp == nil {
		return
	}
	jumpTo := func(idx int) {
		if vp.ListEl != nil {
			vp.ListEl.HoldPlace()
			vp.ListEl.ScrollTo(idx, s.Start)
		}
	}
	if targetID := vp.PendingJumpMsgID; targetID != 0 {
		vp.PendingJumpMsgID, vp.PendingScrollToEnd = 0, false
		for idx, it := range items {
			if it.Kind == state.ItemUser && it.Msg != nil && it.Msg.Id == targetID {
				vp.PendingAnchorKey, vp.Returning = "", false
				jumpTo(idx)
				return
			}
		}
	}
	if targetKey := vp.PendingAnchorKey; targetKey != "" {
		vp.PendingAnchorKey, vp.PendingScrollToEnd = "", false
		for idx, it := range items {
			if it.Key == targetKey {
				jumpTo(idx)
				return
			}
		}
	}
	if vp.PendingScrollToEnd {
		vp.PendingScrollToEnd = false
		if listEl := vp.ListEl; listEl != nil {
			listEl.ScrollToEnd()
			if c := ui.Current(); c != nil {
				c.Post(func() {
					if vp.ListEl == listEl && vp.PendingJumpMsgID == 0 && vp.PendingAnchorKey == "" && !vp.Returning && vp.HoldUntil.IsZero() && (vp.ScrollState == nil || !vp.ScrollState.Scrolling()) {
						listEl.ScrollToEnd()
					}
				})
			}
		}
	}
}
func syncTranscriptWindowTrim(vp *state.TranscriptViewport, items []state.TranscriptItem, startRound, endRound, totalRounds int, roundWeights []int, viewH, distanceToBottom float32, holding bool) bool {
	if vp == nil {
		return false
	}
	hasLater, atEnd, scrolling := endRound < totalRounds, vp.ListEl != nil && vp.ListEl.AtEnd(), vp.ScrollState != nil && vp.ScrollState.Scrolling()
	atBottom := !hasLater && (atEnd || distanceToBottom <= 2)
	if hasLater || (!atEnd && viewH > 0 && distanceToBottom > viewH) {
		vp.WindowLeftBottom = true
	}
	if !vp.WindowLeftBottom || !atBottom || holding || vp.Returning || scrolling {
		return false
	}
	minTurns := kit.DefaultTranscriptWindowTurns
	if len(roundWeights) > 0 {
		minTurns = kit.DefaultWindowSizeForWeights(roundWeights)
	}
	if endRound-startRound <= minTurns {
		vp.WindowLeftBottom = false
		return false
	}
	firstVis := 0
	if vp.ListEl != nil {
		firstVis, _ = vp.ListEl.Visible()
	}
	if visRound := firstVisibleTranscriptRound(items, firstVis); visRound < 0 || visRound <= startRound+1 {
		return false
	} else if keepCount := max(minTurns, totalRounds-max(startRound, visRound-1)); keepCount < endRound-startRound {
		vp.Window.KeepLastWithMin(keepCount, minTurns)
		vp.WindowLeftBottom = false
		return true
	}
	return false
}
func setIfChanged[T comparable](sig *ui.Signal[T], v T) {
	if sig.Peek() != v {
		sig.Set(v)
	}
}
func startIntervalTicker(c *ui.Context, interval time.Duration, keepGoing func() bool, onTick func(time.Time)) {
	var cancel, arm func()
	arm = func() {
		cancel = c.After(interval, func() {
			cancel = nil
			onTick(c.Now())
			if keepGoing == nil || keepGoing() {
				arm()
			}
		})
	}
	arm()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
}

type (
	replyRowMeta struct {
		showActions, isLastRound, isTurnTail, running bool
		userSeq                                       int
		stats                                         *state.TurnFooterStats
	}
	replyActionSig struct {
		show, last, run, hasStats bool
		userSeq                   int
		stats                     state.TurnFooterStats
	}
)

func replyActionSigOf(rm replyRowMeta) replyActionSig {
	sig := replyActionSig{show: rm.showActions, last: rm.isLastRound, run: rm.running, userSeq: rm.userSeq}
	if rm.stats != nil {
		sig.hasStats, sig.stats = true, *rm.stats
	}
	return sig
}
func snapItemByKey(sn transcriptSnap, key string) (state.TranscriptItem, bool) {
	for i := len(sn.items) - 1; i >= 0; i-- {
		if sn.items[i].Key == key {
			return sn.items[i], true
		}
	}
	return state.TranscriptItem{}, false
}
func snapReplyMeta(sn transcriptSnap, key string) replyRowMeta {
	if it, ok := snapItemByKey(sn, key); ok {
		return replyRowMeta{it.ShowActions, it.IsLastRound, it.IsTurnTail, sn.tail.running, it.UserSeq, it.TurnStats}
	}
	return replyRowMeta{running: sn.tail.running}
}
func shouldUpdateFollowAnim(followSet bool, prev, next ui.Animation) bool {
	if !followSet {
		return true
	}
	if prev.Spring == next.Spring && prev.Duration == next.Duration {
		return false
	}
	if prev.Spring.Duration > 0 && next.Spring.Duration > 0 {
		return prev.Spring.Duration-next.Spring.Duration >= 15*time.Millisecond || next.Spring.Duration-prev.Spring.Duration >= 15*time.Millisecond
	}
	if prev.Spring.Stiffness > 0 && next.Spring.Stiffness > 0 {
		r := next.Spring.Stiffness / prev.Spring.Stiffness
		return r > 1.06 || r < 0.94
	}
	return true
}

// buildFloatingApprovalOverlay 常驻挂载审批/问答浮动宿主，退场期冻结 Bottom 与槽高防下坠和反向拽飞。
func (a *view) buildFloatingApprovalOverlay(cp *pane.ChatPane, p theme.Palette, readDockW func() float32) {
	dockHSig, floatHSig, exitingSig, toolsHost := cp.EnsureComposerDockH(), cp.EnsureApprovalFloatH(), cp.EnsureApprovalExiting(), a.host.Tools
	colWFn, maxW, isCompactPad := cp.MainColWidthReader(nil), a.ChatMaxWidth(), cp.Mode == pane.ModeChild || cp.IsPopout()
	if toolsHost == nil && a.host.Composer != nil {
		toolsHost = a.host.Composer.Tools
	}
	bottomReader := cards.SmoothFloatingDockBottomWithFreeze(dockHSig, floatHSig, exitingSig, 8, func() bool { return a.ReduceMotion() || p.Reduced })
	ui.Row().Key(paneScopedKey(cp, "approval-float-slot")).Style(
		s.Position(s.Absolute), s.Left(0), s.ZIndex(35), s.Justify(s.Center),
		s.Right(func() s.Length { return s.Px(cards.SafeDockWidth(readDockW)) }), s.Bottom(func() s.Length { return s.Px(bottomReader.Get()) }),
		s.Dynamic(func() s.Attr {
			a.watchDomains(kit.DomainLayout)
			if isCompactPad {
				return s.Padding(0, 16)
			}
			pl, pr := kit.ChatColumnInsets(colWFn(), maxW)
			return s.Padding(0, pr, 0, pl)
		}),
	).PassThrough(true).Children(func() {
		cardCol := ui.Column().Key(paneScopedKey(cp, "approval-float-col")).Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(maxW)).PassThrough(true)
		colSize := cardCol.Size()
		minH := cards.FrozenFloatMinHeight(exitingSig, colSize, floatHSig)
		cardCol.Style(s.MinHeight(func() s.Length { return s.Px(minH.Get()) })).Children(func() { tools.BuildApprovalBannerFor(a.App, toolsHost, p, cp) })
		ui.Watch(colSize.Get, func(sz, _ ui.Size) { cp.SetApprovalFloatH(sz.Height) })
		ui.OnCleanup(func() { cp.SetApprovalFloatH(0); cp.SetApprovalExiting(false) })
	})
}
