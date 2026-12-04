// Package mcp 实现 Plume 的 MCP（Model Context Protocol）全栈连接器运行时：
//  1. 双传输协议（stdio + Streamable HTTP / SSE）、指数退避重连（0.5s→30s 最多 8 次、30s 稳定清零、15s 保留工具清单）、
//     5min 无动静超时与每会话独立进程（per-session）；
//  2. 确定性哈希工具命名、>3000 token 自动切换按需代理（mcp_search + mcp_call，常驻服务直曝）与审批元信息；
//  3. resources.Handler 兼容的 mcp:// 资源路由与 /mcp:<srv>:<prompt> 命令解析；
//  4. Elicitation 三出口契约（accept/decline/cancel）及多会话共享归属不明自动拒答；
//  5. 多模态图片分级（200KiB 内联 / 5MB 落盘 mcp-images）、超长结果落盘 spill 与嵌入文档（≤16 份/≤64MiB、禁外链）及 DocumentPreviewOpener；
//  6. 远程 OAuth 2.0 + PKCE（S256）、恒定时间 state 校验、单飞刷新与 vault 加密持久化；
//  7. 用户/项目配置无损持久化（预留 plugins 段）与 Magpie 资源库连接器接管接口。
package mcp

import (
	"context"
	"time"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/agent/runtime/mcp/transport"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/vault"
)

// 便捷重导出核心配置、内容、文档预览与 OAuth 类型，便于上层模块仅依赖 mcp 根包完成总装。
type (
	TransportKind          = store.TransportKind
	ManagedByKind          = store.ManagedByKind
	ConfigScope            = store.ConfigScope
	ServerConfig           = store.ServerConfig
	PluginServerState      = store.PluginServerState
	ConfigFile             = store.ConfigFile
	ServerDraft            = store.ServerDraft
	VarDraft               = store.VarDraft
	VarView                = store.VarView
	ServerOffer            = store.ServerOffer
	PluginDir              = store.PluginDir
	DocumentRef            = content.DocumentRef
	DocumentPreviewRequest = content.DocumentPreviewRequest
	DocumentPreviewOpener  = content.DocumentPreviewOpener
	DocumentPreviewFunc    = content.DocumentPreviewOpenerFunc
	ImageBlock             = content.ImageBlock
	SpillRef               = content.SpillRef
	ProcessedResult        = content.ProcessedResult
	FormField              = content.FormField
	FormOption             = content.FormOption
	FormRequest            = content.FormRequest
	PromptCommand          = content.PromptCommand
	PromptTemplate         = content.PromptTemplate
	PromptArg              = content.PromptArg
	LoginReason            = oauth.LoginReason
	OAuthTokens            = oauth.Tokens
)

// 传输协议、托管来源与运行时默认阈值常量。
const (
	TransportStdio = store.TransportStdio
	TransportHTTP  = store.TransportHTTP
	TransportSSE   = store.TransportSSE

	ManagedByNone     = store.ManagedByNone
	ManagedByExternal = store.ManagedByExternal
	ManagedByPlugin   = store.ManagedByPlugin

	// MCPToolSearch 为按需模式下暴露的 MCP 工具搜索代理名。
	MCPToolSearch = "mcp_search"
	// MCPToolCall 为按需模式下暴露的 MCP 工具转发调用代理名。
	MCPToolCall = "mcp_call"
	// DefaultDeferTokens 为触发自动切换按需搜索代理的工具定义 token 估算阈值。
	DefaultDeferTokens = 3_000
	// progressThrottleInterval 限制高频进度通知向 UI 推送的最小间隔。
	progressThrottleInterval = 200 * time.Millisecond
)

// ServerState 表示单台 MCP 服务的连接生命周期状态。
type ServerState string

const (
	StateConnecting   ServerState = "connecting"
	StateConnected    ServerState = "connected"
	StateReconnecting ServerState = "reconnecting"
	StateFailed       ServerState = "failed"
	StateNeedsLogin   ServerState = "needs-login"
	StateMissing      ServerState = "missing"
	StateDisabled     ServerState = "disabled"
)

// ReconnectPolicy 控制指数退避重连、稳定期清零与重连期间保留工具清单宽限窗口。
type ReconnectPolicy struct {
	Base             time.Duration // 默认 500ms
	Max              time.Duration // 默认 30s
	MaxAttempts      int           // 默认 8 次
	StableWindow     time.Duration // 默认 30s（稳定满该时长后重试计数清零）
	ToolsGracePeriod time.Duration // 默认 15s（重连期间保留上次工具清单的最长宽限期）
	WaitTimeout      time.Duration // 默认 15s（重连中调用等待恢复的上限）
}

// DefaultReconnectPolicy 返回与原版规范一致的指数退避重连策略。
func DefaultReconnectPolicy() ReconnectPolicy {
	return ReconnectPolicy{
		Base:             500 * time.Millisecond,
		Max:              30 * time.Second,
		MaxAttempts:      8,
		StableWindow:     30 * time.Second,
		ToolsGracePeriod: 15 * time.Second,
		WaitTimeout:      15 * time.Second,
	}
}

func normalizeReconnectPolicy(p ReconnectPolicy) ReconnectPolicy {
	def := DefaultReconnectPolicy()
	if p.Base <= 0 {
		p.Base = def.Base
	}
	if p.Max <= 0 {
		p.Max = def.Max
	}
	if p.MaxAttempts <= 0 {
		p.MaxAttempts = def.MaxAttempts
	}
	if p.StableWindow <= 0 {
		p.StableWindow = def.StableWindow
	}
	if p.ToolsGracePeriod <= 0 {
		p.ToolsGracePeriod = def.ToolsGracePeriod
	}
	if p.WaitTimeout <= 0 {
		p.WaitTimeout = def.WaitTimeout
	}
	return p
}

// AttemptStatus 记录当前重连进度（第 At 次，共 Of 次）。
type AttemptStatus struct {
	At int `json:"at"`
	Of int `json:"of"`
}

// ToolBrief 描述服务状态卡片中展示的单个工具摘要。
type ToolBrief struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ServerStatus 描述单台 MCP 服务的实时运行状态与脱敏诊断信息。
type ServerStatus struct {
	State       ServerState    `json:"state"`
	Tools       []ToolBrief    `json:"tools"`
	Error       string         `json:"error,omitempty"`
	Stderr      string         `json:"stderr,omitempty"`
	Attempt     *AttemptStatus `json:"attempt,omitempty"`
	Missing     []string       `json:"missing,omitempty"`
	LoginReason LoginReason    `json:"loginReason,omitempty"`
}

// ToolApprovalMeta 封装单个 MCP 工具的审批决策元信息。
type ToolApprovalMeta struct {
	ServerID          string `json:"serverId"`
	ServerName        string `json:"serverName"`
	RawToolName       string `json:"rawToolName"`
	QualifiedName     string `json:"qualifiedName"`
	ReadOnlyHint      bool   `json:"readOnlyHint"`
	DestructiveHint   bool   `json:"destructiveHint"`
	EffectiveReadOnly bool   `json:"effectiveReadOnly"` // ReadOnlyHint && !DestructiveHint
	TrustReadOnly     bool   `json:"trustReadOnly"`     // 服务配置中是否开启「信任只读注解」
	Subject           string `json:"subject"`           // 单工具持久化批准键（即 QualifiedName）
	PluginNamespace   string `json:"pluginNamespace"`   // 固定 "plume.mcp"
}

// ShouldSkipApproval 按工具注解、用户信任偏好、当前权限档与单工具持久化批准判断是否免审批放行。
// 声明为破坏性（DestructiveHint）的工具永远不会因 TrustReadOnly 而自动放行。
func (m ToolApprovalMeta) ShouldSkipApproval(permissionMode string, alwaysAllowed bool) bool {
	if alwaysAllowed {
		return true
	}
	if m.EffectiveReadOnly && m.TrustReadOnly && permissionMode != "ask" {
		return true
	}
	return false
}

// ToolEntry 表示已向运行时登记的单个 MCP 工具定义与审批元数据。
type ToolEntry struct {
	Name        string
	ServerID    string
	ServerName  string
	RawName     string
	Description string
	Parameters  map[string]any
	ReadOnly    bool
	Pinned      bool
	Approval    ToolApprovalMeta
}

// LLMDefinition 转换为发往模型 API 的标准 llm.ToolDefinition。
func (e ToolEntry) LLMDefinition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        e.Name,
		Description: e.Description,
		InputSchema: e.Parameters,
	}
}

// ApprovalPrompt 描述需要人工在审批卡确认的单次 MCP 工具调用载荷。
type ApprovalPrompt struct {
	Meta         ToolApprovalMeta
	Title        string
	DetailJSON   string
	Subject      string
	AllowAlways  bool
	ArgumentsMap map[string]any
}

// ApprovalDecision 表示审批回调返回的结果。
type ApprovalDecision int

const (
	ApprovalDenied ApprovalDecision = iota
	ApprovalAllowedOnce
	ApprovalAllowedAlways
)

// ToolRunContext 封装单次 MCP 工具调用所属会话、权限模式、审批回调与落盘依赖。
type ToolRunContext struct {
	SessionID       string
	CallID          string
	PermissionMode  string // "ask" | "auto" | "full"
	ReaderTool      string
	Scratch         *scratch.Manager
	IsAlwaysAllowed func(subject string) bool
	GrantAlways     func(subject string) error
	Approve         func(ctx context.Context, req ApprovalPrompt) (ApprovalDecision, error)
	OnProgress      func(line string)
}

// ToolCallResult 描述单次 MCP 工具执行的完整结果与展示元数据。
type ToolCallResult struct {
	ProcessedResult
	IsError    bool   `json:"isError,omitempty"`
	Denied     bool   `json:"denied,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
}

// ElicitAction 标识 MCP Elicitation 三出口决策结果。
type ElicitAction string

const (
	ElicitAccept  ElicitAction = "accept"
	ElicitDecline ElicitAction = "decline"
	ElicitCancel  ElicitAction = "cancel"
)

// ElicitAnswer 表示用户对服务端 elicitation/create 请求的最终三出口回答。
type ElicitAnswer struct {
	Action  ElicitAction   `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// ElicitContext 描述发往宿主界面弹出 Elicitation 表单卡的完整上下文。
type ElicitContext struct {
	ServerID   string
	ServerName string
	SessionID  string
	CallID     string
	Request    content.FormRequest
}

// ElicitHandler 由宿主实现：在对应会话弹出表单卡并等待用户选择 accept / decline / cancel。
type ElicitHandler func(ctx context.Context, req ElicitContext) (ElicitAnswer, error)

// Timer 抽象可取消计时器，便于在测试中通过假时钟确定性驱动重连与超时而无需 time.Sleep。
type Timer interface {
	Stop() bool
}

// Clock 抽象时间源与延迟调度器。
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

type realClock struct{}

func (realClock) Now() time.Time                            { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// TransportFactory 允许测试注入自定义传输工厂（如内存/mock 传输）。
type TransportFactory func(server store.ServerConfig, baseEnv []string, secrets []string, onStderr func(string), oauthAuth *oauth.Authorizer) (transport.Transport, error)

// ManagerOptions 配置 MCP 运行时总控管理器。
type ManagerOptions struct {
	DataDir          string
	Vault            *vault.Vault
	Scratch          *scratch.Manager
	Reconnect        ReconnectPolicy
	ConnectTimeout   time.Duration
	CallTimeout      time.Duration
	DeferTokens      int
	EnvProvider      func() []string
	TransportFactory TransportFactory
	ElicitHandler    ElicitHandler
	DocumentOpener   DocumentPreviewOpener
	OnToolsChanged   func([]ToolEntry)
	Warn             func(string)
	Clock            Clock
}
