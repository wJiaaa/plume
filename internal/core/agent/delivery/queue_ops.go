// queue_ops.go 提供内存中队列的安全插话排序、防越界拖拽校验、延迟出队发送原语，以及步骤边界插话请求副本说明构造。
package delivery

import (
	"plume/internal/core/llm"
	"plume/internal/core/session"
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

// InsertSteeredInSlice 将插话项插入切片内所有已有 Steered 项之后、所有普通排队项之前，保持相对顺序稳定。
func InsertSteeredInSlice(queue []session.QueueItem, item session.QueueItem) []session.QueueItem {
	item.Steered = true
	// 若同 ID 已存在，先移除旧位置再按插话段尾重插。
	filtered := make([]session.QueueItem, 0, len(queue)+1)
	for _, it := range queue {
		if item.ID != "" && it.ID == item.ID {
			continue
		}
		filtered = append(filtered, it)
	}
	insertAt := 0
	for insertAt < len(filtered) && filtered[insertAt].Steered {
		insertAt++
	}
	out := make([]session.QueueItem, 0, len(filtered)+1)
	out = append(out, filtered[:insertAt]...)
	out = append(out, item)
	out = append(out, filtered[insertAt:]...)
	return out
}

// PromoteInSlice 将指定 ID 项提升为插话项（steer=true 移至插话段尾）或普通队列首（steer=false）。
func PromoteInSlice(queue []session.QueueItem, itemID string, steer bool) ([]session.QueueItem, session.QueueItem, bool) {
	idx := -1
	for i := range queue {
		if queue[i].ID == itemID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return queue, session.QueueItem{}, false
	}
	picked := queue[idx]
	picked.Steered = steer
	rest := make([]session.QueueItem, 0, len(queue)-1)
	rest = append(rest, queue[:idx]...)
	rest = append(rest, queue[idx+1:]...)

	insertAt := 0
	for insertAt < len(rest) && rest[insertAt].Steered {
		insertAt++
	}
	out := make([]session.QueueItem, 0, len(queue))
	out = append(out, rest[:insertAt]...)
	out = append(out, picked)
	out = append(out, rest[insertAt:]...)
	return out, picked, true
}

// CanMoveItemInSlice 报告队列项是否允许移动以及允许移动的最小下标（Steered 项禁止拖动，普通项不能越过 Steered 区）。
func CanMoveItemInSlice(queue []session.QueueItem, itemID string) (idx int, minIdx int, movable bool) {
	idx = -1
	steeredCount := 0
	for i := range queue {
		if queue[i].Steered {
			steeredCount++
		}
		if queue[i].ID == itemID {
			idx = i
		}
	}
	if idx < 0 || queue[idx].Steered {
		return idx, steeredCount, false
	}
	return idx, steeredCount, len(queue)-steeredCount > 1
}

// SafeSendNow 先校验条件并执行 dispatch，仅在确认能够发出后才从队列移除目标项，杜绝提前 take 导致的消息丢失。
func SafeSendNow(queue []session.QueueItem, itemID string, dispatch func(item session.QueueItem) bool) ([]session.QueueItem, bool) {
	idx := -1
	for i := range queue {
		if queue[i].ID == itemID {
			idx = i
			break
		}
	}
	if idx < 0 || dispatch == nil {
		return queue, false
	}
	picked := queue[idx]
	if !dispatch(picked) {
		return queue, false
	}
	out := make([]session.QueueItem, 0, len(queue)-1)
	out = append(out, queue[:idx]...)
	out = append(out, queue[idx+1:]...)
	return out, true
}
