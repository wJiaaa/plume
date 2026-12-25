// types.go 定义本地回环 MCP 工具桥的默认元数据常量、ToolExecutor 管线回调、ServerConfig、TurnBinding 与 Endpoint 模型。
package mcpbridge

import (
	"context"
	"encoding/json"

	"plume/internal/core/agent"
)

const (
	// DefaultServerName 是 MCP initialize 响应中的默认服务端名称。
	DefaultServerName = "plume"
	// DefaultServerVersion 是 MCP initialize 响应中的默认服务端版本号。
	DefaultServerVersion = "1.0.0"
	// MaxRequestBodyBytes 限制单次 HTTP JSON-RPC 请求体的最大字节数（4 MiB）。
	MaxRequestBodyBytes = 4 * 1024 * 1024
)

// ToolExecutor 注入宿主原生单工具执行管线（如 (*agent.Kernel).ExecuteExternalTool），
// 保证外部引擎调用与原生工具调用共用 BeforeTool/AfterTool、JSON Schema 参数校验与只读门控。
type ToolExecutor func(ctx context.Context, tc *agent.ToolContext, name string, argsRaw json.RawMessage) agent.ToolOutput

// ServerConfig 配置本地 MCP 工具桥服务器的注册表、会话过滤源、执行管线、已宣告调用回调与身份元数据。
type ServerConfig struct {
	Registry          *agent.Registry
	SessionToolFilter func() agent.SessionToolFilter
	ToolExecutor      ToolExecutor
	OnCallAnnounced   func(sessionID, turnID, callID, canonicalTool string, input json.RawMessage)
	ServerName        string
	ServerVersion     string
	Instructions      string
}

// TurnBinding 描述单个会话活跃回合在工具桥中的执行上下文与访问边界。
// PluginID / InstanceGen 用于按插件与代际绑定并轮换会话路由令牌；
// NativeTools 声明外部引擎原生自带的工具组，用于 8 组差集过滤（nil 时按默认基础 4 组处理，非 nil 空切片表示无原生工具）；
// PlanMode 标识顶层只读计划模式，用于显式放行 submit_plan。
type TurnBinding struct {
	SessionID       string
	TurnID          string
	PluginID        string
	InstanceGen     uint64
	NativeTools     []string
	IsTopLevel      bool
	ReadOnly        bool
	PlanMode        bool
	Unattended      bool
	AllowedTools    map[string]struct{}
	HasAllowedTools bool
	ToolCtx         *agent.ToolContext
}

// Endpoint 描述可下发给外部执行引擎的回环 Streamable HTTP MCP 接入点配置。
type Endpoint struct {
	Name      string
	URL       string
	Headers   map[string]string
	ToolCount int
}
