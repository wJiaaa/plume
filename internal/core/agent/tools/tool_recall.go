// tool_recall.go 实现 recall 只读记忆检索工具：在当前会话完整历史中搜索被压缩的细节，排除自身回声并居中开窗 1200 字返回。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

const (
	recallDefaultLimit = 5
	recallMaxLimit     = 10
	recallWindowRunes  = 1200
)

type recallTool struct{}

// ReadOnly 报告 recall 属于纯只读工具，可在任意权限模式下安全并发执行。
func (recallTool) ReadOnly() bool { return true }

// Meta 返回 recall 的工具排序与提示词元数据。
func (recallTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "recall", Kind: prompt.ToolKindView, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回暴露给模型的 recall 工具 JSON Schema 定义。
func (recallTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "recall",
		Description: "Search this session's full message history by keyword to recover earlier details, decisions, or error traces that were compacted out of context (read-only; excludes recall tool echoes).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Keywords or phrase to search (case-insensitive; space-separated terms are AND-matched)"},
				"limit": map[string]any{"type": "integer", "description": "Maximum number of hits to return (default 5, max 10)"},
			},
			"required": []string{"query"},
		},
	}
}

// Execute 在当前会话完整历史记录中检索关键词并返回居中摘要窗口。
func (recallTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return agent.ToolOutput{Content: "缺少有效的 query 搜索关键词", IsError: true, Summary: "recall: 参数无效"}
	}
	if tc == nil || tc.Store == nil || tc.SessionID == "" {
		return agent.ToolOutput{Content: "当前会话暂无可供检索的历史记录。", Summary: "recall: 无历史记录"}
	}
	limit := args.Limit
	if limit <= 0 {
		limit = recallDefaultLimit
	}
	if limit > recallMaxLimit {
		limit = recallMaxLimit
	}

	records, err := tc.Store.Records(ctx, tc.SessionID)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "recall: 读取历史失败"}
	}

	terms := splitRecallTerms(args.Query)
	if len(terms) == 0 {
		return agent.ToolOutput{Content: "搜索关键词不能为空。", IsError: true, Summary: "recall: 关键词为空"}
	}

	// 先收集全部 recall 工具调用的 ID，用于同时排除可能缺少 Name 的历史 recall 结果，并排除包含当前 CallID 的在途助手消息。
	recallCallIDs := map[string]bool{}
	for _, rec := range records {
		for _, c := range rec.Message.Content {
			if c.Type == "tool_use" && c.Name == "recall" && c.ID != "" {
				recallCallIDs[c.ID] = true
			}
		}
	}

	type hit struct {
		seq     int
		role    string
		snippet string
	}
	var hits []hit
	for i := len(records) - 1; i >= 0 && len(hits) < limit; i-- {
		rec := records[i]
		if rec.Message.Synthetic || containsToolUseID(rec.Message, tc.CallID) {
			continue
		}
		text := extractRecallableText(rec.Message, recallCallIDs)
		if text == "" {
			continue
		}
		pos, matched := matchAllTerms(text, terms)
		if !matched {
			continue
		}
		hits = append(hits, hit{
			seq:     rec.Seq,
			role:    rec.Message.Role,
			snippet: centeredRuneWindow(text, pos, recallWindowRunes),
		})
	}

	if len(hits) == 0 {
		return agent.ToolOutput{
			Content: fmt.Sprintf("未在当前会话历史中找到与 %q 匹配的记录。", args.Query),
			Summary: fmt.Sprintf("recall %q (0 命中)", args.Query),
		}
	}

	// 按时间正序输出命中引文，便于模型顺着上下文阅读。
	var b strings.Builder
	fmt.Fprintf(&b, "找到 %d 条匹配 %q 的历史记录：\n\n", len(hits), args.Query)
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		fmt.Fprintf(&b, "--- #%d [%s] ---\n%s\n\n", h.seq, h.role, h.snippet)
	}
	return agent.ToolOutput{
		Content: strings.TrimSpace(b.String()),
		Summary: fmt.Sprintf("recall %q (%d 条)", args.Query, len(hits)),
	}
}

func containsToolUseID(m llm.Message, callID string) bool {
	if callID == "" {
		return false
	}
	for _, c := range m.Content {
		if c.Type == "tool_use" && c.ID == callID {
			return true
		}
	}
	return false
}

// extractRecallableText 提取单条消息可供召回的纯文本内容，严格过滤 recall 自身调用与结果以防回声污染。
func extractRecallableText(m llm.Message, recallCallIDs map[string]bool) string {
	var parts []string
	for _, c := range m.Content {
		switch c.Type {
		case "text":
			if t := strings.TrimSpace(c.Text); t != "" {
				parts = append(parts, t)
			}
		case "tool_use":
			if c.Name == "recall" {
				continue
			}
			if len(c.Input) > 0 {
				parts = append(parts, fmt.Sprintf("[tool:%s] %s", c.Name, string(c.Input)))
			}
		case "tool_result":
			if c.Name == "recall" || (c.ToolUseID != "" && recallCallIDs[c.ToolUseID]) {
				continue
			}
			if t := strings.TrimSpace(c.Result); t != "" {
				parts = append(parts, fmt.Sprintf("[result:%s] %s", c.Name, t))
			}
		}
	}
	return strings.Join(parts, "\n")
}

func splitRecallTerms(q string) []string {
	raw := strings.Fields(strings.ToLower(strings.TrimSpace(q)))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func matchAllTerms(text string, terms []string) (int, bool) {
	lower := strings.ToLower(text)
	firstBytePos := -1
	for _, term := range terms {
		idx := strings.Index(lower, term)
		if idx < 0 {
			return -1, false
		}
		if firstBytePos < 0 || idx < firstBytePos {
			firstBytePos = idx
		}
	}
	// 将字节偏移转换为 rune 偏移，供 UTF-8 安全居中开窗。
	runePos := len([]rune(lower[:firstBytePos]))
	return runePos, true
}

func centeredRuneWindow(text string, centerRune, window int) string {
	r := []rune(text)
	if len(r) <= window {
		return text
	}
	half := window / 2
	start := centerRune - half
	if start < 0 {
		start = 0
	}
	end := start + window
	if end > len(r) {
		end = len(r)
		start = max(0, end-window)
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(r[start:end]))
	if end < len(r) {
		b.WriteString("…")
	}
	return b.String()
}
