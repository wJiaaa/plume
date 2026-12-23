// openai_types.go 定义 OpenAI Chat Completions 与 Responses API 的流式事件、用量归一化与工具累加辅助结构。
package openai

import (
	"plume/internal/core/llm"
	"strings"
)

var sseDoneMarker = []byte("[DONE]")

type chatToolAccum struct {
	slotIdx   int
	id        string
	name      string
	args      strings.Builder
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

func applyOpenAIChatUsage(dst *llm.Usage, u *openAIChatUsage) {
	cacheRead := u.PromptCacheHitTokens
	cacheWrite := u.CacheWriteTokens
	if u.PromptTokensDetails != nil {
		if u.PromptTokensDetails.CachedTokens > 0 {
			cacheRead = u.PromptTokensDetails.CachedTokens
		}
		if u.PromptTokensDetails.CacheWriteTokens > 0 {
			cacheWrite = u.PromptTokensDetails.CacheWriteTokens
		}
	}
	*dst = llm.NormalizeOpenAIUsage(u.PromptTokens, u.CompletionTokens, cacheRead, cacheWrite, u.PromptCacheMissTokens)
}

type openAIChatUsage struct {
	PromptTokens          int  `json:"prompt_tokens"`
	CompletionTokens      int  `json:"completion_tokens"`
	PromptCacheHitTokens  int  `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens *int `json:"prompt_cache_miss_tokens"`
	CacheWriteTokens      int  `json:"cache_write_tokens"`
	PromptTokensDetails   *struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
}

type openAIChatChunk struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Content          string `json:"content"`
			Refusal          string `json:"refusal"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ReasoningText    string `json:"reasoning_text"`
			ToolCalls        []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *openAIChatUsage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type openAIResponsesTextPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type openAIResponsesOutputItem struct {
	ID               string                    `json:"id"`
	Type             string                    `json:"type"`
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
