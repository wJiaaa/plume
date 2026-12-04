// Package transport 实现 MCP（Model Context Protocol）纯 Go 双向 JSON-RPC 2.0 引擎与三大传输协议：
// stdio（登录 shell 环境、stderr 实时脱敏、跨平台进程树回收）、Streamable HTTP（兼容 2025-03-26/2025-06-18
// Mcp-Session-Id 与 JSON/SSE 双响应）以及 Legacy SSE（兼容 2024-11-05 endpoint 事件流）。
package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	// ProtocolVersionLatest 为当前客户端声明的最新 MCP 协议版本。
	ProtocolVersionLatest = "2025-06-18"
	// ProtocolVersion20250326 为 Streamable HTTP 引入版本。
	ProtocolVersion20250326 = "2025-03-26"
	// ProtocolVersion20241105 为经典 SSE 传输协议版本。
	ProtocolVersion20241105 = "2024-11-05"

	// DefaultConnectTimeout 为冷启动握手与列举超时（兼容 npx/uvx 首次下载）。
	DefaultConnectTimeout = 120 * time.Second
	// DefaultCallTimeout 为单次请求既无响应也无进度通知时的超时上限（5 分钟）。
	DefaultCallTimeout = 5 * time.Minute
	// MaxListPages 为分页拉取工具/资源/提示词的最大页数上限，防止恶意服务端死循环。
	MaxListPages = 50
	// MaxStderrLines 为保留的最近 stderr 脱敏行数上限。
	MaxStderrLines = 20
	// MaxStderrLineChars 为单行 stderr 截断字符上限。
	MaxStderrLineChars = 500
	// MaxRPCFrameBytes 为单条 JSON-RPC 消息最大字节数（128 MiB，以承载 ≤64 MiB 嵌入文档的 Base64）。
	MaxRPCFrameBytes = 128 * 1024 * 1024
)

// 标准 JSON-RPC 2.0 与 MCP 错误码。
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	CodeRequestTimeout = -32001
)

var (
	// ErrClosed 表示底层传输通道或客户端已关闭。
	ErrClosed = errors.New("mcp transport: closed")
	// ErrRequestTimeout 表示单次请求超过无动静超时阈值。
	ErrRequestTimeout = errors.New("mcp transport: request timed out")
	// ErrUnauthorized 表示远程服务返回 401/403 需要 OAuth 登录或凭据。
	ErrUnauthorized = errors.New("mcp transport: unauthorized")
)

// RPCError 表示遵循 JSON-RPC 2.0 规范的结构化协议错误。
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error 返回人类可读的协议错误说明。
func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("mcp rpc error %d: %s", e.Code, e.Message)
}

// Message 表示传输层收发的单条 JSON-RPC 2.0 消息（请求、通知或响应）。
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// IsRequest 判断消息是否为需要回应的 JSON-RPC 请求（同时具备 method 与非 null id）。
func (m Message) IsRequest() bool {
	return m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null"
}

// IsNotification 判断消息是否为无需回应的通知（具备 method 且无有效 id）。
func (m Message) IsNotification() bool {
	return m.Method != "" && (len(m.ID) == 0 || string(m.ID) == "null")
}

// IsResponse 判断消息是否为响应（无 method 且具备有效 id）。
func (m Message) IsResponse() bool {
	return m.Method == "" && len(m.ID) > 0 && string(m.ID) != "null"
}

// Transport 抽象底层双向 JSON-RPC 传输（stdio、Streamable HTTP 或 SSE）。
type Transport interface {
	// Start 建立底层传输连接并在收到服务端消息时调用 onMessage，通道断开时调用 onClose。
	Start(ctx context.Context, onMessage func(Message), onClose func(error)) error
	// Send 向服务端发送一条 JSON-RPC 消息。
	Send(ctx context.Context, msg Message) error
	// Close 优雅关闭底层传输并释放子进程或网络资源（幂等可重入）。
	Close() error
}

// Progress 表示 MCP 服务端通过 notifications/progress 推送的进度事件。
type Progress struct {
	Token   any      `json:"progressToken"`
	Value   float64  `json:"progress"`
	Total   *float64 `json:"total,omitempty"`
	Message string   `json:"message,omitempty"`
}

// ServerCapabilities 保存服务端在 initialize 响应中声明的能力集。
type ServerCapabilities struct {
	Tools     *ListCapability `json:"tools,omitempty"`
	Resources *ListCapability `json:"resources,omitempty"`
	Prompts   *ListCapability `json:"prompts,omitempty"`
}

// ListCapability 描述 tools/resources/prompts 的列表变更通知能力。
type ListCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`
}

// RawTool 表示服务端 tools/list 返回的原始工具定义。
type RawTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema any             `json:"inputSchema,omitempty"`
	Annotations *ToolAnnotation `json:"annotations,omitempty"`
}

// ToolAnnotation 表示 MCP 工具可选行为提示注解。
type ToolAnnotation struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

// CallToolResponse 表示服务端 tools/call 返回的原始结果。
type CallToolResponse struct {
	Content           []map[string]any `json:"content,omitempty"`
	StructuredContent any              `json:"structuredContent,omitempty"`
	ToolResult        any              `json:"toolResult,omitempty"`
	IsError           bool             `json:"isError,omitempty"`
}

// ResourceListing 表示服务端 resources/list 返回的单个资源条目。
type ResourceListing struct {
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourceContent 表示服务端 resources/read 返回的单段资源内容（文本或 Base64 二进制）。
type ResourceContent struct {
	URI      string  `json:"uri"`
	MimeType string  `json:"mimeType,omitempty"`
	Text     *string `json:"text,omitempty"`
	Blob     string  `json:"blob,omitempty"`
}

// PromptArgument 表示服务端 prompts/list 返回的单个提示词参数声明。
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// PromptEntry 表示服务端 prompts/list 返回的提示词模板条目。
type PromptEntry struct {
	Name        string           `json:"name"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Arguments   []PromptArgument `json:"arguments,omitempty"`
}

// PromptMessage 表示服务端 prompts/get 返回的单条展开消息。
type PromptMessage struct {
	Role    string         `json:"role"`
	Content map[string]any `json:"content"`
}
