// types.go 定义原生交互网页预览面板的常量、纯值快照与旋钮模型、TabState 私有运行态及窄 Host 契约。
package webpreview

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/tweakbar"
	statewf "plume/internal/app/state/workflow"
)

const (
	// PluginID 是交互网页预览原生内置模块在目录与偏好开关中的稳定标识。
	PluginID = "plume.preview"
	// PanelKind 标识右侧多标签面板中的交互网页预览叶子类型（与文件预览 preview 严格区分）。
	PanelKind = "web-preview"

	// TweakSlider 等常量复用 tweakbar 的 6 类参数控件枚举。
	TweakSlider = tweakbar.ControlSlider
	TweakNumber = tweakbar.ControlNumber
	TweakToggle = tweakbar.ControlToggle
	TweakSelect = tweakbar.ControlSelect
	TweakColor  = tweakbar.ControlColor
	TweakText   = tweakbar.ControlText
)

// TweakControlType、TweakOption、TweakControl、TweakGroup 与 TweakSchema 复用 tweakbar 共享契约。
type (
	TweakControlType = tweakbar.ControlKind
	TweakOption      = tweakbar.Option
	TweakControl     = tweakbar.Control
	TweakGroup       = tweakbar.Group
	TweakSchema      = tweakbar.Schema
)

// Snapshot 描述单个交互网页预览快照的只读视图数据（纯值模型，零外部插件协议依赖）。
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

// MountInfo 描述交互网页预览面板当前的窗口挂载、显隐、焦点与尺寸信息。
type MountInfo struct {
	TabID      int
	SessionID  string
	SnapshotID string
	WindowID   string
	Popout     bool
	Visible    bool
	Focused    bool
	Width      int
	Height     int
}

// TabState 持有单个交互网页预览标签的私有主线程运行态（零互斥锁，严禁持有 ui.Memo）。
type TabState struct {
	ID                 int
	Owner              statewf.PanelOwnerKey
	ActiveSnapshotID   string
	Title              string
	ReturnedSnapshotID string
	ReturnedToChat     bool
	TweakOpen          bool
	Visible            bool
	MountSeq           uint64
}

// Host 定义交互网页预览叶子面板向宿主申请的最小强类型依赖契约，并私有托管按 tabID 索引的运行态表（主线程独占、零锁）。
type Host struct {
	ListSnapshots    func(sessionID string) []Snapshot
	ActiveSnapshotID func(sessionID string) string
	WatchLocal       func(c *ui.Context, fn func()) func()

	BuildViewport    func(snapshotID string)
	WebViewAvailable func() bool
	HasLiveHandle    func(snapshotID string) bool
	Focused          func() bool
	Poster           func(snapshotID string) *ui.Bitmap
	MarkGesture      func(snapshotID string)

	SyncMount       func(info MountInfo) (reloadNeeded bool, err error)
	ActivateInPanel func(sessionID, snapshotID string) error
	SelectSnapshot  func(sessionID, snapshotID string) error
	Reload          func(sessionID, snapshotID string) error
	ReturnToChat    func(sessionID, snapshotID string) error
	CloseSnapshot   func(sessionID, snapshotID string) error
	CopyFullPage    func(sessionID, snapshotID string) error

	ApplyTweaks func(sessionID, snapshotID string, values map[string]any) error
	ResetTweaks func(sessionID, snapshotID string, defaults map[string]any) error
	SendTweaks  func(sessionID, snapshotID string, values map[string]any) error

	OnPersistNeeded func(tabID int)
	NotifyToast     func(level, title, body string)

	tabs           map[int]*TabState
	nextLocalTabID int
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (h *Host) ensureTabs() {
	if h.tabs == nil {
		h.tabs = map[int]*TabState{}
	}
}

func (h *Host) tab(tabID int) *TabState {
	if h == nil || tabID <= 0 || h.tabs == nil {
		return nil
	}
	return h.tabs[tabID]
}

func (h *Host) ensureTab(ref statewf.PanelTabRef) *TabState {
	h.ensureTabs()
	if st := h.tabs[ref.ID]; st != nil {
		if ref.ID > h.nextLocalTabID {
			h.nextLocalTabID = ref.ID
		}
		if owner := ref.Owner.Normalized(); owner != (statewf.PanelOwnerKey{}) {
			st.Owner = owner
		}
		return st
	}
	if ref.ID > h.nextLocalTabID {
		h.nextLocalTabID = ref.ID
	}
	st := &TabState{
		ID:       ref.ID,
		Owner:    ref.Owner.Normalized(),
		Visible:  true,
		MountSeq: 1,
	}
	h.tabs[ref.ID] = st
	return st
}

func (h *Host) notifyPersist(tabID int) {
	if h != nil && h.OnPersistNeeded != nil && tabID > 0 {
		h.OnPersistNeeded(tabID)
	}
}

func (h *Host) notifyToast(level, title, body string) {
	if h != nil && h.NotifyToast != nil && strings.TrimSpace(title) != "" {
		h.NotifyToast(level, title, body)
	}
}

func isPopoutWindow(windowID string) bool {
	win := strings.TrimSpace(windowID)
	return win != "" && win != "main"
}
