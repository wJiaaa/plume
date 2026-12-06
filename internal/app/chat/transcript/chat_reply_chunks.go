// chat_reply_chunks.go 管理已完成长助手回复的 Markdown 块级虚拟化切分、列表签名缓存与跨元素选区拼接。
package transcript

import (
	"fmt"
	"strconv"
	"strings"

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

func transcriptItemsSignature(v *state.SessionView, running, showThinking, blockingBg, stripFollowup bool) uint64 {
	messages := v.Messages
	h := uint64(14695981039346656037)
	h = kit.FnvMixBool(h, running)
	h = kit.FnvMixBool(h, showThinking)
	h = kit.FnvMixBool(h, blockingBg)
	h = kit.FnvMixBool(h, stripFollowup)
	if !running {
		h = kit.FnvMixUint64(h, uint64(cards.CountIncompleteTodos(v)))
	}
	if v.LastStop != nil {
		h = kit.FnvMixString(h, string(v.LastStop.Reason))
		h = kit.FnvMixString(h, v.LastStop.Error)
	}
	h = kit.FnvMixUint64(h, uint64(len(v.CompactionRuns)))
	for _, r := range v.CompactionRuns {
		h = kit.FnvMixString(h, r.ID)
		h = kit.FnvMixString(h, r.Status)
		h = kit.FnvMixString(h, r.Via)
		h = kit.FnvMixString(h, r.Note)
		h = kit.FnvMixString(h, r.Error)
		h = kit.FnvMixBool(h, r.Manual)
		h = kit.FnvMixUint64(h, uint64(r.Retries))
		h = kit.FnvMixUint64(h, uint64(r.BeforeMsgs))
		h = kit.FnvMixUint64(h, uint64(r.AfterMsgs))
		h = kit.FnvMixUint64(h, uint64(r.AfterSeq))
	}
	h = kit.FnvMixUint64(h, uint64(len(messages)))
	for _, m := range messages {
		h = kit.FnvMixUint64(h, uint64(m.Id))
		h = kit.FnvMixUint64(h, uint64(m.Seq))
		h = kit.FnvMixBool(h, m.Mine)
		h = kit.FnvMixBool(h, m.Steered)
		h = kit.FnvMixBool(h, m.Delivery != nil)
		h = kit.FnvMixString(h, m.ModelID)
		h = kit.FnvMixBool(h, m.Done)
		h = kit.FnvMixBool(h, m.ReplyChunkReady())
		h = kit.FnvMixBool(h, m.Stopped)
		h = kit.FnvMixBool(h, m.Failed != "")
		h = kit.FnvMixUint64(h, uint64(len(m.Text)))
		h = kit.FnvMixUint64(h, uint64(len(m.DisplayText)))
		h = kit.FnvMixUint64(h, uint64(len(m.FileRefs)))
		h = kit.FnvMixUint64(h, uint64(len(m.Images)))
		h = kit.FnvMixUint64(h, uint64(len(m.ToolImages)))
		h = kit.FnvMixBool(h, strings.TrimSpace(m.Text) != "")
		h = kit.FnvMixBool(h, m.Thinking != "")
		h = kit.FnvMixBool(h, hasVisibleRetryRows(m))
		h = kit.FnvMixUint64(h, uint64(m.CreatedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.StartedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.FirstWordAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.FinishedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.OutputTokens))
		h = kit.FnvMixUint64(h, uint64(len(m.ToolCalls)))
		for _, tc := range m.ToolCalls {
			h = kit.FnvMixString(h, tc.Id)
			h = kit.FnvMixString(h, tc.Name)
			h = kit.FnvMixBool(h, tc.Pending)
			h = kit.FnvMixBool(h, tc.Done)
			h = kit.FnvMixBool(h, chattools.IsUnclassifiedPendingTool(tc))
			h = kit.FnvMixString(h, chattools.ToolCategory(tc))
			if tc.Changes != nil {
				h = kit.FnvMixUint64(h, uint64(len(tc.Changes.IDs)))
				h = kit.FnvMixString(h, tc.Changes.Warning)
			}
		}
	}
	return h
}

// SessionTranscriptItemsCached 返回按签名缓存的对话流虚拟化条目列表。
func SessionTranscriptItemsCached(v *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, false, false)
}

// SessionTranscriptItemsCachedForApp 结合会话后台阻塞任务状态、子窗格标记与插件启用态返回按签名缓存的对话流条目列表。
func SessionTranscriptItemsCachedForApp(a *state.App, v *state.SessionView, running, showThinking, isChild bool) []state.TranscriptItem {
	blockingBg := false
	stripFollowup := false
	if a != nil && v != nil {
		blockingBg = cards.HasBlockingBackgroundWork(a, v.Id)
		stripFollowup = !isChild && a.IsNativeUIPluginEnabled()
		if stripFollowup && v.Id != "" {
			if sum, ok := a.FindSession(v.Id); ok && (sum.IsSubsession() || sum.IsChild()) {
				stripFollowup = false
			}
		}
	}
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, blockingBg, stripFollowup)
}

func sessionTranscriptItemsCachedWithBg(v *state.SessionView, running, showThinking, blockingBg, stripFollowup bool) []state.TranscriptItem {
	sig := transcriptItemsSignature(v, running, showThinking, blockingBg, stripFollowup)
	if v.TranscriptCacheValid && v.TranscriptCacheSig == sig && v.TranscriptCacheCount == len(v.Messages) {
		return v.TranscriptCacheItems[:len(v.TranscriptCacheItems):len(v.TranscriptCacheItems)]
	}
	items := buildTranscriptItemsForViewEx(v, running, showThinking, blockingBg, stripFollowup)
	v.TranscriptCacheItems = items
	v.TranscriptCacheSig = sig
	v.TranscriptCacheCount = len(v.Messages)
	v.TranscriptCacheValid = true
	return items[:len(items):len(items)]
}

func joinSelectedTexts(parts []ui.SelectedText) string {
	return display.FormatSelectedTexts(parts, nil)
}

// appendReplyTranscriptItems 把单条助手正文消息追加为 1 行（短/流式回复）或多个块级虚拟化行（长已完成回复）。
func appendReplyTranscriptItems(items []state.TranscriptItem, m *state.ChatMessage, topGap float32, turn int, showActions, isTurnTail, stripFollowup bool, stats *state.TurnFooterStats) []state.TranscriptItem {
	src := m.Text
	if stripFollowup && len(m.ToolCalls) == 0 {
		src = nativeui.StripFollowup(src)
	}
	if doc := m.SettledReplyDocFor(src); doc != nil {
		n := doc.ChunkCount()
		for idx := 0; idx < n; idx++ {
			rowGap := float32(0)
			if idx == 0 {
				rowGap = topGap
			}
			isLast := idx == n-1
			var rowStats *state.TurnFooterStats
			if isLast {
				rowStats = stats
			}
			items = append(items, state.TranscriptItem{
				Kind:          state.ItemReply,
				Key:           fmt.Sprintf("reply-%d-c%d", m.Id, idx),
				TopGap:        rowGap,
				Turn:          turn,
				Msg:           m,
				ReplyDoc:      doc,
				ReplyChunkIdx: idx,
				ShowActions:   isLast && showActions,
				IsTurnTail:    isLast && isTurnTail,
				TurnStats:     rowStats,
			})
		}
		return items
	}
	return append(items, state.TranscriptItem{
		Kind:          state.ItemReply,
		Key:           fmt.Sprintf("reply-%d", m.Id),
		TopGap:        topGap,
		Turn:          turn,
		Msg:           m,
		ReplyChunkIdx: -1,
		ShowActions:   showActions,
		IsTurnTail:    isTurnTail,
		TurnStats:     stats,
	})
}

// buildReplyChunkSegmentFor 渲染已拆块长回复中的单个分块，使用目标窗格独占 Markdown 选项槽并挂载操作栏。
func (a *view) buildReplyChunkSegmentFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, mdOpts *markdown.Options, m *state.ChatMessage, doc *markdown.PreparedDocument, chunkIdx int, showActions, turnHovered bool, stats *state.TurnFooterStats, sessionRunning bool, p theme.Palette) {
	col := ui.Column(paneKey(cp, c, fmt.Sprintf("msg-%d-c%d", m.Id, chunkIdx))).FillWidth().Gap(4)
	cwd := a.paneCWD(cp, view)
	col.Children(func() {
		chatmd.ConfigureMarkdownOptionsForPane(a.App, a.host.Markdown, c, cp, mdOpts, p, cwd, m.Id, chatmd.KindReply)
		markdown.ViewChunk(paneKey(cp, c, fmt.Sprintf("md-%d-c%d", m.Id, chunkIdx)), doc, chunkIdx, mdOpts)
		if showActions && strings.TrimSpace(m.Text) != "" {
			a.buildReplyActionsFor(c, view, cp, m, col, turnHovered, stats, sessionRunning, p)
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
				target = roundAssts[k]
				footerIdx = k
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

func hasTurnFileChanges(turnMsgs []*state.ChatMessage) bool {
	for _, m := range turnMsgs {
		for _, tc := range m.ToolCalls {
			if tc != nil && tc.Changes != nil && len(tc.Changes.IDs) > 0 {
				return true
			}
		}
	}
	return false
}

// roundSettledForDelivery 判断回合末尾是否已真正结算（对齐旧 Plume turn-footer.ts latestFooterTimestamp 与 beforePlanTick）。
// 仅当末尾消息为已结算助手回复，或为紧跟在已结算回答之后的静默 todo_write 补勾步时返回该结算消息。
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
		prev := roundMsgs[len(roundMsgs)-2]
		if prev != nil && !prev.Mine && replySettled(prev) {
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

func appendOrEmbedTranscriptTail(items []state.TranscriptItem, lastTurn []*state.ChatMessage, lastReply *state.ChatMessage, running bool) []state.TranscriptItem {
	if len(items) > 0 {
		switch items[len(items)-1].Kind {
		case state.ItemReply, state.ItemToolGroup, state.ItemThinking, state.ItemRetry:
			last := &items[len(items)-1]
			last.HasTail = true
			last.TurnMessages = lastTurn
			last.LastReplyMsg = lastReply
			last.SessionActive = running
			return items
		}
	}
	return append(items, state.TranscriptItem{
		Kind:          state.ItemTail,
		Key:           "transcript-tail",
		TopGap:        6,
		TurnMessages:  lastTurn,
		LastReplyMsg:  lastReply,
		SessionActive: running,
	})
}

func (a *view) canUseNativeUIFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
	if m == nil || m.Mine || !a.IsNativeUIPluginEnabled() {
		return false
	}
	if cp != nil && cp.IsChild() {
		return false
	}
	sid := paneSessionID(cp, view)
	if sid != "" {
		if sum, ok := a.FindSession(sid); ok && (sum.IsSubsession() || sum.IsChild()) {
			return false
		}
	}
	return true
}

func (a *view) shouldHideFollowupFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
	return a.canUseNativeUIFor(view, cp, m) && len(m.ToolCalls) == 0
}

// formatMessageForCopy 生成消息复制文本：用户气泡返回干净 SpokenText；
// 顶层助手回复在插件启用时按全代码块索引转换 ```ui 块为可读文字与 Markdown 表格（不受 ToolCalls 阻塞），
// 并在无工具调用回复中剥离 :followup[…] 建议。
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
		text = nativeui.RenderMarkdownForCopy(text, func(blockIdx int) *nativeui.BlockState {
			if states == nil {
				return nil
			}
			return states[blockIdx]
		})
	}
	return workflow.RenderChoicesForCopy(text)
}

func nativeUIStatesByIndexForMessage(view *state.SessionView, m *state.ChatMessage) map[int]*nativeui.BlockState {
	if view == nil || m == nil {
		return nil
	}
	msgPrefix := fmt.Sprintf("msg:%d:idx:", m.Id)
	seqPrefix := ""
	if m.Seq >= 0 {
		seqPrefix = fmt.Sprintf("seq:%d:idx:", m.Seq)
	}
	matchPrefix := func(k string) (int, bool) {
		if seqPrefix != "" {
			if idx, ok := parseNativeUIKeyIndex(k, seqPrefix); ok {
				return idx, true
			}
		}
		if m.Id > 0 {
			if idx, ok := parseNativeUIKeyIndex(k, msgPrefix); ok {
				return idx, true
			}
		}
		return 0, false
	}
	states := map[int]*nativeui.BlockState{}
	for k, raw := range view.NativeUI.Raw {
		if idx, ok := matchPrefix(k); ok && len(raw) > 0 {
			states[idx] = nativeui.UnmarshalState(raw)
		}
	}
	for k, raw := range view.NativeUI.Live {
		if idx, ok := matchPrefix(k); ok {
			if st, ok := raw.(*nativeui.BlockState); ok && st != nil {
				states[idx] = st
			}
		}
	}
	if len(states) == 0 {
		return nil
	}
	return states
}

func parseNativeUIKeyIndex(key, prefix string) (int, bool) {
	if !strings.HasPrefix(key, prefix) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(key, prefix))
	if err != nil {
		return 0, false
	}
	return n, true
}
