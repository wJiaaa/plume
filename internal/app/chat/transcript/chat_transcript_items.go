// chat_transcript_items.go 将原始会话消息编排为扁平化的对话流渲染项（消息、思考块、工具组与日期分割线）。
package transcript

import (
	"fmt"
	"math"
	"strings"
	"time"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
)

// BuildTranscriptItems 按回合规则组织消息流（时间分隔、连续工作归并、重试留痕、收尾页脚、最末已结算回合交付卡与末尾状态槽）。
func BuildTranscriptItems(messages []*state.ChatMessage, running, showThinking bool) []state.TranscriptItem {
	return buildTranscriptItemsInternal(messages, nil, running, showThinking, false, false, false, false)
}

// BuildTranscriptItemsForView 在保留原分组规则的同时感知会话持久化的停机状态与压缩分隔行。
func BuildTranscriptItemsForView(view *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	return BuildTranscriptItemsForViewWithOptions(view, running, showThinking, false)
}

// BuildTranscriptItemsForViewWithOptions 额外感知阻塞性后台任务（未返回子 Agent / 运行中一次性后台命令）以控制末轮交付卡延后挂出。
func BuildTranscriptItemsForViewWithOptions(view *state.SessionView, running, showThinking, blockingBg bool) []state.TranscriptItem {
	return buildTranscriptItemsForViewEx(view, running, showThinking, blockingBg, false)
}

func buildTranscriptItemsForViewEx(view *state.SessionView, running, showThinking, blockingBg, stripFollowup bool) []state.TranscriptItem {
	if view == nil {
		return nil
	}
	hasStop := view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != "done"
	hasIncompleteTodos := !running && cards.CountIncompleteTodos(view) > 0
	return buildTranscriptItemsInternal(view.Messages, view.CompactionRuns, running, showThinking, hasStop, blockingBg, hasIncompleteTodos, stripFollowup)
}

func buildTranscriptItemsInternal(messages []*state.ChatMessage, compactionRuns []session.CompactionRun, running, showThinking, hasStopTail, blockingBg, hasIncompleteTodos, stripFollowup bool) []state.TranscriptItem {
	isRegularUser := func(m *state.ChatMessage) bool {
		return m != nil && m.Mine && !m.Steered && !cards.IsBackgroundCommandDelivery(m)
	}
	jobDescs := cards.CollectJobDescriptions(messages)
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if isRegularUser(messages[i]) {
			lastUserIdx = i
			break
		}
	}

	var items []state.TranscriptItem
	var prevMsgTime time.Time

	emitAssistantSeg := func(seg []*state.ChatMessage, isTailSeg bool, turn, userSeq int, isLastRound bool, stats *state.TurnFooterStats, footerTarget *state.ChatMessage, trailer bool) {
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
		var pendingCat string
		var pendingKey string
		flushTools := func() {
			if len(pendingMembers) == 0 {
				return
			}
			merged := cards.MergeConsecutiveBashOutputs(pendingMembers, jobDescs)
			items = append(items, state.TranscriptItem{
				Kind:         state.ItemToolGroup,
				Key:          "tgrp-" + pendingKey,
				TopGap:       gapBefore(10),
				Turn:         turn,
				GroupKey:     pendingKey,
				GroupMembers: merged,
			})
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
			if showThinking && m.Thinking != "" {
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
				items = appendReplyTranscriptItems(items, m, gapBefore(12), turn, userSeq, isLastRound, isFooter && !trailer, isNewest, stripFollowup, itemStats)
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
	for roundStart := 0; roundStart < len(messages); {
		roundEnd := roundStart + 1
		for roundEnd < len(messages) && !isRegularUser(messages[roundEnd]) {
			roundEnd++
		}
		roundUserSeq := -1
		if isRegularUser(messages[roundStart]) {
			turn++
			if messages[roundStart].Seq >= 0 {
				roundUserSeq = messages[roundStart].Seq
			} else {
				roundUserSeq = messages[roundStart].Id
			}
		}
		var roundAssts []*state.ChatMessage
		for k := roundStart; k < roundEnd; k++ {
			if !messages[k].Mine {
				roundAssts = append(roundAssts, messages[k])
			}
		}
		roundStats := computeTurnStats(roundAssts)
		isLastRound := roundEnd == len(messages)
		footerTarget, roundTrailer := planRoundFooter(roundAssts, running, isLastRound)
		deferredRoundSeq := -1

		var itemsStartOfRound = len(items)
		for k := roundStart; k < roundEnd; {
			m := messages[k]
			if m.Mine && !cards.IsBackgroundCommandDelivery(m) {
				// 先挂载落在隐藏 tool_result 等前序 seq 上的压缩行；若本条是在途新消息（Seq < 0），先发射全部历史已落盘压缩行防掉底闪跳。
				if m.Seq < 0 {
					emitRunsUpTo(math.MaxInt)
				} else if m.Seq > 0 {
					emitRunsUpTo(m.Seq - 1)
				}
				showTime := !m.Steered && !m.CreatedAt.IsZero() && (prevMsgTime.IsZero() ||
					m.CreatedAt.Sub(prevMsgTime) >= timeSeparatorPause ||
					!kit.SameCalendarDay(prevMsgTime, m.CreatedAt))
				gap := float32(24)
				if m.Steered {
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
		if isLastRound && !running && !blockingBg && len(roundAssts) > 0 && hasTurnFileChanges(roundAssts) {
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
		markIndentedRoundTools(items, itemsStartOfRound)
		roundStart = roundEnd
	}
	for rIdx := range compactionRuns {
		if !emittedRun[rIdx] {
			cp := compactionRuns[rIdx]
			items = append(items, state.TranscriptItem{
				Kind:       state.ItemCompaction,
				Key:        "cmp-" + cp.ID,
				TopGap:     12,
				Compaction: &cp,
			})
		}
	}

	// 末尾状态槽：仅挂在转录最底，统一负责运行行（RunningRow）或停下/失败后的续写行（ResumeRow）；跨越 Steered 插话保持连续计时。
	var lastTurn []*state.ChatMessage
	for j := len(messages) - 1; j >= 0; j-- {
		if messages[j].Mine {
			if isRegularUser(messages[j]) {
				break
			}
			continue
		}
		lastTurn = append([]*state.ChatMessage{messages[j]}, lastTurn...)
	}
	var lastReply *state.ChatMessage
	if len(lastTurn) > 0 {
		lastReply = lastTurn[len(lastTurn)-1]
	}
	needTail := running || hasStopTail || hasIncompleteTodos || (lastReply != nil && (!lastReply.Done || lastReply.Stopped || lastReply.Failed != ""))
	if needTail {
		if running && !hasStopTail && lastReply != nil && lastReply.Failed == "" && !lastReply.Stopped {
			if promoted, ok := promoteRunningTailAboveRoundTools(items, lastTurn, lastReply); ok {
				return promoted
			}
		}
		items = appendOrEmbedTranscriptTail(items, lastTurn, lastReply, running)
	}
	return items
}
