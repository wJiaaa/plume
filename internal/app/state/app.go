// app.go 定义 Plume 主线程 UI 状态内核 App、宿主桥接状态、工作区缓存与会话 UI 单一事实源。
package state

import (
	"encoding/json"
	"net/http"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/engines/pluginsurface"
)

// App 是主线程独占的窗口与界面状态内核（零互斥锁）；
// 所有后台持久化、Agent 与并发运行时服务统一收敛在不可变指针 RT (*Runtime) 中，后台通过 RT.Dispatch 回流主线程。
type App struct {
	// 后台并发运行时唯一入口（构造期一次建齐）
	RT *Runtime

	// 数据目录、偏好与模型网关（主线程独占）
	DataDir             string
	AgentRuntime        AgentRuntimeState
	NewModel            ModelFactory
	ErrorText           string
	PendingToasts       []ui.Toast
	Prefs               Preferences
	Gateway             magpie.Gateway
	GatewayError        string
	MagpieFallback      providers.MagpieFallbackTracker
	Providers           []llm.ProviderConfig
	ChatgptProviders    []llm.ProviderConfig
	PluginProviders     []llm.ProviderConfig
	ProviderRegistry    *providers.Registry
	ChatgptAccountLabel string
	ProviderStore       *providers.Store
	ChatgptSource       *providers.ChatGPTSource
	ProviderHTTPClient  *http.Client
	OpenExternalURL     func(string) error
	LegacyHomeDir       string
	NewProviderModel    func(ComposerModel) agent.Model
	Models              []ComposerModel
	ModelIdx            int

	// 会话列表、视图缓存与导航历史
	Sessions   []session.Summary
	Projects   []project.Project
	Views      map[string]*SessionView
	Draft      *SessionView
	Drafts     map[string]SessionDraft
	CurrentID  string
	History    []string
	HistoryIdx int
	NextMsgID  int

	// 侧栏与主内容列宽布局
	SidebarOpen             bool
	SidebarResizer          kit.EdgeResizerState
	SidebarScroll           ui.ScrollState
	SidebarDrawerScroll     ui.ScrollState
	SessionList             SessionListState
	SessionMenuAnchorHandle ui.Handle
	ChatTitleMenuHandle     ui.Handle
	ChatPaneHandle          ui.Handle
	ChatSplit               ChatSplitState

	// 命名子域状态（显式命名字段，取消匿名嵌入）
	Host      HostBridgeState
	Workspace WorkspaceUIState
	Panels    PanelHostState
	Settings  SettingsUIState
	Composer  ComposerUIState
	Overlays  OverlayUIState

	// 声明式插件 UI 表面快照（仅消费不可变 uischema 快照与纯值回调，不持有 pluginhost 引用）
	PluginSurfaces *pluginsurface.State

	// 换肤工坊内置扩展状态（皮肤库、主题覆写缓存与面板弹窗）
	SkinStudio SkinStudioState
}

// SessionUIEntry 汇总单个会话在多窗口与双会话分屏间共享的 UI 单一事实源（草稿、面板态、滚动位等）。
type SessionUIEntry struct {
	Draft SessionDraft
	Panel *SessionPanelState
}

// WorkspaceCacheEntry 缓存单个工作目录的 Git 状态与项目级安全配置快照，避免分屏不同项目时互相覆盖。
type WorkspaceCacheEntry struct {
	GitStatus        gitutil.Status
	HasGit           bool
	GitStatusLoading bool
	ProjectCfg       project.ProjectConfig
	HasCfg           bool
	CfgLoading       bool
	CfgSnapSig       uint64
	Branches         gitutil.BranchList
	HasBranch        bool
	BranchLoading    bool
	GitFiles         []string
	GitFilesLoaded   bool
	GitFilesLoading  bool
}

// HostBridgeState 封装主线程调用的宿主原生桌面回调（零并发原语）。
type HostBridgeState struct {
	SetVibrancy              func(bool)
	SetFontSmoothing         func(bool)
	ApplyThemeSource         func(mygo.ThemeSource)
	NotifyDesktop            func(sessionID, title, body string)
	SetKeepAwake             func(active bool)
	MainWindowBounds         func() mygo.Rectangle
	IsWindowFocused          func() bool
	FocusMainWindow          func()
	MinimizeMainWindow       func()
	ToggleMaximizeMainWindow func()
	CloseMainWindow          func()
	RefreshTray              func()
	OpenAtLogin              func() bool
	SetOpenAtLogin           func(bool) error
	ChosenLocale             func() string
	SetLocale                func(string)
	Updater                  AppUpdater
	Upd                      UpdateState
	NewPopoutWindow          PopoutWindowFactory
	NewWebView               func(opts mygo.WebViewOptions) (*mygo.WebView, error)
	OpenFileDialog           func(opts mygo.OpenDialogOptions) ([]string, error)
	OpenDirDialog            func(opts mygo.OpenDialogOptions) ([]string, error)
	SaveFileDialog           func(opts mygo.SaveDialogOptions) (string, error)
	ReadClipboardImage       func() []byte
	ReadClipboardFiles       func() ([]string, error)
	WriteClipboardText       func(string)
	WriteClipboardImage      func([]byte) error
	OpenPathFn               func(path string) error
	OpenCommandFileFn        func(path string) error
	TrashPathFn              func(path string) error
	KeepAwakeActive          bool
}

// WorkspaceUIState 封装项目菜单、多源目录、Git 分支状态、项目配置与按目录索引的 WorkspaceCache。
type WorkspaceUIState struct {
	ProjectMenu             *ProjectMenuState
	ProjectMenuAnchorHandle ui.Handle
	ProjectPickerOpen       bool
	ProjectPickerHandle     ui.Handle
	ProjectPickerQuery      string
	ProjectSearchHandle     ui.Handle
	ProjectPickerScroll     ui.ScrollState
	ProjectFoldersModal     string
	ProjectEditName         string
	ProjectEditInput        ui.Handle
	ProjectRemoveConfirm    *ProjectRemoveState
	ProjectCreate           *ProjectCreateState
	BranchMenuOpen          bool
	BranchChipHandle        ui.Handle
	BranchMenuQuery         string
	BranchSearchHandle      ui.Handle
	BranchMenuScroll        ui.ScrollState
	BranchSwitching         bool
	BranchCache             map[string]gitutil.BranchList
	BranchLoadingCWD        string
	BranchLoadGen           int
	GitStatusPath           string
	GitStatus               *gitutil.Status
	GitStatusCache          map[string]gitutil.Status
	GitStatusBusy           bool
	GitStatusGen            int
	EnvCommitState          *GitPanelState
	ProjectCfgCWD           string
	ProjectCfgLoaded        bool
	ProjectCfg              project.ProjectConfig
	ProjectCfgGen           int
	WorkspaceCache          map[string]*WorkspaceCacheEntry
}

func (a *App) WorkspaceCacheEntryFor(cwd string) *WorkspaceCacheEntry {
	if cwd == "" {
		return nil
	}
	if a.Workspace.WorkspaceCache == nil {
		a.Workspace.WorkspaceCache = map[string]*WorkspaceCacheEntry{}
	}
	e, ok := a.Workspace.WorkspaceCache[cwd]
	if !ok {
		e = &WorkspaceCacheEntry{}
		a.Workspace.WorkspaceCache[cwd] = e
	}
	return e
}

func (a *App) SessionUIEntryFor(sessionID string) *SessionUIEntry {
	if a.Composer.SessionUIStore == nil {
		a.Composer.SessionUIStore = map[string]*SessionUIEntry{}
	}
	e, ok := a.Composer.SessionUIStore[sessionID]
	if !ok {
		e = &SessionUIEntry{}
		a.Composer.SessionUIStore[sessionID] = e
	}
	return e
}

// SavePreferences 在主线程上同步只读配置快照并拍下当前偏好 JSON，交由后台顺序写入器落盘。
func (a *App) SavePreferences() {
	if a.RT != nil {
		a.RT.PublishConfig(RuntimeConfig{RetryPolicy: a.Prefs.ResolvedRetryPolicy()})
		if a.RT.AlwaysAllow != nil {
			a.Prefs.AlwaysAllow = a.RT.AlwaysAllow.List()
		}
	}
	body, err := json.MarshalIndent(a.Prefs, "", "  ")
	if err != nil {
		a.ErrorText = err.Error()
		return
	}
	if a.RT != nil && a.RT.PrefsWriter != nil {
		a.RT.PrefsWriter.Write(body)
	}
}

// PushToast 将提示定向推送至当前聚焦的子窗口，否则入队到主窗口待展示列表。
func (a *App) PushToast(t ui.Toast) {
	for _, sw := range a.Panels.SessionWindows {
		if sw != nil && !sw.Closing && sw.Win != nil && sw.Win.IsFocused() {
			sw.PendingToasts = append(sw.PendingToasts, t)
			sw.Win.Update(func() {})
			return
		}
	}
	for _, pw := range a.Panels.PanelWindows {
		if pw != nil && !pw.Closing && pw.Win != nil && pw.Win.IsFocused() {
			pw.PendingToasts = append(pw.PendingToasts, t)
			pw.Win.Update(func() {})
			return
		}
	}
	a.EnqueueToast(t)
}

// EnqueueToast 将提示加入主窗口待展示队列，支持按 ID 原地去重累加计数。
func (a *App) EnqueueToast(t ui.Toast) {
	if t.ID != "" {
		if a.Overlays.ToastCounts == nil {
			a.Overlays.ToastCounts = map[string]int{}
		}
		if a.Overlays.ToastCountGen == nil {
			a.Overlays.ToastCountGen = map[string]int{}
		}
		id := t.ID
		a.Overlays.ToastCountGen[id]++
		gen := a.Overlays.ToastCountGen[id]
		origOnClose := t.OnClose
		t.OnClose = func() {
			if a.Overlays.ToastCountGen[id] == gen {
				delete(a.Overlays.ToastCounts, id)
			}
			if origOnClose != nil {
				origOnClose()
			}
		}
		a.Overlays.ToastCounts[id]++
		for i := range a.PendingToasts {
			if a.PendingToasts[i].ID == id {
				a.PendingToasts[i] = t
				return
			}
		}
	}
	a.PendingToasts = append(a.PendingToasts, t)
}

// ReduceMotion 返回当前上下文生效的三态「减少动态效果」布尔值。
func (a *App) ReduceMotion(c *ui.Context) bool {
	switch a.Prefs.ReduceMotionMode() {
	case "on":
		return true
	case "off":
		return false
	default:
		return c.Preferences().ReduceMotion
	}
}

// ChatMaxWidth 返回当前对话主栏内容最大宽度。
func (a *App) ChatMaxWidth() float32 {
	if a.Prefs.WideChat {
		return kit.ContentWideMaxWidth
	}
	return kit.ContentMaxWidth
}

// AnyRunning 返回是否存在任意正在执行模型轮次的会话或草稿。
func (a *App) AnyRunning() bool {
	if a.Draft != nil && a.Draft.Cancel != nil {
		return true
	}
	for _, view := range a.Views {
		if view != nil && view.Cancel != nil {
			return true
		}
	}
	return false
}

// SyncKeepAwake 根据偏好与运行状态同步防休眠锁。
func (a *App) SyncKeepAwake() {
	want := a.Prefs.KeepAwakeEnabled() && a.AnyRunning()
	if want == a.Host.KeepAwakeActive {
		return
	}
	a.Host.KeepAwakeActive = want
	if a.Host.SetKeepAwake != nil {
		a.Host.SetKeepAwake(want)
	}
}

// CloseTransientPopovers 统一关闭全部临时下拉弹层、右键菜单、悬停预览卡与划词浮条。
func (a *App) CloseTransientPopovers() {
	a.DismissSidebarHoverCard()
	a.CloseSessionMenu()
	a.Workspace.ProjectMenu = nil
	a.SessionList.ProjectSortMenuOpen, a.SessionList.Shortcuts.PickerOpen, a.SessionList.Shortcuts.ContextMenu = false, false, nil
	a.Workspace.ProjectPickerOpen = false
	a.Workspace.BranchMenuOpen = false
	a.Overlays.PermMenuOpen = false
	a.Overlays.ModelMenuOpen = false
	a.Overlays.NotifyMenuOpen = false
	a.Overlays.ContextMenuOpen = false
	a.Overlays.ThinkingMenuOpen, a.Overlays.ThinkingHelpOpen = false, false
	a.SkinStudio.DismissQuickPopover()
	a.ClosePanelAddMenu()
	a.Composer.QuotePreviewID = ""
	a.Overlays.FileCandidatesMenu = nil
	a.Composer.Ac.Open = false
	a.Overlays.EnvCard.CloseTransient()
	a.AgentRuntime.Workflow.ClosePopovers()
	a.ClearAnchorPane()
	a.closePopoutTransientPopovers()
	if v := a.CurrentView(); v != nil {
		v.SelQuote.Dismiss()
	}
}

// ResolvedCodeFont 返回带中文回退链的最终生效代码字体栈。
func (a *App) ResolvedCodeFont() string {
	raw := a.Prefs.CodeFontRaw()
	if raw == "" {
		return "monospace"
	}
	return WithHanFallback(raw)
}

// OpenImageLightbox 在主窗口中打开全屏图片灯箱并关闭所有临时弹层。
func (a *App) OpenImageLightbox(images []LightboxImage, index int) {
	a.OpenImageLightboxFor("", images, index)
}

// CloseImageLightbox 关闭当前图片灯箱。
func (a *App) CloseImageLightbox() { a.Overlays.Lightbox = nil }

type popoutWindowBinding struct{ sw *SessionPopoutWindow }
type popoutWindowCtxKey struct{}

// BindWindowPopout 将独立会话弹出窗口绑定到窗口根元素，供该窗口帧内按上下文读取，避免跨窗口写全局字段。
func BindWindowPopout(c *ui.Context, sw *SessionPopoutWindow) {
	if c != nil {
		ui.Local(c.Root(), popoutWindowCtxKey{}, func() popoutWindowBinding { return popoutWindowBinding{} }).sw = sw
	}
}

// WindowPopout 返回当前渲染窗口绑定的独立会话弹出窗口；主窗口返回 nil。
func WindowPopout(c *ui.Context) *SessionPopoutWindow {
	if c == nil {
		return nil
	}
	return ui.Local(c.Root(), popoutWindowCtxKey{}, func() popoutWindowBinding { return popoutWindowBinding{} }).sw
}

// WindowPopoutPane 返回当前渲染窗口所属的独立会话窗格；主窗口返回 nil。
func WindowPopoutPane(c *ui.Context) *ChatPane {
	if sw := WindowPopout(c); sw != nil {
		return sw.EnsurePane()
	}
	return nil
}

// WindowPopoutPaneID 返回当前渲染窗口所属的独立会话窗格 ID；主窗口返回空串。
func WindowPopoutPaneID(c *ui.Context) string {
	if cp := WindowPopoutPane(c); cp != nil {
		return cp.ID
	}
	return ""
}
