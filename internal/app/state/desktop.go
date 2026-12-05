// desktop.go 定义全局浮层、看图器、自动更新器及多窗口同步共享状态模型。
package state

import (
	"container/list"
	"context"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/commands"
	"plume/internal/ui/engines/richinput"
	"time"
)

// overlayUIState 封装模型菜单、Cmd+K、通知、上下文、思考档位、确认弹窗、灯箱与待审批工具队列。
type OverlayUIState struct {
	ModelsGen          uint64
	ModelCache         ModelMenuCache
	ModelMenuOpen      bool
	ModelBtnHandle     ui.Handle
	ModelSelectHandle  ui.Handle
	ModelMenuCollapsed map[string]bool
	ModelMenuQuery     string
	ModelMenuPrevQuery string
	ModelMenuPick      ModelRailPick
	ModelMenuActive    int
	ModelMenuKeyed     bool
	ModelMenuPtrInit   bool
	ModelMenuLastPtr   ui.Point
	ModelMenuScroll    ui.ScrollState
	ModelSearchHandle  ui.Handle

	CmdKOpen               bool
	CmdKQuery              string
	CmdKPrevQuery          string
	CmdKActive             int
	CmdKInputHandle        ui.Handle
	CmdKScroll             ui.ScrollState
	NotifyMenuOpen         bool
	NotifyBtnHandle        ui.Handle
	ContextMenuOpen        bool
	ContextBtnHandle       ui.Handle
	ThinkingMenuOpen       bool
	ThinkingHelpOpen       bool
	ThinkingSliderVal      float64
	ThinkingBtnHandle      ui.Handle
	RevertConfirm          *RevertConfirmState
	RetryConfirm           bool
	Lightbox               *ImageLightboxState
	TerminalCloseConfirm   *TerminalCloseConfirmState
	TerminalRename         *TerminalRenameState
	StoragePurgeConfirm    *StoragePurgeConfirmState
	ArchivedBatchDeleteIDs []string
	FileDeleteConfirm      *FileDeleteConfirmState
	FileConflictConfirm    *FileConflictConfirmState
	FileCandidatesMenu     *FileCandidatesMenuState
	ModelSwitchConfirm     *ModelSwitchConfirmState
	ForkingSession         bool
	LastWinW               float32
	ComposerFocusedLast    bool
	ShiftHeld              bool
	ToastCounts            map[string]int
	ToastCountGen          map[string]int

	Approvals           []*PendingApproval
	CollapsedApprovalID string
	PermMenuOpen        bool
	PermBtnHandle       ui.Handle
	FullAccessConfirm   bool
	EnvCard             envview.State
}

// lightboxImage 是全屏看图器中的一张图片。
type LightboxImage struct {
	Title string
	Path  string
	// Markdown 图片非空时保存 workspace 根目录，每次读取前重新校验。
	Root string
	// Data 为可选的 base64 内联图片数据（如仅携带 Data 的工具结果图片）。
	Data string
}

type ImageLightboxState struct {
	Images      []LightboxImage
	Index       int
	Scale       float32
	OffsetX     float32
	OffsetY     float32
	CopiedUntil time.Time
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
	Status     UpdateStatus
	Version    string
	Notes      string
	ErrText    string
	Downloaded int64
	Total      int64
	CheckedAt  time.Time
	Release    UpdateRelease
	Cancel     context.CancelFunc
	Paused     bool
	OpGen      uint64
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

// sessionPanelState 在内存中保留每个会话的常驻面板（终端/文件树/预览/Git），切会话不重建。
type SessionPanelState struct {
	Open        bool
	Maximized   bool
	Width       float32
	Tabs        []*PanelTab
	ActiveTabID int
}

// SessionWindowArgHintCache 缓存独立会话窗口的斜杠命令参数提示扫描快照。
type SessionWindowArgHintCache struct {
	Key     string
	At      time.Time
	Loading bool
	Cmds    []commands.DiskCommand
}

// sessionPopoutWindow 表示通过「在新窗口中打开」弹出的独立会话窗口。
type SessionPopoutWindow struct {
	SessionID            string
	Win                  PopoutWindow
	AlwaysOnTop          bool
	ListState            ui.ListState
	ScrollState          ui.ScrollState
	Input                string
	ComposerField        richinput.State
	InputHandle          ui.Handle
	ComposerHandle       ui.Handle
	PendingFocus         bool
	PendingDraft         string
	PendingDraftSet      bool
	PendingDraftFromMain bool
	InputDirty           bool
	Expanding            bool
	ArgHint              SessionWindowArgHintCache
	Closing              bool
	PendingToasts        []ui.Toast
}

// panelPopoutWindow 表示从主窗口面板区弹出的独立面板窗口（如终端、文件预览、Git）。
type PanelPopoutWindow struct {
	Id             int
	OwnerSessionID string
	Tab            *PanelTab
	Win            PopoutWindow
	AlwaysOnTop    bool
	Docking        bool
	Closing        bool
	PendingToasts  []ui.Toast
}

type MediaBitmapEntry struct {
	Key string
	Bmp *ui.Bitmap
}

// mediaBitmapCache 以固定容量 LRU 缓存已解码的会话图片，并记录异步加载中与失败项。
type MediaBitmapCache struct {
	Order   *list.List
	Entries map[string]*list.Element
	Loading map[string]bool
	Failed  map[string]bool
}

func (c *MediaBitmapCache) Init() {
	if c.Order == nil {
		c.Order = list.New()
	}
	if c.Entries == nil {
		c.Entries = map[string]*list.Element{}
	}
	if c.Loading == nil {
		c.Loading = map[string]bool{}
	}
	if c.Failed == nil {
		c.Failed = map[string]bool{}
	}
}

func (c *MediaBitmapCache) Get(key string) (*ui.Bitmap, bool) {
	if c.Entries == nil {
		return nil, false
	}
	el, ok := c.Entries[key]
	if !ok {
		return nil, false
	}
	c.Order.MoveToFront(el)
	return el.Value.(*MediaBitmapEntry).Bmp, true
}

func (c *MediaBitmapCache) Put(key string, bmp *ui.Bitmap, limit int) {
	c.Init()
	delete(c.Loading, key)
	delete(c.Failed, key)
	if el, ok := c.Entries[key]; ok {
		el.Value.(*MediaBitmapEntry).Bmp = bmp
		c.Order.MoveToFront(el)
		return
	}
	el := c.Order.PushFront(&MediaBitmapEntry{Key: key, Bmp: bmp})
	c.Entries[key] = el
	for limit > 0 && c.Order.Len() > limit {
		tail := c.Order.Back()
		if tail == nil {
			break
		}
		c.Order.Remove(tail)
		delete(c.Entries, tail.Value.(*MediaBitmapEntry).Key)
	}
}

func (c *MediaBitmapCache) Len() int {
	return len(c.Entries)
}

// PendingAttachment 是输入框上挂着、尚未发出的附件（图片、文档、文本、文件夹或仅传名/路径的 bodiless 文件）。
type PendingAttachment struct {
	Id        string
	Name      string
	Kind      kit.AttachmentKind
	Label     string
	IsImage   bool
	IsFolder  bool
	Bodiless  bool
	MediaType string
	// 图片已内容寻址落盘在 <dataDir>/session-media/<mediaPath>
	MediaPath string
	// 本地磁盘原路径（文件/目录/磁盘图片点击或右键直达预览、外部打开或访达，且供模型工具免审读取）
	SourcePath string
	// 文本或文档抽取后的正文（超长撤回后置空仅留路径）
	TextBody   string
	Truncated  bool
	TotalChars int
	ImageOnly  bool
}

// AttachmentChipSessionState 维护当前草稿内联芯片的撤销暂存池、已落位集合与顶部图片条滚动状态。
type AttachmentChipSessionState struct {
	Detached    map[string]PendingAttachment
	Inserted    map[string]bool
	LastLocale  string
	StripScroll ui.ScrollState
	Version     int
}

// Reset 清空当前草稿内联芯片会话态（切会话或发送清空时调用）。
func (s *AttachmentChipSessionState) Reset() {
	s.Detached = nil
	s.Inserted = nil
	s.StripScroll = ui.ScrollState{}
	s.Version++
}

type MarkdownImageEntry struct {
	Source  ui.ImageSource
	Loading bool
	Failed  bool
}

type MarkdownImageCache struct {
	Entries map[string]*MarkdownImageEntry
}

// 透明转导出 state/prefs 偏好模型与辅助入口，确保各垂直包统一通过 state 引用。
type (
	Preferences     = stateprefs.Preferences
	SavedPanelTab   = stateprefs.SavedPanelTab
	SavedPanelState = stateprefs.SavedPanelState
	AccentPreset    = stateprefs.AccentPreset
)

const (
	DefaultLightBgHex = stateprefs.DefaultLightBgHex
	DefaultLightFgHex = stateprefs.DefaultLightFgHex
	DefaultDarkBgHex  = stateprefs.DefaultDarkBgHex
	DefaultDarkFgHex  = stateprefs.DefaultDarkFgHex
	MaxFontStackLen   = stateprefs.MaxFontStackLen

	// 跨垂直大域共享的媒体缩略图尺寸与虚拟供应商标识常量。
	MediaThumbLargeMax      = 800
	MediaThumbSmallMax      = 128
	MagpieVirtualProviderID = "magpie"
)

var (
	AccentPresets         = stateprefs.AccentPresets
	IntPtr                = stateprefs.IntPtr
	BoolPtr               = stateprefs.BoolPtr
	DefaultPreferences    = stateprefs.DefaultPreferences
	NormalizeSidebarWidth = stateprefs.NormalizeSidebarWidth
	NormalizePanelWidth   = stateprefs.NormalizePanelWidth
	PreferencesPath       = stateprefs.PreferencesPath
	LoadPreferences       = stateprefs.LoadPreferences
	WritePreferences      = stateprefs.WritePreferences
	SanitizeFontStack     = stateprefs.SanitizeFontStack
	WithHanFallback       = stateprefs.WithHanFallback
	SplitFontStack        = stateprefs.SplitFontStack
	UnquoteFontName       = stateprefs.UnquoteFontName
)

// IsCompactWindow 报告主窗口当前是否处于窄屏紧凑形态（< 760px，与 Electron layoutMode=="compact" 对齐）。
func (a *App) IsCompactWindow() bool {
	return a != nil && a.LastWinW > 0 && a.LastWinW < kit.CompactWindowWidth
}
