// openai_chat.go 实现 OpenAI Chat Completions 协议（/v1/chat/completions）的流式调用客户端与工具调用拼装。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"plume/internal/locales"
)

// OpenAIChatConfig 描述一个 OpenAI Chat Completions 协议端点。
type OpenAIChatConfig struct {
	BaseURL       string
	APIKey        string
	Model         string
	Provider      string
	MaxTokens     int
	Client        *http.Client
	Retry         *RetryPolicy
	RetryProvider func() RetryPolicy
	Sleep         func(context.Context, time.Duration) error
}

// OpenAIChat 使用 `/v1/chat/completions` 流式调用模型，支持文本、思考增量、多模态工具结果与双轨重试。
type OpenAIChat struct {
	config OpenAIChatConfig
}

// NewOpenAIChat 构造 OpenAI Chat Completions 客户端。
func NewOpenAIChat(config OpenAIChatConfig) *OpenAIChat {
	return &OpenAIChat{config: config}
}

// Stream 以默认选项流式调用模型。
func (o *OpenAIChat) Stream(ctx context.Context, history []Message, onText func(string)) (Message, error) {
	return o.StreamWithOptions(ctx, history, StreamOptions{}, StreamCallbacks{OnText: onText})
}

// StreamWithOptions 发起带思考档位、工具声明与双轨热生效重试的 Chat Completions 流式请求。
func (o *OpenAIChat) StreamWithOptions(ctx context.Context, history []Message, opts StreamOptions, cb StreamCallbacks) (Message, error) {
	return runWithStreamRetry(
		ctx,
		o.config.Retry,
		opts.Retry,
		pickRetryProvider(o.config.RetryProvider, opts.RetryProvider),
		o.config.Sleep,
		cb,
		func(startedAt time.Time) (Message, bool, error) {
			return o.streamOnce(ctx, history, opts, cb, startedAt)
		},
	)
}

func (o *OpenAIChat) streamOnce(
	ctx context.Context,
	history []Message,
	opts StreamOptions,
	cb StreamCallbacks,
	startedAt time.Time,
) (Message, bool, error) {
	providerName := o.config.Provider
	if providerName == "" {
		providerName = "openai"
	}
	reply := Message{
		Role:      RoleAssistant,
		API:       string(APIOpenAIChat),
		Provider:  providerName,
		Model:     o.config.Model,
		Usage:     &Usage{},
		StartedAt: startedAt.UnixMilli(),
	}

	var textBuf, thinkBuf, refusalBuf strings.Builder
	var toolSlots []*chatToolAccum
	slotByIndex := map[int]*chatToolAccum{}
	slotByID := map[string]*chatToolAccum{}
	emitted := false

	findToolSlot := func(indexPtr *int, id string) *chatToolAccum {
		if id != "" {
			if existing, ok := slotByID[id]; ok {
				return existing
			}
		}
		if indexPtr != nil {
			idx := *indexPtr
			if existing, ok := slotByIndex[idx]; ok {
				// 若同一 index 携带不同非空 id，强制新开槽位防止多工具串台覆盖。
				if id == "" || existing.id == "" || existing.id == id {
					if id != "" && existing.id == "" {
						existing.id = id
						slotByID[id] = existing
					}
					return existing
				}
			}
			acc := &chatToolAccum{slotIdx: len(toolSlots), id: id}
			toolSlots = append(toolSlots, acc)
			slotByIndex[idx] = acc
			if id != "" {
				slotByID[id] = acc
			}
			return acc
		}
		// 缺省 index 时：有新 id 开新槽位，无 id 续写最后一个槽位。
		if id == "" && len(toolSlots) > 0 {
			return toolSlots[len(toolSlots)-1]
		}
		acc := &chatToolAccum{slotIdx: len(toolSlots), id: id}
		toolSlots = append(toolSlots, acc)
		if id != "" {
			slotByID[id] = acc
		}
		return acc
	}

	collectTools := func() []Content {
		var out []Content
		for i, tc := range toolSlots {
			if tc.name == "" {
				continue
			}
			// 保持与 OnToolUseStart/OnToolUseDelta 已派发的 emittedID 严格一致。
			id := tc.emittedID
			if id == "" {
				id = tc.id
			}
			if id == "" {
				id = fmt.Sprintf("call_%d", i)
			}
			raw := tc.args.String()
			normalized, malformed := ParseToolArguments(raw)
			out = append(out, Content{
				Type:           "tool_use",
				ID:             id,
				Name:           tc.name,
				Input:          normalized,
				RawInput:       strings.TrimSpace(raw),
				InputMalformed: malformed,
			})
		}
		return out
	}

	finish := func(stopReason string, err error) (Message, bool, error) {
		nowMs := time.Now().UnixMilli()
		reply.Timestamp = nowMs
		reply.FinishedAt = nowMs
		var content []Content
		if thinkBuf.Len() > 0 {
			content = append(content, Content{Type: "thinking", Thinking: thinkBuf.String()})
		}
		if textBuf.Len() > 0 {
			content = append(content, Content{Type: "text", Text: textBuf.String()})
		}
		content = append(content, collectTools()...)
		if len(content) == 0 {
			content = append(content, Content{Type: "text", Text: ""})
		}
		reply.Content = content
		reply.Usage.Total = reply.Usage.Input + reply.Usage.Output + reply.Usage.CacheRead + reply.Usage.CacheWrite
		reply.StopReason = stopReason
		if err != nil && stopReason == StopError {
			reply.ErrorMessage = err.Error()
		}
		return reply, emitted, err
	}
	failed := func(err error) (Message, bool, error) {
		if ctx.Err() != nil {
			return finish(StopAborted, nil)
		}
		return finish(StopError, err)
	}

	req, err := o.newRequest(ctx, history, opts)
	if err != nil {
		return finish(StopError, err)
	}
	client := o.config.Client
	if client == nil {
		client = defaultStreamHTTPClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return failed(classifyTransportError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return failed(classifyHTTPFailure(resp.StatusCode, resp.Status, resp.Header, string(body)))
	}

	finishReason := ""
	sawDone := false
	err = readEventsWithTimeout(ctx, resp.Body, opts.IdleTimeout, func(_ string, data []byte) error {
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" {
			return nil
		}
		if trimmed == "[DONE]" {
			sawDone = true
			return nil
		}
		var chunk openAIChatChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return nil
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return classifyStreamEventError(chunk.Error.Type, chunk.Error.Message)
		}
		if chunk.Usage != nil {
			applyOpenAIChatUsage(reply.Usage, chunk.Usage)
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
			d := choice.Delta
			if d.Refusal != "" {
				emitted = true
				refusalBuf.WriteString(d.Refusal)
			}
			reasoning := d.ReasoningContent
			if reasoning == "" {
				reasoning = d.Reasoning
			}
			if reasoning != "" {
				emitted = true
				thinkBuf.WriteString(reasoning)
				if cb.OnThinking != nil {
					cb.OnThinking(reasoning)
				}
			}
			if d.Content != "" {
				if reply.FirstWordAt == 0 {
					reply.FirstWordAt = time.Now().UnixMilli()
				}
				emitted = true
				textBuf.WriteString(d.Content)
				if cb.OnText != nil {
					cb.OnText(d.Content)
				}
			}
			for _, tc := range d.ToolCalls {
				acc := findToolSlot(tc.Index, tc.ID)
				if tc.Function.Name != "" {
					acc.name += tc.Function.Name
				}
				if !acc.started && acc.name != "" {
					acc.started = true
					acc.emittedID = acc.id
					if acc.emittedID == "" {
						acc.emittedID = fmt.Sprintf("call_%d", acc.slotIdx)
					}
					emitted = true
					if cb.OnToolUseStart != nil {
						cb.OnToolUseStart(acc.emittedID, acc.name)
					}
				}
				if tc.Function.Arguments != "" {
					emitted = true
					acc.args.WriteString(tc.Function.Arguments)
					if cb.OnToolUseDelta != nil && acc.emittedID != "" {
						cb.OnToolUseDelta(acc.emittedID, tc.Function.Arguments)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}
	if refusalBuf.Len() > 0 && textBuf.Len() == 0 && len(toolSlots) == 0 {
		return failed(Failure{Kind: FailureFatal, Summary: locales.LlmServiceError(), Detail: strings.TrimSpace(refusalBuf.String())})
	}

	dispatchTools := func() {
		if cb.OnToolUse != nil {
			for _, tool := range collectTools() {
				cb.OnToolUse(tool)
			}
		}
	}

	switch finishReason {
	case "tool_calls", "function_call":
		dispatchTools()
		return finish(StopToolUse, nil)
	case "length":
		dispatchTools()
		return finish(StopLength, nil)
	case "content_filter":
		return failed(Failure{Kind: FailureFatal, Summary: locales.LlmServiceError(), Detail: "content_filter"})
	case "":
		if !sawDone {
			return failed(Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
		}
		if len(toolSlots) > 0 {
			dispatchTools()
			return finish(StopToolUse, nil)
		}
		if !emitted {
			return failed(Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
		}
		return finish(StopDone, nil)
	default:
		dispatchTools()
		return finish(StopDone, nil)
	}
}

func (o *OpenAIChat) newRequest(ctx context.Context, history []Message, opts StreamOptions) (*http.Request, error) {
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = o.config.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}

	msgs, err := encodeOpenAIChatMessages(opts.System, history, opts.MediaDir, supportsImagesFlag(opts.SupportsImages))
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":          o.config.Model,
		"messages":       msgs,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		"max_tokens":     maxTokens,
	}
	if strings.TrimSpace(opts.SessionID) != "" {
		payload["prompt_cache_key"] = strings.TrimSpace(opts.SessionID)
	}
	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	if supportsThinking && effort != ThinkingOff {
		payload["reasoning_effort"] = string(effort)
	} else if supportsThinking && !thinkingAlwaysOn(o.config.Model) && !chatRefusesThinkingNone(o.config.Model) {
		if opts.SupportsThinking != nil {
			payload["reasoning_effort"] = "none"
		}
	}
	if len(opts.Tools) > 0 {
		tools := make([]map[string]any, 0, len(opts.Tools))
		for _, t := range opts.Tools {
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  t.InputSchema,
				},
			})
		}
		payload["tools"] = tools
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, joinURL(o.config.BaseURL, "/v1/chat/completions"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	req.Header.Set("user-agent", "Plume")
	if o.config.APIKey != "" {
		req.Header.Set("authorization", "Bearer "+o.config.APIKey)
	}
	return req, nil
}
