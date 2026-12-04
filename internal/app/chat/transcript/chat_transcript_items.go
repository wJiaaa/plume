// chat_transcript_items.go 将原始会话消息编排为扁平化的对话流渲染项（消息、思考块、工具组与日期分割线）。
package transcript

import (
	"fmt"
	"math"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state/kit"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

// BuildTranscriptItems 把原始消息流按旧版 Plume TurnWork / grouping.ts / turn-blocks.ts 规则组织为渲染行：
//   - 会话第一条、间隔 ≥30 分钟或跨天的用户消息上方加时间分隔线；
//   - 同一轮内连续的工作工具（explore/files/terminal）以及穿插其中的思考聚合为统一 Step（不再每换类就拆碎）；
//   - 推理落在哪一段就算哪一段：前面有一段活就挂在那一段上，前面还没有活就等下一次调用开新的一段，
//     一直没等到调用的才自己一行；showThinking 为假时推理整个不画（对齐 withoutThinking）；
//   - 重试留痕（waiting/recovered/stopped）持久保留在对应步；
//   - 页脚只挂在一轮收尾那句有话的回复上（对齐 Run.closes），这一轮还在跑时不挂；
//     收尾那句后面还跟着这一轮的活时，页脚单独一行接在这一轮最后（对齐 Run.trailer）；
//   - 列表末尾统一挂载运行行 / 暂停或失败续写行。
func BuildTranscriptItems(messages []*state.ChatMessage, running, showThinking bool) []state.TranscriptItem {
	return buildTranscriptItemsInternal(messages, nil, running, showThinking, false)
}

// BuildTranscriptItemsForView 在保留原分组规则的同时感知会话持久化的停机状态与压缩分隔行。
func BuildTranscriptItemsForView(view *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	if view == nil {
		return nil
	}
	hasStop := view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != "done"
	return buildTranscriptItemsInternal(view.Messages, view.CompactionRuns, running, showThinking, hasStop)
}

func buildTranscriptItemsInternal(messages []*state.ChatMessage, compactionRuns []session.CompactionRun, running, showThinking, hasStopTail bool) []state.TranscriptItem {
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Mine && !messages[i].Steered {
			lastUserIdx = i
			break
		}
	}

	var items []state.TranscriptItem
	var prevMsgTime time.Time

	emitAssistantSeg := func(seg []*state.ChatMessage, isTailSeg bool, turn int, stats *state.TurnFooterStats, footerTarget *state.ChatMessage, trailer bool) {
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
			items = append(items, state.TranscriptItem{
				Kind:         state.ItemToolGroup,
				Key:          "tgrp-" + pendingKey,
				TopGap:       gapBefore(10),
				Turn:         turn,
				GroupKey:     pendingKey,
				GroupMembers: pendingMembers,
			})
			pendingMembers = nil
			pendingCat = ""
			pendingKey = ""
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
				// 命令还没生成出来的调用先不归类，命令到齐时直接出现在它该在的那一段里（对齐 turn-blocks.ts unclassified）。
				if chattools.IsUnclassifiedPendingTool(tc) {
					continue
				}
				cat := tc.Category()
				if len(pendingMembers) > 0 && pendingCat != cat && !(chattools.ToolCategoryMerges(pendingCat) && chattools.ToolCategoryMerges(cat)) {
					flushTools()
				}
				if len(pendingMembers) == 0 {
					pendingCat = cat
					if tc.Id != "" {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.Id, idx)
					} else {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.Name, idx)
					}
					for _, tm := range thoughts {
						pendingMembers = append(pendingMembers, state.ToolGroupMember{ThinkingMsg: tm, ThinkingLive: thinkingStillWriting(tm)})
					}
					thoughts = nil
				} else if chattools.ToolCategoryMerges(cat) {
					pendingCat = cat
				}
				pendingMembers = append(pendingMembers, state.ToolGroupMember{Call: tc})
			}
		}

		for i, m := range seg {
			isNewest := isTailSeg && i == len(seg)-1
			hasText := strings.TrimSpace(m.Text) != ""

			// 重试发生在这一步的回复流出来之前，排在它的推理前面；它把前后两段活隔开（对齐 HiccupRow 是一行）。
			if hasVisibleRetryRows(m) {
				settleThoughts()
				flushTools()
				items = append(items, state.TranscriptItem{
					Kind:   state.ItemRetry,
					Key:    fmt.Sprintf("retry-%d", m.Id),
					TopGap: gapBefore(8),
					Turn:   turn,
					Msg:    m,
				})
			}

			// 推理落在哪一段就算哪一段，放下就不再挪：挂在一段活后面的推理就是那一段的。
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
				items = appendReplyTranscriptItems(items, m, gapBefore(10), turn, isFooter && !trailer, isNewest, itemStats)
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
		for roundEnd < len(messages) && !(messages[roundEnd].Mine && !messages[roundEnd].Steered) {
			roundEnd++
		}
		if messages[roundStart].Mine && !messages[roundStart].Steered {
			turn++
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

		for k := roundStart; k < roundEnd; {
			m := messages[k]
			if m.Mine {
				// 先挂载落在隐藏 tool_result 等前序 seq 上的压缩行；若本条是在途新消息（Seq < 0），先发射全部历史已落盘压缩行防掉底闪跳。
				if m.Seq < 0 {
					emitRunsUpTo(math.MaxInt)
				} else if m.Seq > 0 {
					emitRunsUpTo(m.Seq - 1)
				}
				showTime := !m.Steered && !m.CreatedAt.IsZero() && (prevMsgTime.IsZero() ||
					m.CreatedAt.Sub(prevMsgTime) >= timeSeparatorPause ||
					!kit.SameCalendarDay(prevMsgTime, m.CreatedAt))
				gap := float32(16)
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
			for k < roundEnd && !messages[k].Mine {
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
					emitAssistantSeg(seg[subStart:idx], false, turn, roundStats, footerTarget, roundTrailer)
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
				emitAssistantSeg(seg[subStart:], isLastRound && isFinalSegOfRound, turn, roundStats, footerTarget, roundTrailer)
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
				Kind:      state.ItemFooter,
				Key:       fmt.Sprintf("footer-%d", footerTarget.Id),
				TopGap:    4,
				Turn:      turn,
				Msg:       footerTarget,
				TurnStats: roundStats,
			})
		}
		if deferredRoundSeq >= 0 {
			emitRunsUpTo(deferredRoundSeq)
		}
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
			if !messages[j].Steered {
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
	needTail := running || hasStopTail || (lastReply != nil && (!lastReply.Done || lastReply.Stopped || lastReply.Failed != ""))
	if needTail {
		// 当末尾行是本轮活跃内容块（回复/工具组/思考/重试）时，将运行行/续写槽嵌在该行底部，
		// 保持 PaddingTop(6) + Height(24) = 30dp（与操作栏 Gap(4)+Height(26)=30dp 等高）。
		// 这样流式折行、工具加行直接增大 items[n-1] 高度，ui.List.glideToEnd 的 FollowAnimation 才能全程平滑滑行，
		// 避免独立 itemTail 占据 items[n-1] 导致上方长高被忽略而每行单帧硬顶。
		embeddable := false
		if len(items) > 0 {
			switch items[len(items)-1].Kind {
			case state.ItemReply, state.ItemToolGroup, state.ItemThinking, state.ItemRetry:
				embeddable = true
			}
		}
		if embeddable {
			last := &items[len(items)-1]
			last.HasTail = true
			last.TurnMessages = lastTurn
			last.LastReplyMsg = lastReply
			last.SessionActive = running
		} else {
			items = append(items, state.TranscriptItem{
				Kind:          state.ItemTail,
				Key:           "transcript-tail",
				TopGap:        6,
				TurnMessages:  lastTurn,
				LastReplyMsg:  lastReply,
				SessionActive: running,
			})
		}
	}
	return items
}
