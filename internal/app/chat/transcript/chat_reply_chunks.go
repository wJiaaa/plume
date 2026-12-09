// chat_reply_chunks.go 管理已完成长助手回复的 Markdown 块级虚拟化切分、列表签名缓存与跨元素选区拼接。
package transcript

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

func transcriptItemsSignature(v *state.SessionView, running, showThinking, blockingBg, stripFollowup bool, replyTransformVer uint64) uint64 {
	messages := v.Messages
	h := kit.FnvMixUint64(kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(14695981039346656037, running), showThinking), blockingBg), stripFollowup), replyTransformVer)
	if !running {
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
		h = kit.FnvMixString(kit.FnvMixUint64(kit.FnvMixUint64(h, uint64(m.Id)), uint64(m.Seq)), m.ModelID)
		for _, bv := range [10]bool{m.Mine, m.Steered, m.Delivery != nil, m.Done, m.ReplyChunkReady(), m.Stopped, m.Failed != "", strings.TrimSpace(m.Text) != "", m.Thinking != "", hasVisibleRetryRows(m)} {
			h = kit.FnvMixBool(h, bv)
		}
		if m.Done || m.Mine {
			h = kit.FnvMixUint64(h, uint64(len(m.Text)))
		}
		for _, nv := range [9]int64{int64(len(m.DisplayText)), int64(len(m.FileRefs)), int64(len(m.Images)), int64(len(m.ToolImages)), m.CreatedAt.UnixNano(), m.StartedAt.UnixNano(), m.FirstWordAt.UnixNano(), m.FinishedAt.UnixNano(), int64(m.OutputTokens)} {
			h = kit.FnvMixUint64(h, uint64(nv))
		}
		if m.FileChanges != nil {
			h = kit.FnvMixString(kit.FnvMixUint64(h, uint64(len(m.FileChanges.IDs))), m.FileChanges.Warning)
		}
		h = kit.FnvMixUint64(h, uint64(len(m.ToolCalls)))
		for _, tc := range m.ToolCalls {
			h = kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixString(kit.FnvMixString(kit.FnvMixString(h, tc.Id), tc.Name), chattools.ToolCategory(tc)), tc.Pending), tc.Done), chattools.IsUnclassifiedPendingTool(tc))
			if tc.Changes != nil {
				h = kit.FnvMixString(kit.FnvMixUint64(h, uint64(len(tc.Changes.IDs))), tc.Changes.Warning)
			}
		}
	}
	return h
}

// SessionTranscriptItemsCached 返回按签名缓存的对话流虚拟化条目列表。
func SessionTranscriptItemsCached(v *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, false, false, 0, nil)
}
func transcriptAppBuildFlags(a *state.App, v *state.SessionView, isChild bool) (blockingBg, stripFollowup bool, replyTransformVer uint64, replyTransform func(string) string) {
	if a == nil || v == nil {
		return false, false, 0, nil
	}
	blockingBg, stripFollowup = cards.HasBlockingBackgroundWork(a, v.Id), !isChild && a.IsNativeUIPluginEnabled()
	if stripFollowup && v.Id != "" {
		if sum, ok := a.FindSession(v.Id); ok && (sum.IsSubsession() || sum.IsChild()) {
			stripFollowup = false
		}
	}
	if a.PluginSurfaces != nil && a.PluginSurfaces.HasReplyTransforms() {
		replyTransformVer, replyTransform = a.PluginSurfaces.ReplyTransformVersion(), a.PluginSurfaces.ApplyReplyTransforms
	}
	return blockingBg, stripFollowup, replyTransformVer, replyTransform
}

// SessionTranscriptItemsCachedForApp 结合会话后台阻塞任务状态、子窗格标记与插件启用态返回按签名缓存的对话流条目列表。
func SessionTranscriptItemsCachedForApp(a *state.App, v *state.SessionView, running, showThinking, isChild bool) []state.TranscriptItem {
	blockingBg, stripFollowup, rtVer, rtFn := transcriptAppBuildFlags(a, v, isChild)
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, blockingBg, stripFollowup, rtVer, rtFn)
}

// sessionTranscriptItemsWindowedForApp 按视口回合窗口（轮数 + 字符预算双上限）构建并缓存对话流条目，跳过窗外前置回合的 Markdown 拆块解析。
func sessionTranscriptItemsWindowedForApp(a *state.App, v *state.SessionView, vp *state.TranscriptViewport, running, showThinking, isChild bool) (items []state.TranscriptItem, startRound, endRound, totalRounds int, roundWeights []int) {
	if v == nil {
		return nil, 0, 0, 0, nil
	}
	roundWeights = transcriptRoundWeightsCached(v)
	totalRounds = len(roundWeights)
	blockingBg, stripFollowup, rtVer, rtFn := transcriptAppBuildFlags(a, v, isChild)
	if vp == nil {
		return sessionTranscriptItemsCachedWithBg(v, running, showThinking, blockingBg, stripFollowup, rtVer, rtFn), 0, totalRounds, totalRounds, roundWeights
	}
	vp.WindowTotalTurns = totalRounds
	if vp.Window.End > 0 && vp.Window.End >= totalRounds {
		vp.Window.End = 0
	}
	startRound, endRound = vp.Window.BoundsForWeights(roundWeights)
	sig := transcriptItemsSignature(v, running, showThinking, blockingBg, stripFollowup, rtVer)
	if vp.WindowCacheValid && vp.WindowCacheSig == sig && vp.WindowCacheCount == len(v.Messages) &&
		vp.WindowCacheStart == startRound && vp.WindowCacheEnd == endRound && vp.WindowCacheTotal == totalRounds {
		return vp.WindowCacheItems[:len(vp.WindowCacheItems):len(vp.WindowCacheItems)], startRound, endRound, totalRounds, roundWeights
	}
	items = buildTranscriptItemsForViewEx(v, transcriptBuildOpts{Running: running, ShowThinking: showThinking, BlockingBg: blockingBg, StripFollowup: stripFollowup, ReplyTransform: rtFn, WinStart: startRound, WinEnd: endRound, RoundWeights: roundWeights})
	vp.WindowCacheItems, vp.WindowCacheSig, vp.WindowCacheCount = items, sig, len(v.Messages)
	vp.WindowCacheStart, vp.WindowCacheEnd, vp.WindowCacheTotal, vp.WindowCacheValid = startRound, endRound, totalRounds, true
	return items[:len(items):len(items)], startRound, endRound, totalRounds, roundWeights
}
func sessionTranscriptItemsCachedWithBg(v *state.SessionView, running, showThinking, blockingBg, stripFollowup bool, rtVer uint64, rtFn func(string) string) []state.TranscriptItem {
	sig := transcriptItemsSignature(v, running, showThinking, blockingBg, stripFollowup, rtVer)
	if v.TranscriptCacheValid && v.TranscriptCacheSig == sig && v.TranscriptCacheCount == len(v.Messages) {
		return v.TranscriptCacheItems[:len(v.TranscriptCacheItems):len(v.TranscriptCacheItems)]
	}
	items := buildTranscriptItemsForViewEx(v, transcriptBuildOpts{Running: running, ShowThinking: showThinking, BlockingBg: blockingBg, StripFollowup: stripFollowup, ReplyTransform: rtFn, WinEnd: -1})
	v.TranscriptCacheItems, v.TranscriptCacheSig, v.TranscriptCacheCount, v.TranscriptCacheValid = items, sig, len(v.Messages), true
	return items[:len(items):len(items)]
}
func joinSelectedTexts(parts []ui.SelectedText) string {
	return display.FormatSelectedTexts(parts, nil)
}

type replyItemOpts struct {
	TopGap                                 float32
	Turn, UserSeq                          int
	IsLastRound                            bool
	ShowActions, IsTurnTail, StripFollowup bool
	ReplyTransform                         func(string) string
	Stats                                  *state.TurnFooterStats
}

// appendReplyTranscriptItems 把单条助手正文消息追加为 1 行（短/流式回复）或多个块级虚拟化行（长已完成回复）。
func appendReplyTranscriptItems(items []state.TranscriptItem, m *state.ChatMessage, opts replyItemOpts) []state.TranscriptItem {
	src := m.Text
	if opts.StripFollowup && len(m.ToolCalls) == 0 {
		src = nativeui.StripFollowup(src)
	}
	if opts.ReplyTransform != nil {
		src = opts.ReplyTransform(src)
	}
	if doc := m.SettledReplyDocFor(src); doc != nil {
		for idx, n := 0, doc.ChunkCount(); idx < n; idx++ {
			rowGap, isLast, rowStats := float32(0), idx == n-1, (*state.TurnFooterStats)(nil)
			if idx == 0 {
				rowGap = opts.TopGap
			}
			if isLast {
				rowStats = opts.Stats
			}
			items = append(items, state.TranscriptItem{
				Kind: state.ItemReply, Key: fmt.Sprintf("reply-%d-c%d", m.Id, idx), TopGap: rowGap,
				Turn: opts.Turn, UserSeq: opts.UserSeq, IsLastRound: opts.IsLastRound, Msg: m,
				ReplyDoc: doc, ReplyChunkIdx: idx, ShowActions: isLast && opts.ShowActions, IsTurnTail: isLast && opts.IsTurnTail, TurnStats: rowStats,
			})
		}
		return items
	}
	return append(items, state.TranscriptItem{
		Kind: state.ItemReply, Key: fmt.Sprintf("reply-%d", m.Id), TopGap: opts.TopGap,
		Turn: opts.Turn, UserSeq: opts.UserSeq, IsLastRound: opts.IsLastRound, Msg: m,
		ReplyChunkIdx: -1, ShowActions: opts.ShowActions, IsTurnTail: opts.IsTurnTail, TurnStats: opts.Stats,
	})
}

// buildReplyChunkSegmentFor 渲染已拆块长回复中的单个分块，使用目标窗格独占 Markdown 选项槽并响应式挂载操作栏。
func (a *view) buildReplyChunkSegmentFor(view *state.SessionView, cp *pane.ChatPane, mdOpts *markdown.Options, m *state.ChatMessage, doc *markdown.PreparedDocument, chunkIdx int, rowKey string, readSnap func() transcriptSnap, turnHovered func() bool, p theme.Palette) {
	col := ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("msg-%d-c%d", m.Id, chunkIdx))).Style(s.Width(s.Fill), s.Gap(4))
	colHovered := ui.NewSignal(false)
	col.OnHover(colHovered.Set)
	cwd := a.paneCWD(cp, view)
	col.Children(func() {
		suppressed := cp != nil && cp.Child.FilterReplyText != nil && strings.TrimSpace(cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), m.Text)) == ""
		if !suppressed {
			chatmd.ConfigureMarkdownOptionsForPane(a.App, a.host.Markdown, cp, mdOpts, p, cwd, m.Id, chatmd.KindReply)
			markdown.ViewChunk(doc, chunkIdx, mdOpts).Key(paneScopedKey(cp, fmt.Sprintf("md-%d-c%d", m.Id, chunkIdx)))
			if strings.TrimSpace(m.Text) != "" {
				ui.DynamicOn(func() replyActionSig { return replyActionSigOf(snapReplyMeta(readSnap(), rowKey)) }, func(sig replyActionSig) {
					if sig.show {
						rm := ui.Untrack(func() replyRowMeta { return snapReplyMeta(readSnap(), rowKey) })
						a.buildReplyActionsFor(view, cp, m, col, colHovered.Get, rm.userSeq, rm.isLastRound, turnHovered, rm.stats, rm.running, p)
					}
				})
			}
		}
	})
}

// planRoundFooter 判断单回合的操作页脚挂点与是否独立成行（Align Run.closes / Run.trailer）。
func planRoundFooter(roundAssts []*state.ChatMessage, running, isLastRound bool) (target *state.ChatMessage, trailer bool) {
	if running && isLastRound {
		return nil, false
	}
	footerIdx := -1
	for k := len(roundAssts) - 1; k >= 0; k-- {
		if replySettled(roundAssts[k]) {
			if strings.TrimSpace(roundAssts[k].Text) != "" {
				target, footerIdx = roundAssts[k], k
			}
			break
		}
	}
	if footerIdx < 0 {
		return nil, false
	}
	for _, later := range roundAssts[footerIdx:] {
		if len(later.ToolCalls) > 0 {
			return target, true
		}
	}
	return target, false
}

// replySettled 对齐旧 Plume turns.ts settled：这条回复停在了这里（正常答完、出错、被停下），而不是还在写或交给了工具。
func replySettled(m *state.ChatMessage) bool {
	return m.Done && (len(m.ToolCalls) == 0 || m.Stopped || m.Failed != "")
}

// thinkingStillWriting 对齐旧 Plume turn-blocks.ts thinkingLive：推理还在写，后面什么都还没有。
func thinkingStillWriting(m *state.ChatMessage) bool {
	return !m.Done && strings.TrimSpace(m.Text) == "" && len(m.ToolCalls) == 0
}

func hasVisibleRetryRows(m *state.ChatMessage) bool {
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

func hasTurnFileChanges(turnMsgs []*state.ChatMessage) bool {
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

func (a *view) canUseNativeUIFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
	if m == nil || m.Mine || !a.IsNativeUIPluginEnabled() || (cp != nil && cp.IsChild()) {
		return false
	}
	if sid := paneSessionID(cp, view); sid != "" {
		if sum, ok := a.FindSession(sid); ok && (sum.IsSubsession() || sum.IsChild()) {
			return false
		}
	}
	return true
}

func (a *view) shouldHideFollowupFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
	return a.canUseNativeUIFor(view, cp, m) && len(m.ToolCalls) == 0
}

// formatMessageForCopy 生成消息复制文本：用户气泡返回干净 SpokenText；顶层助手回复在插件启用时转换 ```ui 块并剥离无工具回复的 :followup[…]。
func (a *view) formatMessageForCopy(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) string {
	if m == nil {
		return ""
	}
	if m.Mine {
		return m.SpokenText()
	}
	text := m.Text
	if a.shouldHideFollowupFor(view, cp, m) {
		text = nativeui.StripFollowup(text)
	}
	if a.canUseNativeUIFor(view, cp, m) {
		states := nativeUIStatesByIndexForMessage(view, m)
		text = nativeui.RenderMarkdownForCopy(text, func(blockIdx int) *nativeui.BlockState { return states[blockIdx] })
	}
	return workflow.RenderChoicesForCopy(text)
}

// roundSettledForDelivery 判断回合末尾是否已真正结算，含紧跟已结算回答之后的静默 todo_write 补勾步。
func roundSettledForDelivery(roundMsgs []*state.ChatMessage) (*state.ChatMessage, bool) {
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

func isSilentCompletedTodoTick(m *state.ChatMessage) bool {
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
	liveToolGroup struct {
		members  []state.ToolGroupMember
		tailLive bool
	}
	liveTailState struct {
		turnMsgs  []*state.ChatMessage
		lastReply *state.ChatMessage
		running   bool
	}
	transcriptSnap struct {
		items, listItems                  []state.TranscriptItem
		groups                            map[string]liveToolGroup
		tail                              liveTailState
		startRound, endRound, totalRounds int
		roundWeights                      []int
		hasLater, holding                 bool
		pendingPlan                       *state.PendingApproval
		pendingPlanExtra                  int
		slack                             float32
	}
)

func (a *view) computeTranscriptSnap(view *state.SessionView, cp *pane.ChatPane, vp *state.TranscriptViewport, scrollSt *ui.ScrollState, sid, sessionKey string, isChild bool, now time.Time, slackMeasured float32) transcriptSnap {
	items, startRound, endRound, totalRounds, roundWeights := sessionTranscriptItemsWindowedForApp(a.App, view, vp, view.Cancel != nil, a.Prefs.ShowThinking, isChild)
	hasLater := endRound < totalRounds
	pendingPlan, pendingPlanExtra := chattools.PendingPlanApprovalForSession(a.App, sid)
	if !hasLater {
		if pendingPlan != nil {
			items = spliceTranscriptBeforeTail(items, state.TranscriptItem{Kind: state.ItemPlanApproval, Key: "plan-approval-" + pendingPlan.Req.ID, RoundIdx: -1})
		}
		if !isChild && a.Prefs.TodoInTranscript() && cards.HasOpenSessionTodos(a.App, view) {
			items = spliceTranscriptBeforeTail(items, state.TranscriptItem{Kind: state.ItemTodoCard, Key: "todo-transcript-" + sessionKey, RoundIdx: -1})
		}
		if (!isChild && a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.HasConversationCards(sid)) || (isChild && cp.Child.RenderTurnFooter != nil) {
			items = spliceTranscriptBeforeTail(items, state.TranscriptItem{Kind: state.ItemConversationCard, Key: "plugin-conv-cards-" + sessionKey, RoundIdx: -1})
		}
		if !isChild && a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.HasTranscriptStatus(sid, false) {
			items = append(items, state.TranscriptItem{Kind: state.ItemAgentStatus, Key: "agent-status-" + sessionKey, TopGap: 8, Turn: -1, RoundIdx: -1})
		}
	}
	holding := now.Before(vp.HoldUntil)
	if !holding && vp.Slack > 0 {
		needed := float32(0)
		if slackMeasured > 0 && kit.ScrollY(scrollSt) > 0.5 && kit.ScrollMaxY(scrollSt) > 0.5 {
			needed = max(0, kit.ScrollY(scrollSt)-kit.ScrollMaxY(scrollSt)+slackMeasured)
		}
		if vp.Slack = min(vp.Slack, needed); vp.Slack < 0.5 {
			vp.Slack = 0
		}
	}
	if vp.Slack > 0 {
		items = append(items, state.TranscriptItem{Kind: state.ItemSlack, Key: "transcript-slack", RoundIdx: -1})
	}
	// 剥离全部非身份易变元数据改由 snapMemo 响应式读取，保证 ui.List 在流式与跨步全周期 0 销毁 0 重建。
	groups, listItems, tail := make(map[string]liveToolGroup, 4), make([]state.TranscriptItem, len(items)), liveTailState{running: view.Cancel != nil}
	for i, it := range items {
		row := it
		if it.Kind == state.ItemToolGroup {
			groups[it.GroupKey], row.GroupMembers = liveToolGroup{it.GroupMembers, it.SessionActive}, nil
		}
		if it.Kind == state.ItemTail || it.HasTail {
			tail, row.TurnMessages, row.LastReplyMsg = liveTailState{it.TurnMessages, it.LastReplyMsg, it.SessionActive}, nil, nil
		}
		row.HasTail, row.SessionActive, row.ThinkingLive, row.IsLastUser = false, false, false, false
		row.ShowActions, row.IsTurnTail, row.IsLastRound, row.UserSeq, row.TurnStats = false, false, false, 0, nil
		listItems[i] = row
	}
	return transcriptSnap{items, listItems, groups, tail, startRound, endRound, totalRounds, roundWeights, hasLater, holding, pendingPlan, pendingPlanExtra, vp.Slack}
}
