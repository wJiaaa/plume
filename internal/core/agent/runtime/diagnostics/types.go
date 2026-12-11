// types.go 定义全链路运行诊断库（diagnostics.db）的事件模型、14 种轨迹来源、5 种状态与 HookTrace 契约。
package diagnostics

import "encoding/json"

// Source 标识一条调用轨迹条目的来源类别（含重试在内共 15 种 Source）。
type Source string

// SourceSystem 等常量标识诊断事件流中各类上下文块与执行轨迹的来源分类。
const (
	SourceSystem     Source = "system"
	SourceContext    Source = "context"
	SourceUser       Source = "user"
	SourceThinking   Source = "thinking"
	SourceAssistant  Source = "assistant"
	SourceToolCall   Source = "tool-call"
	SourceToolResult Source = "tool-result"
	SourceSubagent   Source = "subagent"
	SourceCompaction Source = "compaction"
	SourceRequest    Source = "request"
	SourceRetry      Source = "retry"
	SourceLifecycle  Source = "lifecycle"
	SourceNotice     Source = "notice"
	SourceApproval   Source = "approval"
	SourceHook       Source = "hook"
)

// AllSources 按展示顺序枚举全部轨迹来源。
var AllSources = []Source{
	SourceSystem, SourceContext, SourceUser, SourceThinking, SourceAssistant,
	SourceToolCall, SourceToolResult, SourceSubagent, SourceCompaction,
	SourceRequest, SourceRetry, SourceLifecycle, SourceNotice, SourceApproval, SourceHook,
}

// Status 标识一条轨迹条目的终态或运行状态。
type Status string

// StatusRunning 等常量枚举诊断条目（轮次、工具调用或子任务）的运行状态。
const (
	StatusRunning     Status = "running"
	StatusDone        Status = "done"
	StatusError       Status = "error"
	StatusCancelled   Status = "cancelled"
	StatusInterrupted Status = "interrupted"
)

// HookPass 记录单层钩子/拦截器执行结果（仅记是否改动布尔标，零敏感内容泄漏）。
type HookPass struct {
	Plugin        string `json:"plugin"`
	Order         int    `json:"order"`
	Outcome       string `json:"outcome"` // "next" | "answered" | "failed"
	ChangedInput  bool   `json:"changedInput,omitempty"`
	ChangedOutput bool   `json:"changedOutput,omitempty"`
}

// HookTraceEntry 记录一次钩子管线（tool.execute / tool.approve / model.context / prompt.submit）的执行轨迹。
type HookTraceEntry struct {
	Hook   string     `json:"hook"`
	Layers []HookPass `json:"layers"`
	Inner  string     `json:"inner,omitempty"` // "" | "ran" | "stopped"
}

// UsageSnapshot 记录单次模型请求的 Token 与费用摘要。
type UsageSnapshot struct {
	Input      int     `json:"input,omitempty"`
	Output     int     `json:"output,omitempty"`
	CacheRead  int     `json:"cacheRead,omitempty"`
	CacheWrite int     `json:"cacheWrite,omitempty"`
	CostUSD    float64 `json:"costUsd,omitempty"`
}

// StoredRequestRef 存储于 observations.payload 中对 parts 表的内容哈希引用（避免重复落大正文）。
type StoredRequestRef struct {
	RequestID        string   `json:"requestId"`
	SystemPromptHash string   `json:"systemPromptHash,omitempty"`
	ToolsHash        string   `json:"toolsHash,omitempty"`
	MessageHashes    []string `json:"messageHashes,omitempty"`
	MessageCount     int      `json:"messageCount,omitempty"`
}

// RequestPayload 是按需拼装回来的单次请求完整结构（绝不进入列表读与 JSON/MD 导出）。
type RequestPayload struct {
	RequestID    string            `json:"requestId"`
	Provider     string            `json:"provider,omitempty"`
	Model        string            `json:"model,omitempty"`
	SystemPrompt json.RawMessage   `json:"systemPrompt,omitempty"`
	Tools        json.RawMessage   `json:"tools,omitempty"`
	Messages     []json.RawMessage `json:"messages,omitempty"`
}

// Observation 是落盘到 diagnostics.db observations 表的单条脱敏事件。
type Observation struct {
	Seq        int64             `json:"seq,omitempty"`
	SessionID  string            `json:"sessionId"`
	At         int64             `json:"at"` // Unix 毫秒时间戳
	Source     Source            `json:"source"`
	Status     Status            `json:"status,omitempty"`
	Turn       int               `json:"turn,omitempty"`
	Summary    string            `json:"summary"`
	Detail     string            `json:"detail,omitempty"`
	Input      string            `json:"input,omitempty"`
	Output     string            `json:"output,omitempty"`
	ToolName   string            `json:"toolName,omitempty"`
	CallID     string            `json:"callId,omitempty"`
	RequestID  string            `json:"requestId,omitempty"`
	Provider   string            `json:"provider,omitempty"`
	Model      string            `json:"model,omitempty"`
	StartedAt  int64             `json:"startedAt,omitempty"`
	FinishedAt int64             `json:"finishedAt,omitempty"`
	DurationMs int64             `json:"durationMs,omitempty"`
	Usage      *UsageSnapshot    `json:"usage,omitempty"`
	HookTrace  *HookTraceEntry   `json:"hookTrace,omitempty"`
	RequestRef *StoredRequestRef `json:"requestRef,omitempty"`
}

// Entry 是调用轨迹面板与 JSON/MD 导出使用的归一化只读条目（不含按需加载的原始请求体与工具表）。
type Entry struct {
	ID         string           `json:"id"`
	Seq        int64            `json:"seq"`
	Turn       int              `json:"turn"`
	TS         int64            `json:"ts"`
	Source     Source           `json:"source"`
	Summary    string           `json:"summary"`
	Detail     string           `json:"detail,omitempty"`
	Input      string           `json:"input,omitempty"`
	Output     string           `json:"output,omitempty"`
	ToolName   string           `json:"toolName,omitempty"`
	CallID     string           `json:"callId,omitempty"`
	RequestID  string           `json:"requestId,omitempty"`
	Status     Status           `json:"status,omitempty"`
	StartedAt  int64            `json:"startedAt,omitempty"`
	FinishedAt int64            `json:"finishedAt,omitempty"`
	DurationMs int64            `json:"durationMs,omitempty"`
	Provider   string           `json:"provider,omitempty"`
	Model      string           `json:"model,omitempty"`
	Usage      *UsageSnapshot   `json:"usage,omitempty"`
	Hooks      []HookTraceEntry `json:"hooks,omitempty"`
}

// Observer 为 Agent 内核与未来 Claude 钩子层提供的轻量观测上报接口。
type Observer interface {
	RecordObservation(obs Observation)
	RecordRequest(obs Observation, systemPrompt any, tools any, messages []any)
	RecordHookTrace(sessionID, callID, requestID string, trace HookTraceEntry)
}
