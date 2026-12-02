// Package llm 调模型：把中立的消息发给服务商、把流式回复变回中立的消息。
//
// 消息的 JSON 字段名沿用旧实现 `packages/core/llm/src/types/message.ts`，以后读写旧会话库时不用再转一层。
package llm

import (
	"encoding/json"
	"strings"
	"time"
)

// 消息的角色。
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// 一条回复为什么结束，取值和旧实现的 `stopReason` 一致。
const (
	StopDone    = "stop"
	StopToolUse = "tool_use"
	StopLength  = "length"
	StopAborted = "aborted"
	StopError   = "error"
)

// ThinkingEffort 控制模型的思考档位。
type ThinkingEffort string

const (
	ThinkingOff     ThinkingEffort = "off"
	ThinkingMinimal ThinkingEffort = "minimal"
	ThinkingLow     ThinkingEffort = "low"
	ThinkingMedium  ThinkingEffort = "medium"
	ThinkingHigh    ThinkingEffort = "high"
	ThinkingXHigh   ThinkingEffort = "xhigh"
	ThinkingMax     ThinkingEffort = "max"
	ThinkingUltra   ThinkingEffort = "ultra"
)

// NormalizeThinkingEffort 保留标准及非空自定义档位；空值仍兼容为关闭。
func NormalizeThinkingEffort(v ThinkingEffort) ThinkingEffort {
	return ThinkingEffort(strings.TrimSpace(string(v)))
}

// BudgetTokens 返回 Anthropic extended thinking 对应的兼容预算 token；关闭时返回 0。
func (e ThinkingEffort) BudgetTokens() int {
	return ThinkingBudget(e)
}

// ToolDefinition 是发给模型的单个工具声明（JSON Schema 格式）。
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

// Content 是消息里的一段内容：text、thinking、image、tool_use 或 tool_result。
type Content struct {
	Type string `json:"type"`
	// Type == "text"
	Text string `json:"text,omitempty"`
	// Type == "thinking"
	Thinking  string `json:"thinking,omitempty"`
	Signature string `json:"signature,omitempty"`
	// Type == "image"
	MediaType string `json:"mediaType,omitempty"`
	Data      string `json:"data,omitempty"`
	Path      string `json:"path,omitempty"`
	// Name 在 image 中表示原文件名，在 tool_use/tool_result 中表示工具名。
	Name string `json:"name,omitempty"`
	// Type == "tool_use"
	ID    string          `json:"id,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// Type == "tool_result"
	ToolUseID string `json:"toolUseId,omitempty"`
	Result    string `json:"content,omitempty"`
	IsError   bool   `json:"isError,omitempty"`
	// Status 细化工具结果终态："stopped"（用户中止）、"denied"（用户拒批），空串表示正常成功或常规失败。
	Status string `json:"status,omitempty"`
	// 工具结果的展示元数据（仅持久化用于前端 Diff 卡片展示，不发给模型 API）。
	Summary    string `json:"summary,omitempty"`
	DiffPath   string `json:"diffPath,omitempty"`
	DiffOld    string `json:"diffOld,omitempty"`
	DiffNew    string `json:"diffNew,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// Usage 是一次回复用掉的 token。
type Usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
	Total      int `json:"total"`
}

// Message 是会话里的一条消息。助手消息才有 API 到 FinishedAt 这些字段。
type Message struct {
	Role    string    `json:"role"`
	Content []Content `json:"content"`
	// Timestamp 是 Unix 毫秒。
	Timestamp int64 `json:"timestamp"`

	API          string `json:"api,omitempty"`
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model,omitempty"`
	Usage        *Usage `json:"usage,omitempty"`
	StopReason   string `json:"stopReason,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`

	// 计时元数据（Unix 毫秒），重启后保留耗时与生成速度显示。
	StartedAt   int64 `json:"startedAt,omitempty"`
	FirstWordAt int64 `json:"firstWordAt,omitempty"`
	FinishedAt  int64 `json:"finishedAt,omitempty"`
}

// Text 把消息里的文本段连起来。
func (m Message) Text() string {
	text := ""
	for _, part := range m.Content {
		if part.Type == "text" {
			text += part.Text
		}
	}
	return text
}

// ThinkingText 把消息里的思考段连起来。
func (m Message) ThinkingText() string {
	out := ""
	for _, part := range m.Content {
		if part.Type == "thinking" {
			out += part.Thinking
		}
	}
	return out
}

// Images 返回消息里的全部图片内容块。
func (m Message) Images() []Content {
	var imgs []Content
	for _, part := range m.Content {
		if part.Type == "image" {
			imgs = append(imgs, part)
		}
	}
	return imgs
}

// ToolUses 返回助手消息里的全部工具调用请求。
func (m Message) ToolUses() []Content {
	var out []Content
	for _, part := range m.Content {
		if part.Type == "tool_use" {
			out = append(out, part)
		}
	}
	return out
}

// ToolResults 返回用户消息里的全部工具执行结果。
func (m Message) ToolResults() []Content {
	var out []Content
	for _, part := range m.Content {
		if part.Type == "tool_result" {
			out = append(out, part)
		}
	}
	return out
}

// IsToolResultOnly 判断该消息是否只由 tool_result 构成（非用户手打气泡）。
func (m Message) IsToolResultOnly() bool {
	if m.Role != RoleUser || len(m.Content) == 0 {
		return false
	}
	for _, part := range m.Content {
		if part.Type != "tool_result" {
			return false
		}
	}
	return true
}

// RetryPolicy 控制可重试网络/上游错误的退避重试策略。
type RetryPolicy struct {
	Enabled    bool
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
}

// DefaultRetryPolicy 返回默认重试策略：最多重试 3 次，起步 1 秒、上限 20 秒。
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		Enabled:    true,
		MaxRetries: 3,
		BaseDelay:  time.Second,
		MaxDelay:   20 * time.Second,
	}
}

// RetryNotice 在下一次重试等待前发给界面，展示原因和等待时间。
type RetryNotice struct {
	Attempt     int
	MaxAttempts int
	Delay       time.Duration
	Reason      string
	Detail      string
}

// StreamCallbacks 接收流式回复过程中的增量与重试通知；未设置的回调会安全忽略。
type StreamCallbacks struct {
	OnText         func(string)
	OnThinking     func(string)
	OnToolUseStart func(id, name string)
	OnToolUseDelta func(id, partialJSON string)
	OnToolUse      func(Content)
	OnRetry        func(RetryNotice)
}

// StreamOptions 控制单次模型请求的附加参数。
type StreamOptions struct {
	System   string
	Tools    []ToolDefinition
	Thinking ThinkingEffort
	// SupportsThinking 为 nil 表示旧调用方未提供模型能力；非 nil 时严格按模型能力发思考开关。
	SupportsThinking *bool
	ThinkingOptions  []ThinkingOption
	MaxTokens        int
	Retry            *RetryPolicy
	// MediaDir 用于按 Content.Path 读取本地图片文件。
	MediaDir string
}
