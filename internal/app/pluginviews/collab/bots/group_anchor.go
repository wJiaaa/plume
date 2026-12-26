// group_anchor.go 维护群聊活跃回合最小高锚定（groupTurnAnchor）、虚拟列表行分发与跟底监听、离屏流式行释放，
// 以及跨包测试查询入口 GroupTimelineScroll。
package bots

import (
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

const (
	// timelineRowAnchorBit 标记群聊虚拟列表末尾的活跃回合聚合行（避免与正整数段 ID 冲突）。
	timelineRowAnchorBit uint64 = 1 << 63
	timelineRowEmpty     uint64 = ^uint64(0)
	timelineRowQueued    uint64 = ^uint64(0) - 1

	liveInsertPending uint8 = 1
	liveInsertShown   uint8 = 2
)

// groupTurnAnchor 管理群聊发送与编辑重发后的活跃回合最小高锚定、220ms 滑到位、中断冻结及并发插话从零长出。
type groupTurnAnchor struct {
	minHeight        *ui.Signal[float32]
	seqSig           *ui.Signal[int64]
	seq              int64
	lastTriggeredSeq int64
	arrivedSeq       int64
	gliding          bool
	pending          bool
	frozen           bool
	fromEdit         bool
	skipDelay        bool
	glideEndAt       time.Time
	glideGoal        float32
	liveInserts      map[int64]uint8

	turnSegID    uint64
	turnRowH     float32
	turnContentH float32
	isTurnLive   func() bool

	listEl *ui.ListElement[uint64, uint64]
	scroll *ui.ScrollState
	follow *ui.Signal[bool]
	ctx    *ui.Context
}

func (c *groupConv) ensureAnchor() *groupTurnAnchor {
	if c.anchor == nil {
		c.anchor = &groupTurnAnchor{
			minHeight: ui.NewSignal(float32(0)),
			seqSig:    ui.NewSignal(int64(0)),
			glideGoal: -1,
		}
	}
	return c.anchor
}

func (a *groupTurnAnchor) bind(
	ctx *ui.Context,
	listEl *ui.ListElement[uint64, uint64],
	scroll *ui.ScrollState,
	follow *ui.Signal[bool],
	isTurnLive func() bool,
) {
	a.ctx = ctx
	a.listEl = listEl
	a.scroll = scroll
	a.follow = follow
	a.isTurnLive = isTurnLive
}

func (a *groupTurnAnchor) unbind(listEl *ui.ListElement[uint64, uint64]) {
	if a.listEl != listEl {
		return
	}
	a.ctx = nil
	a.listEl = nil
	a.scroll = nil
	a.follow = nil
	a.isTurnLive = nil
	// 离开群聊即收掉旧锚定留白（含回复中途切走）；clear 会保留 lastTriggeredSeq 与 arrivedSeq，避免切回重滑或重放弹出。
	a.clear()
}

func (a *groupTurnAnchor) setSeq(seq int64) {
	a.seq = seq
	if a.seqSig != nil && a.seqSig.Peek() != seq {
		a.seqSig.Set(seq)
	}
}

func (a *groupTurnAnchor) isGlidingOrPending() bool { return a.gliding || a.pending }

func (a *groupTurnAnchor) markLiveInsert(seq int64) {
	if seq <= 0 || seq == a.lastTriggeredSeq {
		return
	}
	a.lastTriggeredSeq = seq
	// 滑行期插入第 2 条时立刻放行第 1 条气泡显形，避免下方第 2 条先亮、上方第 1 条仍隐身。
	a.skipDelay = true
	if a.liveInserts == nil {
		a.liveInserts = map[int64]uint8{}
	}
	if a.liveInserts[seq] == 0 {
		a.liveInserts[seq] = liveInsertPending
	}
}

func (a *groupTurnAnchor) isLiveInsert(seq int64) bool {
	return a.liveInserts != nil && a.liveInserts[seq] != 0
}

// consumeLiveInsertReveal 仅在并发插话首次挂载时返回 true，防止虚拟列表滚出视口再滚回时重播入场展开动画。
func (a *groupTurnAnchor) consumeLiveInsertReveal(seq int64) bool {
	if a.liveInserts == nil || a.liveInserts[seq] != liveInsertPending {
		return false
	}
	a.liveInserts[seq] = liveInsertShown
	return true
}

func (a *groupTurnAnchor) clear() {
	a.setSeq(0)
	a.pending, a.gliding = false, false
	a.frozen, a.fromEdit = false, false
	a.skipDelay, a.glideGoal = false, -1
	a.turnSegID, a.turnRowH, a.turnContentH = 0, 0, 0
	if a.minHeight.Peek() != 0 {
		a.minHeight.Set(0)
	}
}

func (a *groupTurnAnchor) freezeByUser() {
	if a.listEl != nil && a.listEl.Valid() {
		a.listEl.HoldPlace()
	}
	if a.follow != nil && a.follow.Peek() {
		a.follow.Set(false)
	}
	if a.pending || a.gliding || (a.seq > 0 && !a.frozen) {
		a.pending, a.gliding, a.frozen = false, false, true
	}
}

func (a *groupTurnAnchor) onUserScroll(dy float32) {
	if a.gliding || a.pending || dy < 0 {
		a.freezeByUser()
	}
}

// startForMessage 在发新消息或编辑重发时为活跃回合设置最小高并启动 220ms EasePlumeOut 滑行；
// 上方无历史或视口尚未溢出时不撑出假滚动条，离底超 1.5 屏或减少动效时直达终点。
func (a *groupTurnAnchor) startForMessage(seq int64, hasPrevVisible, fromEdit, reduced bool) {
	if seq <= 0 || seq == a.lastTriggeredSeq {
		return
	}
	a.lastTriggeredSeq = seq
	if !hasPrevVisible || a.listEl == nil || !a.listEl.Valid() || a.scroll == nil {
		a.clear()
		if a.follow != nil {
			a.follow.Set(true)
		}
		return
	}
	viewH := a.viewH()
	targetSpace := layout.ComputeTurnAnchorTargetSpace(viewH, composerGap)
	if targetSpace <= 0.5 {
		a.clear()
		if a.follow != nil {
			a.follow.Set(true)
		}
		return
	}
	oldMaxY := ui.Untrack(a.scroll.MaxY)
	// 发送前整段对话尚未填满视口时不再追加最小高，避免短群第 2 句撑出假溢出把首句顶跑。
	if oldMaxY <= 0.5 {
		a.clear()
		if a.follow != nil {
			a.follow.Set(true)
		}
		return
	}
	oldY := ui.Untrack(a.scroll.Y)
	oldDist := max(0, oldMaxY-oldY)
	farAway := viewH > 0 && oldDist > viewH*layout.TurnAnchorFarAwayMultiplier
	instant := reduced || farAway

	a.setSeq(seq)
	a.fromEdit = fromEdit
	a.frozen = false
	if fromEdit && seq > a.arrivedSeq {
		a.arrivedSeq = seq
	}
	a.skipDelay = fromEdit || instant
	a.glideGoal = -1
	a.turnSegID, a.turnRowH, a.turnContentH = 0, 0, 0
	a.minHeight.Set(targetSpace)
	if a.follow != nil {
		a.follow.Set(true)
	}
	a.listEl.HoldPlace()
	if instant {
		a.pending, a.gliding = false, false
		a.listEl.ScrollToEnd()
		return
	}
	a.pending = false
	a.gliding = true
	now := time.Now()
	if a.ctx != nil {
		now = a.ctx.Now()
	}
	a.glideEndAt = now.Add(layout.TurnAnchorGlideDuration)
	a.scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: layout.TurnAnchorGlideDuration,
		Ease:     theme.EasePlumeOut,
	})
}

func (a *groupTurnAnchor) bindTurnMetrics(segID uint64) {
	a.turnSegID = segID
	a.turnRowH, a.turnContentH = 0, 0
}

func (a *groupTurnAnchor) unbindTurnMetrics(segID uint64) {
	if a.turnSegID == segID {
		a.turnSegID = 0
		a.turnRowH, a.turnContentH = 0, 0
	}
}

func (a *groupTurnAnchor) setTurnRowH(segID uint64, h float32) {
	if a.turnSegID == segID {
		a.turnRowH = h
	}
}

func (a *groupTurnAnchor) setTurnContentH(segID uint64, h float32) {
	if a.turnSegID == segID {
		a.turnContentH = h
	}
}

func (a *groupTurnAnchor) viewH() float32 {
	if a.listEl == nil || !a.listEl.Valid() {
		return 0
	}
	return a.listEl.Bounds().H
}

// columnWidth 返回群聊正文列可用宽度（与虚拟列表行的水平内边距与最大宽约束一致），供原地编辑框测宽复用。
func (a *groupTurnAnchor) columnWidth() float32 {
	if a.listEl == nil || !a.listEl.Valid() {
		return 0
	}
	w := a.listEl.Bounds().W - 2*theme.Space24
	if w <= 0 {
		return 0
	}
	return min(w, timelineMaxWidth)
}

// retargetMinHeight 按当前列表视口高度重算活跃回合最小高；非滑行期若活跃回合内容已填满目标空间则收掉留白并恢复跟随。
func (a *groupTurnAnchor) retargetMinHeight(curMin float32, live bool) (float32, bool) {
	viewH := a.viewH()
	if viewH <= 0.5 {
		return curMin, false
	}
	targetSpace := layout.ComputeTurnAnchorTargetSpace(viewH, composerGap)
	if targetSpace <= 0.5 || (!a.gliding && a.turnContentH >= targetSpace-0.5) {
		if !a.gliding {
			if !live {
				a.clear()
			} else if curMin != 0 {
				a.minHeight.Set(0)
			}
			if a.follow != nil && !a.follow.Peek() {
				a.follow.Set(true)
			}
			return 0, true
		}
		return curMin, false
	}
	if math.Abs(float64(targetSpace-curMin)) > 0.5 {
		a.minHeight.Set(targetSpace)
		return targetSpace, false
	}
	return curMin, false
}

// syncGlide 跟随视口高度/maxY 变化重设终点，滑行结束后恢复 FollowEnd，并在冻结上滚与活跃回合填满时回收最小高。
func (a *groupTurnAnchor) syncGlide(now time.Time) {
	if a.seq <= 0 || a.listEl == nil || !a.listEl.Valid() || a.scroll == nil {
		return
	}
	curY, curMax := ui.Untrack(a.scroll.Y), ui.Untrack(a.scroll.MaxY)
	// Target 在布局尚未应用 ScrollTo 时即返回 true，防止首帧布局测量误把刚启动的滑行判停。
	targetActive := ui.Untrack(func() bool {
		_, _, ok := a.scroll.Target()
		return ok
	})
	scrolling := ui.Untrack(a.scroll.Scrolling) || targetActive
	live := a.isTurnLive != nil && ui.Untrack(a.isTurnLive)
	curMin := a.minHeight.Peek()

	if a.gliding {
		curMin, _ = a.retargetMinHeight(curMin, live)
		if !scrolling {
			dist := curMax - curY
			atEnd := ui.Untrack(a.listEl.AtEnd)
			if !now.Before(a.glideEndAt) || atEnd || dist <= 1 {
				a.gliding = false
				if !a.frozen && (dist > 1 || !atEnd) {
					a.listEl.ScrollToEnd()
				}
				if !a.frozen && curMin > 0.5 {
					a.retargetMinHeight(curMin, live)
				}
			}
			return
		}
		if a.glideGoal < 0 {
			a.glideGoal = curMax
			return
		}
		if math.Abs(float64(curMax-a.glideGoal)) > float64(layout.TurnAnchorRetargetDelta) {
			if rem := a.glideEndAt.Sub(now); rem > 16*time.Millisecond {
				a.glideGoal = curMax
				a.scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: rem, Ease: theme.EasePlumeOut})
			}
		}
		return
	}

	if a.frozen {
		if curMin <= 0.5 {
			if !live {
				a.clear()
			}
		} else if curMax > 0.5 {
			rowH := a.turnRowH
			if rowH <= 0.5 {
				rowH = curMin
			}
			visibleH := max(0, rowH-max(0, curMax-curY))
			nextMin := min(curMin, visibleH)
			if nextMin <= 0.5 || (a.turnContentH > 0.5 && nextMin <= a.turnContentH+0.5) {
				if !live {
					a.clear()
				} else {
					a.minHeight.Set(0)
				}
			} else if math.Abs(float64(nextMin-curMin)) > 0.5 {
				a.minHeight.Set(nextMin)
			}
		}
		return
	}
	if curMin > 0.5 {
		if _, cleared := a.retargetMinHeight(curMin, live); cleared {
			return
		}
	} else if !live {
		a.clear()
	}
}

func (c *groupConv) anchorSegIndex(segs []timelineSeg, anchorSeq int64) int {
	for i := len(segs) - 1; i >= 0; i-- {
		if e, ok := c.rowEntryByID(segs[i].id); ok && e.hasMsg && e.msg.Author == authorUser && e.msg.Seq == anchorSeq {
			return i
		}
	}
	return -1
}

// timelineListIDs 返回供原生虚拟 ui.List 消费的稳定段 ID 切片：历史段独立虚拟化，仅当前活跃回合聚合成末尾锚定行。
func (t *timeline) timelineListIDs(anc *groupTurnAnchor, mergeQueued func() string) []uint64 {
	c := t.c
	_ = c.rev.Get()
	segs := c.timelineSegs()
	if len(segs) == 0 {
		if c.loaded && len(c.msgs) == 0 {
			return []uint64{timelineRowEmpty}
		}
		return nil
	}
	if anchorSeq := anc.seqSig.Get(); anchorSeq > 0 {
		if anchorIdx := c.anchorSegIndex(segs, anchorSeq); anchorIdx > 0 {
			out := make([]uint64, anchorIdx+1)
			for i := range anchorIdx {
				out[i] = segs[i].id
			}
			out[anchorIdx] = segs[anchorIdx].id | timelineRowAnchorBit
			return out
		}
	}
	hasQueued := mergeQueued() != ""
	out := make([]uint64, len(segs), len(segs)+1)
	for i, sg := range segs {
		out[i] = sg.id
	}
	if hasQueued {
		out = append(out, timelineRowQueued)
	}
	return out
}

func (t *timeline) buildRowFrame(children func()) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, theme.Space24)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth)).Children(children)
	})
}

func (t *timeline) buildVirtualRow(id uint64, anc *groupTurnAnchor, mergeQueued func() string) {
	switch {
	case id == timelineRowEmpty:
		t.buildRowFrame(t.buildEmpty)
	case id == timelineRowQueued:
		t.buildRowFrame(func() { t.buildQueued(mergeQueued) })
	case id&timelineRowAnchorBit != 0:
		t.buildAnchoredTurn(id&^timelineRowAnchorBit, anc, mergeQueued)
	default:
		t.buildRowFrame(func() { t.buildTimelineSegByID(id) })
	}
}

// buildAnchoredTurn 仅对当前活跃回合保留单一最小高度聚合容器，避免历史消息流退出虚拟化。
func (t *timeline) buildAnchoredTurn(anchorSegID uint64, anc *groupTurnAnchor, mergeQueued func() string) {
	c := t.c
	anc.bindTurnMetrics(anchorSegID)
	ui.OnCleanup(func() { anc.unbindTurnMetrics(anchorSegID) })
	turnIDs := ui.NewMemoFunc(func() []uint64 {
		_ = c.rev.Get()
		anchorSeq := anc.seqSig.Get()
		if anchorSeq <= 0 {
			return nil
		}
		// 仅在锚定仍属于本段时透出子段，防止切到下一轮锚定时将要卸载的旧容器幽灵挂载新气泡。
		if e, ok := c.rowEntryByID(anchorSegID); !ok || !e.hasMsg || e.msg.Seq != anchorSeq {
			return nil
		}
		segs := c.timelineSegs()
		_, idx, ok := c.segByID(anchorSegID)
		if !ok {
			return nil
		}
		out := make([]uint64, len(segs)-idx)
		for i, sg := range segs[idx:] {
			out[i] = sg.id
		}
		return out
	}, slices.Equal)
	t.buildRowFrame(func() {
		outer := ui.Column().Key("bots-tl-anchor-"+c.gid).Style(
			s.Width(s.Fill),
			s.MinHeight(func() s.Length { return s.Px(anc.minHeight.Get()) }),
		)
		outerSz := outer.Size()
		firstOuter := true
		ui.Watch(func() float32 { return outerSz.Get().Height }, func(h, _ float32) {
			if firstOuter {
				firstOuter = false
				return
			}
			anc.setTurnRowH(anchorSegID, h)
		})
		outer.Children(func() {
			inner := ui.Column().Key("bots-tl-turn-" + c.gid).Style(s.Width(s.Fill))
			innerSz := inner.Size()
			firstInner := true
			ui.Watch(func() float32 { return innerSz.Get().Height }, func(h, _ float32) {
				if firstInner {
					firstInner = false
					return
				}
				anc.setTurnContentH(anchorSegID, h)
				if ctx := ui.Current(); ctx != nil {
					anc.syncGlide(ctx.Now())
				}
			})
			inner.Children(func() {
				ui.For(turnIDs, func(id uint64) uint64 { return id }, t.buildTimelineSegByID)
				ui.Show(func() bool { return mergeQueued() != "" }, func() { t.buildQueued(mergeQueued) })
			})
		})
	})
}

// watchFollow 维护底部跟随状态、锚定滑行同步与未读提示点；
// 平时同一帧贴底由原生虚拟 ui.List.FollowEnd 完成，发消息与编辑重发由 groupTurnAnchor 接管 HoldPlace 与 220ms 滑行。
func (t *timeline) watchFollow(seqs *ui.Memo[[]int64], anc *groupTurnAnchor) {
	st, c := t.scroll, t.c
	ui.Watch(func() [3]float32 {
		b := float32(0)
		if st.Scrolling() {
			b = 1
		}
		return [3]float32{st.Y(), st.MaxY(), b}
	}, func(cur, _ [3]float32) {
		if ctx := ui.Current(); ctx != nil {
			anc.syncGlide(ctx.Now())
		}
		atEnd := cur[0] >= cur[1]-followSlack
		if t.returning {
			if !atEnd && cur[2] != 0 {
				return
			}
			t.returning = false
		}
		if !anc.frozen && !anc.gliding && t.follow.Peek() != atEnd {
			t.follow.Set(atEnd)
		}
		if atEnd {
			t.unread.Set(false)
		}
	})
	ui.Watch(func() int { return len(seqs.Get()) }, func(n, prev int) {
		if n <= prev || n == 0 {
			return
		}
		if m, ok := c.message(seqs.Peek()[n-1]); ok && m.Author == authorUser {
			return
		}
		if !t.follow.Peek() {
			t.unread.Set(true)
		}
	})
}

// releaseUnmountedItems 在流式段因上翻离开底部或卸载离屏时放行 settled/heightSettled，
// 避免停表旧段占住 activeSpeakerID 阻塞后续成员；已落库项同步转静态防止重挂重放。
func (c *groupConv) releaseUnmountedItems(items []uint64) {
	released := false
	for _, id := range items {
		e, ok := c.rowEntryByID(id)
		if !ok || !e.liveAtMount || e.mountCount > 0 {
			continue
		}
		changed := false
		if e.settled != nil && !e.settled.Peek() {
			e.settled.Set(true)
			changed = true
		}
		if e.heightSettled != nil && !e.heightSettled.Peek() {
			e.heightSettled.Set(true)
			changed = true
		}
		if !e.displayStarted {
			e.displayStarted = true
			changed = true
		}
		if e.hasMsg && e.doneInDisplay() {
			e.liveAtMount = false
			changed = true
		}
		if changed {
			released = true
		}
	}
	if released {
		c.invalidateSegs()
	}
}

// releaseDetachedLiveItems 在群聊时间线整体卸载后释放遗留流式段状态，避免切回上滚残显「回复中」。
func (c *groupConv) releaseDetachedLiveItems() {
	if c.rows == nil || (c.anchor != nil && c.anchor.listEl != nil) {
		return
	}
	ids := make([]uint64, 0, len(c.rows.entries))
	for id, e := range c.rows.entries {
		if e.liveAtMount {
			ids = append(ids, id)
		}
	}
	c.releaseUnmountedItems(ids)
}

// demoteDoneLiveSeg 将段内已完成展示的已落库项转为静态渲染态，避免虚拟列表重挂时重入流式节拍器。
func (c *groupConv) demoteDoneLiveSeg(segID uint64) {
	sg, _, ok := c.segByID(segID)
	if !ok {
		return
	}
	for _, id := range sg.items {
		if e, exists := c.rowEntryByID(id); exists && e.liveAtMount && e.hasMsg && e.doneInDisplay() {
			e.liveAtMount = false
		}
	}
}

// GroupTimelineScroll 须在 MyGo UI 主线程调用：返回指定群组当前已挂载虚拟时间线的滚动状态（未挂载返回 nil）。
func GroupTimelineScroll(gid string) *ui.ScrollState {
	id := strings.TrimSpace(gid)
	if id == "" {
		return nil
	}
	for _, ws := range botsWorkspaces {
		if c := ws.convs[id]; c != nil && c.anchor != nil && c.anchor.scroll != nil {
			return c.anchor.scroll
		}
	}
	return nil
}
