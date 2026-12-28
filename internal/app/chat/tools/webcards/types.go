// types.go 定义对话流交互网页预览卡片的输入规格 CardSpec、快照与旋钮纯值模型、快照 ID 校验及窄 Host 契约。
package webcards

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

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

// TweakControlType、TweakOption、TweakControl、TweakGroup 与 TweakSchema 复用 tweakbar 共享契约。
type (
	TweakControlType = tweakbar.ControlKind
	TweakOption      = tweakbar.Option
	TweakControl     = tweakbar.Control
	TweakGroup       = tweakbar.Group
	TweakSchema      = tweakbar.Schema
)

// Snapshot 描述宿主提供的交互网页预览快照实时状态。
type Snapshot struct {
	ID          string
	SessionID   string
	Title       string
	SourceKind  string
	Height      int
	Checked     bool
	CheckedOK   bool
	Published   bool
	InPanel     bool
	ReadOnly    bool
	Tweak       *TweakSchema
	TweakValues map[string]any
	TweakDirty  bool
}

// CardDetails 对应 preview 工具写入 ToolResult.Details 的交互预览元数据。
type CardDetails struct {
	SnapshotID    string   `json:"snapshotId"`
	Title         string   `json:"title"`
	SourceKind    string   `json:"sourceKind,omitempty"`
	Height        int      `json:"height"`
	Check         bool     `json:"check,omitempty"`
	CheckedOK     bool     `json:"checkedOk"`
	Published     bool     `json:"published"`
	Exceptions    []string `json:"exceptions,omitempty"`
	ConsoleErrors []string `json:"consoleErrors,omitempty"`
	ScreenshotRef string   `json:"screenshotRef,omitempty"`
}

// CardSpec 封装单张对话流交互网页工具卡的渲染输入（纯值与响应式只读读口，零插件表面类型）。
type CardSpec struct {
	PaneID     string
	SessionID  string
	CallID     string
	WindowID   string
	Popout     bool
	MountSeq   uint64
	Width      ui.Reader[float32]
	Height     ui.Reader[float32]
	Shown      ui.Reader[bool]
	ToolName   string
	Summary    string
	Result     string
	Partial    string
	Pending    bool
	Done       bool
	IsError    bool
	Input      json.RawMessage
	DetailsRaw json.RawMessage
	Details    CardDetails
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

// ParseCardDetails 从 ToolResult.Details JSON 解码交互网页预览元数据。
func ParseCardDetails(raw json.RawMessage) CardDetails {
	var det CardDetails
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return det
	}
	_ = json.Unmarshal(trimmed, &det)
	return det
}

func resolveCardDetails(spec CardSpec) CardDetails {
	det := spec.Details
	if det.SnapshotID == "" && det.Title == "" && !det.Check && !det.Published && len(spec.DetailsRaw) > 0 {
		det = ParseCardDetails(spec.DetailsRaw)
	}
	det.SnapshotID = strings.TrimSpace(det.SnapshotID)
	det.Title = strings.TrimSpace(det.Title)
	return det
}
