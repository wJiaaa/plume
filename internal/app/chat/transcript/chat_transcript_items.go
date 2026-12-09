// chat_transcript_items.go 将原始会话消息编排为扁平化的对话流渲染项（消息、思考块、工具组与日期分割线）。
package transcript

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
)

type transcriptBuildOpts struct {
	Running, ShowThinking, HasStopTail, BlockingBg, HasIncompleteTodos, HideIncompleteTodos, StripFollowup bool
	ReplyTransform                                                                                         func(string) string
	WinStart, WinEnd                                                                                       int
	RoundWeights                                                                                           []int
}

func buildTranscriptItemsForViewEx(view *state.SessionView, opts transcriptBuildOpts) []state.TranscriptItem {
	if view == nil {
		return nil
	}
	opts.HasStopTail = view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != "done"
	opts.HasIncompleteTodos = !opts.Running && !opts.HideIncompleteTodos && cards.CountIncompleteTodos(view) > 0
	return buildTranscriptItemsInternal(view.Messages, view.CompactionRuns, opts)
}

func buildTranscriptItemsInternal(messages []*state.ChatMessage, compactionRuns []session.CompactionRun, opts transcriptBuildOpts) []state.TranscriptItem {
	windowed := opts.WinEnd >= 0
	totalRounds := len(opts.RoundWeights)
	if windowed && totalRounds == 0 {
		totalRounds = countTranscriptRounds(messages)
	}
	jobDescs := cards.CollectJobDescriptions(messages)
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if isHumanUserMsg(messages[i]) {
			lastUserIdx = i
			break
		}
	}

	var items []state.TranscriptItem
	if windowed && opts.WinStart > 0 {
		step := kit.EarlierStepForWeights(opts.RoundWeights, opts.WinStart)
		if step <= 0 {
			step = min(opts.WinStart, kit.DefaultTranscriptWindowTurns)
		}
		items = append(items, state.TranscriptItem{
			Kind: state.ItemShowEarlier, Key: fmt.Sprintf("transcript-show-earlier-%d", opts.WinStart),
			Turn: -1, RoundIdx: -1, WindowHiddenCount: opts.WinStart, WindowStepCount: step,
		})
	}
	var prevMsgTime time.Time

	emitAssistantSeg := func(
		seg []*state.ChatMessage,
		isTailSeg bool,
		turn, userSeq int,
		isLastRound bool,
		stats *state.TurnFooterStats,
		footerTarget *state.ChatMessage,
		trailer bool,
	) {
		if len(seg) == 0 {
			return
		}
		gapBefore := func(gap float32) float32 {
			if len(items) == 0 {
				return 0
			}
			return gap
		}

		// 在本轮内收集连续工作流成员（工具调用 + 穿插思考），对齐 turn-blocks.ts joins()。
		var pendingMembers []state.ToolGroupMember
		var pendingCat, pendingKey string
		flushTools := func() {
			if len(pendingMembers) == 0 {
				return
			}
			merged := cards.MergeConsecutiveBashOutputs(pendingMembers, jobDescs)
			items = append(items, state.TranscriptItem{Kind: state.ItemToolGroup, Key: "tgrp-" + pendingKey, TopGap: gapBefore(10), Turn: turn, GroupKey: pendingKey, GroupMembers: merged})
			pendingMembers, pendingCat, pendingKey = nil, "", ""
		}
		// 前面还没有活时想过的推理：等下一次调用来开一段；等不到（接着说了话、这一轮到头了）就各自一行。
		var thoughts []*state.ChatMessage
		settleThoughts := func() {
			for _, tm := range thoughts {
				items = append(items, state.TranscriptItem{
					Kind:         state.ItemThinking,
					Key:          fmt.Sprintf("think-%d", tm.Id),
					TopGap:       gapBefore(10),
					Turn:         turn,
					Msg:          tm,
					ThinkingLive: thinkingStillWriting(tm),
				})
			}
			thoughts = nil
		}

		appendToolCalls := func(msgID int, calls []*state.ToolCallEntry) {
			for idx, tc := range calls {
				if chattools.IsUnclassifiedPendingTool(tc) {
					continue
				}
				cat := chattools.ToolCategory(tc)
				if len(pendingMembers) > 0 && pendingCat != cat && !(chattools.ToolCategoryMerges(pendingCat) && chattools.ToolCategoryMerges(cat)) {
					flushTools()
				}
				if len(pendingMembers) == 0 {
					// 对齐 Arc AI Chat：工具调用之前的思考行始终独立呈现在顶部（带 Plume 品牌微动效 Logo），
					// 工具胶囊 Pill 紧随其下，不再被合并吞进工具折叠标题里。
					settleThoughts()
					pendingCat = cat
					if tc.Id != "" {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.Id, idx)
					} else {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.Name, idx)
					}
				} else if chattools.ToolCategoryMerges(cat) {
					pendingCat = cat
				}
				pendingMembers = append(pendingMembers, state.ToolGroupMember{Call: tc})
			}
		}

		for i := 0; i < len(seg); i++ {
			m := seg[i]
			if cards.IsBackgroundCommandDelivery(m) {
				bgBatch := []*state.ChatMessage{m}
				for i+1 < len(seg) && cards.IsBackgroundCommandDelivery(seg[i+1]) {
					i++
					bgBatch = append(bgBatch, seg[i])
				}
				if bgCall := cards.BuildBackgroundDeliveryToolCall(bgBatch); bgCall != nil {
					appendToolCalls(bgBatch[0].Id, []*state.ToolCallEntry{bgCall})
				}
				continue
			}
			isNewest := isTailSeg && i == len(seg)-1
			hasText := strings.TrimSpace(m.Text) != ""

			if hasVisibleRetryRows(m) {
				settleThoughts()
				flushTools()
				items = append(items, state.TranscriptItem{
					Kind: state.ItemRetry, Key: fmt.Sprintf("retry-%d", m.Id), TopGap: gapBefore(8), Turn: turn, Msg: m,
				})
			}
			if opts.ShowThinking && m.Thinking != "" {
				if len(pendingMembers) > 0 {
					pendingMembers = append(pendingMembers, state.ToolGroupMember{ThinkingMsg: m, ThinkingLive: thinkingStillWriting(m)})
				} else {
					thoughts = append(thoughts, m)
				}
			}
			if hasText {
				settleThoughts()
				flushTools()
				var itemStats *state.TurnFooterStats
				isFooter := m == footerTarget
				if isFooter {
					itemStats = stats
				}
				items = appendReplyTranscriptItems(items, m, replyItemOpts{
					TopGap: gapBefore(12), Turn: turn, UserSeq: userSeq, IsLastRound: isLastRound,
					ShowActions: isFooter && !trailer, IsTurnTail: isNewest,
					StripFollowup: opts.StripFollowup, ReplyTransform: opts.ReplyTransform, Stats: itemStats,
				})
			}
			if len(m.ToolCalls) > 0 {
				appendToolCalls(m.Id, m.ToolCalls)
			}
		}
		settleThoughts()
		flushTools()
	}

	// 按非插话的用户消息切分完整回合；Steered 插话留在当前回合内不递增 turn、不切碎回合统计与唯一页脚。
	// 同时在相邻已完成助手回复切换模型时插入 ModelSwitchRow，并按 AfterSeq 挂载 CompactionRow。
	emittedRun := make([]bool, len(compactionRuns))
	hasPendingRunBefore := func(maxSeq int) bool {
		if maxSeq < 0 {
			return false
		}
		for rIdx := range compactionRuns {
			if !emittedRun[rIdx] && compactionRuns[rIdx].AfterSeq >= 0 && compactionRuns[rIdx].AfterSeq <= maxSeq {
				return true
			}
		}
		return false
	}
	emitRunsUpTo := func(maxSeq int) {
		for rIdx := range compactionRuns {
			if emittedRun[rIdx] {
				continue
			}
			run := compactionRuns[rIdx]
			if run.AfterSeq >= 0 && run.AfterSeq <= maxSeq {
				emittedRun[rIdx] = true
				cp := run
				items = append(items, state.TranscriptItem{
					Kind:       state.ItemCompaction,
					Key:        "cmp-" + cp.ID,
					TopGap:     12,
					Compaction: &cp,
				})
			}
		}
	}
	lastCompletedModel := ""
	turn := 0
	roundIdx := 0
	for roundStart := 0; roundStart < len(messages); roundIdx++ {
		roundEnd := roundStart + 1
		for roundEnd < len(messages) && !isRegularUserMsg(messages[roundEnd]) {
			roundEnd++
		}
		roundUserSeq := -1
		if isRegularUserMsg(messages[roundStart]) {
			turn++
			if messages[roundStart].Seq >= 0 {
				roundUserSeq = messages[roundStart].Seq
			} else {
				roundUserSeq = messages[roundStart].Id
			}
		}
		if windowed && roundIdx < opts.WinStart {
			skipTranscriptRound(messages[roundStart:roundEnd], compactionRuns, emittedRun, &prevMsgTime, &lastCompletedModel)
			roundStart = roundEnd
			continue
		}
		if windowed && roundIdx >= opts.WinEnd {
			break
		}
		roundItemsStart := len(items)
		var roundAssts []*state.ChatMessage
		for k := roundStart; k < roundEnd; k++ {
			if !messages[k].Mine {
				roundAssts = append(roundAssts, messages[k])
			}
		}
		roundStats := computeTurnStats(roundAssts)
		isLastRound := roundEnd == len(messages)
		footerTarget, roundTrailer := planRoundFooter(roundAssts, opts.Running, isLastRound)
		deferredRoundSeq := -1
		for k := roundStart; k < roundEnd; {
			m := messages[k]
			if m.Mine && !cards.IsBackgroundCommandDelivery(m) {
				// 先挂载落在隐藏 tool_result 等前序 seq 上的压缩行；若本条是在途新消息（Seq < 0），先发射全部历史已落盘压缩行防掉底闪跳。
				if m.Seq < 0 {
					emitRunsUpTo(math.MaxInt)
				} else if m.Seq > 0 {
					emitRunsUpTo(m.Seq - 1)
				}
				showTime := !m.Steered && m.Delivery == nil && m.Peer == nil && !m.CreatedAt.IsZero() && (prevMsgTime.IsZero() ||
					m.CreatedAt.Sub(prevMsgTime) >= timeSeparatorPause ||
					!kit.SameCalendarDay(prevMsgTime, m.CreatedAt))
				gap := float32(24)
				if m.Steered || m.Delivery != nil || cards.IsSpawnedReportDelivery(m) {
					gap = 10
				}
				if len(items) == 0 {
					gap = 0
				}
				items = append(items, state.TranscriptItem{
					Kind:        state.ItemUser,
					Key:         fmt.Sprintf("user-%d", m.Id),
					TopGap:      gap,
					Turn:        turn,
					Msg:         m,
					IsLastUser:  k == lastUserIdx,
					ShowTimeSep: showTime,
				})
				if !m.CreatedAt.IsZero() {
					prevMsgTime = m.CreatedAt
				}
				if m.Seq >= 0 {
					emitRunsUpTo(m.Seq)
				}
				k++
				continue
			}

			segStart := k
			for k < roundEnd && (!messages[k].Mine || cards.IsBackgroundCommandDelivery(messages[k])) {
				if !messages[k].CreatedAt.IsZero() {
					prevMsgTime = messages[k].CreatedAt
				}
				k++
			}
			seg := messages[segStart:k]
			isFinalSegOfRound := k == roundEnd
			subStart := 0
			maxSegSeq := -1
			for idx, tm := range seg {
				if tm.Seq > maxSegSeq {
					maxSegSeq = tm.Seq
				}
				cutSeq := -1
				if tm.Seq < 0 {
					cutSeq = math.MaxInt
				} else if tm.Seq > 0 {
					cutSeq = tm.Seq - 1
				}
				needRunCut := cutSeq >= 0 && hasPendingRunBefore(cutSeq)
				modelChanged := tm.Done && tm.ModelID != "" && lastCompletedModel != "" && lastCompletedModel != tm.ModelID
				if (needRunCut || modelChanged) && idx > subStart {
					emitAssistantSeg(seg[subStart:idx], false, turn, roundUserSeq, isLastRound, roundStats, footerTarget, roundTrailer)
					subStart = idx
				}
				if needRunCut {
					emitRunsUpTo(cutSeq)
				}
				if modelChanged {
					items = append(items, state.TranscriptItem{
						Kind:      state.ItemModelSwitch,
						Key:       fmt.Sprintf("msw-%d-%s", tm.Id, tm.ModelID),
						TopGap:    10,
						Turn:      turn,
						FromModel: lastCompletedModel,
						ToModel:   tm.ModelID,
					})
				}
				if tm.Done && tm.ModelID != "" {
					lastCompletedModel = tm.ModelID
				}
			}
			if subStart < len(seg) {
				emitAssistantSeg(seg[subStart:], isLastRound && isFinalSegOfRound, turn, roundUserSeq, isLastRound, roundStats, footerTarget, roundTrailer)
			}
			if maxSegSeq >= 0 {
				if isFinalSegOfRound && roundTrailer && footerTarget != nil {
					deferredRoundSeq = maxSegSeq
				} else {
					emitRunsUpTo(maxSegSeq)
				}
			}
		}
		if roundTrailer && footerTarget != nil {
			items = append(items, state.TranscriptItem{
				Kind: state.ItemFooter, Key: fmt.Sprintf("footer-%d", footerTarget.Id),
				TopGap: 6, Turn: turn, UserSeq: roundUserSeq, IsLastRound: isLastRound, Msg: footerTarget, TurnStats: roundStats,
			})
		}
		// 仅在最末已结算回合存在净文件变更时挂出唯一交付卡；运行中、停在未结算工具步或存在未返回子 Agent / 运行中一次性后台命令时不挂出。
		if isLastRound && !opts.Running && !opts.BlockingBg && len(roundAssts) > 0 && hasTurnFileChanges(roundAssts) {
			if settledMsg, ok := roundSettledForDelivery(messages[roundStart:roundEnd]); ok {
				items = append(items, state.TranscriptItem{
					Kind: state.ItemDelivery, Key: fmt.Sprintf("delivery-t%d-%d", turn, settledMsg.Id),
					TopGap: 8, Turn: turn, TurnMessages: roundAssts,
				})
			}
		}
		if deferredRoundSeq >= 0 {
			emitRunsUpTo(deferredRoundSeq)
		}
		for i := roundItemsStart; i < len(items); i++ {
			items[i].RoundIdx = roundIdx
		}
		roundStart = roundEnd
	}
	if windowed && opts.WinEnd < totalRounds {
		step := kit.LaterStepForWeights(opts.RoundWeights, opts.WinEnd)
		if step <= 0 {
			step = min(totalRounds-opts.WinEnd, kit.DefaultTranscriptWindowTurns)
		}
		items = append(items, state.TranscriptItem{
			Kind: state.ItemShowLater, Key: fmt.Sprintf("transcript-show-later-%d", opts.WinEnd),
			TopGap: 12, Turn: -1, RoundIdx: -1, WindowHiddenCount: totalRounds - opts.WinEnd, WindowStepCount: step,
		})
		return items
	}
	for rIdx := range compactionRuns {
		if !emittedRun[rIdx] {
			cp := compactionRuns[rIdx]
			items = append(items, state.TranscriptItem{
				Kind: state.ItemCompaction, Key: "cmp-" + cp.ID, TopGap: 12, RoundIdx: -1, Compaction: &cp,
			})
		}
	}
	return appendTranscriptTailIfNeeded(items, messages, opts.Running, opts.HasStopTail, opts.HasIncompleteTodos)
}

func makeReplyRevealCallback(readSnap func() transcriptSnap, rowKey string, msg *state.ChatMessage, lastReplyRevealed *ui.Signal[bool]) func(bool) {
	heldRev := false
	return func(rev bool) {
		sn := ui.Untrack(readSnap)
		isTail := snapReplyMeta(sn, rowKey).isTurnTail || (msg != nil && !msg.Done)
		if !rev {
			if isTail {
				heldRev = true
				kit.SetSignalIfChanged(lastReplyRevealed, false)
			}
			return
		}
		if isTail || (heldRev && !snapHasOtherTurnTailReply(sn, rowKey)) {
			heldRev = false
			kit.SetSignalIfChanged(lastReplyRevealed, true)
		}
	}
}
func snapItemHasTail(sn transcriptSnap, key string) bool {
	it, ok := snapItemByKey(sn, key)
	return ok && it.HasTail
}
func snapItemThinkingLive(sn transcriptSnap, key string) bool {
	it, ok := snapItemByKey(sn, key)
	return ok && it.ThinkingLive
}
func snapItemIsLastUser(sn transcriptSnap, key string) bool {
	it, ok := snapItemByKey(sn, key)
	return ok && it.IsLastUser
}
func snapHasOtherTurnTailReply(sn transcriptSnap, excludeKey string) bool {
	for i := len(sn.items) - 1; i >= 0; i-- {
		if it := sn.items[i]; it.Kind == state.ItemReply && it.IsTurnTail && it.Key != excludeKey {
			return true
		}
	}
	return false
}
