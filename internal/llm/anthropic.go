package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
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
}

// Anthropic 用 Messages 协议流式调模型。
type Anthropic struct {
	config AnthropicConfig
}

func NewAnthropic(config AnthropicConfig) *Anthropic {
	return &Anthropic{config: config}
}

// Stream 发一次请求，每收到一段正文调一次 onText，返回写完的助手消息。
//
// 出错或 ctx 取消时也返回已经收到的那部分（StopReason 是 error 或 aborted），调用方照样写进会话；
// 出错时同时返回 error。没有重试：失败归类和重试策略在移植旧 `retry.ts` 时再加。
func (a *Anthropic) Stream(ctx context.Context, history []Message, onText func(string)) (Message, error) {
	reply := Message{
		Role:     RoleAssistant,
		API:      anthropicAPI,
		Provider: "anthropic",
		Model:    a.config.Model,
		Usage:    &Usage{},
	}
	var text strings.Builder
	finish := func(stopReason string, err error) (Message, error) {
		reply.Timestamp = time.Now().UnixMilli()
		reply.Content = []Content{{Type: "text", Text: text.String()}}
		reply.Usage.Total = reply.Usage.Input + reply.Usage.Output + reply.Usage.CacheRead + reply.Usage.CacheWrite
		reply.StopReason = stopReason
		if err != nil && stopReason == StopError {
			reply.ErrorMessage = err.Error()
		}
		return reply, err
	}
	failed := func(err error) (Message, error) {
		if ctx.Err() != nil {
			return finish(StopAborted, nil)
		}
		return finish(StopError, err)
	}

	request, err := a.newRequest(ctx, history)
	if err != nil {
		return finish(StopError, err)
	}
	client := a.config.Client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return failed(fmt.Errorf("连不上模型服务：%w", err))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return failed(fmt.Errorf("模型服务返回 %s：%s", response.Status, strings.TrimSpace(string(body))))
	}

	stopReason := ""
	err = readEvents(response.Body, func(event string, data []byte) error {
		var payload anthropicEvent
		if err := json.Unmarshal(data, &payload); err != nil {
			return fmt.Errorf("读不懂模型服务发来的 %s 事件：%w", event, err)
		}
		switch payload.Type {
		case "message_start":
			if usage := payload.Message.Usage; usage != nil {
				reply.Usage.Input = usage.InputTokens
				reply.Usage.CacheRead = usage.CacheReadInputTokens
				reply.Usage.CacheWrite = usage.CacheCreationInputTokens
				reply.Usage.Output = usage.OutputTokens
			}
		case "content_block_delta":
			if payload.Delta.Type == "text_delta" && payload.Delta.Text != "" {
				text.WriteString(payload.Delta.Text)
				onText(payload.Delta.Text)
			}
		case "message_delta":
			if payload.Delta.StopReason != "" {
				stopReason = payload.Delta.StopReason
			}
			if payload.Usage != nil {
				reply.Usage.Output = payload.Usage.OutputTokens
			}
		case "error":
			return fmt.Errorf("模型服务报错：%s", payload.Error.Message)
		}
		return nil
	})
	if err != nil {
		return failed(err)
	}
	switch stopReason {
	case "":
		return failed(errors.New("模型服务没发 stop_reason 就断开了"))
	case "max_tokens":
		return finish(StopLength, nil)
	default:
		return finish(StopDone, nil)
	}
}

func (a *Anthropic) newRequest(ctx context.Context, history []Message) (*http.Request, error) {
	maxTokens := a.config.MaxTokens
	if maxTokens == 0 {
		maxTokens = defaultMaxTokens
	}
	messages := make([]anthropicMessage, 0, len(history))
	for _, message := range history {
		text := message.Text()
		// Messages 协议不收空的文本段：停在第一个字之前的回复不发回去。
		if text == "" {
			continue
		}
		messages = append(messages, anthropicMessage{
			Role:    message.Role,
			Content: []anthropicText{{Type: "text", Text: text}},
		})
	}
	body, err := json.Marshal(anthropicRequest{
		Model:     a.config.Model,
		MaxTokens: maxTokens,
		Stream:    true,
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
		return fmt.Errorf("读模型服务的回复时断开：%w", err)
	}
	return dispatch()
}

type anthropicRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	Stream    bool               `json:"stream"`
	Messages  []anthropicMessage `json:"messages"`
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content []anthropicText `json:"content"`
}

type anthropicText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

type anthropicEvent struct {
	Type    string `json:"type"`
	Message struct {
		Usage *anthropicUsage `json:"usage"`
	} `json:"message"`
	Delta struct {
		Type       string `json:"type"`
		Text       string `json:"text"`
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage *anthropicUsage `json:"usage"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}
