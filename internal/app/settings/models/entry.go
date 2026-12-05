// entry.go 定义 models 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package models

import (
	"github.com/egoist/mygo/ui"
	setcatalog "plume/internal/app/settings/catalog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义模型设置页与子弹窗所需的最小跨大域回调契约。
type Host struct {
	ToggleModelStar func(id string)
	Providers       *setproviders.Host
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (h *Host) catalogHost() *setcatalog.Host {
	if h == nil {
		return nil
	}
	return &setcatalog.Host{
		ToggleModelStar: h.ToggleModelStar,
		Providers:       h.Providers,
	}
}

func (a *view) providersHost() *setproviders.Host {
	if a.host == nil {
		return nil
	}
	return a.host.Providers
}

type view struct {
	*state.App
	host *Host
}

func BuildModelsPage(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildModelsPage(c, p, m)
}

func BuildSettingsModelsOverlays(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSettingsModelsOverlays(c, p)
}
