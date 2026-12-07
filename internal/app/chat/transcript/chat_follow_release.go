// chat_follow_release.go 让正在输出的回复按「释放层 + 第一级弹簧」长高（对齐旧 Plume useFollowBottom.ts 的追赶），
// 列表跟底弹簧（updateFollowAnimation）当第二级，两级串起来把一行一行的台阶抹成连续的上移。
package transcript

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/display"
)

const (
	// followReleaseMs 对齐 Electron RELEASE_MS：快速输出与超出常规单行的积压最迟这么久放空（毫秒）。
	FollowReleaseMs = 40.0
	// followReleaseFastRate 对齐 Electron RELEASE_MIN_RATE（像素/毫秒）：高于该速率直接走快速释放公式。
	followReleaseFastRate = 0.5
	// followReleaseTailMs 是停笔收尾（!live）时的释放窗，让末尾几行与操作栏顺滑快速落定。
	followReleaseTailMs = 80.0
	// followGapMaxMs 限制慢速单次行间隔估计上限，避免长停顿把释放窗拉得过长。
	followGapMaxMs = 300.0
	// followGapResetMs 超过该静默时长再长高视作新的一阵输出，重置行间隔估计。
	followGapResetMs = 1500.0
	// followGapAlpha 是连续长高间隔的指数平滑系数。
	followGapAlpha = 0.3
	// followTail 对齐 TAIL_MS：写完以后还算输出的时长，最后几个字还在放出来、淡入。
	followTail = time.Second
	// followJumpMax：一次长高超过这么多（打开会话、一次倒进来一大篇）不追，一步到位；对齐 Electron 按视口高的门槛。
	followJumpMax = 600.0
)

// replyGrowth 是一条回复正文长高的平滑状态。natural 是内容上一帧排出来的真实高度，ramp 是交给布局的高度
// （第一级弹簧），release 是释放层已经放出来的目标。
type replyGrowth struct {
	natural  float64
	measured bool
	seenLive bool
	catching bool
	ramp     display.Spring
	release  float64
	at       time.Time
	// flow 是最近小幅长高的总量（按 followFlowTauMs 衰减），flowAt 是记下它的时刻，since 是这一阵输出开始的时刻。
	flow   float64
	flowAt time.Time
	since  time.Time
	// lastGrow 与 gap 估计连续两次长高之间的平均间隔（毫秒），让慢速逐行输出也按行间隔均匀放出缓冲。
	lastGrow time.Time
	gap      float64
	endedAt  time.Time
}

// followStiffness 对齐 Electron stiffness 里随输出速度的那一项（1/ms）：慢的时候软、快的时候硬，稳定输出时落后约 followChaseLag。
// 不带「落后越多越硬」（BOOST）那一项：一张表格、一段代码一次长出一大块时它把两级都绷到二十毫秒上下，
// 视口一帧之内从慢移跳到每帧十几像素，量到过 2→11px/帧；不带它时同一块按 60ms 的时间常数平滑起步。
// 真正大的一截（followJumpMax 以上）本来就一步到位。
func followStiffness(rate float64) float64 {
	return min(1/followTauMinMs, max(1/followTauMaxMs, 3*rate/followChaseLag))
}

// followReleaseSpeed 返回释放层此刻的放出速率（像素/毫秒）：
// 快速输出直接沿用 Electron 的 rate + buffered/40ms；停笔收尾按 80ms 窗平滑放完；
// 慢速输出时常规单行内的缓冲按实测行间隔匀速放，超出单行的代码块/表格等突增积压按 40ms 快速吃掉。
func FollowReleaseSpeed(rate, buffered, gap float64, live bool) float64 {
	if rate >= followReleaseFastRate {
		return rate + buffered/FollowReleaseMs
	}
	if !live {
		return rate + buffered/followReleaseTailMs
	}
	window := max(FollowReleaseMs, min(followGapMaxMs, gap))
	normal := min(followChaseLag, rate*window)
	excess := max(0.0, buffered-normal)
	return max(rate, min(buffered, normal)/window) + excess/FollowReleaseMs
}

// buildGrowingReply 画一条回复正文：live（还在写、或写完后 followTail 内）时布局高度按释放层和第一级弹簧追向内容的真实高度，
// 内容本身不裁——追不上的那一截画在下面的透明占位槽和视口边缘之下，和 Electron 里滚动落后时一样从视口底边升上来。
// 返回长高是否已经追平：追平之前操作栏不出来，免得压在还没让出位置的正文上。
func (a *view) buildGrowingReply(c *ui.Context, vp *state.TranscriptViewport, key string, live bool, body func() ui.Element) bool {
	wrap := ui.Column(c.Key(key)).FillWidth()
	st := ui.Local(wrap, "reply-growth", func() replyGrowth { return replyGrowth{} })
	now := c.Now()
	if live {
		st.seenLive = true
		st.endedAt = time.Time{}
	} else if st.seenLive && st.endedAt.IsZero() {
		st.endedAt = now
	}
	output := live || (st.seenLive && now.Sub(st.endedAt) < followTail)

	// 先构建正文并读取上一帧的真实布局高度，减少一帧测量滞后；外层 host 只负责测量与变化通知，不覆写正文自身回调。
	var host ui.Element
	wrap.Children(func() {
		host = ui.Column(c.Key(key + "-body")).FillWidth().Shrink(0)
		host.Children(func() {
			body().Shrink(0)
		})
	})
	if measured := float64(host.LayoutBounds().H); measured > 0 {
		if st.measured {
			st.addFlow(now, measured-st.natural)
		} else {
			// 头一次量到：已有的内容原样占位，不从 0 长起来。
			st.ramp = display.Spring{At: measured}
			st.release = measured
		}
		st.natural, st.measured = measured, true
	}

	natural := st.natural
	dt := 16.0
	if !st.at.IsZero() {
		dt = min(50, max(0, float64(now.Sub(st.at))/float64(time.Millisecond)))
	}
	st.at = now

	settled := true
	pinned := false
	pending := natural - st.ramp.At
	// 输出刚结束时若第一级上一帧仍在收尾，继续平滑追完而不硬跳；已追平的历史消息不再因窗口缩放触发追赶。
	active := output || (st.catching && pending >= 0.5 && pending <= followJumpMax)
	switch {
	case !st.measured || !active || a.ReduceMotion(c) || pending < 0 || pending > followJumpMax:
		// 头一次量到（打开会话、切回来）、不在输出、要求少动效、内容变矮或一次长了一大截：一步到位。
		st.ramp = display.Spring{At: natural}
		st.release = natural
		st.catching = false
		if !output {
			st.seenLive = false
		}
	default:
		rate := st.outputRate(now)
		omega := followStiffness(rate)
		// 无论快慢都经过释放层：慢速单行按行间隔匀速放，快速输出、突发大块和停笔收尾按短窗口跟手追平。
		// 快速与收尾分支对同一微分方程 db/dt = -(rate + b/τ) 采用解析指数积分，消除 60Hz 显式欧拉单帧抽干锯齿且保持帧率无关。
		if natural > st.release {
			buffered := natural - st.release
			var step float64
			switch {
			case rate >= followReleaseFastRate:
				step = (buffered + rate*FollowReleaseMs) * (1 - math.Exp(-dt/FollowReleaseMs))
			case !live:
				step = (buffered + rate*followReleaseTailMs) * (1 - math.Exp(-dt/followReleaseTailMs))
			default:
				step = FollowReleaseSpeed(rate, buffered, st.gap, live) * dt
			}
			st.release += min(buffered, step)
		} else {
			st.release = natural
		}
		if st.release > st.ramp.At {
			display.AdvanceSpring(&st.ramp, st.release, omega, dt)
		}
		// 临界阻尼带着速度也可能越过目标一点：布局高度不超过内容。
		if st.ramp.At > natural {
			st.ramp = display.Spring{At: natural}
		}
		if vp != nil {
			vp.FollowFlow.ChaseOmega, vp.FollowFlow.ChaseAt = omega, now
		}
		pinned = true
		if natural-st.ramp.At >= 0.5 {
			settled = false
			st.catching = true
			c.AnimationFrame()
		} else {
			st.ramp = display.Spring{At: natural}
			st.release = natural
			st.catching = false
			if !output {
				pinned = false
				st.seenLive = false
			}
		}
	}

	if pinned {
		wrap.Height(float32(st.ramp.At))
		// 输出期间持续压住布局高度，防止新行进布局当帧先撑高列表再被拉回；
		// 绘制阶段拿到当帧真实高度，若发生变化立刻请求下一帧更新 natural，避免定时轮询也避免漏帧。
		expected := st.natural
		services := c.Services()
		host.DrawOver(func(_ *ui.Painter, r ui.Rect) {
			if r.H > 0 && math.Abs(float64(r.H)-expected) >= 0.5 {
				services.Invalidate()
			}
		})
	} else if output && !st.measured {
		// 内容还没排过：要一帧量到它。
		c.AnimationFrame()
	}
	return settled
}

// addFlow 记下一次长高：一屏以内的小幅长高才算输出（对齐 CHASE_MAX），计进输出速度与行间隔估计。
func (st *replyGrowth) addFlow(now time.Time, grew float64) {
	kept := 0.0
	if !st.flowAt.IsZero() {
		kept = st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs)
	}
	added := 0.0
	if grew >= 1 && grew <= followChaseMax {
		added = grew
	}
	if added > 0 {
		if kept < 1 {
			st.since = now
			st.gap = 0
			st.lastGrow = time.Time{}
		}
		if !st.lastGrow.IsZero() {
			iv := float64(now.Sub(st.lastGrow)) / float64(time.Millisecond)
			if iv > followGapResetMs {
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

// outputRate 对齐 Electron outputRate（像素/毫秒）：一阵输出刚开始时按它实际跑了多久归一，最少按 150ms 算。
func (st *replyGrowth) outputRate(now time.Time) float64 {
	if st.flowAt.IsZero() {
		return 0
	}
	elapsed := max(150, float64(now.Sub(st.since))/float64(time.Millisecond))
	window := followFlowTauMs * (1 - math.Exp(-elapsed/followFlowTauMs))
	return st.flow * math.Exp(-float64(now.Sub(st.flowAt))/float64(time.Millisecond)/followFlowTauMs) / window
}

// markIndentedRoundTools 标记本轮紧跟在思考行下方且位于正式回复前的工具胶囊向右缩进对齐文字起点（对齐 Arc 参考图）。
func markIndentedRoundTools(items []state.TranscriptItem, start int) {
	seenThought, seenReply := false, false
	for idx := start; idx < len(items); idx++ {
		switch items[idx].Kind {
		case state.ItemThinking:
			if !seenReply {
				seenThought = true
			}
		case state.ItemReply:
			seenReply = true
		case state.ItemToolGroup:
			if seenThought && !seenReply {
				items[idx].ToolIndented = true
			}
		}
	}
}

// promoteRunningTailAboveRoundTools 在本轮仍在运行、尚未吐出正文且无思考行但已有工具胶囊时，
// 将带模型 Logo 的运行状态行置顶到首组工具胶囊正上方并缩进工具胶囊，避免思考运行行掉在工具胶囊下方。
func promoteRunningTailAboveRoundTools(items []state.TranscriptItem, lastTurn []*state.ChatMessage, lastReply *state.ChatMessage) ([]state.TranscriptItem, bool) {
	roundStart := 0
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == state.ItemUser && (items[i].Msg == nil || !items[i].Msg.Steered) {
			roundStart = i + 1
			break
		}
	}
	firstTool := -1
	for i := roundStart; i < len(items); i++ {
		switch items[i].Kind {
		case state.ItemThinking, state.ItemReply:
			return nil, false
		case state.ItemToolGroup:
			if firstTool < 0 {
				firstTool = i
			}
		}
	}
	if firstTool < 0 {
		return nil, false
	}
	tail := state.TranscriptItem{
		Kind: state.ItemTail, Key: "transcript-tail", TopGap: items[firstTool].TopGap,
		Turn: items[firstTool].Turn, RoundIdx: items[firstTool].RoundIdx,
		TurnMessages: lastTurn, LastReplyMsg: lastReply, SessionActive: true,
	}
	out := make([]state.TranscriptItem, 0, len(items)+1)
	out = append(out, items[:firstTool]...)
	out = append(out, tail)
	for i := firstTool; i < len(items); i++ {
		it := items[i]
		if i == firstTool {
			it.TopGap = 6
		}
		if it.Kind == state.ItemToolGroup {
			it.ToolIndented = true
			if i == len(items)-1 {
				it.SessionActive = true
			}
		}
		out = append(out, it)
	}
	return out, true
}

// firstVisibleTranscriptRound 从列表首个可见下标起查找第一条属于具体回合的 RoundIdx；
// 若命中末尾非回合项（如 ItemShowLater/ItemTail/ItemSlack），则向前找最近的回合，全部缺失返回 -1。
func firstVisibleTranscriptRound(items []state.TranscriptItem, firstVis int) int {
	if len(items) == 0 {
		return -1
	}
	if firstVis < 0 {
		firstVis = 0
	}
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

// applyTranscriptWindowPendingScroll 在构建虚拟列表前消费跨窗跳转与展开锚定的待定位请求。
func applyTranscriptWindowPendingScroll(vp *state.TranscriptViewport, items []state.TranscriptItem) {
	if vp == nil {
		return
	}
	if vp.PendingJumpMsgID != 0 {
		targetID := vp.PendingJumpMsgID
		vp.PendingJumpMsgID = 0
		for idx, it := range items {
			if it.Kind == state.ItemUser && it.Msg != nil && it.Msg.Id == targetID {
				vp.PendingAnchorKey = ""
				vp.Returning = false
				vp.ListState.HoldPlace()
				vp.ListState.ScrollTo(idx, ui.Start)
				return
			}
		}
	}
	if vp.PendingAnchorKey != "" {
		targetKey := vp.PendingAnchorKey
		vp.PendingAnchorKey = ""
		for idx, it := range items {
			if it.Key == targetKey {
				vp.ListState.HoldPlace()
				vp.ListState.ScrollTo(idx, ui.Start)
				return
			}
		}
	}
}

// syncTranscriptWindowTrim 在用户离底超过一屏后再滚回底部时，自动收回视口上方多余的已展开旧回合。
func syncTranscriptWindowTrim(c *ui.Context, vp *state.TranscriptViewport, items []state.TranscriptItem, startRound, endRound, totalRounds int, roundWeights []int, viewH, distanceToBottom float32, holding bool) {
	if vp == nil {
		return
	}
	hasLater := endRound < totalRounds
	atBottom := !hasLater && (vp.ListState.AtEnd() || distanceToBottom <= 2)
	if hasLater || (!vp.ListState.AtEnd() && viewH > 0 && distanceToBottom > viewH) {
		vp.WindowLeftBottom = true
	}
	if !vp.WindowLeftBottom || !atBottom || holding || vp.Returning || vp.ScrollState.Scrolling() {
		return
	}
	minTurns := kit.DefaultTranscriptWindowTurns
	if len(roundWeights) > 0 {
		minTurns = kit.DefaultWindowSizeForWeights(roundWeights)
	}
	if endRound-startRound <= minTurns {
		vp.WindowLeftBottom = false
		return
	}
	firstVis, _ := vp.ListState.Visible()
	visRound := firstVisibleTranscriptRound(items, firstVis)
	if visRound < 0 || visRound <= startRound+1 {
		return
	}
	safeStart := max(startRound, visRound-1)
	keepCount := max(minTurns, totalRounds-safeStart)
	if keepCount < endRound-startRound {
		vp.Window.KeepLastWithMin(keepCount, minTurns)
		vp.WindowLeftBottom = false
		if c != nil {
			c.AnimationFrame()
		}
	}
}
