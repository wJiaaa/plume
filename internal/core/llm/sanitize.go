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

// orderAssistantBlocks 保证助手消息中的 thinking 块始终排在其它内容块之前，满足 Anthropic Extended Thinking 约束。
func orderAssistantBlocks(parts []Content) []Content {
	hasNonThinking := false
	needsReorder := false
	for _, p := range parts {
		if p.Type == "thinking" {
			if hasNonThinking {
				needsReorder = true
				break
			}
		} else {
			hasNonThinking = true
		}
	}
	if !needsReorder {
		return parts
	}
	out := make([]Content, 0, len(parts))
	for _, p := range parts {
		if p.Type == "thinking" {
			out = append(out, p)
		}
	}
	for _, p := range parts {
		if p.Type != "thinking" {
			out = append(out, p)
		}
	}
	return out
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

		// 用户消息：先筛出匹配前序 tool_use 的 tool_result，去掉孤立 tool_result。
		var keptResults []Content
		var otherParts []Content
		matched := map[string]bool{}
		for _, part := range msg.Content {
			if part.Type == "tool_result" {
				if pendingSet[part.ToolUseID] && !matched[part.ToolUseID] {
					keptResults = append(keptResults, part)
					matched[part.ToolUseID] = true
				}
				continue
			}
			otherParts = append(otherParts, part)
		}
		// 对缺失的 tool_use 补合成结果，全部 tool_result 放在普通用户正文前面（Anthropic 规范）。
		if len(pendingToolIDs) > 0 {
			for _, id := range pendingToolIDs {
				if !matched[id] {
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
				merged[n-1].Content = orderAssistantBlocks(merged[n-1].Content)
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
		if cp.Role == RoleAssistant {
			cp.Content = orderAssistantBlocks(cp.Content)
		}
		merged = append(merged, cp)
	}
	return merged
}
