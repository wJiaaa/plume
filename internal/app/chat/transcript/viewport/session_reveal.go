// session_reveal.go 编排跨会话切换 ContentReveal、发送上顶错峰显影、内容底边观测、边缘羽化与播尾结算。
package viewport

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// SessionSwitchDir 按侧栏会话列表顺位计算切换方向：下切（含欢迎页进历史会话）返回 +1，上切（含切回新对话）返回 -1，同会话返回 0。
func SessionSwitchDir(sessions []session.Summary, prevID, nextID string) int {
	if prevID == nextID {
		return 0
	}
	if prevID == "" {
		return 1
	}
	if nextID == "" {
		return -1
	}
	prevIdx := -1
	nextIdx := -1
	for i := range sessions {
		switch sessions[i].ID {
		case prevID:
			prevIdx = i
		case nextID:
			nextIdx = i
		}
		if prevIdx >= 0 && nextIdx >= 0 {
			break
		}
	}
	if prevIdx >= 0 && nextIdx >= 0 && prevIdx != nextIdx {
		if nextIdx < prevIdx {
			return -1
		}
		return 1
	}
	return 1
}

// SetupReveal 在跨会话切换时为中栏新内容施加统一 Arc UI 动效，按侧栏顺位感知上下方向，
// Draft→Persisted 原地晋升与 ReduceMotion 不触发闪烁。
func SetupReveal(
	cp *pane.ChatPane,
	enterOnMount bool,
	readSession func() (string, *state.SessionView),
	readSessions func() []session.Summary,
	readRed func() bool,
) *motion.ContentReveal {
	var reveal *motion.ContentReveal
	if enterOnMount {
		reveal = motion.NewContentRevealEntering(motion.RevealContent, 1, ui.Untrack(readRed))
	} else {
		reveal = motion.NewContentReveal(motion.RevealContent)
	}
	if cp != nil {
		cp.TranscriptRevealAlpha = reveal.Alpha
	}
	type sessPair struct {
		sid string
		sv  *state.SessionView
	}
	initPair := ui.Untrack(func() sessPair {
		sid, sv := readSession()
		return sessPair{sid: sid, sv: sv}
	})
	lastSID := initPair.sid
	lastSV := initPair.sv
	first := true
	ui.Watch(func() sessPair {
		sid, sv := readSession()
		return sessPair{sid: sid, sv: sv}
	}, func(cur, _ sessPair) {
		if first {
			first = false
			return
		}
		switched := cur.sv != nil && lastSV != nil && cur.sv != lastSV && cur.sid != lastSID
		prevSID := lastSID
		lastSID = cur.sid
		lastSV = cur.sv
		if !switched {
			return
		}
		dir := 1
		if readSessions != nil {
			dir = SessionSwitchDir(readSessions(), prevSID, cur.sid)
		}
		reveal.Trigger(dir, ui.Untrack(readRed))
	})
	return reveal
}

type contentEndState struct {
	tracked        bool
	unmountedBelow bool
	belowPx        float32
	slackPx        float32
}

// ContentBottomTracker 直接观测最后一条真实内容行（跳过 ItemSlack、穿透 ItemAnchoredTurn 最小高外框）的同帧屏幕底边，
// 作为「回到最新」、底部渐隐与离底未读的唯一距底事实源，避免把尾部虚拟留白误判为视口外未读内容。
type ContentBottomTracker struct {
	rows     map[string]ui.Element
	slackEl  ui.Element
	stateSig *ui.Signal[contentEndState]
}

// NewContentBottomTracker 构造新的对话流内容底边观测器。
func NewContentBottomTracker() *ContentBottomTracker {
	return &ContentBottomTracker{
		rows:     make(map[string]ui.Element),
		stateSig: ui.NewSignal(contentEndState{}),
	}
}

// TrackRow 登记虚拟列表行元素句柄，并在卸载时自动摘除。
func (t *ContentBottomTracker) TrackRow(key string, el ui.Element) {
	t.rows[key] = el
	ui.OnCleanup(func() {
		if t.rows[key] == el {
			delete(t.rows, key)
		}
	})
}

// TrackSlack 登记末尾虚拟垫底 Slack 元素句柄，并在卸载时自动摘除。
func (t *ContentBottomTracker) TrackSlack(el ui.Element) {
	t.slackEl = el
	ui.OnCleanup(func() {
		if t.slackEl == el {
			t.slackEl = ui.Element{}
		}
	})
}

// LastRealItemIndex 返回切片中最后一条非 ItemSlack 真实内容行的下标，不存在时返回 -1。
func LastRealItemIndex(items []statetranscript.TranscriptItem) int {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind != statetranscript.ItemSlack {
			return i
		}
	}
	return -1
}

// ContentBottomBindSpec 描述底边观测器绑定到虚拟列表所需的视口、列表项与底距读取器。
type ContentBottomBindSpec struct {
	Viewport      *statetranscript.TranscriptViewport
	ListEl        *ui.ListElement[statetranscript.TranscriptItem, string]
	ScrollState   *ui.ScrollState
	ReadSlack     func() float32
	ReadHasLater  func() bool
	ListItemsMemo *ui.Memo[[]statetranscript.TranscriptItem]
	ReadBottomPad func() float32
}

func (t *ContentBottomTracker) measureEnd(spec ContentBottomBindSpec) {
	slackPx := t.stateSig.Peek().slackPx
	if t.slackEl.Valid() {
		slackPx = t.slackEl.Bounds().H
	} else if ui.Untrack(spec.ReadSlack) <= 0.5 {
		slackPx = 0
	}
	if !spec.ListEl.Valid() {
		t.stateSig.Set(contentEndState{slackPx: slackPx})
		return
	}
	listRect := spec.ListEl.Bounds()
	if listRect.H <= 0.5 {
		t.stateSig.Set(contentEndState{slackPx: slackPx})
		return
	}
	spec.Viewport.SetVisibleHeight(float32(math.Round(float64(max(0, listRect.H-ui.Untrack(spec.ReadBottomPad))))))
	items := ui.Untrack(spec.ListItemsMemo.Get)
	lastRealIdx := LastRealItemIndex(items)
	if lastRealIdx < 0 {
		t.stateSig.Set(contentEndState{slackPx: slackPx})
		return
	}
	if el, ok := t.rows[items[lastRealIdx].Key]; ok && el.Valid() {
		if r := el.Bounds(); r.W > 0 || r.H > 0 {
			viewBottom := listRect.Y + listRect.H - ui.Untrack(spec.ReadBottomPad)
			if spec.Viewport != nil {
				spec.Viewport.ContentBottomY = r.Y + r.H
			}
			below := r.Y + r.H - viewBottom
			if below < 0.5 {
				below = 0
			}
			t.stateSig.Set(contentEndState{
				tracked: true,
				belowPx: below,
				slackPx: slackPx,
			})
			return
		}
	}
	_, lastVis := spec.ListEl.Visible()
	t.stateSig.Set(contentEndState{
		unmountedBelow: lastVis <= lastRealIdx,
		slackPx:        slackPx,
	})
}

// Bind 挂载逐帧布局后测量回调并返回真实内容超出视口底部的实时像素读取器。
func (t *ContentBottomTracker) Bind(spec ContentBottomBindSpec) func() float32 {
	ui.AfterFrame(func() {
		t.measureEnd(spec)
	})
	belowMemo := ui.NewMemo(func() float32 {
		st := t.stateSig.Get()
		if st.tracked {
			return st.belowPx
		}
		if st.unmountedBelow {
			return max(0, spec.ScrollState.MaxY()-spec.ScrollState.Y()-st.slackPx)
		}
		return 0
	})
	// ui.Watch 挂载期会以初始 0 值同步回调一次；跳过首帧清零避免覆盖切回旧滚动位置时保留的未读红点。
	first := true
	ui.Watch(belowMemo.Get, func(v, _ float32) {
		isFirst := first
		first = false
		if spec.Viewport != nil {
			spec.Viewport.ContentBelowView = v
			if !isFirst && !ui.Untrack(spec.ReadHasLater) && (ui.Untrack(spec.ListEl.AtEnd) || v <= 8) {
				spec.Viewport.SetUnreadWhileAway(0)
			}
		}
	})
	return belowMemo.Get
}

// BuildEdgeFades 复用 layout.BuildScrollEdgeFades 绘制主对话边缘渐隐；
// 输入框浮动时补实底避免消息从圆角底缝漏出，且仅在真实内容掉出底边且未处锚点滑行期时开启底部渐隐。
func BuildEdgeFades(
	keyPrefix string,
	vp *statetranscript.TranscriptViewport,
	list *ui.ListElement[statetranscript.TranscriptItem, string],
	scroll *ui.ScrollState,
	readContentBelow func() float32,
	floating bool,
	dock *ui.Signal[float32],
) {
	var readDock func() float32
	if floating && dock != nil {
		readDock = dock.Get
	}
	layout.BuildScrollEdgeFades(layout.ScrollEdgeFadeSpec{
		Key:          keyPrefix,
		ScrollOffset: scroll.Y,
		ContentBelow: readContentBelow,
		AtEnd:        list.AtEnd,
		SuppressBottom: func() bool {
			return vp != nil && (vp.TurnAnchor.Gliding || vp.TurnAnchor.PendingScroll)
		},
		BottomMode: func() layout.BottomEdgeFadeMode {
			if readDock != nil && readDock() > 24 {
				return layout.BottomEdgeFadeDeep
			}
			return layout.BottomEdgeFadeCompact
		},
		DockHeight: readDock,
	})
}

const (
	// TurnAnchorBubbleLead 在滑行距 GlideEndAt 剩余 85ms 进入缓停尾段时放行气泡弹出，避免停稳后干等。
	TurnAnchorBubbleLead = layout.TurnAnchorBubbleLead
	// TurnAnchorBubbleMaxWait 为气泡等待滑行的兜底上限时长，确保绝不卡死在透明态。
	TurnAnchorBubbleMaxWait = layout.TurnAnchorBubbleMaxWait
	// TurnAnchorTailPostGlideDelay 为视口上推到位后运行尾槽接力淡入的错峰延迟。
	TurnAnchorTailPostGlideDelay = 60 * time.Millisecond
	// TurnAnchorTailDuration 为运行尾槽接力淡入的动画时长。
	TurnAnchorTailDuration = 170 * time.Millisecond
	// TurnAnchorTailLiftY 为运行尾槽接力淡入时的初始垂直微移像素。
	TurnAnchorTailLiftY float32 = 5
)

// TurnAnchorTracker 记录单次对话视图内已播放过上顶微弹的用户气泡、尾槽与滑行目标高。
type TurnAnchorTracker struct {
	arrivedBubbles       map[int]bool
	arrivedTails         map[int]bool
	skipBubbleDelayMsgID int
	glideGoal            float32
}

// NewTurnAnchorTracker 创建新的回合锚定入场与滑行追踪器。
func NewTurnAnchorTracker() *TurnAnchorTracker {
	return &TurnAnchorTracker{
		arrivedBubbles: map[int]bool{},
		arrivedTails:   map[int]bool{},
		glideGoal:      -1,
	}
}

// TurnAnchorWaitingForGlide 判断当前帧是否仍在等待视口快速上推至目标区域；
// 滑行进入顶部最后 85ms 缓停尾段、用户中断滚动或短会话未溢出时立即放行。
func TurnAnchorWaitingForGlide(vp *statetranscript.TranscriptViewport, now, mountAt time.Time) bool {
	if vp == nil || now.Sub(mountAt) >= TurnAnchorBubbleMaxWait {
		return false
	}
	if vp.TurnAnchor.PendingScroll {
		return true
	}
	if vp.TurnAnchor.Gliding {
		if vp.TurnAnchor.GlideEndAt.IsZero() {
			return true
		}
		return vp.TurnAnchor.GlideEndAt.Sub(now) > TurnAnchorBubbleLead
	}
	return false
}

// TurnAnchorTailReveal 计算视口上推到位后运行尾槽（Thinking...）的接力淡入进度，略晚于用户气泡原位弹出。
func TurnAnchorTailReveal(elapsed time.Duration) (alpha, y float32, done bool) {
	if elapsed <= TurnAnchorTailPostGlideDelay {
		return 0, TurnAnchorTailLiftY, false
	}
	t := elapsed - TurnAnchorTailPostGlideDelay
	if t >= TurnAnchorTailDuration {
		return 1, 0, true
	}
	p := anim.EasePlumeOut(float32(t) / float32(TurnAnchorTailDuration))
	return p, TurnAnchorTailLiftY * (1 - p), false
}

// ApplyTurnAnchorBubbleArrive 编排上顶发送时的用户气泡出现时机：
// 视口仍在平滑上推期间先保持完全隐藏，待视口滚到位落稳后直接在目标中上位置播放 Plume 原生微弹；
// 若无需平滑上推（如首轮、历史分窗或远距离直跳），返回 false 交由标准 ApplyUserBubbleArrive 处理。
func ApplyTurnAnchorBubbleArrive(
	tracker *TurnAnchorTracker,
	vp *statetranscript.TranscriptViewport,
	row ui.Element,
	msgID int,
	sentAt time.Time,
	freshMount, reduced bool,
) bool {
	if tracker != nil && msgID > 0 && tracker.arrivedBubbles[msgID] {
		return true
	}
	if tracker == nil || vp == nil || vp.TurnAnchor.MsgID != msgID || msgID <= 0 {
		return false
	}
	if reduced || theme.Peek().Reduced || freshMount || sentAt.IsZero() {
		tracker.arrivedBubbles[msgID] = true
		return true
	}
	if (!vp.TurnAnchor.PendingScroll && !vp.TurnAnchor.Gliding) || tracker.skipBubbleDelayMsgID == msgID {
		return false
	}
	tracker.arrivedBubbles[msgID] = true
	mountAt := ui.Current().Now()
	y0, s0, _ := motion.UserBubbleArriveTransform(0)
	alphaSig := ui.NewSignal(float32(0))
	poseSig := ui.NewSignal(s.Transform{Y: y0, Scale: s0, OriginX: s.Frac(1), OriginY: s.Frac(0.5)})
	row.Style(ui.LiveOpacity(alphaSig), ui.LivePose(poseSig))
	popped := false
	var popStartAt time.Time
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if theme.Peek().Reduced {
			alphaSig.Set(1)
			poseSig.Set(s.Transform{})
			return false
		}
		if !popped {
			if TurnAnchorWaitingForGlide(vp, f.Now, mountAt) {
				return true
			}
			popped = true
			popStartAt = f.Now
			alphaSig.Set(1)
		}
		y, sc, done := motion.UserBubbleArriveTransform(f.Now.Sub(popStartAt))
		if done {
			poseSig.Set(s.Transform{})
			return false
		}
		poseSig.Set(s.Transform{Y: y, Scale: sc, OriginX: s.Frac(1), OriginY: s.Frac(0.5)})
		return true
	})
	ui.OnCleanup(func() {
		loop.Stop()
		if !popped {
			delete(tracker.arrivedBubbles, msgID)
		}
	})
	return true
}

// ApplyTurnAnchorTailReveal 在视口平滑上推期间隐藏末尾运行指示行，待视口滚到位且气泡弹出后接力柔和淡入。
func ApplyTurnAnchorTailReveal(
	tracker *TurnAnchorTracker,
	vp *statetranscript.TranscriptViewport,
	row ui.Element,
	reduced bool,
) {
	if tracker == nil || vp == nil || (!vp.TurnAnchor.Gliding && !vp.TurnAnchor.PendingScroll) || vp.TurnAnchor.MsgID <= 0 {
		return
	}
	msgID := vp.TurnAnchor.MsgID
	if tracker.skipBubbleDelayMsgID == msgID || tracker.arrivedTails[msgID] {
		return
	}
	tracker.arrivedTails[msgID] = true
	if reduced || theme.Peek().Reduced {
		return
	}
	mountAt := ui.Current().Now()
	a0, y0, _ := TurnAnchorTailReveal(0)
	alphaSig := ui.NewSignal(a0)
	poseSig := ui.NewSignal(s.Transform{Y: y0})
	row.Style(ui.LiveOpacity(alphaSig), ui.LivePose(poseSig))
	released := false
	var revealStartAt time.Time
	loop := ui.OnFrame(func(f ui.Frame) bool {
		if theme.Peek().Reduced {
			alphaSig.Set(1)
			poseSig.Set(s.Transform{})
			return false
		}
		if !released {
			if TurnAnchorWaitingForGlide(vp, f.Now, mountAt) {
				return true
			}
			released = true
			revealStartAt = f.Now
		}
		a, y, done := TurnAnchorTailReveal(f.Now.Sub(revealStartAt))
		alphaSig.Set(a)
		if done {
			poseSig.Set(s.Transform{})
			return false
		}
		poseSig.Set(s.Transform{Y: y})
		return true
	})
	ui.OnCleanup(loop.Stop)
}

// SnapHasKind 检查对话流条目切片中是否存在指定类型的行。
func SnapHasKind(items []statetranscript.TranscriptItem, kind statetranscript.TranscriptItemKind) bool {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == kind {
			return true
		}
	}
	return false
}

// VisibleListItems 在末段流式回复尚未完全显现时过滤 ItemDelivery，
// 避免交付卡提前占位或与仍在追高的正文重叠穿模。
func VisibleListItems(items []statetranscript.TranscriptItem, lastReplyRevealed bool) []statetranscript.TranscriptItem {
	if lastReplyRevealed || !SnapHasKind(items, statetranscript.ItemDelivery) {
		return items
	}
	out := make([]statetranscript.TranscriptItem, 0, len(items))
	for _, it := range items {
		if it.Kind != statetranscript.ItemDelivery {
			out = append(out, it)
		}
	}
	return out
}

// SettleTrimState 描述判断末尾 Slack 回收所需的前后快照运行态与条目列表。
type SettleTrimState struct {
	Holding     bool
	PrevRunning bool
	CurRunning  bool
	PrevItems   []statetranscript.TranscriptItem
	CurItems    []statetranscript.TranscriptItem
}

// ShouldTrimSlackOnSettle 判断回合刚结算或交付卡刚出现时是否应清理已过期的末尾垫底 Slack，
// 同时保留读者主动收起折叠块后的静置防突坠窗口。
func ShouldTrimSlackOnSettle(vp *statetranscript.TranscriptViewport, now time.Time, st SettleTrimState) bool {
	if vp == nil || vp.Slack <= 0 || st.Holding || now.Before(vp.SlackHoldUntil) {
		return false
	}
	settled := st.PrevRunning && !st.CurRunning
	deliveryAppeared := len(st.PrevItems) > 0 &&
		!SnapHasKind(st.PrevItems, statetranscript.ItemDelivery) &&
		SnapHasKind(st.CurItems, statetranscript.ItemDelivery)
	return settled || deliveryAppeared
}

// RevealSettleSpec 描述监听末段回复显影完成并结算 Slack 与交付卡跟底所需的参数。
type RevealSettleSpec struct {
	Context     *ui.Context
	Viewport    *statetranscript.TranscriptViewport
	ListEl      *ui.ListElement[statetranscript.TranscriptItem, string]
	ScrollState *ui.ScrollState
	Revealed    *ui.Signal[bool]
	ReadHolding func() bool
	ReadItems   func() []statetranscript.TranscriptItem
	BumpWindow  func()
	Blocked     func() bool
}

// WatchRevealSettle 在末段流式回复播完显影后，自动回收过期 Slack 并在贴底时对齐新显露的交付卡。
func WatchRevealSettle(spec RevealSettleSpec) {
	first := true
	ui.Watch(spec.Revealed.Get, func(rev, prev bool) {
		if first {
			first = false
			return
		}
		if !rev || prev {
			return
		}
		holding := ui.Untrack(spec.ReadHolding)
		items := ui.Untrack(spec.ReadItems)
		if spec.Viewport != nil && !holding && spec.Viewport.Slack > 0 && !spec.Context.Now().Before(spec.Viewport.SlackHoldUntil) {
			spec.Viewport.Slack = 0
			spec.Context.Post(spec.BumpWindow)
		}
		if !spec.Blocked() && (spec.ScrollState == nil || !spec.ScrollState.Scrolling()) && spec.ListEl.AtEnd() && SnapHasKind(items, statetranscript.ItemDelivery) {
			spec.Context.Post(func() {
				if spec.ListEl.Valid() && !spec.Blocked() && spec.ListEl.AtEnd() {
					spec.ListEl.ScrollToEnd()
				}
			})
		}
	})
}
