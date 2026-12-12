// entry.go 定义 catalog 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package catalog

import (
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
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
	models           *state.SettingsModelsState
	signals          *kit.UISignals
	activeModel      func() (state.ComposerModel, bool)
	isStarred        func(string) bool
	toggleStar       func(string)
	imageModelID     func() string
	setDefault       func(string, bool)
	findProvider     func(string) *llm.ProviderConfig
	applyFetched     func(string, []string, []string)
	confirmImport    func([]llm.ProviderConfig)
	buildFetchButton func(string, bool, bool, locales.Messages)
	buildTestButton  func(string, string, string, bool, bool, locales.Messages)
}

func newView(app *state.App, host *Host) *view {
	host = host.orEmpty()
	return &view{
		models:       &app.Settings.SettingsModels,
		signals:      &app.Signals,
		activeModel:  app.ActiveModel,
		isStarred:    app.IsModelStarred,
		toggleStar:   host.ToggleModelStar,
		imageModelID: func() string { return setproviders.EffectiveImageModelID(app, host.Providers) },
		setDefault: func(id string, image bool) {
			if image {
				setproviders.SetImageModelID(app, id)
			} else {
				setproviders.SetDefaultModelID(app, host.Providers, id)
			}
		},
		findProvider: func(id string) *llm.ProviderConfig { return setproviders.FindDisplayProvider(app, id) },
		applyFetched: func(id string, add, remove []string) {
			setproviders.ApplyFetchedModels(app, host.Providers, id, add, remove)
		},
		confirmImport: func(chosen []llm.ProviderConfig) { setproviders.ConfirmProviderImport(app, host.Providers, chosen) },
		buildFetchButton: func(id string, fetching, disabled bool, m locales.Messages) {
			setproviders.BuildFetchModelsButton(app, "provider-fetch-models-"+id, fetching, disabled, m, func() {
				setproviders.RunProviderFetchModels(app, id)
			})
		},
		buildTestButton: func(key, providerID, modelID string, image, testing bool, m locales.Messages) {
			setproviders.BuildModelTestButton(app, host.Providers, key, providerID, modelID, image, testing, m)
		},
	}
}

// BuildFetchModelsDialog 渲染拉取远端模型同步弹窗（响应 FetchModal 与 Settings 域信号）。
func BuildFetchModelsDialog(a *state.App, h *Host, m locales.Messages) {
	newView(a, h).buildFetchModelsDialog(m)
}

// BuildModelCatalogFill 渲染模型编辑弹窗内的「从模型目录填入」区块；trimmedID 提供响应式当前模型 ID，onFilled 在点选填入后触发。
func BuildModelCatalogFill(a *state.App, h *Host, d *state.ModelEditorModalState, trimmedID func() string, onFilled func(), m locales.Messages) {
	newView(a, h).buildModelCatalogFill(d, trimmedID, onFilled, m)
}

// BuildProviderImportDialog 渲染导入供应商预览确认弹窗。
func BuildProviderImportDialog(a *state.App, h *Host, m locales.Messages) {
	newView(a, h).buildProviderImportDialog(m)
}

// BuildProviderModelRow 渲染单个供应商模型行（支持批量选择、只读托管星标与行内操作菜单）。
func BuildProviderModelRow(a *state.App, h *Host, prov llm.ProviderConfig, mod llm.ProviderModel, topDivider, managed bool, m locales.Messages) {
	newView(a, h).buildProviderModelRow(prov, mod, topDivider, managed, m)
}

// BuildProviderModelsSection 渲染供应商模型列表区与工具条。
func BuildProviderModelsSection(a *state.App, h *Host, prov llm.ProviderConfig, m locales.Messages) {
	newView(a, h).buildProviderModelsSection(prov, m)
}
