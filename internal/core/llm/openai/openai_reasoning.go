// openai_reasoning.go 封装 OpenAI Chat 推理增量字段识别与 Responses 多推理项按 item_id/output_index 独立聚合。
package openai

import (
	"strings"

	"plume/internal/core/llm"
)

func extractChatReasoningDelta(reasoningContent, reasoning, reasoningText string) (text, field string) {
	if reasoningContent != "" {
		return reasoningContent, "reasoning_content"
	}
	if reasoning != "" {
		return reasoning, "reasoning"
	}
	if reasoningText != "" {
		return reasoningText, "reasoning_text"
	}
	return "", ""
}

type respReasoningItem struct {
	id        string
	outIdx    int
	hasOutIdx bool
	encrypted string
	text      strings.Builder
}

// respReasoningTracker 按 item_id / output_index 独立聚合单条 Responses 回复里的多个 reasoning 输出项，避免 ID 与密文错配。
type respReasoningTracker struct {
	order   []*respReasoningItem
	byID    map[string]*respReasoningItem
	byIndex map[int]*respReasoningItem
	active  *respReasoningItem
}

func (rt *respReasoningTracker) slot(id string, outIdx *int) *respReasoningItem {
	if id != "" && rt.byID != nil {
		if it := rt.byID[id]; it != nil {
			if outIdx != nil && !it.hasOutIdx {
				it.outIdx, it.hasOutIdx = *outIdx, true
				if rt.byIndex == nil {
					rt.byIndex = map[int]*respReasoningItem{}
				}
				rt.byIndex[*outIdx] = it
			}
			rt.active = it
			return it
		}
	}
	if outIdx != nil && rt.byIndex != nil {
		if it := rt.byIndex[*outIdx]; it != nil {
			if id != "" && it.id == "" {
				it.id = id
				if rt.byID == nil {
					rt.byID = map[string]*respReasoningItem{}
				}
				rt.byID[id] = it
			}
			rt.active = it
			return it
		}
	}
	if id == "" && outIdx == nil && rt.active != nil {
		return rt.active
	}
	it := &respReasoningItem{id: id}
	if outIdx != nil {
		it.outIdx, it.hasOutIdx = *outIdx, true
		if rt.byIndex == nil {
			rt.byIndex = map[int]*respReasoningItem{}
		}
		rt.byIndex[*outIdx] = it
	}
	if id != "" {
		if rt.byID == nil {
			rt.byID = map[string]*respReasoningItem{}
		}
		rt.byID[id] = it
	}
	rt.order = append(rt.order, it)
	rt.active = it
	return it
}

func (rt *respReasoningTracker) addSeparator(id string, outIdx *int, cb llm.StreamCallbacks) {
	it := rt.slot(id, outIdx)
	if it.text.Len() > 0 {
		it.text.WriteString("\n\n")
		if cb.OnThinking != nil {
			cb.OnThinking("\n\n")
		}
	}
}

func (rt *respReasoningTracker) addDelta(id string, outIdx *int, delta string, emitted *bool, cb llm.StreamCallbacks) {
	if delta == "" {
		return
	}
	*emitted = true
	it := rt.slot(id, outIdx)
	it.text.WriteString(delta)
	if cb.OnThinking != nil {
		cb.OnThinking(delta)
	}
}

func (rt *respReasoningTracker) applyOutputItem(outIdx *int, item openAIResponsesOutputItem) {
	if item.Type != "reasoning" {
		return
	}
	it := rt.slot(item.ID, outIdx)
	if item.ID != "" {
		it.id = item.ID
	}
	if item.EncryptedContent != "" {
		it.encrypted = item.EncryptedContent
	}
	if it.text.Len() == 0 {
		var parts []string
		for _, s := range item.Summary {
			if strings.TrimSpace(s.Text) != "" {
				parts = append(parts, s.Text)
			}
		}
		if len(parts) == 0 {
			for _, c := range item.Content {
				if strings.TrimSpace(c.Text) != "" {
					parts = append(parts, c.Text)
				}
			}
		}
		if len(parts) > 0 {
			it.text.WriteString(strings.Join(parts, "\n\n"))
		}
	}
}

func (rt *respReasoningTracker) toContents() []llm.Content {
	out := make([]llm.Content, 0, len(rt.order))
	for _, it := range rt.order {
		if it.text.Len() == 0 && it.encrypted == "" {
			continue
		}
		out = append(out, llm.Content{
			Type:             "thinking",
			Thinking:         it.text.String(),
			Signature:        it.id,
			EncryptedContent: it.encrypted,
			ReasoningField:   llm.ResponsesReasoningField,
		})
	}
	return out
}
