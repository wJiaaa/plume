// prune.go 实现超长工具输出溢出落盘（FreshView -> artifact://）、无事件废块清理与老工具结果 8 KiB 注水剪枝。
package compaction

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"plume/internal/core/llm"
	"plume/internal/core/workspace/scratch"
)

const (
	// FreshViewLimitBytes 单条新鲜工具输出超过 32 KiB 时溢出落盘为 artifact:// 句柄。
	FreshViewLimitBytes = 32 * 1024
	// OldResultPruneLimitBytes 较早步数的工具输出超过 8 KiB 时执行注水摘要剪枝。
	OldResultPruneLimitBytes = 8 * 1024
	// PruneKeepRecentMessages 最近 N 条消息内的工具输出视为新鲜区，不做 8 KiB 老输出剪枝。
	PruneKeepRecentMessages = 6
)

// FreshView 对单条工具输出做 32 KiB 溢出保护：
// 若超过上限且提供了 ArtifactStore，将完整正文落盘至 scratch/spill 并返回带 artifact://<id> 提示的头尾预览；
// 否则直接头尾安全 UTF-8 截断。
func FreshView(store *scratch.ArtifactStore, sessionID, toolName, raw string) string {
	if len(raw) <= FreshViewLimitBytes {
		return raw
	}
	head := safeUTF8Prefix(raw, FreshViewLimitBytes*2/3)
	tail := safeUTF8Suffix(raw, FreshViewLimitBytes/4)
	omitted := len(raw) - len(head) - len(tail)
	if store != nil && sessionID != "" {
		if meta, err := store.Keep(sessionID, toolName, raw); err == nil && meta.ID != "" {
			return fmt.Sprintf(
				"%s\n\n[Output truncated: %d bytes omitted. Full output saved to artifact://%s (%d chars). Use read(path=\"artifact://%s\") to inspect specific sections.]\n\n%s",
				head, omitted, meta.ID, meta.Characters, meta.ID, tail,
			)
		}
	}
	return fmt.Sprintf("%s\n\n[Output truncated: %d bytes omitted.]\n\n%s", head, omitted, tail)
}

// DropUneventful 在请求副本中过滤完全空白的合成消息与历史纯占位空助手消息，减轻噪音。
func DropUneventful(messages []llm.Message) []llm.Message {
	if len(messages) == 0 {
		return messages
	}
	out := make([]llm.Message, 0, len(messages))
	for i, m := range messages {
		if i < len(messages)-1 && m.Role == llm.RoleAssistant && len(m.Content) == 0 && strings.TrimSpace(m.ErrorMessage) == "" {
			continue
		}
		out = append(out, m)
	}
	return out
}

// ApplyViews 在发往模型的消息副本中仅应用已持久化的剪枝视图映射（views），
// 不触发任何新的剪枝或磁盘 artifact:// 写入，以保证每步请求的 Prompt 前缀稳定命中缓存，同时完整保留图片块。
func ApplyViews(messages []llm.Message, views map[string][]string) []llm.Message {
	if len(messages) == 0 || len(views) == 0 {
		return messages
	}
	var out []llm.Message
	for i, msg := range messages {
		if !msg.IsToolResultOnly() {
			continue
		}
		var copied []llm.Content
		for j, part := range msg.Content {
			if part.Type != "tool_result" || part.ToolUseID == "" {
				continue
			}
			repl := views[part.ToolUseID]
			if len(repl) == 0 {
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
			// 严禁抹除图片块：多模态上下文中保留 copied[j].Images。
			copied[j].Result = repl[0]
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

// PruneOldResults 在发往模型的消息副本中，对远离尾部的超长（>8 KiB）历史工具结果做头尾摘要剪枝，
// 同时保留所有图片块（image），并在提供 ArtifactStore 时把剪掉的原文懒落盘到 artifact:// 以便随时回读。
func PruneOldResults(messages []llm.Message, store *scratch.ArtifactStore, sessionID string, views map[string][]string) ([]llm.Message, map[string][]string, bool) {
	if len(messages) <= PruneKeepRecentMessages {
		return messages, views, false
	}
	cutoff := len(messages) - PruneKeepRecentMessages
	var out []llm.Message
	changed := false
	nextViews := views

	for i := 0; i < cutoff; i++ {
		msg := messages[i]
		if !msg.IsToolResultOnly() {
			continue
		}
		copiedParts, partViewsChanged := pruneMessageParts(msg.Content, store, sessionID, views, &nextViews)
		if copiedParts == nil {
			continue
		}
		if partViewsChanged {
			changed = true
		}
		if out == nil {
			out = make([]llm.Message, len(messages))
			copy(out, messages)
		}
		out[i].Content = copiedParts
	}
	if out == nil {
		return messages, nextViews, changed
	}
	return out, nextViews, changed
}

func pruneMessageParts(parts []llm.Content, store *scratch.ArtifactStore, sessionID string, views map[string][]string, nextViews *map[string][]string) ([]llm.Content, bool) {
	var copied []llm.Content
	viewsChanged := false
	for j, part := range parts {
		if part.Type != "tool_result" || len(part.Result) <= OldResultPruneLimitBytes {
			continue
		}
		pruned, added := resolvePrunedText(part, store, sessionID, views, nextViews)
		if added {
			viewsChanged = true
		}
		if copied == nil {
			copied = make([]llm.Content, len(parts))
			copy(copied, parts)
		}
		// 严禁抹除图片块：多模态上下文中保留 copied[j].Images。
		copied[j].Result = pruned
	}
	return copied, viewsChanged
}

func resolvePrunedText(part llm.Content, store *scratch.ArtifactStore, sessionID string, views map[string][]string, nextViews *map[string][]string) (string, bool) {
	// 若已有缓存的剪枝视图，直接复用以维持 Prompt 前缀稳定命中缓存且不重复写库。
	if part.ToolUseID != "" && len(views[part.ToolUseID]) > 0 {
		return views[part.ToolUseID][0], false
	}
	pruned := pruneSingleResult(store, sessionID, part.Name, part.Result)
	if part.ToolUseID != "" {
		if *nextViews == nil {
			*nextViews = map[string][]string{}
		}
		(*nextViews)[part.ToolUseID] = []string{pruned}
		return pruned, true
	}
	return pruned, false
}

func pruneSingleResult(store *scratch.ArtifactStore, sessionID, toolName, raw string) string {
	head := safeUTF8Prefix(raw, 2048)
	tail := safeUTF8Suffix(raw, 1024)
	if store != nil && sessionID != "" {
		if meta, err := store.Keep(sessionID, toolName, raw); err == nil && meta.ID != "" {
			return fmt.Sprintf(
				"%s\n\n[Earlier tool output pruned to save context (%d chars). Full content available at artifact://%s]\n\n%s",
				head, meta.Characters, meta.ID, tail,
			)
		}
	}
	return fmt.Sprintf("%s\n\n[Earlier tool output pruned (%d bytes omitted)]\n\n%s", head, len(raw)-len(head)-len(tail), tail)
}

func safeUTF8Prefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func safeUTF8Suffix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}
