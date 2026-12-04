// stale.go 实现超长/被拒请求的两级临时收起（Withhold / Undo）与陈旧工具结果文本精简（始终保留所有 image 块）。
package compaction

import (
	"fmt"
	"sort"
	"strings"

	"plume/internal/core/llm"
)

const (
	// WithholdMinBytes 单条工具输出至少超过 2 KiB 才纳入超长临时收起候选。
	WithholdMinBytes = 2048
	// StaleTextKeepBytes 精简陈旧工具结果时保留的头部预览字节数。
	StaleTextKeepBytes = 512
)

// ApplyWithheld 在发往模型的请求副本中，将 withheldIDs 集合内的工具结果正文替换为简短占位提示，
// 同时完整保留所有 image 块；绝不修改磁盘原始记录。
func ApplyWithheld(messages []llm.Message, withheldIDs []string) []llm.Message {
	if len(messages) == 0 || len(withheldIDs) == 0 {
		return messages
	}
	set := make(map[string]bool, len(withheldIDs))
	for _, id := range withheldIDs {
		if id != "" {
			set[id] = true
		}
	}
	var out []llm.Message
	for i, msg := range messages {
		if !msg.IsToolResultOnly() {
			continue
		}
		var copied []llm.Content
		for j, part := range msg.Content {
			if part.Type != "tool_result" || !set[part.ToolUseID] {
				continue
			}
			if out == nil {
				out = make([]llm.Message, len(messages))
				copy(out, messages)
			}
			if copied == nil {
				copied = make([]llm.Content, len(msg.Content))
				copy(copied, msg.Content)
			}
			copied[j].Result = fmt.Sprintf("[Large tool output temporarily withheld (%d chars) to fit model context limit; re-read if needed.]", len(part.Result))
			// 始终保留图片块。
		}
		if copied != nil {
			out[i].Content = copied
		}
	}
	if out == nil {
		return messages
	}
	return out
}

// PickWithholdCandidates 在发生上下文超长或请求被拒时，挑选体积最大的旧工具输出作为一级临时收起候选（至多收起一半大输出）。
func PickWithholdCandidates(messages []llm.Message, already []string) []string {
	existing := make(map[string]bool, len(already))
	for _, id := range already {
		existing[id] = true
	}
	type cand struct {
		id   string
		size int
	}
	var cands []cand
	// 避开最后 2 条消息，优先收起较早的大段输出。
	limit := max(0, len(messages)-2)
	for i := 0; i < limit; i++ {
		if !messages[i].IsToolResultOnly() {
			continue
		}
		for _, part := range messages[i].Content {
			if part.Type == "tool_result" && part.ToolUseID != "" && !existing[part.ToolUseID] && len(part.Result) >= WithholdMinBytes {
				cands = append(cands, cand{id: part.ToolUseID, size: len(part.Result)})
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].size > cands[j].size })
	take := max(1, (len(cands)+1)/2)
	if take > 8 {
		take = 8
	}
	added := make([]string, 0, take)
	for i := 0; i < take; i++ {
		added = append(added, cands[i].id)
	}
	return added
}

// DropStaleResults 在紧急瘦身时将较早步数的工具结果纯文本压到 512 字节以内，但原封不动保留所有 image 块。
func DropStaleResults(messages []llm.Message, keepRecent int) []llm.Message {
	if keepRecent < 2 {
		keepRecent = 2
	}
	if len(messages) <= keepRecent {
		return messages
	}
	cutoff := len(messages) - keepRecent
	var out []llm.Message
	for i := 0; i < cutoff; i++ {
		if !messages[i].IsToolResultOnly() {
			continue
		}
		var copied []llm.Content
		for j, part := range messages[i].Content {
			if part.Type != "tool_result" || len(part.Result) <= StaleTextKeepBytes {
				continue
			}
			if out == nil {
				out = make([]llm.Message, len(messages))
				copy(out, messages)
			}
			if copied == nil {
				copied = make([]llm.Content, len(msgContent(messages[i])))
				copy(copied, messages[i].Content)
			}
			copied[j].Result = safeUTF8Prefix(part.Result, StaleTextKeepBytes) + "\n[Stale tool output condensed]"
		}
		if copied != nil {
			out[i].Content = copied
		}
	}
	if out == nil {
		return messages
	}
	return out
}

func msgContent(m llm.Message) []llm.Content { return m.Content }

// IsContextOverflowError 识别常见 LLM 供应商返回的上下文窗口超长 / 请求体过大错误。
func IsContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, needle := range []string{
		"context_length_exceeded",
		"context length",
		"prompt is too long",
		"too many tokens",
		"maximum context",
		"token limit",
		"request too large",
		"exceeds the model",
		"input is too long",
	} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}
