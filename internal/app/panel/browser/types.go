// types.go 定义原生内置浏览器叶子面板的常量、纯值视图快照、TabState 私有运行态与窄 Host 契约。
package browser

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

const (
	// PluginID 是内置浏览器原生模块在目录与偏好开关中的稳定标识。
	PluginID = "plume.browser"
	// PanelKind 标识右侧多标签面板中的原生内置浏览器叶子类型。
	PanelKind = "browser"

	panelMaxHistory = 50
)

// WebTab 描述内置浏览器面板中单张网页标签的只读快照（与 deskweb.TabInfo 同构，含休眠态）。
type WebTab struct {
	ID            string
	URL           string
	Title         string
	LocalPath     string
	ActiveForUser bool
	ActiveForBot  bool
	ActiveAgents  []browserdata.AgentLease
	Loaded        bool
	Sleeping      bool
	Loading       bool
	Creating      bool
	IsCrashed     bool
	CanGoBack     bool
	CanGoForward  bool
	Audible       bool
	AudioMuted    bool
	Viewport      browserdata.ViewportSpec
}

// Approval 描述挂起的浏览器跨源/敏感导航审批请求。
type Approval struct {
	ID          string
	Kind        string
	Title       string
	Summary     string
	Origin      string
	AllowAlways bool
}

// CertError 描述当前标签页挂起的服务器 TLS 证书校验失败提示。
type CertError struct {
	URL         string
	Host        string
	Error       string
	Fingerprint string
}

// AuthPrompt 描述当前标签页挂起的 HTTP Basic/Digest 认证质询提示。
type AuthPrompt struct {
	Host       string
	Port       int
	Realm      string
	Scheme     string
	IsProxy    bool
	FailedOnce bool
}

// PermissionPrompt 描述当前标签页挂起的网页设备/通知权限请求提示。
type PermissionPrompt struct {
	Origin      string
	Permissions []string
}

// InspectCard 描述元素检视模式在指定网页标签上捕获到的单条元素信息。
type InspectCard struct {
	TabID     string
	URL       string
	Title     string
	Selector  string
	Tag       string
	Text      string
	OuterHTML string
	Styles    map[string]string
}

// PanelSnapshot 汇总宿主主线程实时采样的浏览器标签、精确锁态、休眠/错误/安全提示与检视状态快照。
type PanelSnapshot struct {
	SessionID           string
	CWD                 string
	Tabs                []WebTab
	ActiveTabID         string
	AgentLock           browserdata.AgentLockState
	ActiveTabLock       browserdata.AgentLockState
	ActiveAgentCount    int
	Approvals           []Approval
	Wall                *browserdata.WallResult
	InspectActive       bool
	Inspect             *InspectCard
	Crashed             bool
	LoadErr             string
	LoadErrURL          string
	RedirectLoopBlocked bool
	HasLiveWebView      bool
	CertErr             *CertError
	AuthPrompt          *AuthPrompt
	PermPrompt          *PermissionPrompt
	Notice              string
	Blurred             bool
}

// MountInfo 描述内置浏览器面板当前的窗口挂载、显隐、焦点与尺寸信息。
type MountInfo struct {
	TabID     int
	SessionID string
	WebTabID  string
	WindowID  string
	Popout    bool
	Visible   bool
	Focused   bool
	Width     int
	Height    int
	MountSeq  uint64
}

// TabState 持有单个原生内置浏览器面板标签的私有主线程运行态（零互斥锁，严禁持有 ui.Memo）。
type TabState struct {
	ID            int
	Owner         statewf.PanelOwnerKey
	ActiveWebID   string
	Title         string
	AutoFocusAddr bool
	PendingNewTab bool
	Visible       bool
	MountSeq      uint64
	// 轻量非响应式唤醒钩子：由当前已挂载视图在生命周期内登记，卸载时置空。
	onStartNewBlank func()
}

// StartPageHost 定义起始页与地址栏星标向宿主申请的单轨持久化与图像资产回调（全部写操作返回 error，禁吞错）。
type StartPageHost struct {
	Settings            func() browserdata.BrowserSettings
	WatchSettings       func(c *ui.Context, fn func()) func()
	SaveApp             func(app browserdata.StartPageApp) error
	DeleteApp           func(id string) error
	ReorderApps         func(fromID, toID string) error
	ToggleFavorite      func(title, rawURL string) (added bool, err error)
	UpdateBackground    func(mode, preset, customFile string, blur *bool, blurLevel int) error
	ResetBackground     func() error
	SetSearchEngine     func(id string) error
	AddSearchEngine     func(name, tmpl string) error
	RemoveSearchEngine  func(id string) error
	PickAndSaveImage    func(kind, title string, onSaved func(fileName string), onErr func(msg string))
	FetchFavicon        func(rawURL string, onDone func(fileName string), onErr func(msg string))
	ResolveBgBitmap     func(mode, preset, file string, blur bool, blurLevel int, dark bool) *ui.Bitmap
	PresetPreviewBitmap func(preset string, dark bool) *ui.Bitmap
	LoadIconBitmap      func(fileName string) *ui.Bitmap
	NotifyToast         func(text string, isErr bool)
	OnEngineChanged     func()
}

// Host 定义内置浏览器叶子面板向宿主申请的最小强类型依赖契约，并私有托管按 tabID 索引的运行态表（主线程独占、零锁）。
type Host struct {
	InlineHeaderTabs bool
	WatchLocal       func(c *ui.Context, fn func()) func()
	Snapshot         func(tabID int, sessionID string) PanelSnapshot

	BuildViewportStack func(tabID int, stageSize ui.Reader[ui.Size], activeWebTabID ui.Reader[string], suppressed ui.Reader[bool])
	BuildViewport      func(tabID int, webTabID string)
	WebViewAvailable   func() bool
	Focused            func(tabID int) bool
	Favicon            func(sessionID, webTabID string) *ui.Bitmap

	SyncMount          func(info MountInfo) (reloadNeeded bool, err error)
	OnVisibilityChange func(tabID int, shown bool)
	UserPinnedTab      func(tabID int, sessionID string) bool
	SetUserPinnedTab   func(tabID int, sessionID string, pinned bool)

	Navigate        func(tabID int, sessionID, webTabID, op string) error
	OpenFromOmnibox func(tabID int, sessionID, cwd, input string, newTab bool) error
	SwitchTab       func(tabID int, sessionID, webTabID string) error
	CloseTab        func(tabID int, sessionID, webTabID string) error
	WakeTab         func(tabID int, sessionID, webTabID string) error
	SetViewport     func(tabID int, sessionID, webTabID string, vp browserdata.ViewportSpec) error
	OpenDevTools    func(tabID int, sessionID, webTabID string) error
	OpenExternal    func(rawURL string) error
	RecoverCrash    func(tabID int, sessionID, webTabID string) error

	ToggleInspect   func(tabID int, sessionID, webTabID string, active bool) error
	SendInspect     func(tabID int, sessionID, webTabID string, captureScreenshot bool) error
	DismissInspect  func(tabID int, sessionID, webTabID string) error
	ResolveApproval func(sessionID, approvalID string, approved, always bool) error
	StopTakeover    func(sessionID string) error

	TrustCert       func(sessionID, webTabID string) error
	DismissCertErr  func(sessionID, webTabID string)
	SubmitAuth      func(sessionID, webTabID, username, password string) error
	DismissAuth     func(sessionID, webTabID string)
	GrantPermission func(sessionID, webTabID string, reload bool) error
	DenyPermission  func(sessionID, webTabID string)

	OnNewTab        func(tabID int, sessionID string) bool
	OnNewWindow     func(sessionID string)
	OnPersistNeeded func(tabID int)
	StartPage       *StartPageHost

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

func isPopoutWindow(windowID string) bool {
	win := strings.TrimSpace(windowID)
	return win != "" && win != "main"
}

func panelLocNow() locales.Messages {
	return locales.In(ui.Untrack(locales.ActiveLocale))
}

func panelFirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func panelSanitizeKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "default"
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func panelScopedKey(ref statewf.PanelTabRef) string {
	parts := []string{"browser-panel"}
	if win := strings.TrimSpace(ref.Owner.WindowID); win != "" {
		parts = append(parts, "w-"+panelSanitizeKey(win))
	}
	if sess := strings.TrimSpace(ref.Owner.SessionID); sess != "" {
		parts = append(parts, "sess-"+panelSanitizeKey(sess))
	}
	if ref.ID > 0 {
		parts = append(parts, fmt.Sprintf("t-%d", ref.ID))
	}
	return strings.Join(parts, "-")
}

func panelTabTitle(t WebTab) string {
	if lbl := strings.TrimSpace(t.Title); lbl != "" {
		return lbl
	}
	if u := strings.TrimSpace(t.URL); u != "" {
		return u
	}
	return t.ID
}

func panelZoomPercent(vp browserdata.ViewportSpec) string {
	zoom := vp.Zoom
	if zoom <= 0 {
		zoom = 1.0
	}
	return fmt.Sprintf("%.0f%%", zoom*100)
}

func isSafeHTTPURL(raw string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://")
}
