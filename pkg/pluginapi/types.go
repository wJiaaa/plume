package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// ProtocolVersion 为线协议主版本。
	ProtocolVersion = 1
	// ManifestVersion 为清单格式版本。
	ManifestVersion = 1

	// MaxManifestBytes 是单个 manifest.json 的最大字节数（64 KiB）。
	MaxManifestBytes = 64 * 1024
	// MaxToolPayloadBytes 是单次 tool.call 入参或出参 JSON 的最大字节数（64 KiB）。
	MaxToolPayloadBytes = 64 * 1024
	// MaxFrameBytes 是单条线协议 JSON 帧的最大字节数（256 KiB，不含末尾 LF）。
	MaxFrameBytes = 256 * 1024
	// MaxJSONDepth 是所有严格 JSON 解析器的最大嵌套深度。
	MaxJSONDepth = 16

	// MaxErrorMessageRunes 是 Error.Message 的最大 Unicode 码点数。
	MaxErrorMessageRunes = 256
	// MaxObjectProperties 是封闭平面对象最多允许的属性数。
	MaxObjectProperties = 32
	// MaxStringFieldRunes 是平面对象中 string 字段值的最大 Unicode 码点数。
	MaxStringFieldRunes = 4096
	// MinSafeInt 和 MaxSafeInt 是精确安全整数范围 ±(2^53 - 1)。
	MinSafeInt int64 = -9007199254740991
	MaxSafeInt int64 = 9007199254740991

	// MinTimeoutMs / MaxTimeoutMs 是线协议信封 timeoutMs 的合法范围。
	MinTimeoutMs = 1
	MaxTimeoutMs = 30000
	// MinToolTimeoutMs 是清单中工具 timeoutMs 的下限。
	MinToolTimeoutMs = 50
	// DefaultToolTimeoutMs 是未声明 timeoutMs 时的默认工具超时（5s）。
	DefaultToolTimeoutMs = 5000
	// DefaultBusyRetryAfterMs 是 busy 错误的默认重试提示毫秒数。
	DefaultBusyRetryAfterMs = 100

	// MaxToolsPerManifest / MaxHooksPerManifest / MaxCapabilitiesPerManifest 是清单数组上限。
	MaxToolsPerManifest        = 32
	MaxHooksPerManifest        = 3
	MaxCapabilitiesPerManifest = 7
)

// V1Range 是 Plume v1.0 宿主与 SDK 共同支持的 API 版本区间 [1.0, 1.0]。
var V1Range = VersionRange{Major: 1, MinMinor: 0, MaxMinor: 0}

// V1_1Range 是 Plume v1.1 宿主向后兼容支持的 API 版本区间 [1.0, 1.1]（兼容 v1.0 插件并新增 Steward 会话代管能力）。
var V1_1Range = VersionRange{Major: 1, MinMinor: 0, MaxMinor: 1}

// Version 表示协商后的主次协议版本。
type Version struct {
	Major uint16 `json:"major"`
	Minor uint16 `json:"minor"`
}

// String 返回形如 "1.0" 的版本字符串。
func (v Version) String() string {
	return fmt.Sprintf("%d.%d", v.Major, v.Minor)
}

// VersionRange 表示同一主版本下支持的次版本闭区间 [MinMinor, MaxMinor]。
type VersionRange struct {
	Major    uint16 `json:"major"`
	MinMinor uint16 `json:"minMinor"`
	MaxMinor uint16 `json:"maxMinor"`
}

// Validate 校验版本区间本身是否合法。
func (r VersionRange) Validate() error {
	if r.Major == 0 {
		return NewError(CodeIncompatible, "api major version must be >= 1")
	}
	if r.MinMinor > r.MaxMinor {
		return NewError(CodeIncompatible, "api minMinor exceeds maxMinor")
	}
	return nil
}

// Negotiate 计算宿主与对端版本区间的最高兼容次版本。
// 任一区间非法、主版本不同或次版本无交集均返回 CodeIncompatible。
func Negotiate(host, peer VersionRange) (Version, error) {
	if err := host.Validate(); err != nil {
		return Version{}, err
	}
	if err := peer.Validate(); err != nil {
		return Version{}, err
	}
	if host.Major != peer.Major {
		return Version{}, NewError(CodeIncompatible, fmt.Sprintf("major version mismatch: host=%d peer=%d", host.Major, peer.Major))
	}
	low := host.MinMinor
	if peer.MinMinor > low {
		low = peer.MinMinor
	}
	high := host.MaxMinor
	if peer.MaxMinor < high {
		high = peer.MaxMinor
	}
	if low > high {
		return Version{}, NewError(CodeIncompatible, fmt.Sprintf("minor version range has no intersection: host=[%d,%d] peer=[%d,%d]", host.MinMinor, host.MaxMinor, peer.MinMinor, peer.MaxMinor))
	}
	return Version{Major: host.Major, Minor: high}, nil
}

// Identity 描述插件在编译期固化的身份、正式版本与支持的协议范围。
// 它独立于二进制 SHA-256 摘要以避免编译期自引用。
type Identity struct {
	ID      string       `json:"id"`
	Version string       `json:"version"`
	API     VersionRange `json:"api"`
}

// Validate 校验插件身份字段是否满足格式与版本区间约束。
func (id Identity) Validate() error {
	if !isValidPluginID(id.ID) {
		return NewError(CodeInvalidManifest, "invalid plugin id")
	}
	if !isValidSemverRelease(id.Version) {
		return NewError(CodeInvalidManifest, "invalid plugin version")
	}
	if id.API.Major != 1 || id.API.MinMinor > id.API.MaxMinor {
		return NewError(CodeIncompatible, "invalid api version range")
	}
	return nil
}

// Hook 是 v1 冻结的只读生命周期钩子类型。
type Hook string

const (
	HookSessionOpened Hook = "session.opened"
	HookSessionClosed Hook = "session.closed"
	HookTurnFinished  Hook = "turn.finished"
)

// ValidHook 报告 h 是否为 v1 支持的钩子名称。
func ValidHook(h Hook) bool {
	switch h {
	case HookSessionOpened, HookSessionClosed, HookTurnFinished:
		return true
	default:
		return false
	}
}

// HookOutcome 是 turn.finished 事件的终态枚举。
type HookOutcome string

const (
	OutcomeCompleted HookOutcome = "completed"
	OutcomeCancelled HookOutcome = "cancelled"
	OutcomeFailed    HookOutcome = "failed"
)

// ValidHookOutcome 报告 o 是否为合法的 turn.finished 终态。
func ValidHookOutcome(o HookOutcome) bool {
	switch o {
	case OutcomeCompleted, OutcomeCancelled, OutcomeFailed:
		return true
	default:
		return false
	}
}

// HookEvent 是宿主发往已 Ready 且声明该 hook 的插件实例的只读事件。
type HookEvent struct {
	Name       Hook        `json:"name"`
	EventID    string      `json:"eventId"`
	SessionRef string      `json:"sessionRef"`
	TurnRef    string      `json:"turnRef,omitempty"`
	Outcome    HookOutcome `json:"outcome,omitempty"`
}

// Validate 校验钩子事件结构及 turn.finished 专属字段约束。
func (e HookEvent) Validate() error {
	if !ValidHook(e.Name) {
		return NewError(CodeInvalidArgument, "unsupported hook name")
	}
	if !isValidOpaqueRef(e.EventID) {
		return NewError(CodeInvalidArgument, "invalid eventId")
	}
	if !isValidOpaqueRef(e.SessionRef) {
		return NewError(CodeInvalidArgument, "invalid sessionRef")
	}
	if e.Name == HookTurnFinished {
		if !isValidOpaqueRef(e.TurnRef) {
			return NewError(CodeInvalidArgument, "turn.finished requires valid turnRef")
		}
		if !ValidHookOutcome(e.Outcome) {
			return NewError(CodeInvalidArgument, "turn.finished requires valid outcome")
		}
	} else if e.TurnRef != "" || e.Outcome != "" {
		return NewError(CodeInvalidArgument, "turnRef and outcome are only valid for turn.finished")
	}
	return nil
}

// Capability 是 v1 冻结的受控宿主能力声明枚举。
type Capability string

const (
	CapUIPublish         Capability = "ui.publish"
	CapWorkspaceRead     Capability = "workspace.read"
	CapWorkspaceWrite    Capability = "workspace.write"
	CapProcessExec       Capability = "process.exec"
	CapApprovalRequest   Capability = "approval.request"
	CapSessionObserveAll Capability = "session.observe.all"
	CapSessionManage     Capability = "session.manage"
)

// ValidCapability 报告 c 是否为 v1.x 支持的受控能力名称。
func ValidCapability(c Capability) bool {
	switch c {
	case CapUIPublish, CapWorkspaceRead, CapWorkspaceWrite, CapProcessExec, CapApprovalRequest, CapSessionObserveAll, CapSessionManage:
		return true
	default:
		return false
	}
}

// CapabilityRequest 是插件发往宿主的受控能力请求。
type CapabilityRequest struct {
	ParentID   string          `json:"parentId"`
	Capability Capability      `json:"capability"`
	Arguments  json.RawMessage `json:"arguments"`
}

// CapabilityResult 是宿主对受控能力请求的返回值。
type CapabilityResult struct {
	Value json.RawMessage `json:"value"`
}

// ToolCall 是宿主发往插件的单次工具调用载荷。
type ToolCall struct {
	CallID string          `json:"callId"`
	Tool   string          `json:"tool"`
	Input  json.RawMessage `json:"input"`
}

// ToolResult 是插件返回给宿主的工具执行结果。
type ToolResult struct {
	Output json.RawMessage `json:"output"`
}

// HelloRequest 是宿主向刚启动的插件发送的唯一首请求载荷。
type HelloRequest struct {
	PluginID       string       `json:"pluginId"`
	PluginVersion  string       `json:"pluginVersion"`
	ManifestSHA256 string       `json:"manifestSha256"`
	API            VersionRange `json:"api"`
	Nonce          string       `json:"nonce"`
}

// HelloResponse 是插件对 hello 请求的握手应答载荷。
type HelloResponse struct {
	PluginID       string  `json:"pluginId"`
	PluginVersion  string  `json:"pluginVersion"`
	ManifestSHA256 string  `json:"manifestSha256"`
	Selected       Version `json:"selected"`
	Nonce          string  `json:"nonce"`
}

// CancelBody 是双向 cancel 通知的载荷。
type CancelBody struct {
	RequestID string `json:"requestId"`
}

// UIPublishBody 是插件发往宿主的 ui.publish 通知载荷。
// Document 保留为原始 JSON 对象字节，由宿主与 SDK 交由 uischema 独立解码校验。
type UIPublishBody struct {
	ParentID string          `json:"parentId"`
	Revision uint64          `json:"revision"`
	Document json.RawMessage `json:"document"`
}

// IsBuiltinNamespace 报告插件 ID 是否落在 Plume 保留的内置命名空间 plume.* 中。
func IsBuiltinNamespace(id string) bool {
	return id == "plume" || strings.HasPrefix(id, "plume.")
}

func isValidOpaqueRef(s string) bool {
	if len(s) == 0 || len(s) > 128 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
