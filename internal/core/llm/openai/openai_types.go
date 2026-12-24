// openai_types.go 定义 OpenAI Chat Completions 与 Responses API 的流式事件、用量归一化与工具累加辅助结构。
package openai

import (
	"encoding/json"
	"plume/internal/core/llm"
	"strings"
)

var sseDoneMarker = []byte("[DONE]")

type chatToolAccum struct {
	slotIdx   int
	id        string
	name      string
	args      strings.Builder
	argsObj   map[string]any
	started   bool
	emittedID string
}

type respToolAccum struct {
	itemID  string
	callID  string
	name    string
	args    strings.Builder
	emitted bool
	built   bool
	cached  llm.Content
}

func (t *respToolAccum) resolvedID() string {
	if t.callID != "" {
		return t.callID
	}
	return t.itemID
}

func (t *respToolAccum) toContent() llm.Content {
	if t.built {
		return t.cached
	}
	raw := t.args.String()
	normalized, malformed := llm.ParseToolArguments(raw)
	t.cached = llm.Content{
		Type:           "tool_use",
		ID:             t.resolvedID(),
		Name:           t.name,
		Input:          normalized,
		RawInput:       strings.TrimSpace(raw),
		InputMalformed: malformed,
	}
	t.built = true
	return t.cached
}

func firstPositiveInt(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

func applyOpenAIChatUsage(dst *llm.Usage, u *openAIChatUsage) {
	var detailCached, detailWrite, detailCreate, singularCached int
	if u.PromptTokensDetails != nil {
		detailCached = u.PromptTokensDetails.CachedTokens
		detailWrite = u.PromptTokensDetails.CacheWriteTokens
		detailCreate = u.PromptTokensDetails.CacheCreationInputTokens
	}
	if u.PromptTokenDetails != nil {
		singularCached = u.PromptTokenDetails.CachedTokens
	}
	cacheRead := firstPositiveInt(
		detailCached,
		singularCached,
		u.PromptCacheHitTokens,
		u.CachedTokens,
		u.NumCachedTokens,
		u.CacheReadInputTokens,
	)
	cacheWrite := firstPositiveInt(
		detailWrite,
		detailCreate,
		u.CacheWriteTokens,
		u.CacheCreationInputTokens,
	)
	promptTokens := max(0, u.PromptTokens)
	completionTokens := max(0, u.CompletionTokens)
	*dst = llm.NormalizeOpenAIUsage(promptTokens, completionTokens, cacheRead, cacheWrite, u.PromptCacheMissTokens)
}

type openAIChatUsage struct {
	PromptTokens             int  `json:"prompt_tokens"`
	CompletionTokens         int  `json:"completion_tokens"`
	CachedTokens             int  `json:"cached_tokens"`
	NumCachedTokens          int  `json:"num_cached_tokens"`
	PromptCacheHitTokens     int  `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens    *int `json:"prompt_cache_miss_tokens"`
	CacheReadInputTokens     int  `json:"cache_read_input_tokens"`
	CacheWriteTokens         int  `json:"cache_write_tokens"`
	CacheCreationInputTokens int  `json:"cache_creation_input_tokens"`
	PromptTokensDetails      *struct {
		CachedTokens             int `json:"cached_tokens"`
		CacheWriteTokens         int `json:"cache_write_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"prompt_tokens_details"`
	PromptTokenDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_token_details"`
}

type openAIChatChunk struct {
	Choices []struct {
		FinishReason string           `json:"finish_reason"`
		Usage        *openAIChatUsage `json:"usage"`
		Delta        struct {
			Content          json.RawMessage `json:"content"`
			Refusal          string          `json:"refusal"`
			ReasoningContent string          `json:"reasoning_content"`
			Reasoning        string          `json:"reasoning"`
			ReasoningText    string          `json:"reasoning_text"`
			ToolCalls        []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string          `json:"name"`
					Arguments json.RawMessage `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *openAIChatUsage `json:"usage"`
	Error any              `json:"error"`
}

type openAIResponsesTextPart struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Refusal string `json:"refusal"`
}

type openAIResponsesOutputItem struct {
	ID               string                    `json:"id"`
	Type             string                    `json:"type"`
	Phase            string                    `json:"phase"`
	CallID           string                    `json:"call_id"`
	Name             string                    `json:"name"`
	Arguments        string                    `json:"arguments"`
	EncryptedContent string                    `json:"encrypted_content"`
	Summary          []openAIResponsesTextPart `json:"summary"`
	Content          []openAIResponsesTextPart `json:"content"`
}

type openAIResponsesEvent struct {
	Type        string                     `json:"type"`
	Code        string                     `json:"code"`
	Message     string                     `json:"message"`
	Delta       string                     `json:"delta"`
	ItemID      string                     `json:"item_id"`
	OutputIndex *int                       `json:"output_index"`
	Arguments   string                     `json:"arguments"`
	Item        *openAIResponsesOutputItem `json:"item"`
	Response    *struct {
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []openAIResponsesOutputItem `json:"output"`
		Error  *struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Usage *struct {
			InputTokens        int `json:"input_tokens"`
			OutputTokens       int `json:"output_tokens"`
			CacheWriteTokens   int `json:"cache_write_tokens"`
			InputTokensDetails *struct {
				CachedTokens     int `json:"cached_tokens"`
				CacheWriteTokens int `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	} `json:"response"`
	Error *struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type respMessageSlot struct {
	itemID  string
	hasSlot bool
	phase   string
	text    strings.Builder
}

// respMessageTracker 按 item_id / output_index 独立追踪 Responses 响应中的每条 message 项，
// 防止同轮多条 message 互相覆写 phase，并支持有损流在 response.completed 时按项补全遗漏正文。
type respMessageTracker struct {
	order  []*respMessageSlot
	byID   map[string]*respMessageSlot
	bySlot map[int]*respMessageSlot
}

func (t *respMessageTracker) lookupOrCreate(itemID string, outIdx *int, allowLatest bool) *respMessageSlot {
	if itemID != "" && t.byID != nil {
		if s := t.byID[itemID]; s != nil {
			if outIdx != nil {
				if t.bySlot == nil {
					t.bySlot = map[int]*respMessageSlot{}
				}
				t.bySlot[*outIdx] = s
				s.hasSlot = true
			}
			return s
		}
	}
	if outIdx != nil && t.bySlot != nil {
		if s := t.bySlot[*outIdx]; s != nil {
			if itemID != "" {
				s.itemID = itemID
				if t.byID == nil {
					t.byID = map[string]*respMessageSlot{}
				}
				t.byID[itemID] = s
			}
			return s
		}
	}
	if allowLatest && itemID == "" && outIdx == nil && len(t.order) > 0 {
		return t.order[len(t.order)-1]
	}
	s := &respMessageSlot{itemID: itemID, hasSlot: outIdx != nil}
	t.order = append(t.order, s)
	if itemID != "" {
		if t.byID == nil {
			t.byID = map[string]*respMessageSlot{}
		}
		t.byID[itemID] = s
	}
	if outIdx != nil {
		if t.bySlot == nil {
			t.bySlot = map[int]*respMessageSlot{}
		}
		t.bySlot[*outIdx] = s
	}
	return s
}

func (t *respMessageTracker) recordItem(itemID string, outIdx *int, phase string) {
	s := t.lookupOrCreate(itemID, outIdx, false)
	if p := validResponsesMessagePhase(phase); p != "" {
		s.phase = p
	}
}

func (t *respMessageTracker) appendDelta(itemID string, outIdx *int, delta string) {
	s := t.lookupOrCreate(itemID, outIdx, true)
	s.text.WriteString(delta)
}

func (t *respMessageTracker) backfillCompleted(outIdx int, item openAIResponsesOutputItem, onText func(string)) {
	var s *respMessageSlot
	if item.ID != "" && t.byID != nil {
		s = t.byID[item.ID]
	}
	if s == nil && t.bySlot != nil {
		s = t.bySlot[outIdx]
	}
	if s == nil {
		// 兼容省略 item_id 与 output_index 的极简代理：将匿名已流式槽位认领为当前 completed 项，避免重复输出。
		for _, cand := range t.order {
			if cand.itemID == "" && !cand.hasSlot {
				s = cand
				s.itemID = item.ID
				s.hasSlot = true
				if item.ID != "" {
					if t.byID == nil {
						t.byID = map[string]*respMessageSlot{}
					}
					t.byID[item.ID] = s
				}
				if t.bySlot == nil {
					t.bySlot = map[int]*respMessageSlot{}
				}
				t.bySlot[outIdx] = s
				break
			}
		}
	}
	if s == nil {
		idx := outIdx
		s = t.lookupOrCreate(item.ID, &idx, false)
	}
	if p := validResponsesMessagePhase(item.Phase); p != "" && s.phase == "" {
		s.phase = p
	}
	if s.text.Len() == 0 {
		for _, part := range item.Content {
			if part.Text != "" {
				s.text.WriteString(part.Text)
				if onText != nil {
					onText(part.Text)
				}
			}
		}
	}
}

func (t *respMessageTracker) hasAnyText() bool {
	for _, s := range t.order {
		if s.text.Len() > 0 {
			return true
		}
	}
	return false
}

func (t *respMessageTracker) hasNonEmptyText() bool {
	for _, s := range t.order {
		if strings.TrimSpace(s.text.String()) != "" {
			return true
		}
	}
	return false
}

func (t *respMessageTracker) toContents() []llm.Content {
	var out []llm.Content
	for _, s := range t.order {
		if s.text.Len() > 0 {
			out = append(out, llm.Content{Type: "text", Text: s.text.String(), Phase: s.phase})
		}
	}
	return out
}
