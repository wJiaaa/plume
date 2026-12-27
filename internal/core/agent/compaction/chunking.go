// chunking.go 提供压缩独立分段总结的滚动分块、工具结果头尾 2000 字符截断、L1 分叉消息构造与压缩后估算收尾辅助。
package compaction

import (
	"fmt"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	summaryToolResultHeadRunes = 2000
	summaryToolResultTailRunes = 2000
)

// BuildForkUserMessage 构造 L1 热缓存分叉压缩末尾追加的合成用户指令消息。
func BuildForkUserMessage(appendPrompt string, now time.Time) llm.Message {
	if now.IsZero() {
		now = time.Now()
	}
	return llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type: "text",
			Text: "[COMPACTION TASK — DO NOT call any tools and DO NOT answer any pending user request above. Output ONLY the 6-section markdown summary.]\n\n" +
				SummaryPromptSystem + "\n\n" + appendPrompt,
		}},
		Timestamp: now.UnixMilli(),
		Synthetic: true,
	}
}

// FinalizeEstimate 计算压缩后有效窗口（含已落盘剪枝视图）的上下文分段估算，继承静态段（System/Tools/Skills/Memory）。
func FinalizeEstimate(history []llm.Message, rec session.ContextRecord, now time.Time) session.ContextEstimate {
	eff := EffectiveMessages(history, rec)
	eff = ApplyViews(eff, rec.Views)
	est := EstimateContext(BreakdownInput{Messages: eff, Now: now})
	if rec.Estimate != nil {
		est.SystemPrompt = rec.Estimate.SystemPrompt
		est.Conventions = rec.Estimate.Conventions
		est.Memory = rec.Estimate.Memory
		est.Tools = rec.Estimate.Tools
		est.MCPTools = rec.Estimate.MCPTools
		est.Skills = rec.Estimate.Skills
		est.MemoryFiles = rec.Estimate.MemoryFiles
	}
	est.Compacted = true
	return est
}

// ExtractHistoryAndSeqs 从数据库原始记录切片拆出平行的消息列表与真实序号列表。
func ExtractHistoryAndSeqs(records []session.Record) ([]llm.Message, []int) {
	history := make([]llm.Message, len(records))
	seqs := make([]int, len(records))
	for i, r := range records {
		history[i], seqs[i] = r.Message, r.Seq
	}
	return history, seqs
}

// BaseCompactionBaseline 返回原子提交压缩前需校验的历史压缩条数与最新压缩时间戳。
func BaseCompactionBaseline(rec session.ContextRecord) (int, int64) {
	n := len(rec.Compactions)
	if n == 0 {
		return 0, 0
	}
	return n, rec.Compactions[n-1].At
}

// ValidateSummaryReply 校验压缩总结模型的回复：拒绝工具调用、非正常结束原因与空白正文。
func ValidateSummaryReply(out llm.Message) (string, error) {
	if len(out.ToolUses()) > 0 {
		return "", fmt.Errorf("compaction model attempted tool calls instead of summary")
	}
	if out.StopReason != "" && out.StopReason != llm.StopDone {
		return "", fmt.Errorf("compaction summary incomplete (stop_reason=%s)", out.StopReason)
	}
	text := strings.TrimSpace(out.Text())
	if text == "" {
		return "", fmt.Errorf("compaction model returned empty summary")
	}
	return text, nil
}

// extractPriorTaskContext 识别二次压缩时位于 retired 首部的旧 <task-context>（及可选 <standing-request>）摘要，
// 原样作为初始滚动摘要而不经短截断；使用 LastIndex 防正文内嵌闭合标签提前截断。
func extractPriorTaskContext(retired []llm.Message) (string, []llm.Message) {
	if len(retired) == 0 || !retired[0].Synthetic {
		return "", retired
	}
	txt := retired[0].Text()
	start := strings.Index(txt, "<task-context>")
	end := strings.LastIndex(txt, "</task-context>")
	if start < 0 || end <= start+len("<task-context>") {
		return "", retired
	}
	prior := strings.TrimSpace(txt[start+len("<task-context>") : end])
	if srStart := strings.Index(txt, "<standing-request>"); srStart >= 0 {
		if srEnd := strings.LastIndex(txt, "</standing-request>"); srEnd > srStart+len("<standing-request>") {
			if sr := strings.TrimSpace(txt[srStart+len("<standing-request>") : srEnd]); sr != "" {
				prior += "\n\nStanding requirement from earlier compaction:\n" + sr
			}
		}
	}
	skip := 1
	if len(retired) > 1 && retired[1].Synthetic && retired[1].Role == llm.RoleAssistant {
		skip = 2
	}
	return prior, retired[skip:]
}

func mergePriorTouchedFiles(cur FileTouchSummary, prevRead, prevWritten []string) FileTouchSummary {
	mergeUnique := func(newer, older []string, limit int) []string {
		seen := make(map[string]bool, len(newer)+len(older))
		out := make([]string, 0, min(limit, len(newer)+len(older)))
		for _, list := range [][]string{newer, older} {
			for _, p := range list {
				if p == "" || seen[p] {
					continue
				}
				seen[p] = true
				out = append(out, p)
				if len(out) >= limit {
					return out
				}
			}
		}
		return out
	}
	return FileTouchSummary{
		ReadFiles:    mergeUnique(cur.ReadFiles, prevRead, MaxTrackedFiles),
		WrittenFiles: mergeUnique(cur.WrittenFiles, prevWritten, MaxTrackedFiles),
	}
}

func formatChunkSummaryPrompt(runningSummary string, ch []llm.Message, idx, total int, note string) string {
	var b strings.Builder
	if runningSummary != "" {
		b.WriteString("Existing rolling summary so far:\n")
		b.WriteString(runningSummary)
		b.WriteString("\n\nIncrementally integrate the next conversation segment below into an updated 6-section summary:\n")
	} else {
		b.WriteString(fmt.Sprintf("Summarize segment %d/%d of the conversation below:\n", idx+1, total))
	}
	for _, m := range ch {
		appendMessageSummaryLines(&b, m)
	}
	if checklist := FormatIdentifierChecklist(ch); checklist != "" {
		b.WriteString("\n" + checklist + "\n")
	}
	if strings.TrimSpace(note) != "" {
		b.WriteString("\nFocus especially on: " + strings.TrimSpace(note) + "\n")
	}
	return b.String()
}

func appendMessageSummaryLines(b *strings.Builder, m llm.Message) {
	if txt := strings.TrimSpace(m.Text()); txt != "" {
		b.WriteString(fmt.Sprintf("[%s]: %s\n", m.Role, truncateRunes(txt, 1200)))
	}
	for _, part := range m.Content {
		switch part.Type {
		case "tool_use":
			b.WriteString(fmt.Sprintf("[tool_use %s]: %s\n", part.Name, truncateRunes(string(part.Input), 300)))
		case "tool_result":
			tag := "ok"
			if part.IsError {
				tag = "error"
			}
			b.WriteString(fmt.Sprintf("[tool_result %s %s]: %s\n", part.Name, tag, truncateHeadTailRunes(part.Result, summaryToolResultHeadRunes, summaryToolResultTailRunes)))
		}
	}
}

// truncateHeadTailRunes 保留文本头尾各 headRunes / tailRunes 字符并在中间插入省略标记，保留原始换行结构。
func truncateHeadTailRunes(s string, headRunes, tailRunes int) string {
	trimmed := strings.TrimSpace(s)
	r := []rune(trimmed)
	if len(r) <= headRunes+tailRunes {
		return trimmed
	}
	omitted := len(r) - headRunes - tailRunes
	return fmt.Sprintf("%s\n... [%d chars omitted] ...\n%s", string(r[:headRunes]), omitted, string(r[len(r)-tailRunes:]))
}

func splitMessagesIntoChunks(msgs []llm.Message, maxTokPerChunk, maxChunks int) [][]llm.Message {
	if len(msgs) == 0 {
		return nil
	}
	var chunks [][]llm.Message
	var cur []llm.Message
	curTok := 0
	for _, m := range msgs {
		t := EstimateMessageTokens(m)
		if len(cur) > 0 && curTok+t > maxTokPerChunk && len(chunks) < maxChunks-1 {
			chunks = append(chunks, cur)
			cur = nil
			curTok = 0
		}
		cur = append(cur, m)
		curTok += t
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

func buildSummaryRequestText(note string) string {
	base := "Compact the conversation above into the 6-section summary format so we can continue cleanly."
	if strings.TrimSpace(note) != "" {
		base += " Special focus requested by the user: " + strings.TrimSpace(note)
	}
	return base
}
