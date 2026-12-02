// anthropic_wire.go 负责 Anthropic HTTP 请求构造、内容块编码、SSE 事件读取与协议数据结构。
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

	"plume/internal/locales"
)

func (a *Anthropic) newRequest(ctx context.Context, history []Message, opts StreamOptions) (*http.Request, error) {
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = a.config.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}

	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	var thinkingCfg *anthropicThinkingConfig
	var outputConfig *anthropicOutputConfig
	if supportsThinking && effort != ThinkingOff {
		budget := 0
		for _, option := range opts.ThinkingOptions {
			if option.ID == effort {
				budget = option.BudgetTokens
				break
			}
		}
		if budget <= 0 {
			budget = ThinkingBudget(effort)
		}
		if thinkingEffortOnly(a.config.Model) || strings.Contains(strings.ToLower(a.config.Model), "glm-5.3") {
			outputConfig = &anthropicOutputConfig{Effort: mapAnthropicEffort(effort)}
		} else if budget > 0 {
			thinkingCfg = &anthropicThinkingConfig{Type: "enabled", BudgetTokens: budget}
			if maxTokens <= budget {
				maxTokens = budget + defaultMaxTokens
			}
		}
	} else if supportsThinking && opts.SupportsThinking != nil && !thinkingAlwaysOn(a.config.Model) {
		thinkingCfg = &anthropicThinkingConfig{Type: "disabled"}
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
		// 若中间某条纯图消息因磁盘文件缺失被跳过，重新合并可能相邻的同角色消息并保持 thinking 前置。
		if n := len(messages); n > 0 && messages[n-1].Role == message.Role {
			messages[n-1].Content = append(messages[n-1].Content, blocks...)
			if message.Role == RoleAssistant {
				messages[n-1].Content = orderWireAssistantBlocks(messages[n-1].Content)
			}
			continue
		}
		messages = append(messages, anthropicMessage{
			Role:    message.Role,
			Content: blocks,
		})
	}
	body, err := json.Marshal(anthropicRequest{
		Model:        a.config.Model,
		MaxTokens:    maxTokens,
		System:       opts.System,
		Stream:       true,
		Thinking:     thinkingCfg,
		OutputConfig: outputConfig,
		Tools:        opts.Tools,
		Messages:     messages,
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
				if !isJSONObject(in) {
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
				imgPath := filepath.Join(mediaDir, filepath.Base(part.Path))
				info, statErr := os.Stat(imgPath)
				if statErr != nil {
					if errors.Is(statErr, os.ErrNotExist) {
						continue
					}
					return nil, locales.Wrap(locales.LlmReadImageFailed(statErr.Error()), statErr)
				}
				if !info.Mode().IsRegular() || info.Size() > maxWireImageBytes {
					continue
				}
				raw, err := os.ReadFile(imgPath)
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

const (
	maxSSEEventBytes  = 16 << 20 // 单个 SSE 事件累计载荷上限 16 MiB
	maxWireImageBytes = 20 << 20 // 发送给模型的本地图片单文件上限 20 MiB
)

func orderWireAssistantBlocks(blocks []anthropicContentBlock) []anthropicContentBlock {
	hasNonThinking := false
	needsReorder := false
	for _, b := range blocks {
		if b.Type == "thinking" {
			if hasNonThinking {
				needsReorder = true
				break
			}
		} else {
			hasNonThinking = true
		}
	}
	if !needsReorder {
		return blocks
	}
	out := make([]anthropicContentBlock, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == "thinking" {
			out = append(out, b)
		}
	}
	for _, b := range blocks {
		if b.Type != "thinking" {
			out = append(out, b)
		}
	}
	return out
}

// readEvents 按 SSE 的规则把流切成事件，每个事件调一次 handle。
func readEvents(body io.Reader, handle func(event string, data []byte) error) error {
	scanner := bufio.NewScanner(body)
	// 一个事件可能很长（一段大的工具参数），默认 64KB 的行上限不够。
	scanner.Buffer(make([]byte, 64*1024), maxSSEEventBytes)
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
			if data.Len()+len(value)+1 > maxSSEEventBytes {
				return Failure{
					Kind:    FailureUpstream,
					Summary: locales.LlmBadStreamEvent(event),
					Detail:  "SSE event exceeds 16 MiB limit",
				}
			}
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
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

type anthropicOutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

type anthropicRequest struct {
	Model        string                   `json:"model"`
	MaxTokens    int                      `json:"max_tokens"`
	System       string                   `json:"system,omitempty"`
	Stream       bool                     `json:"stream"`
	Thinking     *anthropicThinkingConfig `json:"thinking,omitempty"`
	OutputConfig *anthropicOutputConfig   `json:"output_config,omitempty"`
	Tools        []ToolDefinition         `json:"tools,omitempty"`
	Messages     []anthropicMessage       `json:"messages"`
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
