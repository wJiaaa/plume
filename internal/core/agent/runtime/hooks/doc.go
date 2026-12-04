// Package hooks 实现 Plume L1 Claude 兼容钩子引擎（零 GUI 依赖、纯 Go 无 cgo）。
// 完整覆盖 9 大生命周期事件、双命名（camelCase + snake_case）JSON 协议、退出码 0/2/非零语义、
// 提权与写 <dataDir> 不可被 hook allow 绕过的绝对安全闸门、项目钩子 SHA-256 内容指纹按工作树独立信任、
// 进程/Shell 双模式与后台异步执行、500 条内存环形记录以及 diagnostics.HookTraceEntry 诊断轨迹上报。
package hooks

import "time"

// Event 标识 Plume Claude 兼容钩子的 9 大生命周期事件（严格对齐原版 specs）。
type Event string

const (
	EventSessionStart       Event = "SessionStart"
	EventUserPromptSubmit   Event = "UserPromptSubmit"
	EventPreToolUse         Event = "PreToolUse"
	EventPermissionRequest  Event = "PermissionRequest"
	EventPostToolUse        Event = "PostToolUse"
	EventPostToolUseFailure Event = "PostToolUseFailure"
	EventStop               Event = "Stop"
	EventStopFailure        Event = "StopFailure"
	EventSessionEnd         Event = "SessionEnd"
)

// AllEvents 按生命周期顺序列出全部 9 个受支持事件。
var AllEvents = []Event{
	EventSessionStart,
	EventUserPromptSubmit,
	EventPreToolUse,
	EventPermissionRequest,
	EventPostToolUse,
	EventPostToolUseFailure,
	EventStop,
	EventStopFailure,
	EventSessionEnd,
}

// 生命周期原因匹配词常量（严格对齐原版 SessionStart / StopFailure / SessionEnd 规范）。
const (
	SessionStartStartup = "startup"
	SessionStartResume  = "resume"

	StopFailureError       = "error"
	StopFailureAborted     = "aborted"
	StopFailureMaxTurns    = "max_turns"
	StopFailureStalled     = "stalled"
	StopFailureInterrupted = "interrupted"

	SessionEndDeleted  = "deleted"
	SessionEndArchived = "archived"
	SessionEndMoved    = "moved"
	SessionEndQuit     = "quit"
)

// 执行预算与安全上限常量。
const (
	// DefaultTimeout 是单条钩子命令的默认执行超时上限（60 秒）。
	DefaultTimeout = 60 * time.Second
	// SessionEndQuitTimeout 是应用退出（SessionEnd reason=quit）时的硬等待上限（2 秒）。
	SessionEndQuitTimeout = 2 * time.Second
	// MaxStopContinuations 是单轮对话内 Stop 钩子阻止停下并续跑的最大次数（防死循环）。
	MaxStopContinuations = 3
	// MaxRunRecordsPerSession 是内存环形缓冲按会话保留的最大运行记录条数。
	MaxRunRecordsPerSession = 500
	// MaxHookOutputBytes 是捕获单条钩子 stdout/stderr 的内存上限（1 MiB），防止恶意巨量输出撑爆内存。
	MaxHookOutputBytes = 1024 * 1024
)

// ContextInjectionSlot 标识钩子返回的 additionalContext 在模型上下文中的精准注入位置。
type ContextInjectionSlot string

const (
	SlotNone             ContextInjectionSlot = ""
	SlotSystemReminder   ContextInjectionSlot = "system_reminder"
	SlotBeforeUserPrompt ContextInjectionSlot = "before_user_prompt"
	SlotAfterUserPrompt  ContextInjectionSlot = "after_user_prompt"
	SlotAfterToolResult  ContextInjectionSlot = "after_tool_result"
	SlotContinuation     ContextInjectionSlot = "continuation"
)

// InjectionSlotFor 返回指定事件产生的 additionalContext 对应的精确注入位置。
func InjectionSlotFor(ev Event) ContextInjectionSlot {
	switch ev {
	case EventSessionStart:
		return SlotBeforeUserPrompt
	case EventUserPromptSubmit:
		return SlotAfterUserPrompt
	case EventPreToolUse, EventPermissionRequest, EventPostToolUse, EventPostToolUseFailure:
		return SlotAfterToolResult
	case EventStop:
		return SlotContinuation
	default:
		// StopFailure 与 SessionEnd 仅为通知事件，不消费上下文输出。
		return SlotNone
	}
}

// IsValidEvent 判断 ev 是否为 9 大合法钩子事件之一。
func IsValidEvent(ev Event) bool {
	for _, candidate := range AllEvents {
		if candidate == ev {
			return true
		}
	}
	return false
}

// IsNotificationOnlyEvent 判断事件是否仅做通知、不消费 stdout 阻断或上下文输出。
func IsNotificationOnlyEvent(ev Event) bool {
	return ev == EventStopFailure || ev == EventSessionEnd
}

// IsToolEvent 判断事件是否按工具名执行 Matcher 匹配。
func IsToolEvent(ev Event) bool {
	switch ev {
	case EventPreToolUse, EventPermissionRequest, EventPostToolUse, EventPostToolUseFailure:
		return true
	default:
		return false
	}
}

// DiagnosticHookName 将 9 大事件映射到 diagnostics.HookTraceEntry.Hook 规范管线名称。
func DiagnosticHookName(ev Event) string {
	switch ev {
	case EventUserPromptSubmit:
		return "prompt.submit"
	case EventPreToolUse, EventPostToolUse, EventPostToolUseFailure:
		return "tool.execute"
	case EventPermissionRequest:
		return "tool.approve"
	default:
		return "hooks." + string(ev)
	}
}
