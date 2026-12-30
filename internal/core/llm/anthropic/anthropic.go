// anthropic.go 实现 Anthropic Messages API 客户端配置、双轨流式调用入口与单次 SSE 流解析主循环。
package anthropic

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

// Anthropic 的 Messages 协议，`api` 字段记的名字和旧实现一致。
const anthropicAPI = "anthropic-messages"

// AnthropicConfig 是一个 Anthropic Messages 协议的端点。
type AnthropicConfig struct {
	// BaseURL 不带 `/v1/messages`；以 `/v1` 结尾也行。
	BaseURL     string
	APIKey      string
	TokenSource func(context.Context) (string, error)
	Model       string
	// Provider 记录写入消息与费用账本的供应商 ID；为空时默认 `"anthropic"`。
	Provider string
	// MaxTokens 为 0 时用 defaultMaxTokens。
	MaxTokens int
	// Client 为空时用带连接与响应头超时的 defaultStreamHTTPClient。
	Client *http.Client
	// Retry 为空时使用默认重试策略。
	Retry *llm.RetryPolicy
	// Sleep 可在测试中替换，避免真实等待。
	Sleep func(context.Context, time.Duration) error
}

// Anthropic 用 Messages 协议流式调模型。
type Anthropic struct {
	config AnthropicConfig
}

// NewAnthropic 根据指定配置构造 Anthropic Messages 协议流式客户端实例。
func NewAnthropic(config AnthropicConfig) *Anthropic {
	return &Anthropic{config: config}
}

// EndpointURL 返回该客户端配置的上游接口根地址，供压缩热缓存窗口等厂商规则查询。
func (a *Anthropic) EndpointURL() string {
	return a.config.BaseURL
}

// Stream 是默认选项下的流式调用入口，保持向后兼容。
func (a *Anthropic) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return a.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (a *Anthropic) compatEndpoint() llm.CompatEndpoint {
	pid := strings.TrimSpace(a.config.Provider)
	if pid == "" {
		pid = "anthropic"
	}
	return llm.CompatEndpoint{
		ProviderID:   pid,
		BaseURL:      a.config.BaseURL,
		WireProtocol: llm.APIAnthropicMessages,
		ModelID:      a.config.Model,
	}
}

// StreamWithOptions 发一次带缓存断点、思考块、多模态工具结果、400 兼容自愈与双轨重试支持的流式请求。
func (a *Anthropic) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	ep := a.compatEndpoint()
	requiredHeaders := llm.RequiredSessionHeaders(a.config.BaseURL, opts.SessionID)
	dialect := llm.ResolveVendorThinking(a.config.BaseURL, a.config.Model)
	replayDefault := defaultAnthropicThinkingReplay(a.config.BaseURL, a.config.Model)
	replayAtStart := resolveAnthropicThinkingReplay(ep, opts.SessionID)
	replayNow := replayAtStart
	replayMoved := ""

	learnReplay := func(errText string) bool {
		next, dir := stepAnthropicThinkingReplay(replayNow, replayDefault, errText)
		if next == "" || dir == "" {
			return false
		}
		// 单次请求内禁止先降后升乒乓拉扯。
		if replayMoved != "" && replayMoved != dir {
			return false
		}
		replayNow = next
		replayMoved = dir
		return true
	}

	msg, err := llm.RunWithCompatRetry(ctx, a.config.Retry, opts.Retry, opts.RetrySource, a.config.Sleep, cb,
		func(startedAt time.Time) (llm.Message, bool, llm.SentParams, error) {
			return a.streamOnce(ctx, ep, history, opts, cb, startedAt, replayNow, requiredHeaders)
		},
		func(errText string, sent *llm.SentParams) bool {
			if dialect.Anthropic == llm.AnthropicThinkingBudget && learnAdaptiveThinking(ep, errText, sent) {
				return true
			}
			if learnInterleavedRefused(ep, errText, sent) {
				return true
			}
			if learnThinkingOffRefused(ep, errText, sent) {
				return true
			}
			if learnRedactedRefused(ep, errText, sent) {
				return true
			}
			if learnAnthropicToolImagesLifted(ep, errText, sent) {
				return true
			}
			if llm.LearnEffortClamp(ep, errText, sent) {
				return true
			}
			if llm.LearnDroppedParamFor(ep, errText, sent, anthropicDroppedParamsAllowlist...) {
				return true
			}
			if learnReplay(errText) {
				return true
			}
			return learnAnthropicThinkingPadding(ep, errText)
		},
	)
	if err == nil && replayMoved != "" && replayNow != replayAtStart {
		settleAnthropicThinkingReplay(ep, opts.SessionID, replayNow, replayMoved)
	}
	return msg, err
}

type streamBlock struct {
	index         int
	kind          string // "text" | "thinking" | "redacted_thinking" | "tool_use"
	id            string
	name          string
	text          strings.Builder
	thinking      strings.Builder
	signature     strings.Builder
	signedAtStart bool
	redactedData  string
	startInput    json.RawMessage
	inputJSON     strings.Builder
	toolEmitted   bool
	toolBuilt     bool
	toolCached    llm.Content
}

func (b *streamBlock) toToolUseContent() llm.Content {
	if b.toolBuilt {
		return b.toolCached
	}
	raw := b.inputJSON.String()
	if raw == "" && len(b.startInput) > 0 {
		raw = string(b.startInput)
	}
	normalized, malformed := llm.ParseToolArguments(raw)
	b.toolCached = llm.Content{
		Type:           "tool_use",
		ID:             b.id,
		Name:           b.name,
		Input:          normalized,
		RawInput:       strings.TrimSpace(raw),
		InputMalformed: malformed,
	}
	b.toolBuilt = true
	return b.toolCached
}

func (a *Anthropic) streamOnce(
	ctx context.Context,
	ep llm.CompatEndpoint,
	history []llm.Message,
	opts llm.StreamOptions,
	cb llm.StreamCallbacks,
	startedAt time.Time,
	replay AnthropicThinkingReplay,
	requiredHeaders map[string]string,
) (llm.Message, bool, llm.SentParams, error) {
	provider := ep.ProviderID
	reply := llm.Message{
		Role:      llm.RoleAssistant,
		API:       anthropicAPI,
		Provider:  provider,
		Model:     a.config.Model,
		Usage:     &llm.Usage{},
		StartedAt: startedAt.UnixMilli(),
	}
	var blocks []*streamBlock
	var sentParams llm.SentParams
	ensureBlock := func(index int, kind string) *streamBlock {
		for i := len(blocks) - 1; i >= 0; i-- {
			if blocks[i].index == index && blocks[i].kind == kind {
				return blocks[i]
			}
		}
		b := &streamBlock{index: index, kind: kind}
		blocks = append(blocks, b)
		return b
	}
	findLatestByIndex := func(index int) *streamBlock {
		for i := len(blocks) - 1; i >= 0; i-- {
			if blocks[i].index == index {
				return blocks[i]
			}
		}
		return nil
	}
	emitted := false

	buildContent := func() []llm.Content {
		var content []llm.Content
		for _, b := range blocks {
			switch b.kind {
			case "redacted_thinking":
				if b.redactedData != "" {
					content = append(content, llm.Content{
						Type:             "thinking",
						Redacted:         true,
						EncryptedContent: b.redactedData,
					})
				}
			case "thinking":
				if b.thinking.Len() > 0 {
					content = append(content, llm.Content{
						Type:      "thinking",
						Thinking:  b.thinking.String(),
						Signature: b.signature.String(),
					})
				}
			case "tool_use":
				if b.id != "" && b.name != "" {
					content = append(content, b.toToolUseContent())
				}
			default:
				if b.text.Len() > 0 {
					content = append(content, llm.Content{Type: "text", Text: b.text.String()})
				}
			}
		}
		if len(content) == 0 {
			content = append(content, llm.Content{Type: "text", Text: ""})
		}
		return content
	}

	finish := func(stopReason string, err error) (llm.Message, bool, llm.SentParams, error) {
		nowMs := time.Now().UnixMilli()
		reply.Timestamp = nowMs
		reply.FinishedAt = nowMs
		reply.Content = buildContent()
		reply.Usage.Total = reply.Usage.Input + reply.Usage.Output + reply.Usage.CacheRead + reply.Usage.CacheWrite
		reply.StopReason = stopReason
		if err != nil && stopReason == llm.StopError {
			reply.ErrorMessage = err.Error()
		}
		return reply, emitted, sentParams, err
	}
	failed := func(err error) (llm.Message, bool, llm.SentParams, error) {
		if ctx.Err() != nil {
			return finish(llm.StopAborted, nil)
		}
		return finish(llm.StopError, err)
	}

	codec := llm.NewToolNameCodec(opts.Tools, history)
	request, sent, err := a.newRequestCompat(ctx, ep, history, opts, codec, replay, requiredHeaders)
	sentParams = sent
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return failed(err)
		}
		return finish(llm.StopError, err)
	}
	client := llm.WrapProviderHTTPClient(a.config.Client, 0)
	response, err := client.Do(request)
	if err != nil {
		return failed(llm.ClassifyTransportError(err))
	}
	defer response.Body.Close()
	if err := llm.ValidateSSEHTTPResponse(response); err != nil {
		return failed(err)
	}

	stopReason := ""
	sawMessageStop := false
	anonToolSeq := 0
	err = llm.ReadEventsWithTimeout(ctx, response.Body, opts.IdleTimeout, func(event string, data []byte) error {
		var payload anthropicEvent
		if err := json.Unmarshal(data, &payload); err != nil {
			return llm.Failure{
				Kind:    llm.FailureUpstream,
				Summary: locales.LlmBadStreamEvent(event),
				Detail:  err.Error(),
			}
		}
		evType := payload.Type
		if event == "error" && evType == "" {
			evType = "error"
		}
		switch evType {
		case "message_start":
			if usage := payload.Message.Usage; usage != nil {
				reply.Usage.Input = usage.InputTokens
				reply.Usage.CacheRead = usage.CacheReadInputTokens
				reply.Usage.CacheWrite = usage.CacheCreationInputTokens
				reply.Usage.Output = usage.OutputTokens
			}
		case "content_block_start":
			cbStart := payload.ContentBlock
			if cbStart != nil {
				b := ensureBlock(payload.Index, cbStart.Type)
				b.kind = cbStart.Type
				switch cbStart.Type {
				case "text":
					if cbStart.Text != "" {
						if reply.FirstWordAt == 0 {
							reply.FirstWordAt = time.Now().UnixMilli()
						}
						emitted = true
						b.text.WriteString(cbStart.Text)
						if cb.OnText != nil {
							cb.OnText(cbStart.Text)
						}
					}
				case "thinking":
					if cbStart.Thinking != "" {
						emitted = true
						b.thinking.WriteString(cbStart.Thinking)
						if cb.OnThinking != nil {
							cb.OnThinking(cbStart.Thinking)
						}
					}
					if cbStart.Signature != "" {
						b.signature.Reset()
						b.signature.WriteString(cbStart.Signature)
						b.signedAtStart = true
					}
				case "redacted_thinking":
					if cbStart.Data != "" {
						b.redactedData = cbStart.Data
						emitted = true
					}
				case "tool_use":
					b.id = strings.TrimSpace(cbStart.ID)
					if b.id == "" {
						// 少数兼容代理会漏掉 tool_use.id；生成符合 Anthropic 字符集的唯一匿名 ID，避免静默丢弃工具调用。
						anonToolSeq++
						b.id = fmt.Sprintf("toolu_anon_%d", anonToolSeq)
					}
					b.name = codec.Decode(cbStart.Name)
					if cb.OnToolUseStart != nil && b.id != "" {
						cb.OnToolUseStart(b.id, b.name)
					}
					trimmedInput := bytes.TrimSpace(cbStart.Input)
					if len(trimmedInput) > 0 && !bytes.Equal(trimmedInput, []byte("null")) && !llm.IsEmptyJSONObject(trimmedInput) {
						// 与 input_json_delta 分开暂存，避免中转先发 start.input 再发 delta 时拼出双份 JSON。
						b.startInput = append(json.RawMessage(nil), trimmedInput...)
						if cb.OnToolUseDelta != nil && b.id != "" {
							cb.OnToolUseDelta(b.id, string(trimmedInput))
						}
					}
					emitted = true
				}
			}
		case "content_block_delta":
			switch payload.Delta.Type {
			case "text_delta":
				if payload.Delta.Text != "" {
					if reply.FirstWordAt == 0 {
						reply.FirstWordAt = time.Now().UnixMilli()
					}
					emitted = true
					b := ensureBlock(payload.Index, "text")
					b.text.WriteString(payload.Delta.Text)
					if cb.OnText != nil {
						cb.OnText(payload.Delta.Text)
					}
				}
			case "thinking_delta":
				if payload.Delta.Thinking != "" {
					emitted = true
					b := ensureBlock(payload.Index, "thinking")
					b.thinking.WriteString(payload.Delta.Thinking)
					if cb.OnThinking != nil {
						cb.OnThinking(payload.Delta.Thinking)
					}
				}
			case "signature_delta":
				if payload.Delta.Signature != "" {
					b := ensureBlock(payload.Index, "thinking")
					// 兼容端点若在 start 与 delta 都发签名，以 delta 为准覆盖 start，防止拼出双份签名导致下一轮 400。
					if b.signedAtStart {
						b.signature.Reset()
						b.signedAtStart = false
					}
					b.signature.WriteString(payload.Delta.Signature)
				}
			case "input_json_delta":
				if payload.Delta.PartialJSON != "" {
					emitted = true
					b := ensureBlock(payload.Index, "tool_use")
					b.inputJSON.WriteString(payload.Delta.PartialJSON)
					if cb.OnToolUseDelta != nil && b.id != "" {
						cb.OnToolUseDelta(b.id, payload.Delta.PartialJSON)
					}
				}
			}
		case "content_block_stop":
			if b := findLatestByIndex(payload.Index); b != nil && b.kind == "tool_use" && b.id != "" && b.name != "" && !b.toolEmitted {
				b.toolEmitted = true
				if cb.OnToolUse != nil {
					cb.OnToolUse(b.toToolUseContent())
				}
			}
		case "message_delta":
			if payload.Delta.StopReason != "" {
				stopReason = payload.Delta.StopReason
			}
			if payload.Usage != nil {
				reply.Usage.Output = payload.Usage.OutputTokens
			}
		case "message_stop":
			sawMessageStop = true
		case "error":
			return llm.ClassifyStreamEventError(payload.Error.Type, payload.Error.Message)
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}
	if stopReason == "refusal" {
		return failed(llm.Failure{
			Kind:    llm.FailureFatal,
			Summary: locales.LlmServiceError(),
			Detail:  "stop_reason: refusal",
		})
	}
	if stopReason == "model_context_window_exceeded" {
		return failed(llm.ClassifyStreamEventError("model_context_window_exceeded", "model_context_window_exceeded"))
	}
	if stopReason == "" && !sawMessageStop {
		return failed(llm.Failure{Kind: llm.FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
	}
	hasTools := false
	// 仅在确认流正常到达终态后，为省略 content_block_stop 的代理补发 OnToolUse。
	for _, b := range blocks {
		if b.kind == "tool_use" && b.id != "" && b.name != "" {
			hasTools = true
			if !b.toolEmitted {
				b.toolEmitted = true
				if cb.OnToolUse != nil {
					cb.OnToolUse(b.toToolUseContent())
				}
			}
		}
	}
	switch stopReason {
	case "tool_use":
		return finish(llm.StopToolUse, nil)
	case "max_tokens", "pause_turn":
		return finish(llm.StopLength, nil)
	default:
		if hasTools {
			return finish(llm.StopToolUse, nil)
		}
		return finish(llm.StopDone, nil)
	}
}
