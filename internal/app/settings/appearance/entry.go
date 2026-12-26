// entry.go 定义 appearance 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package appearance

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义外观设置页所需的跨大域回调契约，取代对全局 state.Bus 的依赖。
type Host struct {
	ActiveSkinOverride         func() *theme.SkinOverride
	ActiveStudioSkinInfo       func() (name, base string, ok bool)
	ApplySkinStudioID          func(id *string) bool
	NotifyPopoutWindows        func()
	ResolvedDarkTarget         func() bool
	SetFontSmoothingPreference func(on bool, restartToast string)
	SetThemeSource             func(source mygo.ThemeSource)
	SetWindowVibrancy          func(on bool)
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

// watchDerivedSignal 仅订阅 read 实际访问的细粒度偏好信号，值变化时才差量同步派生控件信号，避免跨控件串扰。
func watchDerivedSignal[T comparable](read func() T) *ui.Signal[T] {
	sig := ui.NewSignal(ui.Untrack(read))
	firstSync := true
	ui.Watch(read, func(next, _ T) {
		if firstSync {
			firstSync = false
			return
		}
		if sig.Peek() != next {
			sig.Set(next)
		}
	})
	return sig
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
func BuildAppearancePage(a *state.App, h *Host, m locales.Messages) {
	newView(a, h).buildAppearancePage(m)
}
