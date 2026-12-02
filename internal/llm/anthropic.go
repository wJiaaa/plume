// anthropic.go 实现 Anthropic Messages API 客户端配置、流式调用入口与单次 SSE 流解析主循环。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"plume/internal/locales"
)

// defaultAnthropicClient 设置连接、TLS 与首字节响应头超时（不设总 Client.Timeout，避免打断正常长流式回复）。
var defaultAnthropicClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

// Anthropic 的 Messages 协议，`api` 字段记的名字和旧实现一致。
const anthropicAPI = "anthropic-messages"

// 不设输出上限时请求带的 max_tokens（Messages 协议要求必填）。
const defaultMaxTokens = 8192

// AnthropicConfig 是一个 Anthropic Messages 协议的端点。
type AnthropicConfig struct {
	// BaseURL 不带 `/v1/messages`；以 `/v1` 结尾也行。
	BaseURL string
	APIKey  string
	Model   string
	// MaxTokens 为 0 时用 defaultMaxTokens。
	MaxTokens int
	// Client 为空时用 http.DefaultClient。
	Client *http.Client
	// Retry 为空时使用默认重试策略（Enabled=true, MaxRetries=3）。
	Retry *RetryPolicy
	// Sleep 可在测试中替换，避免真实等待。
	Sleep func(context.Context, time.Duration) error
}

// Anthropic 用 Messages 协议流式调模型。
type Anthropic struct {
	config AnthropicConfig
}

func NewAnthropic(config AnthropicConfig) *Anthropic {
	return &Anthropic{config: config}
}

// Stream 是默认选项下的流式调用入口，保持向后兼容。
func (a *Anthropic) Stream(ctx context.Context, history []Message, onText func(string)) (Message, error) {
	return a.StreamWithOptions(ctx, history, StreamOptions{}, StreamCallbacks{OnText: onText})
}

// StreamWithOptions 发一次带思考块、工具定义、图片与自动退避重试支持的流式请求。
func (a *Anthropic) StreamWithOptions(ctx context.Context, history []Message, opts StreamOptions, cb StreamCallbacks) (Message, error) {
	policy := DefaultRetryPolicy()
	if a.config.Retry != nil {
		policy = *a.config.Retry
	}
	if opts.Retry != nil {
		policy = *opts.Retry
	}
	maxRetries := 0
	if policy.Enabled && policy.MaxRetries > 0 {
		maxRetries = policy.MaxRetries
	}
	sleepFn := a.config.Sleep
	if sleepFn == nil {
		sleepFn = sleepContext
	}

	startedAt := time.Now()
	for attempt := 0; ; attempt++ {
		reply, emitted, err := a.streamOnce(ctx, history, opts, cb, startedAt)
		if err == nil || ctx.Err() != nil {
			return reply, err
		}
		failure, ok := asFailure(err)
		if !ok || !failure.Retryable() || emitted || attempt >= maxRetries {
			return reply, err
		}
		delay := backoffDelay(policy, attempt+1, failure.RetryAfter)
		if cb.OnRetry != nil {
			cb.OnRetry(RetryNotice{
				Attempt:     attempt + 1,
				MaxAttempts: maxRetries,
				Delay:       delay,
				Reason:      failure.Summary,
				Detail:      failure.Detail,
			})
		}
		if sleepErr := sleepFn(ctx, delay); sleepErr != nil {
			reply.StopReason = StopAborted
			reply.ErrorMessage = ""
			reply.FinishedAt = time.Now().UnixMilli()
			reply.Timestamp = reply.FinishedAt
			return reply, nil
		}
	}
}

type streamBlock struct {
	index     int
	kind      string // "text" | "thinking" | "tool_use"
	id        string
	name      string
	text      strings.Builder
	thinking  strings.Builder
	signature strings.Builder
	inputJSON strings.Builder
}

func (a *Anthropic) streamOnce(
	ctx context.Context,
	history []Message,
	opts StreamOptions,
	cb StreamCallbacks,
	startedAt time.Time,
) (Message, bool, error) {
	reply := Message{
		Role:      RoleAssistant,
		API:       anthropicAPI,
		Provider:  "anthropic",
		Model:     a.config.Model,
		Usage:     &Usage{},
		StartedAt: startedAt.UnixMilli(),
	}
	var blocks []*streamBlock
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

	buildContent := func() []Content {
		var content []Content
		for _, b := range blocks {
			switch b.kind {
			case "thinking":
				if b.thinking.Len() > 0 {
					content = append(content, Content{
						Type:      "thinking",
						Thinking:  b.thinking.String(),
						Signature: b.signature.String(),
					})
				}
			case "tool_use":
				if b.id != "" && b.name != "" {
					raw := strings.TrimSpace(b.inputJSON.String())
					if !isJSONObject([]byte(raw)) {
						raw = "{}"
					}
					content = append(content, Content{
						Type:  "tool_use",
						ID:    b.id,
						Name:  b.name,
						Input: json.RawMessage(raw),
					})
				}
			default:
				if b.text.Len() > 0 {
					content = append(content, Content{Type: "text", Text: b.text.String()})
				}
			}
		}
		if len(content) == 0 {
			content = append(content, Content{Type: "text", Text: ""})
		}
		return content
	}

	finish := func(stopReason string, err error) (Message, bool, error) {
		nowMs := time.Now().UnixMilli()
		reply.Timestamp = nowMs
		reply.FinishedAt = nowMs
		reply.Content = buildContent()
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

	request, err := a.newRequest(ctx, history, opts)
	if err != nil {
		return finish(StopError, err)
	}
	client := a.config.Client
	if client == nil {
		client = defaultAnthropicClient
	}
	response, err := client.Do(request)
	if err != nil {
		return failed(classifyTransportError(err))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		return failed(classifyHTTPFailure(response.StatusCode, response.Status, response.Header, string(body)))
	}

	stopReason := ""
	err = readEvents(response.Body, func(event string, data []byte) error {
		var payload anthropicEvent
		if err := json.Unmarshal(data, &payload); err != nil {
			return Failure{
				Kind:    FailureUpstream,
				Summary: locales.LlmBadStreamEvent(event),
				Detail:  err.Error(),
			}
		}
		switch payload.Type {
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
				if cbStart.Type == "tool_use" {
					b.id = cbStart.ID
					b.name = cbStart.Name
					if cb.OnToolUseStart != nil && b.id != "" {
						cb.OnToolUseStart(b.id, b.name)
					}
					trimmedInput := bytes.TrimSpace(cbStart.Input)
					if len(trimmedInput) > 0 && !bytes.Equal(trimmedInput, []byte("null")) && !isEmptyJSONObject(trimmedInput) {
						b.inputJSON.Write(trimmedInput)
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
			if b := findLatestByIndex(payload.Index); b != nil && b.kind == "tool_use" && b.id != "" && b.name != "" && cb.OnToolUse != nil {
				raw := strings.TrimSpace(b.inputJSON.String())
				if !isJSONObject([]byte(raw)) {
					raw = "{}"
				}
				cb.OnToolUse(Content{
					Type:  "tool_use",
					ID:    b.id,
					Name:  b.name,
					Input: json.RawMessage(raw),
				})
			}
		case "message_delta":
			if payload.Delta.StopReason != "" {
				stopReason = payload.Delta.StopReason
			}
			if payload.Usage != nil {
				reply.Usage.Output = payload.Usage.OutputTokens
			}
		case "error":
			return classifyStreamEventError(payload.Error.Type, payload.Error.Message)
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}
	switch stopReason {
	case "":
		return failed(Failure{Kind: FailureUpstream, Summary: locales.LlmDisconnectedNoStop()})
	case "tool_use":
		return finish(StopToolUse, nil)
	case "max_tokens":
		return finish(StopLength, nil)
	default:
		return finish(StopDone, nil)
	}
}
