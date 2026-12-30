// openai_chat.go 实现 OpenAI Chat Completions 协议（/v1/chat/completions）的流式调用客户端与工具调用拼装。
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// OpenAIChatConfig 描述一个 OpenAI Chat Completions 协议端点。
type OpenAIChatConfig struct {
	BaseURL     string
	APIKey      string
	TokenSource func(context.Context) (string, error)
	Model       string
	Provider    string
	MaxTokens   int
	Client      *http.Client
	Retry       *llm.RetryPolicy
	Sleep       func(context.Context, time.Duration) error
}

// OpenAIChat 使用 `/v1/chat/completions` 流式调用模型，支持文本、思考增量、多模态工具结果与双轨重试。
type OpenAIChat struct {
	config OpenAIChatConfig
}

// errChatStreamDone 用于在已收到 finish_reason 且收到纯 usage 尾帧后立即结束读取，省去无意义的 2.5s 挂起等待。
var errChatStreamDone = errors.New("chat stream done")

// chatFinishGrace 是 Chat Completions 收到 finish_reason 后等待后续 usage chunk / [DONE] / EOF 的宽限期（对齐 Electron 2.5s）。
// 设为包级变量仅便于单测注入极短时长做确定性验证。
var chatFinishGrace = 2500 * time.Millisecond

// NewOpenAIChat 构造 OpenAI Chat Completions 客户端。
func NewOpenAIChat(config OpenAIChatConfig) *OpenAIChat {
	return &OpenAIChat{config: config}
}

// EndpointURL 返回该客户端配置的上游接口根地址，供压缩热缓存窗口等厂商规则查询。
func (o *OpenAIChat) EndpointURL() string {
	return o.config.BaseURL
}

// Stream 以默认选项流式调用模型。
func (o *OpenAIChat) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return o.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (o *OpenAIChat) compatEndpoint(providerID string) llm.CompatEndpoint {
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		pid = "openai"
	}
	return llm.CompatEndpoint{
		ProviderID:   pid,
		BaseURL:      o.config.BaseURL,
		WireProtocol: llm.APIOpenAIChat,
		ModelID:      o.config.Model,
	}
}

// StreamWithOptions 发起带思考档位、工具声明、运行期 400 降级自愈与双轨热生效重试的 Chat Completions 流式请求。
func (o *OpenAIChat) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	providerID := o.config.Provider
	if providerID == "" {
		providerID = "openai"
	}
	ep := o.compatEndpoint(providerID)
	requiredHeaders := llm.RequiredSessionHeaders(o.config.BaseURL, opts.SessionID)
	return llm.RunWithCompatRetry(ctx, o.config.Retry, opts.Retry, opts.RetrySource, o.config.Sleep, cb,
		func(startedAt time.Time) (llm.Message, bool, llm.SentParams, error) {
			return o.streamOnce(ctx, history, opts, cb, startedAt, requiredHeaders)
		},
		func(errText string, sent *llm.SentParams) bool {
			fieldMoved := learnChatTokenField(ep, errText)
			effortMoved := llm.LearnEffortClamp(ep, errText, sent)
			paramMoved := llm.LearnDroppedParamFor(ep, errText, sent, chatDroppedParamsAllowlist...)
			padMoved := llm.LearnReasoningPadding(ep, errText)
			if fieldMoved || effortMoved || paramMoved || padMoved {
				return true
			}
			return llm.LearnReasoningCompat(ep, errText)
		},
	)
}

func (o *OpenAIChat) streamOnce(
	ctx context.Context,
	history []llm.Message,
	opts llm.StreamOptions,
	cb llm.StreamCallbacks,
	startedAt time.Time,
	requiredHeaders map[string]string,
) (llm.Message, bool, llm.SentParams, error) {
	providerName := o.config.Provider
	if providerName == "" {
		providerName = "openai"
	}
	reply := llm.Message{
		Role:      llm.RoleAssistant,
		API:       string(llm.APIOpenAIChat),
		Provider:  providerName,
		Model:     o.config.Model,
		Usage:     &llm.Usage{},
		StartedAt: startedAt.UnixMilli(),
	}

	var textBuf, thinkBuf, refusalBuf strings.Builder
	var thinkField string
	var deepseekHeld string
	thinkSplitter := llm.NewThinkTagSplitter()
	var sentParams llm.SentParams
	codec := llm.NewToolNameCodec(opts.Tools, history)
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

	startTool := func(acc *chatToolAccum, final bool) {
		if acc.started || acc.name == "" {
			return
		}
		// 代理可能把工具名和参数同时拆片。仅当名称仍可能是某个声明的前缀时才暂缓回调。
		if !final {
			for _, tool := range opts.Tools {
				wire := codec.Encode(tool.Name)
				if wire != acc.name && strings.HasPrefix(wire, acc.name) {
					return
				}
			}
		}
		acc.started = true
		acc.emittedID = acc.id
		if acc.emittedID == "" {
			acc.emittedID = fmt.Sprintf("call_%d", acc.slotIdx)
		}
		if cb.OnToolUseStart != nil {
			cb.OnToolUseStart(acc.emittedID, codec.Decode(acc.name))
		}
		if cb.OnToolUseDelta != nil && acc.args.Len() > 0 {
			cb.OnToolUseDelta(acc.emittedID, acc.args.String())
		}
	}

	var cachedTools []llm.Content
	toolsCollected := false
	collectTools := func() []llm.Content {
		if toolsCollected {
			return cachedTools
		}
		toolsCollected = true
		var out []llm.Content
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
			normalized, malformed := llm.ParseToolArguments(raw)
			out = append(out, llm.Content{
				Type:           "tool_use",
				ID:             id,
				Name:           codec.Decode(tc.name),
				Input:          normalized,
				RawInput:       strings.TrimSpace(raw),
				InputMalformed: malformed,
			})
		}
		cachedTools = out
		return cachedTools
	}

	finish := func(stopReason string, err error) (llm.Message, bool, llm.SentParams, error) {
		var content []llm.Content
		if thinkBuf.Len() > 0 {
			content = append(content, llm.Content{Type: "thinking", Thinking: thinkBuf.String(), ReasoningField: thinkField})
		}
		if textBuf.Len() > 0 {
			content = append(content, llm.Content{Type: "text", Text: textBuf.String()})
		}
		content = append(content, collectTools()...)
		reply = finalizeOpenAIReply(reply, content, stopReason, err)
		return reply, emitted, sentParams, err
	}
	failed := func(err error) (llm.Message, bool, llm.SentParams, error) {
		if ctx.Err() != nil {
			return finish(llm.StopAborted, nil)
		}
		return finish(llm.StopError, err)
	}

	req, sent, err := o.newRequestCompat(ctx, providerName, history, opts, codec, requiredHeaders)
	sentParams = sent
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return failed(err)
		}
		return finish(llm.StopError, err)
	}
	client := llm.WrapProviderHTTPClient(o.config.Client, 0)
	resp, err := client.Do(req)
	if err != nil {
		return failed(llm.ClassifyTransportError(err))
	}
	defer resp.Body.Close()
	if err := llm.ValidateSSEHTTPResponse(resp); err != nil {
		return failed(err)
	}

	finishReason := ""
	sawDone := false
	finishGraceArmed := false
	reasoningSnapshot := false
	err = llm.ReadEventsWithIdleControl(ctx, resp.Body, opts.IdleTimeout, func(event string, data []byte, setIdleTimeout func(time.Duration)) error {
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) == 0 {
			return nil
		}
		if bytes.Equal(trimmed, sseDoneMarker) {
			sawDone = true
			return nil
		}
		var chunk openAIChatChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			if errType, errMsg, isErr := extractChatStreamError(data, event, false); isErr {
				return llm.ClassifyStreamEventError(errType, errMsg)
			}
			return llm.Failure{
				Kind:    llm.FailureUpstream,
				Summary: locales.LlmBadStreamEvent(event),
				Detail:  err.Error(),
			}
		}
		if errType, errMsg, isErr := extractChatStreamError(data, event, len(chunk.Choices) > 0); isErr {
			return llm.ClassifyStreamEventError(errType, errMsg)
		}
		if chunk.Usage != nil {
			applyOpenAIChatUsage(reply.Usage, chunk.Usage)
			if finishReason != "" && len(chunk.Choices) == 0 {
				return errChatStreamDone
			}
		} else if len(chunk.Choices) > 0 && chunk.Choices[0].Usage != nil {
			applyOpenAIChatUsage(reply.Usage, chunk.Choices[0].Usage)
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
				if !finishGraceArmed {
					finishGraceArmed = true
					if chatFinishGrace > 0 && (opts.IdleTimeout <= 0 || chatFinishGrace < opts.IdleTimeout) {
						setIdleTimeout(chatFinishGrace)
					}
				}
			}
			d := choice.Delta
			if d.Refusal != "" {
				emitted = true
				refusalBuf.WriteString(d.Refusal)
			}
			reasoning, rField := extractChatReasoningDelta(d.ReasoningContent, d.Reasoning, d.ReasoningText)
			deltaText, deltaContentThink := extractChatDeltaContent(d.Content)
			if reasoning == "" && deltaContentThink != "" {
				reasoning = deltaContentThink
				rField = "reasoning_content"
			}
			if reasoning != "" && thinkField == "" {
				thinkField = rField
			}
			if reasoning = dedupChatReasoningDelta(thinkBuf.String(), reasoning, textBuf.Len() > 0, &reasoningSnapshot); reasoning != "" {
				emitted = true
				thinkBuf.WriteString(reasoning)
				if cb.OnThinking != nil {
					cb.OnThinking(reasoning)
				}
			}
			if deltaText != "" {
				combined := deepseekHeld + deltaText
				deepseekHeld = trailingPartialDeepseekToken(combined)
				ready := combined[:len(combined)-len(deepseekHeld)]
				cleaned := stripDeepseekTokens(ready)
				if cleaned != "" {
					if thinkField != "" && thinkField != llm.ThinkTagField {
						if reply.FirstWordAt == 0 {
							reply.FirstWordAt = time.Now().UnixMilli()
						}
						emitted = true
						textBuf.WriteString(cleaned)
						if cb.OnText != nil {
							cb.OnText(cleaned)
						}
					} else {
						applyChatThinkSegments(thinkSplitter.Push(cleaned), &thinkBuf, &textBuf, &thinkField, &reply.FirstWordAt, &emitted, cb)
					}
				}
			}
			for _, tc := range d.ToolCalls {
				acc := findToolSlot(tc.Index, tc.ID)
				if tc.Function.Name != "" {
					emitted = true
					acc.name += tc.Function.Name
					startTool(acc, false)
				}
				nextArgs, deltaArgs, nextObj := mergeChatToolArguments(acc.args.String(), acc.argsObj, tc.Function.Arguments)
				if nextArgs != acc.args.String() || deltaArgs != "" {
					emitted = true
					// 后续分片仅携带参数不再追加工具名时，说明前缀重合的合法名（如 bash vs bash_output）已完整，立即放行流式回调。
					if tc.Function.Name == "" && !acc.started && acc.name != "" {
						startTool(acc, true)
					}
					acc.args.Reset()
					acc.args.WriteString(nextArgs)
					acc.argsObj = nextObj
					if cb.OnToolUseDelta != nil && acc.emittedID != "" && deltaArgs != "" {
						cb.OnToolUseDelta(acc.emittedID, deltaArgs)
					}
				}
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errChatStreamDone) {
		// 已拿到 finish_reason 后代理挂住不发 [DONE]/EOF：宽限期满后按正常收尾结算，不误判网络故障重发整轮。
		if !(finishReason != "" && ctx.Err() == nil && llm.IsStreamIdleTimeout(err)) {
			return failed(err)
		}
	}
	if deepseekHeld != "" {
		if cleaned := stripDeepseekTokens(deepseekHeld); cleaned != "" {
			if thinkField != "" && thinkField != llm.ThinkTagField {
				if reply.FirstWordAt == 0 {
					reply.FirstWordAt = time.Now().UnixMilli()
				}
				emitted = true
				textBuf.WriteString(cleaned)
				if cb.OnText != nil {
					cb.OnText(cleaned)
				}
			} else {
				applyChatThinkSegments(thinkSplitter.Push(cleaned), &thinkBuf, &textBuf, &thinkField, &reply.FirstWordAt, &emitted, cb)
			}
		}
	}
	// 无参数且名称恰好是另一工具前缀的调用（如空参 bash），在流正常结束时补发暂缓的回调。
	for _, acc := range toolSlots {
		startTool(acc, true)
	}
	applyChatThinkSegments(thinkSplitter.End(), &thinkBuf, &textBuf, &thinkField, &reply.FirstWordAt, &emitted, cb)
	if refusalBuf.Len() > 0 && textBuf.Len() == 0 && len(toolSlots) == 0 {
		return failed(llm.Failure{Kind: llm.FailureFatal, Summary: locales.LlmServiceError(), Detail: strings.TrimSpace(refusalBuf.String())})
	}

	dispatchTools := func() {
		if cb.OnToolUse != nil {
			for _, tool := range collectTools() {
				cb.OnToolUse(tool)
			}
		}
	}

	if finishReason == "" {
		if !sawDone {
			return failed(llm.Failure{Kind: llm.FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
		}
		if len(toolSlots) > 0 {
			dispatchTools()
			return finish(llm.StopToolUse, nil)
		}
		if !emitted {
			return failed(llm.Failure{Kind: llm.FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
		}
		return finish(llm.StopDone, nil)
	}
	mappedStop, finishErr := mapChatFinishReason(finishReason, len(toolSlots) > 0)
	if finishErr != nil {
		return failed(finishErr)
	}
	dispatchTools()
	return finish(mappedStop, nil)
}

func (o *OpenAIChat) newRequest(ctx context.Context, history []llm.Message, opts llm.StreamOptions) (*http.Request, error) {
	codec := llm.NewToolNameCodec(opts.Tools, history)
	req, _, err := o.newRequestCompat(ctx, o.config.Provider, history, opts, codec, llm.RequiredSessionHeaders(o.config.BaseURL, opts.SessionID))
	return req, err
}

func (o *OpenAIChat) newRequestCompat(
	ctx context.Context,
	providerID string,
	history []llm.Message,
	opts llm.StreamOptions,
	codec *llm.ToolNameCodec,
	requiredHeaders map[string]string,
) (*http.Request, llm.SentParams, error) {
	maxTokens := resolveOpenAIMaxTokens(o.config.MaxTokens, opts)

	ep := o.compatEndpoint(providerID)
	replay := llm.GetReasoningReplay(ep)
	padMissing := llm.PadsMissingReasoning(ep)
	msgs, err := encodeOpenAIChatMessagesCompat(
		llm.JoinSystemSegments(opts.System), history, opts.MediaDir, llm.SupportsImagesFlag(opts.SupportsImages), ep.ProviderID, replay, padMissing, codec,
	)
	if err != nil {
		return nil, llm.SentParams{}, err
	}
	cacheControlApplied := false
	if wantsChatCacheBreakpoints(ep.ModelID) && !llm.IsParamDropped(ep, llm.ParamCacheControl) {
		msgs, cacheControlApplied = applyChatCacheBreakpoints(msgs)
	}
	tokenField := chatTokenFieldName(ep)
	payload := map[string]any{
		"model":          o.config.Model,
		"messages":       msgs,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		tokenField:       maxTokens,
	}
	sent, cacheHeaders := applyChatCompatParams(payload, ep, opts)
	sent.CacheControl = cacheControlApplied
	if len(opts.Tools) > 0 {
		tools := make([]map[string]any, 0, len(opts.Tools))
		for _, t := range opts.Tools {
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        codec.Encode(t.Name),
					"description": t.Description,
					"parameters":  llm.HoistLocalRefs(llm.CanonicalizeSchema(t.InputSchema)),
				},
			})
		}
		payload["tools"] = tools
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, sent, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, llm.JoinURL(o.config.BaseURL, "/v1/chat/completions"), bytes.NewReader(body))
	if err != nil {
		return nil, sent, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	req.Header.Set("user-agent", "Plume")
	bearer, err := llm.ResolveAuthToken(ctx, o.config.APIKey, o.config.TokenSource)
	if err != nil {
		return nil, sent, err
	}
	if bearer != "" {
		req.Header.Set("authorization", "Bearer "+bearer)
	}
	for k, v := range cacheHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range requiredHeaders {
		req.Header.Set(k, v)
	}
	return req, sent, nil
}
