// dialog_ui_state.go 定义设置主弹窗私有状态（滚动、章节激活、遮罩防穿透、重试手风琴、项目分层）与 Host 级子浮层单源响应式聚合方法。
package dialog

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/appearance"
	collabset "plume/internal/app/settings/dialog/collab"
	scriptssettings "plume/internal/app/settings/dialog/scripts"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/settings/storage"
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

// PreserveRuntimeStateFrom 在壳层重接线重建 Host 结构体时保留既有长生命周期私有状态指针与动效轨。
func (h *Host) PreserveRuntimeStateFrom(prev *Host) {
	if h == nil || prev == nil {
		return
	}
	h.ui = prev.ui
	h.scripts = prev.scripts
	h.overlayTrack = prev.overlayTrack
	h.overlayMounted = prev.overlayMounted
	h.afterClosed = prev.afterClosed
	h.prewarmDone = prev.prewarmDone
	h.defaultModels = prev.defaultModels
	h.defaultModelsMemPending = prev.defaultModelsMemPending
	h.personalization = prev.personalization
	h.commands = prev.commands
	h.webSearch = prev.webSearch
	h.memory = prev.memory
	h.usage = prev.usage
	h.worktree = prev.worktree
	h.browser = prev.browser
	h.subagents = prev.subagents
	h.sideChat = prev.sideChat
	h.pluginsView = prev.pluginsView
	h.streaming = prev.streaming
	h.motion = prev.motion
	h.reading = prev.reading
	h.alwaysAllow = prev.alwaysAllow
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

// WatchHasChildOverlay 响应式单源聚合设置域各子页（模型、外观、存储归档、脚本、常规授权、命令、个性化、动效、默认模型与原生扩展页）的子浮层与弹窗打开态。
func (h *Host) WatchHasChildOverlay() bool {
	if h == nil {
		return false
	}
	return h.alwaysAllowOpen() ||
		h.providersHost().WatchHasOverlay() ||
		h.appearanceHost().WatchHasChildOverlay() ||
		h.storageHost().WatchHasChildOverlay() ||
		h.ScriptsState().WatchHasChildOverlay() ||
		h.commandsState().HasChildOverlay() ||
		h.personalizationState().HasChildOverlay() ||
		h.motionState().HasInternalOverlay() ||
		h.defaultModelsState().HasChildOverlay() ||
		h.webSearchState().HasChildOverlay() ||
		h.memoryState().HasChildOverlay() ||
		h.usageState().HasChildOverlay() ||
		h.worktreeState().HasChildOverlay() ||
		h.browserState().HasChildOverlay() ||
		h.subagentsState().HasChildOverlay() ||
		h.sideChatState().HasChildOverlay()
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
	h.closeAlwaysAllow()
	if h.Providers != nil {
		h.Providers.CloseOverlays()
	} else if h.Models != nil && h.Models.Providers != nil {
		h.Models.Providers.CloseOverlays()
	}
	if h.Appearance != nil {
		h.Appearance.CloseTransientOverlays()
	}
	if h.Storage != nil {
		h.Storage.CloseOverlays()
	}
	if h.scripts != nil && h.scripts.HasChildOverlay() {
		h.scripts.ResetOverlays()
		h.scripts.Notify()
	}
	if h.defaultModels != nil {
		h.defaultModels.ClosePickers()
	}
	if h.commands != nil {
		h.commands.ResetOverlays()
	}
	if h.personalization != nil {
		h.personalization.ResetOverlays()
	}
	if h.motion != nil {
		h.motion.CloseInternalOverlay()
	}
	if h.webSearch != nil {
		h.webSearch.ResetOverlays()
	}
	if h.memory != nil {
		h.memory.ResetOverlays()
	}
	if h.usage != nil {
		h.usage.ResetOverlays()
	}
	if h.worktree != nil {
		h.worktree.ResetOverlays()
	}
	if h.browser != nil {
		h.browser.ResetOverlays()
	}
	if h.subagents != nil {
		h.subagents.ResetOverlays()
	}
	if h.sideChat != nil {
		h.sideChat.ResetOverlays()
	}
}

// InvalidateProjectLayers 失效常规设置页项目配置分层扫描缓存并通知响应式刷新。
func InvalidateProjectLayers(h *Host) {
	if h == nil || h.ui == nil {
		return
	}
	h.ui.ProjectLayers.Invalidate()
}
