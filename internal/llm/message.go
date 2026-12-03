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
	// RawInput 保留流式收到的原始工具参数 JSON 文本（含截断或非法 JSON，用于自愈拆小重跑与前缀缓存回放）。
	RawInput string `json:"rawInput,omitempty"`
	// InputMalformed 显式标记 tool_use 参数 JSON 截断或解析失败，避免被静默当作合法空对象执行。
	InputMalformed bool `json:"inputMalformed,omitempty"`
	// Type == "tool_result"
	ToolUseID string `json:"toolUseId,omitempty"`
	Result    string `json:"content,omitempty"`
	// Images 存放工具结果附带的多模态图片块（Type == "image"），按三协议各自规范编码发送。
	Images  []Content `json:"images,omitempty"`
	IsError bool      `json:"isError,omitempty"`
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

// RetryStrategy 定义单轨重试的退避延迟策略。
type RetryStrategy string

const (
	// RetryStrategyFixed 固定间隔并附加 ±20% 抖动（避免惊群）。
	RetryStrategyFixed RetryStrategy = "fixed"
	// RetryStrategyLinear 线性递增间隔 min(MaxInterval, Interval * attempt)。
	RetryStrategyLinear RetryStrategy = "linear"
	// RetryStrategyExponential 指数退避（兼容旧版默认单轨策略）。
	RetryStrategyExponential RetryStrategy = "exponential"

	// MaxRetryAfterWait 为遵循上游 Retry-After / 限流重置头的单次最大等待上限（5 分钟）。
	MaxRetryAfterWait = 5 * time.Minute
	// DefaultStreamIdleTimeout 为 SSE 字节流无数据时的默认空闲超时（10 分钟）。
	DefaultStreamIdleTimeout = 10 * time.Minute
)

// RetryRule 描述单条故障轨道（网络中断 或 上游服务端故障）的独立重试规则。
type RetryRule struct {
	// Retries 为 nil 或 < 0 表示无限重试；0 表示禁用该轨重试；> 0 表示最大重试次数。
	Retries     *int
	Strategy    RetryStrategy
	Interval    time.Duration
	MaxInterval time.Duration
}

// RetryCount 构造显式重试次数指针，便于配置 RetryRule.Retries。
func RetryCount(n int) *int { return &n }

// InfiniteRetries 返回 nil 表示该轨开启无限重试（直到成功或上层 context 取消）。
func InfiniteRetries() *int { return nil }

// RetryPolicy 控制可重试网络/上游错误的退避重试策略，支持兼容旧单轨字段与独立双轨规则。
type RetryPolicy struct {
	Enabled    bool
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration

	// Network 与 Upstream 非空时启用双轨独立计数与各自退避策略。
	Network  *RetryRule
	Upstream *RetryRule
	// MaxServerWait 为尊重上游 Retry-After/限流头的最大等待上限；<= 0 时默认 MaxRetryAfterWait（5 分钟）。
	MaxServerWait time.Duration
}

// DefaultRetryPolicy 返回默认重试策略：保持旧版单轨默认参数，同时将上游 Retry-After 上限扩展至 5 分钟。
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		Enabled:       true,
		MaxRetries:    3,
		BaseDelay:     time.Second,
		MaxDelay:      20 * time.Second,
		MaxServerWait: MaxRetryAfterWait,
	}
}

// DefaultDualTrackRetryPolicy 返回对齐旧版 Electron 的双轨默认重试策略：
// 网络中断（10 次线性递增 5s->30s）与上游服务端故障（10 次固定 5s ±20% 抖动），Retry-After 上限 5 分钟。
func DefaultDualTrackRetryPolicy() RetryPolicy {
	return RetryPolicy{
		Enabled: true,
		Network: &RetryRule{
			Retries:     RetryCount(10),
			Strategy:    RetryStrategyLinear,
			Interval:    5 * time.Second,
			MaxInterval: 30 * time.Second,
		},
		Upstream: &RetryRule{
			Retries:     RetryCount(10),
			Strategy:    RetryStrategyFixed,
			Interval:    5 * time.Second,
			MaxInterval: 30 * time.Second,
		},
		MaxServerWait: MaxRetryAfterWait,
	}
}

// RetryNotice 在下一次重试等待前发给界面，展示故障轨道、原因与等待时间。
type RetryNotice struct {
	Track       FailureKind
	Attempt     int
	MaxAttempts int
	Infinite    bool
	Delay       time.Duration
	Reason      string
	Detail      string
}

// StreamCallbacks 接收流式回复过程中的增量、流重置与重试通知；未设置的回调会安全忽略。
type StreamCallbacks struct {
	OnText         func(string)
	OnThinking     func(string)
	OnToolUseStart func(id, name string)
	OnToolUseDelta func(id, partialJSON string)
	OnToolUse      func(Content)
	OnRetry        func(RetryNotice)
	// OnReset 在流中途中断并准备整轮重试前触发，供调用方清空前一次半截流式输出。
	OnReset func()
}

// StreamOptions 控制单次模型请求的附加参数。
type StreamOptions struct {
	System   string
	Tools    []ToolDefinition
	Thinking ThinkingEffort
	// SupportsThinking 为 nil 表示旧调用方未提供模型能力；非 nil 时严格按模型能力发思考开关。
	SupportsThinking *bool
	// SupportsImages 为 nil 时默认允许发图；为 false 时将用户与工具结果中的图片降级为文字占位。
	SupportsImages  *bool
	ThinkingOptions []ThinkingOption
	MaxTokens       int
	Retry           *RetryPolicy
	// RetryProvider 在每次重试等待前动态拉取最新 RetryPolicy，实现运行期配置在途热生效。
	RetryProvider func() RetryPolicy
	// SessionID 可选透传给支持缓存路由键/元数据的协议端点。
	SessionID string
	// ResponsesImageMode 控制 Responses 协议工具结果图片的编码模式：""/"inline" 为内联数组，"lifted" 为紧跟 user 消息。
	ResponsesImageMode string
	// IdleTimeout 为 SSE 空闲断流超时；<= 0 时默认 DefaultStreamIdleTimeout（10 分钟）。
	IdleTimeout time.Duration
	// MediaDir 用于按 Content.Path 读取本地图片文件。
	MediaDir string
}
