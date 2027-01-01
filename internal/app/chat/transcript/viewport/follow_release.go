// follow_release.go 协调流式回复释高、列表跟底释放、待滚消费、窗口回缩、折叠保持与跳转定位光环。
package viewport

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// OnGrowingReplyPinWrite 仅用于回归测试观测离底期间是否零 60fps 改写 pinnedHSig，生产环境恒为 nil。
var OnGrowingReplyPinWrite func(key string, h float32)

// BuildGrowingReply 绘制流式回复平滑增高外壳：内置双级临界阻尼与亚像素释高，
// 用户一旦滚离底部或拖拽滚动条立即释放自然高度并停掉 60fps 帧循环，回底后无缝恢复。
func BuildGrowingReply(
	key string,
	readLive, readFollow, reduced func() bool,
	onSpill func(px float32),
	body func() ui.Element,
) ui.Reader[bool] {
	return display.GrowingReply(display.GrowingReplySpec{
		Key:        key,
		Live:       readLive,
		Follow:     readFollow,
		Reduced:    reduced,
		OnPinWrite: OnGrowingReplyPinWrite,
		OnSpill:    onSpill,
		Body:       body,
	})
}

// FirstVisibleRound 从列表首可见行下标推导当前所在回合号，落在非回合项时向前/向后回扫定位。
func FirstVisibleRound(items []statetranscript.TranscriptItem, firstVis int) int {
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

func applyPendingJumpTarget(
	vp *statetranscript.TranscriptViewport,
	items []statetranscript.TranscriptItem,
	spans []RowSpan,
) bool {
	if targetID := vp.PendingJumpMsgID; targetID != 0 {
		vp.PendingJumpMsgID = 0
		vp.PendingScrollToEnd = false
		for idx, it := range items {
			if it.Kind == statetranscript.ItemUser && it.Msg != nil && it.Msg.Id == targetID {
				vp.PendingAnchorKey = ""
				vp.Returning = false
				if vp.ListEl != nil {
					vp.ListEl.HoldPlace()
					vp.ListEl.ScrollTo(RowOfItem(spans, idx), s.Start)
				}
				vp.TriggerJumpFlash(targetID)
				return true
			}
		}
	}
	if targetKey := vp.PendingAnchorKey; targetKey != "" {
		vp.PendingAnchorKey = ""
		vp.PendingScrollToEnd = false
		for idx, it := range items {
			if it.Key == targetKey {
				if vp.ListEl != nil {
					vp.ListEl.HoldPlace()
					ScrollToItem(spans, vp.ListEl, idx, s.Center)
				}
				return true
			}
		}
	}
	return false
}

func canPostScrollToEnd(
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	getGen func() uint64,
	startGen uint64,
) bool {
	if getGen != nil && getGen() != startGen {
		return false
	}
	if vp.ListEl != listEl || vp.PendingJumpMsgID != 0 || vp.PendingAnchorKey != "" {
		return false
	}
	if vp.Returning || !vp.HoldUntil.IsZero() {
		return false
	}
	return vp.ScrollState == nil || !vp.ScrollState.Scrolling()
}

// ApplyWindowPendingScroll 消费视口挂起的消息跳转、锚点定位或回底请求，并在回底时安排下一拍二次对齐防竞态。
func ApplyWindowPendingScroll(
	vp *statetranscript.TranscriptViewport,
	items []statetranscript.TranscriptItem,
	spans []RowSpan,
	readReleaseGen ...func() uint64,
) {
	if vp == nil {
		return
	}
	if applyPendingJumpTarget(vp, items, spans) {
		return
	}
	if !vp.PendingScrollToEnd {
		return
	}
	vp.PendingScrollToEnd = false
	listEl := vp.ListEl
	if listEl == nil {
		return
	}
	var getGen func() uint64
	var startGen uint64
	if len(readReleaseGen) > 0 && readReleaseGen[0] != nil {
		getGen = readReleaseGen[0]
		startGen = getGen()
	}
	listEl.ScrollToEnd()
	ui.Current().Post(func() {
		if canPostScrollToEnd(vp, listEl, getGen, startGen) {
			listEl.ScrollToEnd()
		}
	})
}

// SyncWindowTrim 在用户离底展开历史后再滚回底部时，自动回收视口上方多余旧轮并复位 WindowLeftBottom。
func SyncWindowTrim(
	vp *statetranscript.TranscriptViewport,
	items []statetranscript.TranscriptItem,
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
	atBottom := !hasLater && (atEnd || distanceToBottom <= 2)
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
	visRound := FirstVisibleRound(items, firstVis)
	if visRound < 0 || visRound <= startRound+1 {
		return false
	}
	keepCount := max(minTurns, totalRounds-max(startRound, visRound-1))
	if keepCount < endRound-startRound {
		vp.Window.KeepLastWithMin(keepCount, minTurns)
		vp.WindowLeftBottom = false
		return true
	}
	return false
}

// BindHoldGuard 在折叠块展开/收起微动效期间于每帧布局前调用 HoldPlace，
// 防止跨一屏临界帧时 MyGo 将列表跟底标志复活导致标题上飘，动效收敛后严格停钟 0fps。
func BindHoldGuard(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	readRed func() bool,
	bumpWindow, stopHoldTimer func(),
	setHoldTimer func(time.Duration),
) {
	var animUntil time.Time
	holdLoop := ui.OnFrame(func(f ui.Frame) bool {
		if !listEl.Valid() || vp.PendingScrollToEnd || vp.Returning || vp.HoldUntil.IsZero() {
			return false
		}
		if !f.Now.Before(vp.HoldUntil) || !f.Now.Before(animUntil) {
			return false
		}
		listEl.HoldPlace()
		return true
	})
	holdLoop.Stop()
	vp.OnHold = func() {
		now := c.Now()
		dur := statetranscript.TranscriptHoldAnimDuration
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

// ReleaseFollow 在用户主动滚离、拖拽滑块或向上划选触发滚动时，统一解除跟底、停掉回底滑行并冻结回合锚定。
func ReleaseFollow(
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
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
	wasReleased := followReleasedSig != nil && followReleasedSig.Peek()
	hasProgrammaticScroll := !wasReleased || vp.Returning || vp.PendingScrollToEnd ||
		vp.TurnAnchor.Gliding || vp.TurnAnchor.PendingScroll ||
		(vp.ScrollState != nil && ui.Untrack(vp.ScrollState.Scrolling))
	vp.PendingScrollToEnd = false
	if followReleasedSig != nil {
		followReleasedSig.Set(true)
	}
	// 首次离底过渡或存在程序化滚动/待决跳转时调用 ScrollTo(-1, 0) 清除 v.want/v.wantEnd 与动画；
	// 已离底后的连续滚轮齿跳过该调用，避免每次触发 v.takeOver() -> stopWheel() 掐死 MyGo 原生滚轮滑行累积。
	if hasProgrammaticScroll {
		listEl.ScrollTo(-1, 0)
	}
	listEl.HoldPlace()
	needBump := FreezeTurnAnchorOnUserScroll(vp)
	if vp.Returning {
		vp.Returning = false
		needBump = true
	}
	if needBump && bumpWindow != nil {
		bumpWindow()
	}
}

// RearmFollowAtBottom 在滚动回底或滚动条拖拽松手落底且无冻结/滞留阻断时恢复自动跟底，
// 并在拖底松手瞬间显式调用 ScrollToEnd() 重新武装 MyGo FollowEnd（抵消拖拽期间反复 HoldPlace 清掉的 v.following）。
func RearmFollowAtBottom(
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	followReleasedSig *ui.Signal[bool],
	followIdle bool,
	dist, curY, prevY float32,
	dragReleased bool,
) {
	if listEl == nil || followReleasedSig == nil || !followReleasedSig.Peek() || !followIdle || dist > 0.5 {
		return
	}
	if curY < prevY && !dragReleased {
		return
	}
	if !ui.Untrack(listEl.AtEnd) {
		return
	}
	followReleasedSig.Set(false)
	if dragReleased {
		listEl.ScrollToEnd()
	}
}

// SyncDragSelectScroll 在划选边缘自动滚绕过外层 OnScroll 直接推进列表时，解锁宽度锚点并在向上拖选时同步释放流式跟底。
func SyncDragSelectScroll(selectHost ui.Element, curY, prevY float32, clearResizeLock, releaseFollow func()) bool {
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

// JumpFlashTracker 追踪历史提问跳转后的单次外光环收光事件，确保同代次仅播放一次且稳态 0fps。
type JumpFlashTracker struct {
	sig         *ui.Signal[jumpFlashEvent]
	consumedGen uint64
}

// NewJumpFlashTracker 构造并绑定视口的跳转定位闪光追踪器。
func NewJumpFlashTracker(vp *statetranscript.TranscriptViewport) *JumpFlashTracker {
	initEv := jumpFlashEvent{}
	if vp != nil {
		initEv = jumpFlashEvent{msgID: vp.JumpFlashMsgID, gen: vp.JumpFlashGen}
	}
	tr := &JumpFlashTracker{sig: ui.NewSignal(initEv)}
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

// Attach 为目标消息气泡挂接 900ms 外光环收光（纯 GPU DrawOver，稳态 0fps，同代次消费一次不重播）。
func (t *JumpFlashTracker) Attach(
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
