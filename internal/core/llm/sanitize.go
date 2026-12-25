// sanitize.go 负责发往模型 API 前的对话历史清洗、工具配对修补与 Extended Thinking 块稳定前置排序。
package llm

import (
	"bytes"
	"encoding/json"
)

// isJSONObject 判断 raw 去除空白后是否为合法 JSON Object（{...}），拦截字符串/数组/数字/null 误入 tool_use.input。
func isJSONObject(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && json.Valid(trimmed)
}

// IsEmptyJSONObject 判断 raw 去除空白后是否为空对象 {}（兼容 "{ }" 等含空白写法）。
func IsEmptyJSONObject(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return false
	}
	return len(bytes.TrimSpace(trimmed[1:len(trimmed)-1])) == 0
}

// OrderThinkingFirst 将切片中满足 isThinking 的元素稳定前移至其余元素之前，以满足 Extended Thinking 协议约束。
//
// 当切片长度小于 2、isThinking 为 nil、或所有 thinking 块已位于非 thinking 块之前时，直接返回原切片且不产生新分配；
// 仅在需要重排时分配等长新切片，保持 thinking 组内与非 thinking 组内各自的原有相对顺序，且不原地修改入参底层数组。
func OrderThinkingFirst[T any](items []T, isThinking func(T) bool) []T {
	if len(items) < 2 || isThinking == nil {
		return items
	}
	hasNonThinking := false
	needsReorder := false
	for _, item := range items {
		if isThinking(item) {
			if hasNonThinking {
				needsReorder = true
				break
			}
		} else {
			hasNonThinking = true
		}
	}
	if !needsReorder {
		return items
	}
	out := make([]T, 0, len(items))
	for _, item := range items {
		if isThinking(item) {
			out = append(out, item)
		}
	}
	for _, item := range items {
		if !isThinking(item) {
			out = append(out, item)
		}
	}
	return out
}

func isThinkingContent(p Content) bool {
	return p.Type == "thinking"
}

// SanitizeHistory 在发往模型 API 前清洗对话历史，保证严格满足协议约束：
//  1. 过滤掉空内容块和空消息；
//  2. 校验工具配对：每条带 tool_use 的助手消息后面若缺少对应的 tool_result，则自动补上中止结果；
//     移除任何没有前序 tool_use 匹配的孤立 tool_result；
//  3. 合并连续相同角色的消息（Anthropic Messages 要求 user/assistant 交替出现）。
func SanitizeHistory(history []Message) []Message {
	// 第一步：提取非空消息并保留合法块。
	filtered := make([]Message, 0, len(history))
	for _, msg := range history {
		var parts []Content
		for _, part := range msg.Content {
			switch part.Type {
			case "text":
				if part.Text != "" {
					parts = append(parts, part)
				}
			case "thinking":
				if msg.Role == RoleAssistant && (part.Thinking != "" || part.EncryptedContent != "") {
					parts = append(parts, part)
				}
			case "image":
				if msg.Role == RoleUser && (part.Data != "" || part.Path != "") {
					parts = append(parts, part)
				}
			case "tool_use":
				if msg.Role == RoleAssistant && part.ID != "" && part.Name != "" {
					cp := part
					if !isJSONObject(cp.Input) {
						cp.Input = json.RawMessage(`{}`)
					}
					parts = append(parts, cp)
				}
			case "tool_result":
				if msg.Role == RoleUser && part.ToolUseID != "" {
					parts = append(parts, part)
				}
			}
		}
		if len(parts) == 0 {
			continue
		}
		cp := msg
		cp.Content = parts
		// Attachments 仅用于本地会话持久化与界面引用展示，发往模型前统一剥离。
		cp.Attachments = nil
		filtered = append(filtered, cp)
	}

	// 第二步：修补 tool_use 与 tool_result 的严格配对关系。
	paired := make([]Message, 0, len(filtered))
	var pendingToolIDs []string
	pendingSet := map[string]bool{}

	flushMissingResults := func() {
		if len(pendingToolIDs) == 0 {
			return
		}
		synth := make([]Content, 0, len(pendingToolIDs))
		for _, id := range pendingToolIDs {
			synth = append(synth, Content{
				Type:      "tool_result",
				ToolUseID: id,
				Result:    "工具调用已中止，未返回结果。",
				IsError:   true,
			})
		}
		paired = append(paired, Message{Role: RoleUser, Content: synth})
		pendingToolIDs = nil
		clear(pendingSet)
	}

	for _, msg := range filtered {
		if msg.Role == RoleAssistant {
			// 上一条助手消息若还有未补齐结果的 tool_use，先插一条合成 tool_result。
			flushMissingResults()
			paired = append(paired, msg)
			for _, part := range msg.Content {
				if part.Type == "tool_use" {
					pendingToolIDs = append(pendingToolIDs, part.ID)
					pendingSet[part.ID] = true
				}
			}
			continue
		}

		// 用户消息：先筛出匹配前序 tool_use 的 tool_result，去掉孤立或重复 tool_result。
		resultsByID := make(map[string]Content, len(pendingToolIDs))
		var otherParts []Content
		for _, part := range msg.Content {
			if part.Type == "tool_result" {
				if pendingSet[part.ToolUseID] {
					if _, dup := resultsByID[part.ToolUseID]; !dup {
						resultsByID[part.ToolUseID] = part
					}
				}
				continue
			}
			otherParts = append(otherParts, part)
		}
		// 按前序 assistant 的 tool_use 顺序稳定输出全部 tool_result（缺失的补合成中止结果），并置于普通用户正文之前。
		var keptResults []Content
		if len(pendingToolIDs) > 0 {
			keptResults = make([]Content, 0, len(pendingToolIDs))
			for _, id := range pendingToolIDs {
				if res, ok := resultsByID[id]; ok {
					keptResults = append(keptResults, res)
				} else {
					keptResults = append(keptResults, Content{
						Type:      "tool_result",
						ToolUseID: id,
						Result:    "工具调用已中止，未返回结果。",
						IsError:   true,
					})
				}
			}
			pendingToolIDs = nil
			clear(pendingSet)
		}
		combined := append(keptResults, otherParts...)
		if len(combined) > 0 {
			cp := msg
			cp.Content = combined
			paired = append(paired, cp)
		}
	}
	flushMissingResults()

	// 第三步：合并连续相同角色的消息，满足 user/assistant 交替与 thinking 前置协议约束。
	merged := make([]Message, 0, len(paired))
	for _, msg := range paired {
		if n := len(merged); n > 0 && merged[n-1].Role == msg.Role {
			merged[n-1].Content = append(merged[n-1].Content, msg.Content...)
			if msg.Role == RoleAssistant {
				merged[n-1].Content = OrderThinkingFirst(merged[n-1].Content, isThinkingContent)
			}
			if msg.StopReason != "" {
				merged[n-1].StopReason = msg.StopReason
			}
			if msg.ErrorMessage != "" {
				merged[n-1].ErrorMessage = msg.ErrorMessage
			}
			continue
		}
		cp := msg
		cp.Content = append([]Content(nil), msg.Content...)
		merged = append(merged, cp)
	}
	return merged
}
