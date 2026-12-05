// entry.go 定义 catalog 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package catalog

import (
	"github.com/egoist/mygo/ui"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义模型目录弹窗与模型列表行所需的最小跨大域回调契约。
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

type view struct {
	*state.App
	host *Host
}

func BuildFetchModelsDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildFetchModelsDialog(c, p, m)
}

func BuildModelCatalogFill(a *state.App, h *Host, c *ui.Context, d *state.ModelEditorModalState, trimmedID string, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildModelCatalogFill(c, d, trimmedID, p, m)
}

func BuildProviderImportDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildProviderImportDialog(c, p, m)
}

func BuildProviderModelRow(a *state.App, h *Host, c *ui.Context, prov llm.ProviderConfig, mod llm.ProviderModel, topDivider, managed bool, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildProviderModelRow(c, prov, mod, topDivider, managed, p, m)
}

func BuildProviderModelsSection(a *state.App, h *Host, c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildProviderModelsSection(c, prov, p, m)
}
