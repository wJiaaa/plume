// entry.go 定义 models 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package models

import (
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

// BuildModelsPage 渲染「设置 › 模型」主页面。
func BuildModelsPage(a *state.App, h *Host, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildModelsPage(p, m)
}

// BuildSettingsModelsOverlays 渲染模型设置页相关的全部锚点菜单与模态弹窗。
func BuildSettingsModelsOverlays(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSettingsModelsOverlays(p)
}
