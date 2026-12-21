// appearance.go 定义宿主运行期外观读写能力（appearance.read / appearance.write）、
// 通用顶栏通知中心能力（ui.notifications）与活动会话上下文（sessions.read/active）的强类型载荷契约。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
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

// NotificationClickedPayload 是用户点击带 actionId 的插件通知时经 notification.clicked 回传给插件的载荷。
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
