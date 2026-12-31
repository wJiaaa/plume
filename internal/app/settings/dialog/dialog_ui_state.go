// dialog_ui_state.go 定义设置主弹窗私有状态（滚动、章节激活、遮罩防穿透、重试手风琴、项目分层）与 Host 级子浮层单源响应式聚合方法。
package dialog

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/appearance"
	browserset "plume/internal/app/settings/dialog/browser"
	collabset "plume/internal/app/settings/dialog/collab"
	scriptssettings "plume/internal/app/settings/dialog/scripts"
	subagentset "plume/internal/app/settings/dialog/subagents"
	usageset "plume/internal/app/settings/dialog/usage"
	worktreeset "plume/internal/app/settings/dialog/worktree"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/settings/storage"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/project"
)

func ensureDialogRevSignal(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

func bumpDialogRevSignal(slot **ui.Signal[uint64]) {
	sig := ensureDialogRevSignal(slot)
	sig.Set(sig.Peek() + 1)
}

func watchDialogLazySignal[T comparable](sig **ui.Signal[T], cur T) T {
	if *sig == nil {
		*sig = ui.NewSignal(cur)
	}
	return (*sig).Get()
}

func setDialogLazySignal[T comparable](dst *T, sig **ui.Signal[T], next T) bool {
	changed := *dst != next
	*dst = next
	if *sig != nil && (*sig).Peek() != next {
		(*sig).Set(next)
	}
	return changed
}

// SettingsOverlayState 追踪设置浮层的打开边沿、遮罩防穿透锁存与焦点阶段。
type SettingsOverlayState struct {
	WasOpen               bool
	FocusStage            uint8
	SuppressBackdropPress bool
}

// ProjectLayerCard 描述常规设置页顶部展示的单条项目级配置覆写卡片。
type ProjectLayerCard struct {
	Name string
	Cfg  project.ProjectConfig
}

// ProjectLayersState 保存常规设置页异步扫描项目配置覆写的结果与修订号信号（主线程零锁）。
type ProjectLayersState struct {
	Loaded  bool
	Loading bool
	Gen     int
	Sig     uint64
	Items   []ProjectLayerCard
	rev     *ui.Signal[uint64]
}

// WatchRev 响应式订阅项目配置分层扫描结果的变更修订号。
func (s *ProjectLayersState) WatchRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureDialogRevSignal(&s.rev).Get()
}

// BumpRev 在主线程递增项目配置分层修订号。
func (s *ProjectLayersState) BumpRev() {
	if s != nil {
		bumpDialogRevSignal(&s.rev)
	}
}

// Invalidate 失效项目配置分层缓存并推进修订号，触发常规设置页重新扫描。
func (s *ProjectLayersState) Invalidate() {
	if s == nil {
		return
	}
	s.Loaded = false
	s.BumpRev()
}

// DialogUIState 保存设置主弹窗私有的滚动、分组激活标记、遮罩锁存、重试手风琴与项目分层状态（主线程零锁）。
type DialogUIState struct {
	SettingsScroll                *ui.ScrollState
	SettingsGeneralActive         bool
	SettingsPersonalizationActive bool
	SettingsCommandsActive        bool
	SettingsPluginsActive         bool
	SettingsOverlay               SettingsOverlayState
	RetryOpenKind                 llm.FailureKind
	ProjectLayers                 ProjectLayersState

	retryOpenKindSig *ui.Signal[llm.FailureKind]
}

// ScrollState 惰性返回设置主内容区的滚动状态指针。
func (s *DialogUIState) ScrollState() *ui.ScrollState {
	if s == nil {
		return nil
	}
	return kit.EnsureScroll(&s.SettingsScroll)
}

// ScrollToTop 将设置主内容区滚动位置复位到顶部（若滚动状态已创建）。
func (s *DialogUIState) ScrollToTop() {
	if s != nil && s.SettingsScroll != nil {
		s.SettingsScroll.ScrollTo(0, 0)
	}
}

// WatchRetryOpenKind 响应式订阅自动重试策略手风琴当前展开的失败分类。
func (s *DialogUIState) WatchRetryOpenKind() llm.FailureKind {
	if s == nil {
		return ""
	}
	return watchDialogLazySignal(&s.retryOpenKindSig, s.RetryOpenKind)
}

// SetRetryOpenKind 在主线程更新自动重试手风琴展开项并同步原生信号。
func (s *DialogUIState) SetRetryOpenKind(kind llm.FailureKind) {
	if s != nil {
		setDialogLazySignal(&s.RetryOpenKind, &s.retryOpenKindSig, kind)
	}
}

// UIState 返回绑定在设置主弹窗宿主上的私有 UI 状态指针（首次访问时惰性初始化）。
func (h *Host) UIState() *DialogUIState {
	if h == nil {
		return &DialogUIState{}
	}
	if h.ui == nil {
		h.ui = &DialogUIState{}
	}
	return h.ui
}

// ScriptsState 返回绑定在设置主弹窗宿主上的项目脚本设置页状态指针（首次访问时惰性初始化）。
func (h *Host) ScriptsState() *scriptssettings.ScriptsSettingsState {
	if h == nil {
		st := &scriptssettings.ScriptsSettingsState{}
		st.EnsureInit()
		return st
	}
	if h.scripts == nil {
		h.scripts = &scriptssettings.ScriptsSettingsState{}
	}
	h.scripts.EnsureInit()
	return h.scripts
}

func (h *Host) providersHost() *setproviders.Host {
	if h == nil {
		return &setproviders.Host{}
	}
	if h.Providers != nil {
		return h.Providers
	}
	if h.Models != nil && h.Models.Providers != nil {
		return h.Models.Providers
	}
	h.Providers = &setproviders.Host{}
	return h.Providers
}

func (h *Host) appearanceHost() *appearance.Host {
	if h == nil {
		return &appearance.Host{}
	}
	if h.Appearance == nil {
		h.Appearance = &appearance.Host{}
	}
	return h.Appearance
}

func (h *Host) storageHost() *storage.Host {
	if h == nil {
		return &storage.Host{}
	}
	if h.Storage == nil {
		h.Storage = &storage.Host{}
	}
	return h.Storage
}

func (h *Host) sideChatState() *collabset.SideChatState {
	if h == nil {
		return &collabset.SideChatState{}
	}
	if h.sideChat == nil {
		h.sideChat = &collabset.SideChatState{}
	}
	return h.sideChat
}

type settingsChildOverlayEntry struct {
	name        string
	section     statenav.SettingsSectionID
	pluginID    string
	alwaysWatch bool // 在 hasSettingsChildOverlayMode 中跨分栏全局监测（如外观取色器与存储归档弹窗）
	watch       func(h *Host, blockingOnly bool) bool
	close       func(h *Host)
}

// settingsChildOverlayRegistry 是设置域全部 16 页子浮层检测与关闭逻辑的单一事实源注册表。
var settingsChildOverlayRegistry = [...]settingsChildOverlayEntry{
	{
		name:    "always-allow",
		section: statenav.SecGeneral,
		watch:   func(h *Host, _ bool) bool { return h.alwaysAllowOpen() },
		close:   func(h *Host) { h.closeAlwaysAllow() },
	},
	{
		name:    "providers",
		section: statenav.SecModels,
		watch:   func(h *Host, _ bool) bool { return h.providersHost().WatchHasOverlay() },
		close: func(h *Host) {
			if h.Providers != nil {
				h.Providers.CloseOverlays()
			} else if h.Models != nil && h.Models.Providers != nil {
				h.Models.Providers.CloseOverlays()
			}
		},
	},
	{
		name:        "appearance",
		section:     statenav.SecAppearance,
		alwaysWatch: true,
		watch:       func(h *Host, _ bool) bool { return h.appearanceHost().WatchHasChildOverlay() },
		close: func(h *Host) {
			if h.Appearance != nil {
				h.Appearance.CloseTransientOverlays()
			}
		},
	},
	{
		name:        "storage",
		section:     statenav.SecStorage,
		alwaysWatch: true,
		watch:       func(h *Host, _ bool) bool { return h.storageHost().WatchHasChildOverlay() },
		close: func(h *Host) {
			if h.Storage != nil {
				h.Storage.CloseOverlays()
			}
		},
	},
	{
		name:    "scripts",
		section: statenav.SecScripts,
		watch:   func(h *Host, _ bool) bool { return h.ScriptsState().WatchHasChildOverlay() },
		close: func(h *Host) {
			if h.scripts != nil && h.scripts.HasChildOverlay() {
				h.scripts.ResetOverlays()
				h.scripts.Notify()
			}
		},
	},
	{
		name:    "commands",
		section: statenav.SecCommands,
		watch:   func(h *Host, _ bool) bool { return h.commandsState().HasChildOverlay() },
		close: func(h *Host) {
			if h.commands != nil {
				h.commands.ResetOverlays()
			}
		},
	},
	{
		name:    "personalization",
		section: statenav.SecPersonalization,
		watch:   func(h *Host, _ bool) bool { return h.personalizationState().HasChildOverlay() },
		close: func(h *Host) {
			if h.personalization != nil {
				h.personalization.ResetOverlays()
			}
		},
	},
	{
		name:    "motion",
		section: statenav.SecMotion,
		watch:   func(h *Host, _ bool) bool { return h.motionState().HasInternalOverlay() },
		close: func(h *Host) {
			if h.motion != nil {
				h.motion.CloseInternalOverlay()
			}
		},
	},
	{
		name:    "default-models",
		section: statenav.SecDefaultModels,
		watch:   func(h *Host, _ bool) bool { return h.defaultModelsState().HasChildOverlay() },
		close: func(h *Host) {
			if h.defaultModels != nil {
				h.defaultModels.ClosePickers()
			}
		},
	},
	{
		name:    "websearch",
		section: statenav.SecWebSearch,
		watch:   func(h *Host, _ bool) bool { return h.webSearchState().HasChildOverlay() },
		close: func(h *Host) {
			if h.webSearch != nil {
				h.webSearch.ResetOverlays()
			}
		},
	},
	{
		name:    "memory",
		section: statenav.SecMemory,
		watch:   func(h *Host, _ bool) bool { return h.memoryState().HasChildOverlay() },
		close: func(h *Host) {
			if h.memory != nil {
				h.memory.ResetOverlays()
			}
		},
	},
	{
		name:     "usage",
		section:  statenav.SecUsage,
		pluginID: usageset.PluginID,
		watch: func(h *Host, blockingOnly bool) bool {
			return !blockingOnly && h.usageState().HasChildOverlay()
		},
		close: func(h *Host) {
			if h.usage != nil {
				h.usage.ResetOverlays()
			}
		},
	},
	{
		name:     "worktree",
		section:  statenav.SecWorktree,
		pluginID: worktreeset.PluginID,
		watch:    func(h *Host, _ bool) bool { return h.worktreeState().HasChildOverlay() },
		close: func(h *Host) {
			if h.worktree != nil {
				h.worktree.ResetOverlays()
			}
		},
	},
	{
		name:     "browser",
		section:  statenav.SecBrowser,
		pluginID: browserset.PluginID,
		watch:    func(h *Host, _ bool) bool { return h.browserState().HasChildOverlay() },
		close: func(h *Host) {
			if h.browser != nil {
				h.browser.ResetOverlays()
			}
		},
	},
	{
		name:     "subagents",
		section:  statenav.SecAgents,
		pluginID: subagentset.PluginID,
		watch:    func(h *Host, _ bool) bool { return h.subagentsState().HasChildOverlay() },
		close: func(h *Host) {
			if h.subagents != nil {
				h.subagents.ResetOverlays()
			}
		},
	},
	{
		name:     "sidechat",
		pluginID: collabset.SideChatPluginID,
		watch:    func(h *Host, _ bool) bool { return h.sideChatState().HasChildOverlay() },
		close: func(h *Host) {
			if h.sideChat != nil {
				h.sideChat.ResetOverlays()
			}
		},
	},
}

// watchSectionChildOverlay 仅针对当前活动分栏（或插件详情页选中插件）建立窄响应式订阅，避免非活动分栏信号唤醒设置外层 Memo。
func (h *Host) watchSectionChildOverlay(sec statenav.SettingsSectionID, pluginID string, blockingOnly bool) bool {
	if h == nil {
		return false
	}
	for i := range settingsChildOverlayRegistry {
		e := &settingsChildOverlayRegistry[i]
		if e.alwaysWatch {
			continue
		}
		if sec == statenav.SecPlugins {
			if pluginID != "" && e.pluginID == pluginID {
				return e.watch(h, blockingOnly)
			}
			continue
		}
		if e.section != "" && e.section == sec {
			return e.watch(h, blockingOnly)
		}
	}
	return false
}

// watchGlobalChildOverlays 监测需跨分栏始终保持活跃订阅的子浮层（外观取色器与存储归档确认/日历）。
func (h *Host) watchGlobalChildOverlays(blockingOnly bool) bool {
	if h == nil {
		return false
	}
	for i := range settingsChildOverlayRegistry {
		e := &settingsChildOverlayRegistry[i]
		if e.alwaysWatch && e.watch(h, blockingOnly) {
			return true
		}
	}
	return false
}

// closeNativePluginChildOverlays 收起由原生扩展插件详情页共享的子浮层（用量、工作树、浏览器、子智能体、侧聊）。
func (h *Host) closeNativePluginChildOverlays() {
	if h == nil {
		return
	}
	for i := range settingsChildOverlayRegistry {
		if settingsChildOverlayRegistry[i].pluginID != "" {
			settingsChildOverlayRegistry[i].close(h)
		}
	}
}

// WatchHasChildOverlay 响应式单源聚合设置域各子页（模型、外观、存储归档、脚本、常规授权、命令、个性化、动效、默认模型与原生扩展页）的子浮层与弹窗打开态。
func (h *Host) WatchHasChildOverlay() bool {
	if h == nil {
		return false
	}
	for i := range settingsChildOverlayRegistry {
		if settingsChildOverlayRegistry[i].watch(h, false) {
			return true
		}
	}
	return false
}

// HasChildOverlay 非追踪报告设置域是否存在任一未关闭的子浮层或弹窗（与 WatchHasChildOverlay 同源）。
func (h *Host) HasChildOverlay() bool {
	return ui.Untrack(h.WatchHasChildOverlay)
}

// CloseChildOverlays 在主线程统一关闭设置域内各子页的全部子浮层、菜单与确认弹窗。
func (h *Host) CloseChildOverlays() {
	if h == nil {
		return
	}
	for i := range settingsChildOverlayRegistry {
		settingsChildOverlayRegistry[i].close(h)
	}
}

// InvalidateProjectLayers 失效常规设置页项目配置分层扫描缓存并通知响应式刷新。
func InvalidateProjectLayers(h *Host) {
	if h == nil || h.ui == nil {
		return
	}
	h.ui.ProjectLayers.Invalidate()
}
