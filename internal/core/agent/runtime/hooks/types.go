// types.go 定义钩子配置模型、执行模式、权限安全闸门（ApprovalGuard）、输入输出契约与运行记录结构。
package hooks

import "time"

// Scope 标识钩子定义来源（用户级全局生效，项目级需按工作树内容指纹逐条信任）。
type Scope string

const (
	ScopeUser    Scope = "user"
	ScopeProject Scope = "project"
)

// ExecMode 标识钩子进程启动方式：Shell 命令模式或直接进程模式。
type ExecMode string

const (
	ModeShell   ExecMode = "shell"
	ModeProcess ExecMode = "process"
)

// PermissionDecision 表示 PreToolUse / PermissionRequest 钩子返回的权限裁决。
type PermissionDecision string

const (
	DecisionNone  PermissionDecision = ""
	DecisionAllow PermissionDecision = "allow"
	DecisionAsk   PermissionDecision = "ask"
	DecisionDeny  PermissionDecision = "deny"
)

// TrustStatus 表示单条项目钩子在特定工作目录/工作树下的信任状态。
type TrustStatus string

const (
	TrustPending  TrustStatus = "pending"
	TrustApproved TrustStatus = "approved"
	TrustRejected TrustStatus = "rejected"
)

// RunStatus 标识单条钩子本次执行的结果状态。
type RunStatus string

const (
	RunStatusOK        RunStatus = "ok"
	RunStatusBlocked   RunStatus = "blocked"
	RunStatusUntrusted RunStatus = "untrusted"
	RunStatusFailed    RunStatus = "failed"
	RunStatusTimeout   RunStatus = "timeout"
	RunStatusAsync     RunStatus = "async"
)

// HookDefinition 描述一条可执行钩子（兼容 Claude Code command 写法与 Plume 进程模式扩展）。
type HookDefinition struct {
	ID             string            `json:"id,omitempty"`
	Name           string            `json:"name,omitempty"`
	Description    string            `json:"description,omitempty"`
	Type           string            `json:"type,omitempty"` // 默认 "command"
	Mode           ExecMode          `json:"mode,omitempty"` // "shell"（默认）或 "process"
	Command        string            `json:"command"`        // shell 模式为命令行；process 模式为可执行文件路径/名
	Args           []string          `json:"args,omitempty"` // process 模式的显式参数列表
	Env            map[string]string `json:"env,omitempty"`  // 附加环境变量
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
	Timeout        int               `json:"timeout,omitempty"` // Claude Code 兼容别名（秒）
	Async          bool              `json:"async,omitempty"`
	Background     bool              `json:"background,omitempty"` // Plume 兼容别名
	StatusMessage  string            `json:"statusMessage,omitempty"`
	Enabled        *bool             `json:"enabled,omitempty"` // nil 视作启用；开关变化不影响信任指纹
}

// IsEnabled 返回该条钩子是否处于启用状态（缺省为 true）。
func (h HookDefinition) IsEnabled() bool {
	if h.Enabled == nil {
		return true
	}
	return *h.Enabled
}

// EffectiveMode 返回规范化后的执行模式（存在 Args 且未显式指定 shell 时归入 process，否则默认 shell）。
func (h HookDefinition) EffectiveMode() ExecMode {
	if h.Mode == ModeProcess {
		return ModeProcess
	}
	if h.Mode == ModeShell {
		return ModeShell
	}
	if len(h.Args) > 0 {
		return ModeProcess
	}
	return ModeShell
}

// EffectiveTimeout 返回单条钩子的有效超时时长（优先 TimeoutSeconds，其次 Timeout，缺省 60s）。
func (h HookDefinition) EffectiveTimeout() time.Duration {
	secs := h.TimeoutSeconds
	if secs <= 0 {
		secs = h.Timeout
	}
	if secs <= 0 {
		return DefaultTimeout
	}
	return time.Duration(secs) * time.Second
}

// IsAsync 返回该条钩子是否以后台异步模式运行（不阻塞主流程）。
func (h HookDefinition) IsAsync() bool {
	return h.Async || h.Background
}

// MatcherGroup 对应某个事件下共享同一 Matcher 的一组钩子定义。
type MatcherGroup struct {
	Matcher string           `json:"matcher,omitempty"`
	Hooks   []HookDefinition `json:"hooks"`
}

// HookSet 按事件名称组织全部钩子分组（用于用户 hooks.json 与项目 .plume/config.json）。
type HookSet struct {
	Events map[Event][]MatcherGroup `json:"events"`
}

// ResolvedHook 是附带来源作用域、事件、匹配器、内容指纹与信任状态的扁平钩子视图。
type ResolvedHook struct {
	Scope       Scope          `json:"scope"`
	Event       Event          `json:"event"`
	Matcher     string         `json:"matcher,omitempty"`
	Fingerprint string         `json:"fingerprint"`
	Trust       TrustStatus    `json:"trust"`
	Definition  HookDefinition `json:"definition"`
}

// WorkspaceInspection 汇总某个工作区/工作树下全部项目钩子的审核分布。
type WorkspaceInspection struct {
	WorkspaceDir string         `json:"workspaceDir"`
	ConfigPath   string         `json:"configPath"`
	Trusted      []ResolvedHook `json:"trusted"`
	Pending      []ResolvedHook `json:"pending"`
	Rejected     []ResolvedHook `json:"rejected"`
	LoadError    string         `json:"loadError,omitempty"`
}

// ApprovalGuard 显式建模不可被任何钩子 allow 决策绕过的核心安全护栏。
// 无论钩子返回何种放行结果，只要命中提权（ElevationRequired）或写受保护 <dataDir>（ProtectedDataDirWrite），
// 引擎一律强制降级为人工审批（DecisionAsk）并置 BypassBlocked=true。
type ApprovalGuard struct {
	ElevationRequired     bool     `json:"elevationRequired,omitempty"`
	ProtectedDataDirWrite bool     `json:"protectedDataDirWrite,omitempty"`
	NonApprovalPrompt     bool     `json:"nonApprovalPrompt,omitempty"` // 提问/计划/表单卡不经 PermissionRequest 钩子
	TargetPath            string   `json:"targetPath,omitempty"`        // 可选：提供时引擎额外核对 DataDir 与 ScratchDirs
	DataDir               string   `json:"dataDir,omitempty"`
	ScratchDirs           []string `json:"scratchDirs,omitempty"`
}

// DispatchInput 描述一次生命周期事件触发时传入钩子引擎的完整上下文。
type DispatchInput struct {
	Event          Event
	SessionID      string
	TurnID         string
	CallID         string
	RequestID      string
	WorkspaceDir   string
	PermissionMode string

	// 工具事件字段（PreToolUse / PermissionRequest / PostToolUse / PostToolUseFailure）。
	ToolName     string
	ToolInput    map[string]any
	ToolResponse string
	ToolError    string

	// 提示词与生命周期原因字段（UserPromptSubmit / SessionStart / StopFailure / SessionEnd）。
	Prompt string
	Source string // SessionStart: "startup" | "resume"
	Reason string // StopFailure / SessionEnd 原因匹配词

	// 权限请求与安全护栏字段。
	ApprovalSubject string
	ApprovalReason  string
	Guard           ApprovalGuard
}

// ContextInjection 记录单段带有精准注入槽位的附加模型上下文。
type ContextInjection struct {
	Slot     ContextInjectionSlot `json:"slot"`
	Event    Event                `json:"event"`
	HookName string               `json:"hookName,omitempty"`
	Content  string               `json:"content"`
}

// DispatchResult 汇总某次事件全部匹配钩子的最终聚合裁决与上下文注入结果。
type DispatchResult struct {
	Event Event `json:"event"`

	// 通用阻断信号（UserPromptSubmit 拦截、PreToolUse 拒绝、Stop 请求续跑、退出码 2）。
	Blocked       bool   `json:"blocked"`
	BlockReason   string `json:"blockReason,omitempty"`
	SystemMessage string `json:"systemMessage,omitempty"`

	// 工具与权限裁决（PreToolUse / PermissionRequest）。
	PermissionDecision PermissionDecision `json:"permissionDecision,omitempty"`
	PermissionReason   string             `json:"permissionReason,omitempty"`
	UpdatedInput       map[string]any     `json:"updatedInput,omitempty"`
	BypassBlocked      bool               `json:"bypassBlocked,omitempty"` // 试图用 hook allow 绕过提权/写 <dataDir> 被引擎强制拦下
	BypassReason       string             `json:"bypassReason,omitempty"`

	// Stop 续跑控制。
	ShouldContinue    bool `json:"shouldContinue,omitempty"`
	ContinuationCount int  `json:"continuationCount,omitempty"`
	StopLimitReached  bool `json:"stopLimitReached,omitempty"`

	// 按精准槽位标记的附加模型上下文。
	Injections []ContextInjection `json:"injections,omitempty"`

	// 本次事件执行的所有单条记录摘要。
	Records []RunRecord `json:"records,omitempty"`
}

// RunRecord 记录单条钩子的一次脱敏执行详情，供环形历史与界面「钩子」运行记录面板消费。
type RunRecord struct {
	ID          string    `json:"id"`
	Timestamp   int64     `json:"timestamp"`
	SessionID   string    `json:"sessionId"`
	TurnID      string    `json:"turnId,omitempty"`
	CallID      string    `json:"callId,omitempty"`
	Event       Event     `json:"event"`
	Scope       Scope     `json:"scope"`
	HookName    string    `json:"hookName,omitempty"`
	Matcher     string    `json:"matcher,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Command     string    `json:"command"` // 经 redact.Text 脱敏
	Status      RunStatus `json:"status"`
	ExitCode    int       `json:"exitCode"`
	DurationMs  int64     `json:"durationMs"`
	Summary     string    `json:"summary,omitempty"` // 经 redact.Text 脱敏
	Error       string    `json:"error,omitempty"`   // 经 redact.Text 脱敏
	Async       bool      `json:"async,omitempty"`
}
