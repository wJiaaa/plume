// Package resources 实现 Plume 统一的 scheme:// 资源路由层、只读权限隔离、
// 模型可读窗口分页与 <resource> 外部来源边界包装，并内置 scratch://、artifact://、session:// 处理器。
package resources

import (
	"context"
	"errors"
)

const (
	// OutputBudget 为单次向模型输出资源的默认最大字符预算（与旧版 OUTPUT_BUDGET 对齐）。
	OutputBudget = 35_400
	// DefaultLineLimit 为单次窗口分页默认读取行数上限。
	DefaultLineLimit = 2000
	// MaxLineChars 为单行最大字符数上限，超出部分行内截断。
	MaxLineChars = 2000
	// MaxCharLimit 为供调用方参考的单次硬截断字符上限。
	MaxCharLimit = 30_000

	// SchemeScratch 为全局唯一可写的会话临时区资源协议。
	SchemeScratch = "scratch"
	// SchemeArtifact 为当前会话超长工具输出溢出产物只读协议。
	SchemeArtifact = "artifact"
	// SchemeSession 为其它顶层会话转录只读协议。
	SchemeSession = "session"
	// SchemePlugin 为第三方插件暴露资源的只读协议。
	SchemePlugin = "plugin"
	// SchemeSkill 为内置/工作区技能文档只读协议。
	SchemeSkill = "skill"
	// SchemeMCP 为 MCP 服务器资源只读协议。
	SchemeMCP = "mcp"
	// SchemeAgent 为子代理配置与状态只读协议。
	SchemeAgent = "agent"

	// OriginSession 为 session:// 资源的标准外部来源标注。
	OriginSession = "另一次会话的转录"
)

var (
	// ErrInvalidScheme 表示协议名不符合 ^[a-z][a-z0-9-]*$ 规范。
	ErrInvalidScheme = errors.New("resources: invalid scheme")
	// ErrDuplicateScheme 表示同一协议名重复注册。
	ErrDuplicateScheme = errors.New("resources: duplicate scheme")
	// ErrInvalidURL 表示资源地址格式非法或路径段不符合协议要求。
	ErrInvalidURL = errors.New("resources: invalid url")
	// ErrUnknownScheme 表示资源地址对应协议未注册。
	ErrUnknownScheme = errors.New("resources: unknown scheme")
	// ErrReadOnly 表示目标资源协议为只读，拒绝写入。
	ErrReadOnly = errors.New("resources: scheme is read-only")
	// ErrNotFound 表示目标资源不存在。
	ErrNotFound = errors.New("resources: not found")
	// ErrInvalidRange 表示末尾行号区间或条目索引格式/范围非法。
	ErrInvalidRange = errors.New("resources: invalid range")
	// ErrOffsetOutOfRange 表示请求的起始行偏移超出了资源总行数。
	ErrOffsetOutOfRange = errors.New("resources: offset out of range")
)

// OriginArtifact 返回 artifact:// 资源的标准来源标注。
func OriginArtifact(tool string) string {
	if tool == "" {
		tool = "tool"
	}
	return tool + " 的原始输出"
}

// OriginPlugin 返回 plugin:// 资源的标准来源标注。
func OriginPlugin(name string) string {
	return "第三方插件 " + name
}

// OriginMCP 返回 mcp:// 资源的标准来源标注。
func OriginMCP(server string) string {
	return "MCP 服务器 " + server
}

// Scope 描述一次资源解析或写入所处的会话上下文。
type Scope struct {
	SessionID string
	// ScratchDir 为可选会话临时目录覆写字段，供外部/自定义资源处理器定位会话临时区。
	ScratchDir string
}

// Entry 表示光写 scheme:// 列举返回的单个可发现条目。
type Entry struct {
	Value       string
	Description string
}

// Resource 表示解析出的资源正文及展示元信息。
type Resource struct {
	URL         string
	Content     string
	ContentType string
	Label       string
	// Origin 非空表示内容来自外部/不可信来源，须使用 <resource url="..." origin="..."> 包装隔离。
	Origin string
}

// LineRange 表示 1-based 闭区间行号切片（From <= To）。
type LineRange struct {
	From int
	To   int
}

// ParsedURL 表示规范化解析后的 scheme://path[:from[-to]] 资源地址。
type ParsedURL struct {
	Raw      string
	Scheme   string
	Path     string
	Segments []string
	Range    *LineRange
}

// SchemeInfo 描述已注册协议的元信息。
type SchemeInfo struct {
	Scheme      string
	Description string
	Writable    bool
}

// Handler 定义一种资源协议的列举、读取、路径定位与可选写入能力。
type Handler interface {
	Scheme() string
	Description() string
	List(ctx context.Context, scope Scope) ([]Entry, error)
	Resolve(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error)
	Locate(ctx context.Context, parsed ParsedURL, scope Scope) (string, error)
	Write(ctx context.Context, parsed ParsedURL, content string, scope Scope) error
	Writable() bool
}
