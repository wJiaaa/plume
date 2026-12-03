// openai_chat.go 实现 OpenAI Chat Completions 协议（/v1/chat/completions）的流式调用客户端与工具调用拼装。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"plume/internal/locales"
)

// OpenAIChatConfig 描述一个 OpenAI Chat Completions 协议端点。
type OpenAIChatConfig struct {
	BaseURL   string
	APIKey    string
	Model     string
	Provider  string
	MaxTokens int
	Client    *http.Client
	Retry     *RetryPolicy
	Sleep     func(context.Context, time.Duration) error
}

// OpenAIChat 使用 `/v1/chat/completions` 流式调用模型，支持文本、思考增量、工具调用与图片输入。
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

// StreamWithOptions 发起带思考档位、工具声明与退避重试的 Chat Completions 流式请求。
func (o *OpenAIChat) StreamWithOptions(ctx context.Context, history []Message, opts StreamOptions, cb StreamCallbacks) (Message, error) {
	return runWithStreamRetry(ctx, o.config.Retry, opts.Retry, opts.RetrySource, o.config.Sleep, cb, func(startedAt time.Time) (Message, bool, error) {
		return o.streamOnce(ctx, history, opts, cb, startedAt)
	})
}

type chatToolAccum struct {
	id        string
	name      string
	args      strings.Builder
	started   bool
	emittedID string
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

	var textBuf, thinkBuf strings.Builder
	toolsByIdx := map[int]*chatToolAccum{}
	emitted := false

	collectTools := func() []Content {
		indices := make([]int, 0, len(toolsByIdx))
		for idx := range toolsByIdx {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		var out []Content
		for _, idx := range indices {
			tc := toolsByIdx[idx]
			if tc.name == "" {
				continue
			}
			id := tc.id
			if id == "" {
				id = fmt.Sprintf("call_%d", idx)
			}
			raw := strings.TrimSpace(tc.args.String())
			if raw == "" || !json.Valid([]byte(raw)) {
				raw = "{}"
			}
			out = append(out, Content{Type: "tool_use", ID: id, Name: tc.name, Input: json.RawMessage(raw)})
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
		client = http.DefaultClient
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
	err = readEvents(resp.Body, func(_ string, data []byte) error {
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" || trimmed == "[DONE]" {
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
			reply.Usage.Input = chunk.Usage.PromptTokens
			reply.Usage.Output = chunk.Usage.CompletionTokens
			if chunk.Usage.PromptTokensDetails != nil {
				reply.Usage.CacheRead = chunk.Usage.PromptTokensDetails.CachedTokens
			}
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
			d := choice.Delta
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
				acc := toolsByIdx[tc.Index]
				if acc == nil {
					acc = &chatToolAccum{}
					toolsByIdx[tc.Index] = acc
				}
				if tc.ID != "" {
					acc.id = tc.ID
				}
				if tc.Function.Name != "" {
					acc.name += tc.Function.Name
				}
				if !acc.started && acc.name != "" {
					acc.started = true
					acc.emittedID = acc.id
					if acc.emittedID == "" {
						acc.emittedID = fmt.Sprintf("call_%d", tc.Index)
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

	if cb.OnToolUse != nil {
		for _, tool := range collectTools() {
			cb.OnToolUse(tool)
		}
	}

	switch finishReason {
	case "tool_calls", "function_call":
		return finish(StopToolUse, nil)
	case "length":
		return finish(StopLength, nil)
	case "":
		if len(toolsByIdx) > 0 {
			return finish(StopToolUse, nil)
		}
		if !emitted {
			return failed(Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
		}
		return finish(StopDone, nil)
	default:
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

	msgs, err := encodeOpenAIChatMessages(opts.System, history, opts.MediaDir)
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
	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	if supportsThinking && effort != ThinkingOff {
		payload["reasoning_effort"] = string(effort)
	} else if supportsThinking && !thinkingAlwaysOn(o.config.Model) && !chatRefusesThinkingNone(o.config.Model) {
		// 显式关闭，避免兼容端点默认开启思考；旧调用方没有能力字段时仍保持旧请求形状。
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

type openAIChatChunk struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}
