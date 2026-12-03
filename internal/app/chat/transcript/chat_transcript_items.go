// chat_transcript_items.go 将原始会话消息编排为扁平化的对话流渲染项（消息、思考块、工具组与日期分割线）。
package transcript

import (
	"fmt"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state/kit"
	"strings"
	"time"

	"plume/internal/app/state"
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
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Mine {
			lastUserIdx = i
			break
		}
	}

	var items []state.TranscriptItem
	var prevMsgTime time.Time

	emitTurn := func(turnMsgs []*state.ChatMessage, isLastTurn bool, turn int) {
		if len(turnMsgs) == 0 {
			return
		}
		stats := computeTurnStats(turnMsgs)
		gapBefore := func(gap float32) float32 {
			if len(items) == 0 {
				return 0
			}
			return gap
		}

		// 这一轮的收尾是最后一条落定的回复（交给工具的、还在写的都不是）；它有话、这一轮也不在跑，才挂页脚。
		// 一条回答常常是好几条回复——说要做什么、调工具、再说下一件——每条都挂一行的话，一句回答底下盖了四次时间。
		footerAt := -1
		if !(running && isLastTurn) {
			for i := len(turnMsgs) - 1; i >= 0; i-- {
				if replySettled(turnMsgs[i]) {
					if strings.TrimSpace(turnMsgs[i].Text) != "" {
						footerAt = i
					}
					break
				}
			}
		}
		// 收尾那句后面这一轮还有活（被停下的回复末尾那几个调用）：页脚整个搬到这一轮最后，话底下不留。
		trailer := false
		if footerAt >= 0 {
			for _, later := range turnMsgs[footerAt:] {
				if len(later.ToolCalls) > 0 {
					trailer = true
				}
			}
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

		for i, m := range turnMsgs {
			isNewest := isLastTurn && i == len(turnMsgs)-1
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
				if i == footerAt {
					itemStats = stats
				}
				items = appendReplyTranscriptItems(items, m, gapBefore(10), turn, i == footerAt && !trailer, isNewest, itemStats)
			}

			if len(m.ToolCalls) > 0 {
				appendToolCalls(m.Id, m.ToolCalls)
			}
		}
		settleThoughts()
		flushTools()
		if trailer {
			items = append(items, state.TranscriptItem{
				Kind:      state.ItemFooter,
				Key:       fmt.Sprintf("footer-%d", turnMsgs[footerAt].Id),
				TopGap:    4,
				Turn:      turn,
				Msg:       turnMsgs[footerAt],
				TurnStats: stats,
			})
		}
	}

	// 按用户消息切分回合；turn 是第几轮，收尾页脚单独成行时按它认整轮悬停。
	turn := 0
	i := 0
	for i < len(messages) {
		m := messages[i]
		if m.Mine {
			turn++
			showTime := !m.CreatedAt.IsZero() && (prevMsgTime.IsZero() ||
				m.CreatedAt.Sub(prevMsgTime) >= timeSeparatorPause ||
				!kit.SameCalendarDay(prevMsgTime, m.CreatedAt))
			gap := float32(16)
			if len(items) == 0 {
				gap = 0
			}
			items = append(items, state.TranscriptItem{
				Kind:        state.ItemUser,
				Key:         fmt.Sprintf("user-%d", m.Id),
				TopGap:      gap,
				Turn:        turn,
				Msg:         m,
				IsLastUser:  i == lastUserIdx,
				ShowTimeSep: showTime,
			})
			if !m.CreatedAt.IsZero() {
				prevMsgTime = m.CreatedAt
			}
			i++
			continue
		}

		start := i
		for i < len(messages) && !messages[i].Mine {
			if !messages[i].CreatedAt.IsZero() {
				prevMsgTime = messages[i].CreatedAt
			}
			i++
		}
		turnMsgs := messages[start:i]
		emitTurn(turnMsgs, i == len(messages), turn)
	}

	// 末尾状态槽：仅挂在转录最底，统一负责运行行（RunningRow）或停下/失败后的续写行（ResumeRow）。
	var lastTurn []*state.ChatMessage
	for j := len(messages) - 1; j >= 0; j-- {
		if messages[j].Mine {
			break
		}
		lastTurn = append([]*state.ChatMessage{messages[j]}, lastTurn...)
	}
	var lastReply *state.ChatMessage
	if len(lastTurn) > 0 {
		lastReply = lastTurn[len(lastTurn)-1]
	}
	needTail := running || (lastReply != nil && (!lastReply.Done || lastReply.Stopped || lastReply.Failed != ""))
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

// replySettled 对齐旧 Plume turns.ts settled：这条回复停在了这里（正常答完、出错、被停下），
// 而不是还在写或交给了工具、后面还有。
func replySettled(m *state.ChatMessage) bool {
	if !m.Done {
		return false
	}
	return len(m.ToolCalls) == 0 || m.Stopped || m.Failed != ""
}

// thinkingStillWriting 对齐旧 Plume turn-blocks.ts thinkingLive：推理还在写，后面什么都还没有。
func thinkingStillWriting(m *state.ChatMessage) bool {
	return !m.Done && strings.TrimSpace(m.Text) == "" && len(m.ToolCalls) == 0
}

func hasVisibleRetryRows(m *state.ChatMessage) bool {
	if m == nil {
		return false
	}
	if m.Retry != nil {
		return true
	}
	for _, r := range m.Retries {
		if r.Outcome != "gave_up" {
			return true
		}
	}
	return false
}
