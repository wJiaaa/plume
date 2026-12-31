// entry.go 定义 bridge 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package bridge

import (
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)

// Host 定义桌面原生桥接（菜单、托盘、窗口按钮与模态门控）所需的最小跨大域回调契约。
type Host struct {
	AbortIntroOverlay            func(reason string)
	CloseAllSessionTerminals     func()
	HasAnnotateModalOpen         func() bool
	HasDiagnosticsModalOpen      func() bool
	HasExtensionsModalOpen       func() bool
	HasFocusedPopoutWindow       func() bool
	HasMainGitDialog             func() bool
	HasPluginModalOpen           func() bool
	HasSettingsChildOverlay      func() bool
	HasSettingsModalOverlay      func() bool
	IsFoxIntroActive             func() bool
	KeepIntroOnActivate          func() bool
	IsOpenAtLogin                func() bool
	OnMainWindowFocused          func()
	OpenAboutAndCheckUpdates     func()
	OpenLooseNewChat             func()
	OpenSession                  func(sessionID string)
	RefreshPopoutTitles          func(locale string)
	SaveCurrentSessionPanelState func()
	StartAutoUpdateLoop          func(stopCh <-chan struct{})
	ToggleOpenAtLogin            func(enabled bool)
	TogglePanelKindShortcut      func(kind statewf.PanelTabKind)
	WatchArchivedClearConfirm    func() bool
	WatchKnowledgeDialog         func() bool
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func callBool(fn func() bool) bool {
	return fn != nil && fn()
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func BuildWindowsCaptionButtons(a *state.App, h *Host, height float32) {
	newView(a, h).buildWindowsCaptionButtons(height)
}

// BuildWindowsCaptionButtonsForLive 渲染响应式压暗与最大化态的 Windows 自绘窗口控制按钮（每枚宽 46px），供零重建弹出窗使用。
func BuildWindowsCaptionButtonsForLive(a *state.App, h float32, keyPrefix string, dimmedFn, maximizedFn func() bool, onMin, onMax, onClose func()) {
	newView(a, nil).buildWindowsCaptionButtonsForLive(h, keyPrefix, dimmedFn, maximizedFn, onMin, onMax, onClose)
}

func ChangeLocale(a *state.App, tag string) {
	newView(a, nil).changeLocale(tag)
}

func CurrentChosenLocale(a *state.App) string {
	return newView(a, nil).currentChosenLocale()
}

// ResolveMainModalState 非追踪单点派生主窗口当前类型化模态事实快照（零信号订阅）。
func ResolveMainModalState(a *state.App, h *Host) MainModalState {
	return newView(a, h).mainModalState()
}

// WatchMainModalState 按当前活跃模态分支动态收集依赖并单点派生主窗口类型化模态事实快照，专供响应式追踪闭包使用。
func WatchMainModalState(a *state.App, h *Host) MainModalState {
	return newView(a, h).watchMainModalState()
}

// HasBlockingNavModal 非追踪判定是否存在不可被菜单或托盘导航顶掉的阻塞模态弹窗（零信号订阅）。
func HasBlockingNavModal(a *state.App, h *Host, allowSettings, allowCmdK bool) bool {
	return ResolveMainModalState(a, h).BlocksNav(allowSettings, allowCmdK)
}

// HasModalBackdropOpen 非追踪判定主窗口是否存在全屏暗幕模态遮罩（零信号订阅）。
func HasModalBackdropOpen(a *state.App, h *Host) bool {
	return ResolveMainModalState(a, h).HasBackdrop()
}

func ToggleSidebarClean(a *state.App) {
	newView(a, nil).toggleSidebarClean()
}
