// types.go 定义与 pkg/pluginapi 对齐的无 GUI 纯值遥测事件模型、15 类来源、5 种状态与极简 Observer 契约。
package telemetry

// Source 标识一条调用轨迹遥测事件的来源类别（覆盖模型、工具、钩子与生命周期共 15 种来源）。
type Source string

// SourceSystem 等常量枚举统一遥测事件流支持的全部 15 类来源。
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

// AllSources 按固定展示顺序列出全部 15 种遥测事件来源。
var AllSources = []Source{
	SourceSystem, SourceContext, SourceUser, SourceThinking, SourceAssistant,
	SourceToolCall, SourceToolResult, SourceSubagent, SourceCompaction,
	SourceRequest, SourceRetry, SourceLifecycle, SourceNotice, SourceApproval, SourceHook,
}

// Status 标识一条遥测事件的运行态或终态结果。
type Status string

// StatusRunning 等常量枚举遥测事件支持的全部 5 种状态。
const (
	StatusRunning     Status = "running"
	StatusDone        Status = "done"
	StatusError       Status = "error"
	StatusCancelled   Status = "cancelled"
	StatusInterrupted Status = "interrupted"
)

// UsageSnapshot 记录单次模型请求或外置引擎回合的 Token 消耗与费用摘要。
type UsageSnapshot struct {
	Input      int     `json:"input,omitempty"`
	Output     int     `json:"output,omitempty"`
	CacheRead  int     `json:"cacheRead,omitempty"`
	CacheWrite int     `json:"cacheWrite,omitempty"`
	CostUSD    float64 `json:"costUsd,omitempty"`
}

// HookPass 记录单层钩子或拦截器的执行结果摘要（仅记录是否改动入出参的布尔标记，零敏感正文泄漏）。
type HookPass struct {
	Plugin        string `json:"plugin"`
	Order         int    `json:"order,omitempty"`
	Outcome       string `json:"outcome"`
	ChangedInput  bool   `json:"changedInput,omitempty"`
	ChangedOutput bool   `json:"changedOutput,omitempty"`
}

// HookTrace 记录一次同步钩子管线的分层执行轨迹。
type HookTrace struct {
	Hook   string     `json:"hook"`
	Layers []HookPass `json:"layers,omitempty"`
	Inner  string     `json:"inner,omitempty"`
}

// RequestMeta 记录单次模型请求的轻量结构元数据（不携带原始大工具表与全量历史消息体）。
type RequestMeta struct {
	MessageCount int      `json:"messageCount,omitempty"`
	ToolCount    int      `json:"toolCount,omitempty"`
	ToolNames    []string `json:"toolNames,omitempty"`
	StopReason   string   `json:"stopReason,omitempty"`
}

// Event 描述单条统一扁平脱敏遥测事件，兼容默认引擎与外置插件引擎。
type Event struct {
	SessionID  string         `json:"sessionId"`
	EngineID   string         `json:"engineId,omitempty"`
	At         int64          `json:"at"`
	Turn       int            `json:"turn,omitempty"`
	RecordSeq  *int           `json:"recordSeq,omitempty"`
	Source     Source         `json:"source"`
	Status     Status         `json:"status,omitempty"`
	Summary    string         `json:"summary"`
	Detail     string         `json:"detail,omitempty"`
	Input      string         `json:"input,omitempty"`
	Output     string         `json:"output,omitempty"`
	ToolName   string         `json:"toolName,omitempty"`
	CallID     string         `json:"callId,omitempty"`
	RequestID  string         `json:"requestId,omitempty"`
	Provider   string         `json:"provider,omitempty"`
	Model      string         `json:"model,omitempty"`
	StartedAt  int64          `json:"startedAt,omitempty"`
	FinishedAt int64          `json:"finishedAt,omitempty"`
	DurationMs int64          `json:"durationMs,omitempty"`
	Usage      *UsageSnapshot `json:"usage,omitempty"`
	HookTrace  *HookTrace     `json:"hookTrace,omitempty"`
	Request    *RequestMeta   `json:"request,omitempty"`
}

// Observer 为 Agent 微内核、钩子引擎、默认循环与外置执行引擎提供的极简零存储遥测上报接口。
type Observer interface {
	Enabled() bool
	Record(ev Event)
	RecordHookTrace(sessionID, callID, requestID string, trace HookTrace)
}
