// Package preview 实现 Plume 回复内交互网页（plume.preview）的纯领域核心：
// 快照存储（html/files/本地单 .html）、plume.state（≤16KB JSON）持久化与删会话级联清理、
// plume.tweak（12×12×12）与 plume.send（≤2000字+真交互+只读禁发）校验、
// preview 工具（check:true 离屏预检门禁 + 发布）、下轮人发消息自动注入状态变更钩子与整页 PNG 拼接引擎。
// 本包零 GUI 依赖，隶属 DOMAIN_OR_BASE。
// doc.go 定义插件常量、容量限额与核心错误哨兵。
package preview

import (
	"errors"
	"time"
)

const (
	// PluginID 是交互网页预览插件的保留标识（可热停用）。
	PluginID = "plume.preview"
	// PanelKind 是交互网页移入右侧面板后的面板类型标识。
	PanelKind = "web-preview"
	// PreviewScheme 是服务交互网页预览与受限桥接通信的自定义 WebView 协议名。
	PreviewScheme = "plume-preview"
	// ToolName 是注册给 Agent 的交互网页预览工具名。
	ToolName = "preview"

	// MaxStateBytes 限制单个交互网页快照的 plume.state JSON 体积（16 KiB）。
	MaxStateBytes = 16 * 1024
	// MaxTweakGroups 限制 plume.tweak 旋钮栏最大分组数量。
	MaxTweakGroups = 12
	// MaxTweakControls 限制每个分组内最大控件数量。
	MaxTweakControls = 12
	// MaxTweakOptions 限制单个下拉控件最大选项数量。
	MaxTweakOptions = 12
	// MaxSendChars 限制 plume.send(text) 单次发送的最大 Unicode 字符数。
	MaxSendChars = 2000
	// MaxSnapshotHeightPx 限制「复制整页」分段滚屏拼接 PNG 的最大像素高度。
	MaxSnapshotHeightPx = 32767
	// MaxSnapshotWidthPx 限制整页截图拼接画布的最大像素宽度。
	MaxSnapshotWidthPx = 16384
	// MaxSnapshotPixels 限制整页截图拼接画布的最大总像素面积（防 OOM）。
	MaxSnapshotPixels = 64_000_000
	// MaxSnapshotSlices 限制分段滚屏截屏的最大切片数。
	MaxSnapshotSlices = 64
	// MinSnapshotStepPx 限制分段滚屏截屏的单次最小滚动步长（像素）。
	MinSnapshotStepPx = 100
	// MaxSnapshotIDLen 限制快照 ID 最大长度（配合 ^[a-z0-9-]+$ 杜绝 CSP 头注入）。
	MaxSnapshotIDLen = 64
	// ResizeDebounce 限制卡片/面板拖动改宽时的重排防抖时长（0.14 秒）。
	ResizeDebounce = 140 * time.Millisecond
)

var (
	// ErrSnapshotNotFound 表示目标交互网页快照不存在。
	ErrSnapshotNotFound = errors.New("preview: snapshot not found")
	// ErrInvalidSnapshotID 表示快照 ID 非法（仅允许 ^[a-z0-9-]+$ 且长度 ≤ 64）。
	ErrInvalidSnapshotID = errors.New("preview: snapshot id must match ^[a-z0-9-]+$ (max 64 chars)")
	// ErrInvalidSource 表示快照来源缺失或同时冲突。
	ErrInvalidSource = errors.New("preview: specify html, files, path, or a checked id")
	// ErrLocalHTMLRejected 表示本地文件不是受允许的单 .html/.htm 文件或触及工作目录/敏感路径限制。
	ErrLocalHTMLRejected = errors.New("preview: only single local .html/.htm files are allowed")
	// ErrStateTooLarge 表示 plume.state JSON 体积超过 16 KiB 硬上限。
	ErrStateTooLarge = errors.New("preview: plume.state exceeds 16 KB limit")
	// ErrInvalidStateJSON 表示 plume.state 不是合法 JSON。
	ErrInvalidStateJSON = errors.New("preview: plume.state must be valid JSON")
	// ErrTweakLimitExceeded 表示 plume.tweak 超出 12 组 × 12 控件 × 12 下拉项限额或定义非法。
	ErrTweakLimitExceeded = errors.New("preview: plume.tweak exceeds 12x12x12 limits or has invalid control")
	// ErrSendTooLong 表示 plume.send(text) 超过 2000 字符上限。
	ErrSendTooLong = errors.New("preview: plume.send exceeds 2000 character limit")
	// ErrSendUntrusted 表示 plume.send(text) 未由真实用户点击或表单提交触发。
	ErrSendUntrusted = errors.New("preview: plume.send requires a real user click or submit gesture")
	// ErrSendReadOnly 表示当前会话处于只读状态，禁止通过 plume.send 发起新消息。
	ErrSendReadOnly = errors.New("preview: plume.send is disabled in read-only sessions")
	// ErrPublishUnchecked 表示仅传 id 发布时目标快照尚未通过无异常的 check: true 预检。
	ErrPublishUnchecked = errors.New("preview: snapshot must pass check:true with zero errors before publishing by id")
	// ErrSnapshotTooTall 表示整页截图拼接高度超过 32767 px 上限。
	ErrSnapshotTooTall = errors.New("preview: full-page snapshot exceeds 32767 px height limit")
	// ErrSnapshotTooLarge 表示整页截图宽度、总像素面积或切片数超出安全上限。
	ErrSnapshotTooLarge = errors.New("preview: full-page snapshot exceeds safe width, pixel area, or slice limit")
)
