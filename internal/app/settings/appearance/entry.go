// entry.go 定义 appearance 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package appearance

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义外观设置页所需的跨大域回调契约，取代对全局 state.Bus 的依赖。
type Host struct {
	ActiveSkinOverride         func() *theme.SkinOverride
	ActiveStudioSkinInfo       func(m locales.Messages) (name, base string, ok bool)
	ApplySkinStudioID          func(id *string) bool
	NotifyPopoutWindows        func()
	OpenSkinStudio             func()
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
	*state.App
	host *Host
}

type appearanceRev struct {
	settings uint64
	theme    uint64
}

func (a *view) appearanceRevision() appearanceRev {
	return appearanceRev{
		settings: a.Signals.Watch(kit.DomainSettings),
		theme:    a.Signals.Watch(kit.DomainTheme),
	}
}

func watchAppearanceSignal[T comparable](a *view, read func() T) *ui.Signal[T] {
	sig := ui.NewSignal(read())
	firstSync := true
	ui.Watch(a.appearanceRevision, func(_, _ appearanceRev) {
		if firstSync {
			firstSync = false
			return
		}
		if next := read(); sig.Peek() != next {
			sig.Set(next)
		}
	})
	return sig
}

func (a *view) activeStudioSkinInfo(m locales.Messages) (string, string, bool) {
	if a.host.ActiveStudioSkinInfo == nil {
		return "", "", false
	}
	return a.host.ActiveStudioSkinInfo(m)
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

func (a *view) saveAndNotify(domains ...kit.UIDomain) {
	a.SavePreferences()
	a.notifyPopoutWindows()
	if len(domains) == 0 {
		a.Signals.Notify(kit.DomainSettings, kit.DomainTheme)
		return
	}
	a.Signals.Notify(domains...)
}

// BuildAppearancePage 渲染「设置 › 外观」页面。
func BuildAppearancePage(a *state.App, h *Host, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildAppearancePage(m)
}
