// chat_reply_chunks.go 管理已完成长助手回复的 Markdown 块级虚拟化切分、列表签名缓存与跨元素选区拼接。
package transcript

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func transcriptItemsSignature(v *state.SessionView, running, showThinking, blockingBg bool) uint64 {
	messages := v.Messages
	h := uint64(14695981039346656037)
	h = kit.FnvMixBool(h, running)
	h = kit.FnvMixBool(h, showThinking)
	h = kit.FnvMixBool(h, blockingBg)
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
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, false)
}

// SessionTranscriptItemsCachedForApp 结合会话后台阻塞任务状态返回按签名缓存的对话流条目列表。
func SessionTranscriptItemsCachedForApp(a *state.App, v *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	blockingBg := false
	if a != nil && v != nil {
		blockingBg = cards.HasBlockingBackgroundWork(a, v.Id)
	}
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, blockingBg)
}

func sessionTranscriptItemsCachedWithBg(v *state.SessionView, running, showThinking, blockingBg bool) []state.TranscriptItem {
	sig := transcriptItemsSignature(v, running, showThinking, blockingBg)
	if v.TranscriptCacheValid && v.TranscriptCacheSig == sig && v.TranscriptCacheCount == len(v.Messages) {
		return v.TranscriptCacheItems[:len(v.TranscriptCacheItems):len(v.TranscriptCacheItems)]
	}
	items := BuildTranscriptItemsForViewWithOptions(v, running, showThinking, blockingBg)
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
func appendReplyTranscriptItems(items []state.TranscriptItem, m *state.ChatMessage, topGap float32, turn int, showActions, isTurnTail bool, stats *state.TurnFooterStats) []state.TranscriptItem {
	if doc := m.SettledReplyDoc(); doc != nil {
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
			if tc != nil && tc.Changes != nil && (len(tc.Changes.IDs) > 0 || tc.Changes.Warning != "") {
				return true
			}
		}
	}
	return false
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
