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
	BaseURL     string
	APIKey      string
	TokenSource func(context.Context) (string, error)
	Model       string
	Provider    string
	Route       string
	MaxTokens   int
	Client      *http.Client
	Retry       *RetryPolicy
	Sleep       func(context.Context, time.Duration) error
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

// StreamWithOptions 发起带思考档位、多模态工具结果、工具定义与双轨热生效重试的 Responses 流式请求。
func (o *OpenAIResponses) StreamWithOptions(ctx context.Context, history []Message, opts StreamOptions, cb StreamCallbacks) (Message, error) {
	return runWithStreamRetry(ctx, o.config.Retry, opts.Retry, opts.RetrySource, o.config.Sleep, cb, func(startedAt time.Time) (Message, bool, error) {
		return o.streamOnce(ctx, history, opts, cb, startedAt)
	})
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

	var textBuf, thinkBuf, refusalBuf strings.Builder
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
			content = append(content, tc.toContent())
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
		return failed(err)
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

	status, incompleteReason := "", ""
	err = readEventsWithTimeout(ctx, resp.Body, opts.IdleTimeout, func(event string, data []byte) error {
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
		case "response.refusal.delta":
			if ev.Delta != "" {
				emitted = true
				refusalBuf.WriteString(ev.Delta)
			}
		case "response.reasoning_summary_part.added":
			if thinkBuf.Len() > 0 {
				thinkBuf.WriteString("\n\n")
				if cb.OnThinking != nil {
					cb.OnThinking("\n\n")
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
				initArgs := strings.TrimSpace(ev.Item.Arguments)
				if initArgs != "" && initArgs != "null" && !isEmptyJSONObject([]byte(initArgs)) {
					tc.args.WriteString(initArgs)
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
		case "response.function_call_arguments.done":
			if tc := toolsByItem[ev.ItemID]; tc != nil && ev.Arguments != "" && tc.args.Len() == 0 {
				tc.args.WriteString(ev.Arguments)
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
				} else {
					if tc.callID == "" && ev.Item.CallID != "" {
						tc.callID = ev.Item.CallID
					}
					if tc.name == "" && ev.Item.Name != "" {
						tc.name = ev.Item.Name
					}
				}
				if ev.Item.Arguments != "" && tc.args.Len() == 0 {
					tc.args.WriteString(ev.Item.Arguments)
				}
				if !tc.emitted && tc.name != "" {
					emitted = true
					tc.emitted = true
					if cb.OnToolUse != nil {
						cb.OnToolUse(tc.toContent())
					}
				}
			}
		case "response.completed", "response.incomplete":
			if ev.Response != nil {
				status = ev.Response.Status
				if ev.Response.IncompleteDetails != nil {
					incompleteReason = ev.Response.IncompleteDetails.Reason
				}
				if ev.Response.Usage != nil {
					u := ev.Response.Usage
					cacheRead, cacheWrite := 0, u.CacheWriteTokens
					if u.InputTokensDetails != nil {
						cacheRead = u.InputTokensDetails.CachedTokens
						if u.InputTokensDetails.CacheWriteTokens > 0 {
							cacheWrite = u.InputTokensDetails.CacheWriteTokens
						}
					}
					*reply.Usage = NormalizeOpenAIUsage(u.InputTokens, u.OutputTokens, cacheRead, cacheWrite, nil)
				}
			}
			if status == "" {
				if evType == "response.incomplete" {
					status = "incomplete"
				} else {
					status = "completed"
				}
			}
		case "response.failed":
			if ev.Response != nil && ev.Response.Error != nil {
				e := ev.Response.Error
				errCode := strings.TrimSpace(e.Code)
				errType := strings.TrimSpace(e.Type)
				if errCode == "" {
					errCode = errType
				}
				msg := combineSSEErrorMessage(errCode, errType, e.Message)
				if errCode != "" || msg != "" {
					return classifyStreamEventError(errCode, msg)
				}
			}
			return Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()}
		case "error":
			if ev.Error != nil && (ev.Error.Message != "" || ev.Error.Code != "" || ev.Error.Type != "") {
				errCode := strings.TrimSpace(ev.Error.Code)
				errType := strings.TrimSpace(ev.Error.Type)
				if errCode == "" {
					errCode = errType
				}
				return classifyStreamEventError(errCode, combineSSEErrorMessage(errCode, errType, ev.Error.Message))
			}
			// 兼容 OpenAI Responses 规范的扁平 ResponseErrorEvent（顶层 code/message 无嵌套 error 对象）。
			if strings.TrimSpace(ev.Code) != "" || strings.TrimSpace(ev.Message) != "" {
				return classifyStreamEventError(strings.TrimSpace(ev.Code), ev.Message)
			}
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}
	if refusalBuf.Len() > 0 && textBuf.Len() == 0 && len(toolOrder) == 0 {
		return failed(Failure{Kind: FailureFatal, Summary: locales.LlmServiceError(), Detail: strings.TrimSpace(refusalBuf.String())})
	}
	if status == "incomplete" && incompleteReason == "content_filter" {
		return failed(Failure{Kind: FailureFatal, Summary: locales.LlmServiceError(), Detail: "content_filter"})
	}
	if status == "" {
		return failed(Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
	}
	if cb.OnToolUse != nil {
		for _, itemID := range toolOrder {
			if tc := toolsByItem[itemID]; tc != nil && tc.name != "" && !tc.emitted {
				tc.emitted = true
				cb.OnToolUse(tc.toContent())
			}
		}
	}
	if len(toolOrder) > 0 {
		if status == "incomplete" && incompleteReason == "max_output_tokens" {
			return finish(StopLength, nil)
		}
		return finish(StopToolUse, nil)
	}
	if status == "incomplete" && incompleteReason == "max_output_tokens" {
		return finish(StopLength, nil)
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

	route := strings.TrimSpace(opts.Route)
	if route == "" {
		route = strings.TrimSpace(o.config.Route)
	}
	isChatGPTPlan := route == ProviderRouteChatGPTPlan
	toolNamespace := ""
	if isChatGPTPlan {
		toolNamespace = "plume"
	}

	input, err := encodeOpenAIResponsesInput(history, opts.MediaDir, supportsImagesFlag(opts.SupportsImages), opts.ResponsesImageMode, toolNamespace)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":  o.config.Model,
		"input":  input,
		"stream": true,
		"store":  false,
	}
	// chatgpt-plan 订阅通道禁止发送 max_output_tokens / temperature / top_p。
	if !isChatGPTPlan {
		payload["max_output_tokens"] = maxTokens
	}
	if strings.TrimSpace(opts.SessionID) != "" {
		payload["prompt_cache_key"] = strings.TrimSpace(opts.SessionID)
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
	if wireTools := buildResponsesToolsPayload(opts.Tools, isChatGPTPlan); len(wireTools) > 0 {
		payload["tools"] = wireTools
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
	bearer, err := resolveResponsesBearer(ctx, o.config.APIKey, o.config.TokenSource)
	if err != nil {
		return nil, err
	}
	if bearer != "" {
		req.Header.Set("authorization", "Bearer "+bearer)
	}
	return req, nil
}
