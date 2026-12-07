// entry.go 定义 catalog 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package catalog

import (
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

// BuildFetchModelsDialog 渲染拉取远端模型同步弹窗（响应 FetchModal 与 Settings 域信号）。
func BuildFetchModelsDialog(a *state.App, h *Host, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildFetchModelsDialog(p, m)
}

// BuildModelCatalogFill 渲染模型编辑弹窗内的「从模型目录填入」区块；trimmedID 提供响应式当前模型 ID，onFilled 在点选填入后触发。
func BuildModelCatalogFill(a *state.App, h *Host, d *state.ModelEditorModalState, trimmedID func() string, onFilled func(), p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildModelCatalogFill(d, trimmedID, onFilled, p, m)
}

// BuildProviderImportDialog 渲染导入供应商预览确认弹窗。
func BuildProviderImportDialog(a *state.App, h *Host, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildProviderImportDialog(p, m)
}

// BuildProviderModelRow 渲染单个供应商模型行（支持批量选择、只读托管星标与行内操作菜单）。
func BuildProviderModelRow(a *state.App, h *Host, prov llm.ProviderConfig, mod llm.ProviderModel, topDivider, managed bool, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildProviderModelRow(prov, mod, topDivider, managed, p, m)
}

// BuildProviderModelsSection 渲染供应商模型列表区与工具条。
func BuildProviderModelsSection(a *state.App, h *Host, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildProviderModelsSection(prov, p, m)
}
