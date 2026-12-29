// app.go 定义 Plume 主线程 UI 状态内核 App、宿主桥接状态、工作区缓存与会话 UI 单一事实源。
package state

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	pluginrules "plume/internal/plugin/runtime/rules"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// App 是主线程独占的窗口与界面状态内核（零互斥锁）；
// 所有后台持久化、Agent 与并发运行时服务统一收敛在不可变指针 RT (*Runtime) 中，后台通过 RT.Dispatch 回流主线程。
type App struct {
	// 后台并发运行时唯一入口（构造期一次建齐）
	RT *Runtime

	// 数据目录、偏好与模型供应商（主线程独占）
	DataDir, ErrorText         string
	AgentRuntime               AgentRuntimeState
	PendingToasts              []ui.Toast
	Prefs                      PrefsStore
	Providers, PluginProviders []llm.ProviderConfig
	ProviderRegistry           *providers.Registry
	ProviderStore              *providers.Store
	ProviderHTTPClient         *http.Client
	NewProviderModel           func(ComposerModel) agent.Model
	Models                     []ComposerModel
	modelCatalogRev            *ui.Signal[uint64]
	ProjectModelOverrideFor    func(cwd string) ProjectModelOverride
	ModelIdx                   int

	// 会话摘要、正式视图登记、草稿归属和导航历史由 session_collections.go 在主线程统一变更。
	Sessions   []session.Summary
	Projects   []project.Project
	Views      map[string]*SessionView
	draft      *SessionView
	drafts     map[DraftTarget]SessionDraft
	CurrentID  string
	history    []string
	historyIdx int
	NextMsgID  int

	// panelScope 是插件独立页借给右侧面板的作用域：非 nil 时面板跟随它而不是 CurrentID，见 PanelSessionID。
	panelScope *PanelScope

	// 侧栏与主内容列宽布局
	SidebarOpen                                  bool
	SidebarScroll, SidebarDrawerScroll           *ui.ScrollState
	SessionList                                  SessionListState
	SessionMenuAnchorHandle, ChatTitleMenuHandle ui.Element
	ChatPaneHandle                               ui.Element
	ChatSplit                                    ChatSplitState
	SplitStage                                   *pane.SplitController

	// 命名子域状态（显式命名字段，取消匿名嵌入；窗口/窗格级浮层收敛在 windows[*WindowScope]）
	Host           HostBridgeState
	HostRuntime    HostRuntimeState
	Workspace      WorkspaceUIState
	SessionWindows map[string]*SessionPopoutWindow
	Settings       SettingsUIState
	Composer       ComposerUIState
	windows        map[string]*WindowScope

	// 用户最近一次在输入框显式选择的思考档位：跨窗格、跨新会话记忆，供草稿与无显式档位的新会话继承；不改写全局默认偏好。
	LastChosenThinkingEffort string

	// 声明式插件 UI 表面快照（仅消费不可变 uischema 快照与纯值回调）、零 IPC 插件规则索引、宿主薄外观状态与过渡期换肤工坊 UI 状态
	PluginSurfaces *pluginsurface.State
	PluginRules    pluginrules.Store
	Appearance     AppearanceState

	// 主线程独占的 Toast 窗口所有权与票据状态（零互斥锁）。
	toastOwners *toastOwnershipState
}

// WorkspaceCacheEntry 缓存单个工作目录的 Git 状态、分支列表与项目级安全配置快照，作为全仓唯一工作区事实源。
type WorkspaceCacheEntry struct {
	GitStatus       gitutil.Status
	HasGit          bool
	GitStatusGen    int
	GitStatusBusy   bool
	ProjectCfg      project.ProjectConfig
	HasCfg          bool
	CfgLoading      bool
	CfgSnapSig      uint64
	ProjectCfgGen   int
	Branches        gitutil.BranchList
	HasBranch       bool
	BranchLoadGen   int
	BranchLoading   bool
	GitFiles        []string
	GitFilesLoaded  bool
	GitFilesLoading bool
	gitRev          *ui.Signal[uint64]
}

// HostBridgeState 封装主线程调用的宿主原生桌面回调与接口（零可变运行态、零并发原语）。
type HostBridgeState struct {
	OnSessionChanged                           func(sessionID string)
	SetVibrancy, SetFontSmoothing              func(bool)
	ApplyThemeSource                           func(mygo.ThemeSource)
	NotifyDesktop                              func(sessionID, title, body string)
	SetKeepAwake                               func(active, keepDisplay bool)
	MainWindowBounds                           func() mygo.Rectangle
	IsWindowFocused                            func() bool
	FocusMainWindow, MinimizeMainWindow        func()
	ToggleMaximizeMainWindow, CloseMainWindow  func()
	OpenAtLogin                                func() bool
	SetOpenAtLogin                             func(bool) error
	ChosenLocale                               func() string
	SetLocale                                  func(string)
	Updater                                    AppUpdater
	NewPopoutWindow                            PopoutWindowFactory
	NewWebView                                 func(opts mygo.WebViewOptions) (*mygo.WebView, error)
	OpenFileDialog, OpenDirDialog              func(opts mygo.OpenDialogOptions) ([]string, error)
	SaveFileDialog                             func(opts mygo.SaveDialogOptions) (string, error)
	ReadClipboardImage                         func() []byte
	ReadClipboardFiles                         func() ([]string, error)
	WriteClipboardText                         func(string)
	WriteClipboardImage                        func([]byte) error
	OpenPathFn, OpenCommandFileFn, TrashPathFn func(path string) error
	RevealPathFn                               func(path string)
	ExtraSessionVisible                        func(sessionID string) bool
	PushPanelWindowToast                       func(ui.Toast) bool
	IsPanelAddMenuOpen                         func() bool
	ClosePanelAddMenu                          func()
	IsPluginFooterPopoverOpen                  func() bool
	ClosePluginFooterPopover                   func()
	HasActiveTerminals                         func() bool
}

// HostRuntimeState 封装主线程独占的宿主桌面可变运行态（更新进度、通知去重、防休眠、窗口材质能力与编辑器探测信号，零并发原语）。
type HostRuntimeState struct {
	Upd                     UpdateState
	notifiedApprovalKeys    map[string]bool
	notifiedApprovalOrder   []string
	pendingDoneNotify       map[string]bool
	keepAwakeActive         bool
	keepAwakeDisplayActive  bool
	windowVibrancySupported bool
	vibrancySupportedSig    *ui.Signal[bool]
	editorsRev              *ui.Signal[uint64]
	updRev                  *ui.Signal[uint64]
	toastRev                *ui.Signal[uint64]
}

// WatchToastRev 响应式订阅待展示 Toast 队列的入队与迁移修订号。
func (a *App) WatchToastRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.HostRuntime.toastRev).Get()
}

// BumpToastRev 递增待展示 Toast 队列修订号，唤醒窗口根 Toast 消费者。
func (a *App) BumpToastRev() {
	if a != nil {
		bumpRevSignal(&a.HostRuntime.toastRev)
	}
}

// WindowVibrancySupported 返回当前主窗口是否具备系统材质（macOS 毛玻璃 / Windows 11 Mica Alt）能力（非追踪读）。
// 该能力态与用户意图 Prefs.VibrancyEnabled()、实时生效态 ui.Context.Vibrancy() 严格分离，仅控制设置开关显隐与宿主切换门控。
func (a *App) WindowVibrancySupported() bool {
	if a == nil {
		return false
	}
	return a.HostRuntime.windowVibrancySupported
}

// WatchWindowVibrancySupported 响应式订阅当前主窗口的系统材质能力态。
func (a *App) WatchWindowVibrancySupported() bool {
	if a == nil {
		return false
	}
	return watchLazySignal(&a.HostRuntime.vibrancySupportedSig, a.HostRuntime.windowVibrancySupported)
}

// SetWindowVibrancySupported 记录当前主窗口的系统材质能力态并差量同步响应式信号。
func (a *App) SetWindowVibrancySupported(supported bool) {
	if a == nil {
		return
	}
	setLazySignal(&a.HostRuntime.windowVibrancySupported, &a.HostRuntime.vibrancySupportedSig, supported)
}

// WorkspaceUIState 封装项目菜单、多源目录、分支菜单与按目录索引的唯一缓存 WorkspaceCache。
type WorkspaceUIState struct {
	ProjectMenu                                  *ProjectMenuState
	ProjectMenuAnchorHandle, ProjectPickerHandle ui.Element
	ProjectPickerOpen                            bool
	ProjectPickerWindowID, BranchMenuWindowID    string
	ProjectPickerQuery, ProjectFoldersModal      string
	ProjectSearchHandle, ProjectEditInput        ui.Element
	ProjectPickerScroll, BranchMenuScroll        *ui.ScrollState
	ProjectEditName                              string
	ProjectRemoveConfirm                         *ProjectRemoveState
	ProjectCreate                                *ProjectCreateState
	BranchMenuOpen, BranchSwitching              bool
	branchSwitchingSig                           *ui.Signal[bool]
	BranchChipHandle, BranchSearchHandle         ui.Element
	BranchMenuQuery                              string
	WorkspaceCache                               map[string]*WorkspaceCacheEntry
	projectPickerRev                             *ui.Signal[uint64]
	branchMenuRev                                *ui.Signal[uint64]
	workspaceRev                                 *ui.Signal[uint64]
}

// CommitActiveSession 在主线程发布当前会话，通知宿主前先同步后台读取的快照。
func (a *App) CommitActiveSession(sessionID string) {
	changed := a.CurrentID != sessionID
	a.CurrentID = sessionID
	a.RT.setCurrentSessionID(sessionID)
	if changed && a.Host.OnSessionChanged != nil {
		a.Host.OnSessionChanged(sessionID)
	}
}

// BuildRuntimeConfig 从主线程偏好构造只读运行时配置快照，深拷贝插件显式启停与外部 MCP 授权状态供后台无锁并发读取。
func BuildRuntimeConfig(p Preferences) RuntimeConfig {
	cfg := RuntimeConfig{RetryPolicy: p.ResolvedRetryPolicy(), nativeUIDisabled: !p.IsNativeUIEnabled()}
	cfg.spawnOffersDisabled = !p.IsSpawnOffersEnabled()
	cfg.spawnDismissedIDs = slices.Clone(p.SpawnDismissedProposalIDs)
	cfg.sideChatDefaultModel = strings.TrimSpace(p.SideChatDefaultModel)
	cfg.imageModel = strings.TrimSpace(p.ImageModel)
	if len(p.Plugins) == 0 {
		return cfg
	}
	enabled := make(map[string]bool, len(p.Plugins))
	extMCP := make(map[string]bool)
	for id, pref := range p.Plugins {
		key := strings.TrimSpace(id)
		if key == "" {
			continue
		}
		if pref.Enabled != nil {
			enabled[key] = *pref.Enabled
		}
		if pref.ExternalMCPGranted != nil && *pref.ExternalMCPGranted {
			extMCP[key] = true
		}
	}
	if len(enabled) > 0 {
		cfg.pluginEnabled = enabled
	}
	if len(extMCP) > 0 {
		cfg.pluginExternalMCPGranted = extMCP
	}
	return cfg
}

// IsPluginEnabled 查询配置快照中指定插件的显式启停状态；未显式记录时回退到 defaultEnabled。
func (c RuntimeConfig) IsPluginEnabled(id string, defaultEnabled bool) bool {
	if enabled, ok := c.pluginEnabled[strings.TrimSpace(id)]; ok {
		return enabled
	}
	return defaultEnabled
}

// IsPluginExternalMCPGranted 查询配置快照中指定插件是否已持久化外部托管 MCP 显式授权。
func (c RuntimeConfig) IsPluginExternalMCPGranted(id string) bool {
	return c.pluginExternalMCPGranted[strings.TrimSpace(id)]
}

// SyncRuntimeConfig 将主线程当前偏好单向同步发布为后台协程可读的只读运行时配置快照。
func (a *App) SyncRuntimeConfig() {
	if a != nil && a.RT != nil {
		a.RT.PublishConfig(BuildRuntimeConfig(a.Prefs.Snapshot()))
	}
}

// SavePreferences 在主线程上同步只读配置快照并拍下当前偏好 JSON，交由后台顺序写入器落盘。
func (a *App) SavePreferences() {
	a.SyncRuntimeConfig()
	body, err := json.MarshalIndent(a.Prefs.Snapshot(), "", "  ")
	if err != nil {
		a.SetErrorText(err.Error())
		return
	}
	if a.RT != nil && a.RT.Data != nil && a.RT.Data.PrefsWriter != nil {
		a.RT.Data.PrefsWriter.Write(body)
	}
}

// AppearanceColorsSnap、AppearanceModeSnap 与 CodeAppearanceSnap 供设置子域消费细粒度外观快照，避免直引 state/prefs。
type AppearanceColorsSnap = prefs.AppearanceColorsSnap
type AppearanceModeSnap = prefs.AppearanceModeSnap
type CodeAppearanceSnap = prefs.CodeAppearanceSnap

type toastWindowOwner struct {
	mounted   bool
	unmounted bool
	closing   bool
}

func (o *toastWindowOwner) alive() bool {
	return o == nil || (!o.closing && !o.unmounted)
}

func (o *toastWindowOwner) canConsume() bool {
	return o != nil && o.mounted && !o.closing && !o.unmounted
}

type toastTicket struct {
	id        string
	gen       int
	origClose func()
	owner     *toastWindowOwner
	closed    bool
}

type toastOwnershipState struct {
	counts      map[string]int
	generations map[string]int
	main        *toastWindowOwner
	popouts     map[any]*toastWindowOwner
	pending     map[*[]ui.Toast][]*toastTicket
}

func (a *App) ensureToastOwnership() *toastOwnershipState {
	if a.toastOwners == nil {
		a.toastOwners = &toastOwnershipState{
			counts:      map[string]int{},
			generations: map[string]int{},
			main:        &toastWindowOwner{},
			popouts:     map[any]*toastWindowOwner{},
			pending:     map[*[]ui.Toast][]*toastTicket{},
		}
	}
	return a.toastOwners
}

// ToastCount 返回当前同 ID 提示的累计次数，跨窗口迁移不增加次数。
func (a *App) ToastCount(id string) int {
	if a.toastOwners == nil {
		return 0
	}
	return a.toastOwners.counts[id]
}

func (a *App) toastOwnerFor(ownerKey any) *toastWindowOwner {
	st := a.ensureToastOwnership()
	if ownerKey == nil {
		return st.main
	}
	if o, ok := st.popouts[ownerKey]; ok && o != nil {
		return o
	}
	o := &toastWindowOwner{}
	st.popouts[ownerKey] = o
	return o
}

func (a *App) syncedToastTickets(queue *[]ui.Toast) []*toastTicket {
	st := a.ensureToastOwnership()
	tickets := st.pending[queue]
	if len(tickets) != len(*queue) {
		tickets = make([]*toastTicket, len(*queue))
		st.pending[queue] = tickets
	}
	return tickets
}

func (a *App) wrapToastOnClose(tk *toastTicket) func() {
	return func() {
		if tk.closed {
			return
		}
		tk.closed = true
		if tk.id != "" && a.toastOwners.generations[tk.id] == tk.gen {
			delete(a.toastOwners.counts, tk.id)
		}
		// 过期回调到达时检查归属窗口生命周期：已关闭/卸载的窗口不再执行业务清理回调。
		if !tk.owner.alive() {
			return
		}
		if tk.origClose != nil {
			tk.origClose()
		}
	}
}

func (a *App) enqueueToastInto(queue *[]ui.Toast, owner *toastWindowOwner, t ui.Toast, existing *toastTicket) {
	if queue == nil {
		return
	}
	tickets := a.syncedToastTickets(queue)
	tk := existing
	if tk == nil {
		tk = &toastTicket{id: t.ID, origClose: t.OnClose}
		if t.ID != "" {
			a.toastOwners.counts[t.ID]++
		}
		t.OnClose = a.wrapToastOnClose(tk)
	}
	// 迁移只改变归属和代次，迟到的旧回调不能清掉当前提示的计数。
	tk.owner = owner
	if tk.id != "" {
		a.toastOwners.generations[tk.id]++
		tk.gen = a.toastOwners.generations[tk.id]
	}

	if t.ID != "" {
		for i := range *queue {
			if (*queue)[i].ID == t.ID {
				(*queue)[i] = t
				tickets[i] = tk
				a.toastOwners.pending[queue] = tickets
				a.BumpToastRev()
				return
			}
		}
	}
	*queue = append(*queue, t)
	a.toastOwners.pending[queue] = append(tickets, tk)
	a.BumpToastRev()
}

// PushToast 将提示定向推送至当前聚焦的未关闭独立子窗口，否则入队到主窗口待展示列表。
func (a *App) PushToast(t ui.Toast) {
	for _, sw := range a.SessionWindows {
		if sw != nil && !sw.Closing && sw.Win != nil && sw.Win.IsFocused() {
			a.EnqueueSessionWindowToast(sw, t)
			return
		}
	}
	if a.Host.PushPanelWindowToast != nil && a.Host.PushPanelWindowToast(t) {
		return
	}
	a.EnqueueToast(t)
}

// EnqueueToast 将提示加入主窗口待展示队列，支持按 ID 原地去重累加计数并绑定主窗生命周期。
func (a *App) EnqueueToast(t ui.Toast) {
	a.enqueueToastInto(&a.PendingToasts, a.toastOwnerFor(nil), t, nil)
}

// EnqueueSessionWindowToast 将提示入队至指定独立会话窗（已关闭时回退至主窗），同步触发信号与窗口帧唤醒。
func (a *App) EnqueueSessionWindowToast(sw *SessionPopoutWindow, t ui.Toast) {
	if sw == nil || sw.Closing {
		a.EnqueueToast(t)
		return
	}
	a.EnqueuePopoutToast(sw, &sw.PendingToasts, sw.Win, t)
}

// EnqueuePopoutToast 将提示绑定到已选定的会话窗或面板窗，入队后唤醒该窗口。
func (a *App) EnqueuePopoutToast(ownerKey any, pending *[]ui.Toast, win PopoutWindow, t ui.Toast) {
	a.enqueueToastInto(pending, a.toastOwnerFor(ownerKey), t, nil)
	if win != nil {
		win.Update(func() {})
	}
}

// DrainPopoutToasts 在独立弹出窗关闭前先标记其生命周期结束，并将尚未消费的 Toast 原子迁回主窗（保留既有同 ID 计数不重复累加）。
// 当对应弹出窗未曾挂载或已卸载时立即删除 popouts 映射项，避免永久强引用已关闭窗口；若仍挂载则留待根 ui.OnCleanup 释放。
func (a *App) DrainPopoutToasts(ownerKey any, pending *[]ui.Toast) {
	if ownerKey != nil && a.toastOwners != nil {
		if o, ok := a.toastOwners.popouts[ownerKey]; ok && o != nil {
			o.closing = true
			if !o.mounted {
				delete(a.toastOwners.popouts, ownerKey)
			}
		}
	}
	if pending == nil || len(*pending) == 0 {
		if pending != nil && a.toastOwners != nil {
			delete(a.toastOwners.pending, pending)
		}
		return
	}
	st := a.ensureToastOwnership()
	tickets := a.syncedToastTickets(pending)
	items := append([]ui.Toast(nil), (*pending)...)
	copiedTickets := append([]*toastTicket(nil), tickets...)
	*pending = (*pending)[:0]
	delete(st.pending, pending)

	mainOwner := a.toastOwnerFor(nil)
	for i, t := range items {
		a.enqueueToastInto(&a.PendingToasts, mainOwner, t, copiedTickets[i])
	}
}

// MountPendingToastConsumer 在窗口根作用域挂载待展示 Toast 消费者：仅确认当前窗口仍挂载存活时于 UI 线程消费一次。
func (a *App) MountPendingToastConsumer(c *ui.Context, ownerKey any, pending *[]ui.Toast, allow func() bool) {
	if a == nil || c == nil || pending == nil {
		return
	}
	owner := a.toastOwnerFor(ownerKey)
	if !owner.closing {
		owner.mounted = true
		owner.unmounted = false
	}
	scheduled := false
	ui.OnCleanup(func() {
		owner.mounted = false
		owner.unmounted = true
		if ownerKey != nil && owner.closing && a.toastOwners != nil && a.toastOwners.popouts[ownerKey] == owner {
			delete(a.toastOwners.popouts, ownerKey)
		}
	})
	canRun := func() bool {
		return owner.canConsume() && (allow == nil || allow()) && len(*pending) > 0
	}
	ui.Effect(func() {
		_ = a.WatchToastRev()
		allowed := allow == nil || allow()
		if scheduled || !owner.canConsume() || !allowed || len(*pending) == 0 {
			return
		}
		scheduled = true
		c.Post(func() {
			scheduled = false
			if !ui.Untrack(canRun) {
				return
			}
			items := append([]ui.Toast(nil), (*pending)...)
			*pending = (*pending)[:0]
			if a.toastOwners != nil {
				delete(a.toastOwners.pending, pending)
			}
			for _, t := range items {
				c.AddToast(t)
			}
		})
	})
}

// ReduceMotion 返回当前窗口的减弱动效瞬时快照（视图构建体零 UntrackedRead）；
// WatchReduceMotion 订阅当前窗口的 c.Preferences().ReduceMotion（由窗口装配期 BindWindowMotion 经 c.SetMotion 同步三态偏好）。
// 仅在无活跃窗口上下文的离线/纯逻辑路径中回退到持久化偏好（"on"）。
func (a *App) ReduceMotion() bool      { return a.reduceMotion(false) }
func (a *App) WatchReduceMotion() bool { return a.reduceMotion(true) }
func (a *App) reduceMotion(track bool) bool {
	if c := theme.TryCurrentUI(); c != nil {
		if track {
			return c.Preferences().ReduceMotion
		}
		return ui.Untrack(c.Preferences).ReduceMotion
	}
	return a.Prefs.ReduceMotionMode() == "on"
}

// ChatMaxWidth 返回当前对话主栏内容最大宽度。
func (a *App) ChatMaxWidth() float32 {
	if a.Prefs.WideChat() {
		return kit.ContentWideMaxWidth
	}
	return kit.ContentMaxWidth
}

// ResolvedCodeFont 返回带中文回退链的最终生效代码字体栈。
func (a *App) ResolvedCodeFont() string {
	raw := a.Prefs.CodeFontRaw()
	if raw == "" {
		return "monospace"
	}
	return WithHanFallback(raw)
}

// OpenImageLightbox 在主窗口中打开全屏图片灯箱并关闭主窗口临时弹层。
func (a *App) OpenImageLightbox(images []LightboxImage, index int) {
	a.OpenImageLightboxFor("", images, index)
}

// CloseImageLightbox 关闭主窗口当前图片灯箱。
func (a *App) CloseImageLightbox() {
	if a != nil {
		a.MainWindow().CloseImageLightbox()
	}
}

// BindWindowPopout 将当前渲染窗口的 ui.Context 绑定到独立会话弹出窗口及其 WindowScope，供帧内跨组件识别所在窗口。
func (a *App) BindWindowPopout(sw *SessionPopoutWindow) {
	c := ui.Current()
	if a == nil || sw == nil || c == nil {
		return
	}
	sw.UICtx = c
	scope := sw.EnsureScope(a)
	scope.BindContext(c)
	if a.SessionWindows == nil {
		a.SessionWindows = map[string]*SessionPopoutWindow{}
	}
	if _, ok := a.SessionWindows[sw.SessionID]; !ok {
		a.SessionWindows[sw.SessionID] = sw
	}
	ui.OnCleanup(func() {
		if sw.UICtx == c {
			sw.UICtx = nil
		}
	})
}

// WindowPopout 返回当前渲染窗口绑定的独立会话弹出窗口；主窗口返回 nil。
func (a *App) WindowPopout() *SessionPopoutWindow {
	if a == nil || len(a.SessionWindows) == 0 {
		return nil
	}
	c := theme.TryCurrentUI()
	if c == nil {
		return nil
	}
	for _, sw := range a.SessionWindows {
		if sw != nil && sw.UICtx == c {
			return sw
		}
	}
	return nil
}

// WindowPopoutPane 与 WindowPopoutPaneID 返回当前渲染窗口所属的独立会话窗格及其 ID；主窗口返回空值。
func (a *App) WindowPopoutPane() *ChatPane {
	if sw := a.WindowPopout(); sw != nil {
		return sw.EnsurePane()
	}
	return nil
}
func (a *App) WindowPopoutPaneID() string {
	if cp := a.WindowPopoutPane(); cp != nil {
		return cp.ID
	}
	return ""
}
