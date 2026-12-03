// openai_responses.go 实现 OpenAI Responses 协议（/v1/responses）的流式调用客户端。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"plume/internal/locales"
)

// OpenAIResponsesConfig 描述一个 OpenAI Responses 协议端点。
type OpenAIResponsesConfig struct {
	BaseURL   string
	APIKey    string
	Model     string
	Provider  string
	MaxTokens int
	Client    *http.Client
	Retry     *RetryPolicy
	Sleep     func(context.Context, time.Duration) error
}

// OpenAIResponses 使用 `/v1/responses` 流式调用模型。
type OpenAIResponses struct {
	config OpenAIResponsesConfig
}

// NewOpenAIResponses 构造 OpenAI Responses 客户端。
func NewOpenAIResponses(config OpenAIResponsesConfig) *OpenAIResponses {
	return &OpenAIResponses{config: config}
}

// Stream 以默认选项流式调用模型。
func (o *OpenAIResponses) Stream(ctx context.Context, history []Message, onText func(string)) (Message, error) {
	return o.StreamWithOptions(ctx, history, StreamOptions{}, StreamCallbacks{OnText: onText})
}

// StreamWithOptions 发起带思考档位、工具定义与自动退避重试的 Responses 流式请求。
func (o *OpenAIResponses) StreamWithOptions(ctx context.Context, history []Message, opts StreamOptions, cb StreamCallbacks) (Message, error) {
	return runWithStreamRetry(ctx, o.config.Retry, opts.Retry, opts.RetrySource, o.config.Sleep, cb, func(startedAt time.Time) (Message, bool, error) {
		return o.streamOnce(ctx, history, opts, cb, startedAt)
	})
}

type respToolAccum struct {
	itemID string
	callID string
	name   string
	args   strings.Builder
}

func (t *respToolAccum) resolvedID() string {
	if t.callID != "" {
		return t.callID
	}
	return t.itemID
}

func (o *OpenAIResponses) streamOnce(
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
		API:       string(APIOpenAIResponses),
		Provider:  providerName,
		Model:     o.config.Model,
		Usage:     &Usage{},
		StartedAt: startedAt.UnixMilli(),
	}

	var textBuf, thinkBuf strings.Builder
	var toolOrder []string
	toolsByItem := map[string]*respToolAccum{}
	emitted := false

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
		for _, itemID := range toolOrder {
			tc := toolsByItem[itemID]
			if tc == nil || tc.name == "" {
				continue
			}
			raw := strings.TrimSpace(tc.args.String())
			if raw == "" || !json.Valid([]byte(raw)) {
				raw = "{}"
			}
			content = append(content, Content{Type: "tool_use", ID: tc.resolvedID(), Name: tc.name, Input: json.RawMessage(raw)})
		}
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

	status, incompleteReason := "", ""
	err = readEvents(resp.Body, func(event string, data []byte) error {
		trimmed := strings.TrimSpace(string(data))
		if trimmed == "" || trimmed == "[DONE]" {
			return nil
		}
		var ev openAIResponsesEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			return nil
		}
		evType := ev.Type
		if evType == "" {
			evType = event
		}
		switch evType {
		case "response.output_text.delta":
			if ev.Delta != "" {
				if reply.FirstWordAt == 0 {
					reply.FirstWordAt = time.Now().UnixMilli()
				}
				emitted = true
				textBuf.WriteString(ev.Delta)
				if cb.OnText != nil {
					cb.OnText(ev.Delta)
				}
			}
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if ev.Delta != "" {
				emitted = true
				thinkBuf.WriteString(ev.Delta)
				if cb.OnThinking != nil {
					cb.OnThinking(ev.Delta)
				}
			}
		case "response.output_item.added":
			if ev.Item != nil && ev.Item.Type == "function_call" {
				itemID := ev.Item.ID
				if itemID == "" {
					itemID = ev.Item.CallID
				}
				tc := &respToolAccum{itemID: itemID, callID: ev.Item.CallID, name: ev.Item.Name}
				if ev.Item.Arguments != "" {
					tc.args.WriteString(ev.Item.Arguments)
				}
				toolsByItem[itemID] = tc
				toolOrder = append(toolOrder, itemID)
				emitted = true
				if cb.OnToolUseStart != nil && tc.name != "" {
					cb.OnToolUseStart(tc.resolvedID(), tc.name)
				}
			}
		case "response.function_call_arguments.delta":
			if tc := toolsByItem[ev.ItemID]; tc != nil && ev.Delta != "" {
				emitted = true
				tc.args.WriteString(ev.Delta)
				if cb.OnToolUseDelta != nil {
					cb.OnToolUseDelta(tc.resolvedID(), ev.Delta)
				}
			}
		case "response.output_item.done":
			if ev.Item != nil && ev.Item.Type == "function_call" {
				itemID := ev.Item.ID
				if itemID == "" {
					itemID = ev.Item.CallID
				}
				tc := toolsByItem[itemID]
				if tc == nil {
					tc = &respToolAccum{itemID: itemID, callID: ev.Item.CallID, name: ev.Item.Name}
					toolsByItem[itemID] = tc
					toolOrder = append(toolOrder, itemID)
				}
				if ev.Item.Arguments != "" && tc.args.Len() == 0 {
					tc.args.WriteString(ev.Item.Arguments)
				}
				if cb.OnToolUse != nil && tc.name != "" {
					raw := strings.TrimSpace(tc.args.String())
					if raw == "" || !json.Valid([]byte(raw)) {
						raw = "{}"
					}
					cb.OnToolUse(Content{Type: "tool_use", ID: tc.resolvedID(), Name: tc.name, Input: json.RawMessage(raw)})
				}
			}
		case "response.completed", "response.incomplete":
			if ev.Response != nil {
				status = ev.Response.Status
				if ev.Response.IncompleteDetails != nil {
					incompleteReason = ev.Response.IncompleteDetails.Reason
				}
				if ev.Response.Usage != nil {
					reply.Usage.Input = ev.Response.Usage.InputTokens
					reply.Usage.Output = ev.Response.Usage.OutputTokens
					if ev.Response.Usage.InputTokensDetails != nil {
						reply.Usage.CacheRead = ev.Response.Usage.InputTokensDetails.CachedTokens
					}
				}
			}
		case "response.failed":
			if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
				return classifyStreamEventError(ev.Response.Error.Code, ev.Response.Error.Message)
			}
			return Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()}
		case "error":
			if ev.Error != nil && ev.Error.Message != "" {
				return classifyStreamEventError(ev.Error.Type, ev.Error.Message)
			}
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}

	if len(toolOrder) > 0 {
		return finish(StopToolUse, nil)
	}
	if status == "incomplete" && incompleteReason == "max_output_tokens" {
		return finish(StopLength, nil)
	}
	if status == "" && !emitted {
		return failed(Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
	}
	return finish(StopDone, nil)
}

func (o *OpenAIResponses) newRequest(ctx context.Context, history []Message, opts StreamOptions) (*http.Request, error) {
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = o.config.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}

	input, err := encodeOpenAIResponsesInput(history, opts.MediaDir)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":             o.config.Model,
		"input":             input,
		"stream":            true,
		"max_output_tokens": maxTokens,
	}
	if strings.TrimSpace(opts.System) != "" {
		payload["instructions"] = opts.System
	}
	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	if supportsThinking && effort != ThinkingOff {
		payload["reasoning"] = map[string]any{"effort": string(effort), "summary": "auto"}
	} else if supportsThinking && !thinkingAlwaysOn(o.config.Model) && !responsesRefusesThinkingNone(o.config.Model) && opts.SupportsThinking != nil {
		payload["reasoning"] = map[string]any{"effort": "none"}
	}
	if len(opts.Tools) > 0 {
		tools := make([]map[string]any, 0, len(opts.Tools))
		for _, t := range opts.Tools {
			tools = append(tools, map[string]any{
				"type":        "function",
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.InputSchema,
			})
		}
		payload["tools"] = tools
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, joinURL(o.config.BaseURL, "/v1/responses"), bytes.NewReader(body))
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

type openAIResponsesEvent struct {
	Type   string `json:"type"`
	Delta  string `json:"delta"`
	ItemID string `json:"item_id"`
	Item   *struct {
		ID        string `json:"id"`
		Type      string `json:"type"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"item"`
	Response *struct {
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Usage *struct {
			InputTokens        int `json:"input_tokens"`
			OutputTokens       int `json:"output_tokens"`
			InputTokensDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	} `json:"response"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}
