// chat_reply_chunks.go 管理已完成长助手回复的 Markdown 块级虚拟化切分与渲染，
// 将长回复拆为多个 ui.List 行，使滚动和列宽变化仅排版视口附近的少量分块。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/markdown"
)

const (
	// replyChunkMinBytes 与 replyChunkMinBlocks 控制长回复拆块阈值：
	// 短中回复继续保持单视图渲染，仅长回复拆为多行以摊薄单帧排版成本。
	replyChunkMinBytes     = 2500
	replyChunkMinBlocks    = 8
	replyChunkTargetWeight = 4
)

// replyChunkReady 判断一条回复是否可以安全走块级虚拟化：
// 历史消息加载即完成（streamed=false）立刻可拆；本轮流式回复须等收尾淡入全部结束后才切换。
func (m *chatMessage) replyChunkReady() bool {
	if m == nil || !m.done || m.pace != nil {
		return false
	}
	return !m.streamed || m.replyRevealedOnce
}

// settledReplyDoc 返回或惰性构建缓存的 PreparedDocument；不足切分阈值时返回 nil。
func (m *chatMessage) settledReplyDoc() *markdown.PreparedDocument {
	if !m.replyChunkReady() || len(m.text) < replyChunkMinBytes {
		return nil
	}
	if m.replyChunks == nil || m.replyChunksText != m.text {
		m.replyChunks = markdown.PrepareDocument(m.text, parser.Default, replyChunkMinBytes, replyChunkMinBlocks, replyChunkTargetWeight)
		m.replyChunksText = m.text
	}
	if m.replyChunks.ChunkCount() <= 1 {
		return nil
	}
	return m.replyChunks
}

// appendReplyTranscriptItems 把单条助手正文消息追加为 1 行（短/流式回复）或多个块级虚拟化行（长已完成回复）。
func appendReplyTranscriptItems(items []transcriptItem, m *chatMessage, topGap float32, turn int, showActions, isTurnTail bool, stats *turnFooterStats) []transcriptItem {
	if doc := m.settledReplyDoc(); doc != nil {
		n := doc.ChunkCount()
		for idx := 0; idx < n; idx++ {
			rowGap := float32(0)
			if idx == 0 {
				rowGap = topGap
			}
			isLast := idx == n-1
			var rowStats *turnFooterStats
			if isLast {
				rowStats = stats
			}
			items = append(items, transcriptItem{
				kind:          itemReply,
				key:           fmt.Sprintf("reply-%d-c%d", m.id, idx),
				topGap:        rowGap,
				turn:          turn,
				msg:           m,
				replyDoc:      doc,
				replyChunkIdx: idx,
				showActions:   isLast && showActions,
				isTurnTail:    isLast && isTurnTail,
				turnStats:     rowStats,
			})
		}
		return items
	}
	return append(items, transcriptItem{
		kind:          itemReply,
		key:           fmt.Sprintf("reply-%d", m.id),
		topGap:        topGap,
		turn:          turn,
		msg:           m,
		replyChunkIdx: -1,
		showActions:   showActions,
		isTurnTail:    isTurnTail,
		turnStats:     stats,
	})
}

// buildReplyChunkSegment 渲染已拆块长回复中的单个分块，并在末尾分块下方挂载操作栏。
func (a *app) buildReplyChunkSegment(c *ui.Context, m *chatMessage, doc *markdown.PreparedDocument, chunkIdx int, showActions, turnHovered bool, stats *turnFooterStats, sessionRunning bool, p palette) {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d-c%d", m.id, chunkIdx))).FillWidth().Gap(4)
	col.Children(func() {
		a.configureMarkdownOptions(c, &a.md, p, a.currentSessionCWD(), m.id)
		markdown.ViewChunk(c.Key(fmt.Sprintf("md-%d-c%d", m.id, chunkIdx)), doc, chunkIdx, &a.md)
		if showActions && strings.TrimSpace(m.text) != "" {
			a.buildReplyActions(c, m, col, turnHovered, stats, sessionRunning, p)
		}
	})
}
