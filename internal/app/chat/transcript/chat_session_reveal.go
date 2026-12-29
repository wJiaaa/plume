// chat_session_reveal.go 编排跨会话切换 ContentReveal、发送上顶错峰显影、边缘 GPU 羽化与播尾结算，并决定哪些回合在列表里合成一行。
package transcript

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// sessionSwitchDir 按侧栏会话列表顺位计算切换方向：下切（含欢迎页进历史会话）返回 +1，上切（含切回新对话）返回 -1，同会话返回 0。
func sessionSwitchDir(sessions []session.Summary, prevID, nextID string) int {
	if prevID == nextID {
		return 0
	}
	if prevID == "" {
		return 1
	}
	if nextID == "" {
		return -1
	}
	prevIdx, nextIdx := -1, -1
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

// setupTranscriptReveal 在跨会话切换时为中栏新内容施加统一 Arc UI 动效（210ms EaseEnter 0.28→1.0 + 280ms 零过冲 ±6px 微移），
// 按侧栏会话顺位感知上下方向；旧内容已同步卸载零叠字，Draft→Persisted 晋升与 ReduceMotion 不触发闪烁。
func setupTranscriptReveal(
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
	lastSID, lastSV := initPair.sid, initPair.sv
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
		lastSID, lastSV = cur.sid, cur.sv
		if !switched {
			return
		}
		dir := 1
		if readSessions != nil {
			dir = sessionSwitchDir(readSessions(), prevSID, cur.sid)
		}
		reveal.Trigger(dir, ui.Untrack(readRed))
	})
	return reveal
}

type transcriptContentEndState struct {
	tracked        bool
	unmountedBelow bool
	belowPx        float32
	slackPx        float32
}

// transcriptContentBottomTracker 直接观测最后一条真实内容行（跳过 ItemSlack、穿透 ItemAnchoredTurn 最小高外框）的同帧屏幕底边，
// 作为「回到最新」、底部渐隐与离底未读的唯一距底事实源，避免把尾部虚拟留白误判为视口外未读内容。
type transcriptContentBottomTracker struct {
	rows     map[string]ui.Element
	slackEl  ui.Element
	stateSig *ui.Signal[transcriptContentEndState]
}

func newTranscriptContentBottomTracker() *transcriptContentBottomTracker {
	return &transcriptContentBottomTracker{
		rows:     make(map[string]ui.Element),
		stateSig: ui.NewSignal(transcriptContentEndState{}),
	}
}

func (t *transcriptContentBottomTracker) trackRow(key string, el ui.Element) {
	t.rows[key] = el
	ui.OnCleanup(func() {
		if t.rows[key] == el {
			delete(t.rows, key)
		}
	})
}

func (t *transcriptContentBottomTracker) trackSlack(el ui.Element) {
	t.slackEl = el
	ui.OnCleanup(func() {
		if t.slackEl == el {
			t.slackEl = ui.Element{}
		}
	})
}

// turnRow 是一个以整行形式挂在列表里的回合。
type turnRow struct {
	rowH, contentH float32
	lastRound      int                   // 输出期间并进本行的最后一轮；结束后新来的轮次不再并入
	subs           map[string]ui.Element // 行内各条目的元素，供查找直接定位到条目
}

// turnRows 登记此刻以整行挂着的回合，仅在主线程访问。
// 回合结束或发出下一条消息时仍按整行显示，等列表把这一行卸下才拆回逐条的行：
// 当场拆开会换掉每一行的 key，读者正看着的图、滑块和题目都要重新创建，看起来就是闪一下。
type turnRows map[int]*turnRow

// mount 在整行构建时登记，卸下时注销并通知快照拆行。
func (r turnRows) mount(msgID, lastRound int, onUnmount func()) *turnRow {
	row := &turnRow{lastRound: lastRound, subs: map[string]ui.Element{}}
	r[msgID] = row
	ui.OnCleanup(func() {
		if r[msgID] == row {
			delete(r, msgID)
			onUnmount()
		}
	})
	return row
}

func (row *turnRow) track(key string, el ui.Element) {
	row.subs[key] = el
	ui.OnCleanup(func() {
		if row.subs[key] == el {
			delete(row.subs, key)
		}
	})
}

// turnSpan 是快照里合成一行的连续条目，起点为该回合的用户消息。
type turnSpan struct {
	msgID, start, lastRound int
	items                   []state.TranscriptItem
	row                     *turnRow
}

// spans 找出要合成一行的回合：正在输出的回合一直到末尾，其余已挂着的回合到自己的最后一轮为止。
func (r turnRows) spans(items []state.TranscriptItem, activeIdx int) []turnSpan {
	starts := func(i int) bool {
		return i == activeIdx || (items[i].Kind == state.ItemUser && items[i].Msg != nil && r[items[i].Msg.Id] != nil)
	}
	var out []turnSpan
	for i := 0; i < len(items); i++ {
		if !starts(i) {
			continue
		}
		sp := turnSpan{msgID: items[i].Msg.Id, start: i, lastRound: items[i].RoundIdx, row: r[items[i].Msg.Id]}
		if sp.row != nil {
			sp.lastRound = max(sp.lastRound, sp.row.lastRound)
		}
		end := i + 1
		for ; end < len(items) && !starts(end) && (i == activeIdx || items[end].RoundIdx <= sp.lastRound); end++ {
			sp.lastRound = max(sp.lastRound, items[end].RoundIdx)
		}
		if sp.row != nil {
			sp.row.lastRound = sp.lastRound
		}
		sp.items = items[i:end:end]
		out = append(out, sp)
		i = end - 1
	}
	return out
}

func groupTurnRows(items []state.TranscriptItem, spans []turnSpan) []state.TranscriptItem {
	if len(spans) == 0 {
		return items
	}
	out, at := make([]state.TranscriptItem, 0, len(items)), 0
	for _, sp := range spans {
		out = append(out, items[at:sp.start]...)
		out = append(out, state.TranscriptItem{
			Kind: state.ItemAnchoredTurn, Key: fmt.Sprintf("turn-anchor-%d", sp.msgID),
			Turn: sp.msgID, RoundIdx: sp.items[0].RoundIdx,
		})
		at = sp.start + len(sp.items)
	}
	return append(out, items[at:]...)
}

func (sn transcriptSnap) turn(msgID int) turnSpan {
	for _, sp := range sn.turns {
		if sp.msgID == msgID {
			return sp
		}
	}
	return turnSpan{}
}

// itemOf 返回列表第 row 行对应的第一个条目下标；整行回合占一行，却含多个条目。
func (sn transcriptSnap) itemOf(row int) int {
	for _, sp := range sn.turns {
		if row <= sp.start {
			break
		}
		row += len(sp.items) - 1
	}
	return row
}

// rowOf 是 itemOf 的反向换算：条目落在列表的第几行。
func (sn transcriptSnap) rowOf(item int) int {
	folded := 0
	for _, sp := range sn.turns {
		if item < sp.start {
			break
		}
		if item < sp.start+len(sp.items) {
			return sp.start - folded
		}
		folded += len(sp.items) - 1
	}
	return item - folded
}

// scrollToItem 把条目滚到指定位置；条目在整行回合中间时对准条目自己，而不是对准整行。
func (sn transcriptSnap) scrollToItem(list *ui.ListElement[state.TranscriptItem, string], item int, align s.Alignment) {
	for _, sp := range sn.turns {
		if item <= sp.start || item >= sp.start+len(sp.items) || sp.row == nil {
			continue
		}
		if el, ok := sp.row.subs[sp.items[item-sp.start].Key]; ok && el.Valid() {
			el.ScrollIntoView(ui.ScrollIntoViewOptions{Align: align})
			return
		}
	}
	list.ScrollTo(sn.rowOf(item), align)
}

// holdsTurn 报告整行回合滚出视口后是否保留；含图片或视频的已结束回合照旧卸载。
func (sn transcriptSnap) holdsTurn(msgID int) bool {
	if msgID == sn.turnAnchorMsgID {
		return true // 正在输出的回合：上翻时继续留着，回来不必从头搭
	}
	for _, it := range sn.turn(msgID).items {
		if (it.Kind == state.ItemReply || it.Kind == state.ItemUser) && !holdsTranscriptRow(it) {
			return false
		}
	}
	return true
}

func lastRealTranscriptItemIndex(items []state.TranscriptItem) int {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind != state.ItemSlack {
			return i
		}
	}
	return -1
}

func (t *transcriptContentBottomTracker) bind(
	vp *state.TranscriptViewport,
	listEl *ui.ListElement[state.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	snapMemo *ui.Memo[transcriptSnap],
	listItemsMemo *ui.Memo[[]state.TranscriptItem],
	readBottomPad func() float32,
) func() float32 {
	ui.AfterFrame(func() {
		slackPx := t.stateSig.Peek().slackPx
		if t.slackEl.Valid() {
			slackPx = t.slackEl.Bounds().H
		} else if ui.Untrack(snapMemo.Get).slack <= 0.5 {
			slackPx = 0
		}
		if !listEl.Valid() {
			t.stateSig.Set(transcriptContentEndState{slackPx: slackPx})
			return
		}
		listRect := listEl.Bounds()
		if listRect.H <= 0.5 {
			t.stateSig.Set(transcriptContentEndState{slackPx: slackPx})
			return
		}
		items := ui.Untrack(listItemsMemo.Get)
		lastRealIdx := lastRealTranscriptItemIndex(items)
		if lastRealIdx < 0 {
			t.stateSig.Set(transcriptContentEndState{slackPx: slackPx})
			return
		}
		if el, ok := t.rows[items[lastRealIdx].Key]; ok && el.Valid() {
			if r := el.Bounds(); r.W > 0 || r.H > 0 {
				viewBottom := listRect.Y + listRect.H - ui.Untrack(readBottomPad)
				if vp != nil {
					vp.ContentBottomY = r.Y + r.H
				}
				below := r.Y + r.H - viewBottom
				if below < 0.5 {
					below = 0
				}
				t.stateSig.Set(transcriptContentEndState{
					tracked: true,
					belowPx: below,
					slackPx: slackPx,
				})
				return
			}
		}
		_, lastVis := listEl.Visible()
		t.stateSig.Set(transcriptContentEndState{
			unmountedBelow: lastVis <= lastRealIdx,
			slackPx:        slackPx,
		})
	})
	belowMemo := ui.NewMemo(func() float32 {
		st := t.stateSig.Get()
		if st.tracked {
			return st.belowPx
		}
		if st.unmountedBelow {
			return max(0, scrollSt.MaxY()-scrollSt.Y()-st.slackPx)
		}
		return 0
	})
	// ui.Watch 挂载期会以初始 0 值同步回调一次；跳过首帧清零避免覆盖切回旧滚动位置时保留的未读红点。
	first := true
	ui.Watch(belowMemo.Get, func(v, _ float32) {
		isFirst := first
		first = false
		if vp != nil {
			vp.ContentBelowView = v
			if !isFirst && !ui.Untrack(snapMemo.Get).hasLater && (ui.Untrack(listEl.AtEnd) || v <= 8) {
				vp.SetUnreadWhileAway(0)
			}
		}
	})
	return belowMemo.Get
}

// buildTranscriptEdgeFades 复用 layout.BuildScrollEdgeFades 绘制主对话边缘渐隐；
// 输入框浮动时补实底避免消息从圆角底缝漏出，且仅在真实内容掉出底边且未处锚点滑行期时开启底部渐隐。
func buildTranscriptEdgeFades(
	keyPrefix string,
	vp *state.TranscriptViewport,
	list *ui.ListElement[state.TranscriptItem, string],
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
	// EasePlumeOut(0.61) 已完成 95.7% 位移；距 GlideEndAt 剩余 85ms 进入最后缓停尾段时即放行气泡弹出，
	// 让滚动到顶与原生微弹自然衔接，避免画面已停在顶部却干等 ~85ms 才露脸。
	turnAnchorBubbleLead                 = layout.TurnAnchorBubbleLead
	turnAnchorBubbleMaxWait              = layout.TurnAnchorBubbleMaxWait
	turnAnchorTailPostGlideDelay         = 60 * time.Millisecond
	turnAnchorTailDuration               = 170 * time.Millisecond
	turnAnchorTailLiftY          float32 = 5
)

type turnAnchorTracker struct {
	arrivedBubbles       map[int]bool
	arrivedTails         map[int]bool
	skipBubbleDelayMsgID int
	glideGoal            float32
}

func newTurnAnchorTracker() *turnAnchorTracker {
	return &turnAnchorTracker{
		arrivedBubbles: map[int]bool{},
		arrivedTails:   map[int]bool{},
		glideGoal:      -1,
	}
}

// turnAnchorWaitingForGlide 判断当前帧是否仍在等待视口快速上推至目标区域；
// 滑行进入顶部最后 85ms 缓停尾段、用户中断滚动或短会话未溢出时立即放行，消除停稳后干等感且绝不卡死在透明态。
func turnAnchorWaitingForGlide(vp *state.TranscriptViewport, now, mountAt time.Time) bool {
	if vp == nil || now.Sub(mountAt) >= turnAnchorBubbleMaxWait {
		return false
	}
	if vp.TurnAnchor.PendingScroll {
		return true
	}
	if vp.TurnAnchor.Gliding {
		if vp.TurnAnchor.GlideEndAt.IsZero() {
			return true
		}
		return vp.TurnAnchor.GlideEndAt.Sub(now) > turnAnchorBubbleLead
	}
	return false
}

// turnAnchorTailReveal 计算视口上推到位后运行尾槽（Thinking...）的接力淡入进度，略晚于用户气泡原位弹出。
func turnAnchorTailReveal(elapsed time.Duration) (alpha, y float32, done bool) {
	if elapsed <= turnAnchorTailPostGlideDelay {
		return 0, turnAnchorTailLiftY, false
	}
	t := elapsed - turnAnchorTailPostGlideDelay
	if t >= turnAnchorTailDuration {
		return 1, 0, true
	}
	p := anim.EasePlumeOut(float32(t) / float32(turnAnchorTailDuration))
	return p, turnAnchorTailLiftY * (1 - p), false
}

// applyTurnAnchorBubbleArrive 编排上顶发送时的用户气泡出现时机：
// 视口仍在平滑上推期间先保持完全隐藏，待视口滚到位落稳后直接在目标中上位置播放 Plume 原生 UserBubbleArriveTransform 微弹；
// 若无需平滑上推（如首轮、历史分窗或远距离直跳），返回 false 直接复用标准 ApplyUserBubbleArrive。
func applyTurnAnchorBubbleArrive(
	tracker *turnAnchorTracker,
	vp *state.TranscriptViewport,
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
			if turnAnchorWaitingForGlide(vp, f.Now, mountAt) {
				return true
			}
			popped, popStartAt = true, f.Now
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

// applyTurnAnchorTailReveal 在视口平滑上推期间隐藏末尾运行指示行，待视口滚到位且气泡弹出后接力柔和淡入。
func applyTurnAnchorTailReveal(
	tracker *turnAnchorTracker,
	vp *state.TranscriptViewport,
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
	a0, y0, _ := turnAnchorTailReveal(0)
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
			if turnAnchorWaitingForGlide(vp, f.Now, mountAt) {
				return true
			}
			released, revealStartAt = true, f.Now
		}
		a, y, done := turnAnchorTailReveal(f.Now.Sub(revealStartAt))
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

func snapHasKind(items []state.TranscriptItem, kind state.TranscriptItemKind) bool {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == kind {
			return true
		}
	}
	return false
}

// visibleTranscriptListItems 在末段流式回复尚未完全显现时过滤 ItemDelivery，
// 避免交付卡提前占位或与仍在追高的正文重叠穿模。
func visibleTranscriptListItems(items []state.TranscriptItem, lastReplyRevealed bool) []state.TranscriptItem {
	if lastReplyRevealed || !snapHasKind(items, state.ItemDelivery) {
		return items
	}
	out := make([]state.TranscriptItem, 0, len(items))
	for _, it := range items {
		if it.Kind != state.ItemDelivery {
			out = append(out, it)
		}
	}
	return out
}

// shouldTrimSlackOnSettle 判断回合刚结算或交付卡刚出现时是否应清理已过期的末尾垫底 Slack，
// 同时保留读者主动收起折叠块后的静置防突坠窗口。
func shouldTrimSlackOnSettle(vp *state.TranscriptViewport, now time.Time, prev, sn transcriptSnap) bool {
	if vp == nil || vp.Slack <= 0 || sn.holding || now.Before(vp.SlackHoldUntil) {
		return false
	}
	settled := prev.tail.Running && !sn.tail.Running
	deliveryAppeared := len(prev.items) > 0 && !snapHasKind(prev.items, state.ItemDelivery) && snapHasKind(sn.items, state.ItemDelivery)
	return settled || deliveryAppeared
}

func watchTranscriptRevealSettle(
	c *ui.Context,
	vp *state.TranscriptViewport,
	listEl *ui.ListElement[state.TranscriptItem, string],
	scrollSt *ui.ScrollState,
	revealed *ui.Signal[bool],
	snapMemo *ui.Memo[transcriptSnap],
	bumpWindow func(),
	blocked func() bool,
) {
	first := true
	ui.Watch(revealed.Get, func(rev, prev bool) {
		if first {
			first = false
			return
		}
		if !rev || prev {
			return
		}
		sn := ui.Untrack(snapMemo.Get)
		if vp != nil && !sn.holding && vp.Slack > 0 && !c.Now().Before(vp.SlackHoldUntil) {
			vp.Slack = 0
			c.Post(bumpWindow)
		}
		if !blocked() && (scrollSt == nil || !scrollSt.Scrolling()) && listEl.AtEnd() && snapHasKind(sn.items, state.ItemDelivery) {
			c.Post(func() {
				if listEl.Valid() && !blocked() && listEl.AtEnd() {
					listEl.ScrollToEnd()
				}
			})
		}
	})
}
