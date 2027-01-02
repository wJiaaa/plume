// app.go 定义 Plume 主线程 UI 状态内核 App 骨架、全局错误横幅、活跃会话提交、偏好持久化与全局显示参数访问。
package state

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/core/session"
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
	DataDir                    string
	errorText                  string
	AgentRuntime               AgentRuntimeState
	PendingToasts              []ui.Toast
	Prefs                      prefs.Store
	Providers, PluginProviders []llm.ProviderConfig
	ProviderRegistry           *providers.Registry
	ProviderHTTPClient         *http.Client
	NewProviderModel           func(pane.ComposerModel) agent.Model
	models                     []pane.ComposerModel
	modelCatalogRev            *ui.Signal[uint64]
	ProjectModelOverrideFor    func(cwd string) ProjectModelOverride
	modelIdx                   int

	// 会话摘要、正式视图登记、草稿归属和导航历史由 session_collections.go 在主线程统一变更。
	Sessions   []session.Summary
	projects   []project.Project
	Views      map[string]*SessionView
	draft      *SessionView
	drafts     map[DraftTarget]SessionDraft
	CurrentID  string
	history    []string
	historyIdx int

	// panelScope 是插件独立页借给右侧面板的作用域：非 nil 时面板跟随它而不是 CurrentID，见 PanelSessionID。
	panelScope *PanelScope

	// 侧栏与主内容列宽布局
	SidebarOpen         bool
	SessionList         SessionListState
	ChatTitleMenuHandle ui.Element
	ChatPaneHandle      ui.Element
	ChatSplit           ChatSplitState
	SplitStage          *pane.SplitController

	// 命名子域状态（显式命名字段，取消匿名嵌入；窗口/窗格级浮层收敛在 windows[*WindowScope]）
	Host           HostBridgeState
	HostRuntime    HostRuntimeState
	Workspace      WorkspaceUIState
	SessionWindows map[string]*SessionPopoutWindow
	Settings       SettingsUIState
	Composer       ComposerUIState
	windows        map[string]*WindowScope

	// 用户最近一次在输入框显式选择的思考档位：跨窗格、跨新会话记忆，供草稿与无显式档位的新会话继承；不改写全局默认偏好。
	lastChosenThinkingEffort string

	// 声明式插件 UI 表面快照（仅消费不可变 uischema 快照与纯值回调）、零 IPC 插件规则索引、宿主薄外观状态与过渡期换肤工坊 UI 状态
	PluginSurfaces *pluginsurface.State
	PluginRules    pluginrules.Store
	Appearance     AppearanceState

	// 主线程独占的 Toast 窗口所有权与票据状态（零互斥锁）。
	toastOwners *toastOwnershipState
}

// ErrorText 返回应用顶部错误横幅当前文本（非追踪只读）。
func (a *App) ErrorText() string {
	if a == nil {
		return ""
	}
	return a.errorText
}

// WatchErrorText 响应式订阅应用顶部错误横幅文本。
func (a *App) WatchErrorText() string {
	if a == nil {
		return ""
	}
	return kit.WatchLazySignal(&a.AgentRuntime.errorTextSig, a.errorText)
}

// SetErrorText 在主线程更新应用顶部错误横幅文本并同步原生信号。
func (a *App) SetErrorText(text string) {
	if a != nil {
		kit.SetLazySignal(&a.errorText, &a.AgentRuntime.errorTextSig, text)
	}
}

// Models 返回当前已装配的可选模型目录切片（主线程只读，禁止调用方原地修改）。
func (a *App) Models() []pane.ComposerModel {
	if a == nil {
		return nil
	}
	return a.models
}

// ReplaceModels 在主线程原子替换可选模型目录并递增模型目录修订号。
func (a *App) ReplaceModels(models []pane.ComposerModel) {
	if a == nil {
		return
	}
	a.models = models
	a.BumpModelCatalogRev()
}

// ModelIdx 返回当前全局选中模型下标（非追踪只读）。
func (a *App) ModelIdx() int {
	if a == nil {
		return 0
	}
	return a.modelIdx
}

// SetModelIdx 在主线程更新全局选中模型下标并递增模型目录修订号。
func (a *App) SetModelIdx(idx int) {
	if a == nil {
		return
	}
	a.modelIdx = idx
	a.BumpModelCatalogRev()
}

// LastChosenThinkingEffort 返回最近一次用户显式选择的思考档位（主线程只读）。
func (a *App) LastChosenThinkingEffort() string {
	if a == nil {
		return ""
	}
	return a.lastChosenThinkingEffort
}

// SetLastChosenThinkingEffort 在主线程更新跨新会话继承的最近显式思考档位。
func (a *App) SetLastChosenThinkingEffort(effort string) {
	if a == nil {
		return
	}
	a.lastChosenThinkingEffort = effort
}

// CommitActiveSession 在主线程发布当前会话，通知宿主前先同步后台读取的快照。
func (a *App) CommitActiveSession(sessionID string) {
	changed := a.CurrentID != sessionID
	a.CurrentID = sessionID
	if sessionID != "" {
		a.TouchSessionView(sessionID)
	}
	a.RT.setCurrentSessionID(sessionID)
	if changed && a.Host.OnSessionChanged != nil {
		a.Host.OnSessionChanged(sessionID)
	}
}

// FlushDB 阻塞等待此前提交至 Data.DBWriter 的全部串行写库任务执行完毕。
func (r *Runtime) FlushDB() {
	if r != nil && r.Data != nil {
		r.Data.FlushDB()
	}
}

// TriggerMediaGC 将最新活跃草稿媒体保留集合提交给防抖单工作协程执行孤儿媒体清理。
func (r *Runtime) TriggerMediaGC(keep map[string]bool) {
	if r != nil && r.Data != nil {
		r.Data.TriggerMediaGC(keep)
	}
}

// OnSessionStopped 在会话被用户停止时同步通知协作中枢与子任务追踪器（零锁委托）。
func (r *Runtime) OnSessionStopped(sessionID string) {
	if r != nil && r.Collab != nil {
		r.Collab.OnSessionStopped(sessionID)
	}
}

// OnSessionArchived 在会话归档时结清协作中枢投递与来信账本（零锁委托）。
func (r *Runtime) OnSessionArchived(sessionID string) {
	if r != nil && r.Collab != nil {
		r.Collab.OnSessionArchived(sessionID)
	}
}

// OnSessionDeleted 在会话永久删除时清理全部协作、审批认领与流控运行态（零锁委托）。
func (r *Runtime) OnSessionDeleted(sessionID string) {
	if r != nil && r.Collab != nil {
		r.Collab.OnSessionDeleted(sessionID)
	}
}

// RuntimeConfig 是主线程单向发布给后台协程的只读配置快照，作为两域之间唯一的运行期热读配置通道。
type RuntimeConfig struct {
	RetryPolicy                llm.RetryPolicy
	pluginEnabled              map[string]bool
	pluginSessionManageGranted map[string]bool
	pluginExternalMCPGranted   map[string]bool
	pluginToolsPinned          map[string]bool
	nativeUIDisabled           bool
	spawnOffersDisabled        bool
	spawnDismissedIDs          []string
	sideChatDefaultModel       string
	imageModel                 string
}

// IsPluginEnabled 查询配置快照中指定插件的显式启停状态；未显式记录时回退到 defaultEnabled。
func (c RuntimeConfig) IsPluginEnabled(id string, defaultEnabled bool) bool {
	if enabled, ok := c.pluginEnabled[strings.TrimSpace(id)]; ok {
		return enabled
	}
	return defaultEnabled
}

// IsPluginSessionManageGranted 查询配置快照中指定插件是否已持久化会话管理（session.manage）显式授权。
func (c RuntimeConfig) IsPluginSessionManageGranted(id string) bool {
	return c.pluginSessionManageGranted[strings.TrimSpace(id)]
}

// IsPluginExternalMCPGranted 查询配置快照中指定插件是否已持久化外部托管 MCP 显式授权。
func (c RuntimeConfig) IsPluginExternalMCPGranted(id string) bool {
	return c.pluginExternalMCPGranted[strings.TrimSpace(id)]
}

// IsPluginToolsPinned 查询配置快照中指定外部插件是否已开启工具常驻直曝。
func (c RuntimeConfig) IsPluginToolsPinned(id string) bool {
	return c.pluginToolsPinned[strings.TrimSpace(id)]
}

// IsSpawnOffersEnabled 查询配置快照中是否启用「另开会话前先问我」（零值缺省开启）。
func (c RuntimeConfig) IsSpawnOffersEnabled() bool {
	return !c.spawnOffersDisabled
}

// SpawnDismissedProposalIDs 返回配置快照中已忽略建议卡 ID 列表的独立拷贝，防止调用方篡改快照。
func (c RuntimeConfig) SpawnDismissedProposalIDs() []string {
	return slices.Clone(c.spawnDismissedIDs)
}

// SideChatDefaultModel 返回配置快照中的侧边聊天默认模型 ID（空串表示跟随当前主会话）。
func (c RuntimeConfig) SideChatDefaultModel() string {
	return c.sideChatDefaultModel
}

// ImageModel 返回配置快照中的全局默认生图模型 ID（空串表示未显式指定）。
func (c RuntimeConfig) ImageModel() string {
	return c.imageModel
}

// BuildRuntimeConfig 从主线程偏好构造只读运行时配置快照，深拷贝插件显式启停、会话管理授权、外部 MCP 授权与工具常驻直曝状态供后台无锁并发读取。
func BuildRuntimeConfig(p prefs.Preferences) RuntimeConfig {
	cfg := RuntimeConfig{RetryPolicy: p.ResolvedRetryPolicy(), nativeUIDisabled: !p.IsNativeUIEnabled()}
	cfg.spawnOffersDisabled = !p.IsSpawnOffersEnabled()
	cfg.spawnDismissedIDs = slices.Clone(p.SpawnDismissedProposalIDs)
	cfg.sideChatDefaultModel = strings.TrimSpace(p.SideChatDefaultModel)
	cfg.imageModel = strings.TrimSpace(p.ImageModel)
	if len(p.Plugins) == 0 {
		return cfg
	}
	enabled := make(map[string]bool, len(p.Plugins))
	sessionManage := make(map[string]bool)
	extMCP := make(map[string]bool)
	toolsPinned := make(map[string]bool)
	for id, pref := range p.Plugins {
		key := strings.TrimSpace(id)
		if key == "" {
			continue
		}
		if pref.Enabled != nil {
			enabled[key] = *pref.Enabled
		}
		if pref.SessionManageGranted != nil && *pref.SessionManageGranted {
			sessionManage[key] = true
		}
		if pref.ExternalMCPGranted != nil && *pref.ExternalMCPGranted {
			extMCP[key] = true
		}
		if pref.ToolsPinned != nil && *pref.ToolsPinned {
			toolsPinned[key] = true
		}
	}
	if len(enabled) > 0 {
		cfg.pluginEnabled = enabled
	}
	if len(sessionManage) > 0 {
		cfg.pluginSessionManageGranted = sessionManage
	}
	if len(extMCP) > 0 {
		cfg.pluginExternalMCPGranted = extMCP
	}
	if len(toolsPinned) > 0 {
		cfg.pluginToolsPinned = toolsPinned
	}
	return cfg
}

// SyncRuntimeConfig 将主线程当前偏好单向同步发布为后台协程可读的只读运行时配置快照。
func (a *App) SyncRuntimeConfig() {
	if a != nil && a.RT != nil {
		a.RT.PublishConfig(BuildRuntimeConfig(a.Prefs.Snapshot()))
	}
}

// PublishConfig 向后台协程单向发布最新的只读运行时配置快照。
func (r *Runtime) PublishConfig(cfg RuntimeConfig) {
	if r == nil {
		return
	}
	snap := cfg
	r.config.Store(&snap)
}

// Config 读取最近一次由主线程发布的运行时只读配置快照。
func (r *Runtime) Config() RuntimeConfig {
	if r != nil {
		if p := r.config.Load(); p != nil {
			return *p
		}
	}
	return RuntimeConfig{RetryPolicy: llm.DefaultRetryPolicy()}
}

// RetryPolicy 返回当前生效的全局重试策略快照。
func (r *Runtime) RetryPolicy() llm.RetryPolicy {
	return r.Config().RetryPolicy
}

func (r *Runtime) setCurrentSessionID(id string) {
	if r == nil {
		return
	}
	r.currentSessionID.Store(id)
}

// CurrentSessionID 无锁读取最近一次由主线程发布的当前活跃会话 ID；未设置或零值 Runtime 返回空串。
func (r *Runtime) CurrentSessionID() string {
	if r == nil {
		return ""
	}
	if v, ok := r.currentSessionID.Load().(string); ok {
		return v
	}
	return ""
}

// Closed 返回在 Runtime.Close 开始关停时关闭的信号通道；零值 Runtime 返回 nil。
func (r *Runtime) Closed() <-chan struct{} {
	if r == nil || r.UI == nil {
		return nil
	}
	return r.UI.Closed()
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
	return prefs.WithHanFallback(raw)
}
