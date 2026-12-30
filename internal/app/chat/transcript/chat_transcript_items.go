// chat_transcript_items.go 将原始会话消息编排为扁平化的对话流渲染项（消息、思考块、工具组与日期分割线）。
package transcript

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
)

// SessionTranscriptItemsCached 返回按签名缓存的对话流虚拟化条目列表。
func SessionTranscriptItemsCached(v *state.SessionView, running, showThinking bool) []statetranscript.TranscriptItem {
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, transcriptAppFlags{})
}

// 只比较已剥离易变字段的列表结构，避免无关信号触发列表同步。
func transcriptItemsEqual(left, right []statetranscript.TranscriptItem) bool {
	return slices.EqualFunc(left, right, statetranscript.TranscriptItem.Equal)
}

type transcriptBuildOpts struct {
	Running, ShowThinking, HasStopTail, BlockingBg, HasIncompleteTodos, HideIncompleteTodos, StripFollowup bool
	ReplyTransformVer                                                                                      uint64
	ReplyTransform                                                                                         func(string) string
	Providers, PluginProviders                                                                             []llm.ProviderConfig
	WinStart, WinEnd                                                                                       int
	RoundWeights                                                                                           []int
	RoundCache                                                                                             *[]statetranscript.TranscriptRoundCacheEntry
}

func buildTranscriptItemsForViewEx(view *state.SessionView, opts transcriptBuildOpts) []statetranscript.TranscriptItem {
	if view == nil {
		return nil
	}
	opts.HasStopTail = view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != "done"
	opts.HasIncompleteTodos = !opts.Running && !opts.HideIncompleteTodos && cards.CountIncompleteTodos(view) > 0
	opts.RoundCache = &view.RoundCache
	return buildTranscriptItemsInternal(view.Messages, view.CompactionRuns, opts)
}

type transcriptItemBuilder struct {
	messages           []*statetranscript.ChatMessage
	compactionRuns     []session.CompactionRun
	opts               transcriptBuildOpts
	jobDescs           map[string]string
	lastUserIdx        int
	items              []statetranscript.TranscriptItem
	prevMsgTime        time.Time
	emittedRun         []bool
	lastCompletedModel string
}

type assistantSegEmitCtx struct {
	turn      int
	isTailSeg bool
}

func (b *transcriptItemBuilder) gapBefore(gap float32) float32 {
	if len(b.items) == 0 {
		return 0
	}
	return gap
}

func (b *transcriptItemBuilder) hasPendingRunBefore(maxSeq int) bool {
	if maxSeq < 0 {
		return false
	}
	for rIdx := range b.compactionRuns {
		if !b.emittedRun[rIdx] && b.compactionRuns[rIdx].AfterSeq >= 0 && b.compactionRuns[rIdx].AfterSeq <= maxSeq {
			return true
		}
	}
	return false
}

func (b *transcriptItemBuilder) emitRunsUpTo(maxSeq int) {
	for rIdx := range b.compactionRuns {
		if b.emittedRun[rIdx] {
			continue
		}
		run := b.compactionRuns[rIdx]
		if run.AfterSeq >= 0 && run.AfterSeq <= maxSeq {
			b.emittedRun[rIdx] = true
			cp := run
			b.items = append(b.items, statetranscript.TranscriptItem{
				Kind: statetranscript.ItemCompaction, Key: "cmp-" + cp.ID, TopGap: 12, Compaction: &cp,
			})
		}
	}
}

func (b *transcriptItemBuilder) emitAssistantSeg(seg []*statetranscript.ChatMessage, ec assistantSegEmitCtx) {
	if len(seg) == 0 {
		return
	}
	var pendingMembers []statetranscript.ToolGroupMember
	var pendingCat, pendingKey, pendingMergeAnchor string
	flushTools := func() {
		pendingMergeAnchor = ""
		if len(pendingMembers) == 0 {
			return
		}
		merged := cards.MergeConsecutiveBashOutputs(pendingMembers, b.jobDescs)
		b.items = append(b.items, statetranscript.TranscriptItem{
			Kind: statetranscript.ItemToolGroup, Key: "tgrp-" + pendingKey, TopGap: b.gapBefore(10),
			Turn: ec.turn, GroupKey: pendingKey, GroupMembers: merged,
		})
		pendingMembers, pendingCat, pendingKey = nil, "", ""
	}
	var thoughts []*statetranscript.ChatMessage
	settleThoughts := func() {
		for _, tm := range thoughts {
			b.items = append(b.items, statetranscript.TranscriptItem{
				Kind: statetranscript.ItemThinking, Key: fmt.Sprintf("think-%d", tm.Id), TopGap: b.gapBefore(10),
				Turn: ec.turn, Msg: tm, ThinkingLive: thinkingStillWriting(tm),
			})
		}
		thoughts = nil
	}
	callAnchorKey := func(msgID, idx int, tc *statetranscript.ToolCallEntry) string {
		if id := tc.StableKey(); id != "" {
			return fmt.Sprintf("%d-%s-%d", msgID, id, idx)
		}
		return fmt.Sprintf("%d-%s-%d", msgID, tc.Name, idx)
	}
	appendToolCalls := func(msgID int, calls []*statetranscript.ToolCallEntry) {
		for idx, tc := range calls {
			if chattools.IsQuietReferenceTool(tc) {
				continue
			}
			if chattools.IsUnclassifiedPendingTool(tc) {
				// 因为未分类 pending bash 最终只会归入可合并的 explore 或 terminal，
				// 所以提前用它为本段连续可合并工具组定锚，防止后续并行工具先上屏后因 bash 落定触发组键突变重挂。
				if len(pendingMembers) > 0 && !chattools.ToolCategoryMerges(pendingCat) {
					flushTools()
				}
				if len(pendingMembers) == 0 && pendingMergeAnchor == "" {
					pendingMergeAnchor = callAnchorKey(msgID, idx, tc)
				}
				continue
			}
			cat := chattools.ToolCategory(tc)
			merges := chattools.ToolCategoryMerges(cat)
			if len(pendingMembers) > 0 && pendingCat != cat && !(chattools.ToolCategoryMerges(pendingCat) && merges) {
				flushTools()
			}
			if len(pendingMembers) == 0 {
				// 对齐 Arc AI Chat：工具调用之前的思考行始终独立呈现在顶部（带 Plume 品牌微动效 Logo），
				// 工具胶囊 Pill 紧随其下，不再被合并吞进工具折叠标题里。
				settleThoughts()
				pendingCat = cat
				if merges && pendingMergeAnchor != "" {
					pendingKey = pendingMergeAnchor
				} else {
					pendingKey = callAnchorKey(msgID, idx, tc)
				}
				pendingMergeAnchor = ""
			} else if merges {
				pendingCat = cat
			}
			pendingMembers = append(pendingMembers, statetranscript.ToolGroupMember{Call: tc})
		}
	}

	for i := 0; i < len(seg); i++ {
		m := seg[i]
		if cards.IsBackgroundCommandDelivery(m) {
			bgBatch := []*statetranscript.ChatMessage{m}
			for i+1 < len(seg) && cards.IsBackgroundCommandDelivery(seg[i+1]) {
				i++
				bgBatch = append(bgBatch, seg[i])
			}
			if bgCall := cards.BuildBackgroundDeliveryToolCall(bgBatch); bgCall != nil {
				appendToolCalls(bgBatch[0].Id, []*statetranscript.ToolCallEntry{bgCall})
			}
			continue
		}
		isNewest := ec.isTailSeg && i == len(seg)-1
		if hasVisibleRetryRows(m) {
			settleThoughts()
			flushTools()
			b.items = append(b.items, statetranscript.TranscriptItem{
				Kind: statetranscript.ItemRetry, Key: fmt.Sprintf("retry-%d", m.Id), TopGap: b.gapBefore(8), Turn: ec.turn, Msg: m,
			})
		}
		if b.opts.ShowThinking && m.Thinking != "" {
			if len(pendingMembers) > 0 {
				pendingMembers = append(pendingMembers, statetranscript.ToolGroupMember{ThinkingMsg: m, ThinkingLive: thinkingStillWriting(m)})
			} else {
				thoughts = append(thoughts, m)
			}
		}
		if strings.TrimSpace(m.Text) != "" {
			settleThoughts()
			flushTools()
			b.items = appendReplyTranscriptItems(b.items, m, replyItemOpts{
				TopGap: b.gapBefore(12), Turn: ec.turn, IsTurnTail: isNewest,
				StripFollowup: b.opts.StripFollowup, ReplyTransform: b.opts.ReplyTransform, Messages: b.messages,
			})
		}
		if len(m.ToolCalls) > 0 {
			appendToolCalls(m.Id, m.ToolCalls)
		}
	}
	settleThoughts()
	flushTools()
}

func (b *transcriptItemBuilder) emitUserMessage(m *statetranscript.ChatMessage, msgIdx, turn int) {
	// 先挂载落在隐藏 tool_result 等前序 seq 上的压缩行；若本条是在途新消息（Seq < 0），先发射全部历史已落盘压缩行防掉底闪跳。
	if m.Seq < 0 {
		b.emitRunsUpTo(math.MaxInt)
	} else if m.Seq > 0 {
		b.emitRunsUpTo(m.Seq - 1)
	}
	showTime := !m.Steered && m.Delivery == nil && m.Peer == nil && !m.CreatedAt.IsZero() && (b.prevMsgTime.IsZero() ||
		m.CreatedAt.Sub(b.prevMsgTime) >= timeSeparatorPause ||
		!kit.SameCalendarDay(b.prevMsgTime, m.CreatedAt))
	gap := float32(24)
	if m.Steered || m.Delivery != nil || cards.IsSpawnedReportDelivery(m) {
		gap = 10
	}
	if len(b.items) == 0 {
		gap = 0
	}
	b.items = append(b.items, statetranscript.TranscriptItem{
		Kind: statetranscript.ItemUser, Key: fmt.Sprintf("user-%d", m.Id), TopGap: gap,
		Turn: turn, Msg: m, IsLastUser: msgIdx == b.lastUserIdx, ShowTimeSep: showTime,
	})
	if !m.CreatedAt.IsZero() {
		b.prevMsgTime = m.CreatedAt
	}
	if m.Seq >= 0 {
		b.emitRunsUpTo(m.Seq)
	}
}

func (b *transcriptItemBuilder) emitAssistantSpan(
	seg []*statetranscript.ChatMessage, isFinalSegOfRound bool,
	turn int, isLastRound, deferTrailingRuns bool,
) int {
	subStart, maxSegSeq := 0, -1
	baseCtx := assistantSegEmitCtx{turn: turn}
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
		needRunCut := cutSeq >= 0 && b.hasPendingRunBefore(cutSeq)
		modelChanged := tm.Done && tm.ModelID != "" && b.lastCompletedModel != "" && b.lastCompletedModel != tm.ModelID
		if (needRunCut || modelChanged) && idx > subStart {
			b.emitAssistantSeg(seg[subStart:idx], baseCtx)
			subStart = idx
		}
		if needRunCut {
			b.emitRunsUpTo(cutSeq)
		}
		if modelChanged {
			b.items = append(b.items, statetranscript.TranscriptItem{
				Kind: statetranscript.ItemModelSwitch, Key: fmt.Sprintf("msw-%d-%s", tm.Id, tm.ModelID),
				TopGap: 10, Turn: turn, FromModel: b.lastCompletedModel, ToModel: tm.ModelID,
			})
		}
		if tm.Done && tm.ModelID != "" {
			b.lastCompletedModel = tm.ModelID
		}
	}
	if subStart < len(seg) {
		tailCtx := baseCtx
		tailCtx.isTailSeg = isLastRound && isFinalSegOfRound
		b.emitAssistantSeg(seg[subStart:], tailCtx)
	}
	if maxSegSeq >= 0 {
		if isFinalSegOfRound && deferTrailingRuns {
			return maxSegSeq
		}
		b.emitRunsUpTo(maxSegSeq)
	}
	return -1
}

func (b *transcriptItemBuilder) emitRound(roundStart, roundEnd, roundIdx, turn int) {
	roundItemsStart := len(b.items)
	var roundAssts []*statetranscript.ChatMessage
	for k := roundStart; k < roundEnd; k++ {
		if !b.messages[k].Mine {
			roundAssts = append(roundAssts, b.messages[k])
		}
	}
	roundStats := cards.ComputeTurnStats(roundAssts, b.opts.Providers, b.opts.PluginProviders)
	isLastRound := roundEnd == len(b.messages)
	footerTarget := planRoundFooter(roundAssts, b.opts.Running, isLastRound)
	var deliverySettledMsg *statetranscript.ChatMessage
	if isLastRound && !b.opts.Running && !b.opts.BlockingBg && len(roundAssts) > 0 && hasTurnFileChanges(roundAssts) {
		if settledMsg, ok := roundSettledForDelivery(b.messages[roundStart:roundEnd]); ok {
			deliverySettledMsg = settledMsg
		}
	}
	deferTrailingRuns := footerTarget != nil || deliverySettledMsg != nil
	deferredRoundSeq := -1

	for k := roundStart; k < roundEnd; {
		m := b.messages[k]
		if m.Mine && !cards.IsBackgroundCommandDelivery(m) {
			b.emitUserMessage(m, k, turn)
			k++
			continue
		}
		segStart := k
		for k < roundEnd && (!b.messages[k].Mine || cards.IsBackgroundCommandDelivery(b.messages[k])) {
			if !b.messages[k].CreatedAt.IsZero() {
				b.prevMsgTime = b.messages[k].CreatedAt
			}
			k++
		}
		if def := b.emitAssistantSpan(b.messages[segStart:k], k == roundEnd, turn, isLastRound, deferTrailingRuns); def >= 0 {
			deferredRoundSeq = def
		}
	}
	// 仅在最末已结算回合存在净文件变更时挂出唯一交付卡，位于本轮回复与工具组之后、统一操作页脚之前；
	// 运行中、停在未结算工具步或存在未返回子 Agent / 运行中一次性后台命令时不挂出。
	if deliverySettledMsg != nil {
		b.items = append(b.items, statetranscript.TranscriptItem{
			Kind: statetranscript.ItemDelivery, Key: fmt.Sprintf("delivery-t%d-%d", turn, deliverySettledMsg.Id),
			TopGap: b.gapBefore(10), Turn: turn, TurnMessages: roundAssts,
		})
	}
	if footerTarget != nil {
		// 紧跟正文回复时采用 4dp 顶距（4 + 30 = 34dp），与流式运行尾槽（6 + 28 = 34dp）精确等高零跳动；
		// 紧跟交付卡或工具组等块级卡片时采用 6dp 留白保持视觉透气。
		footerGap := float32(6)
		if len(b.items) > 0 && b.items[len(b.items)-1].Kind == statetranscript.ItemReply {
			footerGap = 4
		}
		b.items = append(b.items, statetranscript.TranscriptItem{
			Kind: statetranscript.ItemFooter, Key: fmt.Sprintf("footer-%d", footerTarget.Id),
			TopGap: footerGap, Turn: turn, IsLastRound: isLastRound, Msg: footerTarget, TurnStats: roundStats,
		})
	}
	if deferredRoundSeq >= 0 {
		b.emitRunsUpTo(deferredRoundSeq)
	}
	for i := roundItemsStart; i < len(b.items); i++ {
		b.items[i].RoundIdx = roundIdx
	}
}

func (b *transcriptItemBuilder) emitRoundCached(roundStart, roundEnd, roundIdx, turn int, baseOptsSig uint64, cache *[]statetranscript.TranscriptRoundCacheEntry) {
	if cache == nil || roundEnd == len(b.messages) {
		b.emitRound(roundStart, roundEnd, roundIdx, turn)
		return
	}
	sig := computeRoundCacheSig(b, baseOptsSig, roundStart, roundEnd, roundIdx, turn)
	if roundIdx < len(*cache) && (*cache)[roundIdx].Sig == sig {
		entry := (*cache)[roundIdx]
		b.items = append(b.items, entry.Items...)
		b.prevMsgTime = entry.EndTime
		b.lastCompletedModel = entry.EndModel
		for _, rIdx := range entry.EmittedRuns {
			if rIdx >= 0 && rIdx < len(b.emittedRun) {
				b.emittedRun[rIdx] = true
			}
		}
		return
	}
	var emittedBefore []bool
	if len(b.emittedRun) > 0 {
		emittedBefore = slices.Clone(b.emittedRun)
	}
	itemsBefore := len(b.items)
	b.emitRound(roundStart, roundEnd, roundIdx, turn)
	if roundIdx >= len(*cache) {
		*cache = slices.Grow(*cache, roundIdx+1-len(*cache))[:roundIdx+1]
	}
	(*cache)[roundIdx] = statetranscript.TranscriptRoundCacheEntry{
		Sig:         sig,
		EndTime:     b.prevMsgTime,
		EndModel:    b.lastCompletedModel,
		EmittedRuns: diffEmittedRuns(emittedBefore, b.emittedRun),
		Items:       slices.Clone(b.items[itemsBefore:]),
	}
}

func buildTranscriptItemsInternal(messages []*statetranscript.ChatMessage, compactionRuns []session.CompactionRun, opts transcriptBuildOpts) []statetranscript.TranscriptItem {
	windowed := opts.WinEnd >= 0
	totalRounds := len(opts.RoundWeights)
	if windowed && totalRounds == 0 {
		totalRounds = countTranscriptRounds(messages)
	}
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if isHumanUserMsg(messages[i]) {
			lastUserIdx = i
			break
		}
	}
	estCap := max(32, len(messages)*3)
	if windowed && opts.WinEnd > opts.WinStart {
		estCap = max(32, (opts.WinEnd-opts.WinStart)*12)
	}
	b := &transcriptItemBuilder{
		messages:       messages,
		compactionRuns: compactionRuns,
		opts:           opts,
		jobDescs:       cards.CollectJobDescriptions(messages),
		lastUserIdx:    lastUserIdx,
		items:          make([]statetranscript.TranscriptItem, 0, estCap),
		emittedRun:     make([]bool, len(compactionRuns)),
	}
	var baseOptsSig uint64
	if opts.RoundCache != nil {
		baseOptsSig = computeRoundBaseOptsSig(compactionRuns, opts)
	}

	// 按非插话的用户消息切分完整回合；Steered 插话留在当前回合内不递增 turn、不切碎回合统计与唯一页脚。
	// 同时在相邻已完成助手回复切换模型时插入 ModelSwitchRow，并按 AfterSeq 挂载 CompactionRow。
	turn := 0
	emittedRounds := 0
	for roundStart, roundIdx := 0, 0; roundStart < len(messages); roundIdx++ {
		emittedRounds = roundIdx + 1
		roundEnd := roundStart + 1
		for roundEnd < len(messages) && !isRegularUserMsg(messages[roundEnd]) {
			roundEnd++
		}
		if isRegularUserMsg(messages[roundStart]) {
			turn++
		}
		if windowed && roundIdx < opts.WinStart {
			skipTranscriptRound(messages[roundStart:roundEnd], compactionRuns, b.emittedRun, &b.prevMsgTime, &b.lastCompletedModel)
			roundStart = roundEnd
			continue
		}
		if windowed && roundIdx >= opts.WinEnd {
			break
		}
		b.emitRoundCached(roundStart, roundEnd, roundIdx, turn, baseOptsSig, opts.RoundCache)
		roundStart = roundEnd
	}
	if opts.RoundCache != nil && (!windowed || opts.WinEnd >= totalRounds) && emittedRounds < len(*opts.RoundCache) {
		clear((*opts.RoundCache)[emittedRounds:])
		*opts.RoundCache = (*opts.RoundCache)[:emittedRounds]
	}
	if windowed && opts.WinEnd < totalRounds {
		return b.items
	}
	for rIdx := range compactionRuns {
		if !b.emittedRun[rIdx] {
			cp := compactionRuns[rIdx]
			b.items = append(b.items, statetranscript.TranscriptItem{
				Kind: statetranscript.ItemCompaction, Key: "cmp-" + cp.ID, TopGap: 12, RoundIdx: -1, Compaction: &cp,
			})
		}
	}
	return appendTranscriptTailIfNeeded(b.items, messages, opts.Running, opts.HasStopTail, opts.HasIncompleteTodos)
}

type (
	footerRowMeta struct {
		isLastRound, running bool
		stats                *statetranscript.TurnFooterStats
	}
	replyActionSig struct {
		last, run, hasStats bool
		stats               statetranscript.TurnFooterStats
	}
)

func replyActionSigOf(rm footerRowMeta) replyActionSig {
	sig := replyActionSig{last: rm.isLastRound, run: rm.running}
	if rm.stats != nil {
		sig.hasStats, sig.stats = true, *rm.stats
	}
	return sig
}

func snapFooterMeta(sn transcriptSnap, key string) footerRowMeta {
	item, _ := snapItemByKey(sn, key)
	return footerRowMeta{item.IsLastRound, sn.tail.Running, item.TurnStats}
}

func snapItemByKey(sn transcriptSnap, key string) (statetranscript.TranscriptItem, bool) {
	for index := len(sn.items) - 1; index >= 0; index-- {
		if sn.items[index].Key == key {
			return sn.items[index], true
		}
	}
	return statetranscript.TranscriptItem{}, false
}

func snapItemIsTurnTail(sn transcriptSnap, key string) bool {
	it, ok := snapItemByKey(sn, key)
	return ok && it.IsTurnTail
}

func makeReplyRevealCallback(readSnap func() transcriptSnap, rowKey string, msg *statetranscript.ChatMessage, lastReplyRevealed *ui.Signal[bool]) func(bool) {
	heldRev := false
	return func(rev bool) {
		sn := ui.Untrack(readSnap)
		isTail := snapItemIsTurnTail(sn, rowKey) || (msg != nil && !msg.Done)
		if !rev {
			if isTail {
				heldRev = true
				lastReplyRevealed.Set(false)
			}
			return
		}
		if isTail || (heldRev && !snapHasOtherTurnTailReply(sn, rowKey)) {
			heldRev = false
			lastReplyRevealed.Set(true)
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
		if it := sn.items[i]; it.Kind == statetranscript.ItemReply && it.IsTurnTail && it.Key != excludeKey {
			return true
		}
	}
	return false
}

// BuildTranscriptItems 按回合规则组织消息流（时间分隔、连续工作归并、重试留痕、收尾页脚、最末已结算回合交付卡与末尾状态槽）。
func BuildTranscriptItems(messages []*statetranscript.ChatMessage, running, showThinking bool) []statetranscript.TranscriptItem {
	return buildTranscriptItemsInternal(messages, nil, transcriptBuildOpts{Running: running, ShowThinking: showThinking, WinEnd: -1})
}

// BuildTranscriptItemsForView 在保留原分组规则的同时感知会话持久化的停机状态与压缩分隔行。
func BuildTranscriptItemsForView(view *state.SessionView, running, showThinking bool) []statetranscript.TranscriptItem {
	return BuildTranscriptItemsForViewWithOptions(view, running, showThinking, false)
}

// BuildTranscriptItemsForViewWithOptions 额外感知阻塞性后台任务以控制末轮交付卡延后挂出。
func BuildTranscriptItemsForViewWithOptions(view *state.SessionView, running, showThinking, blockingBg bool) []statetranscript.TranscriptItem {
	return buildTranscriptItemsForViewEx(view, transcriptBuildOpts{Running: running, ShowThinking: showThinking, BlockingBg: blockingBg, WinEnd: -1})
}

type transcriptChipRegistry struct {
	text  map[ui.Element]map[int]string
	media map[ui.Element]map[int]llm.Content
}

func newTranscriptChipRegistry() *transcriptChipRegistry {
	return &transcriptChipRegistry{
		text:  map[ui.Element]map[int]string{},
		media: map[ui.Element]map[int]llm.Content{},
	}
}

func (a *view) copyDataForTranscriptSelection(
	parts []ui.SelectedText,
	chips *transcriptChipRegistry,
	msgs locales.Messages,
) transfer.Data {
	if chips == nil {
		return display.CopyDataForSelection(parts, nil)
	}
	if len(chips.media) > 0 && a.host.Composer != nil && a.host.Composer.BuildMessageClipboardData != nil {
		var selectedImgs []llm.Content
		for _, part := range parts {
			byOff := chips.media[part.Element]
			if len(byOff) == 0 {
				continue
			}
			var matched []int
			for off := range byOff {
				if off >= part.Start && off < part.End {
					matched = append(matched, off)
				}
			}
			slices.Sort(matched)
			for _, off := range matched {
				selectedImgs = append(selectedImgs, byOff[off])
			}
		}
		if len(selectedImgs) > 0 {
			selectedText := display.FormatSelectedTexts(parts, chips.text)
			if data, ok := a.host.Composer.BuildMessageClipboardData(selectedText, selectedImgs, nil, "", msgs); ok {
				return data
			}
		}
	}
	return display.CopyDataForSelection(parts, chips.text)
}

// newTranscriptWarmer 让会话列表趁没有滚动、拖动和输出时提前搭好附近的行，附近搭完再载入更早的历史。
func newTranscriptWarmer(
	vp *statetranscript.TranscriptViewport, listEl *ui.ListElement[statetranscript.TranscriptItem, string], items func() []statetranscript.TranscriptItem,
	scrollSt *ui.ScrollState, dragging *ui.Signal[bool], snap *ui.Memo[transcriptSnap], pager *transcriptAutoPager,
) *layout.RowWarmer[statetranscript.TranscriptItem, string] {
	return layout.NewRowWarmer(layout.RowWarmerSpec[statetranscript.TranscriptItem, string]{
		List: listEl, Scroll: scrollSt, Items: items, Key: func(it statetranscript.TranscriptItem) string { return it.Key },
		Hold: func(it statetranscript.TranscriptItem) bool {
			if it.Kind == statetranscript.ItemAnchoredTurn {
				sn := ui.Untrack(snap.Get)
				return viewport.HoldsTurn(sn.turns, sn.turnAnchorMsgID, it.Turn)
			}
			return viewport.HoldsRow(it)
		},
		Idle: func() bool {
			// 刚发出的回合还钉在原位时先不搭，滚动位置保持不变；用户往上翻后再开始。
			pinned := vp.TurnAnchor.MsgID > 0 && !vp.TurnAnchor.Frozen
			return !dragging.Get() && !snap.Get().tail.Running && !pinned
		},
		More: func() bool { return pager.loadAhead(ui.Untrack(snap.Get)) },
	})
}
