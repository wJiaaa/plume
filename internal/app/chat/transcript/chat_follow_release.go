// chat_follow_release.go 协调流式回复增长、悬浮输入区占高与列表跟底，避免内容和底栏同时变化时跳滚。
package transcript

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// FollowReleaseMs 转发自 display.FollowReleaseMs，保持包内既有常量名。
	FollowReleaseMs = display.FollowReleaseMs
	followTail      = time.Second
)

// followAnimStiffness 将跟底弹簧参数换算为等效刚度，避免首次从 Duration 切入较低 Stiffness 时误清 glideFor 触发跳追。
func followAnimStiffness(an ui.Animation) float64 {
	if an.Spring.Stiffness > 0 {
		return an.Spring.Stiffness
	}
	dur := an.Spring.Duration
	if dur <= 0 {
		dur = an.Duration
	}
	if dur <= 0 {
		return 0
	}
	w := 2 * math.Pi / dur.Seconds()
	return w * w
}

// shouldEscalateFollowAnim 判断活跃滑行期是否需要升级跟底弹簧：
// 因为 MyGo ListElement.FollowAnimation 会清零 glideFor 触发单帧跳追，
// 所以活跃滑行期仅在等效刚度显著提档（>1.8x）时放行，避免初始 Duration 切入刚度模式或速率小幅波动反复重置滑行。
func shouldEscalateFollowAnim(prev *ui.Animation, next ui.Animation) bool {
	if prev == nil {
		return true
	}
	if next.Spring.Stiffness <= 0 {
		return false
	}
	prevK := followAnimStiffness(*prev)
	if prevK <= 0 {
		return true
	}
	return next.Spring.Stiffness > prevK*1.8
}

// FollowReleaseSpeed 返回释放层此刻的放出速率（像素/毫秒），实现已下沉至 display.FollowReleaseSpeed。
func FollowReleaseSpeed(rate, buffered, gap float64, live bool) float64 {
	return display.FollowReleaseSpeed(rate, buffered, gap, live)
}

// onGrowingReplyPinWrite 仅用于包内回归测试观测离底期间是否零 60fps 改写 pinnedHSig，生产环境恒为 nil。
var onGrowingReplyPinWrite func(key string, h float32)

// buildGrowingReply 画一条回复正文：复用 display.GrowingReply 按释放层和第一级弹簧追向真实高度；
// 用户一旦滚离底部或拖拽滚动条立即释放自然高度并停掉 60fps 帧循环，回底后无缝恢复。
func (a *view) buildGrowingReply(vp *state.TranscriptViewport, key string, readLive, readFollow func() bool, body func() ui.Element) ui.Reader[bool] {
	var onChase func(float64, time.Time)
	if vp != nil {
		onChase = func(omega float64, now time.Time) {
			vp.FollowFlow.ChaseOmega, vp.FollowFlow.ChaseAt = omega, now
		}
	}
	return display.GrowingReply(display.GrowingReplySpec{
		Key:        key,
		Live:       readLive,
		Follow:     readFollow,
		Reduced:    a.app.ReduceMotion,
		OnChase:    onChase,
		OnPinWrite: onGrowingReplyPinWrite,
		Body:       body,
	})
}
func firstVisibleTranscriptRound(items []state.TranscriptItem, firstVis int) int {
	for i := max(0, firstVis); i < len(items); i++ {
		if items[i].RoundIdx >= 0 {
			return items[i].RoundIdx
		}
	}
	for i := min(max(0, firstVis)-1, len(items)-1); i >= 0; i-- {
		if items[i].RoundIdx >= 0 {
			return items[i].RoundIdx
		}
	}
	return -1
}
func applyTranscriptWindowPendingScroll(vp *state.TranscriptViewport, items []state.TranscriptItem, readReleaseGen ...func() uint64) {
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
				vp.TriggerJumpFlash(targetID)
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
	if !vp.PendingScrollToEnd {
		return
	}
	vp.PendingScrollToEnd = false
	if listEl := vp.ListEl; listEl != nil {
		var getGen func() uint64
		var startGen uint64
		if len(readReleaseGen) > 0 && readReleaseGen[0] != nil {
			getGen, startGen = readReleaseGen[0], readReleaseGen[0]()
		}
		listEl.ScrollToEnd()
		if c := ui.Current(); c != nil {
			c.Post(func() {
				canScroll := (getGen == nil || getGen() == startGen) &&
					vp.ListEl == listEl &&
					vp.PendingJumpMsgID == 0 &&
					vp.PendingAnchorKey == "" &&
					!vp.Returning &&
					vp.HoldUntil.IsZero() &&
					(vp.ScrollState == nil || !vp.ScrollState.Scrolling())
				if canScroll {
					listEl.ScrollToEnd()
				}
			})
		}
	}
}
func syncTranscriptWindowTrim(
	vp *state.TranscriptViewport,
	items []state.TranscriptItem,
	startRound, endRound, totalRounds int,
	roundWeights []int,
	viewH, distanceToBottom float32,
	holding bool,
) bool {
	if vp == nil {
		return false
	}
	hasLater := endRound < totalRounds
	atEnd := vp.ListEl != nil && vp.ListEl.AtEnd()
	scrolling := vp.ScrollState != nil && vp.ScrollState.Scrolling()
	if hasLater || (!atEnd && viewH > 0 && distanceToBottom > viewH) {
		vp.WindowLeftBottom = true
	}
	if !vp.WindowLeftBottom || !(!hasLater && (atEnd || distanceToBottom <= 2)) || holding || vp.Returning || scrolling {
		return false
	}
	minTurns, firstVis := kit.DefaultTranscriptWindowTurns, 0
	if len(roundWeights) > 0 {
		minTurns = kit.DefaultWindowSizeForWeights(roundWeights)
	}
	if endRound-startRound <= minTurns {
		vp.WindowLeftBottom = false
		return false
	}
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

const (
	initialDockHeight = 128
	approvalDockGap   = 8
)

func safeDockWidth(readWidth func() float32) float32 {
	if readWidth == nil {
		return 0
	}
	return max(0, readWidth())
}

func floatingDockBottom(floating bool, height *ui.Signal[float32], extra, fallback float32) s.Attr {
	if !floating {
		return s.Bottom(fallback)
	}
	return s.Bottom(func() s.Length { return s.Px(max(0, height.Get()) + extra) })
}

func transcriptScrollbarBottomInset(floating bool, measured float32) float32 {
	if !floating {
		return 10
	}
	if measured <= 0.5 {
		measured = initialDockHeight
	}
	return measured
}

func transcriptBottomPadding(floating bool, effective, measured, viewport float32) float32 {
	inset := transcriptBottomInset
	if floating {
		height := max(effective, measured)
		if height <= 0.5 {
			height = initialDockHeight
		}
		inset = height + 34
	}
	if viewport > 0 && inset > viewport-72 {
		return float32(math.Round(float64(max(measured, viewport-72))))
	}
	return float32(math.Round(float64(inset)))
}

func watchTranscriptDockGrowth(height ui.Reader[float32], list *ui.ListElement[state.TranscriptItem, string], scroll *ui.ScrollState, blocked func() bool) {
	first := true
	ui.Watch(height.Get, func(next, prev float32) {
		if first {
			first = false
			return
		}
		grew := (prev > 0.5 && next > prev+0.5) || (prev <= 0.5 && next > initialDockHeight+0.5)
		if !grew || blocked() || (scroll != nil && scroll.Scrolling()) {
			return
		}
		if list.AtEnd() || (scroll.MaxY() > 0 && scroll.MaxY()-scroll.Y() <= max(next-prev, next-initialDockHeight)+16) {
			list.ScrollToEnd()
		}
	})
}

// 首次 Watch 回调只报告挂载时的计数；切换会话后两条动效都要等新窗格完成测量才能恢复插值。
func watchDockMeasurement(cp *pane.ChatPane, reset, complete func()) {
	firstEpoch, firstDone := true, true
	ui.Watch(cp.EnsureSessionEpoch().Get, func(_, _ uint64) {
		if firstEpoch {
			firstEpoch = false
			return
		}
		reset()
	})
	ui.Watch(cp.EnsureDockSnapDone().Get, func(_, _ uint64) {
		if firstDone {
			firstDone = false
			return
		}
		complete()
	})
}

// smoothDockHeightFor 包装 smoothDockHeight 并在主对话内联请求卡退场完毕当帧预还原被抑制前的底栏高度，
// 消除内联请求卡卸载与 composer-dock 下一帧才测得新高度之间的 1 帧下坠回弹抖动。
func (a *view) smoothDockHeightFor(cp *pane.ChatPane, floating bool, reduced func() bool) ui.Reader[float32] {
	if cp == nil || !cp.InlineRequestHost {
		return smoothDockHeight(cp, floating, reduced)
	}
	return smoothDockHeight(cp, floating, reduced, func() bool {
		return chattools.HasInlineRequestFor(a.app, cp)
	})
}

// smoothDockHeight 平滑追踪底部输入区占高，供对话流预留底部留白；
// 浮动审批/提问卡作为纯浮层叠在输入区上方，不计入对话流底边距，避免弹窗/折叠/关闭带动消息流跳动。
func smoothDockHeight(cp *pane.ChatPane, floating bool, reduced func() bool, hasInlineReq ...func() bool) ui.Reader[float32] {
	if !floating {
		return ui.NewSignal(float32(0))
	}
	dock := cp.EnsureComposerDockH()
	readHeight := func() float32 { return max(0, dock.Peek()) }
	shrink := ui.Animation{Duration: 180 * time.Millisecond, Ease: anim.EasePlumeOut, NonMotion: true}
	smooth := ui.NewAnimated(readHeight(), shrink)
	snapping, measured := true, false
	preSuppressH := float32(0)
	watchDockMeasurement(cp, func() {
		snapping, measured, preSuppressH = true, false, 0
	}, func() {
		if snapping {
			snapping = false
			if height := readHeight(); height > 0 {
				measured = true
				smooth.Jump(height)
			}
		}
	})
	context := ui.Current()
	pending, alive := false, true
	ui.OnCleanup(func() { alive = false })
	schedule := func() {
		if pending {
			return
		}
		pending = true
		context.Post(func() {
			pending = false
			if !alive {
				return
			}
			target := readHeight()
			instant := snapping || !measured || target >= smooth.Peek()-0.5 || reduced()
			if !snapping && target > 0 {
				measured = true
			}
			anim.JumpOrAnimate(smooth, target, shrink, instant)
		})
	}
	var inlineActive func() bool
	if len(hasInlineReq) > 0 && hasInlineReq[0] != nil {
		inlineActive = hasInlineReq[0]
		exitingSig := cp.EnsureApprovalExiting()
		firstExit := true
		ui.Watch(exitingSig.Get, func(exiting, wasExiting bool) {
			if firstExit {
				firstExit = false
				return
			}
			if !exiting && wasExiting {
				restoreH := preSuppressH
				preSuppressH = 0
				if !snapping && !inlineActive() && restoreH > smooth.Peek()+0.5 {
					smooth.Jump(restoreH)
					schedule()
				}
			}
		})
	}
	first := true
	ui.Watch(dock.Get, func(cur, prev float32) {
		if first {
			first = false
			return
		}
		if inlineActive != nil && !snapping && measured && cur < prev-0.5 && preSuppressH <= 0 && ui.Untrack(inlineActive) {
			preSuppressH = max(prev, smooth.Peek())
		}
		if snapping {
			if height := readHeight(); height > 0 {
				smooth.Jump(height)
			}
			return
		}
		schedule()
	})
	return smooth
}

func smoothApprovalBottom(cp *pane.ChatPane, reduced func() bool) ui.Reader[float32] {
	dock, card := cp.EnsureComposerDockH(), cp.EnsureApprovalFloatH()
	exiting := cp.EnsureApprovalExiting()
	move := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}
	smooth := ui.NewAnimated(max(0, dock.Peek()), move)
	snapping, measured := true, false
	watchDockMeasurement(cp, func() {
		snapping, measured = true, false
	}, func() {
		if snapping {
			snapping = false
			if height := dock.Peek(); height > 0 {
				measured = true
				smooth.Jump(height)
			}
		}
	})
	ui.Watch(exiting.Get, func(active, wasActive bool) {
		if active {
			smooth.Jump(smooth.Peek())
		} else if wasActive {
			height := max(0, dock.Peek())
			measured = measured || height > 0
			smooth.Jump(height)
		}
	})
	ui.Watch(dock.Get, func(next, _ float32) {
		if exiting.Peek() {
			return
		}
		target := max(0, next)
		instant := snapping || !measured || target <= 0 || card.Peek() <= 0.5 || reduced()
		if target > 0 && !snapping {
			measured = true
		}
		anim.JumpOrAnimate(smooth, target, move, instant)
	})
	return ui.NewMemo(func() float32 { return max(0, smooth.Get()) + approvalDockGap })
}

// buildFloatingApprovalOverlay 常驻挂载审批/问答浮动宿主，退场期冻结 Bottom 与槽高防下坠和反向拽飞。
func (a *view) buildFloatingApprovalOverlay(cp *pane.ChatPane, readDockW func() float32) {
	floatHSig := cp.EnsureApprovalFloatH()
	exitingSig := cp.EnsureApprovalExiting()
	toolsHost := a.host.Tools
	colWFn := cp.MainColWidthReader(nil)
	maxWMemo := ui.NewMemo(func() float32 {
		a.watchDomains(kit.DomainSettings, kit.DomainLayout)
		return a.app.ChatMaxWidth()
	})
	isCompactPad := cp.Mode == pane.ModeChild || cp.IsPopout()
	if toolsHost == nil && a.host.Composer != nil {
		toolsHost = a.host.Composer.Tools
	}
	bottomReader := smoothApprovalBottom(cp, a.reducedReader(theme.Reader()))
	ui.Row().Key(paneScopedKey(cp, "approval-float-slot")).Style(
		s.Position(s.Absolute), s.Left(0), s.ZIndex(35), s.Justify(s.Center),
		s.Right(func() s.Length { return s.Px(safeDockWidth(readDockW)) }),
		s.Bottom(func() s.Length { return s.Px(bottomReader.Get()) }),
		s.Dynamic(func() s.Attr {
			a.watchDomains(kit.DomainLayout)
			if isCompactPad {
				return s.Padding(0, 16)
			}
			pl, pr := kit.ChatColumnInsets(colWFn(), maxWMemo.Get())
			return s.Padding(0, pr, 0, pl)
		}),
	).PassThrough(true).Children(func() {
		cardCol := ui.Column().Key(paneScopedKey(cp, "approval-float-col")).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MaxWidth(func() s.Length { return s.Px(maxWMemo.Get()) }),
		).PassThrough(true)
		colSize := cardCol.Size()
		minH := ui.NewSignal(float32(0))
		ui.Watch(exitingSig.Get, func(exiting, _ bool) {
			if exiting {
				minH.Set(max(0, floatHSig.Peek(), colSize.Peek().Height))
			} else {
				minH.Set(0)
			}
		})
		cardCol.Style(s.MinHeight(func() s.Length { return s.Px(minH.Get()) })).Children(func() { chattools.BuildApprovalBannerFor(a.app, toolsHost, cp) })
		ui.Watch(colSize.Get, func(sz, _ ui.Size) { cp.SetApprovalFloatH(sz.Height) })
		ui.OnCleanup(func() {
			cp.SetApprovalFloatH(0)
			cp.SetApprovalExiting(false)
		})
	})
}

// bindTranscriptHoldGuard 在折叠块展开/收起微动效期间于每帧布局前调用 HoldPlace，
// 防止首帧高度为 0 或跨一屏临界帧时 MyGo 将 v.following 复活为 true 导致被点标题向上飘走；
// 动效收敛、主动回底或发新消息时立即停钟，严格维持稳态 0fps。
func bindTranscriptHoldGuard(
	c *ui.Context,
	vp *state.TranscriptViewport,
	listEl *ui.ListElement[state.TranscriptItem, string],
	readRed func() bool,
	bumpWindow func(),
	stopHoldTimer func(),
	setHoldTimer func(time.Duration),
) {
	var animUntil time.Time
	holdLoop := ui.OnFrame(func(f ui.Frame) bool {
		if !listEl.Valid() || vp.PendingScrollToEnd || vp.Returning || vp.HoldUntil.IsZero() || !f.Now.Before(vp.HoldUntil) || !f.Now.Before(animUntil) {
			return false
		}
		listEl.HoldPlace()
		return true
	})
	holdLoop.Stop()
	vp.OnHold = func() {
		now := c.Now()
		dur := state.TranscriptHoldAnimDuration
		if ui.Untrack(readRed) {
			dur = 48 * time.Millisecond
		}
		animUntil = now.Add(dur)
		if !vp.PendingScrollToEnd && !vp.Returning {
			holdLoop.Start()
		}
		stopHoldTimer()
		if rem := vp.HoldUntil.Sub(now); rem > 0 {
			setHoldTimer(rem)
		}
		if vp.Slack > 0 && bumpWindow != nil {
			bumpWindow()
		}
	}
	ui.OnCleanup(holdLoop.Stop)
}

// releaseTranscriptFollow 在用户主动滚离、拖拽滑块或向上划选触发滚动时，统一解除跟底、停掉回底滑行并冻结回合锚定。
func releaseTranscriptFollow(
	vp *state.TranscriptViewport,
	listEl *ui.ListElement[state.TranscriptItem, string],
	followReleasedSig *ui.Signal[bool],
	followReleaseGen *uint64,
	clearResizeLock, bumpWindow func(),
) {
	if clearResizeLock != nil {
		clearResizeLock()
	}
	if followReleaseGen != nil {
		*followReleaseGen++
	}
	vp.PendingScrollToEnd = false
	kit.SetSignalIfChanged(followReleasedSig, true)
	listEl.ScrollTo(-1, 0)
	listEl.HoldPlace()
	needBump := freezeTurnAnchorOnUserScroll(vp)
	if vp.Returning {
		vp.Returning = false
		needBump = true
	}
	if needBump && bumpWindow != nil {
		bumpWindow()
	}
}

// syncDragSelectScroll 在划选边缘自动滚绕过 wrap.OnScroll 直接推进列表时，解锁宽度锚点并在向上拖选时同步释放流式跟底。
func syncDragSelectScroll(selectHost ui.Element, curY, prevY float32, clearResizeLock, releaseFollow func()) bool {
	if curY == prevY || !ui.Untrack(selectHost.Selecting) {
		return false
	}
	if clearResizeLock != nil {
		clearResizeLock()
	}
	if curY < prevY-0.5 && releaseFollow != nil {
		releaseFollow()
		return true
	}
	return false
}

type jumpFlashEvent struct {
	msgID int
	gen   uint64
}

type jumpFlashTracker struct {
	sig         *ui.Signal[jumpFlashEvent]
	consumedGen uint64
}

func newJumpFlashTracker(vp *state.TranscriptViewport) *jumpFlashTracker {
	initEv := jumpFlashEvent{}
	if vp != nil {
		initEv = jumpFlashEvent{msgID: vp.JumpFlashMsgID, gen: vp.JumpFlashGen}
	}
	tr := &jumpFlashTracker{sig: ui.NewSignal(initEv)}
	if vp != nil {
		vp.OnJumpFlash = func(msgID int, gen uint64) {
			tr.sig.Set(jumpFlashEvent{msgID: msgID, gen: gen})
		}
	}
	return tr
}

func jumpFlashKeyframes() []ui.Keyframe {
	return []ui.Keyframe{
		{At: 0, Value: 1},
		{At: motion.DurationJumpFlash, Value: 0, Ease: motion.EaseOut},
	}
}

// attach 为目标消息气泡挂接 900ms 外光环收光（纯 GPU DrawOver，稳态 0fps，同代次消费一次不重播）。
func (t *jumpFlashTracker) attach(
	el ui.Element,
	msgID int,
	pal ui.Reader[theme.Palette],
	radiusFn func(theme.Palette) float32,
	readRed func() bool,
) {
	if t == nil || msgID <= 0 {
		return
	}
	initEv := t.sig.Peek()
	var strength *ui.Animated
	if initEv.msgID == msgID && initEv.gen != 0 && initEv.gen != t.consumedGen {
		t.consumedGen = initEv.gen
		strength = ui.Keyframes(jumpFlashKeyframes(), ui.KeyframeOptions{NonMotion: true})
	} else {
		strength = ui.NewAnimated(float32(0), ui.Animation{
			Duration:  motion.DurationJumpFlash,
			Ease:      motion.EaseOut,
			NonMotion: true,
		})
	}

	// 因为 ui.Watch 会在挂载期同步触发首帧，所以跳过首帧避免与上方挂载初始化重复启动。
	firstSig := true
	ui.Watch(t.sig.Get, func(ev, _ jumpFlashEvent) {
		if firstSig {
			firstSig = false
			return
		}
		if ev.msgID != msgID || ev.gen == 0 || ev.gen == t.consumedGen {
			return
		}
		t.consumedGen = ev.gen
		// 因为 MyGo Animated.Play 首段从当前 val.Peek() 起算，所以须先 Jump(1) 再播放 1 -> 0 衰减。
		strength.Jump(1)
		strength.Play(jumpFlashKeyframes(), ui.KeyframeOptions{NonMotion: true})
	})

	firstRepaint := true
	ui.Watch(strength.Get, func(_, _ float32) {
		if firstRepaint {
			firstRepaint = false
			return
		}
		if el.Valid() {
			el.Repaint()
		}
	})
	theme.RepaintOn(el, pal)

	el.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		k := strength.Peek()
		if k <= 0.005 || r.W <= 1 || r.H <= 1 {
			return
		}
		cur := pal.Peek()
		rad := radiusFn(cur)
		painter.Fill(r, cur.Accent.Alpha(0.10*k), rad)
		painter.Border(r, cur.Accent.Alpha(0.58*k), 2.0, rad)
		if readRed == nil || !ui.Untrack(readRed) {
			halo := ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}
			painter.Border(halo, cur.Accent.Alpha(0.24*k), 3.5, rad+3)
		}
	})
}
