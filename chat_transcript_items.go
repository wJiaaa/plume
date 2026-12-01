// 消息流条目归并（buildTranscriptItems）与单轮墙钟/出字/token 统计计算。
package main

import (
	"fmt"
	"strings"
	"time"
)

type transcriptItemKind int

const (
	itemUser transcriptItemKind = iota
	itemThinking
	itemToolGroup
	itemRetry
	itemReply
	// itemFooter 是收尾那句的页脚单独成的一行（对齐旧 Plume grouping.ts 的 Run.trailer）：
	// 收尾那句后面还跟着这一轮的活时，页脚接在这一轮最后一行后面，不留在话底下。
	itemFooter
	itemTail
	// itemSlack 是贴底收起时垫在列表末尾的虚拟空白行：不塞进 List 的 Padding，
	// 避免 border-box 最小高度（padTop+padBottom）把 List 本身撑破视口盖住输入框。
	itemSlack
)

// turnFooterStats 汇总一轮对话的墙钟耗时、纯出字耗时、请求数与输出 token（对齐旧 Plume turns.ts TurnStats）。
type turnFooterStats struct {
	totalDuration  time.Duration
	modelDuration  time.Duration
	decodeDuration time.Duration
	outputTokens   int
	requestCount   int
}

type transcriptItem struct {
	kind          transcriptItemKind
	key           string
	topGap        float32
	turn          int
	msg           *chatMessage
	isLastUser    bool
	showTimeSep   bool
	groupKey      string
	groupMembers  []toolGroupMember
	showActions   bool
	isTurnTail    bool
	turnStats     *turnFooterStats
	thinkingLive  bool
	turnMessages  []*chatMessage // 供 itemTail 计算运行行与暂停/失败续写状态
	lastReplyMsg  *chatMessage   // 供 itemTail 追踪流式进度与失败/停止状态
	sessionActive bool
}

// buildTranscriptItems 把原始消息流按旧版 Plume TurnWork / grouping.ts / turn-blocks.ts 规则组织为渲染行：
//   - 会话第一条、间隔 ≥30 分钟或跨天的用户消息上方加时间分隔线；
//   - 同一轮内连续的工作工具（explore/files/terminal）以及穿插其中的思考聚合为统一 Step（不再每换类就拆碎）；
//   - 推理落在哪一段就算哪一段：前面有一段活就挂在那一段上，前面还没有活就等下一次调用开新的一段，
//     一直没等到调用的才自己一行；showThinking 为假时推理整个不画（对齐 withoutThinking）；
//   - 重试留痕（waiting/recovered/stopped）持久保留在对应步；
//   - 页脚只挂在一轮收尾那句有话的回复上（对齐 Run.closes），这一轮还在跑时不挂；
//     收尾那句后面还跟着这一轮的活时，页脚单独一行接在这一轮最后（对齐 Run.trailer）；
//   - 列表末尾统一挂载运行行 / 暂停或失败续写行。
func buildTranscriptItems(messages []*chatMessage, running, showThinking bool) []transcriptItem {
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].mine {
			lastUserIdx = i
			break
		}
	}

	var items []transcriptItem
	var prevMsgTime time.Time

	emitTurn := func(turnMsgs []*chatMessage, isLastTurn bool, turn int) {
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
					if strings.TrimSpace(turnMsgs[i].text) != "" {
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
				if len(later.toolCalls) > 0 {
					trailer = true
				}
			}
		}

		// 在本轮内收集连续工作流成员（工具调用 + 穿插思考），对齐 turn-blocks.ts joins()。
		var pendingMembers []toolGroupMember
		var pendingCat string
		var pendingKey string
		flushTools := func() {
			if len(pendingMembers) == 0 {
				return
			}
			items = append(items, transcriptItem{
				kind:         itemToolGroup,
				key:          "tgrp-" + pendingKey,
				topGap:       gapBefore(10),
				turn:         turn,
				groupKey:     pendingKey,
				groupMembers: pendingMembers,
			})
			pendingMembers = nil
			pendingCat = ""
			pendingKey = ""
		}

		// 前面还没有活时想过的推理：等下一次调用来开一段；等不到（接着说了话、这一轮到头了）就各自一行。
		var thoughts []*chatMessage
		settleThoughts := func() {
			for _, tm := range thoughts {
				items = append(items, transcriptItem{
					kind:         itemThinking,
					key:          fmt.Sprintf("think-%d", tm.id),
					topGap:       gapBefore(10),
					turn:         turn,
					msg:          tm,
					thinkingLive: thinkingStillWriting(tm),
				})
			}
			thoughts = nil
		}

		appendToolCalls := func(msgID int, calls []*toolCallEntry) {
			for idx, tc := range calls {
				// 命令还没生成出来的调用先不归类，命令到齐时直接出现在它该在的那一段里（对齐 turn-blocks.ts unclassified）。
				if isUnclassifiedPendingTool(tc) {
					continue
				}
				cat := toolKindCategory(tc.name, tc.effectiveInput())
				if len(pendingMembers) > 0 && pendingCat != cat && !(toolCategoryMerges(pendingCat) && toolCategoryMerges(cat)) {
					flushTools()
				}
				if len(pendingMembers) == 0 {
					pendingCat = cat
					if tc.id != "" {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.id, idx)
					} else {
						pendingKey = fmt.Sprintf("%d-%s-%d", msgID, tc.name, idx)
					}
					for _, tm := range thoughts {
						pendingMembers = append(pendingMembers, toolGroupMember{thinkingMsg: tm, thinkingLive: thinkingStillWriting(tm)})
					}
					thoughts = nil
				} else if toolCategoryMerges(cat) {
					pendingCat = cat
				}
				pendingMembers = append(pendingMembers, toolGroupMember{call: tc})
			}
		}

		for i, m := range turnMsgs {
			isNewest := isLastTurn && i == len(turnMsgs)-1
			hasText := strings.TrimSpace(m.text) != ""

			// 重试发生在这一步的回复流出来之前，排在它的推理前面；它把前后两段活隔开（对齐 HiccupRow 是一行）。
			if hasVisibleRetryRows(m) {
				settleThoughts()
				flushTools()
				items = append(items, transcriptItem{
					kind:   itemRetry,
					key:    fmt.Sprintf("retry-%d", m.id),
					topGap: gapBefore(8),
					turn:   turn,
					msg:    m,
				})
			}

			// 推理落在哪一段就算哪一段，放下就不再挪：挂在一段活后面的推理就是那一段的。
			if showThinking && m.thinking != "" {
				if len(pendingMembers) > 0 {
					pendingMembers = append(pendingMembers, toolGroupMember{thinkingMsg: m, thinkingLive: thinkingStillWriting(m)})
				} else {
					thoughts = append(thoughts, m)
				}
			}

			if hasText {
				settleThoughts()
				flushTools()
				var itemStats *turnFooterStats
				if i == footerAt {
					itemStats = stats
				}
				items = append(items, transcriptItem{
					kind:        itemReply,
					key:         fmt.Sprintf("reply-%d", m.id),
					topGap:      gapBefore(10),
					turn:        turn,
					msg:         m,
					showActions: i == footerAt && !trailer,
					isTurnTail:  isNewest,
					turnStats:   itemStats,
				})
			}

			if len(m.toolCalls) > 0 {
				appendToolCalls(m.id, m.toolCalls)
			}
		}
		settleThoughts()
		flushTools()
		if trailer {
			items = append(items, transcriptItem{
				kind:      itemFooter,
				key:       fmt.Sprintf("footer-%d", turnMsgs[footerAt].id),
				topGap:    4,
				turn:      turn,
				msg:       turnMsgs[footerAt],
				turnStats: stats,
			})
		}
	}

	// 按用户消息切分回合；turn 是第几轮，收尾页脚单独成行时按它认整轮悬停。
	turn := 0
	i := 0
	for i < len(messages) {
		m := messages[i]
		if m.mine {
			turn++
			showTime := prevMsgTime.IsZero() ||
				m.createdAt.Sub(prevMsgTime) >= timeSeparatorPause ||
				!sameCalendarDay(prevMsgTime, m.createdAt)
			gap := float32(16)
			if len(items) == 0 {
				gap = 0
			}
			items = append(items, transcriptItem{
				kind:        itemUser,
				key:         fmt.Sprintf("user-%d", m.id),
				topGap:      gap,
				turn:        turn,
				msg:         m,
				isLastUser:  i == lastUserIdx,
				showTimeSep: showTime,
			})
			prevMsgTime = m.createdAt
			i++
			continue
		}

		start := i
		for i < len(messages) && !messages[i].mine {
			prevMsgTime = messages[i].createdAt
			i++
		}
		turnMsgs := messages[start:i]
		emitTurn(turnMsgs, i == len(messages), turn)
	}

	// 末尾状态槽：仅挂在转录最底，统一负责运行行（RunningRow）或停下/失败后的续写行（ResumeRow）。
	var lastTurn []*chatMessage
	for j := len(messages) - 1; j >= 0; j-- {
		if messages[j].mine {
			break
		}
		lastTurn = append([]*chatMessage{messages[j]}, lastTurn...)
	}
	var lastReply *chatMessage
	if len(lastTurn) > 0 {
		lastReply = lastTurn[len(lastTurn)-1]
	}
	needTail := running || (lastReply != nil && (!lastReply.done || lastReply.stopped || lastReply.failed != ""))
	if needTail {
		items = append(items, transcriptItem{
			kind:          itemTail,
			key:           "transcript-tail",
			topGap:        8,
			turnMessages:  lastTurn,
			lastReplyMsg:  lastReply,
			sessionActive: running,
		})
	}
	return items
}

func sameCalendarDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// replySettled 对齐旧 Plume turns.ts settled：这条回复停在了这里（正常答完、出错、被停下），
// 而不是还在写或交给了工具、后面还有。
func replySettled(m *chatMessage) bool {
	if !m.done {
		return false
	}
	return len(m.toolCalls) == 0 || m.stopped || m.failed != ""
}

// thinkingStillWriting 对齐旧 Plume turn-blocks.ts thinkingLive：推理还在写，后面什么都还没有。
func thinkingStillWriting(m *chatMessage) bool {
	return !m.done && strings.TrimSpace(m.text) == "" && len(m.toolCalls) == 0
}

func hasVisibleRetryRows(m *chatMessage) bool {
	if m == nil {
		return false
	}
	if m.retry != nil {
		return true
	}
	for _, r := range m.retries {
		if r.outcome != "gave_up" {
			return true
		}
	}
	return false
}

func computeTurnStats(turnMsgs []*chatMessage) *turnFooterStats {
	if len(turnMsgs) == 0 {
		return nil
	}
	var firstStart, lastEnd, prevEnd time.Time
	var halted time.Duration
	var modelSum, decodeSum time.Duration
	var outTokens, reqCount int
	for _, m := range turnMsgs {
		if !m.startedAt.IsZero() {
			if firstStart.IsZero() || m.startedAt.Before(firstStart) {
				firstStart = m.startedAt
			}
			// 若上一步曾暂停或失败，扣掉人回来点「继续」前的等待空窗（对齐 turns.ts Clock.halted）。
			if !prevEnd.IsZero() && m.startedAt.After(prevEnd) {
				if gap := m.startedAt.Sub(prevEnd); gap > 30*time.Second {
					halted += gap
				}
			}
		}
		if !m.finishedAt.IsZero() {
			if lastEnd.IsZero() || m.finishedAt.After(lastEnd) {
				lastEnd = m.finishedAt
			}
			if m.stopped || m.failed != "" {
				prevEnd = m.finishedAt
			} else {
				prevEnd = time.Time{}
			}
		}
		if !m.startedAt.IsZero() && !m.finishedAt.IsZero() && m.finishedAt.After(m.startedAt) {
			reqCount++
			dur := m.finishedAt.Sub(m.startedAt)
			modelSum += dur
			if !m.firstWordAt.IsZero() && m.finishedAt.After(m.firstWordAt) {
				decodeSum += m.finishedAt.Sub(m.firstWordAt)
			} else {
				decodeSum += dur
			}
		}
		if m.outputTokens > 0 {
			outTokens += m.outputTokens
		} else if strings.TrimSpace(m.text) != "" {
			outTokens += estimateTokens(m.text)
		}
	}
	if firstStart.IsZero() || lastEnd.IsZero() || !lastEnd.After(firstStart) {
		return nil
	}
	total := lastEnd.Sub(firstStart) - halted
	if total < modelSum {
		total = modelSum
	}
	return &turnFooterStats{
		totalDuration:  total,
		modelDuration:  modelSum,
		decodeDuration: decodeSum,
		outputTokens:   outTokens,
		requestCount:   reqCount,
	}
}
