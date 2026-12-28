// types.go 定义 panelctrl 原生面板控制器所需的窄外部接口、装配依赖 Deps、面板种类常量与纯值快照模型。
package panelctrl

import (
	"context"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
)

const (
	// DefaultBrowserPanelKind 是原生内置浏览器右侧面板的默认类型标识。
	DefaultBrowserPanelKind state.PanelTabKind = deskweb.BrowserPanelKind
	// DefaultPreviewPanelKind 是原生交互网页预览右侧面板的默认类型标识。
	DefaultPreviewPanelKind state.PanelTabKind = deskweb.PreviewPanelKind
)

// PanelController 是 panelctrl 消费右侧面板框架的最小窄接口，
// 方法签名与 *panelframe.Controller 直接兼容，避免跨越业务域反向导入 internal/app/panel/*。
type PanelController interface {
	TabByID(tabID int) (statewf.PanelTabRef, bool)
	MainTabIDsByKind(kind state.PanelTabKind) []int
	VisibleTabIDsByKind(kind state.PanelTabKind) []int
	HasPopoutTab(tabID int) bool
	ActiveTab() (statewf.PanelTabRef, bool)
	IsPanelOpen() bool
	Close(tabID int, force bool) bool
	AdoptDraft(newSessionID string)
	ResolveWebViewTarget(
		tabID int,
		fallback func(mygo.WebViewOptions) (*mygo.WebView, error),
	) (popout bool, windowID, sessionID string, newWV func(mygo.WebViewOptions) *mygo.WebView)
}

// Deps 汇总构造 panelctrl.Controller 所需的原生宿主服务与最小壳层回调（零互斥锁、零双轨字段）。
type Deps struct {
	Service          *deskweb.Service
	PanelCtrl        PanelController
	SessionStore     *session.Store
	BrowserPanelKind state.PanelTabKind
	PreviewPanelKind state.PanelTabKind

	LifeCtx            func() context.Context
	Spawn              func(fn func())
	PostUI             func(fn func())
	CallUI             func(ctx context.Context, fn func()) bool
	ActiveSessionID    func() string
	ResolveSessionCWD  func(sessionID string) string
	IsSessionReadOnly  func(sessionID string) bool
	SendSessionMessage func(ctx context.Context, sessionID, text string) error
	WriteClipboardPNG  func(png []byte) error
	HasWindowFocused   func() bool
	ModalBackdrop      func(popout bool) ui.Reader[bool]

	NotifyPanelMeta   func()
	OpenBrowserTab    func(scope statewf.PanelOwnerKey, background bool) (statewf.PanelTabRef, bool)
	FocusBrowserTab   func(tabID int) bool
	PopoutPanelTab    func(tabID int)
	OpenBackgroundTab func(kind state.PanelTabKind, title string, icon *ui.SVG, scope statewf.PanelOwnerKey)
	OpenPreviewPanel  func(sessionID, snapshotID string)

	OnInspectCaptured func(poolSID, tabID string, cap *deskweb.InspectCapture)
	OnNewBlankTab     func(poolSID, surfaceID string)
}

// BrowserTabSnapshot 描述单个浏览器标签的只读原生状态快照（整合元数据、实时句柄、休眠态、加载错误与安全提示）。
type BrowserTabSnapshot struct {
	ID                  string
	SessionID           string
	SurfaceID           string
	WindowKey           string
	URL                 string
	Title               string
	LocalPath           string
	ActiveForUser       bool
	ActiveForAgent      bool
	ActiveAgents        []deskweb.AgentLease
	Loaded              bool
	Sleeping            bool
	Loading             bool
	CanGoBack           bool
	CanGoForward        bool
	Audible             bool
	AudioMuted          bool
	Creating            bool
	Crashed             bool
	LoadErr             string
	LoadErrURL          string
	RedirectLoopBlocked bool
	RedirectLoopURL     string
	HasLiveWebView      bool
	Viewport            deskweb.ViewportSpec
	LastPopupLogin      *deskweb.PopupLoginResult
	Favicon             *ui.Bitmap
	Lock                deskweb.AgentLockState
	CertErr             *deskweb.CertErrorPrompt
	AuthPrompt          *deskweb.AuthPrompt
	PermPrompt          *deskweb.PermissionPrompt
}

// BrowserPanelSnapshot 描述单个浏览器面板表面的完整主线程只读采样快照。
type BrowserPanelSnapshot struct {
	SessionID           string
	SurfaceID           string
	Tabs                []BrowserTabSnapshot
	ActiveTabID         string
	ActiveTab           *BrowserTabSnapshot
	AgentLock           deskweb.AgentLockState
	ActiveTabLock       deskweb.AgentLockState
	ActiveAgentCount    int
	InspectActive       bool
	InspectCapture      *deskweb.InspectCapture
	Crashed             bool
	LoadErr             string
	LoadErrURL          string
	RedirectLoopBlocked bool
	RedirectLoopURL     string
	HasLiveWebView      bool
	CertErr             *deskweb.CertErrorPrompt
	AuthPrompt          *deskweb.AuthPrompt
	PermPrompt          *deskweb.PermissionPrompt
}

// BrowserTabContextSnap 描述供发轮 <workspace_panel_state> 注入的浏览器标签只读摘要。
type BrowserTabContextSnap struct {
	TabID         string
	Title         string
	URL           string
	LocalPath     string
	Active        bool
	Loading       bool
	ViewportLabel string
	AgentCount    int
}
