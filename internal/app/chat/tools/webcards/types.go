// types.go 定义对话流交互网页预览卡片的输入规格 CardSpec、快照与旋钮别名、快照 ID 校验及窄 Host 契约。
package webcards

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/tweakbar"
)

const (
	// TweakSlider 等常量复用 tweakbar 的 6 类参数控件枚举。
	TweakSlider = tweakbar.ControlSlider
	TweakNumber = tweakbar.ControlNumber
	TweakToggle = tweakbar.ControlToggle
	TweakSelect = tweakbar.ControlSelect
	TweakColor  = tweakbar.ControlColor
	TweakText   = tweakbar.ControlText

	maxSnapshotIDLen = 64
)

// Snapshot、CardDetails 与 Tweak* 类型别名复用 tweakbar 共享契约（单一事实源）。
type (
	Snapshot         = tweakbar.PreviewSnapshot
	CardDetails      = tweakbar.CardDetails
	TweakControlType = tweakbar.ControlKind
	TweakOption      = tweakbar.Option
	TweakControl     = tweakbar.Control
	TweakGroup       = tweakbar.Group
	TweakSchema      = tweakbar.Schema
)

// CardSpec 封装单张对话流交互网页工具卡的渲染输入：直接嵌入 stateplugins.ToolCardReq，
// 并支持按需注入响应式宽度、高度与显隐读口。
type CardSpec struct {
	stateplugins.ToolCardReq
	WidthReader  ui.Reader[float32]
	HeightReader ui.Reader[float32]
	Shown        ui.Reader[bool]
}

// MountInfo 描述对话流卡片的挂载窗口、显隐、焦点与尺寸。
type MountInfo struct {
	SurfaceKey string
	SessionID  string
	SnapshotID string
	WindowID   string
	Popout     bool
	Visible    bool
	Focused    bool
	Width      int
	Height     int
}

// Host 定义对话流预览工具卡向宿主申请的最小强类型依赖契约（主线程调用，零 RPC、零互斥锁）。
type Host struct {
	GetSnapshot      func(sessionID, snapshotID string) (Snapshot, bool)
	WatchLocal       func(c *ui.Context, fn func()) func()
	BuildViewport    func(snapshotID string)
	WebViewAvailable func() bool
	Focused          func() bool
	Poster           func(snapshotID string) *ui.Bitmap
	MarkGesture      func(snapshotID string)

	SyncMount        func(info MountInfo) (reloadNeeded bool, err error)
	ActivateInChat   func(sessionID, snapshotID string) error
	DeactivateInChat func(sessionID, snapshotID string) error
	MoveToPanel      func(sessionID, snapshotID string) error
	FocusPanel       func(sessionID, snapshotID string) error
	ReturnToChat     func(sessionID, snapshotID string) error
	CopyFullPage     func(sessionID, snapshotID string) error

	ApplyTweaks func(sessionID, snapshotID string, values map[string]any) error
	ResetTweaks func(sessionID, snapshotID string, defaults map[string]any) error
	SendTweaks  func(sessionID, snapshotID string, values map[string]any) error
	NotifyToast func(level, title, body string)
}

// IsValidSnapshotID 校验预览快照 ID 仅由小写字母、数字和连字符构成且长度在 1..64 内。
func IsValidSnapshotID(id string) bool {
	if len(id) == 0 || len(id) > maxSnapshotIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
			return false
		}
	}
	return true
}

func resolveCardDetails(raw json.RawMessage) CardDetails {
	det := tweakbar.ParseCardDetails(raw)
	det.SnapshotID = strings.TrimSpace(det.SnapshotID)
	det.Title = strings.TrimSpace(det.Title)
	return det
}
