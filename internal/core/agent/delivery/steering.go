// steering.go 为步骤边界插话（Steer）与用户打断场景构造仅作用于请求副本的上下文说明，绝不篡改已落盘历史。
package delivery

import (
	"plume/internal/core/llm"
)

const (
	// SteerNoteText 附加在步骤边界刚接入的插话用户消息之前/之后，提醒模型结合新要求调整接下来的步骤。
	SteerNoteText = "[The user sent a steering message while you were working. Incorporate this new direction into your next step without losing valid work already done.]"
	// InterruptedSteerNoteText 用于用户主动取消前一步并改发新消息时的请求副本说明。
	InterruptedSteerNoteText = "[The user interrupted the previous step to redirect you. Address their latest message directly.]"
)

// WithSteeringNote 在发往模型的消息切片副本中，为最近一条带 Steered 标记的用户消息附加轻量系统引导说明；
// 原切片与磁盘记录保持完全不变。
func WithSteeringNote(messages []llm.Message, interrupted bool) []llm.Message {
	if len(messages) == 0 {
		return messages
	}
	targetIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == llm.RoleUser && !messages[i].IsToolResultOnly() && !messages[i].Synthetic {
			if messages[i].Steered {
				targetIdx = i
			}
			break
		}
	}
	if targetIdx < 0 {
		return messages
	}
	note := SteerNoteText
	if interrupted {
		note = InterruptedSteerNoteText
	}
	out := make([]llm.Message, len(messages))
	copy(out, messages)
	msg := out[targetIdx]
	content := make([]llm.Content, 0, len(msg.Content)+1)
	content = append(content, llm.Content{Type: "text", Text: note})
	content = append(content, msg.Content...)
	msg.Content = content
	out[targetIdx] = msg
	return out
}
