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
	DataDir, ErrorText         string
	AgentRuntime               AgentRuntimeState
	PendingToasts              []ui.Toast
	Prefs                      prefs.Store
	Providers, PluginProviders []llm.ProviderConfig
	ProviderRegistry           *providers.Registry
	ProviderHTTPClient         *http.Client
	NewProviderModel           func(pane.ComposerModel) agent.Model
	Models                     []pane.ComposerModel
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
	LastChosenThinkingEffort string

	// 声明式插件 UI 表面快照（仅消费不可变 uischema 快照与纯值回调）、零 IPC 插件规则索引、宿主薄外观状态与过渡期换肤工坊 UI 状态
	PluginSurfaces *pluginsurface.State
	PluginRules    pluginrules.Store
	Appearance     AppearanceState

	// 主线程独占的 Toast 窗口所有权与票据状态（零互斥锁）。
	toastOwners *toastOwnershipState
}

// WatchErrorText 响应式订阅应用顶部错误横幅文本。
func (a *App) WatchErrorText() string {
	if a == nil {
		return ""
	}
	return kit.WatchLazySignal(&a.AgentRuntime.errorTextSig, a.ErrorText)
}

// SetErrorText 在主线程更新应用顶部错误横幅文本并同步原生信号。
func (a *App) SetErrorText(text string) {
	if a != nil {
		kit.SetLazySignal(&a.ErrorText, &a.AgentRuntime.errorTextSig, text)
	}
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

// BuildRuntimeConfig 从主线程偏好构造只读运行时配置快照，深拷贝插件显式启停、外部 MCP 授权与工具常驻直曝状态供后台无锁并发读取。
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
