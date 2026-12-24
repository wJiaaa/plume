// appearance.go 定义宿主运行期外观读写能力（appearance.read / appearance.write）、
// 通用顶栏通知中心能力（ui.notifications）、活动会话上下文（sessions.read/active）
// 及 v2.9 受控遥测观察（telemetry.event / session.truncated）强类型契约。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// AppearanceActionGetState 等常量定义 appearance.read 与 appearance.write 能力支持的受控动作名。
const (
	AppearanceActionGetState         = "get_state"
	AppearanceActionListStaticSkins  = "list_static_skins"
	AppearanceActionApplyOverride    = "apply_override"
	AppearanceActionClearOverride    = "clear_override"
	AppearanceActionSelectStaticSkin = "select_static_skin"
	AppearanceActionSetBackdrop      = "set_backdrop"
	AppearanceActionSetGrain         = "set_grain"
	AppearanceActionSetSystemTheme   = "set_system_theme"
)

// AppearanceMotionSpec 描述皮肤附带的受控交互动效建议（与 uischema.SkinMotionSpec 同构）。
type AppearanceMotionSpec struct {
	Preset        string `json:"preset"`
	SpeedPercent  *int   `json:"speedPercent,omitempty"`
	SurfaceRhythm string `json:"surfaceRhythm,omitempty"`
}

// AppearanceMarkdownSpec 描述皮肤附带的受控阅读排版建议（与 uischema.SkinMarkdownSpec 同构）。
type AppearanceMarkdownSpec struct {
	Preset        string `json:"preset"`
	InlineStyle   string `json:"inlineStyle,omitempty"`
	InlineTintPct *int   `json:"inlineTintPct,omitempty"`
	CodeStyle     string `json:"codeStyle,omitempty"`
	LineHeightPct *int   `json:"lineHeightPct,omitempty"`
}

// AppearanceBackdropConfig 描述全局背景图或皮肤附带背景图配置。
// 写入时可传插件暂存静态资源路径 AssetPath（位于 uiAssets 白名单）或宿主颁发的不透明 ImageRef；
// 宿主返回的快照中仅包含不透明 ImageRef，绝不暴露宿主机绝对文件路径。
type AppearanceBackdropConfig struct {
	AssetPath string  `json:"assetPath,omitempty"`
	ImageRef  string  `json:"imageRef,omitempty"`
	Fit       string  `json:"fit,omitempty"`
	Opacity   float64 `json:"opacity,omitempty"`
	Filter    string  `json:"filter,omitempty"`
	OnNewChat *bool   `json:"onNewChat,omitempty"`
	InChat    *bool   `json:"inChat,omitempty"`
}

// AppearanceResolvedSkin 描述经由 appearance.write 提交或由 appearance.read 返回的已解析全通道皮肤快照。
type AppearanceResolvedSkin struct {
	ID             string                    `json:"id"`
	Name           string                    `json:"name"`
	Base           string                    `json:"base"`
	Colors         map[string]string         `json:"colors"`
	RadiusBtn      *float32                  `json:"radiusBtn,omitempty"`
	RadiusCard     *float32                  `json:"radiusCard,omitempty"`
	CodeSize       *float32                  `json:"codeSize,omitempty"`
	CodeLineHeight *float32                  `json:"codeLineHeight,omitempty"`
	CodeTrackingEm *float32                  `json:"codeTrackingEm,omitempty"`
	BackdropFrom   string                    `json:"backdropFrom,omitempty"`
	BackdropTo     string                    `json:"backdropTo,omitempty"`
	Background     *AppearanceBackdropConfig `json:"background,omitempty"`
	Motion         *AppearanceMotionSpec     `json:"motion,omitempty"`
	Markdown       *AppearanceMarkdownSpec   `json:"markdown,omitempty"`
}

// AppearanceStaticSkinSummary 描述宿主静态注册表中来自第三方 uiSlots[kind="skin"] 插件的只读皮肤摘要。
type AppearanceStaticSkinSummary struct {
	ID             string                  `json:"id"`
	PluginID       string                  `json:"pluginId"`
	ManifestSkinID string                  `json:"manifestSkinId"`
	Name           string                  `json:"name"`
	Base           string                  `json:"base"`
	Colors         map[string]string       `json:"colors"`
	BackdropFrom   string                  `json:"backdropFrom,omitempty"`
	BackdropTo     string                  `json:"backdropTo,omitempty"`
	Motion         *AppearanceMotionSpec   `json:"motion,omitempty"`
	Markdown       *AppearanceMarkdownSpec `json:"markdown,omitempty"`
}

// AppearanceStateResponse 是 appearance.read/get_state 返回的脱敏宿主外观只读快照。
type AppearanceStateResponse struct {
	ThemeSource    string                        `json:"themeSource"`
	ResolvedDark   bool                          `json:"resolvedDark"`
	Source         string                        `json:"source"`
	OwnerPluginID  string                        `json:"ownerPluginId,omitempty"`
	Revision       uint64                        `json:"revision"`
	ActiveSkin     *AppearanceResolvedSkin       `json:"activeSkin,omitempty"`
	GlobalBackdrop *AppearanceBackdropConfig     `json:"globalBackdrop,omitempty"`
	Grain          string                        `json:"grain,omitempty"`
	StaticSkins    []AppearanceStaticSkinSummary `json:"staticSkins,omitempty"`
}

// AppearanceListStaticSkinsResponse 是 appearance.read/list_static_skins 返回的宿主静态皮肤列表。
type AppearanceListStaticSkinsResponse struct {
	StaticSkins []AppearanceStaticSkinSummary `json:"staticSkins"`
}

// AppearanceOverrideRequest 是 appearance.write/apply_override 请求载荷。
// 跨属主抢占已有其他插件的运行期外观覆写时，必须携带有效的短期用户点击手势令牌。
type AppearanceOverrideRequest struct {
	Skin         AppearanceResolvedSkin `json:"skin"`
	SurfaceID    string                 `json:"surfaceId,omitempty"`
	GestureToken string                 `json:"gestureToken,omitempty"`
}

// AppearanceClearOverrideRequest 是 appearance.write/clear_override 请求载荷。
type AppearanceClearOverrideRequest struct {
	SurfaceID    string `json:"surfaceId,omitempty"`
	GestureToken string `json:"gestureToken,omitempty"`
}

// AppearanceSelectStaticSkinRequest 是 appearance.write/select_static_skin 请求载荷。
type AppearanceSelectStaticSkinRequest struct {
	SkinID       string `json:"skinId"`
	SurfaceID    string `json:"surfaceId,omitempty"`
	GestureToken string `json:"gestureToken,omitempty"`
}

// AppearanceBackdropRequest 是 appearance.write/set_backdrop 请求载荷。
type AppearanceBackdropRequest struct {
	Backdrop     *AppearanceBackdropConfig `json:"backdrop,omitempty"`
	Clear        bool                      `json:"clear,omitempty"`
	SurfaceID    string                    `json:"surfaceId,omitempty"`
	GestureToken string                    `json:"gestureToken,omitempty"`
}

// AppearanceGrainRequest 是 appearance.write/set_grain 请求载荷（""|"subtle"|"medium"|"strong"）。
type AppearanceGrainRequest struct {
	Grain        string `json:"grain"`
	SurfaceID    string `json:"surfaceId,omitempty"`
	GestureToken string `json:"gestureToken,omitempty"`
}

// AppearanceSystemThemeRequest 是 appearance.write/set_system_theme 请求载荷（"system"|"light"|"dark"）。
// 该操作会修改全局系统主题偏好并撤下冲突皮肤覆写，必须携带有效短期手势令牌。
type AppearanceSystemThemeRequest struct {
	ThemeSource  string `json:"themeSource"`
	SurfaceID    string `json:"surfaceId,omitempty"`
	GestureToken string `json:"gestureToken"`
}

// NotificationActionUpsert 等常量定义通用通知中心能力（ui.notifications）支持的动作名。
const (
	NotificationActionUpsert = "upsert"
	NotificationActionRemove = "remove"
	NotificationActionList   = "list"
	NotificationActionClear  = "clear"
)

// NotificationTone 定义顶栏通知条目的语义色调枚举。
const (
	NotificationToneInfo    = "info"
	NotificationToneSuccess = "success"
	NotificationToneWarning = "warning"
	NotificationToneDanger  = "danger"
)

const (
	// MaxNotificationTitleRunes 是单条通知标题的最大字符数。
	MaxNotificationTitleRunes = 200
	// MaxNotificationStatusRunes 是单条通知状态标签的最大字符数。
	MaxNotificationStatusRunes = 64
	// MaxNotificationPayloadBytes 是单条通知附带点击回传载荷的最大字节数（8 KiB）。
	MaxNotificationPayloadBytes = 8 * 1024
	// MaxNotificationsPerPlugin 是单个插件可同时维护的持久通知条目上限。
	MaxNotificationsPerPlugin = 64
)

// NotificationSpec 描述插件向宿主顶栏通知中心发布的一条持久化通知条目（按插件 ID 自动命名空间隔离）。
type NotificationSpec struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Status         string          `json:"status,omitempty"`
	Tone           string          `json:"tone,omitempty"`
	Unread         bool            `json:"unread"`
	Priority       int             `json:"priority,omitempty"`
	SessionID      string          `json:"sessionId,omitempty"`
	PageSlotID     string          `json:"pageSlotId,omitempty"`
	AutoReadOnPage bool            `json:"autoReadOnPage,omitempty"`
	ActionID       string          `json:"actionId,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
}

// ValidateNotificationSpec 规范化并严格校验通用通知条目。
func ValidateNotificationSpec(spec *NotificationSpec) error {
	if spec == nil {
		return NewError(CodeInvalidArgument, "notification spec is required")
	}
	spec.ID = strings.TrimSpace(spec.ID)
	if !manifestcheck.IsValidOpaqueRef(spec.ID) {
		return NewError(CodeInvalidArgument, "invalid notification id")
	}
	spec.Title = strings.TrimSpace(spec.Title)
	if spec.Title == "" || len([]rune(spec.Title)) > MaxNotificationTitleRunes {
		return NewError(CodeInvalidArgument, "notification title must be 1..200 runes")
	}
	spec.Status = strings.TrimSpace(spec.Status)
	if len([]rune(spec.Status)) > MaxNotificationStatusRunes {
		return NewError(CodeInvalidArgument, "notification status exceeds 64 runes")
	}
	spec.Tone = strings.ToLower(strings.TrimSpace(spec.Tone))
	if spec.Tone == "" {
		spec.Tone = NotificationToneInfo
	}
	switch spec.Tone {
	case NotificationToneInfo, NotificationToneSuccess, NotificationToneWarning, NotificationToneDanger:
	default:
		return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported notification tone %q", spec.Tone))
	}
	if spec.Priority < 0 {
		spec.Priority = 0
	}
	if spec.Priority > 10 {
		spec.Priority = 10
	}
	spec.SessionID = strings.TrimSpace(spec.SessionID)
	if spec.SessionID != "" && !manifestcheck.IsValidOpaqueRef(spec.SessionID) {
		return NewError(CodeInvalidArgument, "invalid notification sessionId")
	}
	spec.PageSlotID = strings.TrimSpace(spec.PageSlotID)
	if spec.PageSlotID != "" && !manifestcheck.IsValidOpaqueRef(spec.PageSlotID) {
		return NewError(CodeInvalidArgument, "invalid notification pageSlotId")
	}
	spec.ActionID = strings.TrimSpace(spec.ActionID)
	if spec.ActionID != "" && !manifestcheck.IsValidOpaqueRef(spec.ActionID) {
		return NewError(CodeInvalidArgument, "invalid notification actionId")
	}
	if len(spec.Payload) > MaxNotificationPayloadBytes {
		return NewError(CodeInvalidArgument, "notification payload exceeds 8 KiB limit")
	}
	if len(spec.Payload) > 0 && !json.Valid(spec.Payload) {
		return NewError(CodeInvalidArgument, "notification payload must be valid JSON")
	}
	return nil
}

// NotificationUpsertRequest 描述创建或更新单条通知的请求载荷（ui.notifications/upsert）。
type NotificationUpsertRequest struct {
	Notification NotificationSpec `json:"notification"`
}

// NotificationUpsertResponse 描述写入通知后的确认载荷（ui.notifications/upsert）。
type NotificationUpsertResponse struct {
	Notification NotificationSpec `json:"notification"`
}

// NotificationRemoveRequest 描述删除单条通知的请求载荷（ui.notifications/remove）。
type NotificationRemoveRequest struct {
	ID string `json:"id"`
}

// NotificationRemoveResponse 描述删除单条通知后的确认载荷（ui.notifications/remove）。
type NotificationRemoveResponse struct {
	OK      bool `json:"ok"`
	Removed int  `json:"removed"`
}

// NotificationListRequest 描述列举当前插件全部通知的空请求载荷（ui.notifications/list）。
type NotificationListRequest struct{}

// NotificationListResponse 描述当前插件全部通知列表（ui.notifications/list）。
type NotificationListResponse struct {
	Notifications []NotificationSpec `json:"notifications"`
}

// NotificationClearRequest 描述清空当前插件全部通知的空请求载荷（ui.notifications/clear）。
type NotificationClearRequest struct{}

// NotificationClearResponse 描述清空当前插件全部通知后的确认载荷（ui.notifications/clear）。
type NotificationClearResponse struct {
	OK      bool `json:"ok"`
	Removed int  `json:"removed"`
}

// NotificationClickedPayload 是用户点击带 actionId 的插件通知时经 host.callback("notification.clicked") 回传给插件的载荷。
type NotificationClickedPayload struct {
	NotificationID string          `json:"notificationId"`
	ActionID       string          `json:"actionId,omitempty"`
	SessionID      string          `json:"sessionId,omitempty"`
	PageSlotID     string          `json:"pageSlotId,omitempty"`
	Payload        json.RawMessage `json:"payload,omitempty"`
}

// ActiveSessionContext 描述宿主当前激活窗口的会话、工作区项目、工作目录与当前模型引擎上下文（sessions.read/active）。
type ActiveSessionContext struct {
	SessionID string `json:"sessionId,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	CWD       string `json:"cwd,omitempty"`
	Model     string `json:"model,omitempty"`
	HarnessID string `json:"harnessId,omitempty"`
}

const (
	// MaxTelemetrySummaryBytes 限制单条遥测事件摘要文本的最大 UTF-8 字节长度。
	MaxTelemetrySummaryBytes = 4096
	// MaxTelemetryHookLayers 限制单条遥测钩子轨迹记录的最大拦截层数。
	MaxTelemetryHookLayers = 64
	// MaxTelemetryToolNames 限制单次模型请求元数据中工具名称列表的最大条目数。
	MaxTelemetryToolNames = 512
)

// TelemetrySource 标识一条运行遥测事件的来源类别（兼容默认引擎与外置引擎）。
type TelemetrySource string

// TelemetrySourceSystem 等常量枚举受控遥测流支持的全部 14 类事件来源（保留 context 历史投影来源，移除零引用 subagent）。
const (
	TelemetrySourceSystem     TelemetrySource = "system"
	TelemetrySourceContext    TelemetrySource = "context"
	TelemetrySourceUser       TelemetrySource = "user"
	TelemetrySourceThinking   TelemetrySource = "thinking"
	TelemetrySourceAssistant  TelemetrySource = "assistant"
	TelemetrySourceToolCall   TelemetrySource = "tool-call"
	TelemetrySourceToolResult TelemetrySource = "tool-result"
	TelemetrySourceCompaction TelemetrySource = "compaction"
	TelemetrySourceRequest    TelemetrySource = "request"
	TelemetrySourceRetry      TelemetrySource = "retry"
	TelemetrySourceLifecycle  TelemetrySource = "lifecycle"
	TelemetrySourceNotice     TelemetrySource = "notice"
	TelemetrySourceApproval   TelemetrySource = "approval"
	TelemetrySourceHook       TelemetrySource = "hook"
)

// ValidTelemetrySource 报告 s 是否为协议声明的合法遥测事件来源。
func ValidTelemetrySource(s TelemetrySource) bool {
	switch s {
	case TelemetrySourceSystem, TelemetrySourceContext, TelemetrySourceUser,
		TelemetrySourceThinking, TelemetrySourceAssistant,
		TelemetrySourceToolCall, TelemetrySourceToolResult,
		TelemetrySourceCompaction,
		TelemetrySourceRequest, TelemetrySourceRetry, TelemetrySourceLifecycle,
		TelemetrySourceNotice, TelemetrySourceApproval, TelemetrySourceHook:
		return true
	default:
		return false
	}
}

// TelemetryStatus 标识一条遥测事件的运行态或终态。
type TelemetryStatus string

// TelemetryStatusRunning 等常量枚举遥测事件支持的全部 5 种状态值。
const (
	TelemetryStatusRunning     TelemetryStatus = "running"
	TelemetryStatusDone        TelemetryStatus = "done"
	TelemetryStatusError       TelemetryStatus = "error"
	TelemetryStatusCancelled   TelemetryStatus = "cancelled"
	TelemetryStatusInterrupted TelemetryStatus = "interrupted"
)

// ValidTelemetryStatus 报告 s 是否为协议声明的合法遥测事件状态。
func ValidTelemetryStatus(s TelemetryStatus) bool {
	switch s {
	case TelemetryStatusRunning, TelemetryStatusDone, TelemetryStatusError,
		TelemetryStatusCancelled, TelemetryStatusInterrupted:
		return true
	default:
		return false
	}
}

// TelemetryUsage 记录单次模型请求或执行步骤的 Token 消耗与费用摘要。
type TelemetryUsage struct {
	Input      int     `json:"input,omitempty"`
	Output     int     `json:"output,omitempty"`
	CacheRead  int     `json:"cacheRead,omitempty"`
	CacheWrite int     `json:"cacheWrite,omitempty"`
	CostUSD    float64 `json:"costUsd,omitempty"`
}

// TelemetryHookPass 记录单层同步拦截器或钩子的执行结果摘要（仅记录是否修改布尔标记，不透传敏感正文）。
type TelemetryHookPass struct {
	Plugin        string `json:"plugin"`
	Order         int    `json:"order,omitempty"`
	Outcome       string `json:"outcome"`
	ChangedInput  bool   `json:"changedInput,omitempty"`
	ChangedOutput bool   `json:"changedOutput,omitempty"`
}

// TelemetryHookTrace 记录一次同步钩子管线的分层执行轨迹。
type TelemetryHookTrace struct {
	Hook   string              `json:"hook"`
	Layers []TelemetryHookPass `json:"layers,omitempty"`
	Inner  string              `json:"inner,omitempty"`
}

// TelemetryRequestMeta 记录单次模型请求的轻量结构元数据（不含原始大请求体，兼容默认引擎与外置引擎）。
type TelemetryRequestMeta struct {
	MessageCount int      `json:"messageCount,omitempty"`
	ToolCount    int      `json:"toolCount,omitempty"`
	ToolNames    []string `json:"toolNames,omitempty"`
	StopReason   string   `json:"stopReason,omitempty"`
}

// TelemetryEvent 描述宿主经 telemetry.event 广播的单条统一扁平脱敏遥测事件。
type TelemetryEvent struct {
	Seq        int64                 `json:"seq,omitempty"`
	RecordSeq  *int                  `json:"recordSeq,omitempty"`
	SessionID  string                `json:"sessionId"`
	EngineID   string                `json:"engineId,omitempty"`
	At         int64                 `json:"at"`
	Turn       int                   `json:"turn,omitempty"`
	Source     TelemetrySource       `json:"source"`
	Status     TelemetryStatus       `json:"status,omitempty"`
	Summary    string                `json:"summary"`
	Detail     string                `json:"detail,omitempty"`
	Input      string                `json:"input,omitempty"`
	Output     string                `json:"output,omitempty"`
	ToolName   string                `json:"toolName,omitempty"`
	CallID     string                `json:"callId,omitempty"`
	RequestID  string                `json:"requestId,omitempty"`
	Provider   string                `json:"provider,omitempty"`
	Model      string                `json:"model,omitempty"`
	StartedAt  int64                 `json:"startedAt,omitempty"`
	FinishedAt int64                 `json:"finishedAt,omitempty"`
	DurationMs int64                 `json:"durationMs,omitempty"`
	Usage      *TelemetryUsage       `json:"usage,omitempty"`
	HookTrace  *TelemetryHookTrace   `json:"hookTrace,omitempty"`
	Request    *TelemetryRequestMeta `json:"request,omitempty"`
}

// Validate 校验遥测事件必填标识、来源/状态枚举、时间戳安全区间与嵌套结构边界。
func (e TelemetryEvent) Validate() error {
	if !manifestcheck.IsSafeNonNegInt64(e.Seq, MaxSafeInt) {
		return NewError(CodeInvalidArgument, "telemetry event seq out of safe range")
	}
	if e.RecordSeq != nil && (*e.RecordSeq < 0 || int64(*e.RecordSeq) > MaxSafeInt) {
		return NewError(CodeInvalidArgument, "telemetry event recordSeq out of safe range")
	}
	if !manifestcheck.IsValidOpaqueRef(e.SessionID) {
		return NewError(CodeInvalidArgument, "telemetry event requires valid sessionId")
	}
	if e.EngineID != "" && !manifestcheck.IsValidOpaqueRef(e.EngineID) {
		return NewError(CodeInvalidArgument, "telemetry event has invalid engineId")
	}
	if e.At <= 0 || e.At > MaxSafeInt {
		return NewError(CodeInvalidArgument, "telemetry event requires positive at within safe integer range")
	}
	if e.Turn < 0 {
		return NewError(CodeInvalidArgument, "telemetry event turn must be non-negative")
	}
	if !ValidTelemetrySource(e.Source) {
		return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported telemetry source %q", e.Source))
	}
	if e.Status != "" && !ValidTelemetryStatus(e.Status) {
		return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported telemetry status %q", e.Status))
	}
	if err := validateTelemetryTexts(e); err != nil {
		return err
	}
	if err := validateTelemetryTiming(e); err != nil {
		return err
	}
	return validateTelemetryNested(e.Usage, e.HookTrace, e.Request)
}

func validateTelemetryTexts(e TelemetryEvent) error {
	if strings.TrimSpace(e.Summary) == "" || len(e.Summary) > MaxTelemetrySummaryBytes || !utf8.ValidString(e.Summary) {
		return NewError(CodeInvalidArgument, "telemetry event requires valid non-empty summary")
	}
	// Detail/Input/Output 可能承载终端输出或模型正文，因此仅校验 UTF-8 与载荷体积上限，不误杀换行或 ANSI 转义序列。
	for _, pair := range []struct {
		field string
		val   string
	}{
		{"detail", e.Detail},
		{"input", e.Input},
		{"output", e.Output},
	} {
		if len(pair.val) > MaxPayloadBytes || !utf8.ValidString(pair.val) {
			return NewError(CodeInvalidArgument, "telemetry event "+pair.field+" invalid or exceeds 256 KiB limit")
		}
	}
	if !manifestcheck.IsOptDisplayText(e.ToolName, 256) ||
		!manifestcheck.IsOptDisplayText(e.Provider, 256) ||
		!manifestcheck.IsOptDisplayText(e.Model, 256) {
		return NewError(CodeInvalidArgument, "telemetry event has invalid toolName, provider, or model")
	}
	if (e.CallID != "" && !manifestcheck.IsValidOpaqueRef(e.CallID)) ||
		(e.RequestID != "" && !manifestcheck.IsValidOpaqueRef(e.RequestID)) {
		return NewError(CodeInvalidArgument, "telemetry event has invalid callId or requestId")
	}
	return nil
}

func validateTelemetryTiming(e TelemetryEvent) error {
	if !manifestcheck.IsSafeNonNegInt64(e.StartedAt, MaxSafeInt) ||
		!manifestcheck.IsSafeNonNegInt64(e.FinishedAt, MaxSafeInt) ||
		!manifestcheck.IsSafeNonNegInt64(e.DurationMs, MaxSafeInt) {
		return NewError(CodeInvalidArgument, "telemetry event timing out of safe integer range")
	}
	if e.StartedAt > 0 && e.FinishedAt > 0 && e.FinishedAt < e.StartedAt {
		return NewError(CodeInvalidArgument, "telemetry event finishedAt precedes startedAt")
	}
	return nil
}

func validateTelemetryNested(usage *TelemetryUsage, ht *TelemetryHookTrace, req *TelemetryRequestMeta) error {
	if usage != nil {
		if usage.Input < 0 || usage.Output < 0 || usage.CacheRead < 0 || usage.CacheWrite < 0 {
			return NewError(CodeInvalidArgument, "telemetry usage token counts must be non-negative")
		}
		if !manifestcheck.IsFiniteNonNegFloat64(usage.CostUSD) {
			return NewError(CodeInvalidArgument, "telemetry usage costUsd must be finite and non-negative")
		}
	}
	if ht != nil {
		if !manifestcheck.IsValidDisplayText(ht.Hook, 1, 64) {
			return NewError(CodeInvalidArgument, "telemetry hookTrace requires valid hook")
		}
		if !manifestcheck.IsOptDisplayText(ht.Inner, 32) {
			return NewError(CodeInvalidArgument, "telemetry hookTrace has invalid inner")
		}
		if len(ht.Layers) > MaxTelemetryHookLayers {
			return NewError(CodeInvalidArgument, "telemetry hookTrace layers exceeds limit")
		}
		for _, layer := range ht.Layers {
			if !manifestcheck.IsValidDisplayText(layer.Plugin, 1, 128) ||
				!manifestcheck.IsValidDisplayText(layer.Outcome, 1, 32) {
				return NewError(CodeInvalidArgument, "telemetry hookTrace layer has invalid plugin or outcome")
			}
		}
	}
	if req != nil {
		if req.MessageCount < 0 || req.ToolCount < 0 {
			return NewError(CodeInvalidArgument, "telemetry request counts must be non-negative")
		}
		if len(req.ToolNames) > MaxTelemetryToolNames {
			return NewError(CodeInvalidArgument, "telemetry request toolNames exceeds limit")
		}
		for _, name := range req.ToolNames {
			if !manifestcheck.IsValidDisplayText(name, 1, 128) {
				return NewError(CodeInvalidArgument, "telemetry request contains invalid tool name")
			}
		}
		if !manifestcheck.IsOptDisplayText(req.StopReason, 64) {
			return NewError(CodeInvalidArgument, "telemetry request has invalid stopReason")
		}
	}
	return nil
}

// SessionTruncatedPayload 描述宿主通过 session.truncated 事件通知插件会话记录被截断回退的时间截断点（Unix 毫秒）。
type SessionTruncatedPayload struct {
	CutoffMs int64 `json:"cutoffMs"`
}

// Validate 校验会话截断载荷的截断时间戳落在合法非负安全整数区间。
func (p SessionTruncatedPayload) Validate() error {
	if !manifestcheck.IsSafeNonNegInt64(p.CutoffMs, MaxSafeInt) {
		return NewError(CodeInvalidArgument, "session.truncated cutoffMs out of safe range")
	}
	return nil
}

// DecodeTelemetryEvent 从 telemetry.event 钩子事件中解码并校验 TelemetryEvent 载荷。
// 若载荷内省略 sessionId，则自动回填自 ev.SessionID；若两者同时非空但不一致则返回 CodeInvalidArgument。
func DecodeTelemetryEvent(ev HookEvent) (TelemetryEvent, error) {
	if ev.Name != EventTelemetry {
		return TelemetryEvent{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q event, got %q", EventTelemetry, ev.Name))
	}
	if len(ev.Payload) == 0 || len(ev.Payload) > MaxPayloadBytes {
		return TelemetryEvent{}, NewError(CodeInvalidArgument, "telemetry.event requires non-empty payload within 256 KiB")
	}
	var out TelemetryEvent
	if err := json.Unmarshal(ev.Payload, &out); err != nil {
		return TelemetryEvent{}, NewError(CodeInvalidArgument, "invalid telemetry.event payload: "+err.Error())
	}
	if out.SessionID == "" {
		out.SessionID = ev.SessionID
	} else if ev.SessionID != "" && out.SessionID != ev.SessionID {
		return TelemetryEvent{}, NewError(CodeInvalidArgument, "telemetry.event payload sessionId mismatches hook event sessionId")
	}
	if err := out.Validate(); err != nil {
		return TelemetryEvent{}, err
	}
	return out, nil
}

// DecodeSessionTruncatedPayload 从 session.truncated 钩子事件中解码并校验 SessionTruncatedPayload 载荷。
func DecodeSessionTruncatedPayload(ev HookEvent) (SessionTruncatedPayload, error) {
	if ev.Name != EventSessionTruncated {
		return SessionTruncatedPayload{}, NewError(CodeInvalidArgument, fmt.Sprintf("expected %q event, got %q", EventSessionTruncated, ev.Name))
	}
	if len(ev.Payload) == 0 || len(ev.Payload) > MaxPayloadBytes {
		return SessionTruncatedPayload{}, NewError(CodeInvalidArgument, "session.truncated requires non-empty payload within 256 KiB")
	}
	root, err := strictjson.Parse(ev.Payload, MaxJSONDepth)
	if err != nil || root.Kind != strictjson.KindObject {
		return SessionTruncatedPayload{}, NewError(CodeInvalidArgument, "invalid session.truncated payload")
	}
	cn := root.Get("cutoffMs")
	if cn == nil {
		return SessionTruncatedPayload{}, NewError(CodeInvalidArgument, "session.truncated payload requires cutoffMs")
	}
	cutoff, err := cn.AsInt64()
	if err != nil {
		return SessionTruncatedPayload{}, NewError(CodeInvalidArgument, "session.truncated cutoffMs must be integer")
	}
	out := SessionTruncatedPayload{CutoffMs: cutoff}
	if err := out.Validate(); err != nil {
		return SessionTruncatedPayload{}, err
	}
	return out, nil
}
