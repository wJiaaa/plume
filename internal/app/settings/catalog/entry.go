// entry.go 定义 catalog 原子业务包的控制器视图壳与对外公开入口。
package catalog

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildFetchModelsDialog(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildFetchModelsDialog(c, p, m)
}

func BuildModelCatalogFill(a *state.App, c *ui.Context, d *state.ModelEditorModalState, trimmedID string, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildModelCatalogFill(c, d, trimmedID, p, m)
}

func BuildProviderImportDialog(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildProviderImportDialog(c, p, m)
}

func BuildProviderModelRow(a *state.App, c *ui.Context, prov llm.ProviderConfig, mod llm.ProviderModel, topDivider, managed bool, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildProviderModelRow(c, prov, mod, topDivider, managed, p, m)
}

func BuildProviderModelsSection(a *state.App, c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildProviderModelsSection(c, prov, p, m)
}
