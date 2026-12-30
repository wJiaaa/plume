// entry.go 定义 appearance 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package appearance

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

// Host 定义外观设置页所需的跨大域回调契约，并持有本域长生命周期私有状态指针。
type Host struct {
	ActiveSkinOverride         func() *theme.SkinOverride
	ActiveStudioSkinInfo       func() (name, base string, ok bool)
	ApplySkinStudioID          func(id *string) bool
	NotifyPopoutWindows        func()
	ResolvedDarkTarget         func() bool
	SetFontSmoothingPreference func(on bool, restartToast string)
	SetThemeSource             func(source mygo.ThemeSource)
	SetWindowVibrancy          func(on bool)

	// fonts 与 ui 仅在主线程读写，私有持有避免 shell 反射接线误检并支持重接线保留。
	fonts *AppearanceFontsState
	ui    *AppearanceUIState
}

// FontsState 返回外观设置页独占的本机字体探测与输入草稿状态指针（首次访问时惰性初始化）。
func (h *Host) FontsState() *AppearanceFontsState {
	if h == nil {
		return &AppearanceFontsState{}
	}
	if h.fonts == nil {
		h.fonts = &AppearanceFontsState{}
	}
	return h.fonts
}

// UIState 返回外观设置页独占的取色器锚点与弹层状态指针（首次访问时惰性初始化）。
func (h *Host) UIState() *AppearanceUIState {
	if h == nil {
		return &AppearanceUIState{}
	}
	if h.ui == nil {
		h.ui = &AppearanceUIState{}
	}
	return h.ui
}

// WatchHasChildOverlay 响应式报告外观设置页是否存在展开中的取色器浮层。
func (h *Host) WatchHasChildOverlay() bool {
	if h == nil {
		return false
	}
	return h.UIState().WatchHasChildOverlay()
}

// HasChildOverlay 非追踪报告外观设置页是否存在展开中的取色器浮层。
func (h *Host) HasChildOverlay() bool {
	if h == nil || h.ui == nil {
		return false
	}
	return h.ui.HasChildOverlay()
}

// CloseTransientOverlays 关闭外观设置页展开中的取色器临时浮层。
func (h *Host) CloseTransientOverlays() {
	if h != nil && h.ui != nil {
		h.ui.CloseTransientOverlays()
	}
}

// PreserveRuntimeStateFrom 在壳层重接线重建 Host 结构体时保留字体探测状态与取色器状态指针。
func (h *Host) PreserveRuntimeStateFrom(prev *Host) {
	if h == nil || prev == nil {
		return
	}
	h.fonts = prev.fonts
	h.ui = prev.ui
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) fontsState() *AppearanceFontsState {
	return a.host.FontsState()
}

func (a *view) uiState() *AppearanceUIState {
	return a.host.UIState()
}

func (a *view) newDarkModeMemo() *ui.Memo[bool] {
	r := theme.Reader()
	return ui.NewMemo(func() bool {
		themePref := a.app.Prefs.Theme()
		_ = a.app.Appearance.SkinRev()
		palDark := r.Get().Dark
		if a.host.ActiveSkinOverride != nil {
			if skin := a.host.ActiveSkinOverride(); skin != nil {
				return skin.Dark
			}
		}
		switch mygo.ThemeSource(themePref) {
		case mygo.ThemeDark:
			return true
		case mygo.ThemeLight:
			return false
		default:
			if palDark {
				return true
			}
			if a.host.ResolvedDarkTarget != nil {
				return a.host.ResolvedDarkTarget()
			}
			return false
		}
	})
}

func (a *view) activeStudioSkinInfo() (string, string, bool) {
	if a.host.ActiveStudioSkinInfo == nil {
		return "", "", false
	}
	return a.host.ActiveStudioSkinInfo()
}

func (a *view) applySkinStudioID(id *string) bool {
	if a.host.ApplySkinStudioID == nil {
		return false
	}
	return a.host.ApplySkinStudioID(id)
}

func (a *view) notifyPopoutWindows() {
	if a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
}

func (a *view) setThemeSource(source mygo.ThemeSource) {
	if a.host.SetThemeSource != nil {
		a.host.SetThemeSource(source)
	}
}

func (a *view) savePreferences() {
	a.app.SavePreferences()
	a.notifyPopoutWindows()
}

// BuildAppearancePage 渲染「设置 › 外观」页面。
func BuildAppearancePage(a *state.App, h *Host) {
	newView(a, h).buildAppearancePage()
}
