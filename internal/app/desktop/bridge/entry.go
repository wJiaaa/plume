// entry.go 定义 bridge 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package bridge

import (
	"plume/internal/app/state"
)

// Host 定义桌面原生桥接（菜单、托盘、窗口按钮与模态门控）所需的最小跨大域回调契约。
type Host struct {
	CloseAllSessionTerminals     func()
	HasDiagnosticsModalOpen      func() bool
	HasExtensionsModalOpen       func() bool
	HasFocusedPopoutWindow       func() bool
	HasMainGitDialog             func() bool
	HasPluginModalOpen           func() bool
	HasSettingsChildOverlay      func() bool
	HasSettingsCommandsOverlay   func() bool
	IsOpenAtLogin                func() bool
	NotifyPopoutWindows          func()
	OnMainWindowFocused          func()
	OpenAboutAndCheckUpdates     func()
	OpenLooseNewChat             func()
	OpenSession                  func(sessionID string)
	RefreshPopoutTitles          func(locale string)
	SaveCurrentSessionPanelState func()
	StartAutoUpdateLoop          func(stopCh <-chan struct{})
	ToggleOpenAtLogin            func(enabled bool)
	TogglePanelKindShortcut      func(kind state.PanelTabKind)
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

// HasBlockingNavModal 非追踪判定是否存在不可被菜单或托盘导航顶掉的阻塞模态弹窗（零信号订阅）。
func HasBlockingNavModal(a *state.App, h *Host, allowSettings, allowCmdK bool) bool {
	return newView(a, h).hasBlockingNavModal(allowSettings, allowCmdK)
}

// WatchBlockingNavModal 无短路订阅主窗口全部模态信号并判定阻塞导航模态，专供响应式追踪闭包使用。
func WatchBlockingNavModal(a *state.App, h *Host, allowSettings, allowCmdK bool) bool {
	return newView(a, h).watchBlockingNavModal(allowSettings, allowCmdK)
}

// HasModalBackdropOpen 非追踪判定主窗口是否存在全屏暗幕模态遮罩（零信号订阅）。
func HasModalBackdropOpen(a *state.App, h *Host) bool {
	return newView(a, h).hasModalBackdropOpen()
}

// WatchModalBackdropOpen 无短路订阅主窗口全部模态信号并判定是否存在暗幕模态遮罩，专供响应式追踪闭包使用。
func WatchModalBackdropOpen(a *state.App, h *Host) bool {
	return newView(a, h).watchModalBackdropOpen()
}

func ToggleSidebarClean(a *state.App) {
	newView(a, nil).toggleSidebarClean()
}
