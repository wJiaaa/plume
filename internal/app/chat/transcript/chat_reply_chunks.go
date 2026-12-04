// chat_reply_chunks.go 管理已完成长助手回复的 Markdown 块级虚拟化切分与渲染，
// 将长回复拆为多个 ui.List 行，使滚动和列宽变化仅排版视口附近的少量分块。
package transcript

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"

	"plume/internal/app/state"
)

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

// buildReplyChunkSegment 渲染已拆块长回复中的单个分块，并在末尾分块下方挂载操作栏。
func (a *view) buildReplyChunkSegment(c *ui.Context, m *state.ChatMessage, doc *markdown.PreparedDocument, chunkIdx int, showActions, turnHovered bool, stats *state.TurnFooterStats, sessionRunning bool, p theme.Palette) {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d-c%d", m.Id, chunkIdx))).FillWidth().Gap(4)
	col.Children(func() {
		chatmd.ConfigureMarkdownOptions(a.App, c, &a.Md, p, a.CurrentSessionCWD(), m.Id)
		markdown.ViewChunk(c.Key(fmt.Sprintf("md-%d-c%d", m.Id, chunkIdx)), doc, chunkIdx, &a.Md)
		if showActions && strings.TrimSpace(m.Text) != "" {
			a.buildReplyActions(c, m, col, turnHovered, stats, sessionRunning, p)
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
