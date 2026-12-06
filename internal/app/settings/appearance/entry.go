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
	ActiveStudioSkinInfo       func(m locales.Messages) (name, base string, ok bool)
	ApplySkinStudioID          func(id *string) bool
	NotifyPopoutWindows        func()
	OpenSkinStudio             func(c *ui.Context)
	ResolvedDarkTarget         func(c *ui.Context) bool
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

func (a *view) activeStudioSkinInfo(m locales.Messages) (string, string, bool) {
	if a.host.ActiveStudioSkinInfo == nil {
		return "", "", false
	}
	return a.host.ActiveStudioSkinInfo(m)
}

func (a *view) notifyPopoutWindows() {
	if a.host.NotifyPopoutWindows != nil {
		a.host.NotifyPopoutWindows()
	}
}

// BuildAppearancePage 渲染「设置 › 外观」页面。
func BuildAppearancePage(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildAppearancePage(c, p, m)
}
