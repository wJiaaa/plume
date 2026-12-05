// app.go 定义 Plume 主共享状态内核 App、宿主桥接状态、工作区缓存与会话 UI 单一事实源。
package state

import (
	"context"
	"encoding/json"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"net/http"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/storage/prefs"
	"plume/internal/ui/engines/pluginsurface"
	"sync"
	"sync/atomic"
)

// App 是窗口显示的状态，只在主线程上读写；后台的活经 Update 把结果送回主线程。
// 各子模块状态按命名子结构体聚合定义在 internal/app/state/ 对应文件中，避免顶层继续平铺散落字段。
type App struct {
	// 核心服务、偏好与模型网关
	DataDir             string
	LifeCtx             context.Context
	LifeCancel          context.CancelFunc
	Store               *session.Store
	Agent               *agent.Agent
	AlwaysAllow         *agent.AlwaysAllowStore
	AgentRuntime        AgentRuntimeState
	NewModel            ModelFactory
	ErrorText           string
	PendingToasts       []ui.Toast
	Prefs               Preferences
	RetryPolicySnap     atomic.Pointer[llm.RetryPolicy]
	Gateway             magpie.Gateway
	GatewayError        string
	MagpieFallback      providers.MagpieFallbackTracker
	Providers           []llm.ProviderConfig
	ChatgptProviders    []llm.ProviderConfig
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

	// 命名子域状态（详细定义见 app_state.go）
	HostBridgeState
	WorkspaceUIState
	PanelHostState
	SettingsUIState
	ComposerUIState
	OverlayUIState

	// 声明式插件 UI 表面快照（仅消费不可变 uischema 快照与纯值回调，不持有 pluginhost 引用）
	PluginSurfaces *pluginsurface.State

	// ---- 14. 换肤工坊内置扩展状态（皮肤库、主题覆写缓存与面板弹窗） ----
	SkinStudio SkinStudioState
	Bus        Bus
}

// sessionUIEntry 汇总单个会话在多窗口与双会话分屏间共享的 UI 单一事实源（草稿、面板态、滚动位等）。
type SessionUIEntry struct {
	Draft SessionDraft
	Panel *SessionPanelState
}

// workspaceCacheEntry 缓存单个工作目录的 Git 状态与项目级安全配置快照，避免分屏不同项目时互相覆盖。
type WorkspaceCacheEntry struct {
	GitStatus       gitutil.Status
	HasGit          bool
	ProjectCfg      project.ProjectConfig
	HasCfg          bool
	CfgSnapSig      uint64
	Branches        gitutil.BranchList
	HasBranch       bool
	GitFiles        []string
	GitFilesLoaded  bool
	GitFilesLoading bool
}

// hostBridgeState 封装宿主原生桌面回调与后台串行写盘通道。
type HostBridgeState struct {
	// update 把 fn 送到主线程跑并重画：窗口里是 Window.Update，测试里换成自己排的队。
	Update                   func(fn func())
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
	PrefsWriter              *prefs.Writer
	ProjectWritesMu          sync.Mutex
	ProjectWritesCond        *sync.Cond
	ProjectWrites            [][]project.Project
	ProjectClosed            bool
	ProjectDone              chan struct{}
	QueueDBMu                sync.Mutex
	QueueDBCond              *sync.Cond
	QueueDBTasks             []func()
	QueueDBClosed            bool
	QueueDBDone              chan struct{}
	TurnWG                   sync.WaitGroup
	CloseOnce                sync.Once
	KeepAwakeActive          bool
}

// workspaceUIState 封装项目菜单、多源目录、Git 分支状态、项目配置与按目录索引的 workspaceCache。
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
	if a.WorkspaceCache == nil {
		a.WorkspaceCache = map[string]*WorkspaceCacheEntry{}
	}
	e, ok := a.WorkspaceCache[cwd]
	if !ok {
		e = &WorkspaceCacheEntry{}
		a.WorkspaceCache[cwd] = e
	}
	return e
}

func (a *App) SessionUIEntryFor(sessionID string) *SessionUIEntry {
	if a.SessionUIStore == nil {
		a.SessionUIStore = map[string]*SessionUIEntry{}
	}
	e, ok := a.SessionUIStore[sessionID]
	if !ok {
		e = &SessionUIEntry{}
		a.SessionUIStore[sessionID] = e
	}
	return e
}

func (a *App) SyncRetryPolicySnapshot() {
	pol := a.Prefs.ResolvedRetryPolicy()
	a.RetryPolicySnap.Store(&pol)
}

func (a *App) CurrentRetryPolicy() llm.RetryPolicy {
	if p := a.RetryPolicySnap.Load(); p != nil {
		return *p
	}
	return llm.DefaultRetryPolicy()
}

// savePreferences 在主线程上拍下当前的偏好，交给后台顺序写入器落盘。
func (a *App) SavePreferences() {
	a.SyncRetryPolicySnapshot()
	if a.AlwaysAllow != nil {
		a.Prefs.AlwaysAllow = a.AlwaysAllow.List()
	}
	body, err := json.MarshalIndent(a.Prefs, "", "  ")
	if err != nil {
		a.ErrorText = err.Error()
		return
	}
	a.PrefsWriter.Write(body)
}

// PushToast 将提示定向推送至当前聚焦的子窗口，否则入队到主窗口待展示列表。
func (a *App) PushToast(t ui.Toast) {
	for _, sw := range a.SessionWindows {
		if sw != nil && !sw.Closing && sw.Win != nil && sw.Win.IsFocused() {
			sw.PendingToasts = append(sw.PendingToasts, t)
			sw.Win.Update(func() {})
			return
		}
	}
	for _, pw := range a.PanelWindows {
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
		if a.ToastCounts == nil {
			a.ToastCounts = map[string]int{}
		}
		if a.ToastCountGen == nil {
			a.ToastCountGen = map[string]int{}
		}
		id := t.ID
		a.ToastCountGen[id]++
		gen := a.ToastCountGen[id]
		origOnClose := t.OnClose
		t.OnClose = func() {
			if a.ToastCountGen[id] == gen {
				delete(a.ToastCounts, id)
			}
			if origOnClose != nil {
				origOnClose()
			}
		}
		a.ToastCounts[id]++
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
	if want == a.KeepAwakeActive {
		return
	}
	a.KeepAwakeActive = want
	if a.SetKeepAwake != nil {
		a.SetKeepAwake(want)
	}
}

// CloseTransientPopovers 统一关闭全部临时下拉弹层、右键菜单、悬停预览卡与划词浮条。
func (a *App) CloseTransientPopovers() {
	a.DismissSidebarHoverCard()
	a.CloseSessionMenu()
	a.ProjectMenu = nil
	a.SessionList.ProjectSortMenuOpen = false
	a.ProjectPickerOpen = false
	a.BranchMenuOpen = false
	a.PermMenuOpen = false
	a.ModelMenuOpen = false
	a.NotifyMenuOpen = false
	a.ContextMenuOpen = false
	a.ThinkingMenuOpen = false
	a.ThinkingHelpOpen = false
	a.ClosePanelAddMenu()
	a.QuotePreviewID = ""
	a.FileCandidatesMenu = nil
	a.Ac.Open = false
	a.EnvCard.CloseTransient()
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

// OpenImageLightbox 打开全屏图片灯箱并关闭所有临时弹层（在独立会话窗帧内自动归属该窗格）。
func (a *App) OpenImageLightbox(images []LightboxImage, index int) {
	paneID := ""
	if a != nil && a.RenderPopout != nil && a.RenderPopout.Pane != nil {
		paneID = a.RenderPopout.Pane.ID
	}
	a.OpenImageLightboxFor(paneID, images, index)
}

// CloseImageLightbox 关闭当前图片灯箱。
func (a *App) CloseImageLightbox() {
	a.Lightbox = nil
}
