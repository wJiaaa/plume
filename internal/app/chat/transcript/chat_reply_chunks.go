// chat_reply_chunks.go 管理已完成长助手回复的 Markdown 块级虚拟化切分、列表签名缓存与跨元素选区拼接。
package transcript

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

type transcriptAppFlags struct {
	blockingBg, stripFollowup, hideIncompleteTodos bool
	replyTransformVer                              uint64
	replyTransform                                 func(string) string
	providers, pluginProviders                     []llm.ProviderConfig
}

func transcriptItemsSignature(v *state.SessionView, running, showThinking bool, f transcriptAppFlags) uint64 {
	messages := v.Messages
	h := uint64(14695981039346656037)
	for _, bv := range [5]bool{running, showThinking, f.blockingBg, f.stripFollowup, f.hideIncompleteTodos} {
		h = kit.FnvMixBool(h, bv)
	}
	h = kit.FnvMixUint64(h, f.replyTransformVer)
	h = mixProviderPricingSig(h, f.providers, f.pluginProviders)
	if !running && !f.hideIncompleteTodos {
		h = kit.FnvMixUint64(h, uint64(cards.CountIncompleteTodos(v)))
	}
	if v.LastStop != nil {
		h = kit.FnvMixString(kit.FnvMixString(h, string(v.LastStop.Reason)), v.LastStop.Error)
	}
	h = kit.FnvMixUint64(h, uint64(len(v.CompactionRuns)))
	for _, r := range v.CompactionRuns {
		h = kit.FnvMixBool(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(h, r.ID), r.Status), r.Via), r.Note), r.Error), r.Manual)
		h = kit.FnvMixUint64(kit.FnvMixUint64(kit.FnvMixUint64(kit.FnvMixUint64(h, uint64(r.Retries)), uint64(r.BeforeMsgs)), uint64(r.AfterMsgs)), uint64(r.AfterSeq))
	}
	h = kit.FnvMixUint64(h, uint64(len(messages)))
	for _, m := range messages {
		h = transcriptMessageSig(h, m)
	}
	return h
}

func transcriptMessageSig(h uint64, m *statetranscript.ChatMessage) uint64 {
	if m == nil {
		return kit.FnvMixUint64(h, 0)
	}
	h = kit.FnvMixString(kit.FnvMixString(kit.FnvMixUint64(kit.FnvMixUint64(h, uint64(m.Id)), uint64(m.Seq)), m.ProviderID), m.ModelID)
	for _, bv := range [12]bool{
		m.Mine, m.Steered, m.Delivery != nil, m.Peer != nil && len(m.Peer.Letters) > 0, m.Done, m.ReplyChunkReady(),
		m.Stopped, m.Failed != "", m.PersistError != "", strings.TrimSpace(m.Text) != "", m.Thinking != "", hasVisibleRetryRows(m),
	} {
		h = kit.FnvMixBool(h, bv)
	}
	if m.Done || m.Mine {
		h = fnvMixStreamText(h, m.Text)
	}
	for _, nv := range [9]int64{
		int64(len(m.DisplayText)), int64(len(m.FileRefs)), int64(len(m.Images)), int64(len(m.ToolImages)),
		m.CreatedAt.UnixNano(), m.StartedAt.UnixNano(), m.FirstWordAt.UnixNano(), m.FinishedAt.UnixNano(),
		int64(m.OutputTokens),
	} {
		h = kit.FnvMixUint64(h, uint64(nv))
	}
	if m.Usage != nil {
		for _, uv := range [5]int64{
			int64(m.Usage.Input), int64(m.Usage.Output),
			int64(m.Usage.CacheRead), int64(m.Usage.CacheWrite), int64(m.Usage.Total),
		} {
			h = kit.FnvMixUint64(h, uint64(uv))
		}
	}
	if m.FileChanges != nil {
		h = kit.FnvMixString(kit.FnvMixUint64(h, uint64(len(m.FileChanges.IDs))), m.FileChanges.Warning)
	}
	h = kit.FnvMixUint64(h, uint64(len(m.ToolCalls)))
	for _, tc := range m.ToolCalls {
		if tc == nil {
			continue
		}
		h = kit.FnvMixString(h, tc.Id)
		h = kit.FnvMixString(h, tc.Name)
		h = kit.FnvMixString(h, chattools.ToolCategory(tc))
		h = kit.FnvMixBool(h, tc.Pending)
		h = kit.FnvMixBool(h, tc.Done)
		h = kit.FnvMixBool(h, chattools.IsUnclassifiedPendingTool(tc))
		if tc.Changes != nil {
			h = kit.FnvMixString(kit.FnvMixUint64(h, uint64(len(tc.Changes.IDs))), tc.Changes.Warning)
		}
	}
	return h
}

func mixProviderPricingSig(h uint64, providerSets ...[]llm.ProviderConfig) uint64 {
	for _, providers := range providerSets {
		h = kit.FnvMixUint64(h, uint64(len(providers)))
		for _, p := range providers {
			h = kit.FnvMixString(kit.FnvMixString(h, p.ID), p.BaseURL)
			for _, m := range p.Models {
				h = kit.FnvMixString(h, m.ModelID)
				if m.Pricing == nil {
					h = kit.FnvMixBool(h, false)
					continue
				}
				h = kit.FnvMixBool(h, true)
				h = kit.FnvMixUint64(h, math.Float64bits(m.Pricing.Input))
				h = kit.FnvMixUint64(h, math.Float64bits(m.Pricing.Output))
				if m.Pricing.CacheRead != nil {
					h = kit.FnvMixUint64(kit.FnvMixBool(h, true), math.Float64bits(*m.Pricing.CacheRead))
				}
				if m.Pricing.CacheWrite != nil {
					h = kit.FnvMixUint64(kit.FnvMixBool(h, true), math.Float64bits(*m.Pricing.CacheWrite))
				}
				h = kit.FnvMixUint64(h, uint64(len(m.Pricing.Tiers)))
				for _, tier := range m.Pricing.Tiers {
					h = kit.FnvMixUint64(h, math.Float64bits(tier.AboveTokens))
					h = kit.FnvMixUint64(h, math.Float64bits(tier.Input))
					h = kit.FnvMixUint64(h, math.Float64bits(tier.Output))
					if tier.CacheRead != nil {
						h = kit.FnvMixUint64(kit.FnvMixBool(h, true), math.Float64bits(*tier.CacheRead))
					}
					if tier.CacheWrite != nil {
						h = kit.FnvMixUint64(kit.FnvMixBool(h, true), math.Float64bits(*tier.CacheWrite))
					}
				}
			}
		}
	}
	return h
}

func (f transcriptAppFlags) buildOpts(running, showThinking bool, winStart, winEnd int, weights []int) transcriptBuildOpts {
	return transcriptBuildOpts{
		Running: running, ShowThinking: showThinking, BlockingBg: f.blockingBg,
		HideIncompleteTodos: f.hideIncompleteTodos, StripFollowup: f.stripFollowup,
		ReplyTransformVer: f.replyTransformVer, ReplyTransform: f.replyTransform,
		Providers: f.providers, PluginProviders: f.pluginProviders,
		WinStart: winStart, WinEnd: winEnd, RoundWeights: weights,
	}
}

func transcriptAppBuildFlags(a *state.App, v *state.SessionView, isChild bool) transcriptAppFlags {
	if a == nil || v == nil {
		return transcriptAppFlags{}
	}
	f := transcriptAppFlags{
		blockingBg:          cards.HasBlockingBackgroundWork(a, v.Id),
		stripFollowup:       !isChild && a.NativeUIEnabled(),
		hideIncompleteTodos: !isChild && cards.HasVisiblePlanCard(a, v, v.Id),
		providers:           a.Providers,
		pluginProviders:     a.PluginProviders,
	}
	if f.stripFollowup && v.Id != "" {
		if sum, ok := a.FindSession(v.Id); ok && sum.IsChild() {
			f.stripFollowup = false
		}
	}
	if a.PluginRules.HasReplyTransforms() {
		f.replyTransformVer = a.PluginRules.ReplyTransformVersion()
		f.replyTransform = a.PluginRules.ApplyReplyTransforms
	}
	return f
}

// SessionTranscriptItemsCachedForApp 结合会话后台阻塞任务状态、子窗格标记与插件启用态返回按签名缓存的对话流条目列表。
func SessionTranscriptItemsCachedForApp(a *state.App, v *state.SessionView, running, showThinking, isChild bool) []statetranscript.TranscriptItem {
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, transcriptAppBuildFlags(a, v, isChild))
}

func stripTranscriptItems(
	items []statetranscript.TranscriptItem,
	running bool,
) ([]statetranscript.TranscriptItem, map[string]statetranscript.TranscriptToolGroupMeta, statetranscript.TranscriptTailMeta) {
	groupCount := 0
	for i := range items {
		if items[i].Kind == statetranscript.ItemToolGroup {
			groupCount++
		}
	}
	groups := make(map[string]statetranscript.TranscriptToolGroupMeta, groupCount)
	stripped := make([]statetranscript.TranscriptItem, len(items))
	tail := statetranscript.TranscriptTailMeta{Running: running}
	for i, it := range items {
		row := it
		if it.Kind == statetranscript.ItemToolGroup {
			groups[it.GroupKey] = statetranscript.TranscriptToolGroupMeta{Members: it.GroupMembers, TailLive: it.SessionActive}
			row.GroupMembers = nil
		}
		if it.Kind == statetranscript.ItemTail || it.HasTail {
			tail = statetranscript.TranscriptTailMeta{TurnMsgs: it.TurnMessages, LastReply: it.LastReplyMsg, Running: it.SessionActive}
			row.TurnMessages = nil
			row.LastReplyMsg = nil
		}
		row.HasTail = false
		row.SessionActive = false
		row.ThinkingLive = false
		row.IsLastUser = false
		row.IsTurnTail = false
		row.IsLastRound = false
		row.TurnStats = nil
		stripped[i] = row
	}
	return stripped, groups, tail
}

// sessionTranscriptItemsWindowedForApp 按视口回合窗口（轮数 + 字符预算双上限）构建并缓存对话流条目，跳过窗外前置回合的 Markdown 拆块解析。
func sessionTranscriptItemsWindowedForApp(
	a *state.App,
	v *state.SessionView,
	vp *statetranscript.TranscriptViewport,
	running, showThinking, isChild bool,
) (items []statetranscript.TranscriptItem, startRound, endRound, totalRounds int, roundWeights []int) {
	if v == nil {
		return nil, 0, 0, 0, nil
	}
	roundWeights = transcriptRoundWeightsCached(v)
	totalRounds = len(roundWeights)
	f := transcriptAppBuildFlags(a, v, isChild)
	if vp == nil {
		return sessionTranscriptItemsCachedWithBg(v, running, showThinking, f), 0, totalRounds, totalRounds, roundWeights
	}
	vp.WindowTotalTurns = totalRounds
	if vp.Window.End > 0 && vp.Window.End >= totalRounds {
		vp.Window.End = 0
	}
	startRound, endRound = vp.Window.BoundsForWeights(roundWeights)
	sig := transcriptItemsSignature(v, running, showThinking, f)
	if vp.WindowCacheValid && vp.WindowCacheSig == sig && vp.WindowCacheCount == len(v.Messages) &&
		vp.WindowCacheStart == startRound && vp.WindowCacheEnd == endRound && vp.WindowCacheTotal == totalRounds {
		return vp.WindowCacheItems[:len(vp.WindowCacheItems):len(vp.WindowCacheItems)], startRound, endRound, totalRounds, roundWeights
	}
	items = buildTranscriptItemsForViewEx(v, f.buildOpts(running, showThinking, startRound, endRound, roundWeights))
	stripped, groups, tail := stripTranscriptItems(items, running)
	vp.WindowCacheItems = items
	vp.WindowCacheStripped = stripped
	vp.WindowCacheGroups = groups
	vp.WindowCacheTail = tail
	vp.WindowCacheSig = sig
	vp.WindowCacheCount = len(v.Messages)
	vp.WindowCacheStart = startRound
	vp.WindowCacheEnd = endRound
	vp.WindowCacheTotal = totalRounds
	vp.WindowCacheValid = true
	return items[:len(items):len(items)], startRound, endRound, totalRounds, roundWeights
}

func sessionTranscriptItemsCachedWithBg(v *state.SessionView, running, showThinking bool, f transcriptAppFlags) []statetranscript.TranscriptItem {
	sig := transcriptItemsSignature(v, running, showThinking, f)
	if v.TranscriptCacheValid && v.TranscriptCacheSig == sig && v.TranscriptCacheCount == len(v.Messages) {
		return v.TranscriptCacheItems[:len(v.TranscriptCacheItems):len(v.TranscriptCacheItems)]
	}
	items := buildTranscriptItemsForViewEx(v, f.buildOpts(running, showThinking, 0, -1, nil))
	v.TranscriptCacheItems = items
	v.TranscriptCacheSig = sig
	v.TranscriptCacheCount = len(v.Messages)
	v.TranscriptCacheValid = true
	return items[:len(items):len(items)]
}

type replyItemOpts struct {
	TopGap                    float32
	Turn                      int
	IsTurnTail, StripFollowup bool
	ReplyTransform            func(string) string
}

// appendReplyTranscriptItems 把单条助手正文消息追加为 1 行（短/流式回复）或多个块级虚拟化行（长已完成回复）。
func appendReplyTranscriptItems(items []statetranscript.TranscriptItem, m *statetranscript.ChatMessage, opts replyItemOpts) []statetranscript.TranscriptItem {
	src := m.Text
	if opts.StripFollowup && len(m.ToolCalls) == 0 {
		src = workflow.ResolveReplyTail(src).DisplayText
	}
	if opts.ReplyTransform != nil {
		src = opts.ReplyTransform(src)
	}
	if doc := m.SettledReplyDocFor(src); doc != nil {
		for idx, n := 0, doc.ChunkCount(); idx < n; idx++ {
			rowGap, isLast := float32(0), idx == n-1
			if idx == 0 {
				rowGap = opts.TopGap
			}
			items = append(items, statetranscript.TranscriptItem{
				Kind: statetranscript.ItemReply, Key: fmt.Sprintf("reply-%d-c%d", m.Id, idx), TopGap: rowGap,
				Turn: opts.Turn, Msg: m, ReplyDoc: doc, ReplyChunkIdx: idx, IsTurnTail: isLast && opts.IsTurnTail,
			})
		}
		return items
	}
	return append(items, statetranscript.TranscriptItem{
		Kind: statetranscript.ItemReply, Key: fmt.Sprintf("reply-%d", m.Id), TopGap: opts.TopGap,
		Turn: opts.Turn, Msg: m, ReplyChunkIdx: -1, IsTurnTail: opts.IsTurnTail,
	})
}

// buildReplyChunkSegmentFor 渲染已拆块长回复中的单个分块，使用目标窗格独占 Markdown 选项槽。
func (a *view) buildReplyChunkSegmentFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	m *statetranscript.ChatMessage,
	doc *markdown.PreparedDocument,
	chunkIdx int,
) {
	col := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msg-%d-c%d", m.Id, chunkIdx))).Style(s.Width(s.Fill))
	cwd := a.paneCWD(cp, view)
	col.Children(func() {
		suppressed := cp != nil && cp.Child.FilterReplyText != nil && strings.TrimSpace(cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), m.Text)) == ""
		if !suppressed {
			msgOpts := chatmd.OptionsForPane(a.app, a.host.Markdown, cp, theme.Peek(), cwd, m.Id, chatmd.KindReply)
			markdown.ViewChunk(doc, chunkIdx, msgOpts).Key(paneScopedKey(cp, fmt.Sprintf("md-%d-c%d", m.Id, chunkIdx)))
		}
	})
}

// planRoundFooter 判断单回合统一操作页脚（ItemFooter）的归属回复消息（Align Run.closes）。
func planRoundFooter(roundAssts []*statetranscript.ChatMessage, running, isLastRound bool) *statetranscript.ChatMessage {
	if running && isLastRound {
		return nil
	}
	for k := len(roundAssts) - 1; k >= 0; k-- {
		if replySettled(roundAssts[k]) {
			if strings.TrimSpace(roundAssts[k].Text) != "" {
				return roundAssts[k]
			}
			return nil
		}
	}
	return nil
}

func replySettled(m *statetranscript.ChatMessage) bool {
	return m.Done && (len(m.ToolCalls) == 0 || m.Stopped || m.Failed != "")
}
func hasVisibleRetryRows(m *statetranscript.ChatMessage) bool {
	if m == nil || (m.Retry == nil && len(m.Retries) == 0) {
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

func hasTurnFileChanges(turnMsgs []*statetranscript.ChatMessage) bool {
	for _, m := range turnMsgs {
		if m.FileChanges != nil && len(m.FileChanges.IDs) > 0 {
			return true
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && tc.Changes != nil && len(tc.Changes.IDs) > 0 {
				return true
			}
		}
	}
	return false
}

func (a *view) canUseNativeUIFor(view *state.SessionView, cp *pane.ChatPane, m *statetranscript.ChatMessage) bool {
	if m == nil || m.Mine || !a.app.NativeUIEnabled() || (cp != nil && cp.IsChild()) {
		return false
	}
	if sid := paneSessionID(cp, view); sid != "" {
		if sum, ok := a.app.FindSession(sid); ok && sum.IsChild() {
			return false
		}
	}
	return true
}

func (a *view) shouldHideFollowupFor(view *state.SessionView, cp *pane.ChatPane, m *statetranscript.ChatMessage) bool {
	return a.canUseNativeUIFor(view, cp, m) && len(m.ToolCalls) == 0
}

// formatMessageForCopy 生成消息复制文本：用户气泡返回干净 SpokenText；顶层助手回复在插件启用时转换 ```ui 块并剥离无工具回复的 :followup[…]。
func (a *view) formatMessageForCopy(view *state.SessionView, cp *pane.ChatPane, m *statetranscript.ChatMessage) string {
	if m == nil {
		return ""
	}
	if m.Mine {
		return paneUserText(cp, m)
	}
	text := m.Text
	if a.shouldHideFollowupFor(view, cp, m) {
		text = workflow.ResolveReplyTail(text).DisplayText
	}
	if a.canUseNativeUIFor(view, cp, m) {
		states := nativeUIStatesByIndexForMessage(view, m)
		text = nativeui.RenderMarkdownForCopyAtLine(text, func(line int) *nativeui.BlockState { return states[line] })
	}
	return workflow.RenderChoicesForCopy(text)
}

// roundSettledForDelivery 判断回合末尾是否已真正结算，含紧跟已结算回答之后的静默 todo_write 补勾步。
func roundSettledForDelivery(roundMsgs []*statetranscript.ChatMessage) (*statetranscript.ChatMessage, bool) {
	if len(roundMsgs) == 0 {
		return nil, false
	}
	last := roundMsgs[len(roundMsgs)-1]
	if last == nil || last.Mine {
		return nil, false
	}
	if replySettled(last) {
		return last, true
	}
	if isSilentCompletedTodoTick(last) && len(roundMsgs) >= 2 {
		if prev := roundMsgs[len(roundMsgs)-2]; prev != nil && !prev.Mine && replySettled(prev) {
			return prev, true
		}
	}
	return nil, false
}

func isSilentCompletedTodoTick(m *statetranscript.ChatMessage) bool {
	if m == nil || m.Mine || !m.Done || m.Stopped || m.Failed != "" || strings.TrimSpace(m.Text) != "" || len(m.ToolCalls) == 0 {
		return false
	}
	for _, tc := range m.ToolCalls {
		if tc == nil || tc.Name != "todo_write" || !tc.Done {
			return false
		}
	}
	return true
}

type (
	liveToolGroup  = statetranscript.TranscriptToolGroupMeta
	liveTailState  = statetranscript.TranscriptTailMeta
	transcriptSnap struct {
		items, listItems                  []statetranscript.TranscriptItem
		groups                            map[string]liveToolGroup
		taskGroups                        map[string][]TaskCapsuleItem
		tail                              liveTailState
		startRound, endRound, totalRounds int
		roundWeights                      []int
		hasLater, holding                 bool
		slack                             float32
		anchoredItems                     []statetranscript.TranscriptItem
		turnAnchorIdx                     int
		turnAnchorMsgID                   int
		turnMinH                          float32
	}
)

// filterChildSuppressedTranscriptItems 剔除被子会话 FilterReplyText 去重清空的已完成回复（含多块拆分的全部 ItemReply）
// 及对应独立 ItemFooter，防止空行外层 TopGap/ChunkTopGap 在工具胶囊与回报卡片之间撑出空白；
// 同时保全被剔除行上原本内嵌的 HasTail 尾槽，且绝不原地修改缓存切片。
func filterChildSuppressedTranscriptItems(view *state.SessionView, cp *pane.ChatPane, items []statetranscript.TranscriptItem) []statetranscript.TranscriptItem {
	if cp == nil || cp.Child.FilterReplyText == nil || len(items) == 0 {
		return items
	}
	suppressedByID := make(map[int]bool, 2)
	isSuppressed := func(m *statetranscript.ChatMessage) bool {
		if m == nil || !m.Done || m.Peer != nil || m.Delivery != nil {
			return false
		}
		if v, cached := suppressedByID[m.Id]; cached {
			return v
		}
		v := isChildSuppressedReply(view, cp, m)
		suppressedByID[m.Id] = v
		return v
	}
	dropAny := false
	for i := range items {
		it := items[i]
		if (it.Kind == statetranscript.ItemReply || it.Kind == statetranscript.ItemFooter) && isSuppressed(it.Msg) {
			dropAny = true
			break
		}
	}
	if !dropAny {
		return items
	}
	out := make([]statetranscript.TranscriptItem, 0, len(items))
	var detachedTail *statetranscript.TranscriptItem
	for i := range items {
		it := items[i]
		if (it.Kind == statetranscript.ItemReply || it.Kind == statetranscript.ItemFooter) && isSuppressed(it.Msg) {
			if it.HasTail {
				if tail, ok := detachEmbeddedTail(&it); ok {
					detachedTail = &tail
				}
			}
			continue
		}
		out = append(out, it)
	}
	if len(out) > 0 && out[0].Key != items[0].Key {
		out[0].TopGap = 0
	}
	if detachedTail != nil {
		out = appendOrEmbedTranscriptTail(out, detachedTail.TurnMessages, detachedTail.LastReplyMsg, detachedTail.SessionActive)
	}
	return out
}

func (a *view) computeTranscriptSnap(
	view *state.SessionView,
	cp *pane.ChatPane,
	vp *statetranscript.TranscriptViewport,
	scrollSt *ui.ScrollState,
	sid, sessionKey string,
	isChild bool,
	now time.Time,
	slackMeasured float32,
) transcriptSnap {
	return a.computeTranscriptSnapWithCache(view, cp, vp, scrollSt, sid, sessionKey, isChild, now, slackMeasured, nil, viewport.TurnAnchorInputs{})
}

func resolveSnapStrippedAndGroups(
	vp *statetranscript.TranscriptViewport,
	items []statetranscript.TranscriptItem,
	baseLen int,
	baseUnmodified, running bool,
) ([]statetranscript.TranscriptItem, map[string]liveToolGroup, liveTailState) {
	if !baseUnmodified || vp == nil || len(vp.WindowCacheStripped) != baseLen {
		return stripTranscriptItems(items, running)
	}
	baseStripped := vp.WindowCacheStripped[:baseLen:baseLen]
	tail := vp.WindowCacheTail
	tail.Running = running
	if len(items) == baseLen {
		return baseStripped, vp.WindowCacheGroups, tail
	}
	stripped := make([]statetranscript.TranscriptItem, len(items))
	copy(stripped, baseStripped)
	stripped[len(items)-1] = items[len(items)-1]
	return stripped, vp.WindowCacheGroups, tail
}

func (a *view) computeTranscriptSnapWithCache(
	view *state.SessionView,
	cp *pane.ChatPane,
	vp *statetranscript.TranscriptViewport,
	scrollSt *ui.ScrollState,
	sid, sessionKey string,
	isChild bool,
	now time.Time,
	slackMeasured float32,
	taskGroupCache *TaskCapsuleGroupCache,
	anchorIn viewport.TurnAnchorInputs,
) transcriptSnap {
	items, startRound, endRound, totalRounds, roundWeights := sessionTranscriptItemsWindowedForApp(a.app, view, vp, view.Cancel != nil, a.app.Prefs.ShowThinking(), isChild)
	baseLen, baseUnmodified := len(items), vp != nil && vp.WindowCacheValid
	if isChild && cp != nil && cp.Child.FilterReplyText != nil {
		filtered := filterChildSuppressedTranscriptItems(view, cp, items)
		baseUnmodified = baseUnmodified && len(filtered) == len(items) && (len(filtered) == 0 || &filtered[0] == &items[0])
		items = filtered
	}
	hasLater := endRound < totalRounds
	var statusGroups map[string][]string
	var taskGroups map[string][]TaskCapsuleItem
	hasConvCards := !isChild && a.host.HasConversationCards != nil && a.host.HasConversationCards(sid)
	if !hasLater && (hasConvCards || (isChild && cp.Child.RenderTurnFooter != nil)) {
		items = spliceTranscriptBeforeTail(items, statetranscript.TranscriptItem{Kind: statetranscript.ItemConversationCard, Key: "plugin-conv-cards-" + sessionKey, RoundIdx: -1})
		baseUnmodified = false
	}
	if !isChild && a.host.TaskProjection != nil {
		if roundGrps, spliceGrps := taskGroupCache.Resolve(a.host.TaskProjection, sid, view.Messages); len(spliceGrps) > 0 {
			items, statusGroups = cards.SpliceAgentStatusGroups(items, sessionKey, startRound, endRound, hasLater, spliceGrps)
			items = ensureFooterAfterAgentStatus(items)
			taskGroups = mapTaskGroupsByRowKey(sessionKey, roundGrps, statusGroups)
			baseUnmodified = false
		}
	}
	keepTodo := !hasLater && !isChild && (cards.ShouldEmbedPlanInTranscript(a.app, view, sid) ||
		a.app.AgentRuntime.Workflow.IsTranscriptPlanAlive(sessionKey))
	if keepTodo {
		items = cards.SpliceUnifiedPlanInContext(items, statetranscript.TranscriptItem{Kind: statetranscript.ItemTodoCard, Key: "unified-plan-" + sessionKey, RoundIdx: -1})
		baseUnmodified = false
	}
	if !hasLater && cp != nil && cp.WatchInlineRequestHost() && chattools.HasInlineRequestOrExitingFor(a.app, cp) {
		items = append(items, statetranscript.TranscriptItem{Kind: statetranscript.ItemInlineRequest, Key: "inline-request-" + sessionKey, TopGap: 8, RoundIdx: -1})
		baseUnmodified = false
	}
	holding := now.Before(vp.HoldUntil)
	turnRes := viewport.ReconcileTurnAnchorSnap(vp, scrollSt, items, hasLater, holding, anchorIn)
	if !now.Before(vp.SlackHoldUntil) && vp.Slack > 0 {
		needed := float32(0)
		if slackMeasured > 0 && kit.ScrollY(scrollSt) > 0.5 && kit.ScrollMaxY(scrollSt) > 0.5 {
			needed = max(0, kit.ScrollY(scrollSt)-kit.ScrollMaxY(scrollSt)+slackMeasured)
		}
		if vp.Slack = min(vp.Slack, needed); vp.Slack < 0.5 {
			vp.Slack = 0
		}
	}
	slackIdx := len(items)
	if vp.Slack > 0.5 {
		items = append(items, statetranscript.TranscriptItem{Kind: statetranscript.ItemSlack, Key: "transcript-slack", RoundIdx: -1})
	}
	// 剥离全部非身份易变元数据改由 snapMemo 响应式读取，保证 ui.List/ui.For 在流式与跨步全周期 0 销毁 0 重建；
	// 常规未拼接帧直接复用 WindowCache 中的基础剥离切片与工具组映射，消除 Meta 刷新时的整表拷贝。
	stripped, groups, tail := resolveSnapStrippedAndGroups(vp, items, baseLen, baseUnmodified, view.Cancel != nil)
	listItems := stripped
	var anchoredItems []statetranscript.TranscriptItem
	turnAnchorMsgID := 0
	if turnRes.AnchorIdx > 0 && turnRes.AnchorIdx < slackIdx {
		turnAnchorMsgID = vp.TurnAnchor.MsgID
		anchoredItems = stripped[turnRes.AnchorIdx:slackIdx:slackIdx]
		listItems = make([]statetranscript.TranscriptItem, 0, turnRes.AnchorIdx+1+(len(stripped)-slackIdx))
		listItems = append(listItems, stripped[:turnRes.AnchorIdx]...)
		listItems = append(listItems, statetranscript.TranscriptItem{
			Kind:     statetranscript.ItemAnchoredTurn,
			Key:      fmt.Sprintf("turn-anchor-%d", turnAnchorMsgID),
			RoundIdx: items[turnRes.AnchorIdx].RoundIdx,
		})
		if slackIdx < len(stripped) {
			listItems = append(listItems, stripped[slackIdx:]...)
		}
	}
	return transcriptSnap{
		items: items, listItems: listItems, anchoredItems: anchoredItems, groups: groups,
		taskGroups: taskGroups, tail: tail, startRound: startRound, endRound: endRound,
		totalRounds: totalRounds, roundWeights: roundWeights, hasLater: hasLater,
		holding: holding, slack: vp.Slack, turnAnchorIdx: turnRes.AnchorIdx, turnAnchorMsgID: turnAnchorMsgID, turnMinH: turnRes.MinHeight,
	}
}
