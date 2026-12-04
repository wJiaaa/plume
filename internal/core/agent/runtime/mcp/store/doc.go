// Package store 管理 MCP 服务器配置持久化（用户级与项目级）、预留 plugins 配置段与未知字段保真、
// ${NAME:-default} 环境变量展开、vault 密钥加解密、Magpie 资源库接管适配以及按需会话持久化。
package store

import (
	"encoding/json"
	"maps"
)

// TransportKind 标识 MCP 服务的底层传输协议类型。
type TransportKind string

const (
	TransportStdio TransportKind = "stdio"
	TransportHTTP  TransportKind = "http"
	TransportSSE   TransportKind = "sse"
)

// ManagedByKind 标识服务配置的托管来源。
type ManagedByKind string

const (
	ManagedByNone     ManagedByKind = ""
	ManagedByExternal ManagedByKind = "external"
	ManagedByPlugin   ManagedByKind = "plugin"
)

// ConfigScope 标识用户自建配置所处作用域。
type ConfigScope string

const (
	ScopeUser    ConfigScope = "user"
	ScopeProject ConfigScope = "project"
)

// ServerConfig 描述单台 MCP 服务器的完整配置，并经 Extra 完整保留未知 JSON 字段。
type ServerConfig struct {
	ID            string                     `json:"id"`
	Name          string                     `json:"name"`
	Transport     TransportKind              `json:"transport"`
	Enabled       bool                       `json:"enabled"`
	Command       string                     `json:"command,omitempty"`
	Args          []string                   `json:"args,omitempty"`
	URL           string                     `json:"url,omitempty"`
	Headers       map[string]string          `json:"headers,omitempty"`
	Env           map[string]string          `json:"env,omitempty"`
	TrustReadOnly bool                       `json:"trustReadOnly,omitempty"`
	Pinned        bool                       `json:"pinned,omitempty"`
	PerSession    bool                       `json:"perSession,omitempty"`
	ManagedBy     ManagedByKind              `json:"managedBy,omitempty"`
	Plugin        string                     `json:"plugin,omitempty"`
	Scope         ConfigScope                `json:"-"`
	Extra         map[string]json.RawMessage `json:"-"`
}

// Clone 深拷贝 ServerConfig，避免跨协程共享可变 map/slice。
func (s ServerConfig) Clone() ServerConfig {
	out := s
	if s.Args != nil {
		out.Args = append([]string(nil), s.Args...)
	}
	if s.Headers != nil {
		out.Headers = maps.Clone(s.Headers)
	}
	if s.Env != nil {
		out.Env = maps.Clone(s.Env)
	}
	if s.Extra != nil {
		out.Extra = maps.Clone(s.Extra)
	}
	return out
}

// PluginServerState 记录用户在插件连接器（.mcp.json）上修改的开关与占位符取值，存于 servers.json 的 plugins 段。
type PluginServerState struct {
	Enabled *bool                      `json:"enabled,omitempty"`
	Env     map[string]string          `json:"env,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`
}

// Clone 深拷贝 PluginServerState。
func (p PluginServerState) Clone() PluginServerState {
	out := p
	if p.Enabled != nil {
		v := *p.Enabled
		out.Enabled = &v
	}
	if p.Env != nil {
		out.Env = maps.Clone(p.Env)
	}
	if p.Extra != nil {
		out.Extra = maps.Clone(p.Extra)
	}
	return out
}

// ConfigFile 表示用户级 servers.json 的完整内存模型，预留 plugins 段并无损保留一切未知顶层字段及无法识别的条目结构。
type ConfigFile struct {
	Servers          []ServerConfig               `json:"servers"`
	Plugins          map[string]PluginServerState `json:"plugins,omitempty"`
	Extra            map[string]json.RawMessage   `json:"-"`
	PreservedServers []json.RawMessage            `json:"-"`
	PreservedPlugins map[string]json.RawMessage   `json:"-"`
}

// VarDraft 表示界面提交的单个环境变量或请求头草稿；Value 为 nil 时沿用旧值（用于密钥保护）。
type VarDraft struct {
	Name  string
	Value *string
}

// ServerDraft 表示界面新建或编辑服务器时提交的未校验草稿。
type ServerDraft struct {
	Name          string
	Transport     TransportKind
	Command       string
	Args          []string
	URL           string
	Vars          []VarDraft
	TrustReadOnly bool
	Pinned        bool
	PerSession    bool
}

// VarView 是对界面安全暴露的变量视图：像密钥的仅返回 Filled=true/false 而不回传明文 Value。
type VarView struct {
	Name     string `json:"name"`
	Value    string `json:"value,omitempty"`
	Secret   bool   `json:"secret"`
	Filled   bool   `json:"filled"`
	Optional bool   `json:"optional,omitempty"`
}

// ServerOffer 表示外部应用（如 Magpie）经接管接口登记的一组 Claude 格式 mcpServers 配置。
type ServerOffer struct {
	Owner   string
	Label   string
	Servers map[string]any
	Known   bool
}

// PluginDir 描述一个启用中的插件目录，用于扫描其根目录 .mcp.json。
type PluginDir struct {
	Name string
	Dir  string
}
