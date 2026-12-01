package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/locales"
)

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
					if raw == "" || !json.Valid([]byte(raw)) {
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
		client = http.DefaultClient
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
					if len(cbStart.Input) > 0 && string(cbStart.Input) != "{}" && string(cbStart.Input) != "null" {
						b.inputJSON.Write(cbStart.Input)
						if cb.OnToolUseDelta != nil && b.id != "" {
							cb.OnToolUseDelta(b.id, string(cbStart.Input))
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
			if b := findLatestByIndex(payload.Index); b != nil && b.kind == "tool_use" && cb.OnToolUse != nil {
				raw := strings.TrimSpace(b.inputJSON.String())
				if raw == "" || !json.Valid([]byte(raw)) {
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

func (a *Anthropic) newRequest(ctx context.Context, history []Message, opts StreamOptions) (*http.Request, error) {
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = a.config.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}

	var thinkingCfg *anthropicThinkingConfig
	if budget := NormalizeThinkingEffort(opts.Thinking).BudgetTokens(); budget > 0 {
		thinkingCfg = &anthropicThinkingConfig{Type: "enabled", BudgetTokens: budget}
		if maxTokens <= budget {
			maxTokens = budget + defaultMaxTokens
		}
	}

	sanitized := SanitizeHistory(history)
	messages := make([]anthropicMessage, 0, len(sanitized))
	for _, message := range sanitized {
		blocks, err := encodeAnthropicBlocks(message, opts.MediaDir)
		if err != nil {
			return nil, err
		}
		if len(blocks) == 0 {
			continue
		}
		messages = append(messages, anthropicMessage{
			Role:    message.Role,
			Content: blocks,
		})
	}
	body, err := json.Marshal(anthropicRequest{
		Model:     a.config.Model,
		MaxTokens: maxTokens,
		System:    opts.System,
		Stream:    true,
		Thinking:  thinkingCfg,
		Tools:     opts.Tools,
		Messages:  messages,
	})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, joinURL(a.config.BaseURL, "/v1/messages"), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("content-type", "application/json")
	request.Header.Set("accept", "text/event-stream")
	request.Header.Set("anthropic-version", "2023-06-01")
	request.Header.Set("user-agent", "Plume")
	request.Header.Set("x-api-key", a.config.APIKey)
	return request, nil
}

func encodeAnthropicBlocks(message Message, mediaDir string) ([]anthropicContentBlock, error) {
	blocks := make([]anthropicContentBlock, 0, len(message.Content))
	for _, part := range message.Content {
		switch part.Type {
		case "thinking":
			if message.Role == RoleAssistant && part.Thinking != "" && part.Signature != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type:      "thinking",
					Thinking:  part.Thinking,
					Signature: part.Signature,
				})
			}
		case "tool_use":
			if message.Role == RoleAssistant && part.ID != "" && part.Name != "" {
				in := part.Input
				if len(in) == 0 || !json.Valid(in) {
					in = json.RawMessage(`{}`)
				}
				blocks = append(blocks, anthropicContentBlock{
					Type:  "tool_use",
					ID:    part.ID,
					Name:  part.Name,
					Input: in,
				})
			}
		case "tool_result":
			if message.Role == RoleUser && part.ToolUseID != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type:      "tool_result",
					ToolUseID: part.ToolUseID,
					Content:   part.Result,
					IsError:   part.IsError,
				})
			}
		case "image":
			if message.Role != RoleUser {
				continue
			}
			data := part.Data
			if data == "" && part.Path != "" && mediaDir != "" {
				raw, err := os.ReadFile(filepath.Join(mediaDir, filepath.Base(part.Path)))
				if err != nil {
					if errors.Is(err, os.ErrNotExist) {
						continue
					}
					return nil, locales.Wrap(locales.LlmReadImageFailed(err.Error()), err)
				}
				data = base64.StdEncoding.EncodeToString(raw)
			}
			if data == "" {
				continue
			}
			mediaType := part.MediaType
			if mediaType == "" {
				mediaType = "image/png"
			}
			blocks = append(blocks, anthropicContentBlock{
				Type: "image",
				Source: &anthropicImageSource{
					Type:      "base64",
					MediaType: mediaType,
					Data:      data,
				},
			})
		case "text":
			if part.Text != "" {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: part.Text})
			}
		}
	}
	return blocks, nil
}

// joinURL 拼地址，避开 `/v1/v1`：用户常把 base 填成 `https://host/v1`（旧实现 endpoint.ts 里同一条规则）。
func joinURL(base, path string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1") && strings.HasPrefix(path, "/v1/") {
		return base + path[len("/v1"):]
	}
	return base + path
}

// readEvents 按 SSE 的规则把流切成事件，每个事件调一次 handle。
func readEvents(body io.Reader, handle func(event string, data []byte) error) error {
	scanner := bufio.NewScanner(body)
	// 一个事件可能很长（一段大的工具参数），默认 64KB 的行上限不够。
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	event := ""
	var data bytes.Buffer
	dispatch := func() error {
		defer func() {
			event = ""
			data.Reset()
		}()
		if data.Len() == 0 {
			return nil
		}
		return handle(event, data.Bytes())
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := dispatch(); err != nil {
				return err
			}
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(value)
		}
	}
	if err := scanner.Err(); err != nil {
		return classifyTransportError(locales.Wrap(locales.LlmReadStreamDisconnected(err.Error()), err))
	}
	return dispatch()
}

type anthropicThinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicRequest struct {
	Model     string                   `json:"model"`
	MaxTokens int                      `json:"max_tokens"`
	System    string                   `json:"system,omitempty"`
	Stream    bool                     `json:"stream"`
	Thinking  *anthropicThinkingConfig `json:"thinking,omitempty"`
	Tools     []ToolDefinition         `json:"tools,omitempty"`
	Messages  []anthropicMessage       `json:"messages"`
}

type anthropicMessage struct {
	Role    string                  `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type anthropicContentBlock struct {
	Type      string                `json:"type"`
	Text      string                `json:"text,omitempty"`
	Thinking  string                `json:"thinking,omitempty"`
	Signature string                `json:"signature,omitempty"`
	Source    *anthropicImageSource `json:"source,omitempty"`
	ID        string                `json:"id,omitempty"`
	Name      string                `json:"name,omitempty"`
	Input     json.RawMessage       `json:"input,omitempty"`
	ToolUseID string                `json:"tool_use_id,omitempty"`
	Content   string                `json:"content,omitempty"`
	IsError   bool                  `json:"is_error,omitempty"`
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

type anthropicContentBlockStart struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type anthropicEvent struct {
	Type         string                      `json:"type"`
	Index        int                         `json:"index"`
	ContentBlock *anthropicContentBlockStart `json:"content_block"`
	Message      struct {
		Usage *anthropicUsage `json:"usage"`
	} `json:"message"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		Signature   string `json:"signature"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage *anthropicUsage `json:"usage"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}
