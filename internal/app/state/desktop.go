// desktop.go 定义全局浮层、看图器、自动更新器及多窗口同步共享状态模型。
package state

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	envreg "plume/internal/app/state/environment/registry"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
)

// overlayUIState 封装模型菜单、Cmd+K、通知、上下文、思考档位、确认弹窗、灯箱与待审批工具队列。
type OverlayUIState struct {
	ModelsGen                          uint64
	ModelCache                         ModelMenuCache
	ModelMenuOpen                      bool
	ModelBtnHandle                     ui.Element
	ModelSelectHandle                  ui.Element
	ModelMenuCollapsed                 map[string]bool
	ModelMenuQuery, ModelMenuPrevQuery string
	ModelMenuPick                      ModelRailPick
	ModelMenuActive                    int
	ModelMenuKeyed, ModelMenuPtrInit   bool
	ModelMenuLastPtr                   ui.Point
	ModelMenuScroll                    *ui.ScrollState
	ModelSearchHandle                  ui.Element

	CmdKOpen                 bool
	CmdKQuery, CmdKPrevQuery string
	CmdKActive               int
	CmdKInputHandle          ui.Element
	CmdKScroll               *ui.ScrollState
	NotifyMenuOpen           bool
	NotifyClosedAt           time.Time
	NotifyBtnHandle          ui.Element
	ContextMenuOpen          bool
	ContextBtnHandle         ui.Element
	ThinkingMenuOpen         bool
	ThinkingHelpOpen         bool
	ThinkingSliderVal        float64
	ThinkingBtnHandle        ui.Element
	RevertConfirm            *RevertConfirmState
	RetryConfirm             bool
	Lightbox                 *ImageLightboxState
	TerminalCloseConfirm     *TerminalCloseConfirmState
	TerminalRename           *TerminalRenameState
	StoragePurgeConfirm      *StoragePurgeConfirmState
	ArchivedBatchDeleteIDs   []string
	FileDeleteConfirm        *FileDeleteConfirmState
	FileConflictConfirm      *FileConflictConfirmState
	FileCandidatesMenu       *FileCandidatesMenuState
	ModelSwitchConfirm       *ModelSwitchConfirmState
	ForkingSession           bool
	LastWinW                 float32
	ComposerFocusedLast      bool
	ShiftHeld                bool
	ToastCounts              map[string]int
	ToastCountGen            map[string]int

	Approvals           []*PendingApproval
	CollapsedApprovalID string
	PermMenuOpen        bool
	PermBtnHandle       ui.Element
	FullAccessConfirm   bool
	EnvCard             envview.State

	// 多窗格锚定弹层、确认弹窗目标归属与当前渲染窗格栈（双分屏/子窗格防串台）。
	AnchorPaneID         string
	AnchorPaneRef        *ChatPane
	TargetPaneID         string
	TargetSessionID      string
	RenderPane           *ChatPane
	ActivePluginRailPage string
	OnboardingOpen       bool

	// 独立弹出窗聚焦原子态，供后台协程/跨线程无锁查询 HasFocusedPopoutAtomic（零 sync.Mutex）。
	focusedPopouts   sync.Map
	focusedPopoutCnt atomic.Int32
}

// LightboxImage 是全屏看图器中的一张图片（Root 为 workspace 根目录，Data 为可选内联 base64，FromBubble 标明来源）。
type LightboxImage struct {
	Title, Path, Root, Data string
	FromBubble              bool
	OriginRect              ui.Rect
	OriginRadius            float32
	OnAttach                func(rawPNG []byte)
}

type ImageLightboxState struct {
	PaneID                  string
	Images                  []LightboxImage
	Index                   int
	Scale, OffsetX, OffsetY float32
	CopiedUntil             time.Time
}

type UpdateStatus uint8

const (
	UpdateIdle UpdateStatus = iota
	UpdateChecking
	UpdateUpToDate
	UpdateAvailable
	UpdateDownloading
	UpdatePaused
	UpdateReady
	UpdateUnsupported
	UpdateError
)

type UpdateRelease interface {
	Version() string
	Notes() string
	Install(ctx context.Context, progress func(downloaded, total int64)) error
}

type AppUpdater interface {
	Enabled() bool
	Check(ctx context.Context) (UpdateRelease, error)
	Relaunch()
}

type UpdateState struct {
	Status      UpdateStatus
	Version     string
	Notes       string
	ErrText     string
	Downloaded  int64
	Total       int64
	CheckedAt   time.Time
	Release     UpdateRelease
	Cancel      context.CancelFunc
	Paused      bool
	OpGen       uint64
	DialogOpen  bool
	NotesScroll *ui.ScrollState
}

// popoutWindow 抽象独立窗口句柄，生产环境由 *mygo.Window 实现，测试中可注入轻量替身。
type PopoutWindow interface {
	Focus()
	IsFocused() bool
	Close()
	SetAlwaysOnTop(bool)
	Update(fn func())
	Bounds() mygo.Rectangle
	OnClose(fn func(e *mygo.CloseEvent)) func()
	OnClosed(fn func()) func()
}

type PopoutWindowFactory func(opts mygo.WindowOptions) PopoutWindow

// SessionPanelState 在内存中保留每个会话的常驻面板（终端/文件树/预览/Git），切会话或分屏切焦时不重建，
// 右侧单面板在切焦时直接按当前聚焦会话恢复其展开态、宽度、堆叠比例与标签页列表。
type SessionPanelState struct {
	Open, Maximized                bool
	Width, VerticalShare           float32
	Tabs                           []*PanelTab
	ActiveTabID                    int
	VertDragActive                 bool
	VertDragStartH, VertDragDeltaY float32
}

// SessionPopoutWindow 表示通过「在新窗口中打开」弹出的独立会话窗口。
type SessionPopoutWindow struct {
	SessionID                      string
	Win                            PopoutWindow
	UICtx                          *ui.Context
	AlwaysOnTop                    bool
	Viewport                       TranscriptViewport
	EnvCard                        envview.State
	EnvRuntime                     envreg.RuntimeState
	Pane                           *ChatPane
	InputDirty, Expanding, Closing bool
	PendingToasts                  []ui.Toast
}

// panelPopoutWindow 表示从主窗口面板区弹出的独立面板窗口（如终端、文件预览、Git）。
type PanelPopoutWindow struct {
	Id               int
	OwnerSessionID   string
	Tab              *PanelTab
	Win              PopoutWindow
	AlwaysOnTop      bool
	Docking, Closing bool
	PendingToasts    []ui.Toast
}

// 透明转导出 state/prefs 偏好模型与辅助入口，确保各垂直包统一通过 state 引用。
type (
	Preferences         = stateprefs.Preferences
	ChatBackgroundPrefs = stateprefs.ChatBackgroundPrefs
	SavedPanelTab       = stateprefs.SavedPanelTab
	SavedPanelState     = stateprefs.SavedPanelState
	AccentPreset        = stateprefs.AccentPreset
)

const (
	DefaultLightBgHex, DefaultLightFgHex = stateprefs.DefaultLightBgHex, stateprefs.DefaultLightFgHex
	DefaultDarkBgHex, DefaultDarkFgHex   = stateprefs.DefaultDarkBgHex, stateprefs.DefaultDarkFgHex
	MaxFontStackLen                      = stateprefs.MaxFontStackLen
	SidebarTopNavHome                    = stateprefs.SidebarTopNavHome
	SidebarShortcutExtensions            = stateprefs.SidebarShortcutExtensions
	SidebarShortcutScheduled             = stateprefs.SidebarShortcutScheduled
	SidebarShortcutGallery               = stateprefs.SidebarShortcutGallery
	SidebarNavSlotTopBar                 = stateprefs.SidebarNavSlotTopBar
	SidebarNavSlotShortcutList           = stateprefs.SidebarNavSlotShortcutList
	SidebarTopNavMaxVisible              = stateprefs.SidebarTopNavMaxVisible
	SidebarShortcutMaxVisible            = stateprefs.SidebarShortcutMaxVisible

	// 跨垂直大域共享的媒体缩略图尺寸与虚拟供应商标识常量。
	MediaThumbLargeMax, MediaThumbCardMax, MediaThumbSmallMax = 800, 256, 128
	MagpieVirtualProviderID                                   = "magpie"
)

var (
	AccentPresets, IntPtr, BoolPtr = stateprefs.AccentPresets, stateprefs.IntPtr, stateprefs.BoolPtr
	DefaultPreferences             = stateprefs.DefaultPreferences
	NormalizeSidebarWidth          = stateprefs.NormalizeSidebarWidth
	NormalizePanelWidth            = stateprefs.NormalizePanelWidth
	PreferencesPath                = stateprefs.PreferencesPath
	LoadPreferences                = stateprefs.LoadPreferences
	WritePreferences               = stateprefs.WritePreferences
	SanitizeFontStack              = stateprefs.SanitizeFontStack
	WithHanFallback                = stateprefs.WithHanFallback
	SplitFontStack                 = stateprefs.SplitFontStack
	UnquoteFontName                = stateprefs.UnquoteFontName
)

// IsCompactWindow 报告主窗口当前是否处于窄屏紧凑形态（< 760px，与 Electron layoutMode=="compact" 对齐）。
func (a *App) IsCompactWindow() bool {
	return a != nil && a.Overlays.LastWinW > 0 && a.Overlays.LastWinW < kit.CompactWindowWidth
}

// SetConfirmTarget 记录当前确认弹窗的目标窗格与目标会话，避免双分屏确认动作误落到另一屏。
func (a *App) SetConfirmTarget(paneID, sessionID string) {
	if a != nil {
		a.Overlays.TargetPaneID, a.Overlays.TargetSessionID = paneID, sessionID
	}
}

// ClearConfirmTarget 清空当前确认弹窗的目标窗格与会话归属。
func (a *App) ClearConfirmTarget() {
	if a != nil {
		a.Overlays.TargetPaneID, a.Overlays.TargetSessionID = "", ""
	}
}

// VisiblePanes 返回主窗口当前所有可见聊天窗格（单屏 1 个，双分屏 2 个）。
func (a *App) VisiblePanes() []*ChatPane {
	if a == nil {
		return nil
	}
	m := a.EnsurePanes()
	if m == nil {
		return nil
	}
	var out []*ChatPane
	if m.Primary != nil {
		out = append(out, m.Primary)
	}
	if m.Secondary != nil {
		out = append(out, m.Secondary)
	}
	return out
}

// PaneAtPoint 返回包含窗口坐标 (x, y) 的可见聊天窗格；未命中时返回 nil。
func (a *App) PaneAtPoint(x, y float32) *ChatPane {
	for _, cp := range a.VisiblePanes() {
		r := cp.PaneRect
		if r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return cp
		}
	}
	return nil
}

// IsLegacyPrimaryPane 报告目标窗格是否为单屏主窗格（兼容既有直接读写 App 顶层输入框与句柄的路径）。
func (a *App) IsLegacyPrimaryPane(cp *ChatPane) bool {
	if a == nil || cp == nil || cp.IsChild() || a.Composer.Panes.IsSplit() {
		return false
	}
	return a.Composer.Panes.Primary != nil && cp == a.Composer.Panes.Primary
}

// IsActivePane 报告目标窗格当前是否为获得焦点的主舞台窗格（双分屏快捷键与横幅门控）。
func (a *App) IsActivePane(cp *ChatPane) bool {
	if a == nil || cp == nil {
		return true
	}
	if cp.IsChild() || cp.IsPopout() {
		return false
	}
	if !a.Composer.Panes.IsSplit() {
		return a.Composer.Panes.Primary == nil || cp == a.Composer.Panes.Primary || cp.ID == a.Composer.Panes.ActiveID
	}
	active := a.Composer.Panes.Active()
	return active != nil && (cp == active || cp.ID == active.ID)
}

// SetAnchorPane 记录打开当前锚定弹层的来源窗格（同时支持主/副分屏与独立子窗格）。
func (a *App) SetAnchorPane(cp *ChatPane) {
	if a == nil {
		return
	}
	if cp == nil {
		a.Overlays.AnchorPaneID, a.Overlays.AnchorPaneRef = "", nil
		return
	}
	a.Overlays.AnchorPaneID, a.Overlays.AnchorPaneRef = cp.ID, cp
}

// ClearAnchorPane 清空当前锚定弹层的来源窗格记录。
func (a *App) ClearAnchorPane() {
	if a != nil {
		a.Overlays.AnchorPaneID, a.Overlays.AnchorPaneRef = "", nil
	}
}

// AnchorPane 返回当前锚定弹层对应的来源窗格；未显式记录或已关闭时回落当前激活窗格。
func AnchorPane(a *App) *ChatPane {
	if a == nil {
		return nil
	}
	if a.Overlays.AnchorPaneID != "" {
		if cp := a.Composer.Panes.PaneByID(a.Overlays.AnchorPaneID); cp != nil {
			return cp
		}
		if a.Overlays.AnchorPaneRef != nil && a.Overlays.AnchorPaneRef.ID == a.Overlays.AnchorPaneID {
			return a.Overlays.AnchorPaneRef
		}
	}
	return a.ActivePane()
}

// AnchorPaneHandle 返回当前锚定弹层所在窗格的列容器元素；单屏或尚未绑定时自动等价 a.ChatPaneHandle。
func AnchorPaneHandle(a *App) ui.Element {
	if a == nil {
		return ui.Element{}
	}
	if a.Overlays.AnchorPaneID != "" || a.Composer.Panes.IsSplit() {
		if cp := AnchorPane(a); cp != nil && cp.PaneHandle != (ui.Element{}) {
			return cp.PaneHandle
		}
	}
	return a.ChatPaneHandle
}

// AnchorButtonHandle 返回当前锚定弹层来源窗格上的触发按钮元素，未绑定时平滑回落全局元素。
func AnchorButtonHandle(a *App, pick func(*ChatPane) ui.Element, fallback ui.Element) ui.Element {
	if a != nil && pick != nil {
		if cp := AnchorPane(a); cp != nil && (a.Composer.Panes.IsSplit() || cp.IsChild() || cp.IsPopout() || a.Overlays.AnchorPaneID != "") {
			if h := pick(cp); h != (ui.Element{}) {
				return h
			}
		}
	}
	return fallback
}

// AnchorSessionID 返回当前锚定弹层所属窗格的会话 ID；无目标窗格时回落 ActiveSessionID。
func AnchorSessionID(a *App) string {
	if a == nil {
		return ""
	}
	if cp := AnchorPane(a); cp != nil {
		return cp.SessionID
	}
	return a.ActiveSessionID()
}

// SetPopoutWindowFocused 幂等同步独立弹出窗的聚焦集合与原子计数，供跨线程无锁读取（零 Mutex）。
func (a *App) SetPopoutWindowFocused(key any, focused bool) {
	if a == nil || key == nil {
		return
	}
	if focused {
		if _, loaded := a.Overlays.focusedPopouts.LoadOrStore(key, struct{}{}); !loaded {
			a.Overlays.focusedPopoutCnt.Add(1)
		}
		return
	}
	if _, loaded := a.Overlays.focusedPopouts.LoadAndDelete(key); loaded {
		a.Overlays.focusedPopoutCnt.Add(-1)
	}
}

// HasFocusedPopoutAtomic 线程安全报告当前是否存在任意聚焦中的独立弹出窗（绝不访问 SessionWindows/PanelWindows）。
func (a *App) HasFocusedPopoutAtomic() bool {
	return a != nil && a.Overlays.focusedPopoutCnt.Load() > 0
}
