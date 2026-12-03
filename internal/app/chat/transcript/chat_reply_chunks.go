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
